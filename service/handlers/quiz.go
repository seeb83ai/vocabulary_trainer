package handlers

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"regexp"
	"strings"
	"vocabulary_trainer/db"
	"vocabulary_trainer/models"
	"vocabulary_trainer/sm2"
)

type QuizHandler struct {
	Store *db.Store
}

// Langs returns the distinct translation languages available in the database.
func (h *QuizHandler) Langs(w http.ResponseWriter, r *http.Request) {
	langs, err := h.Store.GetTranslationLanguages(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if langs == nil {
		langs = []string{}
	}
	writeJSON(w, http.StatusOK, langs)
}

// parseLangs extracts the "langs" query param (comma-separated) or returns [defaultLang].
func parseLangs(r *http.Request, defaultLang string) []string {
	if l := r.URL.Query().Get("langs"); l != "" {
		return strings.Split(l, ",")
	}
	if defaultLang == "" {
		defaultLang = "en"
	}
	return []string{defaultLang}
}

// Next returns the next card to study.
func (h *QuizHandler) Next(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	q := h.parseNextRequest(r)
	card, err := h.sentenceCard(ctx, q)
	if err != nil {
		writeNextError(w, err)
		return
	}
	if card == nil {
		best, ok, err := h.selectCard(ctx, q)
		if err != nil {
			writeNextError(w, err)
			return
		}
		if !ok {
			writeError(w, http.StatusNotFound, "no words available")
			return
		}
		if card, err = h.buildCard(ctx, q, best); err != nil {
			writeNextError(w, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, card)
}

// Answer processes a submitted answer and updates SM-2 progress.
func (h *QuizHandler) Answer(w http.ResponseWriter, r *http.Request) {
	var req models.AnswerRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	req.Answer = strings.TrimSpace(req.Answer)
	if req.WordID <= 0 {
		writeError(w, http.StatusBadRequest, "word_id is required")
		return
	}
	if !models.IsAnswerMode(req.Mode) {
		writeError(w, http.StatusBadRequest, "invalid mode")
		return
	}

	q, err := h.loadQuestion(r.Context(), req.WordID, req.Mode, req.Langs)
	if err != nil {
		internalError(w, err)
		return
	}
	if q == nil {
		writeError(w, http.StatusNotFound, "word not found")
		return
	}

	v, err := h.judgeAnswer(r.Context(), q, req.Answer)
	if err != nil {
		internalError(w, err)
		return
	}

	// Everything that can fail comes before the save: after a 500 the learner
	// can send the same answer again (issue #705).
	rec := answerRecord(UserIDFromContext(r.Context()), req.WordID, req.Mode, req.Drill, q.settings)
	rec.Correct = v.correct
	rec.Buckets = answerBuckets(req.Mode, req.PinyinSeen, req.AudioPlayed, req.PlayPressed, q.word, q.settings)
	saved, err := h.Store.RecordAnswer(r.Context(), rec)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "progress not found")
		return
	}
	if err != nil {
		internalError(w, err)
		return
	}

	resp := h.wordResult(r.Context(), q, v.correct, saved)
	resp.YourAnswer = req.Answer
	resp.ComponentDefinitions = componentDefinitionsThatDiffer(v.componentDefs, q.word.Translations)
	resp.Homophone = v.homophone
	resp.Ambiguous = v.sharedMeaning != ""
	resp.AmbiguousMeaning = v.sharedMeaning
	resp.UserAnswerPinyin = v.typedPinyin
	if v.mixedUpWith != 0 {
		resp.ConfusedWith = h.saveMixUp(r.Context(), q, v.mixedUpWith)
	}

	writeJSON(w, http.StatusOK, resp)
}

// AcceptCorrect handles POST /api/quiz/accept-correct. It restores the pre-answer
// SM-2 state stored by Answer() on a wrong submission and applies a correct-quality
// update, giving the same result as if the user had answered correctly the first time.
// No SM-2 state is accepted from the client — the DB column is the sole source of truth.
func (h *QuizHandler) AcceptCorrect(w http.ResponseWriter, r *http.Request) {
	var req models.AcceptCorrectRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if req.WordID <= 0 {
		writeError(w, http.StatusBadRequest, "word_id is required")
		return
	}
	if req.Mode != "" && !models.IsAnswerMode(req.Mode) {
		writeError(w, http.StatusBadRequest, "invalid mode")
		return
	}

	ctx := r.Context()
	q, err := h.loadQuestion(ctx, req.WordID, req.Mode, req.Langs)
	if err != nil {
		internalError(w, err)
		return
	}
	if q == nil {
		writeError(w, http.StatusNotFound, "word not found")
		return
	}

	rec := answerRecord(UserIDFromContext(ctx), req.WordID, req.Mode, req.Drill, q.settings)
	rec.Buckets = answerBuckets(req.Mode, req.PinyinSeen, req.AudioPlayed, req.PlayPressed, q.word, q.settings)
	saved, err := h.Store.AcceptAnswer(ctx, rec)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "no pending accept-correct for this word")
		return
	}
	if err != nil {
		internalError(w, err)
		return
	}

	writeJSON(w, http.StatusOK, h.wordResult(ctx, q, true, saved))
}

