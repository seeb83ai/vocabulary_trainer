package handlers

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
	"vocabulary_trainer/db"
	"vocabulary_trainer/models"

	"github.com/go-chi/chi/v5"
)

type WordsHandler struct {
	Store *db.Store
	Audio *AudioHandler // optional; nil = TTS disabled
}

func (h *WordsHandler) List(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query().Get("q")
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	perPage, _ := strconv.Atoi(r.URL.Query().Get("per_page"))
	if page < 1 {
		page = 1
	}
	if perPage < 1 {
		perPage = 20
	}

	sortBy := r.URL.Query().Get("sort")
	sortDir := r.URL.Query().Get("order")
	var tags []string
	if t := r.URL.Query().Get("tags"); t != "" {
		tags = strings.Split(t, ",")
	}
	reviewOnly := r.URL.Query().Get("review") == "1"
	hideUnseen := r.URL.Query().Get("hide_unseen") == "1"
	bucket := r.URL.Query().Get("bucket")
	dueFilter := r.URL.Query().Get("due")
	missingLang := r.URL.Query().Get("missing_lang")
	words, total, err := h.Store.GetWords(r.Context(), UserIDFromContext(r.Context()), q, page, perPage, sortBy, sortDir, tags, reviewOnly, hideUnseen, bucket, dueFilter, missingLang)
	if err != nil {
		internalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, models.WordListResponse{
		Words:   words,
		Total:   total,
		Page:    page,
		PerPage: perPage,
	})
}

// cleanTranslations trims/drops blank translations, in lockstep with the
// parallel sources array (sources[lang][i] describes translations[lang][i]),
// so a blank entry doesn't shift a later translation's source out of sync.
func cleanTranslations(translations, sources map[string][]string) (map[string][]string, map[string][]string) {
	cleaned := map[string][]string{}
	cleanedSources := map[string][]string{}
	for lang, texts := range translations {
		langSources := sources[lang]
		for i, t := range texts {
			s := strings.TrimSpace(t)
			if s == "" {
				continue
			}
			cleaned[lang] = append(cleaned[lang], s)
			var source string
			if i < len(langSources) {
				source = langSources[i]
			}
			cleanedSources[lang] = append(cleanedSources[lang], source)
		}
	}
	return cleaned, cleanedSources
}

func (h *WordsHandler) Create(w http.ResponseWriter, r *http.Request) {
	if rejectLibraryWrite(w, r) {
		return
	}
	var req models.CreateWordRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	req.ZhText = strings.TrimSpace(req.ZhText)
	req.Pinyin = strings.TrimSpace(req.Pinyin)
	if req.ZhText == "" {
		writeError(w, http.StatusBadRequest, "zh_text is required")
		return
	}
	if utf8.RuneCountInString(req.ZhText) > 200 {
		writeError(w, http.StatusBadRequest, "zh_text too long (max 200 characters)")
		return
	}
	if utf8.RuneCountInString(req.Pinyin) > 200 {
		writeError(w, http.StatusBadRequest, "pinyin too long (max 200 characters)")
		return
	}
	if utf8.RuneCountInString(req.Traditional) > 200 {
		writeError(w, http.StatusBadRequest, "traditional too long (max 200 characters)")
		return
	}
	cleaned, cleanedSources := cleanTranslations(req.Translations, req.TranslationSources)
	for _, texts := range cleaned {
		if len(texts) > 40 {
			writeError(w, http.StatusBadRequest, "too many translations (max 40)")
			return
		}
		for _, t := range texts {
			if utf8.RuneCountInString(t) > 500 {
				writeError(w, http.StatusBadRequest, "translation too long (max 500 characters)")
				return
			}
		}
	}
	totalTranslations := 0
	for _, texts := range cleaned {
		totalTranslations += len(texts)
	}
	if totalTranslations == 0 {
		writeError(w, http.StatusBadRequest, "at least one translation is required")
		return
	}
	if len(req.Tags) > 20 {
		writeError(w, http.StatusBadRequest, "too many tags (max 20)")
		return
	}
	for _, tag := range req.Tags {
		if utf8.RuneCountInString(tag) > 50 {
			writeError(w, http.StatusBadRequest, "tag too long (max 50 characters)")
			return
		}
	}
	req.Translations = cleaned
	req.TranslationSources = cleanedSources
	// A variant of a word the learner has (花（动词） for 花 (动词)) updates
	// that word and keeps its spelling (issue #631).
	existing, err := h.Store.ZhWordTextsByMatchKey(r.Context(), UserIDFromContext(r.Context()))
	if err != nil {
		internalError(w, err)
		return
	}
	if text, ok := existing[db.ZhMatchKey(req.ZhText)]; ok {
		req.ZhText = text
	}

	// CreateWord handles StartTraining (acknowledge + component init) atomically
	// inside its transaction; the handler only fires async TTS afterwards.
	id, err := h.Store.CreateWord(r.Context(), UserIDFromContext(r.Context()), req)
	if err != nil {
		internalError(w, err)
		return
	}
	if h.Audio != nil {
		go h.Audio.GenerateAsync(id, req.ZhText)
	}
	writeJSON(w, http.StatusCreated, map[string]int64{"id": id})
}

