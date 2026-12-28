package handlers_test

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"
	"vocabulary_trainer/db"
	"vocabulary_trainer/models"
)

func TestQuizNext_EmptyDB(t *testing.T) {
	r := newRouter(openTestDB(t))
	rec := do(t, r, "GET", "/api/quiz/next", nil)
	if rec.Code != http.StatusNotFound {
		t.Errorf("want 404, got %d", rec.Code)
	}
	var body map[string]string
	decodeJSON(t, rec, &body)
	if body["error"] != "no words available" {
		t.Errorf("unexpected error: %q", body["error"])
	}
}

func TestQuizNext_ReturnsCard(t *testing.T) {
	s := openTestDB(t)
	seedWord(t, s, "你好", "nǐ hǎo", []string{"hello"})
	r := newRouter(s)

	rec := do(t, r, "GET", "/api/quiz/next", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body)
	}
	var card models.QuizCard
	decodeJSON(t, rec, &card)
	if card.WordID <= 0 {
		t.Error("word_id should be positive")
	}
	if card.Mode == "" {
		t.Error("mode should not be empty")
	}
	if card.Prompt == "" {
		t.Error("prompt should not be empty")
	}
}

func TestQuizNext_SentenceBlank_ServedWhenEnabledAndEligible(t *testing.T) {
	s := openTestDB(t)
	wo, mai, niunai := seedSentenceScenario(t, s, 2)
	enableSentenceBlank(t, s, 2, true, 100)
	r := newRouter(s)

	rec := do(t, r, "GET", "/api/quiz/next?langs=en", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body)
	}
	body := rec.Body.String()
	var card models.QuizCard
	decodeJSON(t, rec, &card)
	if card.CardType != "sentence" {
		t.Fatalf("want card_type=sentence, got %q (body: %s)", card.CardType, rec.Body)
	}
	if card.WordID != wo && card.WordID != mai && card.WordID != niunai {
		t.Errorf("word_id %d is not one of the seeded component words", card.WordID)
	}
	if !strings.Contains(card.SentenceBlank, "___") {
		t.Errorf("sentence_blank should contain a blank marker, got %q", card.SentenceBlank)
	}
	// issue #557: the full sentence for the result screen.
	var raw map[string]any
	if err := json.Unmarshal([]byte(body), &raw); err != nil {
		t.Fatal(err)
	}
	if id, _ := raw["sentence_id"].(float64); id <= 0 {
		t.Errorf("sentence_id should be positive, got %v", raw["sentence_id"])
	}
	if raw["sentence_text"] != "我买牛奶" {
		t.Errorf("want sentence_text 我买牛奶, got %v", raw["sentence_text"])
	}
	if raw["sentence_translation"] != "I buy milk" {
		t.Errorf("want sentence_translation %q, got %v", "I buy milk", raw["sentence_translation"])
	}
}

// Issue #640: the card names the context text to show in bold, unless the
// user turned the highlight off.
func TestQuizNext_SentenceBlank_ContextHighlight(t *testing.T) {
	for _, enabled := range []bool{true, false} {
		s := openTestDB(t)
		seedSentenceScenario(t, s, 2)
		enableSentenceBlank(t, s, 2, true, 100)
		ctx := context.Background()
		st, err := s.GetUserSettings(ctx, 2)
		if err != nil {
			t.Fatal(err)
		}
		st.SentenceHighlightEnabled = enabled
		if err := s.UpdateUserSettings(ctx, 2, *st); err != nil {
			t.Fatal(err)
		}
		r := newRouter(s)

		var card models.QuizCard
		decodeJSON(t, do(t, r, "GET", "/api/quiz/next?langs=en", nil), &card)
		if card.CardType != "sentence" {
			t.Fatalf("want card_type=sentence, got %q", card.CardType)
		}
		if !enabled {
			if card.SentenceContextHighlight != "" {
				t.Errorf("highlight off: want no context highlight, got %q", card.SentenceContextHighlight)
			}
			continue
		}
		if card.SentenceContextHighlight == "" || !strings.Contains(card.SentenceContext, card.SentenceContextHighlight) {
			t.Errorf("highlight on: want a part of %q, got %q", card.SentenceContext, card.SentenceContextHighlight)
		}
	}
}

func TestQuizNext_SentenceBlank_NeverServedWhenDisabled(t *testing.T) {
	s := openTestDB(t)
	seedSentenceScenario(t, s, 2)
	enableSentenceBlank(t, s, 2, false, 100)
	r := newRouter(s)

	for i := 0; i < 10; i++ {
		rec := do(t, r, "GET", "/api/quiz/next?langs=en", nil)
		var card models.QuizCard
		decodeJSON(t, rec, &card)
		if card.CardType == "sentence" {
			t.Fatal("sentence card must never be served when sentence_blank_enabled=false")
		}
	}
}

func TestQuizNext_SentenceBlank_NeverServedWhenRatioZero(t *testing.T) {
	s := openTestDB(t)
	seedSentenceScenario(t, s, 2)
	enableSentenceBlank(t, s, 2, true, 0)
	r := newRouter(s)

	for i := 0; i < 10; i++ {
		rec := do(t, r, "GET", "/api/quiz/next?langs=en", nil)
		var card models.QuizCard
		decodeJSON(t, rec, &card)
		if card.CardType == "sentence" {
			t.Fatal("sentence card must never be served when sentence_blank_ratio=0")
		}
	}
}

