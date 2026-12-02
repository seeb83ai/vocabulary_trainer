package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"vocabulary_trainer/db"
	"vocabulary_trainer/models"

	"github.com/go-chi/chi/v5"
)

// maxTextTopicRunes caps the topic a learner types for a reading text.
const maxTextTopicRunes = 100

type textsStore interface {
	traditionalStore
	CreateText(ctx context.Context, userID int64, spec models.Text) (int64, error)
	GetText(ctx context.Context, userID, id int64) (*models.Text, error)
	ListTexts(ctx context.Context, userID int64, opts db.TextListOptions) ([]models.Text, error)
	DeleteText(ctx context.Context, userID, id int64) (bool, error)
	RetryText(ctx context.Context, userID, id int64) (bool, error)
	MarkTextRead(ctx context.Context, userID, id int64) (bool, error)
	CountTextsToday(ctx context.Context, userID int64) (int, error)
	HasGeneratingText(ctx context.Context, userID int64) (bool, error)
	GetSentenceVocab(ctx context.Context, userID int64, tags []string, focus string, even bool, maxFocus int, usage string) (*db.SentenceVocab, error)
	GetKnownVocab(ctx context.Context, userID int64) (*db.SentenceVocab, error)
	LookupPinyin(ctx context.Context, simplified string) (string, error)
	LookupDictionaryBatch(ctx context.Context, texts, langs []string) (map[string]map[string][]string, error)
	ChineseForms(ctx context.Context, text string) (simplified, traditional string, err error)
	translationCandidateStore
	GetTextSubtitleModes(ctx context.Context, userID int64) (pinyin, translation string, err error)
	SetTextSubtitleModes(ctx context.Context, userID int64, pinyin, translation string) error
	GetUserSettings(ctx context.Context, userID int64) (*models.UserSettings, error)
}

// TextsHandler serves the reading texts: generated Chinese texts from the
// learner's known words, with sentence audio made by the TextWorker.
// DailyLimit caps the texts a learner creates per day (0: no limit).
type TextsHandler struct {
	Store      textsStore
	LLM        *LLMHandler
	Worker     *TextWorker
	DailyLimit int
}

type createTextRequest struct {
	Topic  string   `json:"topic"`
	Format string   `json:"format"`
	Length string   `json:"length"`
	Focus  string   `json:"focus"`
	Tags   []string `json:"tags"`
	Even   *bool    `json:"even"` // nil means true
}

var textFocusOptions = map[string]bool{
	db.SentenceFocusAll: true, db.SentenceFocusHardest: true, db.SentenceFocusMixUps: true,
	db.SentenceFocusFrequent: true, db.SentenceFocusRecent: true,
}

var textSubtitleModes = map[string]bool{"on": true, "off": true, "tap": true}

// userLangs returns the learner's translation languages (primary, then
// secondary), "en" when none is set.
func userLangs(st *models.UserSettings) []string {
	langs := []string{"en"}
	if st != nil && st.PrimaryLang != "" {
		langs = []string{st.PrimaryLang}
		if st.SecondaryLang != "" {
			langs = append(langs, st.SecondaryLang)
		}
	}
	return langs
}

// Create handles POST /api/texts: it checks the options, the limits and that
// the learner has focus words, stores the text in state generating and
// queues it for the worker (202).
func (h *TextsHandler) Create(w http.ResponseWriter, r *http.Request) {
	userID := UserIDFromContext(r.Context())
	var req createTextRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	req.Topic = strings.TrimSpace(req.Topic)
	switch {
	case len([]rune(req.Topic)) > maxTextTopicRunes:
		writeError(w, http.StatusBadRequest, fmt.Sprintf("topic must have at most %d characters", maxTextTopicRunes))
		return
	case req.Format != models.TextFormatStory && req.Format != models.TextFormatDialogue:
		writeError(w, http.StatusBadRequest, "format must be story or dialogue")
		return
	case textSentenceCount[req.Length] == 0:
		writeError(w, http.StatusBadRequest, "length must be short, medium or long")
		return
	case !textFocusOptions[req.Focus]:
		writeError(w, http.StatusBadRequest, "focus must be all, hardest, mixups, frequent or recent")
		return
	}
	client, ok := h.LLM.clientFor(w, r)
	if !ok {
		return
	}
	if busy, err := h.Store.HasGeneratingText(r.Context(), userID); err != nil {
		internalError(w, err)
		return
	} else if busy {
		writeError(w, http.StatusConflict, "a text is already being generated")
		return
	}
	if h.DailyLimit > 0 {
		n, err := h.Store.CountTextsToday(r.Context(), userID)
		if err != nil {
			internalError(w, err)
			return
		}
		if n >= h.DailyLimit {
			writeError(w, http.StatusTooManyRequests, fmt.Sprintf("daily limit of %d texts reached, try again tomorrow", h.DailyLimit))
			return
		}
	}
	even := req.Even == nil || *req.Even
	vocab, err := h.Store.GetSentenceVocab(r.Context(), userID, req.Tags, req.Focus, even, textFocusCount[req.Length], db.SentenceUsageTexts)
	if err != nil {
		internalError(w, err)
		return
	}
	if len(vocab.Focus) == 0 {
		writeError(w, http.StatusBadRequest, "no known words for this focus in the selected tags")
		return
	}
	st, _ := h.Store.GetUserSettings(r.Context(), userID)
	id, err := h.Store.CreateText(r.Context(), userID, models.Text{
		Topic: req.Topic, Format: req.Format, Length: req.Length, Focus: req.Focus,
		Tags: req.Tags, Even: even, Langs: userLangs(st),
	})
	if err != nil {
		internalError(w, err)
		return
	}
	h.Worker.UseClient(id, client)
	h.Worker.Notify()
	writeJSON(w, http.StatusAccepted, map[string]any{"id": id, "status": models.TextStatusGenerating})
}