// wordResult builds the result of a saved word answer.
func (h *QuizHandler) wordResult(ctx context.Context, q *question, correct bool, saved db.AnswerOutcome) models.AnswerResponse {
	updated := saved.Updated
	resp := models.AnswerResponse{
		Correct:           correct,
		CorrectAnswers:    q.correctTexts,
		ZhText:            q.word.ZhText,
		Pinyin:            q.word.Pinyin,
		Traditional:       q.traditional,
		Translations:      q.shown,
		TranslationsExtra: q.extra,
		NextDue:           updated.DueDate,
		IntervalDays:      updated.IntervalDays,
		TotalCorrect:      updated.TotalCorrect,
		TotalAttempts:     updated.TotalAttempts,
		StreakBonus:       updated.StreakBonus,
		Repetitions:       updated.Repetitions,
		GraduateReps:      sm2.LearningGraduateReps,
		LearningNewWord:   updated.LearningNewWord,
		Graduated:         saved.Graduated,
		LeechLapses:       saved.LeechLapses,
		NeedsReview:       q.word.NeedsReview,
		Tier:              sm2.ClassifyTier(updated).String(),
	}
	if prevTier := sm2.ClassifyTier(saved.Prev).String(); prevTier != "" && prevTier != resp.Tier {
		resp.PrevTier = prevTier
	}
	if correct && saved.SessionStreak > 1 {
		resp.SessionStreak = saved.SessionStreak
	}
	sceneText, err := h.Store.GetHMMSceneText(ctx, q.word.ID)
	if err != nil {
		log.Printf("word result: GetHMMSceneText word %d: %v", q.word.ID, err)
	}
	resp.SceneText = sceneText
	return resp
}

// answerRecord returns the save request of a quiz or drill answer.
func answerRecord(userID, wordID int64, mode string, drill bool, st *models.UserSettings) db.AnswerRecord {
	rec := db.AnswerRecord{UserID: userID, WordID: wordID, Mode: mode, Source: db.SourceQuiz, LeechThreshold: 5}
	if drill {
		rec.Source = db.SourceDrill
	}
	if st != nil {
		rec.LeechThreshold = st.LeechThreshold
		rec.PinCycleMode = st.CycleAdvanceOnKnownOnly || st.CycleAdvanceOnSuccessOnly
	}
	return rec
}

// answerBuckets returns the answer and help buckets of a word answer.
func answerBuckets(mode string, pinyinSeen, audioPlayed, playPressed *bool, word *models.WordDetail, st *models.UserSettings) []string {
	voiceUnavailable := st != nil && st.VoiceUnavailable
	blurPinyin := st != nil && st.BlurPinyin
	buckets := sm2.AnswerBuckets(mode, pinyinSeen, audioPlayed, voiceUnavailable)
	return append(buckets, sm2.HelpBuckets(mode, pinyinSeen, playPressed, derefPinyin(word.Pinyin) != "", blurPinyin, voiceUnavailable)...)
}

