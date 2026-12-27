package handlers

import (
	"context"
	"log"
	"math/rand"
	"net/http"
	"strconv"
	"strings"
	"vocabulary_trainer/db"
	"vocabulary_trainer/models"
	"vocabulary_trainer/sm2"
)

// nextRequest is a request for the next card: the query parameters and the
// settings of the user.
type nextRequest struct {
	settings *models.UserSettings // nil when they could not be loaded
	mode     string               // the training mode, a fixed mode or e.g. "cycle"
	langs    []string
	tags     []string
	bucket   string
	skipNew  bool
	// drill serves only the flagged difficult words, by due date and without
	// the filters. Sentence, mnemonic and component cards are not part of it.
	drill             bool
	mnemonics         bool
	components        bool
	excludeIDs        []int64 // words answered a moment ago
	excludeComponents []string
}

func (h *QuizHandler) parseNextRequest(r *http.Request) nextRequest {
	query := r.URL.Query()
	q := nextRequest{
		mode:    query.Get("mode"),
		bucket:  query.Get("bucket"),
		skipNew: query.Get("skip_new") == "true",
		drill:   query.Get("difficult") == "true",
	}
	q.mnemonics = query.Get("mnemonics") != "false" && !q.drill
	q.components = query.Get("trainComponents") == "1" && !q.drill

	primaryLang := "en"
	q.settings, _ = h.Store.GetUserSettings(r.Context(), UserIDFromContext(r.Context()))
	if q.settings != nil {
		primaryLang = q.settings.PrimaryLang
	}
	q.langs = parseLangs(r, primaryLang)

	if t := query.Get("tags"); t != "" {
		q.tags = strings.Split(t, ",")
	}
	for _, part := range strings.Split(query.Get("exclude"), ",") {
		if id, err := strconv.ParseInt(strings.TrimSpace(part), 10, 64); err == nil && id > 0 {
			q.excludeIDs = append(q.excludeIDs, id)
		}
	}
	for _, part := range strings.Split(query.Get("exclude_components"), ",") {
		if part = strings.TrimSpace(part); part != "" {
			q.excludeComponents = append(q.excludeComponents, part)
		}
	}
	return q
}

// shownError is an error of Next whose text is in the response. The text of
// all other errors is only in the log.
type shownError struct{ error }

func writeNextError(w http.ResponseWriter, err error) {
	if shown, ok := err.(shownError); ok {
		writeError(w, http.StatusInternalServerError, shown.Error())
		return
	}
	internalError(w, err)
}

// sentenceCard returns a sentence fill-in-the-blank card, or nil for one of
// the other cards. When the user turned these cards on, the ratio from the
// settings decides by chance whether to look for one. A sentence card uses the
// SM-2 progress of the blanked word and comes before all other cards, also
// when these are due earlier.
func (h *QuizHandler) sentenceCard(ctx context.Context, q nextRequest) (*models.QuizCard, error) {
	if q.drill || q.settings == nil || !q.settings.SentenceBlankEnabled ||
		rand.Intn(100) >= q.settings.SentenceBlankRatio {
		return nil, nil
	}
	card, err := h.Store.NextSentenceBlankCard(ctx, UserIDFromContext(ctx), q.langs, q.tags, q.bucket, func(p models.SM2Progress) string {
		return h.selectWordMode(ctx, q, p)
	})
	if err != nil || card == nil {
		return nil, err
	}
	if !q.settings.SentenceHighlightEnabled {
		card.SentenceContextHighlight = ""
	}
	return card, nil
}