// llmAvailable reports whether the learner can use the LLM (the same rules
// as clientFor), without writing a response.
func (h *LLMHandler) llmAvailable(r *http.Request) bool {
	userID := UserIDFromContext(r.Context())
	if h.SettingsHandler != nil && h.SettingsHandler.UserLLMClient(r, userID) != nil {
		return true
	}
	if h.Client == nil {
		return false
	}
	role, err := h.Store.GetUserRole(r.Context(), userID)
	return err == nil && (role == "plus" || role == "admin")
}

// List handles GET /api/texts?sort=&tag=&focus=: the learner's texts with
// state and audio progress, the subtitle modes, whether a text is being
// generated, and whether the learner can generate texts.
func (h *TextsHandler) List(w http.ResponseWriter, r *http.Request) {
	userID := UserIDFromContext(r.Context())
	q := r.URL.Query()
	opts := db.TextListOptions{Sort: q.Get("sort"), Tag: q.Get("tag"), Focus: q.Get("focus")}
	if opts.Sort != "" && opts.Sort != db.TextSortNewest && opts.Sort != db.TextSortLeastRead {
		writeError(w, http.StatusBadRequest, "sort must be newest or least_read")
		return
	}
	texts, err := h.Store.ListTexts(r.Context(), userID, opts)
	if err != nil {
		internalError(w, err)
		return
	}
	pinyin, translation, err := h.Store.GetTextSubtitleModes(r.Context(), userID)
	if err != nil {
		internalError(w, err)
		return
	}
	generating := false
	for _, t := range texts {
		generating = generating || t.Status == models.TextStatusGenerating
	}
	if !generating && (opts.Tag != "" || opts.Focus != "") {
		if generating, err = h.Store.HasGeneratingText(r.Context(), userID); err != nil {
			internalError(w, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"texts": texts, "pinyin_mode": pinyin, "translation_mode": translation,
		"generating": generating, "llm_available": h.LLM != nil && h.LLM.llmAvailable(r),
		"daily_limit": h.DailyLimit,
	})
}

// Get handles GET /api/texts/{id}: the text with its sentences. With
// show_traditional on, known words get their traditional form.
func (h *TextsHandler) Get(w http.ResponseWriter, r *http.Request) {
	userID := UserIDFromContext(r.Context())
	id, err := parseID(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid text id")
		return
	}
	t, err := h.Store.GetText(r.Context(), userID, id)
	if err != nil {
		internalError(w, err)
		return
	}
	if t == nil {
		writeError(w, http.StatusNotFound, "text not found")
		return
	}
	st, _ := h.Store.GetUserSettings(r.Context(), userID)
	if err := h.prepareForReading(r.Context(), userID, t, st); err != nil {
		internalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, t)
}

// prepareForReading segments the sentences of t again with the words the
// learner knows now (names stay names) and fills each segment's pinyin
// (LLM pinyin for names, else the dictionary, else go-pinyin), its glosses
// (sorted and capped like on a quiz card, the rest in GlossesExtra) and,
// with show_traditional on, the first traditional form of each word.
func (h *TextsHandler) prepareForReading(ctx context.Context, userID int64, t *models.Text, st *models.UserSettings) error {
	vocab, err := h.Store.GetKnownVocab(ctx, userID)
	if err != nil {
		return err
	}
	namePinyin := map[string]string{}
	var names []string
	for _, s := range t.Sentences {
		for _, seg := range s.Segments {
			if _, ok := namePinyin[seg.Text]; !ok && seg.Kind == models.TextSegmentName {
				namePinyin[seg.Text] = seg.Pinyin
				names = append(names, seg.Text)
			}
		}
	}
	var unknown []string
	seenUnknown := map[string]bool{}
	var ids []int64
	wordPinyin := map[int64]string{}
	for i := range t.Sentences {
		t.Sentences[i].Segments = vocab.Segments(t.Sentences[i].Zh, names)
		for j := range t.Sentences[i].Segments {
			seg := &t.Sentences[i].Segments[j]
			switch seg.Kind {
			case models.TextSegmentName:
				if seg.Pinyin = namePinyin[seg.Text]; seg.Pinyin == "" {
					seg.Pinyin = toPinyin(seg.Text)
				}
			case models.TextSegmentUnknown:
				if !seenUnknown[seg.Text] {
					seenUnknown[seg.Text] = true
					unknown = append(unknown, seg.Text)
				}
			case models.TextSegmentWord:
				if _, ok := wordPinyin[seg.WordID]; !ok {
					wordPinyin[seg.WordID] = seg.Pinyin
					ids = append(ids, seg.WordID)
				}
			}
		}
	}

	langs := t.Langs
	if len(langs) == 0 {
		langs = userLangs(st)
	}
	unknownPinyin, unknownTrad := map[string]string{}, map[string]string{}
	for _, u := range unknown {
		if st != nil && st.ShowTraditional {
			if _, trad, err := h.Store.ChineseForms(ctx, u); err == nil {
				unknownTrad[u], _, _ = strings.Cut(trad, "/")
			}
		}
		if p, err := h.Store.LookupPinyin(ctx, u); err == nil && p != "" {
			unknownPinyin[u] = p
		} else {
			unknownPinyin[u] = toPinyin(u)
		}
	}
	dict, err := h.Store.LookupDictionaryBatch(ctx, unknown, langs)
	if err != nil {
		return fmt.Errorf("look up unknown words: %w", err)
	}
	unknownGlosses, unknownExtra := map[string]map[string][]string{}, map[string]map[string][]string{}
	for _, u := range unknown {
		unknownGlosses[u], unknownExtra[u] = capDictionaryGlosses(dict[u], st)
	}
	allLangs := map[string][]string{}
	for _, l := range langs {
		allLangs[l] = nil
	}
	wordGlosses, wordExtra := map[int64]map[string][]string{}, map[int64]map[string][]string{}
	for _, id := range ids {
		shown, extra, err := loadTranslationsForResult(ctx, h.Store, id, wordPinyin[id], allLangs, st)
		if err != nil {
			return err
		}
		wordGlosses[id], wordExtra[id] = shown, extra
	}
	forms := traditionalForms(ctx, h.Store, st, ids...)

	for i := range t.Sentences {
		for j := range t.Sentences[i].Segments {
			seg := &t.Sentences[i].Segments[j]
			switch seg.Kind {
			case models.TextSegmentUnknown:
				seg.Pinyin = unknownPinyin[seg.Text]
				seg.Glosses, seg.GlossesExtra = unknownGlosses[seg.Text], unknownExtra[seg.Text]
				seg.Traditional = unknownTrad[seg.Text]
			case models.TextSegmentWord:
				seg.Glosses, seg.GlossesExtra = wordGlosses[seg.WordID], wordExtra[seg.WordID]
				// A word with more than one traditional form ("你/妳") shows
				// only the first one in a running text.
				if f, _, _ := strings.Cut(forms[seg.WordID], "/"); f != "" && f != seg.Text {
					seg.Traditional = f
				}
			}
		}
	}
	return nil
}

// capDictionaryGlosses splits the dictionary glosses of an unknown word (lang
// → senses) into the glosses to show and the rest, with the same rules as the
// dictionary glosses of a quiz card.
func capDictionaryGlosses(byLang map[string][]string, st *models.UserSettings) (shown, extra map[string][]string) {
	shown, extra = map[string][]string{}, map[string][]string{}
	for lang, senses := range byLang {
		if st == nil || !st.TranslationRankingEnabled {
			shown[lang] = senses
			continue
		}
		candidates := make([]translationCandidate, len(senses))
		for i, sense := range senses {
			candidates[i] = translationCandidate{Text: sense, Source: "cedict"}
		}
		s, e := filterTranslationsForDisplay(candidates, st.MaxTranslationsShown, st.TranslationHideUnranked, st.TranslationUserOrder == "last")
		if len(s) > 0 {
			shown[lang] = s
		}
		if len(e) > 0 {
			extra[lang] = e
		}
	}
	return shown, extra
}

// Delete handles DELETE /api/texts/{id}: it deletes the text, its jobs and
// its audio.
func (h *TextsHandler) Delete(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid text id")
		return
	}
	ok, err := h.Store.DeleteText(r.Context(), UserIDFromContext(r.Context()), id)
	if err != nil {
		internalError(w, err)
		return
	}
	if !ok {
		writeError(w, http.StatusNotFound, "text not found")
		return
	}
	h.Worker.Forget(id)
	w.WriteHeader(http.StatusNoContent)
}

