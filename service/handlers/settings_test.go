package handlers_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
	"vocabulary_trainer/llm"
	"vocabulary_trainer/models"
)

func validSettingsPayload() map[string]string {
	return map[string]string{
		"primary_lang":         "en",
		"secondary_lang":       "de",
		"prog_new":             "zh_to_transl",
		"prog_tier_struggling": "transl_to_zh",
		"prog_tier_learning":   "zh_pinyin_to_transl",
		"prog_tier_practicing": "zh_to_transl",
		"prog_tier_mastered":   "random",
		"new_word_mode_0":      "transl_to_zh",
		"new_word_mode_1":      "zh_pinyin_to_transl",
		"new_word_mode_2":      "zh_to_transl",
	}
}

func TestGetSettings_Defaults(t *testing.T) {
	s := openTestDB(t)
	r := newRouter(s)

	rec := do(t, r, http.MethodGet, "/api/settings", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var st models.UserSettings
	decodeJSON(t, rec, &st)

	if st.PrimaryLang != "en" {
		t.Errorf("want primary_lang=en, got %q", st.PrimaryLang)
	}
	if st.SecondaryLang != "de" {
		t.Errorf("want secondary_lang=de, got %q", st.SecondaryLang)
	}
	if st.ProgNew != "transl_to_zh" {
		t.Errorf("want prog_new=transl_to_zh, got %q", st.ProgNew)
	}
	if st.ProgTierLearning != "zh_pinyin_to_transl" {
		t.Errorf("want prog_tier_learning=zh_pinyin_to_transl, got %q", st.ProgTierLearning)
	}
	if st.ProgTierMastered != "random" {
		t.Errorf("want prog_tier_mastered=random, got %q", st.ProgTierMastered)
	}
	if st.NewWordMode2 != "zh_to_transl" {
		t.Errorf("want new_word_mode_2=zh_to_transl, got %q", st.NewWordMode2)
	}
	if st.DeeplKeySet {
		t.Error("want deepl_key_set=false by default")
	}
	if !st.NewWordRequireZh {
		t.Error("want new_word_require_zh=true by default")
	}
	if !st.NewWordRequireTrans {
		t.Error("want new_word_require_trans=true by default")
	}
	if !st.ExtendSessionWithExtraWords {
		t.Error("want extend_session_with_extra_words=true by default")
	}
}

// PutAPIKeys must reject a local LLM URL that points at an internal address
// (SSRF guard) before doing anything else.
func TestPutAPIKeys_RejectsInternalLLMURL(t *testing.T) {
	r := newSessionRouterWithLLMHosts(t, nil)
	d := loginDevice(t, r)

	rec := putLocalLLM(t, r, d, "http://169.254.169.254/latest/meta-data/", "x")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("want 400 for internal llm_local_url, got %d: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "llm_local_url") {
		t.Errorf("want llm_local_url error, got %s", rec.Body.String())
	}
}

func TestPatchSettings_Valid(t *testing.T) {
	s := openTestDB(t)
	r := newRouter(s)

	payload := map[string]string{
		"primary_lang":         "de",
		"secondary_lang":       "en",
		"prog_new":             "zh_to_transl",
		"prog_tier_struggling": "transl_to_zh",
		"prog_tier_learning":   "zh_pinyin_to_transl",
		"prog_tier_practicing": "zh_to_transl",
		"prog_tier_mastered":   "random",
		"new_word_mode_0":      "transl_to_zh",
		"new_word_mode_1":      "zh_pinyin_to_transl",
		"new_word_mode_2":      "zh_to_transl",
	}
	rec := do(t, r, http.MethodPatch, "/api/settings", payload)
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body.String())
	}

	// Verify by reading back
	rec = do(t, r, http.MethodGet, "/api/settings", nil)
	var st models.UserSettings
	decodeJSON(t, rec, &st)
	if st.PrimaryLang != "de" {
		t.Errorf("want primary_lang=de after patch, got %q", st.PrimaryLang)
	}
	if st.SecondaryLang != "en" {
		t.Errorf("want secondary_lang=en after patch, got %q", st.SecondaryLang)
	}
	if st.ProgNew != "zh_to_transl" {
		t.Errorf("want prog_new=zh_to_transl after patch, got %q", st.ProgNew)
	}
	if st.NewWordMode1 != "zh_pinyin_to_transl" {
		t.Errorf("want new_word_mode_1=zh_pinyin_to_transl, got %q", st.NewWordMode1)
	}
}

func TestPatchSettings_ExtendSessionWithExtraWords_RoundTrip(t *testing.T) {
	s := openTestDB(t)
	r := newRouter(s)

	payload := baseSettingsPatch()
	payload["extend_session_with_extra_words"] = false
	rec := do(t, r, http.MethodPatch, "/api/settings", payload)
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body.String())
	}

	rec = do(t, r, http.MethodGet, "/api/settings", nil)
	var st models.UserSettings
	decodeJSON(t, rec, &st)
	if st.ExtendSessionWithExtraWords {
		t.Error("want extend_session_with_extra_words=false after patch")
	}
}

func TestPatchSettings_RandomModeRange_RoundTrip(t *testing.T) {
	s := openTestDB(t)
	r := newRouter(s)

	payload := baseSettingsPatch()
	payload["random_mode_range_transl_to_zh"] = "new,50-69"
	payload["random_mode_range_zh_to_transl"] = "off"
	payload["random_mode_range_zh_pinyin_to_transl"] = "new,70-84"
	payload["random_mode_range_zh_to_transl_no_sound"] = "50-69,85-100"
	payload["random_mode_range_voice_to_transl"] = "70-84,85-100"
	payload["random_mode_range_voice_to_zh"] = "85-100,85-100"

	rec := do(t, r, http.MethodPatch, "/api/settings", payload)
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body.String())
	}

	rec = do(t, r, http.MethodGet, "/api/settings", nil)
	var st models.UserSettings
	decodeJSON(t, rec, &st)
	if st.RandomModeRangeTranslToZh != "new,50-69" {
		t.Errorf("random_mode_range_transl_to_zh: want %q, got %q", "new,50-69", st.RandomModeRangeTranslToZh)
	}
	if st.RandomModeRangeZhToTransl != "off" {
		t.Errorf("random_mode_range_zh_to_transl: want %q, got %q", "off", st.RandomModeRangeZhToTransl)
	}
	if st.RandomModeRangeZhPinyinToTransl != "new,70-84" {
		t.Errorf("random_mode_range_zh_pinyin_to_transl: want %q, got %q", "new,70-84", st.RandomModeRangeZhPinyinToTransl)
	}
	if st.RandomModeRangeZhToTranslNoSound != "50-69,85-100" {
		t.Errorf("random_mode_range_zh_to_transl_no_sound: want %q, got %q", "50-69,85-100", st.RandomModeRangeZhToTranslNoSound)
	}
	if st.RandomModeRangeVoiceToTransl != "70-84,85-100" {
		t.Errorf("random_mode_range_voice_to_transl: want %q, got %q", "70-84,85-100", st.RandomModeRangeVoiceToTransl)
	}
	if st.RandomModeRangeVoiceToZh != "85-100,85-100" {
		t.Errorf("random_mode_range_voice_to_zh: want %q, got %q", "85-100,85-100", st.RandomModeRangeVoiceToZh)
	}
}

func TestPatchSettings_RandomModeRange_InvalidFormatRejected(t *testing.T) {
	s := openTestDB(t)
	r := newRouter(s)

	payload := baseSettingsPatch()
	payload["random_mode_range_transl_to_zh"] = "bogus"

	rec := do(t, r, http.MethodPatch, "/api/settings", payload)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("want 400 for malformed random_mode_range_transl_to_zh, got %d: %s", rec.Code, rec.Body.String())
	}
}

// Turning every mode "off" leaves every bucket with zero eligible modes —
// the save must be rejected (400) and nothing must be persisted.
func TestPatchSettings_RandomModeRange_UncoveredBucketRejected(t *testing.T) {
	s := openTestDB(t)
	r := newRouter(s)

	// Confirm the pre-existing (default) value before the rejected attempt.
	before := do(t, r, http.MethodGet, "/api/settings", nil)
	var beforeSt models.UserSettings
	decodeJSON(t, before, &beforeSt)

	payload := baseSettingsPatch()
	payload["random_mode_range_transl_to_zh"] = "off"
	payload["random_mode_range_zh_to_transl"] = "off"
	payload["random_mode_range_zh_pinyin_to_transl"] = "off"
	payload["random_mode_range_zh_to_transl_no_sound"] = "off"
	payload["random_mode_range_voice_to_transl"] = "off"
	payload["random_mode_range_voice_to_zh"] = "off"

	rec := do(t, r, http.MethodPatch, "/api/settings", payload)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("want 400 when every bucket is left uncovered, got %d: %s", rec.Code, rec.Body.String())
	}

	// Verify nothing was persisted.
	after := do(t, r, http.MethodGet, "/api/settings", nil)
	var afterSt models.UserSettings
	decodeJSON(t, after, &afterSt)
	if afterSt.RandomModeRangeTranslToZh != beforeSt.RandomModeRangeTranslToZh {
		t.Errorf("rejected PATCH must not persist: random_mode_range_transl_to_zh changed from %q to %q",
			beforeSt.RandomModeRangeTranslToZh, afterSt.RandomModeRangeTranslToZh)
	}
}

// A narrow but non-empty per-bucket coverage (a partial ladder that still
// covers every bucket) must be accepted.
func TestPatchSettings_RandomModeRange_PartialCoverageAccepted(t *testing.T) {
	s := openTestDB(t)
	r := newRouter(s)

	payload := baseSettingsPatch()
	// Single mode spanning the full ladder covers every bucket on its own.
	payload["random_mode_range_transl_to_zh"] = "new,85-100"
	payload["random_mode_range_zh_to_transl"] = "off"
	payload["random_mode_range_zh_pinyin_to_transl"] = "off"
	payload["random_mode_range_zh_to_transl_no_sound"] = "off"
	payload["random_mode_range_voice_to_transl"] = "off"
	payload["random_mode_range_voice_to_zh"] = "off"

	rec := do(t, r, http.MethodPatch, "/api/settings", payload)
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200 for a config that still covers every bucket, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestPatchSettings_RandomModeRange_VoiceToZhInvalidRejected(t *testing.T) {
	s := openTestDB(t)
	r := newRouter(s)

	payload := baseSettingsPatch()
	payload["random_mode_range_voice_to_zh"] = "bogus"

	rec := do(t, r, http.MethodPatch, "/api/settings", payload)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("want 400 for malformed random_mode_range_voice_to_zh, got %d: %s", rec.Code, rec.Body.String())
	}
}

// TestPatchSettings_VoiceToZhModesAccepted covers issue #571: voice_to_zh is
// a valid progressive tier mode, new-word step and cycle step.
func TestPatchSettings_VoiceToZhModesAccepted(t *testing.T) {
	s := openTestDB(t)
	r := newRouter(s)

	payload := baseSettingsPatch()
	payload["prog_tier_mastered"] = "voice_to_zh"
	payload["new_word_mode_2"] = "voice_to_zh"
	payload["cycle_sequence"] = "transl_to_zh,voice_to_zh"

	rec := do(t, r, http.MethodPatch, "/api/settings", payload)
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var st models.UserSettings
	decodeJSON(t, do(t, r, http.MethodGet, "/api/settings", nil), &st)
	if st.ProgTierMastered != "voice_to_zh" || st.NewWordMode2 != "voice_to_zh" || st.CycleSequence != "transl_to_zh,voice_to_zh" {
		t.Errorf("want voice_to_zh saved, got mastered=%q step2=%q cycle=%q", st.ProgTierMastered, st.NewWordMode2, st.CycleSequence)
	}
}