// selectCard returns the word, mnemonic or component with the earliest due
// date, or false when there is none.
func (h *QuizHandler) selectCard(ctx context.Context, q nextRequest) (CardCandidate, bool, error) {
	userID := UserIDFromContext(ctx)
	word, err := h.nextWord(ctx, q)
	if err != nil {
		return CardCandidate{}, false, err
	}
	// At the same due date the first one wins (see SelectNextCard).
	candidates := []CardCandidate{word}
	if q.mnemonics {
		hc, _, err := h.Store.GetNextDueHMMCard(ctx, userID, nil)
		if err != nil {
			return CardCandidate{}, false, shownError{err}
		}
		if hc != nil {
			candidates = append(candidates, CardCandidate{Kind: cardHMM, Present: true, DueDate: hc.DueDate, HMM: hc})
		}
	}
	if q.components {
		cc, err := h.Store.GetNextComponentCard(ctx, userID, q.langs, q.excludeComponents)
		if err != nil {
			return CardCandidate{}, false, shownError{err}
		}
		if cc != nil {
			comp := &componentCard{
				Character:   cc.Character,
				Pinyin:      cc.Pinyin,
				DueDate:     db.ParseDateTime(cc.Progress.DueDate),
				IsNew:       cc.Progress.FirstSeenDate == nil,
				Definitions: cc.Definitions,
			}
			candidates = append(candidates, CardCandidate{Kind: cardComponent, Present: true, DueDate: comp.DueDate, Component: comp})
		}
	}
	best, ok := SelectNextCard(candidates)
	return best, ok, nil
}

// nextWord returns the next word of the drill or of the normal training. The
// candidate is not present when there is no word.
func (h *QuizHandler) nextWord(ctx context.Context, q nextRequest) (CardCandidate, error) {
	userID := UserIDFromContext(ctx)
	c := CardCandidate{Kind: cardWord}
	var err error
	if q.drill {
		c.Word, c.WordProgress, err = h.Store.GetNextDrillCard(ctx, userID)
	} else {
		allowNew := false
		if !q.skipNew {
			pacing, err := h.Store.NewWordPacing(ctx, userID, q.tags)
			if err != nil {
				return c, err
			}
			allowNew = pacing.Block == ""
		}
		// Opt-in (default): GetNextCard may serve a word that is not due today,
		// so that a just-answered word does not come again at once.
		allowSessionExtension := q.settings == nil || q.settings.ExtendSessionWithExtraWords
		c.Word, c.WordProgress, c.SessionExtension, err = h.Store.GetNextCard(ctx, userID, q.tags, q.bucket, allowNew, q.excludeIDs, allowSessionExtension)
	}
	if err != nil {
		return c, err
	}
	if c.Word != nil {
		c.Present = true
		c.DueDate = c.WordProgress.DueDate
	}
	return c, nil
}

// buildCard builds the response for the selected card.
func (h *QuizHandler) buildCard(ctx context.Context, q nextRequest, c CardCandidate) (*models.QuizCard, error) {
	switch c.Kind {
	case cardHMM:
		return &models.QuizCard{
			CardType:     "hmm",
			EntityType:   c.HMM.EntityType,
			EntityKey:    c.HMM.EntityKey,
			Prompt:       c.HMM.Prompt,
			Category:     c.HMM.Category,
			Hint:         c.HMM.Hint,
			DueDate:      c.HMM.DueDate,
			IntervalDays: c.HMM.IntervalDays,
		}, nil
	case cardComponent:
		return h.buildComponentCard(ctx, c.Component)
	}
	// Reciprocal of the component card's IsAlsoWord: flag word cards whose zh
	// text is also tracked as a hanzi component.
	isAlsoComponent, err := h.Store.IsComponentForUser(ctx, UserIDFromContext(ctx), c.Word.Text)
	if err != nil {
		return nil, err
	}
	card := &models.QuizCard{
		WordID:           c.Word.ID,
		DueDate:          c.WordProgress.DueDate,
		IntervalDays:     c.WordProgress.IntervalDays,
		SessionExtension: c.SessionExtension,
		IsAlsoComponent:  isAlsoComponent,
	}
	if c.WordProgress.TotalAttempts == 0 {
		err = h.fillNewWordCard(ctx, q, c.Word, card)
	} else {
		err = h.fillWordCard(ctx, q, c.Word, *c.WordProgress, card)
	}
	if err != nil {
		return nil, err
	}
	if isAlsoComponent && card.Mode == models.ModeNewWord {
		card.ComponentDefinitions, err = h.Store.GetComponentDefinitions(ctx, UserIDFromContext(ctx), c.Word.Text, q.langs)
		if err != nil {
			return nil, err
		}
	}
	if zhPromptModes[card.Mode] {
		card.Traditional = traditionalForms(ctx, h.Store, q.settings, c.Word.ID)[c.Word.ID]
	}
	return card, nil
}