// Retry handles POST /api/texts/{id}/retry: it queues a failed text again.
func (h *TextsHandler) Retry(w http.ResponseWriter, r *http.Request) {
	userID := UserIDFromContext(r.Context())
	id, err := parseID(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid text id")
		return
	}
	t, err := h.Store.GetText(r.Context(), userID, id)
	if err != nil {
		internalError(w, err)
		return
	}
	if t == nil {
		writeError(w, http.StatusNotFound, "text not found")
		return
	}
	if t.Status != models.TextStatusFailed {
		writeError(w, http.StatusBadRequest, "only a failed text can be generated again")
		return
	}
	client, ok := h.LLM.clientFor(w, r)
	if !ok {
		return
	}
	if busy, err := h.Store.HasGeneratingText(r.Context(), userID); err != nil {
		internalError(w, err)
		return
	} else if busy {
		writeError(w, http.StatusConflict, "a text is already being generated")
		return
	}
	if ok, err := h.Store.RetryText(r.Context(), userID, id); err != nil {
		internalError(w, err)
		return
	} else if !ok {
		writeError(w, http.StatusBadRequest, "only a failed text can be generated again")
		return
	}
	h.Worker.UseClient(id, client)
	h.Worker.Notify()
	writeJSON(w, http.StatusAccepted, map[string]any{"id": id, "status": models.TextStatusGenerating})
}

