package handlers

import (
	"encoding/json"
	"errors"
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
	store  *db.Store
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
	// Read the body before PatchUserSettings starts its transaction: a slow
	// client must not hold the only database connection.
	var body json.RawMessage
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}

	var invalid error
	err := h.store.PatchUserSettings(r.Context(), UserIDFromContext(r.Context()), func(st *models.UserSettings) error {
		// Decoding into the stored settings leaves omitted fields unchanged.
		if err := json.Unmarshal(body, st); err != nil {
			invalid = errors.New("invalid JSON")
		} else {
			invalid = validateSettings(st)
		}
		return invalid
	})
	if invalid != nil {
		writeError(w, http.StatusBadRequest, invalid.Error())
		return
	}
	if err != nil {
		internalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// validateSettings sets the default for an empty value where the setting has
// one, and returns an error for the client when a value is not valid.
func validateSettings(st *models.UserSettings) error {
	if st.PrimaryLang == "" {
		return errors.New("primary_lang is required")
	}
	if st.PrimaryLang != "en" && st.PrimaryLang != "de" {
		return errors.New("primary_lang must be 'en' or 'de'")
	}
	if st.SecondaryLang != "" && st.SecondaryLang != "en" && st.SecondaryLang != "de" {
		return errors.New("secondary_lang must be 'en' or 'de'")
	}
	if st.PrimaryLang == st.SecondaryLang {
		return errors.New("primary_lang and secondary_lang must differ")
	}

	for _, m := range []string{
		st.ProgNew, st.ProgTierStruggling, st.ProgTierLearning,
		st.ProgTierPracticing, st.ProgTierMastered,
		st.NewWordMode0, st.NewWordMode1, st.NewWordMode2,
	} {
		if !isValidQuizMode(m) {
			return errors.New("invalid quiz mode: " + m)
		}
	}

	if st.CycleSequence == "" {
		st.CycleSequence = sm2.DefaultCycleSequence
	}
	steps := strings.Split(st.CycleSequence, ",")
	if len(steps) < 2 {
		return errors.New("cycle_sequence must have at least 2 steps")
	}
	if len(steps) > 7 {
		return errors.New("cycle_sequence must have at most 7 steps")
	}
	for _, step := range steps {
		if !isValidCycleMode(strings.TrimSpace(step)) {
			return errors.New("invalid cycle mode: " + step)
		}
	}

	if st.AcceptCorrectMode == "" {
		st.AcceptCorrectMode = "typo"
	}
	if !isValidAcceptCorrectMode(st.AcceptCorrectMode) {
		return errors.New("invalid accept_correct_mode: must be never, typo, or always")
	}
	if st.GamificationHidePinyinFromBucket == "" {
		st.GamificationHidePinyinFromBucket = "70-84"
	}
	if !isValidGamificationHidePinyinBucket(st.GamificationHidePinyinFromBucket) {
		return errors.New("invalid gamification_hide_pinyin_from_bucket: must be new, 0-49, 50-69, 70-84, or 85-100")
	}
	if st.MatchGamePinyinReveal == "" {
		st.MatchGamePinyinReveal = "always"
	}
	if !isValidMatchGamePinyinReveal(st.MatchGamePinyinReveal) {
		return errors.New("invalid match_game_pinyin_reveal: must be off, always, or after_correct")
	}
	if st.MatchGameSM2Update == "" {
		st.MatchGameSM2Update = models.MatchGameSM2UpdateAlways
	}
	if !isValidMatchGameSM2Update(st.MatchGameSM2Update) {
		return errors.New("invalid match_game_sm2_update: must be never, wrong_only, or always")
	}
	if st.WrongAnswerRetryMode == "" {
		st.WrongAnswerRetryMode = "off"
	}
	if !isValidWrongAnswerRetryMode(st.WrongAnswerRetryMode) {
		return errors.New("invalid wrong_answer_retry_mode: must be off, matched, or both")
	}
	if st.TranslationUserOrder == "" {
		st.TranslationUserOrder = "first"
	}
	if st.TranslationUserOrder != "first" && st.TranslationUserOrder != "last" {
		return errors.New("invalid translation_user_order: must be first or last")
	}

	if st.MaxNewWordsPerDay < 1 {
		return errors.New("max_new_words_per_day must be at least 1")
	}
	if st.BaselineDueTodayValue < 0 {
		return errors.New("baseline_due_today_value must be >= 0")
	}
	if st.BaselineStrugglingValue < 0 {
		return errors.New("baseline_struggling_value must be >= 0")
	}
	if st.BaselineLearningValue < 0 {
		return errors.New("baseline_learning_value must be >= 0")
	}
	if st.BaselineNewBucketValue < 0 {
		return errors.New("baseline_new_bucket_value must be >= 0")
	}
	if st.BaselineAccuracyValue < 0 || st.BaselineAccuracyValue > 100 {
		return errors.New("baseline_accuracy_value must be between 0 and 100")
	}
	if st.LeechThreshold < 0 {
		return errors.New("leech_threshold must be >= 0")
	}
	if st.BaselineLapsedValue < 0 {
		return errors.New("baseline_lapsed_value must be >= 0")
	}
	if st.SentenceBlankRatio < 0 || st.SentenceBlankRatio > 100 {
		return errors.New("sentence_blank_ratio must be between 0 and 100")
	}
	// 0 falls back to the default rather than storing a nonsensical "show 0"
	// value.
	if st.MaxTranslationsShown < 1 {
		st.MaxTranslationsShown = 3
	}

	for _, f := range []struct{ name, value string }{
		{"random_mode_range_transl_to_zh", st.RandomModeRangeTranslToZh},
		{"random_mode_range_zh_to_transl", st.RandomModeRangeZhToTransl},
		{"random_mode_range_zh_pinyin_to_transl", st.RandomModeRangeZhPinyinToTransl},
		{"random_mode_range_zh_to_transl_no_sound", st.RandomModeRangeZhToTranslNoSound},
		{"random_mode_range_voice_to_transl", st.RandomModeRangeVoiceToTransl},
		{"random_mode_range_voice_to_zh", st.RandomModeRangeVoiceToZh},
	} {
		if !sm2.ValidModeRange(f.value) {
			return errors.New("invalid " + f.name + ": " + f.value)
		}
	}
	if uncovered := sm2.BucketsWithoutEligibleMode(st.RandomModeConfig()); len(uncovered) > 0 {
		return errors.New("no eligible random/cycle mode for bucket(s): " + strings.Join(uncovered, ", "))
	}

	if st.GamificationFrequency < 1 || st.GamificationFrequency > 1440 {
		return errors.New("gamification_frequency must be between 1 and 1440")
	}
	if st.ComponentCoverageThreshold < 0 || st.ComponentCoverageThreshold > 100 {
		return errors.New("component_coverage_threshold must be between 0 and 100")
	}
	return nil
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
