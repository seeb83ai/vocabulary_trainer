package handlers

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"math/rand"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"vocabulary_trainer/db"
	"vocabulary_trainer/models"
	"vocabulary_trainer/sm2"
)

type QuizHandler struct {
	Store        quizStore
	MaxNewPerDay int
	mu           sync.Mutex
	capResetDate string // date string (YYYY-MM-DD) on which the new-word cap was reset
	newCapBase   int    // newToday count at cap-reset time; cap = newCapBase + MaxNewPerDay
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
	var tags []string
	if t := r.URL.Query().Get("tags"); t != "" {
		tags = strings.Split(t, ",")
	}
	bucket := r.URL.Query().Get("bucket")

	// Load user settings first — per-user daily cap and baselines override the server default.
	userID := UserIDFromContext(r.Context())
	userSettings, _ := h.Store.GetUserSettings(r.Context(), userID)
	progCfg := sm2.DefaultProgressiveModeConfig()
	nwCfg := sm2.DefaultNewWordModeConfig()
	var randCfg sm2.RandomModeConfig
	primaryLang := "en"
	// h.MaxNewPerDay=0 is a test sentinel meaning "block all new words".
	// Otherwise the per-user setting takes precedence over the server default.
	maxNew := h.MaxNewPerDay
	var baselines *db.NewWordBaselines
	if userSettings != nil {
		progCfg = userSettings.QuizConfig()
		nwCfg = userSettings.NewWordConfig()
		randCfg = userSettings.RandomModeConfig()
		primaryLang = userSettings.PrimaryLang
		if h.MaxNewPerDay > 0 && userSettings.MaxNewWordsPerDay >= 1 {
			maxNew = userSettings.MaxNewWordsPerDay
		}
		baselines = &db.NewWordBaselines{
			DueTodayEnabled:   userSettings.BaselineDueTodayEnabled,
			DueTodayValue:     userSettings.BaselineDueTodayValue,
			StrugglingEnabled: userSettings.BaselineStrugglingEnabled,
			StrugglingValue:   userSettings.BaselineStrugglingValue,
			LearningEnabled:   userSettings.BaselineLearningEnabled,
			LearningValue:     userSettings.BaselineLearningValue,
			NewBucketEnabled:  userSettings.BaselineNewBucketEnabled,
			NewBucketValue:    userSettings.BaselineNewBucketValue,
			AccuracyEnabled:   userSettings.BaselineAccuracyEnabled,
			AccuracyValue:     userSettings.BaselineAccuracyValue,
			LapsedEnabled:     userSettings.BaselineLapsedEnabled,
			LapsedValue:       userSettings.BaselineLapsedValue,
			CooldownMinutes:   userSettings.NewWordCooldownMinutes,
		}
	}

	h.mu.Lock()
	cap := maxNew
	if h.capResetDate == time.Now().Format("2006-01-02") {
		extra := maxNew
		if extra < 1 {
			extra = 1
		}
		cap = h.newCapBase + extra
	}
	h.mu.Unlock()
	skipNew := r.URL.Query().Get("skip_new") == "true"

	var excludeIDs []int64
	if excl := r.URL.Query().Get("exclude"); excl != "" {
		for _, part := range strings.Split(excl, ",") {
			if id, err := strconv.ParseInt(strings.TrimSpace(part), 10, 64); err == nil && id > 0 {
				excludeIDs = append(excludeIDs, id)
			}
		}
	}
	var excludeComponents []string
	if excl := r.URL.Query().Get("exclude_components"); excl != "" {
		for _, part := range strings.Split(excl, ",") {
			if part = strings.TrimSpace(part); part != "" {
				excludeComponents = append(excludeComponents, part)
			}
		}
	}

	// Difficult-words drill: serve only flagged words (ordered by due date,
	// ignoring the normal due-date horizon). Mnemonic/component candidates are
	// not part of the drill.
	difficult := r.URL.Query().Get("difficult") == "true"

	langs := parseLangs(r, primaryLang)

	requestedMode := r.URL.Query().Get("mode")

	// Sentence fill-in-the-blank: when enabled, roll against the user's
	// configured ratio to decide whether to attempt serving a sentence-blank
	// card this turn instead of a normal word/HMM/component card. It shares
	// sm2_progress with normal word quizzing (see CLAUDE.md), so this bypasses
	// the HMM/component candidate selection below entirely on a hit.
	if !difficult && userSettings != nil && userSettings.SentenceBlankEnabled &&
		rand.Intn(100) < userSettings.SentenceBlankRatio {
		card, err := h.Store.NextSentenceBlankCard(r.Context(), userID, langs, tags, func(p models.SM2Progress) string {
			return h.selectWordMode(r.Context(), p, requestedMode, userSettings, progCfg, nwCfg, randCfg)
		})
		if err != nil {
			internalError(w, err)
			return
		}
		if card != nil {
			if !userSettings.SentenceHighlightEnabled {
				card.SentenceContextHighlight = ""
			}
			writeJSON(w, http.StatusOK, *card)
			return
		}
	}
	// Opt-in (default): allow GetNextCard to widen beyond today's due-date bound
	// and serve a not-yet-due word so a just-answered word isn't immediately
	// repeated. Users can disable this in settings to only ever be served
	// genuinely due-today cards.
	allowSessionExtension := userSettings == nil || userSettings.ExtendSessionWithExtraWords
	var word *models.Word
	var progress *models.SM2Progress
	var sessionExtension bool
	var err error
	if difficult {
		word, progress, err = h.Store.GetNextDrillCard(r.Context(), userID)
	} else {
		word, progress, sessionExtension, err = h.Store.GetNextCard(r.Context(), userID, tags, cap, bucket, skipNew, baselines, excludeIDs, allowSessionExtension)
	}
	if err != nil {
		internalError(w, err)
		return
	}

	mnemonics := r.URL.Query().Get("mnemonics") != "false" && !difficult
	trainComponents := r.URL.Query().Get("trainComponents") == "1" && !difficult

	// Progress rows for named library entries are now seeded directly by the
	// HMM library write endpoints (UpdateActor/UpdateLocation/UpdateToneRoom/
	// UpsertProp) the moment an entry is named, so this no longer needs an
	// EnsureHMMProgress sweep on every card fetch.

	// Fetch HMM mnemonic candidate.
	var hmmCard *models.HMMQuizCard
	if mnemonics {
		var hmmErr error
		hmmCard, _, hmmErr = h.Store.GetNextDueHMMCard(r.Context(), UserIDFromContext(r.Context()), nil)
		if hmmErr != nil {
			writeError(w, http.StatusInternalServerError, hmmErr.Error())
			return
		}
	}

	// Fetch component candidate (filtered to langs the user is currently training).
	var compCard *componentCard
	if trainComponents {
		cc, ccErr := h.Store.GetNextComponentCard(r.Context(), UserIDFromContext(r.Context()), langs, excludeComponents)
		if ccErr != nil {
			writeError(w, http.StatusInternalServerError, ccErr.Error())
			return
		}
		if cc != nil {
			compCard = &componentCard{
				Character:   cc.Character,
				Pinyin:      cc.Pinyin,
				DueDate:     db.ParseDateTime(cc.Progress.DueDate),
				IsNew:       cc.Progress.FirstSeenDate == nil,
				Definitions: cc.Definitions,
			}
		}
	}

	// Pick the card with the lowest due_date across word, HMM, and component.
	// Candidates are ordered [word, hmm, component] so SelectNextCard reproduces
	// the historical tie-break (word > hmm > component on an exact due-date tie).
	wordCand := CardCandidate{Kind: cardWord, Present: word != nil, Word: word, WordProgress: progress}
	if word != nil {
		wordCand.DueDate = progress.DueDate
	}
	candidates := []CardCandidate{wordCand}
	if hmmCard != nil {
		candidates = append(candidates, CardCandidate{Kind: cardHMM, Present: true, DueDate: hmmCard.DueDate, HMM: hmmCard})
	}
	if compCard != nil {
		candidates = append(candidates, CardCandidate{Kind: cardComponent, Present: true, DueDate: compCard.DueDate, Component: compCard})
	}

	best, ok := SelectNextCard(candidates)
	switch {
	case ok && best.Kind == cardHMM:
		hc := best.HMM
		writeJSON(w, http.StatusOK, models.QuizCard{
			CardType:     "hmm",
			EntityType:   hc.EntityType,
			EntityKey:    hc.EntityKey,
			Prompt:       hc.Prompt,
			Category:     hc.Category,
			Hint:         hc.Hint,
			DueDate:      hc.DueDate,
			IntervalDays: hc.IntervalDays,
		})
		return
	case ok && best.Kind == cardComponent:
		cc := best.Component
		isAlsoWord, err := h.Store.IsZhWordForUser(r.Context(), UserIDFromContext(r.Context()), cc.Character)
		if err != nil {
			internalError(w, err)
			return
		}
		compQuizCard := models.QuizCard{
			CardType:    "component",
			Prompt:      cc.Character,
			DueDate:     cc.DueDate,
			IsNew:       cc.IsNew,
			Definitions: cc.Definitions,
			IsAlsoWord:  isAlsoWord,
		}
		if cc.Pinyin != "" {
			compQuizCard.Pinyin = &cc.Pinyin
		}
		writeJSON(w, http.StatusOK, compQuizCard)
		return
	}

	// The word candidate won (or nothing is present) — fall through to the word
	// serialisation below.
	if word == nil {
		writeError(w, http.StatusNotFound, "no words available")
		return
	}

	// Reciprocal of the component card's IsAlsoWord: flag word cards whose zh
	// text is also tracked as a hanzi component.
	isAlsoComponent, err := h.Store.IsComponentForUser(r.Context(), UserIDFromContext(r.Context()), word.Text)
	if err != nil {
		internalError(w, err)
		return
	}

	// Progressive mode: new words (total_attempts==0) are shown as introductions
	if progress.TotalAttempts == 0 {
		card := models.QuizCard{
			WordID:           word.ID,
			Mode:             models.ModeNewWord,
			Prompt:           word.Text,
			Pinyin:           fullPinyinForDisplay(word.Text, word.Pinyin),
			DueDate:          progress.DueDate,
			IntervalDays:     progress.IntervalDays,
			SessionExtension: sessionExtension,
			IsAlsoComponent:  isAlsoComponent,
		}
		card.Translations = map[string][]string{}
		card.TranslationsExtra = map[string][]string{}
		for _, lang := range langs {
			texts, extra, err := loadTranslationsForCard(r.Context(), h.Store, word.ID, derefPinyin(word.Pinyin), lang, userSettings, 0)
			if err != nil {
				writeError(w, http.StatusInternalServerError, err.Error())
				return
			}
			if len(texts) > 0 {
				card.Translations[lang] = texts
			}
			if len(extra) > 0 {
				card.TranslationsExtra[lang] = extra
			}
		}
		card.Traditional = traditionalForms(r.Context(), h.Store, userSettings, word.ID)[word.ID]
		writeJSON(w, http.StatusOK, card)
		return
	}

	mode := h.selectWordMode(r.Context(), *progress, requestedMode, userSettings, progCfg, nwCfg, randCfg)

	// mask_pinyin resolves to transl_to_zh with the pinyin hint forced on.
	forceMaskPinyin := mode == models.ModeMaskPinyin
	if forceMaskPinyin {
		mode = models.ModeTranslToZh
	}

	// zh_pinyin_to_transl requires pinyin; fall back if missing
	if mode == models.ModeZhPinyinToTransl && (word.Pinyin == nil || *word.Pinyin == "") {
		mode = models.ModeZhToTransl
	}

	card := models.QuizCard{
		WordID:           word.ID,
		Mode:             mode,
		Tier:             sm2.ClassifyTier(*progress).String(),
		DueDate:          progress.DueDate,
		IntervalDays:     progress.IntervalDays,
		LearningNewWord:  progress.LearningNewWord,
		SessionExtension: sessionExtension,
		IsAlsoComponent:  isAlsoComponent,
	}

	switch mode {
	case models.ModeTranslToZh, models.ModeVoiceToZh:
		// Load translations for ALL selected langs so the user sees every meaning as context.
		// voice_to_zh needs them for the voice-unavailable fallback (shown as
		// transl_to_zh) and the homophone screen (issue #571).
		translations := map[string][]string{}
		translationsExtra := map[string][]string{}
		for _, lang := range langs {
			// +1: this card's own prompt word is drawn from these translations
			// and then excluded from the displayed hint list (train-card.js), so
			// request one extra to keep "max shown" accurate post-exclusion.
			texts, extra, err := loadTranslationsForCard(r.Context(), h.Store, word.ID, derefPinyin(word.Pinyin), lang, userSettings, 1)
			if err != nil {
				writeError(w, http.StatusInternalServerError, err.Error())
				return
			}
			if len(texts) > 0 {
				translations[lang] = texts
			}
			if len(extra) > 0 {
				translationsExtra[lang] = extra
			}
		}
		// Use the first real translation (never a Bsp.:/CL:/ZEW: annotation,
		// issue #475) of the first selected lang with one as the prompt word.
		card.Prompt = firstPromptTranslation(langs, translations)
		if card.Prompt == "" {
			card.Mode = models.ModeZhToTransl
			card.Prompt = word.Text
			break
		}
		card.Translations = translations
		card.TranslationsExtra = translationsExtra
		card.ZhText = word.Text
		// Apply pinyin hint when the word is in the learning phase or mask_pinyin was requested.
		// Cycle mode skips the learning-phase hint: the user chose the step explicitly.
		// voice_to_zh never gets one: the audio is the question.
		if word.Pinyin != nil && mode == models.ModeTranslToZh {
			if forceMaskPinyin && !progress.LearningNewWord {
				// Tier-based mask_pinyin: always show a level-0 masked hint (first char of each syllable).
				if masked := sm2.MaskPinyin(*word.Pinyin, 0); masked != "" {
					card.Pinyin = &masked
				}
			} else if progress.LearningNewWord && requestedMode != models.ModeCycle {
				// Intro-phase: fade out hint as correct answers accumulate.
				if masked := sm2.MaskPinyin(*word.Pinyin, progress.TotalCorrect); masked != "" {
					card.Pinyin = &masked
				}
			}
		}
	case models.ModeZhToTransl, models.ModeZhToTranslNoSound, models.ModeVoiceToTransl:
		card.Prompt = word.Text
	case models.ModeZhPinyinToTransl:
		card.Prompt = word.Text
		card.Pinyin = word.Pinyin
	}
	if zhPromptModes[card.Mode] {
		card.Traditional = traditionalForms(r.Context(), h.Store, userSettings, word.ID)[word.ID]
	}

	writeJSON(w, http.StatusOK, card)
}