func (h *QuizHandler) buildComponentCard(ctx context.Context, c *componentCard) (*models.QuizCard, error) {
	isAlsoWord, err := h.Store.IsZhWordForUser(ctx, UserIDFromContext(ctx), c.Character)
	if err != nil {
		return nil, err
	}
	card := &models.QuizCard{
		CardType:    "component",
		Prompt:      c.Character,
		DueDate:     c.DueDate,
		IsNew:       c.IsNew,
		Definitions: c.Definitions,
		IsAlsoWord:  isAlsoWord,
	}
	if c.Pinyin != "" {
		card.Pinyin = &c.Pinyin
	}
	return card, nil
}

// fillNewWordCard makes card the introduction of a word without an answer.
func (h *QuizHandler) fillNewWordCard(ctx context.Context, q nextRequest, word *models.Word, card *models.QuizCard) error {
	card.Mode = models.ModeNewWord
	card.Prompt = word.Text
	card.Pinyin = fullPinyinForDisplay(word.Text, word.Pinyin)
	var err error
	card.Translations, card.TranslationsExtra, err = h.cardTranslations(ctx, q, word, 0)
	return err
}

// fillWordCard makes card a question about a word, in the mode that
// selectWordMode picks.
func (h *QuizHandler) fillWordCard(ctx context.Context, q nextRequest, word *models.Word, progress models.SM2Progress, card *models.QuizCard) error {
	card.Mode = h.selectWordMode(ctx, q, progress)
	card.Tier = sm2.ClassifyTier(progress).String()
	card.LearningNewWord = progress.LearningNewWord

	// mask_pinyin resolves to transl_to_zh with the pinyin hint forced on.
	forceMaskPinyin := card.Mode == models.ModeMaskPinyin
	if forceMaskPinyin {
		card.Mode = models.ModeTranslToZh
	}
	// zh_pinyin_to_transl requires pinyin; fall back if missing
	if card.Mode == models.ModeZhPinyinToTransl && derefPinyin(word.Pinyin) == "" {
		card.Mode = models.ModeZhToTransl
	}

	switch card.Mode {
	case models.ModeTranslToZh, models.ModeVoiceToZh:
		// Load translations for ALL selected langs so the user sees every meaning as context.
		// voice_to_zh needs them for the voice-unavailable fallback (shown as
		// transl_to_zh) and the homophone screen (issue #571).
		// +1: this card's own prompt word is drawn from these translations
		// and then excluded from the displayed hint list (train-card.js), so
		// request one extra to keep "max shown" accurate post-exclusion.
		translations, extra, err := h.cardTranslations(ctx, q, word, 1)
		if err != nil {
			return err
		}
		// Use the first real translation (never a Bsp.:/CL:/ZEW: annotation,
		// issue #475) of the first selected lang with one as the prompt word.
		card.Prompt = firstPromptTranslation(q.langs, translations)
		if card.Prompt == "" {
			card.Mode = models.ModeZhToTransl
			card.Prompt = word.Text
			break
		}
		card.Translations = translations
		card.TranslationsExtra = extra
		card.ZhText = word.Text
		// voice_to_zh never gets a pinyin hint: the audio is the question.
		if card.Mode == models.ModeTranslToZh {
			card.Pinyin = pinyinHint(q, word, progress, forceMaskPinyin)
		}
	case models.ModeZhToTransl, models.ModeZhToTranslNoSound, models.ModeVoiceToTransl:
		card.Prompt = word.Text
	case models.ModeZhPinyinToTransl:
		card.Prompt = word.Text
		card.Pinyin = word.Pinyin
	}
	return nil
}

// pinyinHint returns the masked pinyin of a transl_to_zh card, or nil. There
// is a hint when the word is in the learning phase or when the mode is
// mask_pinyin.
func pinyinHint(q nextRequest, word *models.Word, progress models.SM2Progress, forceMaskPinyin bool) *string {
	var masked string
	switch {
	case forceMaskPinyin && !progress.LearningNewWord:
		// Tier-based mask_pinyin: always show a level-0 masked hint (first char of each syllable).
		masked = sm2.MaskPinyin(derefPinyin(word.Pinyin), 0)
	case progress.LearningNewWord && q.mode != models.ModeCycle:
		// Intro-phase: fade out hint as correct answers accumulate.
		// Cycle mode skips the learning-phase hint: the user chose the step explicitly.
		masked = sm2.MaskPinyin(derefPinyin(word.Pinyin), progress.TotalCorrect)
	}
	if masked == "" {
		return nil
	}
	return &masked
}