func TestQuizNext_NoPinyinFallsBackMode(t *testing.T) {
	s := openTestDB(t)
	// Word with no pinyin — zh_pinyin_to_en must never be returned
	_, err := s.CreateWord(context.Background(), int64(2), models.CreateWordRequest{
		ZhText:       "你好",
		Pinyin:       "", // no pinyin
		Translations: map[string][]string{"en": {"hello"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	r := newRouter(s)

	for i := 0; i < 30; i++ {
		rec := do(t, r, "GET", "/api/quiz/next", nil)
		var card models.QuizCard
		decodeJSON(t, rec, &card)
		if card.Mode == models.ModeZhPinyinToTransl {
			t.Error("zh_pinyin_to_en should not be returned when pinyin is absent")
		}
	}
}

func TestQuizNext_ModeParam(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	id := seedWord(t, s, "你好", "nǐ hǎo", []string{"hello"})

	// Graduate the word so it is not returned as a new_word introduction and a
	// fixed mode request is honored as-is (an intro-phase word always follows
	// new_word_mode_0/1/2 instead — issue #435).
	p, err := s.GetSM2Progress(ctx, id)
	if err != nil || p == nil {
		t.Fatalf("GetSM2Progress: %v / %v", err, p)
	}
	p.LearningNewWord = false
	p.TotalAttempts = 1
	p.TotalCorrect = 1
	p.DueDate = time.Now().UTC().Add(-time.Hour)
	if err := s.UpdateSM2Progress(ctx, *p); err != nil {
		t.Fatalf("UpdateSM2Progress: %v", err)
	}

	r := newRouter(s)

	for _, mode := range []string{models.ModeTranslToZh, models.ModeZhToTransl, models.ModeZhPinyinToTransl, models.ModeZhToTranslNoSound} {
		rec := do(t, r, "GET", "/api/quiz/next?mode="+mode, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("mode=%s: want 200, got %d: %s", mode, rec.Code, rec.Body)
		}
		var card models.QuizCard
		decodeJSON(t, rec, &card)
		if card.Mode != mode {
			t.Errorf("mode=%s: want card.Mode=%s, got %s", mode, mode, card.Mode)
		}
	}

	// Invalid mode falls back to a valid random mode
	rec := do(t, r, "GET", "/api/quiz/next?mode=invalid", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("invalid mode: want 200, got %d", rec.Code)
	}
	var card models.QuizCard
	decodeJSON(t, rec, &card)
	validModes := map[string]bool{models.ModeTranslToZh: true, models.ModeZhToTransl: true, models.ModeZhPinyinToTransl: true, models.ModeZhToTranslNoSound: true, models.ModeVoiceToTransl: true, models.ModeVoiceToZh: true}
	if !validModes[card.Mode] {
		t.Errorf("invalid mode param: got unexpected mode %s", card.Mode)
	}
}

// TestQuizNext_ZhToTranslNoSound_SameShapeAsZhToTransl verifies the new mode's
// card is identical in shape to zh_to_transl (Chinese prompt, no pinyin, no
// translations in the response) — it only differs in client-side sound
// availability, never in what's asked.
func TestQuizNext_ZhToTranslNoSound_SameShapeAsZhToTransl(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	id := seedWord(t, s, "你好", "nǐ hǎo", []string{"hello"})

	p, err := s.GetSM2Progress(ctx, id)
	if err != nil || p == nil {
		t.Fatalf("GetSM2Progress: %v / %v", err, p)
	}
	p.LearningNewWord = false
	p.TotalAttempts = 1
	p.TotalCorrect = 1
	p.DueDate = time.Now().UTC().Add(-time.Hour)
	if err := s.UpdateSM2Progress(ctx, *p); err != nil {
		t.Fatalf("UpdateSM2Progress: %v", err)
	}

	r := newRouter(s)
	rec := do(t, r, "GET", "/api/quiz/next?mode="+models.ModeZhToTranslNoSound, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body)
	}
	var card models.QuizCard
	decodeJSON(t, rec, &card)
	if card.Mode != models.ModeZhToTranslNoSound {
		t.Errorf("want card.Mode=%s, got %s", models.ModeZhToTranslNoSound, card.Mode)
	}
	if card.Prompt != "你好" {
		t.Errorf("want prompt=你好, got %q", card.Prompt)
	}
	if card.Pinyin != nil {
		t.Errorf("want no pinyin hint, got %q", *card.Pinyin)
	}
	if len(card.Translations) != 0 {
		t.Errorf("want no translations in response, got %v", card.Translations)
	}
}

func TestQuizNext_TranslToZh_IncludesZhText(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	id := seedWord(t, s, "你好", "nǐ hǎo", []string{"hello"})

	p, err := s.GetSM2Progress(ctx, id)
	if err != nil || p == nil {
		t.Fatalf("GetSM2Progress: %v / %v", err, p)
	}
	p.TotalAttempts = 1
	p.TotalCorrect = 1
	p.DueDate = time.Now().UTC().Add(-time.Hour)
	if err := s.UpdateSM2Progress(ctx, *p); err != nil {
		t.Fatalf("UpdateSM2Progress: %v", err)
	}

	r := newRouter(s)
	rec := do(t, r, "GET", "/api/quiz/next?mode=transl_to_zh", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body)
	}
	var card models.QuizCard
	decodeJSON(t, rec, &card)
	if card.Mode != models.ModeTranslToZh {
		t.Fatalf("want mode=transl_to_zh, got %s", card.Mode)
	}
	if card.ZhText != "你好" {
		t.Errorf("want zh_text=你好, got %q", card.ZhText)
	}
}

func TestQuizNext_TranslationRanking_HidesLowRankTranslations(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	id := seedWord(t, s, "你好", "nǐ hǎo", []string{"hello"})

	// Seed an extra CEDICT-derived, low-priority (unranked) translation
	// alongside the user-added "hello".
	if err := s.AddTranslation(ctx, int64(2), id, "en", "obscure greeting"); err != nil {
		t.Fatalf("AddTranslation: %v", err)
	}
	if _, err := s.ExecForTest(
		`UPDATE translations SET source = 'cedict', rank = NULL
		 WHERE zh_word_id = ? AND translation_word_id = (SELECT id FROM words WHERE text = 'obscure greeting')`,
		id,
	); err != nil {
		t.Fatalf("mark extra translation cedict-sourced: %v", err)
	}

	st, err := s.GetUserSettings(ctx, int64(2))
	if err != nil {
		t.Fatalf("GetUserSettings: %v", err)
	}
	st.TranslationRankingEnabled = true
	st.MaxTranslationsShown = 1
	st.TranslationHideUnranked = true
	if err := s.UpdateUserSettings(ctx, int64(2), *st); err != nil {
		t.Fatalf("UpdateUserSettings: %v", err)
	}

	// Leave progress at TotalAttempts==0 so this hits the new-word
	// introduction card, which shows the cap exactly as configured (unlike
	// transl_to_zh, whose card reserves one extra slot for its own prompt —
	// see TestQuizNext_TranslationRanking_PromptDoesNotCountAgainstCap).
	r := newRouter(s)
	rec := do(t, r, "GET", "/api/quiz/next", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body)
	}
	var card models.QuizCard
	decodeJSON(t, rec, &card)
	texts := card.Translations["en"]
	if len(texts) != 1 || texts[0] != "hello" {
		t.Errorf("want only user-added translation [hello] shown, got %v", texts)
	}
	extra := card.TranslationsExtra["en"]
	if len(extra) != 1 || extra[0] != "obscure greeting" {
		t.Errorf("want the capped-out cedict translation collapsed into extra, got %v", extra)
	}
}

// TestQuizNext_TranslationRanking_UserOrderLast verifies that
// translation_user_order=last moves user-added translations behind the
// dictionary glosses, so they can be capped out into TranslationsExtra.
func TestQuizNext_TranslationRanking_UserOrderLast(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	id := seedWord(t, s, "你好", "nǐ hǎo", []string{"hello"})

	if err := s.AddTranslation(ctx, int64(2), id, "en", "greeting"); err != nil {
		t.Fatalf("AddTranslation: %v", err)
	}
	if _, err := s.ExecForTest(
		`UPDATE translations SET source = 'cedict', rank = 100
		 WHERE zh_word_id = ? AND translation_word_id = (SELECT id FROM words WHERE text = 'greeting')`,
		id,
	); err != nil {
		t.Fatalf("mark extra translation cedict-sourced: %v", err)
	}

	st, err := s.GetUserSettings(ctx, int64(2))
	if err != nil {
		t.Fatalf("GetUserSettings: %v", err)
	}
	st.TranslationRankingEnabled = true
	st.MaxTranslationsShown = 1
	st.TranslationUserOrder = "last"
	if err := s.UpdateUserSettings(ctx, int64(2), *st); err != nil {
		t.Fatalf("UpdateUserSettings: %v", err)
	}

	r := newRouter(s)
	rec := do(t, r, "GET", "/api/quiz/next", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body)
	}
	var card models.QuizCard
	decodeJSON(t, rec, &card)
	if texts := card.Translations["en"]; len(texts) != 1 || texts[0] != "greeting" {
		t.Errorf("want the ranked cedict translation [greeting] shown first, got %v", texts)
	}
	if extra := card.TranslationsExtra["en"]; len(extra) != 1 || extra[0] != "hello" {
		t.Errorf("want the user-added translation [hello] moved into extra, got %v", extra)
	}
}

// TestQuizNext_TranslationRanking_CapsUserAddedTranslationsToo is a
// regression test for issue #431/#432/#433: user-added translations used to
// bypass max_translations_shown entirely, so a word with more user-added
// translations than the cap still showed all of them. They must now count
// against the cap like any other translation, with the rest collapsed into
// TranslationsExtra instead of dropped.
func TestQuizNext_TranslationRanking_CapsUserAddedTranslationsToo(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	id := seedWord(t, s, "打", "dǎ", []string{"to hit"})
	extraTexts := []string{"to play", "to make", "to fight", "to call", "dozen"}
	for _, text := range extraTexts {
		if err := s.AddTranslation(ctx, int64(2), id, "en", text); err != nil {
			t.Fatalf("AddTranslation %q: %v", text, err)
		}
	}

	st, err := s.GetUserSettings(ctx, int64(2))
	if err != nil {
		t.Fatalf("GetUserSettings: %v", err)
	}
	st.TranslationRankingEnabled = true
	st.MaxTranslationsShown = 4
	if err := s.UpdateUserSettings(ctx, int64(2), *st); err != nil {
		t.Fatalf("UpdateUserSettings: %v", err)
	}

	r := newRouter(s)
	rec := do(t, r, "GET", "/api/quiz/next", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body)
	}
	var card models.QuizCard
	decodeJSON(t, rec, &card)
	texts := card.Translations["en"]
	if len(texts) != 4 {
		t.Errorf("want exactly 4 translations shown (the configured cap), got %d: %v", len(texts), texts)
	}
	extra := card.TranslationsExtra["en"]
	if len(extra) != 2 {
		t.Errorf("want the remaining 2 translations collapsed into extra, got %d: %v", len(extra), extra)
	}
}

// TestQuizNext_TranslationRanking_PromptDoesNotCountAgainstCap is a
// regression test: the transl_to_zh card draws its prompt from the same
// translations list and the frontend (train-card.js) then excludes that
// prompt from the displayed hint list. If the backend capped to exactly
// max_translations_shown, the user would see one fewer than they configured
// (one consumed as the prompt). The card must return max+1 translations so
// max remain visible once the frontend excludes the prompt.
func TestQuizNext_TranslationRanking_PromptDoesNotCountAgainstCap(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	id := seedWord(t, s, "送", "sòng", []string{"to send"})

	extra := []string{"to deliver", "to transmit", "to give as a present", "to see sb off", "to accompany", "to go along with"}
	for _, text := range extra {
		if err := s.AddTranslation(ctx, int64(2), id, "en", text); err != nil {
			t.Fatalf("AddTranslation %q: %v", text, err)
		}
	}
	// Mark every translation (including the seed one) as cedict-sourced with
	// a distinct rank, so all 7 compete for the same ranked cap — isolates
	// the prompt/extraSlots behavior from the separate always-shown ("user")
	// exemption tested elsewhere.
	if _, err := s.ExecForTest(
		`UPDATE translations SET source = 'cedict', rank = (
		    SELECT COUNT(*) FROM words w2
		    JOIN translations t2 ON t2.translation_word_id = w2.id
		    WHERE t2.zh_word_id = translations.zh_word_id AND w2.id <= translations.translation_word_id
		 )
		 WHERE zh_word_id = ?`,
		id,
	); err != nil {
		t.Fatalf("mark translations cedict-sourced: %v", err)
	}

	st, err := s.GetUserSettings(ctx, int64(2))
	if err != nil {
		t.Fatalf("GetUserSettings: %v", err)
	}
	st.TranslationRankingEnabled = true
	st.MaxTranslationsShown = 4
	if err := s.UpdateUserSettings(ctx, int64(2), *st); err != nil {
		t.Fatalf("UpdateUserSettings: %v", err)
	}

	p, err := s.GetSM2Progress(ctx, id)
	if err != nil || p == nil {
		t.Fatalf("GetSM2Progress: %v / %v", err, p)
	}
	p.TotalAttempts = 1
	p.TotalCorrect = 1
	p.DueDate = time.Now().UTC().Add(-time.Hour)
	if err := s.UpdateSM2Progress(ctx, *p); err != nil {
		t.Fatalf("UpdateSM2Progress: %v", err)
	}

	r := newRouter(s)
	rec := do(t, r, "GET", "/api/quiz/next?mode=transl_to_zh", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body)
	}
	var card models.QuizCard
	decodeJSON(t, rec, &card)
	texts := card.Translations["en"]
	if len(texts) != 5 {
		t.Fatalf("want 5 translations returned (4 to show + 1 consumed as prompt), got %d: %v", len(texts), texts)
	}
	// Mirror the frontend's exclusion (train-card.js) to confirm 4 remain visible.
	shown := 0
	for _, txt := range texts {
		if txt != card.Prompt {
			shown++
		}
	}
	if shown != 4 {
		t.Errorf("want 4 translations visible after excluding the prompt, got %d (prompt=%q, all=%v)", shown, card.Prompt, texts)
	}
	if card.Prompt == "" {
		t.Error("expected a non-empty prompt")
	}
}