// TestPatchTrainingFilters_VoiceModes covers issue #571: both voice modes
// are valid train modes, so the Train chip choice is saved.
func TestPatchTrainingFilters_VoiceModes(t *testing.T) {
	for _, mode := range []string{"voice_to_transl", "voice_to_zh"} {
		s := openTestDB(t)
		r := newRouter(s)
		rec := do(t, r, http.MethodPatch, "/api/training-filters", map[string]any{
			"mode": mode, "bucket": "", "langs": []string{"en"}, "tags": []string{},
		})
		if rec.Code != http.StatusOK {
			t.Fatalf("want 200 for mode %s, got %d: %s", mode, rec.Code, rec.Body.String())
		}
	}
}

func TestPatchTrainingFilters_Valid(t *testing.T) {
	s := openTestDB(t)
	r := newRouter(s)

	payload := map[string]any{
		"mode":       "cycle",
		"bucket":     "50-69",
		"langs":      []string{"de", "en"},
		"mnemonics":  false,
		"components": true,
		"tags":       []string{"HSK1"},
	}
	rec := do(t, r, http.MethodPatch, "/api/training-filters", payload)
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body.String())
	}

	// Verify via GET /api/settings
	rec = do(t, r, http.MethodGet, "/api/settings", nil)
	var st models.UserSettings
	decodeJSON(t, rec, &st)
	if st.TrainMode != "cycle" {
		t.Errorf("want train_mode=cycle, got %q", st.TrainMode)
	}
	if st.TrainBucket != "50-69" {
		t.Errorf("want train_bucket=50-69, got %q", st.TrainBucket)
	}
	if len(st.TrainLangs) != 2 || st.TrainLangs[0] != "de" {
		t.Errorf("want train_langs=[de en], got %v", st.TrainLangs)
	}
	if st.TrainMnemonics {
		t.Error("want train_mnemonics=false")
	}
	if !st.TrainComponents {
		t.Error("want train_components=true")
	}
	if len(st.TrainTags) != 1 || st.TrainTags[0] != "HSK1" {
		t.Errorf("want train_tags=[HSK1], got %v", st.TrainTags)
	}
}

func TestPatchTrainingFilters_ZhToTranslNoSoundAccepted(t *testing.T) {
	s := openTestDB(t)
	r := newRouter(s)

	payload := map[string]any{
		"mode":  "zh_to_transl_no_sound",
		"langs": []string{"en"},
	}
	rec := do(t, r, http.MethodPatch, "/api/training-filters", payload)
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body.String())
	}

	rec = do(t, r, http.MethodGet, "/api/settings", nil)
	var st models.UserSettings
	decodeJSON(t, rec, &st)
	if st.TrainMode != "zh_to_transl_no_sound" {
		t.Errorf("want train_mode=zh_to_transl_no_sound, got %q", st.TrainMode)
	}
}

func TestPatchTrainingFilters_InvalidMode(t *testing.T) {
	s := openTestDB(t)
	r := newRouter(s)

	payload := map[string]any{
		"mode":  "invalid_mode",
		"langs": []string{"en"},
	}
	rec := do(t, r, http.MethodPatch, "/api/training-filters", payload)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("want 400 for invalid mode, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestPatchSettings_NewWordRequire(t *testing.T) {
	s := openTestDB(t)
	r := newRouter(s)

	payload := map[string]interface{}{
		"primary_lang":           "en",
		"secondary_lang":         "de",
		"prog_new":               "transl_to_zh",
		"prog_tier_struggling":   "transl_to_zh",
		"prog_tier_learning":     "zh_pinyin_to_transl",
		"prog_tier_practicing":   "zh_to_transl",
		"prog_tier_mastered":     "random",
		"new_word_mode_0":        "transl_to_zh",
		"new_word_mode_1":        "transl_to_zh",
		"new_word_mode_2":        "zh_to_transl",
		"new_word_require_zh":    false,
		"new_word_require_trans": true,
	}
	rec := do(t, r, http.MethodPatch, "/api/settings", payload)
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body.String())
	}

	rec = do(t, r, http.MethodGet, "/api/settings", nil)
	var st models.UserSettings
	decodeJSON(t, rec, &st)
	if st.NewWordRequireZh {
		t.Error("want new_word_require_zh=false after patch")
	}
	if !st.NewWordRequireTrans {
		t.Error("want new_word_require_trans=true after patch")
	}
}

func TestPatchSettings_ZhToTranslNoSoundAccepted(t *testing.T) {
	s := openTestDB(t)
	r := newRouter(s)

	payload := map[string]interface{}{
		"primary_lang":         "en",
		"secondary_lang":       "de",
		"prog_new":             "transl_to_zh",
		"prog_tier_struggling": "transl_to_zh",
		"prog_tier_learning":   "zh_to_transl_no_sound",
		"prog_tier_practicing": "zh_to_transl",
		"prog_tier_mastered":   "random",
		"new_word_mode_0":      "transl_to_zh",
		"new_word_mode_1":      "transl_to_zh",
		"new_word_mode_2":      "zh_to_transl_no_sound",
	}
	rec := do(t, r, http.MethodPatch, "/api/settings", payload)
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body.String())
	}

	rec = do(t, r, http.MethodGet, "/api/settings", nil)
	var st models.UserSettings
	decodeJSON(t, rec, &st)
	if st.ProgTierLearning != "zh_to_transl_no_sound" {
		t.Errorf("want prog_tier_learning=zh_to_transl_no_sound, got %q", st.ProgTierLearning)
	}
	if st.NewWordMode2 != "zh_to_transl_no_sound" {
		t.Errorf("want new_word_mode_2=zh_to_transl_no_sound, got %q", st.NewWordMode2)
	}
}

func TestPatchSettings_InvalidMode(t *testing.T) {
	s := openTestDB(t)
	r := newRouter(s)

	payload := map[string]string{
		"primary_lang":         "en",
		"secondary_lang":       "de",
		"prog_new":             "invalid_mode",
		"prog_tier_struggling": "transl_to_zh",
		"prog_tier_learning":   "zh_pinyin_to_transl",
		"prog_tier_practicing": "zh_to_transl",
		"prog_tier_mastered":   "random",
		"new_word_mode_0":      "transl_to_zh",
		"new_word_mode_1":      "transl_to_zh",
		"new_word_mode_2":      "zh_to_transl",
	}
	rec := do(t, r, http.MethodPatch, "/api/settings", payload)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("want 400 for invalid mode, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestPatchSettings_SameLang(t *testing.T) {
	s := openTestDB(t)
	r := newRouter(s)

	payload := map[string]string{
		"primary_lang":         "en",
		"secondary_lang":       "en", // same as primary — invalid
		"prog_new":             "transl_to_zh",
		"prog_tier_struggling": "transl_to_zh",
		"prog_tier_learning":   "zh_pinyin_to_transl",
		"prog_tier_practicing": "zh_to_transl",
		"prog_tier_mastered":   "random",
		"new_word_mode_0":      "transl_to_zh",
		"new_word_mode_1":      "transl_to_zh",
		"new_word_mode_2":      "zh_to_transl",
	}
	rec := do(t, r, http.MethodPatch, "/api/settings", payload)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("want 400 when primary=secondary lang, got %d", rec.Code)
	}
}

func TestPatchSettings_EmptySecondaryLang(t *testing.T) {
	s := openTestDB(t)
	r := newRouter(s)

	payload := map[string]string{
		"primary_lang":         "en",
		"secondary_lang":       "", // no secondary — valid
		"prog_new":             "transl_to_zh",
		"prog_tier_struggling": "transl_to_zh",
		"prog_tier_learning":   "zh_pinyin_to_transl",
		"prog_tier_practicing": "zh_to_transl",
		"prog_tier_mastered":   "random",
		"new_word_mode_0":      "transl_to_zh",
		"new_word_mode_1":      "transl_to_zh",
		"new_word_mode_2":      "zh_to_transl",
	}
	rec := do(t, r, http.MethodPatch, "/api/settings", payload)
	if rec.Code != http.StatusOK {
		t.Errorf("want 200 for empty secondary_lang, got %d: %s", rec.Code, rec.Body.String())
	}

	// Read back and verify secondary_lang is stored as empty
	rec = do(t, r, http.MethodGet, "/api/settings", nil)
	var st models.UserSettings
	decodeJSON(t, rec, &st)
	if st.SecondaryLang != "" {
		t.Errorf("want secondary_lang empty after patch, got %q", st.SecondaryLang)
	}
}

func TestSettingsCycleSequence(t *testing.T) {
	s := openTestDB(t)
	r := newRouter(s)

	// Default cycle_sequence should be the canonical 3-step sequence.
	rec := do(t, r, http.MethodGet, "/api/settings", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET settings: want 200, got %d", rec.Code)
	}
	var st models.UserSettings
	decodeJSON(t, rec, &st)
	want := "zh_pinyin_to_transl,transl_to_zh,zh_to_transl"
	if st.CycleSequence != want {
		t.Errorf("default cycle_sequence: want %q, got %q", want, st.CycleSequence)
	}

	// PATCH with a custom sequence.
	payload := map[string]string{
		"primary_lang":         "en",
		"secondary_lang":       "",
		"prog_new":             "transl_to_zh",
		"prog_tier_struggling": "transl_to_zh",
		"prog_tier_learning":   "zh_pinyin_to_transl",
		"prog_tier_practicing": "zh_to_transl",
		"prog_tier_mastered":   "random",
		"new_word_mode_0":      "transl_to_zh",
		"new_word_mode_1":      "transl_to_zh",
		"new_word_mode_2":      "zh_to_transl",
		"cycle_sequence":       "transl_to_zh,zh_to_transl",
	}
	rec = do(t, r, http.MethodPatch, "/api/settings", payload)
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH settings: want 200, got %d: %s", rec.Code, rec.Body.String())
	}

	// Read back and verify.
	rec = do(t, r, http.MethodGet, "/api/settings", nil)
	var st2 models.UserSettings
	decodeJSON(t, rec, &st2)
	if st2.CycleSequence != "transl_to_zh,zh_to_transl" {
		t.Errorf("after PATCH cycle_sequence: want %q, got %q", "transl_to_zh,zh_to_transl", st2.CycleSequence)
	}
}

func TestSettingsCycleSequence_InvalidMode(t *testing.T) {
	s := openTestDB(t)
	r := newRouter(s)

	payload := map[string]string{
		"primary_lang":   "en",
		"secondary_lang": "",
		"prog_new":       "transl_to_zh", "prog_tier_struggling": "transl_to_zh",
		"prog_tier_learning": "zh_pinyin_to_transl", "prog_tier_practicing": "zh_to_transl",
		"prog_tier_mastered": "random",
		"new_word_mode_0":    "transl_to_zh", "new_word_mode_1": "transl_to_zh", "new_word_mode_2": "zh_to_transl",
		"cycle_sequence": "transl_to_zh,invalid_mode",
	}
	rec := do(t, r, http.MethodPatch, "/api/settings", payload)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("want 400 for invalid cycle mode, got %d", rec.Code)
	}
}