// Answer processes a submitted answer and updates SM-2 progress.
// componentDefinitionsForWord returns the component definitions (lang →
// definition) of a word's text when the user also has it as a component, or
// nil.
func (h *QuizHandler) componentDefinitionsForWord(ctx context.Context, zhText string, langs []string) (map[string]string, error) {
	userID := UserIDFromContext(ctx)
	isComponent, err := h.Store.IsComponentForUser(ctx, userID, zhText)
	if err != nil || !isComponent {
		return nil, err
	}
	return h.Store.GetComponentDefinitions(ctx, userID, zhText, langs)
}

// componentDefinitionsThatDiffer keeps the component definitions that have at
// least one meaning not in the word's translations of the same language.
func componentDefinitionsThatDiffer(defs map[string]string, translations map[string][]string) map[string]string {
	var out map[string]string
	for lang, def := range defs {
		for _, part := range strings.FieldsFunc(def, func(r rune) bool { return r == ';' || r == ',' }) {
			if strings.TrimSpace(part) != "" && !sm2.CheckAnswer(part, translations[lang]) {
				if out == nil {
					out = map[string]string{}
				}
				out[lang] = def
				break
			}
		}
	}
	return out
}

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
	validModes := map[string]bool{
		models.ModeTranslToZh:        true,
		models.ModeZhToTransl:        true,
		models.ModeZhPinyinToTransl:  true,
		models.ModeZhToTranslNoSound: true,
		models.ModeVoiceToTransl:     true,
		models.ModeVoiceToZh:         true,
	}
	if !validModes[req.Mode] {
		writeError(w, http.StatusBadRequest, "invalid mode")
		return
	}

	// Look up the zh word (word_id is always the zh word)
	zhWord, err := h.Store.GetWordByID(r.Context(), UserIDFromContext(r.Context()), req.WordID)
	if err != nil {
		internalError(w, err)
		return
	}
	if zhWord == nil {
		writeError(w, http.StatusNotFound, "word not found")
		return
	}

	userSettings, _ := h.Store.GetUserSettings(r.Context(), UserIDFromContext(r.Context()))

	langs := req.Langs
	if len(langs) == 0 {
		if userSettings != nil {
			langs = []string{userSettings.PrimaryLang}
		} else {
			langs = []string{"en"}
		}
	}
	var correctTexts []string
	switch req.Mode {
	case models.ModeTranslToZh, models.ModeVoiceToZh:
		correctTexts = []string{zhWord.ZhText}
	case models.ModeZhToTransl, models.ModeZhPinyinToTransl, models.ModeZhToTranslNoSound, models.ModeVoiceToTransl:
		for _, lang := range langs {
			transWords, err := h.Store.GetTranslationsForWord(r.Context(), req.WordID, lang)
			if err != nil {
				internalError(w, err)
				return
			}
			for _, tw := range transWords {
				correctTexts = append(correctTexts, tw.Text)
			}
		}
	}

	// With show_traditional on, the stored traditional forms of the word
	// count too ("為什麼 / 為甚麼" splits into its forms). The typed answer is
	// not converted for the check (issue #674).
	traditional := traditionalForms(r.Context(), h.Store, userSettings, req.WordID)[req.WordID]
	zhAnswerMode := req.Mode == models.ModeTranslToZh || req.Mode == models.ModeVoiceToZh
	acceptedTexts := correctTexts
	if zhAnswerMode && traditional != "" {
		acceptedTexts = append(slices.Clone(correctTexts), traditional)
	}
	correct := sm2.CheckAnswer(req.Answer, acceptedTexts)

	// A wrong traditional answer is converted to simplified, so that the
	// mix-up detection below finds the word it belongs to. The result still
	// shows what the user typed.
	typedAnswer := req.Answer
	if !correct && zhAnswerMode && userSettings != nil && userSettings.ShowTraditional {
		simplified, err := h.Store.ToSimplified(r.Context(), req.Answer, zhWord.ZhText)
		if err != nil {
			internalError(w, err)
			return
		}
		req.Answer = simplified
	}

	// A word that is also a component is trained as the word only, so it
	// accepts the component definitions too (issue #651).
	componentDefs, err := h.componentDefinitionsForWord(r.Context(), zhWord.ZhText, langs)
	if err != nil {
		internalError(w, err)
		return
	}
	if !correct && req.Mode != models.ModeTranslToZh && req.Mode != models.ModeVoiceToZh {
		for _, def := range componentDefs {
			if sm2.CheckComponentAnswer(req.Answer, def) {
				correct = true
				break
			}
		}
	}

	progress, err := h.Store.GetSM2Progress(r.Context(), req.WordID)
	if err != nil {
		internalError(w, err)
		return
	}
	if progress == nil {
		writeError(w, http.StatusNotFound, "progress not found")
		return
	}
	prevTier := sm2.ClassifyTier(*progress).String()

	// A word with no pending prev_state has not been answered wrong yet in
	// this encounter, so a correct answer now is "known" — correct on the
	// first try. Checked before UpdateSM2Progress so it reflects the state
	// coming into this answer, not any state this request is about to write.
	prevBeforeAnswer, prevErr := h.Store.GetSM2PrevState(r.Context(), req.WordID)
	if prevErr != nil {
		log.Printf("answer: GetSM2PrevState word %d: %v", req.WordID, prevErr)
	}
	firstTry := prevErr == nil && prevBeforeAnswer == nil

	updated := sm2.ProcessAnswer(*progress, correct)
	if correct && firstTry {
		updated.KnownCorrectCount++
	}
	// Lapse tracking judges the state coming into this answer (due, New
	// bucket, last attempt), not the state ProcessAnswer just computed.
	leechLapses := 0
	if !req.Drill {
		if reviewed, counted := sm2.RecordReview(*progress, correct, time.Now()); counted {
			updated.Lapses, updated.ConsecutiveLapses = reviewed.Lapses, reviewed.ConsecutiveLapses
			threshold := 5
			if userSettings != nil {
				threshold = userSettings.LeechThreshold
			}
			if !correct && threshold > 0 && updated.ConsecutiveLapses%threshold == 0 {
				leechLapses = updated.ConsecutiveLapses
			}
		}
	}
	graduated := progress.LearningNewWord && !updated.LearningNewWord

	if err := h.Store.UpdateSM2Progress(r.Context(), updated); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "word not found")
			return
		}
		internalError(w, err)
		return
	}

	ctx := r.Context()
	if err := h.Store.RecordAnswerTimestamps(ctx, req.WordID, correct); err != nil {
		log.Printf("answer: RecordAnswerTimestamps word %d: %v", req.WordID, err)
	}
	if correct {
		if err := h.Store.ClearSM2PrevState(ctx, req.WordID); err != nil {
			log.Printf("answer: ClearSM2PrevState word %d: %v", req.WordID, err)
		}
		// The encounter is resolved — any pinned cycle mode (see below) no
		// longer applies; the next question re-derives its position/bucket normally.
		if err := h.Store.ClearCyclePinMode(ctx, req.WordID); err != nil {
			log.Printf("answer: ClearCyclePinMode word %d: %v", req.WordID, err)
		}
		// A correctly-answered word leaves the difficult-words drill.
		if err := h.Store.ClearDrillFlag(ctx, req.WordID); err != nil {
			log.Printf("answer: ClearDrillFlag word %d: %v", req.WordID, err)
		}
	} else {
		if err := h.Store.SaveSM2PrevState(ctx, req.WordID, *progress); err != nil {
			log.Printf("answer: SaveSM2PrevState word %d: %v", req.WordID, err)
		}
		// Under advance-only-if-known/success, a wrong answer doesn't move the
		// cycle position counter, so pin the exact mode just shown — otherwise a
		// tier shift from this wrong answer could re-filter the cycle sequence
		// into a different mode next time (issue #400).
		if userSettings != nil && (userSettings.CycleAdvanceOnKnownOnly || userSettings.CycleAdvanceOnSuccessOnly) {
			if err := h.Store.SaveCyclePinMode(ctx, req.WordID, req.Mode); err != nil {
				log.Printf("answer: SaveCyclePinMode word %d: %v", req.WordID, err)
			}
		}
	}

	if !req.Drill {
		if buckets := answerBuckets(req.Mode, req.PinyinSeen, req.AudioPlayed, req.PlayPressed, zhWord, userSettings); len(buckets) > 0 {
			if err := h.Store.RecordAnswerBuckets(ctx, UserIDFromContext(ctx), req.WordID, buckets, correct); err != nil {
				log.Printf("answer: RecordAnswerBuckets word %d: %v", req.WordID, err)
			}
		}
	}

	sessionStreak, err := h.Store.RecordDailyStat(r.Context(), UserIDFromContext(r.Context()), correct)
	if err != nil {
		log.Printf("answer: RecordDailyStat user %d: %v", UserIDFromContext(r.Context()), err)
	}

	resultTranslations, resultTranslationsExtra, err := loadTranslationsForResult(r.Context(), h.Store, req.WordID, derefPinyin(zhWord.Pinyin), zhWord.Translations, userSettings)
	if err != nil {
		internalError(w, err)
		return
	}

	resp := models.AnswerResponse{
		Correct:           correct,
		YourAnswer:        typedAnswer,
		CorrectAnswers:    correctTexts,
		ZhText:            zhWord.ZhText,
		Pinyin:            zhWord.Pinyin,
		Translations:      resultTranslations,
		TranslationsExtra: resultTranslationsExtra,
		NextDue:           updated.DueDate,
		IntervalDays:      updated.IntervalDays,
		TotalCorrect:      updated.TotalCorrect,
		TotalAttempts:     updated.TotalAttempts,
		StreakBonus:       updated.StreakBonus,
		Repetitions:       updated.Repetitions,
		GraduateReps:      sm2.LearningGraduateReps,
		LearningNewWord:   updated.LearningNewWord,
		Graduated:         graduated,
		LeechLapses:       leechLapses,
		NeedsReview:       zhWord.NeedsReview,
	}
	resp.ComponentDefinitions = componentDefinitionsThatDiffer(componentDefs, zhWord.Translations)

	if sceneText, err := h.Store.GetHMMSceneText(r.Context(), req.WordID); err != nil {
		log.Printf("answer: GetHMMSceneText word %d: %v", req.WordID, err)
	} else {
		resp.SceneText = sceneText
	}

	resp.Tier = sm2.ClassifyTier(updated).String()
	if prevTier != "" && prevTier != resp.Tier {
		resp.PrevTier = prevTier
	}
	if correct && sessionStreak > 1 {
		resp.SessionStreak = sessionStreak
	}

	if !correct {
		userID := UserIDFromContext(r.Context())
		confusedWithID, found, err := h.Store.DetectConfusion(r.Context(), userID, req.WordID, req.Answer, req.Mode, langs)
		if err == nil && found {
			_ = h.Store.UpsertConfusion(r.Context(), userID, req.WordID, confusedWithID, req.Mode)
			confusions, err := h.Store.GetConfusionDetail(r.Context(), userID, req.WordID, confusedWithID, req.Mode, langs)
			if err == nil && confusions != nil {
				// Cap the "belongs to" mismatch box's translations the same
				// way as the main result box (issue #431/#432/#433).
				if shown, extra, capErr := loadTranslationsForResult(r.Context(), h.Store, confusions.ConfusedWithID, derefPinyin(confusions.ConfusedWithPinyin), confusions.ConfusedWithTranslations, userSettings); capErr == nil {
					confusions.ConfusedWithTranslations = shown
					confusions.ConfusedWithTranslationsExtra = extra
				}
				resp.ConfusedWith = confusions
				// A meaning of a word with the same sound (issue #624).
				if req.Mode == models.ModeVoiceToTransl {
					resp.Homophone = sm2.SamePinyin(derefPinyin(confusions.ConfusedWithPinyin), derefPinyin(zhWord.Pinyin))
				}
			}
			if req.Mode == models.ModeTranslToZh {
				if shared, shareErr := h.Store.SharedTranslation(r.Context(), req.WordID, confusedWithID, langs); shareErr == nil && shared != "" {
					resp.Ambiguous = true
					resp.AmbiguousMeaning = shared
				}
			}
		}

		if req.Mode == models.ModeTranslToZh {
			pinyin, _ := h.Store.GetPinyinByZhText(r.Context(), UserIDFromContext(r.Context()), req.Answer)
			resp.UserAnswerPinyin = pinyin
		}
		if req.Mode == models.ModeVoiceToZh {
			resp.Homophone = h.isHomophone(r.Context(), req.Answer, derefPinyin(zhWord.Pinyin))
			// One other character with the same sound, e.g. 他 for 她 (issue #628).
			if typed, want, ok := sm2.OneCharDiff(req.Answer, zhWord.ZhText); ok && !resp.Homophone {
				resp.Homophone = h.isHomophone(r.Context(), typed, h.zhPinyin(r.Context(), want))
			}
		}
		if req.Mode == models.ModeVoiceToTransl && !resp.Homophone {
			resp.Homophone = h.isOneWordHomophone(r.Context(), req.Answer, correctTexts, derefPinyin(zhWord.Pinyin))
		}
	}
	resp.Traditional = traditional
	if resp.ConfusedWith != nil {
		addConfusionTraditional(r.Context(), h.Store, userSettings, []*models.ConfusionDetail{resp.ConfusedWith})
	}

	writeJSON(w, http.StatusOK, resp)
}