func TestQuizNext_DailyNewWordLimitBlocked(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()

	// Seed two words.
	id1 := seedWord(t, s, "一", "", []string{"one"})
	id2 := seedWord(t, s, "二", "", []string{"two"})

	// Push id2 into the future so id1 is always the most-due word.
	p2, err := s.GetSM2Progress(ctx, id2)
	if err != nil || p2 == nil {
		t.Fatalf("GetSM2Progress id2: %v / %v", err, p2)
	}
	p2.DueDate = time.Now().UTC().Add(48 * time.Hour)
	if err := s.UpdateSM2Progress(ctx, *p2); err != nil {
		t.Fatalf("UpdateSM2Progress id2: %v", err)
	}

	// Acknowledge id1 so it counts as today's introduced word.
	if err := s.AcknowledgeWord(ctx, int64(2), id1); err != nil {
		t.Fatalf("AcknowledgeWord id1: %v", err)
	}

	r := newRouter(s)

	// A cap of 1 is now reached.
	type settingsPatch struct {
		PrimaryLang        string `json:"primary_lang"`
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
	do(t, r, http.MethodPatch, "/api/settings", settingsPatch{
		PrimaryLang: "en", ProgNew: "transl_to_zh",
		ProgTierStruggling: "transl_to_zh", ProgTierLearning: "zh_pinyin_to_transl",
		ProgTierPracticing: "zh_to_transl", ProgTierMastered: "random",
		NewWordMode0: "transl_to_zh", NewWordMode1: "transl_to_zh", NewWordMode2: "zh_to_transl",
		MaxNewWordsPerDay: 1,
	})

	// Only id1 (already introduced) should be returned — id2 is new and the cap is reached.
	rec := do(t, r, "GET", "/api/quiz/next", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body)
	}
	var card models.QuizCard
	decodeJSON(t, rec, &card)
	if card.WordID != id1 {
		t.Errorf("expected already-seen word id=%d when daily cap is reached, got id=%d", id1, card.WordID)
	}

	// Stats should reflect new_today=1 and max_new_per_day=1.
	rec = do(t, r, "GET", "/api/quiz/stats", nil)
	var stats map[string]int
	decodeJSON(t, rec, &stats)
	if stats["new_today"] != 1 {
		t.Errorf("new_today: want 1, got %d", stats["new_today"])
	}
	if stats["max_new_per_day"] != 1 {
		t.Errorf("max_new_per_day: want 1, got %d", stats["max_new_per_day"])
	}
}

func TestQuizNext_ProgressiveNewWord(t *testing.T) {
	s := openTestDB(t)
	seedWord(t, s, "你好", "nǐ hǎo", []string{"hello", "hi"})
	r := newRouter(s)

	rec := do(t, r, "GET", "/api/quiz/next?mode=progressive", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body)
	}
	var card models.QuizCard
	decodeJSON(t, rec, &card)
	if card.Mode != models.ModeNewWord {
		t.Errorf("first progressive card should be new_word, got %s", card.Mode)
	}
	if card.Prompt != "你好" {
		t.Errorf("prompt should be zh text, got %q", card.Prompt)
	}
	if len(card.Translations["en"]) != 2 {
		t.Errorf("en_texts should have 2 entries, got %d", len(card.Translations["en"]))
	}
}

// TestQuizNext_ProgressiveNewWord_PinyinCoversFullText guards against a New
// Word card only showing pinyin for the headword when the zh text carries a
// bracketed annotation (e.g. "过（动词）") and the stored pinyin predates it —
// the card should regenerate a full-text pinyin instead of the stale partial one.
func TestQuizNext_ProgressiveNewWord_PinyinCoversFullText(t *testing.T) {
	s := openTestDB(t)
	seedWord(t, s, "过（动词）", "guò", []string{"pass"})
	r := newRouter(s)

	rec := do(t, r, "GET", "/api/quiz/next?mode=progressive", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body)
	}
	var card models.QuizCard
	decodeJSON(t, rec, &card)
	if card.Pinyin == nil {
		t.Fatal("want non-nil pinyin")
	}
	want := "guò dòng cí"
	if *card.Pinyin != want {
		t.Errorf("want full-text pinyin %q, got %q", want, *card.Pinyin)
	}
}

// TestQuizNext_ProgressiveNewWord_PinyinAlreadyComplete_NotOverwritten ensures
// the regeneration only kicks in when the stored pinyin is short — a
// hand-curated pinyin that already covers every character (e.g. picking one
// reading of a polyphonic character) must not be silently replaced.
func TestQuizNext_ProgressiveNewWord_PinyinAlreadyComplete_NotOverwritten(t *testing.T) {
	s := openTestDB(t)
	seedWord(t, s, "得（动词）", "dei3 dong4 ci2", []string{"must"})
	r := newRouter(s)

	rec := do(t, r, "GET", "/api/quiz/next?mode=progressive", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body)
	}
	var card models.QuizCard
	decodeJSON(t, rec, &card)
	if card.Pinyin == nil {
		t.Fatal("want non-nil pinyin")
	}
	want := "dei3 dong4 ci2"
	if *card.Pinyin != want {
		t.Errorf("stored pinyin already covers the text, want it kept as %q, got %q", want, *card.Pinyin)
	}
}

func TestQuizNext_ProgressiveAfterAcknowledge(t *testing.T) {
	s := openTestDB(t)
	id := seedWord(t, s, "你好", "nǐ hǎo", []string{"hello"})
	r := newRouter(s)

	// Acknowledge the word
	rec := do(t, r, "POST", "/api/quiz/acknowledge", map[string]int64{"word_id": id})
	if rec.Code != http.StatusNoContent {
		t.Fatalf("acknowledge: want 204, got %d: %s", rec.Code, rec.Body)
	}

	// Next progressive card should be en_to_zh (total_attempts=1 < 3)
	rec = do(t, r, "GET", "/api/quiz/next?mode=progressive", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body)
	}
	var card models.QuizCard
	decodeJSON(t, rec, &card)
	if card.Mode != models.ModeTranslToZh {
		t.Errorf("after acknowledge (0 correct): want en_to_zh, got %s", card.Mode)
	}
}

func TestQuizNext_ProgressiveThresholds(t *testing.T) {
	s := openTestDB(t)
	id := seedWord(t, s, "你好", "nǐ hǎo", []string{"hello"})
	r := newRouter(s)
	ctx := context.Background()

	// Acknowledge first
	do(t, r, "POST", "/api/quiz/acknowledge", map[string]int64{"word_id": id})

	// Helper to set progress for progressive-threshold testing.
	// Graduates the word out of LearningNewWord so SelectProgressiveMode is used.
	setProgress := func(correct, attempts int) {
		p, _ := s.GetSM2Progress(ctx, id)
		p.TotalCorrect = correct
		p.TotalAttempts = attempts
		p.LearningNewWord = false                    // graduated: use progressive tier logic
		p.DueDate = time.Now().UTC().Add(-time.Hour) // ensure due
		s.UpdateSM2Progress(ctx, *p)
	}

	tests := []struct {
		correct  int
		attempts int
		wantMode string
	}{
		{0, 1, models.ModeTranslToZh},        // attempts < 3 → en_to_zh
		{1, 10, models.ModeTranslToZh},       // accuracy 10% < 50% → en_to_zh
		{6, 10, models.ModeZhPinyinToTransl}, // accuracy 60% < 70% → zh_pinyin_to_en
		{3, 4, models.ModeZhPinyinToTransl},  // accuracy 75% but attempts < 10 → zh_pinyin_to_en
		{8, 10, models.ModeZhToTransl},       // accuracy 80%, attempts >= 10 → zh_to_en
	}
	for _, tt := range tests {
		setProgress(tt.correct, tt.attempts)
		rec := do(t, r, "GET", "/api/quiz/next?mode=progressive", nil)
		var card models.QuizCard
		decodeJSON(t, rec, &card)
		if card.Mode != tt.wantMode {
			t.Errorf("correct=%d attempts=%d: want mode %s, got %s", tt.correct, tt.attempts, tt.wantMode, card.Mode)
		}
	}

	// accuracy >= 85% and attempts >= 10: random (any valid mode)
	setProgress(9, 10) // also sets LearningNewWord=false
	validModes := map[string]bool{
		models.ModeTranslToZh:        true,
		models.ModeZhToTransl:        true,
		models.ModeZhPinyinToTransl:  true,
		models.ModeZhToTranslNoSound: true,
		models.ModeVoiceToTransl:     true,
		models.ModeVoiceToZh:         true,
	}
	for i := 0; i < 30; i++ {
		p, _ := s.GetSM2Progress(ctx, id)
		p.DueDate = time.Now().UTC().Add(-time.Hour)
		p.LearningNewWord = false
		s.UpdateSM2Progress(ctx, *p)
		rec := do(t, r, "GET", "/api/quiz/next?mode=progressive", nil)
		var card models.QuizCard
		decodeJSON(t, rec, &card)
		if !validModes[card.Mode] {
			t.Errorf("mastered (90%% 10 attempts): got invalid mode %s", card.Mode)
		}
	}
}