func TestSettingsCycleSequence_TooFewSteps(t *testing.T) {
	s := openTestDB(t)
	r := newRouter(s)

	payload := map[string]string{
		"primary_lang":   "en",
		"secondary_lang": "",
		"prog_new":       "transl_to_zh", "prog_tier_struggling": "transl_to_zh",
		"prog_tier_learning": "zh_pinyin_to_transl", "prog_tier_practicing": "zh_to_transl",
		"prog_tier_mastered": "random",
		"new_word_mode_0":    "transl_to_zh", "new_word_mode_1": "transl_to_zh", "new_word_mode_2": "zh_to_transl",
		"cycle_sequence": "transl_to_zh",
	}
	rec := do(t, r, http.MethodPatch, "/api/settings", payload)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("want 400 for cycle_sequence with only 1 step, got %d", rec.Code)
	}
}

func TestSettingsCycleSequence_TooManySteps(t *testing.T) {
	s := openTestDB(t)
	r := newRouter(s)

	payload := map[string]string{
		"primary_lang":   "en",
		"secondary_lang": "",
		"prog_new":       "transl_to_zh", "prog_tier_struggling": "transl_to_zh",
		"prog_tier_learning": "zh_pinyin_to_transl", "prog_tier_practicing": "zh_to_transl",
		"prog_tier_mastered": "random",
		"new_word_mode_0":    "transl_to_zh", "new_word_mode_1": "transl_to_zh", "new_word_mode_2": "zh_to_transl",
		"cycle_sequence": "transl_to_zh,zh_to_transl,zh_pinyin_to_transl,mask_pinyin,transl_to_zh,zh_to_transl,zh_pinyin_to_transl,voice_to_zh",
	}
	rec := do(t, r, http.MethodPatch, "/api/settings", payload)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("want 400 for cycle_sequence with 8 steps, got %d", rec.Code)
	}
}

// TestSettingsCycleSequence_SevenSteps covers issue #571: with Voice →
// Chinese there are 7 modes, so a cycle can have 7 steps.
func TestSettingsCycleSequence_SevenSteps(t *testing.T) {
	s := openTestDB(t)
	r := newRouter(s)

	payload := baseSettingsPatch()
	payload["cycle_sequence"] = "zh_pinyin_to_transl,transl_to_zh,zh_to_transl,zh_to_transl_no_sound,voice_to_transl,voice_to_zh,mask_pinyin"
	rec := do(t, r, http.MethodPatch, "/api/settings", payload)
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200 for cycle_sequence with 7 steps, got %d: %s", rec.Code, rec.Body.String())
	}
	var st models.UserSettings
	decodeJSON(t, do(t, r, http.MethodGet, "/api/settings", nil), &st)
	if st.CycleSequence != payload["cycle_sequence"] {
		t.Errorf("want cycle_sequence %q, got %q", payload["cycle_sequence"], st.CycleSequence)
	}
}

func TestSettingsCycleSequence_FiveSteps(t *testing.T) {
	s := openTestDB(t)
	r := newRouter(s)

	fiveStep := "transl_to_zh,zh_to_transl,zh_pinyin_to_transl,mask_pinyin,transl_to_zh"
	payload := map[string]string{
		"primary_lang":   "en",
		"secondary_lang": "",
		"prog_new":       "transl_to_zh", "prog_tier_struggling": "transl_to_zh",
		"prog_tier_learning": "zh_pinyin_to_transl", "prog_tier_practicing": "zh_to_transl",
		"prog_tier_mastered": "random",
		"new_word_mode_0":    "transl_to_zh", "new_word_mode_1": "transl_to_zh", "new_word_mode_2": "zh_to_transl",
		"cycle_sequence": fiveStep,
	}
	rec := do(t, r, http.MethodPatch, "/api/settings", payload)
	if rec.Code != http.StatusOK {
		t.Errorf("want 200 for 5-step cycle_sequence, got %d: %s", rec.Code, rec.Body.String())
	}

	rec = do(t, r, http.MethodGet, "/api/settings", nil)
	var st models.UserSettings
	decodeJSON(t, rec, &st)
	if st.CycleSequence != fiveStep {
		t.Errorf("after PATCH 5-step cycle_sequence: want %q, got %q", fiveStep, st.CycleSequence)
	}
}

// Issue #377: Cycle Mode settings only supported 5 steps; a 6th step lets a
// user select every quiz mode in one cycle sequence.
func TestSettingsCycleSequence_SixSteps(t *testing.T) {
	s := openTestDB(t)
	r := newRouter(s)

	sixStep := "transl_to_zh,zh_to_transl,zh_pinyin_to_transl,mask_pinyin,voice_to_transl,zh_to_transl_no_sound"
	payload := map[string]string{
		"primary_lang":   "en",
		"secondary_lang": "",
		"prog_new":       "transl_to_zh", "prog_tier_struggling": "transl_to_zh",
		"prog_tier_learning": "zh_pinyin_to_transl", "prog_tier_practicing": "zh_to_transl",
		"prog_tier_mastered": "random",
		"new_word_mode_0":    "transl_to_zh", "new_word_mode_1": "transl_to_zh", "new_word_mode_2": "zh_to_transl",
		"cycle_sequence": sixStep,
	}
	rec := do(t, r, http.MethodPatch, "/api/settings", payload)
	if rec.Code != http.StatusOK {
		t.Errorf("want 200 for 6-step cycle_sequence, got %d: %s", rec.Code, rec.Body.String())
	}

	rec = do(t, r, http.MethodGet, "/api/settings", nil)
	var st6 models.UserSettings
	decodeJSON(t, rec, &st6)
	if st6.CycleSequence != sixStep {
		t.Errorf("after PATCH 6-step cycle_sequence: want %q, got %q", sixStep, st6.CycleSequence)
	}
}

func TestSettingsCycleAdvanceOnSuccessOnly_DefaultFalse(t *testing.T) {
	s := openTestDB(t)
	r := newRouter(s)

	rec := do(t, r, http.MethodGet, "/api/settings", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET settings: want 200, got %d", rec.Code)
	}
	var st models.UserSettings
	decodeJSON(t, rec, &st)
	if st.CycleAdvanceOnSuccessOnly {
		t.Error("default cycle_advance_on_success_only: want false, got true")
	}
}

func TestSettingsCycleAdvanceOnSuccessOnly_RoundTrip(t *testing.T) {
	s := openTestDB(t)
	r := newRouter(s)

	payload := map[string]interface{}{
		"primary_lang":                  "en",
		"secondary_lang":                "",
		"prog_new":                      "transl_to_zh",
		"prog_tier_struggling":          "transl_to_zh",
		"prog_tier_learning":            "zh_pinyin_to_transl",
		"prog_tier_practicing":          "zh_to_transl",
		"prog_tier_mastered":            "random",
		"new_word_mode_0":               "transl_to_zh",
		"new_word_mode_1":               "transl_to_zh",
		"new_word_mode_2":               "zh_to_transl",
		"cycle_sequence":                "zh_pinyin_to_transl,transl_to_zh,zh_to_transl",
		"cycle_advance_on_success_only": true,
	}
	rec := do(t, r, http.MethodPatch, "/api/settings", payload)
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH settings: want 200, got %d: %s", rec.Code, rec.Body.String())
	}

	rec = do(t, r, http.MethodGet, "/api/settings", nil)
	var st models.UserSettings
	decodeJSON(t, rec, &st)
	if !st.CycleAdvanceOnSuccessOnly {
		t.Error("after PATCH: want cycle_advance_on_success_only=true, got false")
	}
}

func TestSettingsCycleAdvanceOnKnownOnly_DefaultFalse(t *testing.T) {
	s := openTestDB(t)
	r := newRouter(s)

	rec := do(t, r, http.MethodGet, "/api/settings", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET settings: want 200, got %d", rec.Code)
	}
	var st models.UserSettings
	decodeJSON(t, rec, &st)
	if st.CycleAdvanceOnKnownOnly {
		t.Error("default cycle_advance_on_known_only: want false, got true")
	}
}

func TestSettingsCycleAdvanceOnKnownOnly_RoundTrip(t *testing.T) {
	s := openTestDB(t)
	r := newRouter(s)

	payload := map[string]interface{}{
		"primary_lang":                "en",
		"secondary_lang":              "",
		"prog_new":                    "transl_to_zh",
		"prog_tier_struggling":        "transl_to_zh",
		"prog_tier_learning":          "zh_pinyin_to_transl",
		"prog_tier_practicing":        "zh_to_transl",
		"prog_tier_mastered":          "random",
		"new_word_mode_0":             "transl_to_zh",
		"new_word_mode_1":             "transl_to_zh",
		"new_word_mode_2":             "zh_to_transl",
		"cycle_sequence":              "zh_pinyin_to_transl,transl_to_zh,zh_to_transl",
		"cycle_advance_on_known_only": true,
	}
	rec := do(t, r, http.MethodPatch, "/api/settings", payload)
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH settings: want 200, got %d: %s", rec.Code, rec.Body.String())
	}

	rec = do(t, r, http.MethodGet, "/api/settings", nil)
	var st models.UserSettings
	decodeJSON(t, rec, &st)
	if !st.CycleAdvanceOnKnownOnly {
		t.Error("after PATCH: want cycle_advance_on_known_only=true, got false")
	}
}

func TestSettingsPatchAcceptCorrectMode(t *testing.T) {
	r := newRouter(openTestDB(t))

	payload := validSettingsPayload()
	payload["accept_correct_mode"] = "always"
	rec := do(t, r, "PATCH", "/api/settings", payload)
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH settings: want 200, got %d: %s", rec.Code, rec.Body)
	}

	rec2 := do(t, r, "GET", "/api/settings", nil)
	if rec2.Code != http.StatusOK {
		t.Fatalf("GET settings: want 200, got %d", rec2.Code)
	}
	var st models.UserSettings
	decodeJSON(t, rec2, &st)
	if st.AcceptCorrectMode != "always" {
		t.Errorf("AcceptCorrectMode: want %q, got %q", "always", st.AcceptCorrectMode)
	}
}

func TestSettingsPatchAcceptCorrectModeInvalid(t *testing.T) {
	r := newRouter(openTestDB(t))
	payload := validSettingsPayload()
	payload["accept_correct_mode"] = "banana"
	rec := do(t, r, "PATCH", "/api/settings", payload)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("want 400 for invalid accept_correct_mode, got %d", rec.Code)
	}
}