// selectWordMode picks the quiz direction for a seen zh word: the new-word
// ladder, a fixed mode, Progressive, Cycle (with the mode pinned by a wrong
// answer) or Random. Word cards and sentence cards share it (issue #626).
func (h *QuizHandler) selectWordMode(ctx context.Context, progress models.SM2Progress, requestedMode string, userSettings *models.UserSettings, progCfg sm2.ProgressiveModeConfig, nwCfg sm2.NewWordModeConfig, randCfg sm2.RandomModeConfig) string {
	var mode string
	if progress.LearningNewWord {
		// The new-word introduction phase always follows the configured
		// new_word_mode_0/1/2 ladder, regardless of the user's overall training
		// mode (fixed mode, progressive, cycle, ...) — issue #435.
		mode = sm2.SelectNewWordMode(progress.TotalCorrect, nwCfg)
	} else {
		switch requestedMode {
		case models.ModeTranslToZh, models.ModeZhToTransl, models.ModeZhPinyinToTransl, models.ModeMaskPinyin, models.ModeZhToTranslNoSound, models.ModeVoiceToTransl, models.ModeVoiceToZh:
			mode = requestedMode
		case models.ModeProgressive:
			mode = sm2.SelectProgressiveMode(progress.TotalCorrect, progress.TotalAttempts, progress.StreakBonus, progCfg)
		case models.ModeCycle:
			// Under advance-only-if-known/success, a wrong answer leaves the cycle
			// position counter unchanged but can still shift the word's accuracy-tier
			// bucket, which would otherwise re-filter the configured sequence into a
			// different mode at the same position. Pin to the exact mode last shown
			// (set by Answer on a wrong submission, cleared once the position actually
			// advances) so the unresolved encounter keeps repeating the same question.
			var pinnedMode string
			if userSettings != nil && (userSettings.CycleAdvanceOnKnownOnly || userSettings.CycleAdvanceOnSuccessOnly) {
				var err error
				pinnedMode, err = h.Store.GetCyclePinMode(ctx, progress.WordID)
				if err != nil {
					log.Printf("quiz next: GetCyclePinMode word %d: %v", progress.WordID, err)
					pinnedMode = ""
				}
			}
			if pinnedMode != "" {
				mode = pinnedMode
			} else {
				seqStr := sm2.DefaultCycleSequence
				if userSettings != nil && userSettings.CycleSequence != "" {
					seqStr = userSettings.CycleSequence
				}
				cycleCounter := progress.TotalAttempts
				if userSettings != nil && userSettings.CycleAdvanceOnKnownOnly {
					cycleCounter = progress.KnownCorrectCount
				} else if userSettings != nil && userSettings.CycleAdvanceOnSuccessOnly {
					cycleCounter = progress.TotalCorrect
				}
				bucket := sm2.ClassifyTier(progress).BucketKey()
				mode = sm2.SelectCycleMode(cycleCounter, sm2.ParseCycleSequence(seqStr), bucket, randCfg)
			}
		default:
			bucket := sm2.ClassifyTier(progress).BucketKey()
			mode = sm2.SelectMode(bucket, randCfg)
		}
	}
	return mode
}