func TestQuizNext_ExcludeParam_SkipsRecentWord(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	r := newRouter(s)

	idA := seedWord(t, s, "一", "", []string{"one"})
	idB := seedWord(t, s, "二", "", []string{"two"})

	// Acknowledge both words so they are immediately due.
	if err := s.AcknowledgeWord(ctx, int64(2), idA); err != nil {
		t.Fatalf("AcknowledgeWord idA: %v", err)
	}
	if err := s.AcknowledgeWord(ctx, int64(2), idB); err != nil {
		t.Fatalf("AcknowledgeWord idB: %v", err)
	}

	// Excluding idA should return idB.
	rec := do(t, r, "GET", fmt.Sprintf("/api/quiz/next?exclude=%d", idA), nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body)
	}
	var card models.QuizCard
	decodeJSON(t, rec, &card)
	if card.WordID != idB {
		t.Errorf("exclude=%d: want word_id=%d, got word_id=%d", idA, idB, card.WordID)
	}
}

// TestQuizNext_SessionExtension_FlagsNonDueCardAndRespectsSetting reproduces
// issue #186: when the only due-today card is excluded (just answered), the
// server may serve a not-yet-due word instead of repeating it immediately.
// The response must flag this via session_extension so the frontend can keep
// its due-today count accurate, and the new extend_session_with_extra_words
// user setting must be able to turn the behaviour off entirely.
func TestQuizNext_SessionExtension_FlagsNonDueCardAndRespectsSetting(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	r := newRouter(s)

	idA := seedWord(t, s, "一", "", []string{"one"}) // due today, will be excluded
	idB := seedWord(t, s, "二", "", []string{"two"}) // due far in the future

	if err := s.AcknowledgeWord(ctx, int64(2), idA); err != nil {
		t.Fatalf("AcknowledgeWord idA: %v", err)
	}
	if err := s.AcknowledgeWord(ctx, int64(2), idB); err != nil {
		t.Fatalf("AcknowledgeWord idB: %v", err)
	}
	// Push idB's due date 30 days into the future so it is not itself due today.
	if err := s.SkipWord(ctx, int64(2), idB, 30); err != nil {
		t.Fatalf("push idB into the future: %v", err)
	}

	// Default setting (extend_session_with_extra_words=true): excluding idA
	// (the only due-today card) must fall back to idB and flag it as extended.
	rec := do(t, r, "GET", fmt.Sprintf("/api/quiz/next?exclude=%d", idA), nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body)
	}
	var card models.QuizCard
	decodeJSON(t, rec, &card)
	if card.WordID != idB {
		t.Errorf("want fallback to non-due word_id=%d, got word_id=%d", idB, card.WordID)
	}
	if !card.SessionExtension {
		t.Error("want session_extension=true when a non-due card was served to avoid repetition")
	}

	// Disable the setting: the server must no longer widen beyond today's bound,
	// so it repeats idA instead of serving idB.
	payload := baseSettingsPatch()
	payload["extend_session_with_extra_words"] = false
	if rec := do(t, r, http.MethodPatch, "/api/settings", payload); rec.Code != http.StatusOK {
		t.Fatalf("PATCH /api/settings: want 200, got %d: %s", rec.Code, rec.Body)
	}

	rec = do(t, r, "GET", fmt.Sprintf("/api/quiz/next?exclude=%d", idA), nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body)
	}
	card = models.QuizCard{}
	decodeJSON(t, rec, &card)
	if card.WordID != idA {
		t.Errorf("with extension disabled, want repeated due word_id=%d, got word_id=%d", idA, card.WordID)
	}
	if card.SessionExtension {
		t.Error("want session_extension=false when extension is disabled")
	}
}

func TestQuizNext_MnemonicsFalse_SkipsHMMCard(t *testing.T) {
	s := openTestDB(t)
	seedHMMCard(t, s)
	// No vocabulary words — with mnemonics=true the HMM card would be served;
	// with mnemonics=false we should get 404 "no words available".
	r := newRouter(s)

	rec := do(t, r, "GET", "/api/quiz/next?mnemonics=false", nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("want 404, got %d: %s", rec.Code, rec.Body.String())
	}
	var body map[string]string
	decodeJSON(t, rec, &body)
	if body["error"] != "no words available" {
		t.Errorf("unexpected error: %q", body["error"])
	}
}