// MarkRead handles POST /api/texts/{id}/read.
func (h *TextsHandler) MarkRead(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid text id")
		return
	}
	ok, err := h.Store.MarkTextRead(r.Context(), UserIDFromContext(r.Context()), id)
	if err != nil {
		internalError(w, err)
		return
	}
	if !ok {
		writeError(w, http.StatusNotFound, "text not found")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// Audio handles GET /api/texts/{id}/sentences/{pos}/audio: the sentence MP3,
// 404 while it is not made yet.
func (h *TextsHandler) Audio(w http.ResponseWriter, r *http.Request) {
	userID := UserIDFromContext(r.Context())
	id, err := parseID(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid text id")
		return
	}
	pos, err := strconv.Atoi(chi.URLParam(r, "pos"))
	if err != nil || pos < 0 {
		writeError(w, http.StatusBadRequest, "invalid sentence")
		return
	}
	t, err := h.Store.GetText(r.Context(), userID, id)
	if err != nil {
		internalError(w, err)
		return
	}
	if t == nil || pos >= len(t.Sentences) || t.Sentences[pos].Audio != models.TextAudioReady {
		writeError(w, http.StatusNotFound, "audio not found")
		return
	}
	path := TextAudioPath(h.Worker.AudioDir, id, pos)
	if _, err := os.Stat(path); err != nil {
		writeError(w, http.StatusNotFound, "audio not found")
		return
	}
	w.Header().Set("Content-Type", "audio/mpeg")
	w.Header().Set("Cache-Control", "private, max-age=86400")
	http.ServeFile(w, r, path)
}

// PutSubtitles handles PUT /api/texts/subtitles: how the reader shows pinyin
// and translations ("on", "off" or "tap").
func (h *TextsHandler) PutSubtitles(w http.ResponseWriter, r *http.Request) {
	var req struct {
		PinyinMode      string `json:"pinyin_mode"`
		TranslationMode string `json:"translation_mode"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if !textSubtitleModes[req.PinyinMode] || !textSubtitleModes[req.TranslationMode] {
		writeError(w, http.StatusBadRequest, "modes must be on, off or tap")
		return
	}
	if err := h.Store.SetTextSubtitleModes(r.Context(), UserIDFromContext(r.Context()), req.PinyinMode, req.TranslationMode); err != nil {
		internalError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