func TestGetSettings_DailyLearningDefaults(t *testing.T) {
	r := newRouter(openTestDB(t))

	rec := do(t, r, http.MethodGet, "/api/settings", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var st models.UserSettings
	decodeJSON(t, rec, &st)

	if st.MaxNewWordsPerDay < 1 {
		t.Errorf("want MaxNewWordsPerDay >= 1, got %d", st.MaxNewWordsPerDay)
	}
	if !st.SkipNewWordsVisible {
		t.Error("want SkipNewWordsVisible=true by default")
	}
	if st.BaselineDueTodayEnabled {
		t.Error("want BaselineDueTodayEnabled=false by default")
	}
	if st.BaselineDueTodayValue <= 0 {
		t.Errorf("want BaselineDueTodayValue > 0, got %d", st.BaselineDueTodayValue)
	}
	if st.BaselineStrugglingEnabled {
		t.Error("want BaselineStrugglingEnabled=false by default")
	}
	if st.BaselineStrugglingValue <= 0 {
		t.Errorf("want BaselineStrugglingValue > 0, got %d", st.BaselineStrugglingValue)
	}
	if st.BaselineLearningEnabled {
		t.Error("want BaselineLearningEnabled=false by default")
	}
	if st.BaselineLearningValue <= 0 {
		t.Errorf("want BaselineLearningValue > 0, got %d", st.BaselineLearningValue)
	}
	if st.BaselineNewBucketEnabled {
		t.Error("want BaselineNewBucketEnabled=false by default")
	}
	if st.BaselineNewBucketValue <= 0 {
		t.Errorf("want BaselineNewBucketValue > 0, got %d", st.BaselineNewBucketValue)
	}
}

func TestPatchSettings_DailyLearning(t *testing.T) {
	r := newRouter(openTestDB(t))

	payload := validSettingsPayload()
	// Overlay daily learning fields using a combined map
	type dailyPayload struct {
		PrimaryLang               string `json:"primary_lang"`
		SecondaryLang             string `json:"secondary_lang"`
		ProgNew                   string `json:"prog_new"`
		ProgTierStruggling        string `json:"prog_tier_struggling"`
		ProgTierLearning          string `json:"prog_tier_learning"`
		ProgTierPracticing        string `json:"prog_tier_practicing"`
		ProgTierMastered          string `json:"prog_tier_mastered"`
		NewWordMode0              string `json:"new_word_mode_0"`
		NewWordMode1              string `json:"new_word_mode_1"`
		NewWordMode2              string `json:"new_word_mode_2"`
		MaxNewWordsPerDay         int    `json:"max_new_words_per_day"`
		SkipNewWordsVisible       bool   `json:"skip_new_words_visible"`
		BaselineDueTodayEnabled   bool   `json:"baseline_due_today_enabled"`
		BaselineDueTodayValue     int    `json:"baseline_due_today_value"`
		BaselineStrugglingEnabled bool   `json:"baseline_struggling_enabled"`
		BaselineStrugglingValue   int    `json:"baseline_struggling_value"`
		BaselineLearningEnabled   bool   `json:"baseline_learning_enabled"`
		BaselineLearningValue     int    `json:"baseline_learning_value"`
		BaselineNewBucketEnabled  bool   `json:"baseline_new_bucket_enabled"`
		BaselineNewBucketValue    int    `json:"baseline_new_bucket_value"`
	}
	req := dailyPayload{
		PrimaryLang:               payload["primary_lang"],
		SecondaryLang:             payload["secondary_lang"],
		ProgNew:                   payload["prog_new"],
		ProgTierStruggling:        payload["prog_tier_struggling"],
		ProgTierLearning:          payload["prog_tier_learning"],
		ProgTierPracticing:        payload["prog_tier_practicing"],
		ProgTierMastered:          payload["prog_tier_mastered"],
		NewWordMode0:              payload["new_word_mode_0"],
		NewWordMode1:              payload["new_word_mode_1"],
		NewWordMode2:              payload["new_word_mode_2"],
		MaxNewWordsPerDay:         3,
		SkipNewWordsVisible:       false,
		BaselineDueTodayEnabled:   true,
		BaselineDueTodayValue:     15,
		BaselineStrugglingEnabled: true,
		BaselineStrugglingValue:   8,
		BaselineLearningEnabled:   false,
		BaselineLearningValue:     20,
		BaselineNewBucketEnabled:  true,
		BaselineNewBucketValue:    3,
	}
	rec := do(t, r, http.MethodPatch, "/api/settings", req)
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body.String())
	}

	rec = do(t, r, http.MethodGet, "/api/settings", nil)
	var st models.UserSettings
	decodeJSON(t, rec, &st)

	if st.MaxNewWordsPerDay != 3 {
		t.Errorf("want MaxNewWordsPerDay=3, got %d", st.MaxNewWordsPerDay)
	}
	if st.SkipNewWordsVisible {
		t.Error("want SkipNewWordsVisible=false after patch")
	}
	if !st.BaselineDueTodayEnabled {
		t.Error("want BaselineDueTodayEnabled=true after patch")
	}
	if st.BaselineDueTodayValue != 15 {
		t.Errorf("want BaselineDueTodayValue=15, got %d", st.BaselineDueTodayValue)
	}
	if !st.BaselineStrugglingEnabled {
		t.Error("want BaselineStrugglingEnabled=true after patch")
	}
	if st.BaselineStrugglingValue != 8 {
		t.Errorf("want BaselineStrugglingValue=8, got %d", st.BaselineStrugglingValue)
	}
	if st.BaselineLearningEnabled {
		t.Error("want BaselineLearningEnabled=false after patch")
	}
	if !st.BaselineNewBucketEnabled {
		t.Error("want BaselineNewBucketEnabled=true after patch")
	}
	if st.BaselineNewBucketValue != 3 {
		t.Errorf("want BaselineNewBucketValue=3, got %d", st.BaselineNewBucketValue)
	}
}

func TestPatchSettings_BaselineNewBucketValue_Invalid(t *testing.T) {
	r := newRouter(openTestDB(t))

	payload := validSettingsPayload()
	type dailyPayload struct {
		PrimaryLang            string `json:"primary_lang"`
		SecondaryLang          string `json:"secondary_lang"`
		ProgNew                string `json:"prog_new"`
		ProgTierStruggling     string `json:"prog_tier_struggling"`
		ProgTierLearning       string `json:"prog_tier_learning"`
		ProgTierPracticing     string `json:"prog_tier_practicing"`
		ProgTierMastered       string `json:"prog_tier_mastered"`
		NewWordMode0           string `json:"new_word_mode_0"`
		NewWordMode1           string `json:"new_word_mode_1"`
		NewWordMode2           string `json:"new_word_mode_2"`
		BaselineNewBucketValue int    `json:"baseline_new_bucket_value"`
	}
	req := dailyPayload{
		PrimaryLang:            payload["primary_lang"],
		SecondaryLang:          payload["secondary_lang"],
		ProgNew:                payload["prog_new"],
		ProgTierStruggling:     payload["prog_tier_struggling"],
		ProgTierLearning:       payload["prog_tier_learning"],
		ProgTierPracticing:     payload["prog_tier_practicing"],
		ProgTierMastered:       payload["prog_tier_mastered"],
		NewWordMode0:           payload["new_word_mode_0"],
		NewWordMode1:           payload["new_word_mode_1"],
		NewWordMode2:           payload["new_word_mode_2"],
		BaselineNewBucketValue: -1,
	}
	rec := do(t, r, http.MethodPatch, "/api/settings", req)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("want 400 for negative baseline_new_bucket_value, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestPatchSettings_MaxNewWordsPerDay_Invalid(t *testing.T) {
	r := newRouter(openTestDB(t))

	type payload struct {
		PrimaryLang        string `json:"primary_lang"`
		SecondaryLang      string `json:"secondary_lang"`
		ProgNew            string `json:"prog_new"`
		ProgTierStruggling string `json:"prog_tier_struggling"`
		ProgTierLearning   string `json:"prog_tier_learning"`
		ProgTierPracticing string `json:"prog_tier_practicing"`
		ProgTierMastered   string `json:"prog_tier_mastered"`
		NewWordMode0       string `json:"new_word_mode_0"`
		NewWordMode1       string `json:"new_word_mode_1"`
		NewWordMode2       string `json:"new_word_mode_2"`
		MaxNewWordsPerDay  int    `json:"max_new_words_per_day"`
	}
	rec := do(t, r, http.MethodPatch, "/api/settings", payload{
		PrimaryLang:        "en",
		SecondaryLang:      "de",
		ProgNew:            "zh_to_transl",
		ProgTierStruggling: "transl_to_zh",
		ProgTierLearning:   "zh_pinyin_to_transl",
		ProgTierPracticing: "zh_to_transl",
		ProgTierMastered:   "random",
		NewWordMode0:       "transl_to_zh",
		NewWordMode1:       "zh_pinyin_to_transl",
		NewWordMode2:       "zh_to_transl",
		MaxNewWordsPerDay:  0,
	})
	if rec.Code != http.StatusBadRequest {
		t.Errorf("want 400 for max_new_words_per_day=0, got %d", rec.Code)
	}
}

func TestGetSettings_CooldownDefault(t *testing.T) {
	r := newRouter(openTestDB(t))
	rec := do(t, r, http.MethodGet, "/api/settings", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d", rec.Code)
	}
	var st models.UserSettings
	decodeJSON(t, rec, &st)
	if st.NewWordCooldownMinutes < 0 {
		t.Errorf("want NewWordCooldownMinutes >= 0, got %d", st.NewWordCooldownMinutes)
	}
}

func TestPatchSettings_Cooldown(t *testing.T) {
	r := newRouter(openTestDB(t))

	type payload struct {
		PrimaryLang            string `json:"primary_lang"`
		SecondaryLang          string `json:"secondary_lang"`
		ProgNew                string `json:"prog_new"`
		ProgTierStruggling     string `json:"prog_tier_struggling"`
		ProgTierLearning       string `json:"prog_tier_learning"`
		ProgTierPracticing     string `json:"prog_tier_practicing"`
		ProgTierMastered       string `json:"prog_tier_mastered"`
		NewWordMode0           string `json:"new_word_mode_0"`
		NewWordMode1           string `json:"new_word_mode_1"`
		NewWordMode2           string `json:"new_word_mode_2"`
		MaxNewWordsPerDay      int    `json:"max_new_words_per_day"`
		NewWordCooldownMinutes int    `json:"new_word_cooldown_minutes"`
	}
	rec := do(t, r, http.MethodPatch, "/api/settings", payload{
		PrimaryLang:            "en",
		SecondaryLang:          "de",
		ProgNew:                "zh_to_transl",
		ProgTierStruggling:     "transl_to_zh",
		ProgTierLearning:       "zh_pinyin_to_transl",
		ProgTierPracticing:     "zh_to_transl",
		ProgTierMastered:       "random",
		NewWordMode0:           "transl_to_zh",
		NewWordMode1:           "zh_pinyin_to_transl",
		NewWordMode2:           "zh_to_transl",
		MaxNewWordsPerDay:      5,
		NewWordCooldownMinutes: 30,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body)
	}

	rec = do(t, r, http.MethodGet, "/api/settings", nil)
	var st models.UserSettings
	decodeJSON(t, rec, &st)
	if st.NewWordCooldownMinutes != 30 {
		t.Errorf("want NewWordCooldownMinutes=30, got %d", st.NewWordCooldownMinutes)
	}
}

func TestSettingsPatch_GamificationFields(t *testing.T) {
	s := openTestDB(t)
	r := newRouter(s)
	body := baseSettingsPatch()
	body["gamification_enabled"] = true
	body["gamification_frequency"] = 10
	rec := do(t, r, "PATCH", "/api/settings", body)
	if rec.Code != http.StatusOK {
		t.Fatalf("patch status %d: %s", rec.Code, rec.Body.String())
	}
	rec2 := do(t, r, "GET", "/api/settings", nil)
	var st map[string]any
	decodeJSON(t, rec2, &st)
	if st["gamification_enabled"] != true {
		t.Errorf("gamification_enabled: got %v", st["gamification_enabled"])
	}
	if st["gamification_frequency"].(float64) != 10 {
		t.Errorf("gamification_frequency: got %v", st["gamification_frequency"])
	}
}

// TestSettingsPatch_GamificationEnabled_OmittedPreservesExisting guards
// against a regression where saving a PATCH payload that doesn't include
// gamification_enabled (e.g. from the Daily Learning, Training Mode, Cycle
// Mode, Language, or Accept-as-correct save buttons in settings.js — none of
// which currently send this field) silently resets it to false, even though
// the user only intended to change a different section.
func TestSettingsPatch_GamificationEnabled_OmittedPreservesExisting(t *testing.T) {
	s := openTestDB(t)
	r := newRouter(s)

	body := baseSettingsPatch()
	body["gamification_enabled"] = true
	rec := do(t, r, "PATCH", "/api/settings", body)
	if rec.Code != http.StatusOK {
		t.Fatalf("patch status %d: %s", rec.Code, rec.Body.String())
	}

	// Save again without the field, as every non-Gamification settings card does.
	body2 := baseSettingsPatch()
	rec2 := do(t, r, "PATCH", "/api/settings", body2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("patch status %d: %s", rec2.Code, rec2.Body.String())
	}

	rec3 := do(t, r, "GET", "/api/settings", nil)
	var st map[string]any
	decodeJSON(t, rec3, &st)
	if st["gamification_enabled"] != true {
		t.Errorf("want gamification_enabled preserved as true, got %v", st["gamification_enabled"])
	}
}

func TestSettingsPatch_GamificationFrequencyValidation(t *testing.T) {
	s := openTestDB(t)
	r := newRouter(s)
	for _, freq := range []int{0, 1441} {
		body := baseSettingsPatch()
		body["gamification_frequency"] = freq
		rec := do(t, r, "PATCH", "/api/settings", body)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("frequency=%d: expected 400, got %d", freq, rec.Code)
		}
	}
}