func (h *WordsHandler) GetByID(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid id")
		return
	}
	wd, err := h.Store.GetWordByID(r.Context(), UserIDFromContext(r.Context()), id)
	if err != nil {
		internalError(w, err)
		return
	}
	if wd == nil {
		writeError(w, http.StatusNotFound, "word not found")
		return
	}
	writeJSON(w, http.StatusOK, wd)
}

func (h *WordsHandler) Update(w http.ResponseWriter, r *http.Request) {
	if rejectLibraryWrite(w, r) {
		return
	}
	id, err := parseID(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid id")
		return
	}
	var req models.UpdateWordRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	req.ZhText = strings.TrimSpace(req.ZhText)
	req.Pinyin = strings.TrimSpace(req.Pinyin)
	if req.ZhText == "" {
		writeError(w, http.StatusBadRequest, "zh_text is required")
		return
	}
	if utf8.RuneCountInString(req.ZhText) > 200 {
		writeError(w, http.StatusBadRequest, "zh_text too long (max 200 characters)")
		return
	}
	if utf8.RuneCountInString(req.Pinyin) > 200 {
		writeError(w, http.StatusBadRequest, "pinyin too long (max 200 characters)")
		return
	}
	if req.Traditional != nil && utf8.RuneCountInString(*req.Traditional) > 200 {
		writeError(w, http.StatusBadRequest, "traditional too long (max 200 characters)")
		return
	}
	cleaned, cleanedSources := cleanTranslations(req.Translations, req.TranslationSources)
	for _, texts := range cleaned {
		if len(texts) > 40 {
			writeError(w, http.StatusBadRequest, "too many translations (max 40)")
			return
		}
		for _, t := range texts {
			if utf8.RuneCountInString(t) > 500 {
				writeError(w, http.StatusBadRequest, "translation too long (max 500 characters)")
				return
			}
		}
	}
	totalTranslations := 0
	for _, texts := range cleaned {
		totalTranslations += len(texts)
	}
	if totalTranslations == 0 {
		writeError(w, http.StatusBadRequest, "at least one translation is required")
		return
	}
	if len(req.Tags) > 20 {
		writeError(w, http.StatusBadRequest, "too many tags (max 20)")
		return
	}
	for _, tag := range req.Tags {
		if utf8.RuneCountInString(tag) > 50 {
			writeError(w, http.StatusBadRequest, "tag too long (max 50 characters)")
			return
		}
	}
	req.Translations = cleaned
	req.TranslationSources = cleanedSources

	if err := h.Store.UpdateWord(r.Context(), UserIDFromContext(r.Context()), id, req); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "word not found")
			return
		}
		internalError(w, err)
		return
	}
	if req.StartTraining {
		if err := h.Store.AcknowledgeWord(r.Context(), UserIDFromContext(r.Context()), id); err != nil {
			internalError(w, err)
			return
		}
		initComponents(r.Context(), h.Store, UserIDFromContext(r.Context()), id, req.ZhText)
	}
	if h.Audio != nil {
		go h.Audio.RegenerateAsync(id, req.ZhText)
	}
	wd, err := h.Store.GetWordByID(r.Context(), UserIDFromContext(r.Context()), id)
	if err != nil {
		internalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, wd)
}