func TestQuizNext_MnemonicsTrue_ServesHMMCard(t *testing.T) {
	s := openTestDB(t)
	seedHMMCard(t, s)
	r := newRouter(s)

	rec := do(t, r, "GET", "/api/quiz/next", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var card models.QuizCard
	decodeJSON(t, rec, &card)
	if card.CardType != "hmm" {
		t.Errorf("want card_type=hmm, got %q", card.CardType)
	}
}

func TestQuizNext_NewWordWithLangs_PopulatesDeTexts(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	_, err := s.CreateWord(ctx, int64(2), models.CreateWordRequest{
		ZhText:       "你好",
		Pinyin:       "nǐ hǎo",
		Translations: map[string][]string{"en": {"hello"}, "de": {"hallo"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	r := newRouter(s)

	rec := do(t, r, "GET", "/api/quiz/next?langs=en,de", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body)
	}
	var card models.QuizCard
	decodeJSON(t, rec, &card)
	if card.Mode != models.ModeNewWord {
		t.Skipf("card is not new_word (mode=%s); test only applies to first introduction", card.Mode)
	}
	if len(card.Translations["en"]) == 0 {
		t.Error("EnTexts should be set on new_word card when langs includes en")
	}
	if len(card.Translations["de"]) == 0 {
		t.Error("DeTexts should be set on new_word card when langs includes de")
	}
}

func TestQuizNext_ReturnsComponentCard(t *testing.T) {
	s := openTestDB(t)
	if err := s.SeedHanziDecompositionForTest(context.Background(), "女", "woman"); err != nil {
		t.Fatalf("seed: %v", err)
	}
	// Insert component directly — overdue, no regular words exist.
	past := time.Now().Add(-48 * time.Hour)
	s.InsertComponentProgressForTest(context.Background(), int64(2), "女", past)

	r := newRouter(s)
	rec := do(t, r, http.MethodGet, "/api/quiz/next?trainComponents=1&mnemonics=false", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var card map[string]any
	decodeJSON(t, rec, &card)
	if card["card_type"] != "component" {
		t.Errorf("want card_type=component, got %v", card["card_type"])
	}
	if card["prompt"] != "女" {
		t.Errorf("want prompt=女, got %v", card["prompt"])
	}
}

func TestQuizNext_NewComponentCard_HasIsNewAndDefinitions(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	if err := s.SeedHanziDecompositionForTest(ctx, "女", "woman"); err != nil {
		t.Fatalf("seed: %v", err)
	}
	// Insert unseen component (first_seen_date IS NULL).
	past := time.Now().Add(-48 * time.Hour)
	s.InsertComponentProgressForTest(ctx, int64(2), "女", past)

	r := newRouter(s)
	rec := do(t, r, http.MethodGet, "/api/quiz/next?trainComponents=1&mnemonics=false", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var card map[string]any
	decodeJSON(t, rec, &card)
	if card["card_type"] != "component" {
		t.Fatalf("want card_type=component, got %v", card["card_type"])
	}
	if isNew, _ := card["is_new"].(bool); !isNew {
		t.Error("want is_new=true for unseen component")
	}
	defs, ok := card["definitions"].(map[string]any)
	if !ok {
		t.Fatalf("want definitions map, got %T", card["definitions"])
	}
	if defs["en"] != "woman" {
		t.Errorf("want definitions[en]=woman, got %v", defs["en"])
	}
}

// Issue #734: "Got it" on a new word accepts the component meanings, as the
// answer check does. A question card must not have them: they are the answer.
func TestQuizNext_NewWordCard_HasComponentDefinitions(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	id := seedWord(t, s, "更", "gèng", []string{"more"})
	if err := s.SeedHanziDecompositionForTest(ctx, "更", "even more; to experience"); err != nil {
		t.Fatalf("seed: %v", err)
	}
	r := newRouter(s)
	next := func() models.QuizCard {
		t.Helper()
		rec := do(t, r, http.MethodGet, "/api/quiz/next?mode=zh_to_transl&langs=en", nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body.String())
		}
		var card models.QuizCard
		decodeJSON(t, rec, &card)
		if card.Prompt != "更" {
			t.Fatalf("prompt = %q, want 更", card.Prompt)
		}
		return card
	}

	if card := next(); card.ComponentDefinitions != nil {
		t.Errorf("without a component: component_definitions = %v", card.ComponentDefinitions)
	}
	s.InsertComponentProgressForTest(ctx, 2, "更", time.Now())
	card := next()
	if got := card.ComponentDefinitions["en"]; card.Mode != models.ModeNewWord || got != "even more; to experience" {
		t.Errorf("new word: mode = %s, component_definitions[en] = %q", card.Mode, got)
	}
	if _, err := s.ExecForTest(`UPDATE sm2_progress SET total_attempts = 1, learning_new_word = 0, first_seen_at = datetime('now') WHERE word_id = ?`, id); err != nil {
		t.Fatal(err)
	}
	if card := next(); card.Mode == models.ModeNewWord || card.ComponentDefinitions != nil {
		t.Errorf("question: mode = %s, component_definitions = %v", card.Mode, card.ComponentDefinitions)
	}
}

func TestQuizNext_SeenComponentCard_IsNewFalse(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	if err := s.SeedHanziDecompositionForTest(ctx, "女", "woman"); err != nil {
		t.Fatalf("seed: %v", err)
	}
	past := time.Now().Add(-48 * time.Hour)
	s.InsertComponentProgressForTest(ctx, int64(2), "女", past)
	s.SetComponentSeenForTest(ctx, int64(2), "女")

	r := newRouter(s)
	rec := do(t, r, http.MethodGet, "/api/quiz/next?trainComponents=1&mnemonics=false", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var card map[string]any
	decodeJSON(t, rec, &card)
	if isNew, _ := card["is_new"].(bool); isNew {
		t.Error("want is_new=false for already-seen component")
	}
}

func TestQuizNext_ComponentCard_HasPinyin(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	if err := s.SeedHanziDecompositionWithPinyinForTest(ctx, "女", "woman", `["nǚ"]`); err != nil {
		t.Fatalf("seed: %v", err)
	}
	s.InsertComponentProgressForTest(ctx, int64(2), "女", time.Now().Add(-time.Hour))

	r := newRouter(s)
	rec := do(t, r, http.MethodGet, "/api/quiz/next?trainComponents=1&mnemonics=false", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var card map[string]any
	decodeJSON(t, rec, &card)
	if card["card_type"] != "component" {
		t.Fatalf("want card_type=component, got %v", card["card_type"])
	}
	if card["pinyin"] != "nǚ" {
		t.Errorf("want pinyin=%q, got %v", "nǚ", card["pinyin"])
	}
}

func TestQuizNext_RandomMode_RespectsBucketRestriction(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	r := newRouter(s)

	// Restrict the "new" bucket to zh_to_transl only.
	payload := baseSettingsPatch()
	payload["random_mode_range_transl_to_zh"] = "off"
	payload["random_mode_range_zh_to_transl"] = "new,85-100"
	payload["random_mode_range_zh_pinyin_to_transl"] = "off"
	payload["random_mode_range_zh_to_transl_no_sound"] = "off"
	payload["random_mode_range_voice_to_transl"] = "off"
	if rec := do(t, r, http.MethodPatch, "/api/settings", payload); rec.Code != http.StatusOK {
		t.Fatalf("PATCH /api/settings: want 200, got %d: %s", rec.Code, rec.Body.String())
	}

	id := seedWord(t, s, "你好", "nǐ hǎo", []string{"hello"})
	if err := s.AcknowledgeWord(ctx, int64(2), id); err != nil {
		t.Fatalf("AcknowledgeWord: %v", err)
	}
	// Graduate the word so random_mode_range settings apply — an intro-phase
	// word ignores them entirely and always follows new_word_mode_0/1/2.
	p, err := s.GetSM2Progress(ctx, id)
	if err != nil || p == nil {
		t.Fatalf("GetSM2Progress: %v / %v", err, p)
	}
	p.LearningNewWord = false
	p.DueDate = time.Now().UTC().Add(-time.Hour)
	if err := s.UpdateSM2Progress(ctx, *p); err != nil {
		t.Fatalf("UpdateSM2Progress: %v", err)
	}

	for i := 0; i < 20; i++ {
		rec := do(t, r, "GET", "/api/quiz/next?mode=random", nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body.String())
		}
		var card models.QuizCard
		decodeJSON(t, rec, &card)
		if card.Mode != models.ModeZhToTransl {
			t.Fatalf("random mode with restrictive config: want %s, got %s", models.ModeZhToTransl, card.Mode)
		}
	}
}

func TestQuizNext_CycleMode_RespectsBucketRestriction(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	r := newRouter(s)

	// Restrict the "new" bucket to zh_to_transl only, and configure a cycle
	// sequence that does not include zh_to_transl at all — forcing the
	// bucket-restricted fallback path.
	payload := baseSettingsPatch()
	payload["random_mode_range_transl_to_zh"] = "off"
	payload["random_mode_range_zh_to_transl"] = "new,85-100"
	payload["random_mode_range_zh_pinyin_to_transl"] = "off"
	payload["random_mode_range_zh_to_transl_no_sound"] = "off"
	payload["random_mode_range_voice_to_transl"] = "off"
	payload["cycle_sequence"] = "transl_to_zh,zh_pinyin_to_transl"
	if rec := do(t, r, http.MethodPatch, "/api/settings", payload); rec.Code != http.StatusOK {
		t.Fatalf("PATCH /api/settings: want 200, got %d: %s", rec.Code, rec.Body.String())
	}

	id := seedWord(t, s, "你好", "nǐ hǎo", []string{"hello"})
	if err := s.AcknowledgeWord(ctx, int64(2), id); err != nil {
		t.Fatalf("AcknowledgeWord: %v", err)
	}
	// Graduate the word so cycle-position/bucket-restriction logic applies —
	// an intro-phase word ignores cycle_sequence and random_mode_range
	// entirely and always follows new_word_mode_0/1/2.
	p, err := s.GetSM2Progress(ctx, id)
	if err != nil || p == nil {
		t.Fatalf("GetSM2Progress: %v / %v", err, p)
	}
	p.LearningNewWord = false
	p.DueDate = time.Now().UTC().Add(-time.Hour)
	if err := s.UpdateSM2Progress(ctx, *p); err != nil {
		t.Fatalf("UpdateSM2Progress: %v", err)
	}

	rec := do(t, r, "GET", "/api/quiz/next?mode=cycle", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var card models.QuizCard
	decodeJSON(t, rec, &card)
	if card.Mode != models.ModeZhToTransl {
		t.Errorf("cycle mode with no bucket-eligible configured step: want fallback %s, got %s", models.ModeZhToTransl, card.Mode)
	}
}

func TestQuizNext_UsesUserPrimaryLang(t *testing.T) {
	s := openTestDB(t)
	r := newRouter(s)
	ctx := context.Background()

	// Set primary lang to "de"
	payload := map[string]string{
		"primary_lang": "de", "secondary_lang": "en",
		"prog_new": "transl_to_zh", "prog_tier_struggling": "transl_to_zh",
		"prog_tier_learning": "zh_pinyin_to_transl", "prog_tier_practicing": "zh_to_transl",
		"prog_tier_mastered": "random",
		"new_word_mode_0":    "transl_to_zh", "new_word_mode_1": "transl_to_zh",
		"new_word_mode_2": "zh_to_transl",
	}
	do(t, r, http.MethodPatch, "/api/settings", payload)

	// Create a word with only "de" translation
	id, err := s.CreateWord(ctx, int64(2), models.CreateWordRequest{
		ZhText:       "狗",
		Pinyin:       "gǒu",
		Translations: map[string][]string{"de": {"Hund"}},
	})
	if err != nil {
		t.Fatalf("CreateWord: %v", err)
	}

	// Acknowledge the word
	do(t, r, http.MethodPost, "/api/quiz/acknowledge", map[string]int64{"word_id": id})

	// Request quiz with mode=transl_to_zh (no langs param → should use primary_lang="de")
	rec := do(t, r, http.MethodGet, "/api/quiz/next?mode=transl_to_zh", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var card models.QuizCard
	decodeJSON(t, rec, &card)
	// The prompt should be the German translation
	if card.Prompt != "Hund" {
		t.Errorf("want prompt=Hund (de), got %q", card.Prompt)
	}
}

// Issue #651: a component that is also a word of the user is not served;
// the word card comes instead.
func TestQuizNext_ComponentThatIsAlsoWord_ServesWordCard(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	if err := s.SeedHanziDecompositionForTest(ctx, "女", "woman"); err != nil {
		t.Fatalf("seed hanzi: %v", err)
	}
	past := time.Now().Add(-48 * time.Hour)
	s.InsertComponentProgressForTest(ctx, int64(2), "女", past)
	s.SetComponentSeenForTest(ctx, int64(2), "女")
	_, err := s.CreateWord(ctx, int64(2), models.CreateWordRequest{
		ZhText:       "女",
		Translations: map[string][]string{"en": {"woman"}},
	})
	if err != nil {
		t.Fatalf("create word: %v", err)
	}

	r := newRouter(s)
	rec := do(t, r, http.MethodGet, "/api/quiz/next?trainComponents=1&mnemonics=false", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var card map[string]any
	decodeJSON(t, rec, &card)
	if card["card_type"] == "component" {
		t.Fatalf("want the word card, got a component card")
	}
	if id, _ := card["word_id"].(float64); id == 0 {
		t.Errorf("want a word card with word_id, got %v", card)
	}
}

func TestQuizNext_ComponentCard_IsAlsoWord_False(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	if err := s.SeedHanziDecompositionForTest(ctx, "女", "woman"); err != nil {
		t.Fatalf("seed hanzi: %v", err)
	}
	past := time.Now().Add(-48 * time.Hour)
	s.InsertComponentProgressForTest(ctx, int64(2), "女", past)
	s.SetComponentSeenForTest(ctx, int64(2), "女")
	// No corresponding zh word created.

	r := newRouter(s)
	rec := do(t, r, http.MethodGet, "/api/quiz/next?trainComponents=1&mnemonics=false", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var card map[string]any
	decodeJSON(t, rec, &card)
	if card["card_type"] != "component" {
		t.Fatalf("want card_type=component, got %v", card["card_type"])
	}
	if v, _ := card["is_also_word"].(bool); v {
		t.Error("want is_also_word=false when component character is not a word")
	}
}

func TestQuizNext_WordCard_IsAlsoComponent_True(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	s.InsertComponentProgressForTest(ctx, int64(2), "关", time.Now())
	seedWord(t, s, "关", "guān", []string{"close"})

	r := newRouter(s)
	rec := do(t, r, http.MethodGet, "/api/quiz/next?mode=progressive", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var card map[string]any
	decodeJSON(t, rec, &card)
	if v, _ := card["is_also_component"].(bool); !v {
		t.Error("want is_also_component=true when word text is also a component")
	}
}

func TestQuizNext_WordCard_IsAlsoComponent_False(t *testing.T) {
	s := openTestDB(t)
	seedWord(t, s, "你好", "nǐ hǎo", []string{"hello"})

	r := newRouter(s)
	rec := do(t, r, http.MethodGet, "/api/quiz/next?mode=progressive", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var card map[string]any
	decodeJSON(t, rec, &card)
	if v, _ := card["is_also_component"].(bool); v {
		t.Error("want is_also_component=false when word text is not a component")
	}
}

func TestQuizNext_CycleMode(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	id := seedWord(t, s, "你好", "nǐ hǎo", []string{"hello"})
	if err := s.AcknowledgeWord(ctx, int64(2), id); err != nil {
		t.Fatalf("AcknowledgeWord: %v", err)
	}
	r := newRouter(s)

	rec := do(t, r, "GET", "/api/quiz/next?mode=cycle", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var card models.QuizCard
	decodeJSON(t, rec, &card)
	// A freshly-acknowledged word is still in the new-word intro phase, so
	// mode=cycle is ignored in favor of new_word_mode_0 (default transl_to_zh) — issue #435.
	if card.Mode != models.ModeTranslToZh {
		t.Errorf("intro phase step 0: want %s, got %s", models.ModeTranslToZh, card.Mode)
	}
}

func TestQuizNext_VoiceToTransl_SameShapeAsZhToTransl(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	id := seedWord(t, s, "你好", "nǐ hǎo", []string{"hello"})

	p, err := s.GetSM2Progress(ctx, id)
	if err != nil || p == nil {
		t.Fatalf("GetSM2Progress: %v / %v", err, p)
	}
	p.LearningNewWord = false
	p.TotalAttempts = 1
	p.TotalCorrect = 1
	p.DueDate = time.Now().UTC().Add(-time.Hour)
	if err := s.UpdateSM2Progress(ctx, *p); err != nil {
		t.Fatalf("UpdateSM2Progress: %v", err)
	}

	r := newRouter(s)
	rec := do(t, r, "GET", "/api/quiz/next?mode="+models.ModeVoiceToTransl, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body)
	}
	var card models.QuizCard
	decodeJSON(t, rec, &card)
	if card.Mode != models.ModeVoiceToTransl {
		t.Errorf("want card.Mode=%s, got %s", models.ModeVoiceToTransl, card.Mode)
	}
	if card.Prompt != "你好" {
		t.Errorf("want prompt=你好, got %q", card.Prompt)
	}
}

// TestQuizNext_VoiceToZh covers issue #571: the card carries the hanzi for
// the audio, the translations for the voice-unavailable fallback and the
// homophone screen, and no pinyin hint.
func TestQuizNext_VoiceToZh(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	id := seedWord(t, s, "你好", "nǐ hǎo", []string{"hello"})

	p, err := s.GetSM2Progress(ctx, id)
	if err != nil || p == nil {
		t.Fatalf("GetSM2Progress: %v / %v", err, p)
	}
	p.LearningNewWord = false
	p.TotalAttempts = 1
	p.TotalCorrect = 1
	p.DueDate = time.Now().UTC().Add(-time.Hour)
	if err := s.UpdateSM2Progress(ctx, *p); err != nil {
		t.Fatalf("UpdateSM2Progress: %v", err)
	}

	r := newRouter(s)
	rec := do(t, r, "GET", "/api/quiz/next?mode="+models.ModeVoiceToZh+"&langs=en", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body)
	}
	var card models.QuizCard
	decodeJSON(t, rec, &card)
	if card.Mode != models.ModeVoiceToZh {
		t.Errorf("want card.Mode=%s, got %s", models.ModeVoiceToZh, card.Mode)
	}
	if card.ZhText != "你好" {
		t.Errorf("want zh_text=你好, got %q", card.ZhText)
	}
	if card.Prompt != "hello" {
		t.Errorf("want prompt=hello (fallback prompt), got %q", card.Prompt)
	}
	if got := card.Translations["en"]; len(got) != 1 || got[0] != "hello" {
		t.Errorf("want translations en=[hello], got %v", card.Translations)
	}
	if card.Pinyin != nil {
		t.Errorf("want no pinyin hint, got %q", *card.Pinyin)
	}
}

// nextRaw returns the JSON fields of the next card.
func nextRaw(t *testing.T, r http.Handler, query string) map[string]any {
	t.Helper()
	rec := do(t, r, "GET", "/api/quiz/next"+query, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("next%s: want 200, got %d: %s", query, rec.Code, rec.Body)
	}
	var card map[string]any
	decodeJSON(t, rec, &card)
	return card
}

// execSQL runs a statement that prepares the test database.
func execSQL(t *testing.T, s *db.Store, query string, args ...any) {
	t.Helper()
	if _, err := s.ExecForTest(query, args...); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
}

// TestQuizNext_CardFields pins all fields of each card type and mode. A field
// that is not in the list must not be in the response.
func TestQuizNext_CardFields(t *testing.T) {
	const due = "2020-01-02 03:04:05"
	const dueJSON = "2020-01-02T03:04:05Z"
	en := map[string]any{"en": []any{"hello"}, "de": []any{"hallo"}}
	word := func(mode string, more map[string]any) map[string]any {
		card := map[string]any{"mode": mode, "tier": "Mastered", "prompt": "你好", "pinyin": nil,
			"due_date": dueJSON, "interval_days": 7.0, "learning_new_word": false}
		maps.Copy(card, more)
		return card
	}
	learning := `learning_new_word = 1, total_correct = %d, total_attempts = 3`
	const mastered = `learning_new_word = 0, total_correct = 10, total_attempts = 10`
	toZh := map[string]any{"prompt": "hello", "zh_text": "你好", "translations": en}
	with := func(base map[string]any, key string, value any) map[string]any {
		card := maps.Clone(base)
		card[key] = value
		return card
	}
	learningCard := func(mode string, pinyin any) map[string]any {
		card := word(mode, toZh)
		card["pinyin"], card["tier"], card["learning_new_word"] = pinyin, "New", true
		return card
	}

	for _, tc := range []struct {
		name, progress, pinyin, mode string
		want                         map[string]any
	}{
		{"new word", `total_attempts = 0`, "nǐ hǎo", "transl_to_zh", map[string]any{"mode": "new_word", "prompt": "你好",
			"pinyin": "nǐ hǎo", "translations": en, "due_date": dueJSON, "interval_days": 7.0, "learning_new_word": false}},
		{"transl_to_zh", mastered, "nǐ hǎo", "transl_to_zh", word("transl_to_zh", toZh)},
		{"voice_to_zh", mastered, "nǐ hǎo", "voice_to_zh", word("voice_to_zh", toZh)},
		{"zh_to_transl", mastered, "nǐ hǎo", "zh_to_transl", word("zh_to_transl", nil)},
		{"zh_to_transl_no_sound", mastered, "nǐ hǎo", "zh_to_transl_no_sound", word("zh_to_transl_no_sound", nil)},
		{"voice_to_transl", mastered, "nǐ hǎo", "voice_to_transl", word("voice_to_transl", nil)},
		{"zh_pinyin_to_transl", mastered, "nǐ hǎo", "zh_pinyin_to_transl",
			word("zh_pinyin_to_transl", map[string]any{"pinyin": "nǐ hǎo"})},
		{"zh_pinyin_to_transl without pinyin", mastered, "", "zh_pinyin_to_transl", word("zh_to_transl", nil)},
		{"mask_pinyin", mastered, "nǐ hǎo", "mask_pinyin", word("transl_to_zh", with(toZh, "pinyin", "n* h**"))},
		{"mask_pinyin without pinyin", mastered, "", "mask_pinyin", word("transl_to_zh", toZh)},
		// The new-word ladder: the hint gets smaller with each correct answer.
		{"learning, step 0", fmt.Sprintf(learning, 0), "nǐ hǎo", "zh_to_transl", learningCard("transl_to_zh", "n* h**")},
		{"learning, step 1", fmt.Sprintf(learning, 1), "nǐ hǎo", "zh_to_transl", learningCard("transl_to_zh", "n* ***")},
		{"learning, step 2", fmt.Sprintf(learning, 2), "nǐ hǎo", "zh_to_transl", learningCard("transl_to_zh", nil)},
		{"learning, cycle", fmt.Sprintf(learning, 0), "nǐ hǎo", "cycle", learningCard("transl_to_zh", nil)},
		// mask_pinyin as a step of the ladder follows the same rule.
		{"learning, mask_pinyin", fmt.Sprintf(learning, 3), "nǐ hǎo", "", learningCard("transl_to_zh", nil)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := openTestDB(t)
			setPacing(t, s, 2, func(st *models.UserSettings) {
				st.NewWordMode0, st.NewWordMode1, st.NewWordMode2 = "transl_to_zh", "transl_to_zh", "transl_to_zh"
				if tc.progress == fmt.Sprintf(learning, 3) {
					st.NewWordMode2 = "mask_pinyin"
				}
			})
			id := seedWordFull(t, s, 2, "你好", tc.pinyin, []string{"hello"}, []string{"hallo"}, nil)
			execSQL(t, s, `UPDATE sm2_progress SET learning_new_word = 0, first_seen_at = '2020-01-01 00:00:00',
				due_date = ?, interval_days = 7 WHERE word_id = ?`, due, id)
			execSQL(t, s, `UPDATE sm2_progress SET `+tc.progress+` WHERE word_id = ?`, id)
			tc.want["word_id"] = float64(id)
			got := nextRaw(t, newRouter(s), "?langs=en,de&mode="+tc.mode)
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("got  %v\nwant %v", got, tc.want)
			}
		})
	}

	base := map[string]any{"word_id": 0.0, "mode": "", "due_date": dueJSON, "learning_new_word": false}
	t.Run("mnemonic", func(t *testing.T) {
		s := openTestDB(t)
		seedHMMCard(t, s)
		execSQL(t, s, `UPDATE hmm_progress SET due_date = ?, interval_days = 4 WHERE user_id = 2`, due)
		actors, err := s.GetHMMActors(context.Background(), 2)
		if err != nil {
			t.Fatal(err)
		}
		a := actors[0]
		got := nextRaw(t, newRouter(s), "")
		want := maps.Clone(base)
		maps.Copy(want, map[string]any{"card_type": "hmm", "entity_type": "actor", "entity_key": a.Initial,
			"prompt": got["prompt"], "pinyin": nil, "interval_days": 4.0, "category": a.Category, "hint": a.Hint})
		for _, key := range []string{"category", "hint"} {
			if want[key] == "" {
				delete(want, key)
			}
		}
		if prompt, _ := got["prompt"].(string); prompt == "" || !reflect.DeepEqual(got, want) {
			t.Errorf("got  %v\nwant %v", got, want)
		}
	})
	t.Run("component", func(t *testing.T) {
		s := openTestDB(t)
		ctx := context.Background()
		if err := s.SeedHanziDecompositionWithPinyinForTest(ctx, "女", "woman", `["nǚ"]`); err != nil {
			t.Fatal(err)
		}
		if err := s.SeedHanziTranslationForTest(ctx, "女", "DE", "Frau"); err != nil {
			t.Fatal(err)
		}
		s.InsertComponentProgressForTest(ctx, 2, "女", time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC))
		want := maps.Clone(base)
		maps.Copy(want, map[string]any{"card_type": "component", "prompt": "女", "pinyin": "nǚ", "is_new": true,
			"interval_days": 0.0, "definitions": map[string]any{"en": "woman", "de": "Frau"}})
		if got := nextRaw(t, newRouter(s), "?trainComponents=1"); !reflect.DeepEqual(got, want) {
			t.Errorf("got  %v\nwant %v", got, want)
		}
	})
}

// TestQuizNext_EarliestCardWins checks the choice between a word, a mnemonic
// and a component. At the same due time the word comes before the mnemonic,
// and the mnemonic before the component.
func TestQuizNext_EarliestCardWins(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	id := seedWord(t, s, "你好", "nǐ hǎo", []string{"hello"})
	seedHMMCard(t, s)
	if err := s.SeedHanziDecompositionForTest(ctx, "女", "woman"); err != nil {
		t.Fatal(err)
	}
	s.InsertComponentProgressForTest(ctx, 2, "女", time.Now())
	r := newRouter(s)

	const all = "?trainComponents=1"
	for _, tc := range []struct {
		word, hmm, component int // due so many days ago
		query, want          string
	}{
		{3, 2, 1, all, "word"},
		{1, 3, 2, all, "hmm"},
		{2, 3, 1, all, "hmm"},
		{1, 2, 3, all, "component"},
		{2, 1, 3, all, "component"},
		{2, 2, 2, all, "word"},
		{1, 2, 2, all, "hmm"},
		{2, 1, 2, all, "word"},
		// A type that is off does not count.
		{1, 2, 3, "", "hmm"},
		{1, 2, 3, "?trainComponents=true", "hmm"},
		{1, 3, 2, all + "&mnemonics=false", "component"},
		{1, 3, 2, "?mnemonics=false", "word"},
		{1, 3, 2, all + "&difficult=true", "word"},
	} {
		execSQL(t, s, `UPDATE sm2_progress SET learning_new_word = 0, total_attempts = 5, first_seen_at = '2020-01-01 00:00:00',
			drill_flag = 1, due_date = datetime(date('now'), ?) WHERE word_id = ?`, fmt.Sprintf("-%d days", tc.word), id)
		execSQL(t, s, `UPDATE hmm_progress SET due_date = datetime(date('now'), ?) WHERE user_id = 2`, fmt.Sprintf("-%d days", tc.hmm))
		execSQL(t, s, `UPDATE component_progress SET due_date = datetime(date('now'), ?) WHERE user_id = 2`, fmt.Sprintf("-%d days", tc.component))
		got, _ := nextRaw(t, r, tc.query)["card_type"].(string)
		if got == "" {
			got = "word"
		}
		if got != tc.want {
			t.Errorf("word -%d, mnemonic -%d, component -%d days, query %q: want %s, got %s", tc.word, tc.hmm, tc.component, tc.query, tc.want, got)
		}
	}
}

// TestQuizNext_SentenceCardComesFirst checks that a sentence card comes before
// an older mnemonic card, that it is not part of the drill, and that the other
// cards come when no sentence fits.
func TestQuizNext_SentenceCardComesFirst(t *testing.T) {
	s := openTestDB(t)
	wo, _, _ := seedSentenceScenario(t, s, 2)
	enableSentenceBlank(t, s, 2, true, 100)
	seedHMMCard(t, s)
	execSQL(t, s, `UPDATE hmm_progress SET due_date = '2020-01-01 00:00:00' WHERE user_id = 2`)
	execSQL(t, s, `UPDATE sm2_progress SET drill_flag = 1 WHERE word_id = ?`, wo)
	r := newRouter(s)

	if got := nextRaw(t, r, "?mode=transl_to_zh"); got["card_type"] != "sentence" {
		t.Errorf("want a sentence card, got %v", got)
	}
	if got := nextRaw(t, r, "?difficult=true"); got["card_type"] != nil || got["word_id"] != float64(wo) {
		t.Errorf("drill: want the word card %d, got %v", wo, got)
	}
	if got := nextRaw(t, r, "?tags=other"); got["card_type"] != "hmm" {
		t.Errorf("no sentence for the tag: want the mnemonic card, got %v", got)
	}
}

// TestQuizNext_Drill checks that the drill ignores the filters, the due date
// and the words answered before.
func TestQuizNext_Drill(t *testing.T) {
	s := openTestDB(t)
	flagged := seedWord(t, s, "难", "nán", []string{"difficult"})
	seedWord(t, s, "新", "xīn", []string{"new"})
	execSQL(t, s, `UPDATE sm2_progress SET drill_flag = 1, learning_new_word = 0, total_attempts = 10, total_correct = 1,
		first_seen_at = datetime('now'), due_date = datetime('now', '+30 days') WHERE word_id = ?`, flagged)
	r := newRouter(s)
	got := nextRaw(t, r, fmt.Sprintf("?difficult=true&tags=other&bucket=85-100&exclude=%d&mode=zh_to_transl", flagged))
	if got["word_id"] != float64(flagged) || got["mode"] != "zh_to_transl" || got["session_extension"] != nil {
		t.Errorf("want the flagged word %d in zh_to_transl, not a session extension, got %v", flagged, got)
	}
}

// TestQuizNext_WordFilters checks skip_new, tags and a list of excluded words
// with parts that are no IDs.
func TestQuizNext_WordFilters(t *testing.T) {
	s := openTestDB(t)
	fresh := seedWordFull(t, s, 2, "新", "xīn", []string{"new"}, nil, []string{"a"})
	r := newRouter(s)
	if rec := do(t, r, "GET", "/api/quiz/next?skip_new=true", nil); rec.Code != http.StatusNotFound {
		t.Errorf("skip_new with only new words: want 404, got %d: %s", rec.Code, rec.Body)
	}
	old := seedWordFull(t, s, 2, "旧", "jiù", []string{"old"}, nil, []string{"b"})
	older := seedWordFull(t, s, 2, "老", "lǎo", []string{"older"}, nil, []string{"b"})
	for id, due := range map[int64]string{old: "-1 day", older: "-2 days"} {
		execSQL(t, s, `UPDATE sm2_progress SET learning_new_word = 0, total_attempts = 5, first_seen_at = datetime('now', '-9 days'),
			due_date = datetime('now', ?) WHERE word_id = ?`, due, id)
	}
	for _, tc := range []struct {
		query string
		want  int64
	}{
		{"", fresh},
		{"?skip_new=true", older},
		{"?skip_new=1", fresh},
		{"?tags=b", older},
		{"?tags=a,b", fresh},
		{fmt.Sprintf("?tags=b&exclude=x,-1,,%%20%d%%20", older), old},
		{fmt.Sprintf("?tags=b&exclude=%d,%d", old, older), older},
	} {
		if got := nextRaw(t, r, tc.query)["word_id"]; got != float64(tc.want) {
			t.Errorf("%q: want word %d, got %v", tc.query, tc.want, got)
		}
	}
}

func TestQuizNext_ExcludeComponents(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	for char, days := range map[string]int{"女": -3, "子": -2, "口": -1} {
		if err := s.SeedHanziDecompositionForTest(ctx, char, "meaning"); err != nil {
			t.Fatal(err)
		}
		s.InsertComponentProgressForTest(ctx, 2, char, time.Now().AddDate(0, 0, days))
	}
	r := newRouter(s)
	for exclude, want := range map[string]string{"": "女", "女": "子", "女,, 子 ,": "口", "女,子,口": "女"} {
		if got := nextRaw(t, r, "?trainComponents=1&exclude_components="+url.QueryEscape(exclude))["prompt"]; got != want {
			t.Errorf("exclude_components=%q: want %s, got %v", exclude, want, got)
		}
	}
}

// TestQuizNext_StoreErrors pins the status and the text of each error. Some
// errors come with their own text, the others only as "internal server error".
func TestQuizNext_StoreErrors(t *testing.T) {
	const hidden = "internal server error"
	for _, tc := range []struct{ name, breakDB, query, want string }{
		{"pacing", "ALTER TABLE user_settings RENAME TO broken", "", hidden},
		{"word", "ALTER TABLE sm2_progress RENAME TO broken", "?skip_new=true", hidden},
		{"drill", "ALTER TABLE sm2_progress RENAME TO broken", "?difficult=true", hidden},
		{"mnemonic", "ALTER TABLE hmm_progress RENAME TO broken", "?skip_new=true", "get next due hmm card: "},
		{"component", "ALTER TABLE component_progress RENAME TO broken", "?skip_new=true&trainComponents=1", "find components colliding with known words: "},
		{"word is also a component", "ALTER TABLE component_progress RENAME TO broken", "?skip_new=true", hidden},
		{"translations of a new word", "DROP VIEW user_translations", "?tags=new", "get translations: "},
		{"translations", "DROP VIEW user_translations", "?tags=old&mode=transl_to_zh", "get translations: "},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := openTestDB(t)
			seedWordFull(t, s, 2, "新", "xīn", []string{"new"}, nil, []string{"new"})
			old := seedWordFull(t, s, 2, "旧", "jiù", []string{"old"}, nil, []string{"old"})
			execSQL(t, s, `UPDATE sm2_progress SET learning_new_word = 0, total_attempts = 5, drill_flag = 1,
				first_seen_at = datetime('now', '-9 days'), due_date = datetime('now', '-1 day') WHERE word_id = ?`, old)
			execSQL(t, s, tc.breakDB)
			rec := do(t, newRouter(s), "GET", "/api/quiz/next"+tc.query, nil)
			var body map[string]string
			decodeJSON(t, rec, &body)
			got := body["error"]
			if tc.want != hidden {
				tc.want += "SQL logic error: no such table: "
			}
			if rec.Code != http.StatusInternalServerError || !strings.HasPrefix(got, tc.want) {
				t.Errorf("want 500 with %q, got %d with %q", tc.want, rec.Code, got)
			}
		})
	}

	t.Run("sentence card", func(t *testing.T) {
		s := openTestDB(t)
		seedSentenceScenario(t, s, 2)
		enableSentenceBlank(t, s, 2, true, 100)
		execSQL(t, s, `ALTER TABLE cedict_entries RENAME TO broken`)
		rec := do(t, newRouter(s), "GET", "/api/quiz/next", nil)
		if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), hidden) {
			t.Errorf("want 500 with %q, got %d: %s", hidden, rec.Code, rec.Body)
		}
	})

	t.Run("pinned cycle mode", func(t *testing.T) {
		s := openTestDB(t)
		id := seedWord(t, s, "旧", "jiù", []string{"old"})
		setPacing(t, s, 2, func(st *models.UserSettings) {
			st.CycleAdvanceOnKnownOnly, st.CycleSequence = true, "zh_to_transl"
		})
		execSQL(t, s, `UPDATE sm2_progress SET learning_new_word = 0, total_attempts = 5, first_seen_at = datetime('now', '-9 days'),
			due_date = datetime('now', '-1 day'), cycle_pin_mode = 'transl_to_zh' WHERE word_id = ?`, id)
		r := newRouter(s)
		if got := nextRaw(t, r, "?mode=cycle")["mode"]; got != "transl_to_zh" {
			t.Errorf("want the pinned mode, got %v", got)
		}
		// The error is only logged, and the cycle goes on.
		execSQL(t, s, `ALTER TABLE sm2_progress RENAME COLUMN cycle_pin_mode TO broken`)
		if got := nextRaw(t, r, "?mode=cycle")["mode"]; got != "zh_to_transl" {
			t.Errorf("want the mode of the cycle, got %v", got)
		}
	})
}

// TestQuizNext_WithoutSettings checks the defaults when the settings of the
// user cannot be loaded.
func TestQuizNext_WithoutSettings(t *testing.T) {
	s := openTestDB(t)
	id := seedWordFull(t, s, 2, "旧", "jiù", []string{"old"}, []string{"alt"}, nil)
	later := seedWord(t, s, "后", "hòu", []string{"later"})
	for wordID, due := range map[int64]string{id: "-1 day", later: "+9 days"} {
		execSQL(t, s, `UPDATE sm2_progress SET learning_new_word = 0, total_attempts = 5, first_seen_at = datetime('now', '-9 days'),
			due_date = datetime('now', ?) WHERE word_id = ?`, due, wordID)
	}
	execSQL(t, s, `ALTER TABLE user_settings RENAME TO broken`)
	if st, err := s.GetUserSettings(context.Background(), 2); st != nil || err == nil {
		t.Fatalf("want no settings, got %v, %v", st, err)
	}
	r := newRouter(s)
	got := nextRaw(t, r, "?skip_new=true&mode=progressive")
	if got["mode"] != "transl_to_zh" || !reflect.DeepEqual(got["translations"], map[string]any{"en": []any{"old"}}) {
		t.Errorf("want transl_to_zh with the English translation, got %v", got)
	}
	if got := nextRaw(t, r, "?skip_new=true&mode=cycle")["mode"]; got != "transl_to_zh" {
		t.Errorf("cycle: want position 5 of the default sequence (transl_to_zh), got %v", got)
	}
	got = nextRaw(t, r, fmt.Sprintf("?skip_new=true&mode=random&exclude=%d", id))
	if got["word_id"] != float64(later) || got["session_extension"] != true {
		t.Errorf("want word %d as session extension, got %v", later, got)
	}
	execSQL(t, s, `UPDATE sm2_progress SET learning_new_word = 1 WHERE word_id = ?`, id)
	if got := nextRaw(t, r, "?skip_new=true")["mode"]; got != "transl_to_zh" {
		t.Errorf("new-word ladder: want transl_to_zh, got %v", got)
	}
}