// RecordTime accumulates focused training seconds for today's daily stats.
func (h *QuizHandler) RecordTime(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Seconds int `json:"seconds"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if req.Seconds <= 0 || req.Seconds > 3600 {
		writeError(w, http.StatusBadRequest, "seconds must be between 1 and 3600")
		return
	}
	if err := h.Store.RecordTrainingTime(r.Context(), UserIDFromContext(r.Context()), req.Seconds); err != nil {
		internalError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// Skip moves a word's due date forward by the requested number of days
// (default 7) without marking it as seen.
func (h *QuizHandler) Skip(w http.ResponseWriter, r *http.Request) {
	var req struct {
		WordID int64 `json:"word_id"`
		Days   int   `json:"days"`
		Reveal bool  `json:"reveal"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if req.WordID <= 0 {
		writeError(w, http.StatusBadRequest, "word_id is required")
		return
	}
	if req.Days <= 0 {
		req.Days = 7
	}

	userID := UserIDFromContext(r.Context())

	// When the user has hidden the new-word skip button, reject skip attempts
	// for words still in the new-word introduction phase.
	st, _ := h.Store.GetUserSettings(r.Context(), userID)
	if st != nil && !st.SkipNewWordsVisible {
		isNew, err := h.Store.IsLearningNewWord(r.Context(), userID, req.WordID)
		if err == nil && isNew {
			writeError(w, http.StatusBadRequest, "skipping new words is disabled")
			return
		}
	}

	if err := h.Store.SkipWord(r.Context(), userID, req.WordID, req.Days); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "word not found")
			return
		}
		internalError(w, err)
		return
	}
	if !req.Reveal {
		w.WriteHeader(http.StatusNoContent)
		return
	}

	// Issue #536: return the skipped word's answer for the "skipped" screen.
	zhWord, err := h.Store.GetWordByID(r.Context(), userID, req.WordID)
	if err != nil {
		internalError(w, err)
		return
	}
	if zhWord == nil {
		writeError(w, http.StatusNotFound, "word not found")
		return
	}
	translations, extra, err := loadTranslationsForResult(r.Context(), h.Store, req.WordID, derefPinyin(zhWord.Pinyin), zhWord.Translations, st)
	if err != nil {
		internalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, models.SkipRevealResponse{
		ZhText:            zhWord.ZhText,
		Pinyin:            zhWord.Pinyin,
		Traditional:       traditionalForms(r.Context(), h.Store, st, req.WordID)[req.WordID],
		Translations:      translations,
		TranslationsExtra: extra,
	})
}

// Acknowledge marks a new word as "introduced" so it becomes available for quizzing.
func (h *QuizHandler) Acknowledge(w http.ResponseWriter, r *http.Request) {
	var req struct {
		WordID int64 `json:"word_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if req.WordID <= 0 {
		writeError(w, http.StatusBadRequest, "word_id is required")
		return
	}
	userID := UserIDFromContext(r.Context())
	if err := h.Store.AcknowledgeWord(r.Context(), userID, req.WordID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "word not found")
			return
		}
		internalError(w, err)
		return
	}
	zhText, err := h.Store.GetZhTextByID(r.Context(), userID, req.WordID)
	if err == nil && zhText != "" {
		initComponentsAsync(h.Store, userID, req.WordID, zhText)
	}
	w.WriteHeader(http.StatusNoContent)
}

// AcknowledgeRandom marks up to n random unseen zh words as due now, skipping
// the one-at-a-time new-word introduction card. Used after onboarding import
// so a brand-new user isn't stuck waiting through the intro flow. The count is
// still capped at the same daily new-word pacing limit that governs
// manually-added words (see issue #344): a bulk import must not flood the
// first session with dozens of never-practiced words at once — the rest stay
// unseen and get introduced gradually like any other new word.
func (h *QuizHandler) AcknowledgeRandom(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Count int `json:"count"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if req.Count <= 0 {
		writeError(w, http.StatusBadRequest, "count must be positive")
		return
	}

	userID := UserIDFromContext(r.Context())
	pacing, err := h.Store.NewWordPacing(r.Context(), userID, nil)
	if err != nil {
		internalError(w, err)
		return
	}
	count := req.Count
	if count > pacing.Remaining {
		count = pacing.Remaining
	}
	if count <= 0 {
		writeJSON(w, http.StatusOK, map[string]int{"acknowledged": 0})
		return
	}

	n, err := h.Store.AcknowledgeRandomWords(r.Context(), userID, count)
	if err != nil {
		internalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]int{"acknowledged": n})
}