// cardTranslations returns the translations of a word card in the languages of
// the request. For extraSlots see loadTranslationsForCard.
func (h *QuizHandler) cardTranslations(ctx context.Context, q nextRequest, word *models.Word, extraSlots int) (shown, extra map[string][]string, err error) {
	shown = map[string][]string{}
	extra = map[string][]string{}
	for _, lang := range q.langs {
		texts, extraTexts, err := loadTranslationsForCard(ctx, h.Store, word.ID, derefPinyin(word.Pinyin), lang, q.settings, extraSlots)
		if err != nil {
			return nil, nil, shownError{err}
		}
		if len(texts) > 0 {
			shown[lang] = texts
		}
		if len(extraTexts) > 0 {
			extra[lang] = extraTexts
		}
	}
	return shown, extra, nil
}

// selectWordMode picks the quiz direction for a seen zh word: the new-word
// ladder, a fixed mode, Progressive, Cycle (with the mode pinned by a wrong
// answer) or Random. Word cards and sentence cards share it (issue #626).
func (h *QuizHandler) selectWordMode(ctx context.Context, q nextRequest, progress models.SM2Progress) string {
	progCfg := sm2.DefaultProgressiveModeConfig()
	nwCfg := sm2.DefaultNewWordModeConfig()
	var randCfg sm2.RandomModeConfig
	if q.settings != nil {
		progCfg = q.settings.QuizConfig()
		nwCfg = q.settings.NewWordConfig()
		randCfg = q.settings.RandomModeConfig()
	}
	if progress.LearningNewWord {
		// The new-word introduction phase always follows the configured
		// new_word_mode_0/1/2 ladder, regardless of the user's overall training
		// mode (fixed mode, progressive, cycle, ...) — issue #435.
		return sm2.SelectNewWordMode(progress.TotalCorrect, nwCfg)
	}
	switch q.mode {
	case models.ModeTranslToZh, models.ModeZhToTransl, models.ModeZhPinyinToTransl, models.ModeMaskPinyin, models.ModeZhToTranslNoSound, models.ModeVoiceToTransl, models.ModeVoiceToZh:
		return q.mode
	case models.ModeProgressive:
		return sm2.SelectProgressiveMode(progress.TotalCorrect, progress.TotalAttempts, progress.StreakBonus, progCfg)
	case models.ModeCycle:
		return h.selectCycleMode(ctx, q.settings, progress, randCfg)
	}
	return sm2.SelectMode(sm2.ClassifyTier(progress).BucketKey(), randCfg)
}

// selectCycleMode returns the mode at the word's position in the cycle
// sequence of the user.
func (h *QuizHandler) selectCycleMode(ctx context.Context, settings *models.UserSettings, progress models.SM2Progress, randCfg sm2.RandomModeConfig) string {
	sequence := sm2.DefaultCycleSequence
	position := progress.TotalAttempts
	if settings != nil {
		if settings.CycleSequence != "" {
			sequence = settings.CycleSequence
		}
		if settings.CycleAdvanceOnKnownOnly {
			position = progress.KnownCorrectCount
		} else if settings.CycleAdvanceOnSuccessOnly {
			position = progress.TotalCorrect
		}
		// Under advance-only-if-known/success, a wrong answer leaves the cycle
		// position counter unchanged but can still shift the word's accuracy-tier
		// bucket, which would otherwise re-filter the configured sequence into a
		// different mode at the same position. Pin to the exact mode last shown
		// (set by Answer on a wrong submission, cleared once the position actually
		// advances) so the unresolved encounter keeps repeating the same question.
		if settings.CycleAdvanceOnKnownOnly || settings.CycleAdvanceOnSuccessOnly {
			pinnedMode, err := h.Store.GetCyclePinMode(ctx, progress.WordID)
			if err != nil {
				log.Printf("quiz next: GetCyclePinMode word %d: %v", progress.WordID, err)
			} else if pinnedMode != "" {
				return pinnedMode
			}
		}
	}
	return sm2.SelectCycleMode(position, sm2.ParseCycleSequence(sequence), sm2.ClassifyTier(progress).BucketKey(), randCfg)
}