func TestSettingsPatch_ComponentCoverageThreshold(t *testing.T) {
	s := openTestDB(t)
	r := newRouter(s)
	body := baseSettingsPatch()
	body["component_coverage_threshold"] = 7.5
	rec := do(t, r, "PATCH", "/api/settings", body)
	if rec.Code != http.StatusOK {
		t.Fatalf("patch status %d: %s", rec.Code, rec.Body.String())
	}
	rec2 := do(t, r, "GET", "/api/settings", nil)
	var st map[string]any
	decodeJSON(t, rec2, &st)
	if st["component_coverage_threshold"].(float64) != 7.5 {
		t.Errorf("component_coverage_threshold: got %v", st["component_coverage_threshold"])
	}
}

func TestSettingsPatch_ComponentCoverageThresholdValidation(t *testing.T) {
	s := openTestDB(t)
	r := newRouter(s)
	for _, v := range []float64{-1, 100.1, 150} {
		body := baseSettingsPatch()
		body["component_coverage_threshold"] = v
		rec := do(t, r, "PATCH", "/api/settings", body)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("threshold=%v: expected 400, got %d", v, rec.Code)
		}
	}
}

func TestSettingsPatch_ComponentCoverageThreshold_OmittedPreservesExisting(t *testing.T) {
	s := openTestDB(t)
	r := newRouter(s)
	body := baseSettingsPatch()
	body["component_coverage_threshold"] = 5
	rec := do(t, r, "PATCH", "/api/settings", body)
	if rec.Code != http.StatusOK {
		t.Fatalf("patch status %d: %s", rec.Code, rec.Body.String())
	}

	// Saving again without the field must preserve the previously-set value
	// rather than resetting it to 0 — the same nil-preserving pattern used by
	// max_new_words_per_day / gamification_frequency.
	body2 := baseSettingsPatch()
	rec2 := do(t, r, "PATCH", "/api/settings", body2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("patch status %d: %s", rec2.Code, rec2.Body.String())
	}

	rec3 := do(t, r, "GET", "/api/settings", nil)
	var st map[string]any
	decodeJSON(t, rec3, &st)
	if st["component_coverage_threshold"].(float64) != 5 {
		t.Errorf("want threshold preserved at 5, got %v", st["component_coverage_threshold"])
	}
}

func TestSettingsPatch_BlurPinyin(t *testing.T) {
	s := openTestDB(t)
	r := newRouter(s)

	rec := do(t, r, "GET", "/api/settings", nil)
	var st map[string]any
	decodeJSON(t, rec, &st)
	if st["blur_pinyin"] != false {
		t.Errorf("blur_pinyin: want false by default, got %v", st["blur_pinyin"])
	}

	body := baseSettingsPatch()
	body["blur_pinyin"] = true
	rec = do(t, r, "PATCH", "/api/settings", body)
	if rec.Code != http.StatusOK {
		t.Fatalf("patch status %d: %s", rec.Code, rec.Body.String())
	}
	rec2 := do(t, r, "GET", "/api/settings", nil)
	decodeJSON(t, rec2, &st)
	if st["blur_pinyin"] != true {
		t.Errorf("blur_pinyin: want true after update, got %v", st["blur_pinyin"])
	}
}

func TestSettingsPatch_NoAutoVoiceOnBlur(t *testing.T) {
	s := openTestDB(t)
	r := newRouter(s)

	rec := do(t, r, "GET", "/api/settings", nil)
	var st map[string]any
	decodeJSON(t, rec, &st)
	if st["no_auto_voice_on_blur"] != false {
		t.Errorf("no_auto_voice_on_blur: want false by default, got %v", st["no_auto_voice_on_blur"])
	}

	body := baseSettingsPatch()
	body["no_auto_voice_on_blur"] = true
	rec = do(t, r, "PATCH", "/api/settings", body)
	if rec.Code != http.StatusOK {
		t.Fatalf("patch status %d: %s", rec.Code, rec.Body.String())
	}
	rec2 := do(t, r, "GET", "/api/settings", nil)
	decodeJSON(t, rec2, &st)
	if st["no_auto_voice_on_blur"] != true {
		t.Errorf("no_auto_voice_on_blur: want true after update, got %v", st["no_auto_voice_on_blur"])
	}
}

func TestSettingsPatch_SentenceBlank(t *testing.T) {
	s := openTestDB(t)
	r := newRouter(s)

	rec := do(t, r, "GET", "/api/settings", nil)
	var st map[string]any
	decodeJSON(t, rec, &st)
	if st["sentence_blank_enabled"] != false {
		t.Errorf("sentence_blank_enabled: want false by default, got %v", st["sentence_blank_enabled"])
	}
	if st["sentence_blank_ratio"] != float64(20) {
		t.Errorf("sentence_blank_ratio: want 20 by default, got %v", st["sentence_blank_ratio"])
	}

	body := baseSettingsPatch()
	body["sentence_blank_enabled"] = true
	body["sentence_blank_ratio"] = 50
	rec = do(t, r, "PATCH", "/api/settings", body)
	if rec.Code != http.StatusOK {
		t.Fatalf("patch status %d: %s", rec.Code, rec.Body.String())
	}
	rec2 := do(t, r, "GET", "/api/settings", nil)
	decodeJSON(t, rec2, &st)
	if st["sentence_blank_enabled"] != true {
		t.Errorf("sentence_blank_enabled: want true after update, got %v", st["sentence_blank_enabled"])
	}
	if st["sentence_blank_ratio"] != float64(50) {
		t.Errorf("sentence_blank_ratio: want 50 after update, got %v", st["sentence_blank_ratio"])
	}
}

// Issue #640: the bold missing word on sentence cards is on by default.
func TestSettingsPatch_SentenceHighlight(t *testing.T) {
	s := openTestDB(t)
	r := newRouter(s)

	rec := do(t, r, "GET", "/api/settings", nil)
	var st map[string]any
	decodeJSON(t, rec, &st)
	if st["sentence_highlight_enabled"] != true {
		t.Errorf("sentence_highlight_enabled: want true by default, got %v", st["sentence_highlight_enabled"])
	}

	body := baseSettingsPatch()
	body["sentence_highlight_enabled"] = false
	rec = do(t, r, "PATCH", "/api/settings", body)
	if rec.Code != http.StatusOK {
		t.Fatalf("patch status %d: %s", rec.Code, rec.Body.String())
	}
	rec2 := do(t, r, "GET", "/api/settings", nil)
	decodeJSON(t, rec2, &st)
	if st["sentence_highlight_enabled"] != false {
		t.Errorf("sentence_highlight_enabled: want false after update, got %v", st["sentence_highlight_enabled"])
	}
}