// isHomophone reports whether the typed hanzi has the same pinyin and tones
// as wordPinyin. The typed word's pinyin comes from the user's own words, else
// from the dictionary (issue #571).
func (h *QuizHandler) isHomophone(ctx context.Context, answer, wordPinyin string) bool {
	if answer == "" || wordPinyin == "" {
		return false
	}
	return sm2.SamePinyin(h.zhPinyin(ctx, answer), wordPinyin)
}

// zhPinyin returns the pinyin of the hanzi text from the user's own words, else
// from the dictionary, or "" when neither has it.
func (h *QuizHandler) zhPinyin(ctx context.Context, text string) string {
	if p, err := h.Store.GetPinyinByZhText(ctx, UserIDFromContext(ctx), text); err != nil {
		log.Printf("answer: GetPinyinByZhText %q: %v", text, err)
	} else if p != nil {
		return *p
	}
	p, err := h.Store.LookupPinyin(ctx, text)
	if err != nil {
		log.Printf("answer: LookupPinyin %q: %v", text, err)
	}
	return p
}

// isOneWordHomophone reports whether the typed meaning differs from one of the
// correct translations in exactly one word, and the typed and the correct word
// are translations of the user's words with the same pinyin and tones, e.g.
// "he has a child" for "she has a child" (他/她 tā, issue #628). That pinyin
// must be part of the card's pinyin, so a word that only shares a meaning with
// the card does not count (issue #655).
func (h *QuizHandler) isOneWordHomophone(ctx context.Context, answer string, translations []string, cardPinyin string) bool {
	pairs := sm2.OneWordDiffs(answer, translations)
	if len(pairs) == 0 {
		return false
	}
	var texts []string
	for _, p := range pairs {
		texts = append(texts, p[0], p[1])
	}
	pinyins, err := h.Store.TranslationPinyins(ctx, UserIDFromContext(ctx), texts)
	if err != nil {
		log.Printf("answer: TranslationPinyins: %v", err)
		return false
	}
	for _, p := range pairs {
		for _, typed := range pinyins[p[0]] {
			for _, want := range pinyins[p[1]] {
				if sm2.SamePinyin(typed, want) && sm2.PinyinInCard(want, cardPinyin) {
					return true
				}
			}
		}
	}
	return false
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
	validModes := map[string]bool{
		models.ModeTranslToZh:        true,
		models.ModeZhToTransl:        true,
		models.ModeZhPinyinToTransl:  true,
		models.ModeZhToTranslNoSound: true,
		models.ModeVoiceToTransl:     true,
		models.ModeVoiceToZh:         true,
	}
	if !validModes[req.Mode] && req.Mode != "" {
		writeError(w, http.StatusBadRequest, "invalid mode")
		return
	}

	ctx := r.Context()
	userID := UserIDFromContext(ctx)

	zhWord, err := h.Store.GetWordByID(ctx, userID, req.WordID)
	if err != nil {
		internalError(w, err)
		return
	}
	if zhWord == nil {
		writeError(w, http.StatusNotFound, "word not found")
		return
	}

	userSettings, _ := h.Store.GetUserSettings(ctx, userID)

	prev, err := h.Store.GetSM2PrevState(ctx, req.WordID)
	if err != nil {
		internalError(w, err)
		return
	}
	if prev == nil {
		writeError(w, http.StatusNotFound, "no pending accept-correct for this word")
		return
	}

	updated := sm2.ProcessAnswer(*prev, true)
	graduated := prev.LearningNewWord && !updated.LearningNewWord
	// prev holds the lapse counters from before the wrong answer. If that
	// answer counted a lapse, the accepted answer replaces it as a correct
	// review, which also ends the run of consecutive lapses.
	if cur, err := h.Store.GetSM2Progress(ctx, req.WordID); err == nil && cur != nil && cur.Lapses > prev.Lapses {
		updated.ConsecutiveLapses = 0
	}

	if err := h.Store.UpdateSM2Progress(ctx, updated); err != nil {
		internalError(w, err)
		return
	}
	_ = h.Store.RecordAnswerTimestamps(ctx, req.WordID, true)
	_ = h.Store.ClearSM2PrevState(ctx, req.WordID)
	// Accepting a typo as correct resolves the encounter, same as a correct answer.
	_ = h.Store.ClearCyclePinMode(ctx, req.WordID)
	// Accepting a typo as correct also retires the word from the difficult drill.
	_ = h.Store.ClearDrillFlag(ctx, req.WordID)

	if !req.Drill {
		if buckets := answerBuckets(req.Mode, req.PinyinSeen, req.AudioPlayed, req.PlayPressed, zhWord, userSettings); len(buckets) > 0 {
			if err := h.Store.AcceptAnswerBuckets(ctx, userID, req.WordID, buckets); err != nil {
				log.Printf("accept-correct: AcceptAnswerBuckets word %d: %v", req.WordID, err)
			}
		}
	}

	sessionStreak, _ := h.Store.AcceptDailyStat(ctx, userID)

	langs := req.Langs
	if len(langs) == 0 {
		if userSettings != nil {
			langs = []string{userSettings.PrimaryLang}
		} else {
			langs = []string{"en"}
		}
	}
	var correctTexts []string
	switch req.Mode {
	case models.ModeTranslToZh, models.ModeVoiceToZh:
		correctTexts = []string{zhWord.ZhText}
	default:
		for _, lang := range langs {
			transWords, err := h.Store.GetTranslationsForWord(ctx, req.WordID, lang)
			if err != nil {
				internalError(w, err)
				return
			}
			for _, tw := range transWords {
				correctTexts = append(correctTexts, tw.Text)
			}
		}
	}

	acceptResultTranslations, acceptResultTranslationsExtra, err := loadTranslationsForResult(ctx, h.Store, req.WordID, derefPinyin(zhWord.Pinyin), zhWord.Translations, userSettings)
	if err != nil {
		internalError(w, err)
		return
	}

	resp := models.AnswerResponse{
		Correct:           true,
		CorrectAnswers:    correctTexts,
		ZhText:            zhWord.ZhText,
		Pinyin:            zhWord.Pinyin,
		Translations:      acceptResultTranslations,
		TranslationsExtra: acceptResultTranslationsExtra,
		NextDue:           updated.DueDate,
		IntervalDays:      updated.IntervalDays,
		TotalCorrect:      updated.TotalCorrect,
		TotalAttempts:     updated.TotalAttempts,
		StreakBonus:       updated.StreakBonus,
		Repetitions:       updated.Repetitions,
		GraduateReps:      sm2.LearningGraduateReps,
		LearningNewWord:   updated.LearningNewWord,
		Graduated:         graduated,
	}
	if sessionStreak > 1 {
		resp.SessionStreak = sessionStreak
	}
	resp.SceneText, _ = h.Store.GetHMMSceneText(ctx, req.WordID)
	writeJSON(w, http.StatusOK, resp)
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
	maxNew := h.MaxNewPerDay
	userSettings, _ := h.Store.GetUserSettings(r.Context(), userID)
	if userSettings != nil && h.MaxNewPerDay > 0 && userSettings.MaxNewWordsPerDay >= 1 {
		maxNew = userSettings.MaxNewWordsPerDay
	}
	h.mu.Lock()
	cap := maxNew
	if h.capResetDate == time.Now().Format("2006-01-02") {
		extra := maxNew
		if extra < 1 {
			extra = 1
		}
		cap = h.newCapBase + extra
	}
	h.mu.Unlock()

	_, _, newToday, err := h.Store.GetStats(r.Context(), userID, nil, "")
	if err != nil {
		internalError(w, err)
		return
	}
	remaining := cap - newToday
	if remaining < 0 {
		remaining = 0
	}
	count := req.Count
	if count > remaining {
		count = remaining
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
		_, _, newToday, err := h.Store.GetStats(r.Context(), UserIDFromContext(r.Context()), nil, "")
		if err == nil {
			h.mu.Lock()
			h.capResetDate = time.Now().Format("2006-01-02")
			h.newCapBase = newToday
			h.mu.Unlock()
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
