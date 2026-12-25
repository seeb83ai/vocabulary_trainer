package handlers

import (
	"encoding/json"
	"log"
	"net/http"
	"strings"
	"vocabulary_trainer/db"
	"vocabulary_trainer/llm"
	"vocabulary_trainer/models"
	"vocabulary_trainer/sm2"
)

// SettingsHandler serves GET/PATCH /api/settings and PUT /api/settings/api-keys.
type SettingsHandler struct {
	store  settingsStore
	secret []byte
	// LLMAllowedHosts (LLM_ALLOWED_HOSTS) lists the non-public host:port
	// endpoints users may set as their local LLM URL.
	LLMAllowedHosts llm.AllowedHosts
	// UserLocalLLM (LLM_USER_LOCAL_ENABLED) lets users select the "local"
	// LLM provider. Off by default: the server would send requests to a URL
	// that the user chooses.
	UserLocalLLM bool
}

// NewSettingsHandler creates a SettingsHandler.
func NewSettingsHandler(store *db.Store, secret []byte) *SettingsHandler {
	return &SettingsHandler{store: store, secret: secret}
}

// Get handles GET /api/settings.
func (h *SettingsHandler) Get(w http.ResponseWriter, r *http.Request) {
	userID := UserIDFromContext(r.Context())
	st, salt, deeplEnc, llmEnc, err := h.store.GetUserSettingsRaw(r.Context(), userID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	h.populateMaskedKeys(st, salt, deeplEnc, llmEnc, r)
	st.LLMLocalAllowed = h.UserLocalLLM
	if st.TraditionalAvailable, err = h.store.HasTraditionalData(r.Context()); err != nil {
		internalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

// Patch handles PATCH /api/settings — updates language prefs and quiz mode settings.
// Fields that the body omits keep their stored value.
func (h *SettingsHandler) Patch(w http.ResponseWriter, r *http.Request) {
	var req struct {
		PrimaryLang                      string   `json:"primary_lang"`
		SecondaryLang                    string   `json:"secondary_lang"`
		ProgNew                          string   `json:"prog_new"`
		ProgTierStruggling               string   `json:"prog_tier_struggling"`
		ProgTierLearning                 string   `json:"prog_tier_learning"`
		ProgTierPracticing               string   `json:"prog_tier_practicing"`
		ProgTierMastered                 string   `json:"prog_tier_mastered"`
		NewWordMode0                     string   `json:"new_word_mode_0"`
		NewWordMode1                     string   `json:"new_word_mode_1"`
		NewWordMode2                     string   `json:"new_word_mode_2"`
		CycleSequence                    string   `json:"cycle_sequence"`
		CycleAdvanceOnSuccessOnly        bool     `json:"cycle_advance_on_success_only"`
		CycleAdvanceOnKnownOnly          bool     `json:"cycle_advance_on_known_only"`
		NewWordRequireZh                 bool     `json:"new_word_require_zh"`
		NewWordRequireTrans              bool     `json:"new_word_require_trans"`
		AcceptCorrectMode                string   `json:"accept_correct_mode"`
		MaxNewWordsPerDay                *int     `json:"max_new_words_per_day"`
		NewWordCooldownMinutes           int      `json:"new_word_cooldown_minutes"`
		SkipNewWordsVisible              bool     `json:"skip_new_words_visible"`
		ExtendSessionWithExtraWords      bool     `json:"extend_session_with_extra_words"`
		BaselineDueTodayEnabled          bool     `json:"baseline_due_today_enabled"`
		BaselineDueTodayValue            int      `json:"baseline_due_today_value"`
		BaselineStrugglingEnabled        bool     `json:"baseline_struggling_enabled"`
		BaselineStrugglingValue          int      `json:"baseline_struggling_value"`
		BaselineLearningEnabled          bool     `json:"baseline_learning_enabled"`
		BaselineLearningValue            int      `json:"baseline_learning_value"`
		BaselineNewBucketEnabled         bool     `json:"baseline_new_bucket_enabled"`
		BaselineNewBucketValue           int      `json:"baseline_new_bucket_value"`
		BaselineAccuracyEnabled          bool     `json:"baseline_accuracy_enabled"`
		BaselineAccuracyValue            int      `json:"baseline_accuracy_value"`
		LeechThreshold                   *int     `json:"leech_threshold"`
		BaselineLapsedEnabled            *bool    `json:"baseline_lapsed_enabled"`
		BaselineLapsedValue              *int     `json:"baseline_lapsed_value"`
		GamificationEnabled              *bool    `json:"gamification_enabled"`
		GamificationFrequency            *int     `json:"gamification_frequency"`
		GameModeMismatch                 bool     `json:"game_mode_mismatch"`
		GameModeNewest                   bool     `json:"game_mode_newest"`
		GameModeHardest                  bool     `json:"game_mode_hardest"`
		GameModeLastMistakes             bool     `json:"game_mode_last_mistakes"`
		GamificationHidePinyinFromBucket string   `json:"gamification_hide_pinyin_from_bucket"`
		MatchGamePinyinReveal            string   `json:"match_game_pinyin_reveal"`
		MatchGameSM2Update               string   `json:"match_game_sm2_update"`
		MatchGameShowSummary             *bool    `json:"match_game_show_summary"`
		BlurPinyin                       bool     `json:"blur_pinyin"`
		NoAutoVoiceOnBlur                bool     `json:"no_auto_voice_on_blur"`
		CelebrateBucketChange            bool     `json:"celebrate_bucket_change"`
		SkipRevealAnswer                 bool     `json:"skip_reveal_answer"`
		VoiceUnavailable                 bool     `json:"voice_unavailable"`
		RandomModeRangeTranslToZh        string   `json:"random_mode_range_transl_to_zh"`
		RandomModeRangeZhToTransl        string   `json:"random_mode_range_zh_to_transl"`
		RandomModeRangeZhPinyinToTransl  string   `json:"random_mode_range_zh_pinyin_to_transl"`
		RandomModeRangeZhToTranslNoSound string   `json:"random_mode_range_zh_to_transl_no_sound"`
		RandomModeRangeVoiceToTransl     string   `json:"random_mode_range_voice_to_transl"`
		RandomModeRangeVoiceToZh         string   `json:"random_mode_range_voice_to_zh"`
		WrongAnswerRetryMode             string   `json:"wrong_answer_retry_mode"`
		ComponentCoverageThreshold       *float64 `json:"component_coverage_threshold"`
		SentenceBlankEnabled             bool     `json:"sentence_blank_enabled"`
		SentenceBlankRatio               int      `json:"sentence_blank_ratio"`
		SentenceHighlightEnabled         bool     `json:"sentence_highlight_enabled"`
		ShowTraditional                  bool     `json:"show_traditional"`
		AutoSubwords                     bool     `json:"auto_subwords"`
		TranslationRankingEnabled        bool     `json:"translation_ranking_enabled"`
		AutoplayAlways                   bool     `json:"autoplay_always"`
		AutofocusDesktop                 bool     `json:"autofocus_desktop"`
		AutofocusMobile                  bool     `json:"autofocus_mobile"`
		MaxTranslationsShown             int      `json:"max_translations_shown"`
		TranslationHideUnranked          bool     `json:"translation_hide_unranked"`
		TranslationUserOrder             string   `json:"translation_user_order"`
	}
	// Fill req with the stored settings first: decoding the body leaves the
	// fields that it omits unchanged.
	current, _, _, _, err := h.store.GetUserSettingsRaw(r.Context(), UserIDFromContext(r.Context()))
	if err != nil {
		internalError(w, err)
		return
	}
	stored, err := json.Marshal(current)
	if err != nil {
		internalError(w, err)
		return
	}
	if err := json.Unmarshal(stored, &req); err != nil {
		internalError(w, err)
		return
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}

	if req.PrimaryLang == "" {
		writeError(w, http.StatusBadRequest, "primary_lang is required")
		return
	}
	if req.PrimaryLang != "en" && req.PrimaryLang != "de" {
		writeError(w, http.StatusBadRequest, "primary_lang must be 'en' or 'de'")
		return
	}
	if req.SecondaryLang != "" && req.SecondaryLang != "en" && req.SecondaryLang != "de" {
		writeError(w, http.StatusBadRequest, "secondary_lang must be 'en' or 'de'")
		return
	}
	if req.SecondaryLang != "" && req.PrimaryLang == req.SecondaryLang {
		writeError(w, http.StatusBadRequest, "primary_lang and secondary_lang must differ")
		return
	}

	modeFields := []string{
		req.ProgNew, req.ProgTierStruggling, req.ProgTierLearning,
		req.ProgTierPracticing, req.ProgTierMastered,
		req.NewWordMode0, req.NewWordMode1, req.NewWordMode2,
	}
	for _, m := range modeFields {
		if !isValidQuizMode(m) {
			writeError(w, http.StatusBadRequest, "invalid quiz mode: "+m)
			return
		}
	}

	cycleSeq := req.CycleSequence
	if cycleSeq == "" {
		cycleSeq = sm2.DefaultCycleSequence
	} else {
		steps := strings.Split(cycleSeq, ",")
		if len(steps) < 2 {
			writeError(w, http.StatusBadRequest, "cycle_sequence must have at least 2 steps")
			return
		}
		if len(steps) > 7 {
			writeError(w, http.StatusBadRequest, "cycle_sequence must have at most 7 steps")
			return
		}
		for _, step := range steps {
			if !isValidCycleMode(strings.TrimSpace(step)) {
				writeError(w, http.StatusBadRequest, "invalid cycle mode: "+step)
				return
			}
		}
	}

	if req.AcceptCorrectMode == "" {
		req.AcceptCorrectMode = "typo"
	}
	if !isValidAcceptCorrectMode(req.AcceptCorrectMode) {
		writeError(w, http.StatusBadRequest, "invalid accept_correct_mode: must be never, typo, or always")
		return
	}

	if req.GamificationHidePinyinFromBucket == "" {
		req.GamificationHidePinyinFromBucket = "70-84"
	}
	if !isValidGamificationHidePinyinBucket(req.GamificationHidePinyinFromBucket) {
		writeError(w, http.StatusBadRequest, "invalid gamification_hide_pinyin_from_bucket: must be new, 0-49, 50-69, 70-84, or 85-100")
		return
	}

	if req.MatchGamePinyinReveal == "" {
		req.MatchGamePinyinReveal = "always"
	}
	if !isValidMatchGamePinyinReveal(req.MatchGamePinyinReveal) {
		writeError(w, http.StatusBadRequest, "invalid match_game_pinyin_reveal: must be off, always, or after_correct")
		return
	}

	if req.MatchGameSM2Update == "" {
		req.MatchGameSM2Update = models.MatchGameSM2UpdateAlways
	}
	if !isValidMatchGameSM2Update(req.MatchGameSM2Update) {
		writeError(w, http.StatusBadRequest, "invalid match_game_sm2_update: must be never, wrong_only, or always")
		return
	}

	if req.WrongAnswerRetryMode == "" {
		req.WrongAnswerRetryMode = "off"
	}
	if !isValidWrongAnswerRetryMode(req.WrongAnswerRetryMode) {
		writeError(w, http.StatusBadRequest, "invalid wrong_answer_retry_mode: must be off, matched, or both")
		return
	}

	if req.TranslationUserOrder == "" {
		req.TranslationUserOrder = "first"
	}
	if req.TranslationUserOrder != "first" && req.TranslationUserOrder != "last" {
		writeError(w, http.StatusBadRequest, "invalid translation_user_order: must be first or last")
		return
	}

	// Resolve max_new_words_per_day: nil means null was sent → keep stored value.
	var resolvedMaxNew int
	if req.MaxNewWordsPerDay == nil {
		if existing, err := h.store.GetUserSettings(r.Context(), UserIDFromContext(r.Context())); err == nil {
			resolvedMaxNew = existing.MaxNewWordsPerDay
		}
		if resolvedMaxNew < 1 {
			resolvedMaxNew = 5
		}
	} else {
		resolvedMaxNew = *req.MaxNewWordsPerDay
	}
	if resolvedMaxNew < 1 {
		writeError(w, http.StatusBadRequest, "max_new_words_per_day must be at least 1")
		return
	}
	if req.BaselineDueTodayValue < 0 {
		writeError(w, http.StatusBadRequest, "baseline_due_today_value must be >= 0")
		return
	}
	if req.BaselineStrugglingValue < 0 {
		writeError(w, http.StatusBadRequest, "baseline_struggling_value must be >= 0")
		return
	}
	if req.BaselineLearningValue < 0 {
		writeError(w, http.StatusBadRequest, "baseline_learning_value must be >= 0")
		return
	}
	if req.BaselineNewBucketValue < 0 {
		writeError(w, http.StatusBadRequest, "baseline_new_bucket_value must be >= 0")
		return
	}
	if req.BaselineAccuracyValue < 0 || req.BaselineAccuracyValue > 100 {
		writeError(w, http.StatusBadRequest, "baseline_accuracy_value must be between 0 and 100")
		return
	}
	// leech_threshold and the lapsed baseline: nil means null was sent → keep
	// stored value.
	resolvedLeechThreshold, resolvedLapsedEnabled, resolvedLapsedValue := 5, true, 10
	if req.LeechThreshold == nil || req.BaselineLapsedEnabled == nil || req.BaselineLapsedValue == nil {
		if existing, err := h.store.GetUserSettings(r.Context(), UserIDFromContext(r.Context())); err == nil {
			resolvedLeechThreshold = existing.LeechThreshold
			resolvedLapsedEnabled = existing.BaselineLapsedEnabled
			resolvedLapsedValue = existing.BaselineLapsedValue
		}
	}
	if req.LeechThreshold != nil {
		resolvedLeechThreshold = *req.LeechThreshold
	}
	if req.BaselineLapsedEnabled != nil {
		resolvedLapsedEnabled = *req.BaselineLapsedEnabled
	}
	if req.BaselineLapsedValue != nil {
		resolvedLapsedValue = *req.BaselineLapsedValue
	}
	if resolvedLeechThreshold < 0 {
		writeError(w, http.StatusBadRequest, "leech_threshold must be >= 0")
		return
	}
	if resolvedLapsedValue < 0 {
		writeError(w, http.StatusBadRequest, "baseline_lapsed_value must be >= 0")
		return
	}
	if req.SentenceBlankRatio < 0 || req.SentenceBlankRatio > 100 {
		writeError(w, http.StatusBadRequest, "sentence_blank_ratio must be between 0 and 100")
		return
	}
	// 0 falls back to the default rather than storing a nonsensical "show 0"
	// value.
	resolvedMaxTranslationsShown := req.MaxTranslationsShown
	if resolvedMaxTranslationsShown < 1 {
		resolvedMaxTranslationsShown = 3
	}

	// Resolve gamification_enabled: nil means null was sent → keep the stored
	// value.
	var resolvedGamificationEnabled bool
	if req.GamificationEnabled == nil {
		if existing, err := h.store.GetUserSettings(r.Context(), UserIDFromContext(r.Context())); err == nil {
			resolvedGamificationEnabled = existing.GamificationEnabled
		}
	} else {
		resolvedGamificationEnabled = *req.GamificationEnabled
	}

	// nil means null was sent → keep the stored value.
	resolvedMatchGameShowSummary := true
	if req.MatchGameShowSummary == nil {
		if existing, err := h.store.GetUserSettings(r.Context(), UserIDFromContext(r.Context())); err == nil {
			resolvedMatchGameShowSummary = existing.MatchGameShowSummary
		}
	} else {
		resolvedMatchGameShowSummary = *req.MatchGameShowSummary
	}

	randCfg := models.RandomModeConfig{
		TranslToZh:        req.RandomModeRangeTranslToZh,
		ZhToTransl:        req.RandomModeRangeZhToTransl,
		ZhPinyinToTransl:  req.RandomModeRangeZhPinyinToTransl,
		ZhToTranslNoSound: req.RandomModeRangeZhToTranslNoSound,
		VoiceToTransl:     req.RandomModeRangeVoiceToTransl,
		VoiceToZh:         req.RandomModeRangeVoiceToZh,
	}
	for name, v := range map[string]string{
		"random_mode_range_transl_to_zh":          randCfg.TranslToZh,
		"random_mode_range_zh_to_transl":          randCfg.ZhToTransl,
		"random_mode_range_zh_pinyin_to_transl":   randCfg.ZhPinyinToTransl,
		"random_mode_range_zh_to_transl_no_sound": randCfg.ZhToTranslNoSound,
		"random_mode_range_voice_to_transl":       randCfg.VoiceToTransl,
		"random_mode_range_voice_to_zh":           randCfg.VoiceToZh,
	} {
		if !sm2.ValidModeRange(v) {
			writeError(w, http.StatusBadRequest, "invalid "+name+": "+v)
			return
		}
	}
	if uncovered := sm2.BucketsWithoutEligibleMode(randCfg); len(uncovered) > 0 {
		writeError(w, http.StatusBadRequest, "no eligible random/cycle mode for bucket(s): "+strings.Join(uncovered, ", "))
		return
	}

	resolvedFrequency := 5
	if req.GamificationFrequency == nil {
		if existing, err := h.store.GetUserSettings(r.Context(), UserIDFromContext(r.Context())); err == nil {
			resolvedFrequency = existing.GamificationFrequency
		}
		if resolvedFrequency < 1 {
			resolvedFrequency = 5
		}
	} else {
		resolvedFrequency = *req.GamificationFrequency
	}
	if resolvedFrequency < 1 || resolvedFrequency > 1440 {
		writeError(w, http.StatusBadRequest, "gamification_frequency must be between 1 and 1440")
		return
	}

	var resolvedComponentThreshold float64
	if req.ComponentCoverageThreshold == nil {
		if existing, err := h.store.GetUserSettings(r.Context(), UserIDFromContext(r.Context())); err == nil {
			resolvedComponentThreshold = existing.ComponentCoverageThreshold
		}
	} else {
		resolvedComponentThreshold = *req.ComponentCoverageThreshold
	}
	if resolvedComponentThreshold < 0 || resolvedComponentThreshold > 100 {
		writeError(w, http.StatusBadRequest, "component_coverage_threshold must be between 0 and 100")
		return
	}

	userID := UserIDFromContext(r.Context())
	st := models.UserSettings{
		PrimaryLang:                      req.PrimaryLang,
		SecondaryLang:                    req.SecondaryLang,
		ProgNew:                          req.ProgNew,
		ProgTierStruggling:               req.ProgTierStruggling,
		ProgTierLearning:                 req.ProgTierLearning,
		ProgTierPracticing:               req.ProgTierPracticing,
		ProgTierMastered:                 req.ProgTierMastered,
		NewWordMode0:                     req.NewWordMode0,
		NewWordMode1:                     req.NewWordMode1,
		NewWordMode2:                     req.NewWordMode2,
		CycleSequence:                    cycleSeq,
		CycleAdvanceOnSuccessOnly:        req.CycleAdvanceOnSuccessOnly,
		CycleAdvanceOnKnownOnly:          req.CycleAdvanceOnKnownOnly,
		NewWordRequireZh:                 req.NewWordRequireZh,
		NewWordRequireTrans:              req.NewWordRequireTrans,
		AcceptCorrectMode:                req.AcceptCorrectMode,
		MaxNewWordsPerDay:                resolvedMaxNew,
		NewWordCooldownMinutes:           req.NewWordCooldownMinutes,
		SkipNewWordsVisible:              req.SkipNewWordsVisible,
		ExtendSessionWithExtraWords:      req.ExtendSessionWithExtraWords,
		BaselineDueTodayEnabled:          req.BaselineDueTodayEnabled,
		BaselineDueTodayValue:            req.BaselineDueTodayValue,
		BaselineStrugglingEnabled:        req.BaselineStrugglingEnabled,
		BaselineStrugglingValue:          req.BaselineStrugglingValue,
		BaselineLearningEnabled:          req.BaselineLearningEnabled,
		BaselineLearningValue:            req.BaselineLearningValue,
		BaselineNewBucketEnabled:         req.BaselineNewBucketEnabled,
		BaselineNewBucketValue:           req.BaselineNewBucketValue,
		BaselineAccuracyEnabled:          req.BaselineAccuracyEnabled,
		BaselineAccuracyValue:            req.BaselineAccuracyValue,
		LeechThreshold:                   resolvedLeechThreshold,
		BaselineLapsedEnabled:            resolvedLapsedEnabled,
		BaselineLapsedValue:              resolvedLapsedValue,
		GamificationEnabled:              resolvedGamificationEnabled,
		GamificationFrequency:            resolvedFrequency,
		GameModeMismatch:                 req.GameModeMismatch,
		GameModeNewest:                   req.GameModeNewest,
		GameModeHardest:                  req.GameModeHardest,
		GameModeLastMistakes:             req.GameModeLastMistakes,
		GamificationHidePinyinFromBucket: req.GamificationHidePinyinFromBucket,
		MatchGamePinyinReveal:            req.MatchGamePinyinReveal,
		MatchGameSM2Update:               req.MatchGameSM2Update,
		MatchGameShowSummary:             resolvedMatchGameShowSummary,
		BlurPinyin:                       req.BlurPinyin,
		NoAutoVoiceOnBlur:                req.NoAutoVoiceOnBlur,
		CelebrateBucketChange:            req.CelebrateBucketChange,
		SkipRevealAnswer:                 req.SkipRevealAnswer,
		VoiceUnavailable:                 req.VoiceUnavailable,
		RandomModeRangeTranslToZh:        randCfg.TranslToZh,
		RandomModeRangeZhToTransl:        randCfg.ZhToTransl,
		RandomModeRangeZhPinyinToTransl:  randCfg.ZhPinyinToTransl,
		RandomModeRangeZhToTranslNoSound: randCfg.ZhToTranslNoSound,
		RandomModeRangeVoiceToTransl:     randCfg.VoiceToTransl,
		RandomModeRangeVoiceToZh:         randCfg.VoiceToZh,
		WrongAnswerRetryMode:             req.WrongAnswerRetryMode,
		ComponentCoverageThreshold:       resolvedComponentThreshold,
		SentenceBlankEnabled:             req.SentenceBlankEnabled,
		SentenceBlankRatio:               req.SentenceBlankRatio,
		SentenceHighlightEnabled:         req.SentenceHighlightEnabled,
		ShowTraditional:                  req.ShowTraditional,
		AutoSubwords:                     req.AutoSubwords,
		TranslationRankingEnabled:        req.TranslationRankingEnabled,
		AutoplayAlways:                   req.AutoplayAlways,
		AutofocusDesktop:                 req.AutofocusDesktop,
		AutofocusMobile:                  req.AutofocusMobile,
		MaxTranslationsShown:             resolvedMaxTranslationsShown,
		TranslationHideUnranked:          req.TranslationHideUnranked,
		TranslationUserOrder:             req.TranslationUserOrder,
	}
	if err := h.store.UpdateUserSettings(r.Context(), userID, st); err != nil {
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// BackfillSubwords handles POST /api/settings/backfill-subwords.
// It walks all zh words already in training (ordered by first_seen_at) and
// calls CreateSubwordsForWord for each one. Duplicate prevention is inside
// CreateSubwordsForWord — already-existing chars are skipped.
func (h *SettingsHandler) BackfillSubwords(w http.ResponseWriter, r *http.Request) {
	userID := UserIDFromContext(r.Context())
	words, err := h.store.GetTrainingZhWords(r.Context(), userID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	created := 0
	for _, wd := range words {
		if len([]rune(wd.Text)) <= 1 {
			continue
		}
		if err := h.store.CreateSubwordsForWord(r.Context(), userID, wd.ID, wd.Text); err != nil {
			log.Printf("BackfillSubwords %q: %v", wd.Text, err)
		} else {
			created++
		}
	}
	writeJSON(w, http.StatusOK, map[string]int{"processed": created})
}

var validTrainModes = map[string]bool{
	"progressive":           true,
	"random":                true,
	"cycle":                 true,
	"transl_to_zh":          true,
	"zh_to_transl":          true,
	"zh_pinyin_to_transl":   true,
	"zh_to_transl_no_sound": true,
	"voice_to_transl":       true,
	"voice_to_zh":           true,
	"":                      true,
}

// PatchTrainingFilters handles PATCH /api/training-filters — persists the
// training page filter state (mode, tier bucket, langs, tags, etc.) per user.
func (h *SettingsHandler) PatchTrainingFilters(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Mode       string   `json:"mode"`
		Bucket     string   `json:"bucket"`
		Langs      []string `json:"langs"`
		Mnemonics  bool     `json:"mnemonics"`
		Components bool     `json:"components"`
		Tags       []string `json:"tags"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if !validTrainModes[req.Mode] {
		writeError(w, http.StatusBadRequest, "invalid mode: "+req.Mode)
		return
	}
	if len(req.Langs) == 0 {
		req.Langs = []string{"en"}
	}
	if req.Tags == nil {
		req.Tags = []string{}
	}
	userID := UserIDFromContext(r.Context())
	if err := h.store.UpdateTrainingFilters(r.Context(), userID,
		req.Mode, req.Bucket, req.Langs, req.Mnemonics, req.Components, req.Tags); err != nil {
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// PutUILang handles PUT /api/settings/ui-lang — stores the app language
// chosen in Settings → Languages (en, de or zh).
func (h *SettingsHandler) PutUILang(w http.ResponseWriter, r *http.Request) {
	var req struct {
		UILang string `json:"ui_lang"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if req.UILang != "en" && req.UILang != "de" && req.UILang != "zh" {
		writeError(w, http.StatusBadRequest, "invalid ui_lang: must be en, de or zh")
		return
	}
	if err := h.store.SetUILang(r.Context(), UserIDFromContext(r.Context()), req.UILang); err != nil {
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// PutAPIKeys handles PUT /api/settings/api-keys — encrypts and stores API keys.
func (h *SettingsHandler) PutAPIKeys(w http.ResponseWriter, r *http.Request) {
	var req struct {
		DeeplKey    string `json:"deepl_key"`
		LLMProvider string `json:"llm_provider"`
		LLMKey      string `json:"llm_key"`
		LLMLocalURL string `json:"llm_local_url"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}

	// A user-supplied local LLM URL is an outbound request target: reject
	// internal/non-public addresses that the operator did not allow, to
	// prevent SSRF, before storing it. It is checked again on every use.
	req.LLMLocalURL = strings.TrimSpace(req.LLMLocalURL)
	if req.LLMProvider == "local" && !h.UserLocalLLM {
		writeError(w, http.StatusBadRequest, "the local LLM provider is disabled on this server")
		return
	}
	if req.LLMProvider == "local" && req.LLMLocalURL != "" {
		if err := llm.ValidateLocalURL(req.LLMLocalURL, h.LLMAllowedHosts); err != nil {
			writeError(w, http.StatusBadRequest, "invalid llm_local_url: must be a public http(s) address or a host allowed by the server admin")
			return
		}
	}

	if _, err := r.Cookie(settingsKeyCookie); err != nil {
		writeError(w, http.StatusBadRequest, "settings key not available — please log out and log in again")
		return
	}
	derivedKey, err := settingsKeyFromRequest(h.secret, r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "settings key invalid — please log out and log in again")
		return
	}

	deeplEnc, err := EncryptAPIKey(derivedKey, req.DeeplKey)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	llmEnc, err := EncryptAPIKey(derivedKey, req.LLMKey)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}

	userID := UserIDFromContext(r.Context())
	if err := h.store.UpdateUserAPIKeys(r.Context(), userID, deeplEnc, req.LLMProvider, llmEnc, req.LLMLocalURL); err != nil {
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}

	// Return updated settings with masked keys.
	st, salt, newDeeplEnc, newLLMEnc, err := h.store.GetUserSettingsRaw(r.Context(), userID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	h.populateMaskedKeys(st, salt, newDeeplEnc, newLLMEnc, r)
	st.LLMLocalAllowed = h.UserLocalLLM
	writeJSON(w, http.StatusOK, st)
}

// UserLLMClient returns the user's personal LLM client, or nil when the user
// has none. "local" counts only when the server allows it (UserLocalLLM) and
// the user set their own URL: without one it would be the operator's
// LOCAL_LLM_URL, which a dummy key must not unlock without a plus account.
func (h *SettingsHandler) UserLLMClient(r *http.Request, userID int64) llm.Client {
	_, provider, key, localURL := h.UserAPIKeys(r, userID)
	switch provider {
	case "":
		return nil
	case "local":
		if !h.UserLocalLLM || localURL == "" {
			return nil
		}
		return llm.NewClientFromConfig(provider, key, localURL, h.LLMAllowedHosts)
	default:
		return llm.NewClientFromConfig(provider, key, "", nil)
	}
}

// UserAPIKeys decrypts and returns the user's plain-text API keys.
// Returns empty strings if no key is stored or the settings cookie is missing.
func (h *SettingsHandler) UserAPIKeys(r *http.Request, userID int64) (deeplKey, llmProvider, llmKey, llmLocalURL string) {
	derivedKey, err := settingsKeyFromRequest(h.secret, r)
	if err != nil {
		return
	}
	_, _, deeplEnc, llmEnc, err := h.store.GetUserSettingsRaw(r.Context(), userID)
	if err != nil {
		return
	}
	st, err := h.store.GetUserSettings(r.Context(), userID)
	if err != nil {
		return
	}
	deeplKey, _ = DecryptAPIKey(derivedKey, deeplEnc)
	llmKey, _ = DecryptAPIKey(derivedKey, llmEnc)
	llmProvider = st.LLMProvider
	llmLocalURL = st.LLMLocalURL
	return
}

func (h *SettingsHandler) populateMaskedKeys(st *models.UserSettings, salt, deeplEnc, llmEnc string, r *http.Request) {
	if deeplEnc != "" {
		st.DeeplKeySet = true
		if dk, err := settingsKeyFromRequest(h.secret, r); err == nil {
			if pt, err := DecryptAPIKey(dk, deeplEnc); err == nil {
				st.DeeplKeyMasked = MaskKey(pt)
			}
		}
	}
	if llmEnc != "" {
		st.LLMKeySet = true
		if dk, err := settingsKeyFromRequest(h.secret, r); err == nil {
			if pt, err := DecryptAPIKey(dk, llmEnc); err == nil {
				st.LLMKeyMasked = MaskKey(pt)
			}
		}
	}
}

var validQuizModes = map[string]bool{
	models.ModeTranslToZh:        true,
	models.ModeZhToTransl:        true,
	models.ModeZhPinyinToTransl:  true,
	models.ModeMaskPinyin:        true,
	models.ModeZhToTranslNoSound: true,
	models.ModeVoiceToTransl:     true,
	models.ModeVoiceToZh:         true,
	"random":                     true,
}

func isValidQuizMode(m string) bool {
	return validQuizModes[m]
}

var validCycleModes = map[string]bool{
	models.ModeTranslToZh:        true,
	models.ModeZhToTransl:        true,
	models.ModeZhPinyinToTransl:  true,
	models.ModeMaskPinyin:        true,
	models.ModeZhToTranslNoSound: true,
	models.ModeVoiceToTransl:     true,
	models.ModeVoiceToZh:         true,
}

func isValidCycleMode(m string) bool {
	return validCycleModes[m]
}

var validAcceptCorrectModes = map[string]bool{
	"never":  true,
	"typo":   true,
	"always": true,
}

func isValidAcceptCorrectMode(m string) bool {
	return validAcceptCorrectModes[m]
}

var validGamificationHidePinyinBuckets = map[string]bool{
	"new":    true,
	"0-49":   true,
	"50-69":  true,
	"70-84":  true,
	"85-100": true,
}

func isValidGamificationHidePinyinBucket(m string) bool {
	return validGamificationHidePinyinBuckets[m]
}

var validMatchGamePinyinReveal = map[string]bool{
	"off":           true,
	"always":        true,
	"after_correct": true,
}

func isValidMatchGamePinyinReveal(m string) bool {
	return validMatchGamePinyinReveal[m]
}

var validMatchGameSM2Update = map[string]bool{
	models.MatchGameSM2UpdateNever:     true,
	models.MatchGameSM2UpdateWrongOnly: true,
	models.MatchGameSM2UpdateAlways:    true,
}

func isValidMatchGameSM2Update(m string) bool {
	return validMatchGameSM2Update[m]
}

var validWrongAnswerRetryModes = map[string]bool{
	"off":     true,
	"matched": true,
	"both":    true,
}

func isValidWrongAnswerRetryMode(m string) bool {
	return validWrongAnswerRetryModes[m]
}