func (h *WordsHandler) AddTranslation(w http.ResponseWriter, r *http.Request) {
	if rejectLibraryWrite(w, r) {
		return
	}
	id, err := parseID(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid id")
		return
	}
	var body struct {
		Text string `json:"text"`
		Lang string `json:"lang"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	body.Text = strings.TrimSpace(body.Text)
	if body.Text == "" {
		writeError(w, http.StatusBadRequest, "text is required")
		return
	}
	if body.Lang == "" {
		if st, _ := h.Store.GetUserSettings(r.Context(), UserIDFromContext(r.Context())); st != nil {
			body.Lang = st.PrimaryLang
		} else {
			body.Lang = "en"
		}
	}
	if err := h.Store.AddTranslation(r.Context(), UserIDFromContext(r.Context()), id, body.Lang, body.Text); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "word not found")
			return
		}
		internalError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *WordsHandler) MarkReview(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid id")
		return
	}
	if err := h.Store.MarkWordForReview(r.Context(), UserIDFromContext(r.Context()), id); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "word not found")
			return
		}
		internalError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ClearReview removes the review flag from a word.
func (h *WordsHandler) ClearReview(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid id")
		return
	}
	if err := h.Store.ClearWordReview(r.Context(), UserIDFromContext(r.Context()), id); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "word not found")
			return
		}
		internalError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// SetKnown flags a word as known (never quizzed) or returns it to training.
func (h *WordsHandler) SetKnown(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid id")
		return
	}
	var req struct {
		Known bool `json:"known"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if err := h.Store.SetWordKnown(r.Context(), UserIDFromContext(r.Context()), id, req.Known); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "word not found")
			return
		}
		internalError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *WordsHandler) ResetProgress(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid id")
		return
	}
	if err := h.Store.ResetWordProgress(r.Context(), UserIDFromContext(r.Context()), id); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "word not found")
			return
		}
		internalError(w, err)
		return
	}
	wd, err := h.Store.GetWordByID(r.Context(), UserIDFromContext(r.Context()), id)
	if err != nil {
		internalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, wd)
}

// LibraryDiff returns what a reset to the library would change on the word
// (GET /api/words/{id}/library-diff). It is empty for an own entry.
func (h *WordsHandler) LibraryDiff(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid id")
		return
	}
	diff, err := h.Store.LibraryDiff(r.Context(), UserIDFromContext(r.Context()), id)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "word not found")
		return
	}
	if err != nil {
		internalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, diff)
}

// ResetToLibrary makes a library reference look like the library word again
// and returns the word (POST /api/words/{id}/reset-library).
func (h *WordsHandler) ResetToLibrary(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid id")
		return
	}
	userID := UserIDFromContext(r.Context())
	if err := h.Store.ResetToLibrary(r.Context(), userID, id); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "library word not found")
			return
		}
		internalError(w, err)
		return
	}
	wd, err := h.Store.GetWordByID(r.Context(), userID, id)
	if err != nil {
		internalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, wd)
}

func (h *WordsHandler) Delete(w http.ResponseWriter, r *http.Request) {
	if rejectLibraryWrite(w, r) {
		return
	}
	id, err := parseID(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid id")
		return
	}
	if err := h.Store.DeleteWord(r.Context(), UserIDFromContext(r.Context()), id); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "word not found")
			return
		}
		internalError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *WordsHandler) Export(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query().Get("q")
	sortBy := r.URL.Query().Get("sort")
	sortDir := r.URL.Query().Get("order")
	var tags []string
	if t := r.URL.Query().Get("tags"); t != "" {
		tags = strings.Split(t, ",")
	}
	reviewOnly := r.URL.Query().Get("review") == "1"
	hideUnseen := r.URL.Query().Get("hide_unseen") == "1"
	bucket := r.URL.Query().Get("bucket")
	dueFilter := r.URL.Query().Get("due")
	words, _, err := h.Store.GetWords(r.Context(), UserIDFromContext(r.Context()), q, 1, 0, sortBy, sortDir, tags, reviewOnly, hideUnseen, bucket, dueFilter, "")
	if err != nil {
		internalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, words)
}