// Advance pulls forward the due dates of n seen zh words so they become due now,
// and optionally resets the daily new-word cap for the rest of the day.
func (h *QuizHandler) Advance(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Count       int  `json:"count"`
		ResetNewCap bool `json:"reset_new_cap"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	advanced := 0
	if req.Count > 0 {
		n, err := h.Store.AdvanceDueDates(r.Context(), UserIDFromContext(r.Context()), req.Count)
		if err != nil {
			internalError(w, err)
			return
		}
		advanced = n
	}
	if req.ResetNewCap {
		if err := h.Store.ResetNewWordCap(r.Context(), UserIDFromContext(r.Context())); err != nil {
			internalError(w, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"advanced":  advanced,
		"cap_reset": req.ResetNewCap,
	})
}

// FlagDifficult handles POST /api/quiz/difficult. It flags the user's hardest
// words (lowest accuracy / lowest ease factor) for a focused drill and returns
// how many were actually flagged.
func (h *QuizHandler) FlagDifficult(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Count int `json:"count"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if req.Count <= 0 {
		writeError(w, http.StatusBadRequest, "count must be positive")
		return
	}
	flagged, err := h.Store.FlagDifficultWords(r.Context(), UserIDFromContext(r.Context()), req.Count)
	if err != nil {
		internalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]int{"flagged": flagged})
}

// WrongToday handles GET /api/quiz/wrong-today. It lists the words answered
// wrong today, with translations in the "langs" query languages (issue #537).
func (h *QuizHandler) WrongToday(w http.ResponseWriter, r *http.Request) {
	userID := UserIDFromContext(r.Context())
	primaryLang := "en"
	if st, _ := h.Store.GetUserSettings(r.Context(), userID); st != nil && st.PrimaryLang != "" {
		primaryLang = st.PrimaryLang
	}
	words, err := h.Store.GetWordsWrongToday(r.Context(), userID, parseLangs(r, primaryLang))
	if err != nil {
		internalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"words": words})
}

// RetrainWrongToday handles POST /api/quiz/wrong-today/retrain. It makes the
// words answered wrong today due now and returns how many (issue #537).
func (h *QuizHandler) RetrainWrongToday(w http.ResponseWriter, r *http.Request) {
	n, err := h.Store.MakeWordsWrongTodayDue(r.Context(), UserIDFromContext(r.Context()))
	if err != nil {
		internalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]int{"count": n})
}

// ClearDifficult handles POST /api/quiz/difficult/clear. It ends the
// difficult-words drill by clearing all of the user's drill flags.
func (h *QuizHandler) ClearDifficult(w http.ResponseWriter, r *http.Request) {
	if err := h.Store.ClearAllDrillFlags(r.Context(), UserIDFromContext(r.Context())); err != nil {
		internalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]int{"flagged": 0})
}

// firstPromptTranslation returns the first translation, walking langs in
// order, that can be a transl_to_zh prompt word: a dictionary example
// sentence ("Bsp.:") or a measure-word annotation ("CL:"/"ZEW:") never can,
// since it is no translation and can contain the Chinese answer (issue #475).
// A gloss with Chinese characters ("warum (siehe 为什么)") can show the
// answer: a gloss without them comes first, else the first gloss with the
// hanzi parts removed (issue #679).
// Returns "" when there is none.
func firstPromptTranslation(langs []string, translations map[string][]string) string {
	for _, lang := range langs {
		for _, text := range translations[lang] {
			if !isNoiseTranslation(text) && !reHan.MatchString(text) {
				return text
			}
		}
	}
	for _, lang := range langs {
		for _, text := range translations[lang] {
			if isNoiseTranslation(text) {
				continue
			}
			if stripped := stripHanziParts(text); stripped != "" {
				return stripped
			}
		}
	}
	return ""
}

var (
	reHan       = regexp.MustCompile(`\p{Han}`)
	reHanParens = regexp.MustCompile(`\s*[(（][^()（）]*\p{Han}[^()（）]*[)）]`)
	reHanRun    = regexp.MustCompile(`\p{Han}+(?:\|\p{Han}+)*(?:\[[^\]]*\])?`)
	reSpaces    = regexp.MustCompile(`\s+`)
)

// stripHanziParts removes the parts of a gloss that contain Chinese
// characters: a part in parentheses, or a hanzi run with its traditional form
// and pinyin ("為什麼|为什么[wei4 shen2 me5]"). Mirrors stripHanziParts in
// frontend/train-answer.js.
func stripHanziParts(text string) string {
	text = reHanParens.ReplaceAllString(text, "")
	text = reHanRun.ReplaceAllString(text, "")
	text = reSpaces.ReplaceAllString(text, " ")
	return strings.Trim(text, " ,;:|，；：")
}

// isNoiseTranslation mirrors isNoise in frontend/train-answer.js.
func isNoiseTranslation(text string) bool {
	for _, prefix := range []string{"CL:", "Bsp.:", "ZEW:"} {
		if strings.HasPrefix(text, prefix) {
			return true
		}
	}
	return false
}