func TestSettingsPatch_SentenceBlankRatio_Invalid(t *testing.T) {
	s := openTestDB(t)
	r := newRouter(s)

	body := baseSettingsPatch()
	body["sentence_blank_ratio"] = 101
	rec := do(t, r, "PATCH", "/api/settings", body)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("want 400 for out-of-range ratio, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestSettingsPatch_TranslationRanking(t *testing.T) {
	s := openTestDB(t)
	r := newRouter(s)

	rec := do(t, r, "GET", "/api/settings", nil)
	var st map[string]any
	decodeJSON(t, rec, &st)
	if st["translation_ranking_enabled"] != false {
		t.Errorf("translation_ranking_enabled: want false by default, got %v", st["translation_ranking_enabled"])
	}
	if st["max_translations_shown"] != float64(3) {
		t.Errorf("max_translations_shown: want 3 by default, got %v", st["max_translations_shown"])
	}
	if st["translation_hide_unranked"] != false {
		t.Errorf("translation_hide_unranked: want false by default, got %v", st["translation_hide_unranked"])
	}

	body := baseSettingsPatch()
	body["translation_ranking_enabled"] = true
	body["max_translations_shown"] = 5
	body["translation_hide_unranked"] = true
	rec = do(t, r, "PATCH", "/api/settings", body)
	if rec.Code != http.StatusOK {
		t.Fatalf("patch status %d: %s", rec.Code, rec.Body.String())
	}
	rec2 := do(t, r, "GET", "/api/settings", nil)
	decodeJSON(t, rec2, &st)
	if st["translation_ranking_enabled"] != true {
		t.Errorf("translation_ranking_enabled: want true after update, got %v", st["translation_ranking_enabled"])
	}
	if st["max_translations_shown"] != float64(5) {
		t.Errorf("max_translations_shown: want 5 after update, got %v", st["max_translations_shown"])
	}
	if st["translation_hide_unranked"] != true {
		t.Errorf("translation_hide_unranked: want true after update, got %v", st["translation_hide_unranked"])
	}
}

func TestSettingsPatch_TranslationUserOrder(t *testing.T) {
	s := openTestDB(t)
	r := newRouter(s)

	rec := do(t, r, "GET", "/api/settings", nil)
	var st map[string]any
	decodeJSON(t, rec, &st)
	if st["translation_user_order"] != "first" {
		t.Errorf("translation_user_order: want first by default, got %v", st["translation_user_order"])
	}

	body := baseSettingsPatch()
	body["translation_user_order"] = "last"
	rec = do(t, r, "PATCH", "/api/settings", body)
	if rec.Code != http.StatusOK {
		t.Fatalf("patch status %d: %s", rec.Code, rec.Body.String())
	}
	decodeJSON(t, do(t, r, "GET", "/api/settings", nil), &st)
	if st["translation_user_order"] != "last" {
		t.Errorf("translation_user_order: want last after update, got %v", st["translation_user_order"])
	}

	// Omitting the field keeps the stored value.
	rec = do(t, r, "PATCH", "/api/settings", baseSettingsPatch())
	if rec.Code != http.StatusOK {
		t.Fatalf("patch status %d: %s", rec.Code, rec.Body.String())
	}
	decodeJSON(t, do(t, r, "GET", "/api/settings", nil), &st)
	if st["translation_user_order"] != "last" {
		t.Errorf("translation_user_order: want last kept when omitted, got %v", st["translation_user_order"])
	}
}

func TestSettingsPatch_TranslationUserOrder_Invalid(t *testing.T) {
	s := openTestDB(t)
	r := newRouter(s)

	body := baseSettingsPatch()
	body["translation_user_order"] = "middle"
	rec := do(t, r, "PATCH", "/api/settings", body)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("want 400 for invalid translation_user_order, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestSettingsPatch_CelebrateBucketChange(t *testing.T) {
	s := openTestDB(t)
	r := newRouter(s)

	rec := do(t, r, "GET", "/api/settings", nil)
	var st map[string]any
	decodeJSON(t, rec, &st)
	if st["celebrate_bucket_change"] != false {
		t.Errorf("celebrate_bucket_change: want false by default, got %v", st["celebrate_bucket_change"])
	}

	body := baseSettingsPatch()
	body["celebrate_bucket_change"] = true
	rec = do(t, r, "PATCH", "/api/settings", body)
	if rec.Code != http.StatusOK {
		t.Fatalf("patch status %d: %s", rec.Code, rec.Body.String())
	}
	rec2 := do(t, r, "GET", "/api/settings", nil)
	decodeJSON(t, rec2, &st)
	if st["celebrate_bucket_change"] != true {
		t.Errorf("celebrate_bucket_change: want true after update, got %v", st["celebrate_bucket_change"])
	}
}

func TestSettingsPatch_SkipRevealAnswer(t *testing.T) {
	s := openTestDB(t)
	r := newRouter(s)

	rec := do(t, r, "GET", "/api/settings", nil)
	var st map[string]any
	decodeJSON(t, rec, &st)
	if st["skip_reveal_answer"] != false {
		t.Errorf("skip_reveal_answer: want false by default, got %v", st["skip_reveal_answer"])
	}

	body := baseSettingsPatch()
	body["skip_reveal_answer"] = true
	rec = do(t, r, "PATCH", "/api/settings", body)
	if rec.Code != http.StatusOK {
		t.Fatalf("patch status %d: %s", rec.Code, rec.Body.String())
	}
	rec2 := do(t, r, "GET", "/api/settings", nil)
	decodeJSON(t, rec2, &st)
	if st["skip_reveal_answer"] != true {
		t.Errorf("skip_reveal_answer: want true after update, got %v", st["skip_reveal_answer"])
	}
}

func TestSettingsPatch_WrongAnswerRetryMode(t *testing.T) {
	s := openTestDB(t)
	r := newRouter(s)

	rec := do(t, r, "GET", "/api/settings", nil)
	var st map[string]any
	decodeJSON(t, rec, &st)
	if st["wrong_answer_retry_mode"] != "off" {
		t.Errorf("wrong_answer_retry_mode: want %q by default, got %v", "off", st["wrong_answer_retry_mode"])
	}

	for _, mode := range []string{"matched", "both", "off"} {
		body := baseSettingsPatch()
		body["wrong_answer_retry_mode"] = mode
		rec = do(t, r, "PATCH", "/api/settings", body)
		if rec.Code != http.StatusOK {
			t.Fatalf("patch status %d: %s", rec.Code, rec.Body.String())
		}
		rec2 := do(t, r, "GET", "/api/settings", nil)
		decodeJSON(t, rec2, &st)
		if st["wrong_answer_retry_mode"] != mode {
			t.Errorf("wrong_answer_retry_mode: want %q after update, got %v", mode, st["wrong_answer_retry_mode"])
		}
	}
}

func TestSettingsPatchWrongAnswerRetryModeInvalid(t *testing.T) {
	s := openTestDB(t)
	r := newRouter(s)

	body := baseSettingsPatch()
	body["wrong_answer_retry_mode"] = "banana"
	rec := do(t, r, "PATCH", "/api/settings", body)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("want 400 for invalid wrong_answer_retry_mode, got %d", rec.Code)
	}
}

func TestSettingsPatch_GameModeFields(t *testing.T) {
	s := openTestDB(t)
	r := newRouter(s)

	rec := do(t, r, "GET", "/api/settings", nil)
	var st map[string]any
	decodeJSON(t, rec, &st)
	for _, field := range []string{"game_mode_mismatch", "game_mode_newest", "game_mode_hardest", "game_mode_last_mistakes"} {
		if st[field] != true {
			t.Errorf("%s: want true by default, got %v", field, st[field])
		}
	}

	body := baseSettingsPatch()
	body["game_mode_mismatch"] = true
	body["game_mode_newest"] = false
	body["game_mode_hardest"] = true
	body["game_mode_last_mistakes"] = false
	rec = do(t, r, "PATCH", "/api/settings", body)
	if rec.Code != http.StatusOK {
		t.Fatalf("patch status %d: %s", rec.Code, rec.Body.String())
	}
	rec2 := do(t, r, "GET", "/api/settings", nil)
	decodeJSON(t, rec2, &st)
	if st["game_mode_mismatch"] != true || st["game_mode_newest"] != false ||
		st["game_mode_hardest"] != true || st["game_mode_last_mistakes"] != false {
		t.Errorf("game mode fields after update: %+v", st)
	}
}

func TestSettingsPatch_GamificationHidePinyinFromBucket(t *testing.T) {
	s := openTestDB(t)
	r := newRouter(s)

	rec := do(t, r, "GET", "/api/settings", nil)
	var st map[string]any
	decodeJSON(t, rec, &st)
	if st["gamification_hide_pinyin_from_bucket"] != "70-84" {
		t.Errorf("default gamification_hide_pinyin_from_bucket: want %q, got %v", "70-84", st["gamification_hide_pinyin_from_bucket"])
	}

	body := baseSettingsPatch()
	body["gamification_hide_pinyin_from_bucket"] = "85-100"
	rec = do(t, r, "PATCH", "/api/settings", body)
	if rec.Code != http.StatusOK {
		t.Fatalf("patch status %d: %s", rec.Code, rec.Body.String())
	}
	rec2 := do(t, r, "GET", "/api/settings", nil)
	decodeJSON(t, rec2, &st)
	if st["gamification_hide_pinyin_from_bucket"] != "85-100" {
		t.Errorf("gamification_hide_pinyin_from_bucket after update: %v", st["gamification_hide_pinyin_from_bucket"])
	}
}

func TestSettingsPatch_GamificationHidePinyinFromBucket_Invalid(t *testing.T) {
	s := openTestDB(t)
	r := newRouter(s)

	body := baseSettingsPatch()
	body["gamification_hide_pinyin_from_bucket"] = "bogus"
	rec := do(t, r, "PATCH", "/api/settings", body)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid bucket, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestSettingsPatch_GamificationHidePinyinFromBucket_EmptyDefaultsToPracticing(t *testing.T) {
	s := openTestDB(t)
	r := newRouter(s)

	body := baseSettingsPatch()
	body["gamification_hide_pinyin_from_bucket"] = ""
	rec := do(t, r, "PATCH", "/api/settings", body)
	if rec.Code != http.StatusOK {
		t.Fatalf("patch status %d: %s", rec.Code, rec.Body.String())
	}
	rec2 := do(t, r, "GET", "/api/settings", nil)
	var st map[string]any
	decodeJSON(t, rec2, &st)
	if st["gamification_hide_pinyin_from_bucket"] != "70-84" {
		t.Errorf("empty gamification_hide_pinyin_from_bucket should default to 70-84, got %v", st["gamification_hide_pinyin_from_bucket"])
	}
}

func TestSettingsPatch_MatchGamePinyinReveal(t *testing.T) {
	s := openTestDB(t)
	r := newRouter(s)

	rec := do(t, r, "GET", "/api/settings", nil)
	var st map[string]any
	decodeJSON(t, rec, &st)
	if st["match_game_pinyin_reveal"] != "always" {
		t.Errorf("default match_game_pinyin_reveal: want %q, got %v", "always", st["match_game_pinyin_reveal"])
	}

	body := baseSettingsPatch()
	body["match_game_pinyin_reveal"] = "after_correct"
	rec = do(t, r, "PATCH", "/api/settings", body)
	if rec.Code != http.StatusOK {
		t.Fatalf("patch status %d: %s", rec.Code, rec.Body.String())
	}
	rec2 := do(t, r, "GET", "/api/settings", nil)
	decodeJSON(t, rec2, &st)
	if st["match_game_pinyin_reveal"] != "after_correct" {
		t.Errorf("match_game_pinyin_reveal after update: %v", st["match_game_pinyin_reveal"])
	}
}

func TestSettingsPatch_MatchGamePinyinReveal_Invalid(t *testing.T) {
	s := openTestDB(t)
	r := newRouter(s)

	body := baseSettingsPatch()
	body["match_game_pinyin_reveal"] = "bogus"
	rec := do(t, r, "PATCH", "/api/settings", body)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid match_game_pinyin_reveal, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestSettingsPatch_MatchGamePinyinReveal_EmptyDefaultsToAlways(t *testing.T) {
	s := openTestDB(t)
	r := newRouter(s)

	body := baseSettingsPatch()
	body["match_game_pinyin_reveal"] = ""
	rec := do(t, r, "PATCH", "/api/settings", body)
	if rec.Code != http.StatusOK {
		t.Fatalf("patch status %d: %s", rec.Code, rec.Body.String())
	}
	rec2 := do(t, r, "GET", "/api/settings", nil)
	var st map[string]any
	decodeJSON(t, rec2, &st)
	if st["match_game_pinyin_reveal"] != "always" {
		t.Errorf("empty match_game_pinyin_reveal should default to always, got %v", st["match_game_pinyin_reveal"])
	}
}

func TestSettingsPatch_MatchGameSM2Update(t *testing.T) {
	s := openTestDB(t)
	r := newRouter(s)

	rec := do(t, r, "GET", "/api/settings", nil)
	var st map[string]any
	decodeJSON(t, rec, &st)
	if st["match_game_sm2_update"] != "always" {
		t.Errorf("default match_game_sm2_update: want %q, got %v", "always", st["match_game_sm2_update"])
	}

	for _, v := range []string{"never", "wrong_only", "always"} {
		body := baseSettingsPatch()
		body["match_game_sm2_update"] = v
		rec = do(t, r, "PATCH", "/api/settings", body)
		if rec.Code != http.StatusOK {
			t.Fatalf("patch %q status %d: %s", v, rec.Code, rec.Body.String())
		}
		rec2 := do(t, r, "GET", "/api/settings", nil)
		decodeJSON(t, rec2, &st)
		if st["match_game_sm2_update"] != v {
			t.Errorf("match_game_sm2_update after update to %q: %v", v, st["match_game_sm2_update"])
		}
	}
}

func TestSettingsPatch_MatchGameShowSummary(t *testing.T) {
	s := openTestDB(t)
	r := newRouter(s)

	rec := do(t, r, "GET", "/api/settings", nil)
	var st map[string]any
	decodeJSON(t, rec, &st)
	if st["match_game_show_summary"] != true {
		t.Errorf("default match_game_show_summary: want true, got %v", st["match_game_show_summary"])
	}

	body := baseSettingsPatch()
	body["match_game_show_summary"] = false
	if rec = do(t, r, "PATCH", "/api/settings", body); rec.Code != http.StatusOK {
		t.Fatalf("patch status %d: %s", rec.Code, rec.Body.String())
	}
	decodeJSON(t, do(t, r, "GET", "/api/settings", nil), &st)
	if st["match_game_show_summary"] != false {
		t.Errorf("after patch false: got %v", st["match_game_show_summary"])
	}

	// A client that omits the field must not reset the stored value.
	if rec = do(t, r, "PATCH", "/api/settings", baseSettingsPatch()); rec.Code != http.StatusOK {
		t.Fatalf("patch status %d: %s", rec.Code, rec.Body.String())
	}
	decodeJSON(t, do(t, r, "GET", "/api/settings", nil), &st)
	if st["match_game_show_summary"] != false {
		t.Errorf("omitted field should keep false, got %v", st["match_game_show_summary"])
	}
}

func TestSettingsPatch_MatchGameSM2Update_Invalid(t *testing.T) {
	s := openTestDB(t)
	r := newRouter(s)

	body := baseSettingsPatch()
	body["match_game_sm2_update"] = "bogus"
	rec := do(t, r, "PATCH", "/api/settings", body)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid match_game_sm2_update, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestSettingsPatch_MatchGameSM2Update_EmptyDefaultsToAlways(t *testing.T) {
	s := openTestDB(t)
	r := newRouter(s)

	body := baseSettingsPatch()
	body["match_game_sm2_update"] = "never"
	do(t, r, "PATCH", "/api/settings", body)
	body["match_game_sm2_update"] = ""
	rec := do(t, r, "PATCH", "/api/settings", body)
	if rec.Code != http.StatusOK {
		t.Fatalf("patch status %d: %s", rec.Code, rec.Body.String())
	}
	rec2 := do(t, r, "GET", "/api/settings", nil)
	var st map[string]any
	decodeJSON(t, rec2, &st)
	if st["match_game_sm2_update"] != "always" {
		t.Errorf("empty match_game_sm2_update should default to always, got %v", st["match_game_sm2_update"])
	}
}

// TestSettingsPatch_BaselineAccuracy covers issue #484: the accuracy baseline
// is off by default (70%) and round-trips through PATCH/GET.
func TestSettingsPatch_BaselineAccuracy(t *testing.T) {
	r := newRouter(openTestDB(t))

	rec := do(t, r, "GET", "/api/settings", nil)
	var st models.UserSettings
	decodeJSON(t, rec, &st)
	if st.BaselineAccuracyEnabled || st.BaselineAccuracyValue != 70 {
		t.Errorf("want default off/70, got %v/%d", st.BaselineAccuracyEnabled, st.BaselineAccuracyValue)
	}

	body := baseSettingsPatch()
	body["baseline_accuracy_enabled"] = true
	body["baseline_accuracy_value"] = 60
	rec = do(t, r, "PATCH", "/api/settings", body)
	if rec.Code != http.StatusOK {
		t.Fatalf("patch status %d: %s", rec.Code, rec.Body.String())
	}
	rec = do(t, r, "GET", "/api/settings", nil)
	decodeJSON(t, rec, &st)
	if !st.BaselineAccuracyEnabled || st.BaselineAccuracyValue != 60 {
		t.Errorf("want on/60 after patch, got %v/%d", st.BaselineAccuracyEnabled, st.BaselineAccuracyValue)
	}
}

func TestSettingsPatch_BaselineAccuracy_Invalid(t *testing.T) {
	r := newRouter(openTestDB(t))
	for _, v := range []int{-1, 101} {
		body := baseSettingsPatch()
		body["baseline_accuracy_value"] = v
		if rec := do(t, r, "PATCH", "/api/settings", body); rec.Code != http.StatusBadRequest {
			t.Errorf("value %d: want 400, got %d: %s", v, rec.Code, rec.Body.String())
		}
	}
}

func TestSettingsPatch_AutoplayAlways(t *testing.T) {
	s := openTestDB(t)
	r := newRouter(s)

	rec := do(t, r, "GET", "/api/settings", nil)
	var st map[string]any
	decodeJSON(t, rec, &st)
	if st["autoplay_always"] != false {
		t.Errorf("autoplay_always: want false by default, got %v", st["autoplay_always"])
	}

	body := baseSettingsPatch()
	body["autoplay_always"] = true
	rec = do(t, r, "PATCH", "/api/settings", body)
	if rec.Code != http.StatusOK {
		t.Fatalf("patch status %d: %s", rec.Code, rec.Body.String())
	}
	rec = do(t, r, "GET", "/api/settings", nil)
	decodeJSON(t, rec, &st)
	if st["autoplay_always"] != true {
		t.Errorf("autoplay_always: want true after update, got %v", st["autoplay_always"])
	}
}

func TestSettingsPatch_Autofocus(t *testing.T) {
	s := openTestDB(t)
	r := newRouter(s)

	rec := do(t, r, "GET", "/api/settings", nil)
	var st map[string]any
	decodeJSON(t, rec, &st)
	if st["autofocus_desktop"] != true {
		t.Errorf("autofocus_desktop: want true by default, got %v", st["autofocus_desktop"])
	}
	if st["autofocus_mobile"] != false {
		t.Errorf("autofocus_mobile: want false by default, got %v", st["autofocus_mobile"])
	}

	body := baseSettingsPatch()
	body["autofocus_desktop"] = false
	body["autofocus_mobile"] = true
	rec = do(t, r, "PATCH", "/api/settings", body)
	if rec.Code != http.StatusOK {
		t.Fatalf("patch status %d: %s", rec.Code, rec.Body.String())
	}
	rec = do(t, r, "GET", "/api/settings", nil)
	decodeJSON(t, rec, &st)
	if st["autofocus_desktop"] != false {
		t.Errorf("autofocus_desktop: want false after update, got %v", st["autofocus_desktop"])
	}
	if st["autofocus_mobile"] != true {
		t.Errorf("autofocus_mobile: want true after update, got %v", st["autofocus_mobile"])
	}
}

func TestPutUILang_Valid(t *testing.T) {
	s := openTestDB(t)
	r := newRouter(s)

	rec := do(t, r, http.MethodPut, "/api/settings/ui-lang", map[string]any{"ui_lang": "zh"})
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body.String())
	}
	rec = do(t, r, http.MethodGet, "/api/settings", nil)
	var st models.UserSettings
	decodeJSON(t, rec, &st)
	if st.UILang != "zh" {
		t.Errorf("want ui_lang=zh, got %q", st.UILang)
	}
}

func TestPutUILang_Invalid(t *testing.T) {
	s := openTestDB(t)
	r := newRouter(s)

	for _, lang := range []string{"", "fr", "EN"} {
		rec := do(t, r, http.MethodPut, "/api/settings/ui-lang", map[string]any{"ui_lang": lang})
		if rec.Code != http.StatusBadRequest {
			t.Errorf("ui_lang=%q: want 400, got %d: %s", lang, rec.Code, rec.Body.String())
		}
	}
}

// A normal user may not point the server's LLM requests at internal
// services (SSRF). Only hosts the operator lists in LLM_ALLOWED_HOSTS may be
// non-public.
func TestPutAPIKeys_LocalLLMURL_OnlyPublicOrAllowlisted(t *testing.T) {
	allowed, err := llm.ParseAllowedHosts("192.168.0.50:1234")
	if err != nil {
		t.Fatal(err)
	}
	r := newSessionRouterWithLLMHosts(t, allowed)
	d := loginDevice(t, r)
	put := func(u string) *httptest.ResponseRecorder {
		body, _ := json.Marshal(map[string]string{"llm_provider": "local", "llm_local_url": u})
		return d.do(t, r, http.MethodPut, "/api/settings/api-keys", string(body))
	}

	for _, u := range []string{
		"http://127.0.0.1:8332",
		"http://localhost",
		"http://192.168.0.242",
		"http://[::1]:8080",
		"http://192.168.0.50:8332", // allowlisted host, but not this port
	} {
		if rec := put(u); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: want 400, got %d: %s", u, rec.Code, rec.Body)
		}
	}
	if rec := put("http://192.168.0.50:1234"); rec.Code != http.StatusOK {
		t.Errorf("allowlisted URL: want 200, got %d: %s", rec.Code, rec.Body)
	}
}

// settingChange is one PATCH /api/settings field with a value that is not the
// default.
type settingChange struct {
	field string
	value any
}

// nonDefaultSettings lists every field that PATCH /api/settings can change.
// secondary_lang comes before primary_lang, because the two must differ.
func nonDefaultSettings() []settingChange {
	return []settingChange{
		{"secondary_lang", ""},
		{"primary_lang", "de"},
		{"prog_new", "zh_to_transl"},
		{"prog_tier_struggling", "zh_to_transl"},
		{"prog_tier_learning", "transl_to_zh"},
		{"prog_tier_practicing", "voice_to_transl"},
		{"prog_tier_mastered", "zh_to_transl"},
		{"new_word_mode_0", "zh_to_transl"},
		{"new_word_mode_1", "zh_to_transl"},
		{"new_word_mode_2", "transl_to_zh"},
		{"cycle_sequence", "transl_to_zh,zh_to_transl"},
		{"cycle_advance_on_success_only", true},
		{"cycle_advance_on_known_only", true},
		{"new_word_require_zh", false},
		{"new_word_require_trans", false},
		{"accept_correct_mode", "always"},
		{"max_new_words_per_day", 11},
		{"new_word_cooldown_minutes", 7},
		{"skip_new_words_visible", false},
		{"extend_session_with_extra_words", false},
		{"baseline_due_today_enabled", true},
		{"baseline_due_today_value", 21},
		{"baseline_struggling_enabled", true},
		{"baseline_struggling_value", 12},
		{"baseline_learning_enabled", true},
		{"baseline_learning_value", 23},
		{"baseline_new_bucket_enabled", true},
		{"baseline_new_bucket_value", 14},
		{"baseline_accuracy_enabled", true},
		{"baseline_accuracy_value", 65},
		{"leech_threshold", 6},
		{"baseline_lapsed_enabled", false},
		{"baseline_lapsed_value", 17},
		{"gamification_enabled", true},
		{"gamification_frequency", 9},
		{"game_mode_mismatch", false},
		{"game_mode_newest", false},
		{"game_mode_hardest", false},
		{"game_mode_last_mistakes", false},
		{"gamification_hide_pinyin_from_bucket", "50-69"},
		{"match_game_pinyin_reveal", "off"},
		{"match_game_sm2_update", "never"},
		{"match_game_show_summary", false},
		{"blur_pinyin", true},
		{"no_auto_voice_on_blur", true},
		{"celebrate_bucket_change", true},
		{"skip_reveal_answer", true},
		{"random_mode_range_transl_to_zh", "new,85-100"},
		{"random_mode_range_zh_to_transl", "0-49,85-100"},
		{"random_mode_range_zh_pinyin_to_transl", "new,50-69"},
		{"random_mode_range_zh_to_transl_no_sound", "70-84,85-100"},
		{"random_mode_range_voice_to_transl", "off"},
		{"random_mode_range_voice_to_zh", "85-100,85-100"},
		{"wrong_answer_retry_mode", "both"},
		{"component_coverage_threshold", 33.5},
		{"sentence_blank_enabled", true},
		{"sentence_blank_ratio", 55},
		{"sentence_highlight_enabled", false},
		{"show_traditional", true},
		{"auto_subwords", false},
		{"translation_ranking_enabled", true},
		{"autoplay_always", true},
		{"autofocus_desktop", false},
		{"autofocus_mobile", true},
		{"max_translations_shown", 9},
		{"translation_hide_unranked", true},
		{"translation_user_order", "last"},
	}
}

// settingsNotPatchable are the fields of GET /api/settings that PATCH
// /api/settings must not change, each with a value that a client could send.
func settingsNotPatchable() map[string]any {
	return map[string]any{
		"ui_lang":               "de",
		"deepl_key_set":         false,
		"deepl_key_masked":      "sent-by-client",
		"llm_key_set":           false,
		"llm_key_masked":        "sent-by-client",
		"llm_provider":          "openai",
		"llm_local_url":         "http://127.0.0.1:1",
		"llm_local_allowed":     true,
		"traditional_available": true,
		"train_mode":            "cycle",
		"train_bucket":          "new",
		"train_langs":           []string{"zh"},
		"train_tags":            []string{"sent-by-client"},
		"train_mnemonics":       true,
		"train_components":      true,
	}
}

func patchSettingsOK(t *testing.T, r http.Handler, body any) {
	t.Helper()
	if rec := do(t, r, http.MethodPatch, "/api/settings", body); rec.Code != http.StatusOK {
		t.Fatalf("PATCH /api/settings %v: status %d: %s", body, rec.Code, rec.Body)
	}
}

func compareSettings(t *testing.T, step string, got, want map[string]any) {
	t.Helper()
	for k, v := range want {
		if fmt.Sprint(got[k]) != fmt.Sprint(v) {
			t.Errorf("%s: %s = %v, want %v", step, k, got[k], v)
		}
	}
	for k, v := range got {
		if _, ok := want[k]; !ok {
			t.Errorf("%s: unexpected field %s = %v", step, k, v)
		}
	}
}

// The two lists above must cover every field, so that a new setting cannot
// miss the tests below.
func TestSettingsPatch_FieldListsAreComplete(t *testing.T) {
	known := map[string]bool{}
	for _, c := range nonDefaultSettings() {
		known[c.field] = true
	}
	for f := range settingsNotPatchable() {
		if known[f] {
			t.Errorf("%s is in both lists", f)
		}
		known[f] = true
	}
	typ := reflect.TypeOf(models.UserSettings{})
	for i := 0; i < typ.NumField(); i++ {
		name, _, _ := strings.Cut(typ.Field(i).Tag.Get("json"), ",")
		if !known[name] {
			t.Errorf("setting %s is in no list", name)
		}
		delete(known, name)
	}
	for name := range known {
		t.Errorf("%s is not a field of models.UserSettings", name)
	}
}

func TestSettingsPatch_OneFieldKeepsAllOthers(t *testing.T) {
	s := openTestDB(t)
	r := newRouter(s)

	// Set all fields to a value that is not the default.
	want := getSettingsMap(t, r)
	all := map[string]any{}
	for _, c := range nonDefaultSettings() {
		if fmt.Sprint(want[c.field]) == fmt.Sprint(c.value) {
			t.Errorf("%s: %v is the default, the test needs a different value", c.field, c.value)
		}
		all[c.field] = c.value
		want[c.field] = c.value
	}
	patchSettingsOK(t, r, all)
	compareSettings(t, "all fields", getSettingsMap(t, r), want)

	// The languages and the quiz modes were required before.
	patchSettingsOK(t, r, baseSettingsPatch())
	for k, v := range baseSettingsPatch() {
		want[k] = v
	}
	compareSettings(t, "languages and quiz modes", getSettingsMap(t, r), want)

	patchSettingsOK(t, r, map[string]any{"sentence_blank_ratio": 40})
	want["sentence_blank_ratio"] = 40
	compareSettings(t, "sentence_blank_ratio", getSettingsMap(t, r), want)

	patchSettingsOK(t, r, map[string]any{})
	compareSettings(t, "empty object", getSettingsMap(t, r), want)
}

func TestSettingsPatch_EachFieldAlone(t *testing.T) {
	s := openTestDB(t)
	r := newRouter(s)

	want := getSettingsMap(t, r)
	for _, c := range nonDefaultSettings() {
		patchSettingsOK(t, r, map[string]any{c.field: c.value})
		want[c.field] = c.value
		compareSettings(t, c.field, getSettingsMap(t, r), want)
	}

	// null has no value, so it also keeps the stored one.
	for _, c := range nonDefaultSettings() {
		patchSettingsOK(t, r, map[string]any{c.field: nil})
		compareSettings(t, c.field+" null", getSettingsMap(t, r), want)
	}
}

func TestSettingsPatch_EmptyStringSetsDefault(t *testing.T) {
	s := openTestDB(t)
	r := newRouter(s)

	want := getSettingsMap(t, r)
	for _, c := range nonDefaultSettings() {
		switch c.field {
		case "cycle_sequence", "accept_correct_mode", "gamification_hide_pinyin_from_bucket",
			"match_game_pinyin_reveal", "match_game_sm2_update", "wrong_answer_retry_mode",
			"translation_user_order", "random_mode_range_voice_to_transl":
			patchSettingsOK(t, r, map[string]any{c.field: c.value})
			patchSettingsOK(t, r, map[string]any{c.field: ""})
			compareSettings(t, c.field, getSettingsMap(t, r), want)
		}
	}
	// The primary language and the quiz modes have no empty value.
	for _, field := range []string{"primary_lang", "prog_new", "new_word_mode_0"} {
		rec := do(t, r, http.MethodPatch, "/api/settings", map[string]any{field: ""})
		if rec.Code != http.StatusBadRequest {
			t.Errorf("empty %s: status %d, want 400", field, rec.Code)
		}
	}
	compareSettings(t, "after rejected requests", getSettingsMap(t, r), want)
}

func TestSettingsPatch_IgnoresFieldsOfOtherEndpoints(t *testing.T) {
	s := openTestDB(t)
	r := newRouter(s)
	ctx := context.Background()

	if err := s.UpdateUserAPIKeys(ctx, 2, "deepl-enc", "anthropic", "llm-enc", "https://llm.example.com"); err != nil {
		t.Fatal(err)
	}
	if rec := do(t, r, http.MethodPut, "/api/settings/ui-lang", map[string]any{"ui_lang": "zh"}); rec.Code != http.StatusOK {
		t.Fatalf("PUT ui-lang: status %d: %s", rec.Code, rec.Body)
	}
	if rec := do(t, r, http.MethodPatch, "/api/training-filters", map[string]any{
		"mode": "progressive", "bucket": "0-49", "langs": []string{"de", "en"},
		"mnemonics": false, "components": false, "tags": []string{"hsk-1", "food"},
	}); rec.Code != http.StatusOK {
		t.Fatalf("PATCH training-filters: status %d: %s", rec.Code, rec.Body)
	}

	want, wantSalt, _, _, err := s.GetUserSettingsRaw(ctx, 2)
	if err != nil {
		t.Fatal(err)
	}
	if want.UILang != "zh" || want.TrainMode != "progressive" {
		t.Fatalf("setup did not change user 2: %+v", want)
	}

	body := settingsNotPatchable()
	body["api_key_salt"] = "sent-by-client"
	body["deepl_key"] = "sent-by-client"
	body["llm_key"] = "sent-by-client"
	body["blur_pinyin"] = true
	rec := do(t, r, http.MethodPatch, "/api/settings", body)
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH /api/settings: status %d: %s", rec.Code, rec.Body)
	}
	if got := strings.TrimSpace(rec.Body.String()); got != `{"status":"ok"}` {
		t.Errorf("response = %s, want only the status", got)
	}

	want.BlurPinyin = true
	got, salt, deeplEnc, llmEnc, err := s.GetUserSettingsRaw(ctx, 2)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("settings changed:\n got %+v\nwant %+v", got, want)
	}
	if salt != wantSalt || deeplEnc != "deepl-enc" || llmEnc != "llm-enc" {
		t.Errorf("API keys changed: salt %q (want %q), deepl %q, llm %q", salt, wantSalt, deeplEnc, llmEnc)
	}
}