func (h *WordsHandler) ListTags(w http.ResponseWriter, r *http.Request) {
	userID := UserIDFromContext(r.Context())
	tags, err := h.Store.GetAllTags(r.Context(), userID)
	if err != nil {
		internalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, tags)
}

// Shared helpers

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func internalError(w http.ResponseWriter, err error) {
	log.Printf("internal error: %v", err)
	writeError(w, http.StatusInternalServerError, "internal server error")
}

func parseID(r *http.Request) (int64, error) {
	return strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
}

// componentIniter is the minimal surface the initComponents helper needs. It is
// an interface because a test replaces it with a fake that blocks.
type componentIniter interface {
	GetSM2Progress(ctx context.Context, wordID int64) (*models.SM2Progress, error)
	InitComponentsForWord(ctx context.Context, userID int64, zhText string, dueDate time.Time) error
	CreateSubwordsForWord(ctx context.Context, userID, zhWordID int64, zhText string) error
	GetUserSettings(ctx context.Context, userID int64) (*models.UserSettings, error)
}

// initComponents adds component_progress rows for a zh word after it enters
// training. Errors are non-fatal: we log them and continue.
func initComponents(ctx context.Context, s componentIniter, userID, wordID int64, zhText string) {
	p, err := s.GetSM2Progress(ctx, wordID)
	if err != nil || p == nil {
		return
	}
	if err := s.InitComponentsForWord(ctx, userID, zhText, p.DueDate); err != nil {
		log.Printf("initComponents %q: %v", zhText, err)
	}
	st, _ := s.GetUserSettings(ctx, userID)
	if st == nil || st.AutoSubwords {
		if err := s.CreateSubwordsForWord(ctx, userID, wordID, zhText); err != nil {
			log.Printf("CreateSubwordsForWord %q: %v", zhText, err)
		}
	}
}

// componentInitWG tracks in-flight background work started by
// initComponentsAsync. Tests call WaitForComponentInit to deterministically
// wait for that work to finish before asserting on its side effects.
var componentInitWG sync.WaitGroup

// initComponentsAsync runs initComponents in the background instead of on the
// caller's request. initComponents can be expensive (component-coverage
// scoring recomputes decomposition data across the user's whole vocabulary;
// sub-word creation does several sequential lookups) and neither result is
// needed to answer the triggering request (Acknowledge just needs to confirm
// the word entered training) — the component_progress/sub-word rows only
// need to exist by the time a later /api/quiz/next call might serve them.
// Uses context.Background() rather than the request's context, since the
// request context is canceled once the HTTP handler returns, which would
// abort in-flight queries in the background goroutine.
func initComponentsAsync(s componentIniter, userID, wordID int64, zhText string) {
	componentInitWG.Add(1)
	go func() {
		defer componentInitWG.Done()
		initComponents(context.Background(), s, userID, wordID, zhText)
	}()
}

// WaitForComponentInit blocks until all background work started by
// initComponentsAsync has finished. Exported for tests that need to observe
// its side effects deterministically.
func WaitForComponentInit() {
	componentInitWG.Wait()
}

// rejectLibraryWrite answers 403 when the caller is the shared library user:
// the library is read-only in the UI and changes only through the dictionary
// refresh and the CLI tools (ADR-0005). It reports whether it answered.
func rejectLibraryWrite(w http.ResponseWriter, r *http.Request) bool {
	if UserIDFromContext(r.Context()) != db.LibraryUserID {
		return false
	}
	writeError(w, http.StatusForbidden, "the shared library is read-only")
	return true
}