// Two requests at the same time must not undo each other: the read, the change
// and the write are one transaction.
func TestSettingsPatch_ParallelRequestsKeepAllChanges(t *testing.T) {
	s := openTestDB(t)
	r := newRouter(s)

	want := getSettingsMap(t, r)
	var wg sync.WaitGroup
	for _, c := range nonDefaultSettings() {
		// The two languages must differ, so their order is important.
		if c.field == "primary_lang" || c.field == "secondary_lang" {
			continue
		}
		want[c.field] = c.value
		wg.Add(1)
		go func() {
			defer wg.Done()
			if rec := do(t, r, http.MethodPatch, "/api/settings", map[string]any{c.field: c.value}); rec.Code != http.StatusOK {
				t.Errorf("PATCH %s: status %d: %s", c.field, rec.Code, rec.Body)
			}
		}()
	}
	wg.Wait()
	compareSettings(t, "after parallel requests", getSettingsMap(t, r), want)
}

// The database has one connection. A client that sends its body slowly must
// not hold it.
func TestSettingsPatch_SlowBodyDoesNotBlockOtherRequests(t *testing.T) {
	s := openTestDB(t)
	r := newRouter(s)

	body, client := io.Pipe()
	req := httptest.NewRequest(http.MethodPatch, "/api/settings", body)
	rec := httptest.NewRecorder()
	patched := make(chan struct{})
	go func() {
		defer close(patched)
		r.ServeHTTP(rec, req)
	}()
	// The write returns when the handler has started to read the body.
	if _, err := io.WriteString(client, `{"sentence_blank_ratio":`); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, _, _, _, err := s.GetUserSettingsRaw(ctx, 2); err != nil {
		t.Errorf("read during the slow request: %v", err)
	}

	io.WriteString(client, `40}`)
	client.Close()
	<-patched
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH: status %d: %s", rec.Code, rec.Body)
	}
	if got := getSettingsMap(t, r)["sentence_blank_ratio"]; got != 40.0 {
		t.Errorf("sentence_blank_ratio = %v, want 40", got)
	}
}
