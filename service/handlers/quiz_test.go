package handlers_test

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"
	"vocabulary_trainer/db"
	"vocabulary_trainer/handlers"
	"vocabulary_trainer/models"

	"github.com/go-chi/chi/v5"
)

// enableSentenceBlank fetches the user's current settings, flips the
// sentence-blank fields, and saves them back — mirroring how the frontend
// settings page PATCHes the full settings object.
func enableSentenceBlank(t *testing.T, s *db.Store, userID int64, enabled bool, ratio int) {
	t.Helper()
	ctx := context.Background()
	st, err := s.GetUserSettings(ctx, userID)
	if err != nil {
		t.Fatalf("GetUserSettings: %v", err)
	}
	st.SentenceBlankEnabled = enabled
	st.SentenceBlankRatio = ratio
	if err := s.UpdateUserSettings(ctx, userID, *st); err != nil {
		t.Fatalf("UpdateUserSettings: %v", err)
	}
}

// seedSentenceScenario seeds three acknowledged component words plus a
// sentence word (我买牛奶, tagged test_s, left unacknowledged) that fully
// segments from them — the shared fixture for sentence-blank handler tests.
func seedSentenceScenario(t *testing.T, s *db.Store, userID int64) (wo, mai, niunai int64) {
	t.Helper()
	ctx := context.Background()
	wo = seedWordFull(t, s, userID, "我", "wǒ", []string{"I"}, nil, nil)
	mai = seedWordFull(t, s, userID, "买", "mǎi", []string{"buy"}, nil, nil)
	niunai = seedWordFull(t, s, userID, "牛奶", "niú nǎi", []string{"milk"}, nil, nil)
	for _, id := range []int64{wo, mai, niunai} {
		if err := s.AcknowledgeWord(ctx, userID, id); err != nil {
			t.Fatalf("AcknowledgeWord %d: %v", id, err)
		}
	}
	seedWordFull(t, s, userID, "我买牛奶", "wǒ mǎi niú nǎi", []string{"I buy milk"}, nil, []string{"test_s"})
	return
}

// makeDifficultWord acknowledges a word (so first_seen_date is set) then writes a
// graduated, low-accuracy progress row so it qualifies for the difficult drill.
func makeDifficultWord(t *testing.T, s *db.Store, r http.Handler, id int64, tc, ta int, ef float64) {
	t.Helper()
	do(t, r, "POST", "/api/quiz/acknowledge", map[string]any{"word_id": id})
	err := s.UpdateSM2Progress(context.Background(), models.SM2Progress{
		WordID:          id,
		Repetitions:     0,
		Easiness:        ef,
		IntervalDays:    1,
		DueDate:         time.Now().UTC().Add(24 * time.Hour),
		TotalCorrect:    tc,
		TotalAttempts:   ta,
		StreakBonus:     0,
		LearningNewWord: false,
	})
	if err != nil {
		t.Fatalf("makeDifficultWord(%d): %v", id, err)
	}
}

func TestQuizSkip_Valid(t *testing.T) {
	s := openTestDB(t)
	id := seedWord(t, s, "你好", "nǐ hǎo", []string{"hello"})
	r := newRouter(s)
	ctx := context.Background()

	beforeP, _ := s.GetSM2Progress(ctx, id)

	rec := do(t, r, "POST", "/api/quiz/skip", map[string]int64{"word_id": id})
	if rec.Code != http.StatusNoContent {
		t.Fatalf("want 204, got %d: %s", rec.Code, rec.Body)
	}

	afterP, _ := s.GetSM2Progress(ctx, id)
	if afterP.TotalAttempts != beforeP.TotalAttempts {
		t.Error("skip should not change total_attempts")
	}
	if !afterP.DueDate.After(beforeP.DueDate) {
		t.Error("skip should move due_date forward")
	}
}

func TestQuizSkip_DaysOne(t *testing.T) {
	s := openTestDB(t)
	id := seedWord(t, s, "你好", "nǐ hǎo", []string{"hello"})
	r := newRouter(s)
	ctx := context.Background()

	beforeP, _ := s.GetSM2Progress(ctx, id)

	rec := do(t, r, "POST", "/api/quiz/skip", map[string]any{"word_id": id, "days": 1})
	if rec.Code != http.StatusNoContent {
		t.Fatalf("want 204, got %d: %s", rec.Code, rec.Body)
	}

	afterP, _ := s.GetSM2Progress(ctx, id)
	if afterP.TotalAttempts != beforeP.TotalAttempts {
		t.Error("skip should not change total_attempts")
	}
	delta := afterP.DueDate.Sub(time.Now())
	if delta < 23*time.Hour || delta > 25*time.Hour {
		t.Errorf("days=1 should move due_date ~24h ahead, got delta=%v", delta)
	}
}

// Issue #536: reveal=true returns the skipped word's answer and still skips.
func TestQuizSkip_RevealReturnsAnswer(t *testing.T) {
	s := openTestDB(t)
	id := seedWord(t, s, "你好", "nǐ hǎo", []string{"hello"})
	r := newRouter(s)
	ctx := context.Background()

	beforeP, _ := s.GetSM2Progress(ctx, id)

	rec := do(t, r, "POST", "/api/quiz/skip", map[string]any{"word_id": id, "days": 1, "reveal": true})
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body)
	}
	var resp models.SkipRevealResponse
	decodeJSON(t, rec, &resp)
	if resp.ZhText != "你好" {
		t.Errorf("zh_text: want 你好, got %q", resp.ZhText)
	}
	if resp.Pinyin == nil || *resp.Pinyin != "nǐ hǎo" {
		t.Errorf("pinyin: want nǐ hǎo, got %v", resp.Pinyin)
	}
	if len(resp.Translations["en"]) != 1 || resp.Translations["en"][0] != "hello" {
		t.Errorf("translations: want en=[hello], got %v", resp.Translations)
	}

	afterP, _ := s.GetSM2Progress(ctx, id)
	if afterP.TotalAttempts != beforeP.TotalAttempts {
		t.Error("skip with reveal should not change total_attempts")
	}
	if !afterP.DueDate.After(beforeP.DueDate) {
		t.Error("skip with reveal should move due_date forward")
	}
}

func TestQuizSkip_NotFound(t *testing.T) {
	r := newRouter(openTestDB(t))
	rec := do(t, r, "POST", "/api/quiz/skip", map[string]int64{"word_id": 9999})
	if rec.Code != http.StatusNotFound {
		t.Errorf("want 404, got %d", rec.Code)
	}
}

func TestQuizAcknowledge_Valid(t *testing.T) {
	s := openTestDB(t)
	id := seedWord(t, s, "你好", "nǐ hǎo", []string{"hello"})
	r := newRouter(s)
	ctx := context.Background()

	rec := do(t, r, "POST", "/api/quiz/acknowledge", map[string]int64{"word_id": id})
	if rec.Code != http.StatusNoContent {
		t.Fatalf("want 204, got %d: %s", rec.Code, rec.Body)
	}

	p, _ := s.GetSM2Progress(ctx, id)
	if p.TotalAttempts != 1 {
		t.Errorf("total_attempts: want 1, got %d", p.TotalAttempts)
	}
	if p.TotalCorrect != 0 {
		t.Errorf("total_correct: want 0, got %d", p.TotalCorrect)
	}
	if !p.LearningNewWord {
		t.Error("acknowledge must set learning_new_word=true so the word enters the learning phase")
	}
}

func TestQuizAcknowledge_Idempotent(t *testing.T) {
	s := openTestDB(t)
	id := seedWord(t, s, "你好", "nǐ hǎo", []string{"hello"})
	r := newRouter(s)
	ctx := context.Background()

	// Acknowledge twice — should not increment total_attempts beyond 1
	do(t, r, "POST", "/api/quiz/acknowledge", map[string]int64{"word_id": id})
	do(t, r, "POST", "/api/quiz/acknowledge", map[string]int64{"word_id": id})

	p, _ := s.GetSM2Progress(ctx, id)
	if p.TotalAttempts != 1 {
		t.Errorf("total_attempts after double acknowledge: want 1, got %d", p.TotalAttempts)
	}
}

func TestQuizAcknowledge_NotFound(t *testing.T) {
	r := newRouter(openTestDB(t))
	rec := do(t, r, "POST", "/api/quiz/acknowledge", map[string]int64{"word_id": 9999})
	if rec.Code != http.StatusNotFound {
		t.Errorf("want 404, got %d", rec.Code)
	}
}

func TestQuizAcknowledge_CreatesComponentProgress(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()

	// Seed 女 as a component (definition only).
	if err := s.SeedHanziDecompositionForTest(ctx, "女", "woman"); err != nil {
		t.Fatalf("seed component: %v", err)
	}
	// Seed 妈 with definition and a decomposition that contains 女.
	if err := s.SeedHanziDecompositionWithDecompForTest(ctx, "妈", "mother", "⿰女马"); err != nil {
		t.Fatalf("seed char: %v", err)
	}

	id := seedWord(t, s, "妈妈", "māmā", []string{"mother"})
	r := newRouter(s)

	rec := do(t, r, "POST", "/api/quiz/acknowledge", map[string]int64{"word_id": id})
	if rec.Code != http.StatusNoContent {
		t.Fatalf("want 204, got %d: %s", rec.Code, rec.Body)
	}
	// Component/sub-word initialisation now runs in the background (see
	// initComponentsAsync) so the request doesn't block on it; wait for it to
	// finish before asserting on its result.
	handlers.WaitForComponentInit()

	_, total, err := s.GetComponentCounts(ctx, int64(2), nil)
	if err != nil {
		t.Fatalf("GetComponentCounts: %v", err)
	}
	if total == 0 {
		t.Error("expected component_progress rows after acknowledge")
	}
}

func TestRecordTime_AccumulatesAndAppearsInDailyStats(t *testing.T) {
	s := openTestDB(t)
	r := newRouter(s)

	rec := do(t, r, "POST", "/api/quiz/record-time", map[string]any{"seconds": 60})
	if rec.Code != http.StatusNoContent {
		t.Fatalf("want 204, got %d: %s", rec.Code, rec.Body.String())
	}

	rec = do(t, r, "POST", "/api/quiz/record-time", map[string]any{"seconds": 30})
	if rec.Code != http.StatusNoContent {
		t.Fatalf("want 204, got %d: %s", rec.Code, rec.Body.String())
	}

	rec = do(t, r, "GET", "/api/quiz/daily-stats", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d", rec.Code)
	}
	var resp models.DailyStatsResponse
	decodeJSON(t, rec, &resp)
	if len(resp.Days) != 1 {
		t.Fatalf("expected 1 day, got %d", len(resp.Days))
	}
	if resp.Days[0].TrainingSeconds != 90 {
		t.Errorf("training_seconds: want 90, got %d", resp.Days[0].TrainingSeconds)
	}
}

func TestRecordTime_RejectsInvalidSeconds(t *testing.T) {
	r := newRouter(openTestDB(t))

	for _, secs := range []int{0, -1, 3601} {
		rec := do(t, r, "POST", "/api/quiz/record-time", map[string]any{"seconds": secs})
		if rec.Code != http.StatusBadRequest {
			t.Errorf("seconds=%d: want 400, got %d", secs, rec.Code)
		}
	}
}

func TestAdvanceHandler_NoWordsAvailable(t *testing.T) {
	s := openTestDB(t)
	r := newRouter(s)

	// No seen words — advance should return 0 without error.
	rec := do(t, r, "POST", "/api/quiz/advance", map[string]any{"count": 10, "reset_new_cap": false})
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var resp map[string]any
	decodeJSON(t, rec, &resp)
	if resp["advanced"].(float64) != 0 {
		t.Errorf("expected advanced=0, got %v", resp["advanced"])
	}
}

func TestAdvanceHandler_AdvancesWords(t *testing.T) {
	s := openTestDB(t)
	r := newRouter(s)
	ctx := context.Background()

	// Seed a word, acknowledge it (marks as seen, due_date = now), then skip
	// it forward so it has a future due date.
	wid, err := s.CreateWord(ctx, int64(2), models.CreateWordRequest{ZhText: "测试", Translations: map[string][]string{"en": {"test"}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AcknowledgeWord(ctx, int64(2), wid); err != nil {
		t.Fatal(err)
	}
	if err := s.SkipWord(ctx, int64(2), wid, 1); err != nil {
		t.Fatal(err)
	}

	rec := do(t, r, "POST", "/api/quiz/advance", map[string]any{"count": 1, "reset_new_cap": false})
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var resp map[string]any
	decodeJSON(t, rec, &resp)
	if resp["advanced"].(float64) != 1 {
		t.Errorf("expected advanced=1, got %v", resp["advanced"])
	}
}

func TestAdvanceHandler_ResetCapReflectedInNext(t *testing.T) {
	s := openTestDB(t)
	// Use a handler with MaxNewPerDay=0 so new words are normally blocked.
	quizH := &handlers.QuizHandler{Store: s, MaxNewPerDay: 0}
	r := chi.NewRouter()
	r.Use(handlers.WithUserID(2))
	r.Get("/api/quiz/next", quizH.Next)
	r.Post("/api/quiz/advance", quizH.Advance)
	ctx := context.Background()

	// Seed a word (unseen).
	if _, err := s.CreateWord(ctx, int64(2), models.CreateWordRequest{ZhText: "新词", Translations: map[string][]string{"en": {"new word"}}}); err != nil {
		t.Fatal(err)
	}

	// With cap=0 and no reset, next should return no words.
	rec := do(t, r, "GET", "/api/quiz/next", nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 before cap reset, got %d", rec.Code)
	}

	// Reset cap.
	rec = do(t, r, "POST", "/api/quiz/advance", map[string]any{"count": 0, "reset_new_cap": true})
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}

	// Now next should return the unseen word.
	rec = do(t, r, "GET", "/api/quiz/next", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 after cap reset, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestAcknowledgeRandomHandler_MarksWordsDue(t *testing.T) {
	s := openTestDB(t)
	r := newRouter(s)
	ctx := context.Background()

	// Seed 5 unseen words for user 2.
	for i, zh := range []string{"一", "二", "三", "四", "五"} {
		if _, err := s.CreateWord(ctx, int64(2), models.CreateWordRequest{ZhText: zh, Translations: map[string][]string{"en": {"word" + string(rune('a'+i))}}}); err != nil {
			t.Fatalf("CreateWord %s: %v", zh, i)
		}
	}

	// due_today should be 0 before.
	stats := do(t, r, "GET", "/api/quiz/stats", nil)
	var s0 map[string]int
	decodeJSON(t, stats, &s0)
	if s0["due_today"] != 0 {
		t.Fatalf("expected due_today=0 before, got %d", s0["due_today"])
	}

	// Acknowledge 3 random words.
	rec := do(t, r, "POST", "/api/quiz/acknowledge-random", map[string]any{"count": 3})
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var resp map[string]int
	decodeJSON(t, rec, &resp)
	if resp["acknowledged"] != 3 {
		t.Errorf("want acknowledged=3, got %d", resp["acknowledged"])
	}

	// due_today should now be 3.
	stats = do(t, r, "GET", "/api/quiz/stats", nil)
	var s1 map[string]int
	decodeJSON(t, stats, &s1)
	if s1["due_today"] != 3 {
		t.Errorf("want due_today=3, got %d", s1["due_today"])
	}
}

func TestAcknowledgeRandomHandler_CapsAtAvailable(t *testing.T) {
	s := openTestDB(t)
	r := newRouter(s)
	ctx := context.Background()

	// Seed only 2 unseen words.
	for _, zh := range []string{"甲", "乙"} {
		if _, err := s.CreateWord(ctx, int64(2), models.CreateWordRequest{ZhText: zh, Translations: map[string][]string{"en": {"word"}}}); err != nil {
			t.Fatalf("CreateWord %s: %v", zh, err)
		}
	}

	// Ask for 10, should only acknowledge the 2 available.
	rec := do(t, r, "POST", "/api/quiz/acknowledge-random", map[string]any{"count": 10})
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var resp map[string]int
	decodeJSON(t, rec, &resp)
	if resp["acknowledged"] != 2 {
		t.Errorf("want acknowledged=2, got %d", resp["acknowledged"])
	}
}

// TestAcknowledgeRandomHandler_RespectsNewWordCap reproduces issue #344: bulk
// onboarding import (which drives acknowledge-random with a large count, e.g.
// the "start training with 20 words" onboarding option) must not bypass the
// same daily new-word pacing cap that governs manually-added words. Only up
// to the user's max_new_words_per_day should be force-acknowledged as
// immediately due; the rest must stay unseen so GetNextCard introduces them
// gradually, exactly like organically-created new words.
func TestAcknowledgeRandomHandler_RespectsNewWordCap(t *testing.T) {
	s := openTestDB(t)
	r := newRouter(s)
	ctx := context.Background()

	// Seed 20 unseen words for user 2 — mirroring a bulk HSK1 import.
	for i := 0; i < 20; i++ {
		zh := string(rune('一' + i))
		if _, err := s.CreateWord(ctx, int64(2), models.CreateWordRequest{
			ZhText:       zh,
			Translations: map[string][]string{"en": {"word"}},
		}); err != nil {
			t.Fatalf("CreateWord %s: %v", zh, err)
		}
	}

	// The default per-user daily new-word cap is 5 (see ensureUserSettings).
	rec := do(t, r, "POST", "/api/quiz/acknowledge-random", map[string]any{"count": 20})
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var resp map[string]int
	decodeJSON(t, rec, &resp)
	if resp["acknowledged"] != 5 {
		t.Errorf("want acknowledged capped at the daily new-word limit (5), got %d", resp["acknowledged"])
	}

	stats := do(t, r, "GET", "/api/quiz/stats", nil)
	var s1 map[string]int
	decodeJSON(t, stats, &s1)
	if s1["due_today"] != 5 {
		t.Errorf("want due_today=5 (not all 20 flooding the session), got %d", s1["due_today"])
	}
	if s1["new_today"] != 5 {
		t.Errorf("want new_today=5, got %d", s1["new_today"])
	}
}

func TestAcknowledgeRandomHandler_InvalidCount(t *testing.T) {
	s := openTestDB(t)
	r := newRouter(s)

	rec := do(t, r, "POST", "/api/quiz/acknowledge-random", map[string]any{"count": 0})
	if rec.Code != http.StatusBadRequest {
		t.Errorf("expected 400 for count=0, got %d", rec.Code)
	}
}

func TestAcknowledgeRandomHandler_CreatesComponentProgress(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()

	// Seed 女 as a component (definition only).
	if err := s.SeedHanziDecompositionForTest(ctx, "女", "woman"); err != nil {
		t.Fatalf("seed component: %v", err)
	}
	// Seed 妈 with decomposition containing 女.
	if err := s.SeedHanziDecompositionWithDecompForTest(ctx, "妈", "mother", "⿰女马"); err != nil {
		t.Fatalf("seed char: %v", err)
	}

	if _, err := s.CreateWord(ctx, int64(2), models.CreateWordRequest{
		ZhText:       "妈",
		Translations: map[string][]string{"en": {"mother"}},
	}); err != nil {
		t.Fatalf("CreateWord: %v", err)
	}

	r := newRouter(s)
	rec := do(t, r, "POST", "/api/quiz/acknowledge-random", map[string]any{"count": 1})
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body.String())
	}

	_, total, err := s.GetComponentCounts(ctx, int64(2), nil)
	if err != nil {
		t.Fatalf("GetComponentCounts: %v", err)
	}
	if total == 0 {
		t.Error("expected component_progress rows after acknowledge-random")
	}
}

func TestQuizLangs_Empty(t *testing.T) {
	r := newRouter(openTestDB(t))
	rec := do(t, r, "GET", "/api/quiz/langs", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body)
	}
	var langs []string
	decodeJSON(t, rec, &langs)
	if len(langs) != 0 {
		t.Errorf("expected empty langs, got %v", langs)
	}
}

func TestQuizLangs_AfterInsertEN(t *testing.T) {
	s := openTestDB(t)
	seedWord(t, s, "你好", "nǐ hǎo", []string{"hello"})
	r := newRouter(s)

	rec := do(t, r, "GET", "/api/quiz/langs", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body)
	}
	var langs []string
	decodeJSON(t, rec, &langs)
	if len(langs) != 1 || langs[0] != "en" {
		t.Errorf("expected [en], got %v", langs)
	}
}

func TestQuizLangs_ENandDE(t *testing.T) {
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

	rec := do(t, r, "GET", "/api/quiz/langs", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body)
	}
	var langs []string
	decodeJSON(t, rec, &langs)
	if len(langs) != 2 {
		t.Fatalf("expected 2 langs, got %v", langs)
	}
	// Sorted: de, en
	if langs[0] != "de" || langs[1] != "en" {
		t.Errorf("expected [de en], got %v", langs)
	}
}

func TestQuizCycleAdvances(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	id := seedWord(t, s, "你好", "nǐ hǎo", []string{"hello"})
	if err := s.AcknowledgeWord(ctx, int64(2), id); err != nil {
		t.Fatalf("AcknowledgeWord: %v", err)
	}

	// Graduate the word so cycle-position logic (not the new-word intro
	// ladder) governs mode selection, then set total_attempts=2 directly so
	// position=(2-1)%3=1 → transl_to_zh.
	p, err := s.GetSM2Progress(ctx, id)
	if err != nil || p == nil {
		t.Fatalf("GetSM2Progress: %v / %v", err, p)
	}
	p.LearningNewWord = false
	p.TotalAttempts = 2
	p.TotalCorrect = 1
	p.DueDate = time.Now().UTC().Add(-time.Hour)
	if err := s.UpdateSM2Progress(ctx, *p); err != nil {
		t.Fatalf("UpdateSM2Progress: %v", err)
	}

	r := newRouter(s)
	rec := do(t, r, "GET", "/api/quiz/next?mode=cycle", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var card models.QuizCard
	decodeJSON(t, rec, &card)
	// total_attempts=2 → (2-1)%3=1 → transl_to_zh
	if card.Mode != models.ModeTranslToZh {
		t.Errorf("cycle position 1: want %s, got %s", models.ModeTranslToZh, card.Mode)
	}
}

func TestQuizCycleWraps(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	id := seedWord(t, s, "你好", "nǐ hǎo", []string{"hello"})

	// Set total_attempts=4 so position=(4-1)%3=0 in the default 3-step
	// sequence, wrapping back to position 0. Graduated (learning_new_word=false)
	// so cycle-position logic, not the new-word intro ladder, governs mode
	// selection; all 3 default-sequence steps are eligible for the resulting
	// "0-49" (Struggling) bucket under DefaultRandomModeConfig.
	// AcknowledgeWord first to set first_seen_date (required for GetNextCard).
	if err := s.AcknowledgeWord(ctx, int64(2), id); err != nil {
		t.Fatalf("AcknowledgeWord: %v", err)
	}
	p, err := s.GetSM2Progress(ctx, id)
	if err != nil || p == nil {
		t.Fatalf("GetSM2Progress: %v / %v", err, p)
	}
	p.LearningNewWord = false
	p.TotalAttempts = 4
	p.TotalCorrect = 1
	p.DueDate = time.Now().UTC().Add(-time.Hour)
	if err := s.UpdateSM2Progress(ctx, *p); err != nil {
		t.Fatalf("UpdateSM2Progress: %v", err)
	}

	r := newRouter(s)

	rec := do(t, r, "GET", "/api/quiz/next?mode=cycle", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var card models.QuizCard
	decodeJSON(t, rec, &card)
	// total_attempts=4 → unfiltered 3-step sequence → (4-1)%3=0 → zh_pinyin_to_transl
	if card.Mode != models.ModeZhPinyinToTransl {
		t.Errorf("cycle wrapped: want %s, got %s", models.ModeZhPinyinToTransl, card.Mode)
	}
}

// TestQuizCycle_NewWordPhase_IgnoresCycleSequence is a regression test for
// issue #435: the user's overall training mode must never affect a word
// still in the new-word intro phase (learning_new_word=true) — only the
// new_word_mode_0/1/2 settings govern, keyed off total_correct. cycle_sequence
// is deliberately configured to a different order than new_word_mode_0/1/2 so
// the test fails if cycle mode's own sequence leaks into the intro phase.
func TestQuizCycle_NewWordPhase_IgnoresCycleSequence(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	r := newRouter(s)

	patchPayload := map[string]string{
		"primary_lang":         "en",
		"secondary_lang":       "",
		"prog_new":             "transl_to_zh",
		"prog_tier_struggling": "transl_to_zh",
		"prog_tier_learning":   "zh_pinyin_to_transl",
		"prog_tier_practicing": "zh_to_transl",
		"prog_tier_mastered":   "random",
		"new_word_mode_0":      "zh_to_transl",
		"new_word_mode_1":      "zh_pinyin_to_transl",
		"new_word_mode_2":      "transl_to_zh",
		"cycle_sequence":       "transl_to_zh,zh_pinyin_to_transl,zh_to_transl",
	}
	rec := do(t, r, http.MethodPatch, "/api/settings", patchPayload)
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH settings: want 200, got %d: %s", rec.Code, rec.Body.String())
	}

	id := seedWord(t, s, "你好", "nǐ hǎo", []string{"hello"})
	if err := s.AcknowledgeWord(ctx, int64(2), id); err != nil {
		t.Fatalf("AcknowledgeWord: %v", err)
	}

	// total_attempts varies independently of total_correct to prove cycle
	// position (which is normally driven by total_attempts) plays no role.
	wantModes := []string{models.ModeZhToTransl, models.ModeZhPinyinToTransl, models.ModeTranslToZh}
	for i, want := range wantModes {
		p, err := s.GetSM2Progress(ctx, id)
		if err != nil || p == nil {
			t.Fatalf("iter %d: GetSM2Progress: %v / %v", i, err, p)
		}
		p.TotalCorrect = i
		p.TotalAttempts = i + 5
		p.DueDate = time.Now().UTC().Add(-time.Hour)
		if err := s.UpdateSM2Progress(ctx, *p); err != nil {
			t.Fatalf("iter %d: UpdateSM2Progress: %v", i, err)
		}

		rec := do(t, r, "GET", "/api/quiz/next?mode=cycle", nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("iter %d: want 200, got %d: %s", i, rec.Code, rec.Body.String())
		}
		var card models.QuizCard
		decodeJSON(t, rec, &card)
		if card.Mode != want {
			t.Errorf("iter %d (total_correct=%d): want %s, got %s", i, i, want, card.Mode)
		}
	}
}

func TestQuizCycleCustomSequence(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	r := newRouter(s)

	// Set a custom 2-step cycle sequence.
	patchPayload := map[string]string{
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
	rec := do(t, r, http.MethodPatch, "/api/settings", patchPayload)
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH settings: want 200, got %d: %s", rec.Code, rec.Body.String())
	}

	id := seedWord(t, s, "你好", "nǐ hǎo", []string{"hello"})
	if err := s.AcknowledgeWord(ctx, int64(2), id); err != nil {
		t.Fatalf("AcknowledgeWord: %v", err)
	}

	// Graduate the word so the custom cycle_sequence (not the new-word intro
	// ladder) governs mode selection. total_attempts=1 → position 0.
	p, err := s.GetSM2Progress(ctx, id)
	if err != nil || p == nil {
		t.Fatalf("GetSM2Progress: %v / %v", err, p)
	}
	p.LearningNewWord = false
	p.TotalAttempts = 1
	p.DueDate = time.Now().UTC().Add(-time.Hour)
	if err := s.UpdateSM2Progress(ctx, *p); err != nil {
		t.Fatalf("UpdateSM2Progress: %v", err)
	}

	rec = do(t, r, "GET", "/api/quiz/next?mode=cycle", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var card models.QuizCard
	decodeJSON(t, rec, &card)
	// Custom sequence starts with transl_to_zh → position 0 = transl_to_zh
	if card.Mode != models.ModeTranslToZh {
		t.Errorf("custom cycle position 0: want %s, got %s", models.ModeTranslToZh, card.Mode)
	}
}

func TestQuizCycleMode_NoLearningPinyinHint(t *testing.T) {
	// transl_to_zh in cycle mode must NOT expose the learning-phase pinyin hint,
	// even when the word is still in the intro phase (LearningNewWord=true).
	s := openTestDB(t)
	ctx := context.Background()
	id := seedWord(t, s, "你好", "nǐ hǎo", []string{"hello"})
	if err := s.AcknowledgeWord(ctx, int64(2), id); err != nil {
		t.Fatalf("AcknowledgeWord: %v", err)
	}
	// Word is now LearningNewWord=true, TotalCorrect=0.

	r := newRouter(s)
	rec := do(t, r, "GET", "/api/quiz/next?mode=cycle", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var card models.QuizCard
	decodeJSON(t, rec, &card)
	// The intro phase is governed by new_word_mode_0/1/2 (default step 0 is
	// transl_to_zh), not the cycle sequence, so total_attempts has no effect
	// here — bump it anyway to confirm that.
	p, err := s.GetSM2Progress(ctx, id)
	if err != nil || p == nil {
		t.Fatalf("GetSM2Progress: %v / %v", err, p)
	}
	p.TotalAttempts = 2
	p.DueDate = p.DueDate.Add(-time.Hour)
	if err := s.UpdateSM2Progress(ctx, *p); err != nil {
		t.Fatalf("UpdateSM2Progress: %v", err)
	}

	rec = do(t, r, "GET", "/api/quiz/next?mode=cycle", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body.String())
	}
	decodeJSON(t, rec, &card)
	if card.Mode != models.ModeTranslToZh {
		t.Fatalf("want %s, got %s", models.ModeTranslToZh, card.Mode)
	}
	if card.Pinyin != nil {
		t.Errorf("cycle transl_to_zh step must not include pinyin hint, got %q", *card.Pinyin)
	}
}

func TestQuizCycle_AdvanceOnSuccessOnly(t *testing.T) {
	// When cycle_advance_on_success_only=true, the cycle position is driven by
	// TotalCorrect rather than TotalAttempts. A word with TotalAttempts=3 but
	// TotalCorrect=1 should show position (1-1)%3=0, not (3-1)%3=2.
	s := openTestDB(t)
	ctx := context.Background()
	r := newRouter(s)

	// Enable the setting.
	patchPayload := map[string]interface{}{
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
	rec := do(t, r, http.MethodPatch, "/api/settings", patchPayload)
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH settings: want 200, got %d: %s", rec.Code, rec.Body.String())
	}

	id := seedWord(t, s, "你好", "nǐ hǎo", []string{"hello"})
	if err := s.AcknowledgeWord(ctx, int64(2), id); err != nil {
		t.Fatalf("AcknowledgeWord: %v", err)
	}

	// Graduate the word so cycle-position logic governs, then set
	// TotalAttempts=3, TotalCorrect=1: without the flag → position 2; with it → position 0.
	p, err := s.GetSM2Progress(ctx, id)
	if err != nil || p == nil {
		t.Fatalf("GetSM2Progress: %v / %v", err, p)
	}
	p.LearningNewWord = false
	p.TotalAttempts = 3
	p.TotalCorrect = 1
	p.DueDate = time.Now().UTC().Add(-time.Hour)
	if err := s.UpdateSM2Progress(ctx, *p); err != nil {
		t.Fatalf("UpdateSM2Progress: %v", err)
	}

	rec = do(t, r, "GET", "/api/quiz/next?mode=cycle", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var card models.QuizCard
	decodeJSON(t, rec, &card)
	// TotalCorrect=1 → (1-1)%3=0 → zh_pinyin_to_transl (step 0)
	if card.Mode != models.ModeZhPinyinToTransl {
		t.Errorf("advance_on_success_only: want %s (pos 0), got %s", models.ModeZhPinyinToTransl, card.Mode)
	}
}

func TestQuizCycle_AdvanceOnKnownOnly(t *testing.T) {
	// When cycle_advance_on_known_only=true, the cycle position is driven by
	// KnownCorrectCount rather than TotalAttempts or TotalCorrect. A word with
	// TotalAttempts=5, TotalCorrect=3, but KnownCorrectCount=1 should show
	// position (1-1)%3=0, not (5-1)%3=1 or (3-1)%3=2.
	s := openTestDB(t)
	ctx := context.Background()
	r := newRouter(s)

	patchPayload := map[string]interface{}{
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
	rec := do(t, r, http.MethodPatch, "/api/settings", patchPayload)
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH settings: want 200, got %d: %s", rec.Code, rec.Body.String())
	}

	id := seedWord(t, s, "你好", "nǐ hǎo", []string{"hello"})
	if err := s.AcknowledgeWord(ctx, int64(2), id); err != nil {
		t.Fatalf("AcknowledgeWord: %v", err)
	}

	p, err := s.GetSM2Progress(ctx, id)
	if err != nil || p == nil {
		t.Fatalf("GetSM2Progress: %v / %v", err, p)
	}
	p.LearningNewWord = false
	p.TotalAttempts = 5
	p.TotalCorrect = 3
	p.KnownCorrectCount = 1
	p.DueDate = time.Now().UTC().Add(-time.Hour)
	if err := s.UpdateSM2Progress(ctx, *p); err != nil {
		t.Fatalf("UpdateSM2Progress: %v", err)
	}

	rec = do(t, r, "GET", "/api/quiz/next?mode=cycle", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var card models.QuizCard
	decodeJSON(t, rec, &card)
	// KnownCorrectCount=1 → (1-1)%3=0 → zh_pinyin_to_transl (step 0)
	// TotalAttempts=5 would give (5-1)%3=1, TotalCorrect=3 would give (3-1)%3=2 — both wrong
	if card.Mode != models.ModeZhPinyinToTransl {
		t.Errorf("advance_on_known_only: want %s (pos 0), got %s", models.ModeZhPinyinToTransl, card.Mode)
	}
}

// TestQuizCycle_AdvanceOnKnownOnly_WrongAnswerPinsMode is a regression test
// for issue #400: a wrong answer under cycle_advance_on_known_only left
// KnownCorrectCount (the cycle-position counter) unchanged, but the word's
// accuracy-tier bucket can still shift (accuracy drops across a tier
// boundary). SelectCycleMode re-filters the configured cycle sequence down
// to the modes eligible for the *current* bucket on every call, so the same
// numeric position landed on a different mode once the bucket moved — the
// user saw a different quiz format right after answering wrong, even though
// nothing should have "advanced". The fix pins the exact mode that was shown
// until the encounter is actually resolved by a correct answer.
func TestQuizCycle_AdvanceOnKnownOnly_WrongAnswerPinsMode(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	r := newRouter(s)

	patchPayload := map[string]interface{}{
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
		// Restrict zh_pinyin_to_transl to the "70-84" (Practicing) bucket only,
		// so a wrong answer that drops the word to "50-69" (Learning) makes it
		// ineligible and shifts the filtered pool's first eligible step.
		"random_mode_range_zh_pinyin_to_transl": "70-84,70-84",
	}
	rec := do(t, r, http.MethodPatch, "/api/settings", patchPayload)
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH settings: want 200, got %d: %s", rec.Code, rec.Body.String())
	}

	id := seedWord(t, s, "你好", "nǐ hǎo", []string{"hello"})
	if err := s.AcknowledgeWord(ctx, int64(2), id); err != nil {
		t.Fatalf("AcknowledgeWord: %v", err)
	}

	// Graduated word sitting right at the Practicing (70-84) / Learning (50-69)
	// boundary: TotalAttempts=10, TotalCorrect=7 -> acc=0.70 -> Practicing.
	// KnownCorrectCount=1 -> pos (1-1)%N=0.
	p, err := s.GetSM2Progress(ctx, id)
	if err != nil || p == nil {
		t.Fatalf("GetSM2Progress: %v / %v", err, p)
	}
	p.LearningNewWord = false
	p.TotalAttempts = 10
	p.TotalCorrect = 7
	p.KnownCorrectCount = 1
	p.Easiness = 2.5
	p.DueDate = time.Now().UTC().Add(-time.Hour)
	if err := s.UpdateSM2Progress(ctx, *p); err != nil {
		t.Fatalf("UpdateSM2Progress: %v", err)
	}

	rec = do(t, r, "GET", "/api/quiz/next?mode=cycle", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("first Next: want 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var card models.QuizCard
	decodeJSON(t, rec, &card)
	if card.Mode != models.ModeZhPinyinToTransl {
		t.Fatalf("first Next: want %s, got %s", models.ModeZhPinyinToTransl, card.Mode)
	}

	// Answer wrong. Accuracy drops below the Practicing threshold, so the
	// word's bucket shifts from "70-84" to "50-69" — but KnownCorrectCount
	// (the advance-on-known-only counter) does not change.
	rec = do(t, r, "POST", "/api/quiz/answer", map[string]any{
		"word_id": id, "mode": card.Mode, "answer": "wrong",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("answer: want 200, got %d: %s", rec.Code, rec.Body.String())
	}

	// Due again immediately.
	p, err = s.GetSM2Progress(ctx, id)
	if err != nil || p == nil {
		t.Fatalf("GetSM2Progress: %v / %v", err, p)
	}
	p.DueDate = time.Now().UTC().Add(-time.Hour)
	if err := s.UpdateSM2Progress(ctx, *p); err != nil {
		t.Fatalf("UpdateSM2Progress: %v", err)
	}

	rec = do(t, r, "GET", "/api/quiz/next?mode=cycle", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("second Next: want 200, got %d: %s", rec.Code, rec.Body.String())
	}
	decodeJSON(t, rec, &card)
	if card.Mode != models.ModeZhPinyinToTransl {
		t.Errorf("after wrong answer: want pinned mode %s, got %s (cycle position should not re-derive from the shifted bucket)", models.ModeZhPinyinToTransl, card.Mode)
	}
}

// TestQuizCycle_AdvanceOnKnownOnly_ViaGetNextCard is a regression test for a
// bug where GetNextCard's SQL (both the main and unseen-word queries in
// db/words.go, plus GetNextDrillCard in db/drill.go) never selected the
// known_correct_count column, so /api/quiz/next always saw KnownCorrectCount
// as its Go zero value (0) — even though Answer() was persisting the real
// count correctly. The cycle position was effectively stuck at (0-1)%N=0
// forever, since GetSM2Progress (used elsewhere, e.g. by Answer) did select
// the column and so masked the bug in tests that set KnownCorrectCount
// directly via UpdateSM2Progress instead of going through /api/quiz/next.
// This test drives the real Next()->Answer()->Next() flow to catch that.
func TestQuizCycle_AdvanceOnKnownOnly_ViaGetNextCard(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	r := newRouter(s)

	patchPayload := map[string]interface{}{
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
	rec := do(t, r, http.MethodPatch, "/api/settings", patchPayload)
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH settings: want 200, got %d: %s", rec.Code, rec.Body.String())
	}

	id := seedWord(t, s, "你好", "nǐ hǎo", []string{"hello"})
	if err := s.AcknowledgeWord(ctx, int64(2), id); err != nil {
		t.Fatalf("AcknowledgeWord: %v", err)
	}

	// Answer correctly on the first try three times in a row (pulling the due
	// date back before each Next() call so the word is immediately due again),
	// which should push the word through learning-phase graduation. The first
	// 3 iterations are still in the intro phase, so mode follows
	// new_word_mode_0/1/2 (step 0 and step 1 both default to transl_to_zh,
	// step 2 to zh_to_transl); only the 4th iteration is graduated and
	// exercises the known_correct_count-driven cycle position this test
	// guards against (KnownCorrectCount=3 after 3 first-try-correct answers →
	// position (3-1)%3=2 → zh_to_transl).
	wantModes := []string{models.ModeTranslToZh, models.ModeTranslToZh, models.ModeZhToTransl, models.ModeZhToTransl}
	for i, want := range wantModes {
		p, err := s.GetSM2Progress(ctx, id)
		if err != nil || p == nil {
			t.Fatalf("iter %d: GetSM2Progress: %v / %v", i, err, p)
		}
		p.DueDate = time.Now().UTC().Add(-time.Hour)
		if err := s.UpdateSM2Progress(ctx, *p); err != nil {
			t.Fatalf("iter %d: UpdateSM2Progress: %v", i, err)
		}

		rec := do(t, r, "GET", "/api/quiz/next?mode=cycle", nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("iter %d: want 200, got %d: %s", i, rec.Code, rec.Body.String())
		}
		var card models.QuizCard
		decodeJSON(t, rec, &card)
		if card.Mode != want {
			t.Errorf("iter %d: want mode %s, got %s", i, want, card.Mode)
		}

		answer := "hello"
		if card.Mode == models.ModeTranslToZh {
			answer = "你好"
		}
		rec = do(t, r, "POST", "/api/quiz/answer", map[string]any{
			"word_id": id, "mode": card.Mode, "answer": answer,
		})
		if rec.Code != http.StatusOK {
			t.Fatalf("iter %d: answer want 200, got %d: %s", i, rec.Code, rec.Body.String())
		}
	}
}

func TestSkip_RejectsNewWordWhenHidden(t *testing.T) {
	s := openTestDB(t)
	wordID := seedWord(t, s, "你好", "nǐ hǎo", []string{"hello"})
	ctx := context.Background()

	// Mark word as new (learning_new_word=1, first_seen_date=today)
	if err := s.AcknowledgeWord(ctx, 2, wordID); err != nil {
		t.Fatalf("acknowledge: %v", err)
	}

	r := newRouter(s)

	// First disable skip via settings
	type patchPayload struct {
		PrimaryLang         string `json:"primary_lang"`
		SecondaryLang       string `json:"secondary_lang"`
		ProgNew             string `json:"prog_new"`
		ProgTierStruggling  string `json:"prog_tier_struggling"`
		ProgTierLearning    string `json:"prog_tier_learning"`
		ProgTierPracticing  string `json:"prog_tier_practicing"`
		ProgTierMastered    string `json:"prog_tier_mastered"`
		NewWordMode0        string `json:"new_word_mode_0"`
		NewWordMode1        string `json:"new_word_mode_1"`
		NewWordMode2        string `json:"new_word_mode_2"`
		SkipNewWordsVisible bool   `json:"skip_new_words_visible"`
		MaxNewWordsPerDay   int    `json:"max_new_words_per_day"`
	}
	rec := do(t, r, http.MethodPatch, "/api/settings", patchPayload{
		PrimaryLang:         "en",
		SecondaryLang:       "de",
		ProgNew:             "zh_to_transl",
		ProgTierStruggling:  "transl_to_zh",
		ProgTierLearning:    "zh_pinyin_to_transl",
		ProgTierPracticing:  "zh_to_transl",
		ProgTierMastered:    "random",
		NewWordMode0:        "transl_to_zh",
		NewWordMode1:        "zh_pinyin_to_transl",
		NewWordMode2:        "zh_to_transl",
		SkipNewWordsVisible: false,
		MaxNewWordsPerDay:   5,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("patch settings: want 200, got %d: %s", rec.Code, rec.Body)
	}

	// Attempt to skip the new word — should be rejected
	rec = do(t, r, http.MethodPost, "/api/quiz/skip", map[string]any{
		"word_id": wordID,
		"days":    7,
	})
	if rec.Code != http.StatusBadRequest {
		t.Errorf("want 400 when skipping new word with skip hidden, got %d: %s", rec.Code, rec.Body)
	}
}

// TestQuizAnswer_EllipsisEquivalence covers issue #343: a zh word stored
// with ideographic ellipses ("……") must be accepted when the user types an
// equivalent ellipsis form ("..." or "。。。") while answering a training
// card, in both directions (typing the zh word, and typing its
// translation containing an ellipsis).
func TestQuizAnswer_EllipsisEquivalence(t *testing.T) {
	s := openTestDB(t)
	r := newRouter(s)
	id := seedWord(t, s, "虽然……但是……", "suīrán... dànshì...", []string{"although... but..."})

	for _, tc := range []struct {
		name   string
		mode   string
		answer string
	}{
		{"zh word, ASCII dots", "transl_to_zh", "虽然...但是..."},
		{"zh word, fullwidth periods", "transl_to_zh", "虽然。。。但是。。。"},
		{"zh word, exact stored form", "transl_to_zh", "虽然……但是……"},
		{"translation, ideographic ellipsis", "zh_to_transl", "although…but…"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := do(t, r, "POST", "/api/quiz/answer", map[string]any{
				"word_id": id, "mode": tc.mode, "answer": tc.answer,
			})
			if rec.Code != http.StatusOK {
				t.Fatalf("answer: want 200, got %d: %s", rec.Code, rec.Body.String())
			}
			var resp struct {
				Correct bool `json:"correct"`
			}
			decodeJSON(t, rec, &resp)
			if !resp.Correct {
				t.Errorf("answer %q (mode %s) should be accepted as correct", tc.answer, tc.mode)
			}
		})
	}
}

// Issue #651: a word that is also a component of the user accepts the
// component definitions as answers. Without the component, it does not.
func TestQuizAnswer_AcceptsComponentDefinitionOfSameCharacter(t *testing.T) {
	s := openTestDB(t)
	r := newRouter(s)
	ctx := context.Background()
	id := seedWord(t, s, "更", "gèng", []string{"more"})
	if err := s.SeedHanziDecompositionForTest(ctx, "更", "even more; to experience"); err != nil {
		t.Fatalf("seed hanzi: %v", err)
	}

	answer := func() bool {
		rec := do(t, r, "POST", "/api/quiz/answer", map[string]any{
			"word_id": id, "mode": "zh_to_transl", "answer": "to experience",
		})
		if rec.Code != http.StatusOK {
			t.Fatalf("answer: want 200, got %d: %s", rec.Code, rec.Body.String())
		}
		var resp models.AnswerResponse
		decodeJSON(t, rec, &resp)
		return resp.Correct
	}

	if answer() {
		t.Error("without a component, the hanzi definition must not be accepted")
	}
	s.InsertComponentProgressForTest(ctx, int64(2), "更", time.Now())
	if !answer() {
		t.Error("with the component, the component definition should be accepted")
	}
}

// Issue #651: the result shows the component definitions of the same
// character when they add a meaning the word does not have.
func TestQuizAnswer_ReturnsComponentDefinitionsThatDiffer(t *testing.T) {
	s := openTestDB(t)
	r := newRouter(s)
	ctx := context.Background()
	gengID := seedWord(t, s, "更", "gèng", []string{"more"})
	kouID := seedWord(t, s, "口", "kǒu", []string{"mouth"})
	for char, def := range map[string]string{"更": "more; to experience", "口": "mouth"} {
		if err := s.SeedHanziDecompositionForTest(ctx, char, def); err != nil {
			t.Fatalf("seed hanzi: %v", err)
		}
		s.InsertComponentProgressForTest(ctx, int64(2), char, time.Now())
	}

	for _, tc := range []struct {
		name string
		id   int64
		want string
	}{
		{"adds a meaning", gengID, "more; to experience"},
		{"same meanings", kouID, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := do(t, r, "POST", "/api/quiz/answer", map[string]any{
				"word_id": tc.id, "mode": "transl_to_zh", "answer": "x",
			})
			if rec.Code != http.StatusOK {
				t.Fatalf("answer: want 200, got %d: %s", rec.Code, rec.Body.String())
			}
			var resp models.AnswerResponse
			decodeJSON(t, rec, &resp)
			if got := resp.ComponentDefinitions["en"]; got != tc.want {
				t.Errorf("component_definitions[en] = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestQuizAnswer_ReturnsCheckedAnswer: the result screen shows the answer the
// server checked, not the answer field, which can change while the request
// runs.
func TestQuizAnswer_ReturnsCheckedAnswer(t *testing.T) {
	s := openTestDB(t)
	r := newRouter(s)
	id := seedWord(t, s, "橙子", "chéngzi", []string{"orange"})

	for _, tc := range []struct{ answer, want string }{
		{" lemon ", "lemon"},
		{"orange", "orange"},
	} {
		rec := do(t, r, "POST", "/api/quiz/answer", map[string]any{
			"word_id": id, "mode": "zh_to_transl", "answer": tc.answer,
		})
		if rec.Code != http.StatusOK {
			t.Fatalf("answer: want 200, got %d: %s", rec.Code, rec.Body.String())
		}
		var resp models.AnswerResponse
		decodeJSON(t, rec, &resp)
		if resp.YourAnswer != tc.want {
			t.Errorf("answer %q: your_answer = %q, want %q", tc.answer, resp.YourAnswer, tc.want)
		}
	}
}

// TestQuizAnswer_ReportsReviewFlag: the result screen shows whether the word
// is flagged for review (issue #585).
func TestQuizAnswer_ReportsReviewFlag(t *testing.T) {
	s := openTestDB(t)
	r := newRouter(s)
	id := seedWord(t, s, "你好", "nǐ hǎo", []string{"hello"})

	answer := func() bool {
		rec := do(t, r, "POST", "/api/quiz/answer", map[string]any{
			"word_id": id, "mode": "zh_to_transl", "answer": "hello",
		})
		if rec.Code != http.StatusOK {
			t.Fatalf("answer: want 200, got %d: %s", rec.Code, rec.Body.String())
		}
		var resp struct {
			NeedsReview bool `json:"needs_review"`
		}
		decodeJSON(t, rec, &resp)
		return resp.NeedsReview
	}

	if answer() {
		t.Error("want needs_review = false for a word that is not flagged")
	}
	if err := s.MarkWordForReview(context.Background(), int64(2), id); err != nil {
		t.Fatal(err)
	}
	if !answer() {
		t.Error("want needs_review = true for a flagged word")
	}
}

// TestQuizAnswer_TranslationRanking_CapsResultTranslations is a regression
// test for issue #431/#432/#433: the answer-result screen used to show
// every linked translation unconditionally, ignoring max_translations_shown
// entirely. It must now respect the same cap as the question screen, with
// the rest collapsed into TranslationsExtra. Answer checking itself must
// still accept any of the un-shown translations as correct.
func TestQuizAnswer_TranslationRanking_CapsResultTranslations(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	r := newRouter(s)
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

	// Answer with a translation beyond the cap — it must still be accepted.
	rec := do(t, r, "POST", "/api/quiz/answer", map[string]any{
		"word_id": id, "mode": "zh_to_transl", "answer": "dozen",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("answer: want 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var resp models.AnswerResponse
	decodeJSON(t, rec, &resp)
	if !resp.Correct {
		t.Errorf("a capped-out translation should still be accepted as correct")
	}
	texts := resp.Translations["en"]
	if len(texts) != 4 {
		t.Errorf("want exactly 4 translations shown (the configured cap), got %d: %v", len(texts), texts)
	}
	extra := resp.TranslationsExtra["en"]
	if len(extra) != 2 {
		t.Errorf("want the remaining 2 translations collapsed into extra, got %d: %v", len(extra), extra)
	}
}

func TestFlagDifficult_FlagsServesAndClearsOnCorrect(t *testing.T) {
	s := openTestDB(t)
	r := newRouter(s)
	id1 := seedWord(t, s, "山", "shān", []string{"mountain"})
	id2 := seedWord(t, s, "河", "hé", []string{"river"})
	makeDifficultWord(t, s, r, id1, 1, 10, 1.3) // ~10% accuracy
	makeDifficultWord(t, s, r, id2, 2, 10, 1.4) // ~20% accuracy

	// Flag the difficult words.
	rec := do(t, r, "POST", "/api/quiz/difficult", map[string]any{"count": 10})
	if rec.Code != http.StatusOK {
		t.Fatalf("flag difficult: want 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var flagResp struct {
		Flagged int `json:"flagged"`
	}
	decodeJSON(t, rec, &flagResp)
	if flagResp.Flagged != 2 {
		t.Fatalf("expected 2 flagged, got %d", flagResp.Flagged)
	}

	// The drill serves a flagged word despite it being due tomorrow.
	rec = do(t, r, "GET", "/api/quiz/next?difficult=true&mode=zh_to_transl&langs=en", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("difficult next: want 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var card models.QuizCard
	decodeJSON(t, rec, &card)
	if card.WordID != id1 && card.WordID != id2 {
		t.Fatalf("expected a flagged word, got word_id=%d", card.WordID)
	}

	// stats reports the remaining drill pool.
	rec = do(t, r, "GET", "/api/quiz/stats", nil)
	var stats map[string]int
	decodeJSON(t, rec, &stats)
	if stats["difficult_remaining"] != 2 {
		t.Fatalf("expected difficult_remaining=2, got %d", stats["difficult_remaining"])
	}

	// Answering the served word correctly clears its flag.
	rec = do(t, r, "POST", "/api/quiz/answer", map[string]any{
		"word_id": card.WordID, "mode": "zh_to_transl", "answer": map[int64]string{id1: "mountain", id2: "river"}[card.WordID],
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("answer: want 200, got %d: %s", rec.Code, rec.Body.String())
	}
	rec = do(t, r, "GET", "/api/quiz/stats", nil)
	decodeJSON(t, rec, &stats)
	if stats["difficult_remaining"] != 1 {
		t.Fatalf("expected difficult_remaining=1 after a correct answer, got %d", stats["difficult_remaining"])
	}
}

func TestFlagDifficult_InvalidCount(t *testing.T) {
	s := openTestDB(t)
	r := newRouter(s)
	rec := do(t, r, "POST", "/api/quiz/difficult", map[string]any{"count": 0})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for count=0, got %d", rec.Code)
	}
}

func TestClearDifficult_EmptiesPoolAndDrillReturns404(t *testing.T) {
	s := openTestDB(t)
	r := newRouter(s)
	id := seedWord(t, s, "山", "shān", []string{"mountain"})
	makeDifficultWord(t, s, r, id, 1, 10, 1.3)

	do(t, r, "POST", "/api/quiz/difficult", map[string]any{"count": 5})
	rec := do(t, r, "POST", "/api/quiz/difficult/clear", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("clear difficult: want 200, got %d", rec.Code)
	}
	rec = do(t, r, "GET", "/api/quiz/stats", nil)
	var stats map[string]int
	decodeJSON(t, rec, &stats)
	if stats["difficult_remaining"] != 0 {
		t.Fatalf("expected difficult_remaining=0 after clear, got %d", stats["difficult_remaining"])
	}
	// No flagged words → the drill reports no words available.
	rec = do(t, r, "GET", "/api/quiz/next?difficult=true", nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for empty drill, got %d: %s", rec.Code, rec.Body.String())
	}
}

// TestQuizAnswer_SentenceCard_IncludesZhText is a regression test for issue
// #446: the result screen's auto-play audio needs zh_text to know which
// clip to play. word_id in a sentence-blank AnswerRequest is always the
// blanked zh word's own ID (see NextSentenceBlankCard), so the Answer
// handler's existing GetWordByID(word_id) lookup already resolves it —
// this locks that in.
func TestQuizAnswer_SentenceCard_IncludesZhText(t *testing.T) {
	s := openTestDB(t)
	seedSentenceScenario(t, s, 2)
	enableSentenceBlank(t, s, 2, true, 100)
	r := newRouter(s)

	rec := do(t, r, "GET", "/api/quiz/next?langs=en", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("next: want 200, got %d: %s", rec.Code, rec.Body)
	}
	var card models.QuizCard
	decodeJSON(t, rec, &card)
	if card.CardType != "sentence" {
		t.Fatalf("want card_type=sentence, got %q (body: %s)", card.CardType, rec.Body)
	}

	rec = do(t, r, "POST", "/api/quiz/answer", map[string]any{
		"word_id": card.WordID, "mode": card.Mode, "answer": "wrong-on-purpose",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("answer: want 200, got %d: %s", rec.Code, rec.Body)
	}
	var resp models.AnswerResponse
	decodeJSON(t, rec, &resp)
	if resp.ZhText == "" {
		t.Error("sentence card answer response must include zh_text so the result screen can auto-play the right audio")
	}
}

// TestQuizNext_SentenceCard_CycleWrongAnswerKeepsDirection is a regression
// test for issue #626: sentence cards picked their direction with the
// Progressive mode rules only, so under Cycle mode with "advance only on
// success" a wrong answer on a "type Chinese" sentence card came back as a
// "type the translation" card. The sentence card must use the Cycle step and
// the pinned mode, like a word card.
func TestQuizNext_SentenceCard_CycleWrongAnswerKeepsDirection(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	r := newRouter(s)

	rec := do(t, r, http.MethodPatch, "/api/settings", map[string]interface{}{
		"primary_lang":                  "en",
		"secondary_lang":                "",
		"prog_new":                      "zh_to_transl",
		"prog_tier_struggling":          "zh_to_transl",
		"prog_tier_learning":            "zh_to_transl",
		"prog_tier_practicing":          "zh_to_transl",
		"prog_tier_mastered":            "zh_to_transl",
		"new_word_mode_0":               "transl_to_zh",
		"new_word_mode_1":               "transl_to_zh",
		"new_word_mode_2":               "zh_to_transl",
		"cycle_sequence":                "transl_to_zh,zh_to_transl",
		"cycle_advance_on_success_only": true,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH settings: want 200, got %d: %s", rec.Code, rec.Body.String())
	}
	wo, mai, niunai := seedSentenceScenario(t, s, 2)
	enableSentenceBlank(t, s, 2, true, 100)

	setProgress := func(id int64, correct, attempts int, due time.Time) {
		t.Helper()
		p, err := s.GetSM2Progress(ctx, id)
		if err != nil || p == nil {
			t.Fatalf("GetSM2Progress %d: %v / %v", id, err, p)
		}
		p.LearningNewWord = false
		p.TotalCorrect = correct
		p.TotalAttempts = attempts
		p.DueDate = due
		if err := s.UpdateSM2Progress(ctx, *p); err != nil {
			t.Fatalf("UpdateSM2Progress %d: %v", id, err)
		}
	}
	now := time.Now().UTC()
	setProgress(wo, 5, 5, now.Add(24*time.Hour))
	setProgress(niunai, 5, 5, now.Add(24*time.Hour))
	// TotalCorrect=1 → cycle step 0 → transl_to_zh.
	setProgress(mai, 1, 1, now.Add(-time.Hour))

	for i := 0; i < 2; i++ {
		rec = do(t, r, "GET", "/api/quiz/next?mode=cycle&langs=en", nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("next %d: want 200, got %d: %s", i, rec.Code, rec.Body)
		}
		var card models.QuizCard
		decodeJSON(t, rec, &card)
		if card.CardType != "sentence" || card.WordID != mai {
			t.Fatalf("next %d: want a sentence card for 买, got %+v", i, card)
		}
		if card.Mode != models.ModeTranslToZh || card.AnswerLang != "zh" {
			t.Fatalf("next %d: want the Chinese blank (transl_to_zh), got mode %q answer_lang %q", i, card.Mode, card.AnswerLang)
		}

		rec = do(t, r, "POST", "/api/quiz/answer", map[string]any{
			"word_id": card.WordID, "mode": card.Mode, "answer": "wrong-on-purpose",
		})
		if rec.Code != http.StatusOK {
			t.Fatalf("answer %d: want 200, got %d: %s", i, rec.Code, rec.Body)
		}
		// The next encounter: 买 is due again.
		p, err := s.GetSM2Progress(ctx, mai)
		if err != nil || p == nil {
			t.Fatalf("GetSM2Progress: %v / %v", err, p)
		}
		p.DueDate = now.Add(-time.Hour)
		if err := s.UpdateSM2Progress(ctx, *p); err != nil {
			t.Fatalf("UpdateSM2Progress: %v", err)
		}
	}
}

// TestQuizNext_TranslToZh_PromptSkipsExampleSentence covers issue #475: a
// dictionary example sentence ("Bsp.: …") or a CL:/ZEW: annotation must never
// become the transl_to_zh prompt, even when it is the first translation.
func TestQuizNext_TranslToZh_PromptSkipsExampleSentence(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	r := newRouter(s)

	id := seedWord(t, s, "客人", "kèrén", []string{"Bsp.: 新来的客人 -- newly arrived guest", "CL:位[wei4]", "guest"})
	if err := s.AcknowledgeWord(ctx, int64(2), id); err != nil {
		t.Fatalf("AcknowledgeWord: %v", err)
	}

	rec := do(t, r, "GET", "/api/quiz/next?mode=transl_to_zh&langs=en", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var card models.QuizCard
	decodeJSON(t, rec, &card)
	if card.Mode != models.ModeTranslToZh {
		t.Fatalf("want mode %s, got %s", models.ModeTranslToZh, card.Mode)
	}
	if card.Prompt != "guest" {
		t.Errorf("want prompt %q, got %q", "guest", card.Prompt)
	}
}

// TestQuizNext_TranslToZh_OnlyNoiseTranslations_FallsBackToZhToTransl covers
// issue #475: with no real translation to prompt with, the card falls back to
// zh_to_transl (like a word with no translations in the selected languages).
func TestQuizNext_TranslToZh_OnlyNoiseTranslations_FallsBackToZhToTransl(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	r := newRouter(s)

	id := seedWord(t, s, "客人", "kèrén", []string{"Bsp.: 新来的客人 -- newly arrived guest"})
	if err := s.AcknowledgeWord(ctx, int64(2), id); err != nil {
		t.Fatalf("AcknowledgeWord: %v", err)
	}

	rec := do(t, r, "GET", "/api/quiz/next?mode=transl_to_zh&langs=en", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var card models.QuizCard
	decodeJSON(t, rec, &card)
	if card.Mode != models.ModeZhToTransl {
		t.Errorf("want mode %s, got %s", models.ModeZhToTransl, card.Mode)
	}
	if card.Prompt != "客人" {
		t.Errorf("want prompt %q, got %q", "客人", card.Prompt)
	}
}

// TestQuizNext_TranslToZh_PromptHasNoHanzi covers issue #679: a gloss that
// contains Chinese characters ("warum (siehe 为什么)") can show the answer, so
// the prompt is a gloss without them, or with the hanzi parts removed.
func TestQuizNext_TranslToZh_PromptHasNoHanzi(t *testing.T) {
	cases := []struct {
		name         string
		translations []string
		want         string
	}{
		{"prefers a gloss without hanzi", []string{"warum (siehe 为什么)", "how come, 怎么", "why"}, "why"},
		{"removes a part in parentheses", []string{"warum (siehe 为什么)"}, "warum"},
		{"removes hanzi with traditional form and pinyin", []string{"see 為什麼|为什么[wei4 shen2 me5]"}, "see"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := openTestDB(t)
			ctx := context.Background()
			r := newRouter(s)

			id := seedWord(t, s, "为什么", "wèishénme", tc.translations)
			if err := s.AcknowledgeWord(ctx, int64(2), id); err != nil {
				t.Fatalf("AcknowledgeWord: %v", err)
			}

			rec := do(t, r, "GET", "/api/quiz/next?mode=transl_to_zh&langs=en", nil)
			if rec.Code != http.StatusOK {
				t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body.String())
			}
			var card models.QuizCard
			decodeJSON(t, rec, &card)
			if card.Mode != models.ModeTranslToZh {
				t.Fatalf("want mode %s, got %s", models.ModeTranslToZh, card.Mode)
			}
			if card.Prompt != tc.want {
				t.Errorf("want prompt %q, got %q", tc.want, card.Prompt)
			}
		})
	}
}

// TestQuizNext_TranslToZh_OnlyHanziTranslation_FallsBackToZhToTransl covers
// issue #679: a gloss that is only hanzi is no prompt.
func TestQuizNext_TranslToZh_OnlyHanziTranslation_FallsBackToZhToTransl(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	r := newRouter(s)

	id := seedWord(t, s, "为什么", "wèishénme", []string{"为什么"})
	if err := s.AcknowledgeWord(ctx, int64(2), id); err != nil {
		t.Fatalf("AcknowledgeWord: %v", err)
	}

	rec := do(t, r, "GET", "/api/quiz/next?mode=transl_to_zh&langs=en", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var card models.QuizCard
	decodeJSON(t, rec, &card)
	if card.Mode != models.ModeZhToTransl {
		t.Errorf("want mode %s, got %s", models.ModeZhToTransl, card.Mode)
	}
}

// TestQuizNext_TranslToZh_HidesPinyinTranslation covers issues #464/#481: a
// translation that is only the word's pinyin ("Nan (Eig, Fam)" for 南 nán)
// is neither the prompt nor a hint when a real translation exists.
func TestQuizNext_TranslToZh_HidesPinyinTranslation(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	r := newRouter(s)

	id := seedWord(t, s, "南", "nán", []string{"Nan (Eig, Fam)", "south"})
	if err := s.AcknowledgeWord(ctx, int64(2), id); err != nil {
		t.Fatalf("AcknowledgeWord: %v", err)
	}

	for i := 0; i < 5; i++ {
		rec := do(t, r, "GET", "/api/quiz/next?mode=transl_to_zh&langs=en", nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body.String())
		}
		var card models.QuizCard
		decodeJSON(t, rec, &card)
		if card.Prompt != "south" {
			t.Errorf("want prompt %q, got %q", "south", card.Prompt)
		}
		if got := card.Translations["en"]; len(got) != 1 || got[0] != "south" {
			t.Errorf("want translations [south], got %v", got)
		}
	}
}

// TestQuizNext_KeepsPinyinTranslationWhenOnlyOne covers issue #464: a
// pinyin-equal translation stays when it is the only one in that language.
func TestQuizNext_KeepsPinyinTranslationWhenOnlyOne(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	r := newRouter(s)

	id := seedWord(t, s, "南", "nán", []string{"Nan (Eig, Fam)"})
	if err := s.AcknowledgeWord(ctx, int64(2), id); err != nil {
		t.Fatalf("AcknowledgeWord: %v", err)
	}

	rec := do(t, r, "GET", "/api/quiz/next?mode=zh_to_transl&langs=en", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var card models.QuizCard
	decodeJSON(t, rec, &card)
	if got := card.Translations["en"]; len(got) != 1 || got[0] != "Nan (Eig, Fam)" {
		t.Errorf("want translations [Nan (Eig, Fam)], got %v", got)
	}
}

// TestQuizAnswer_ResultHidesPinyinTranslation covers issue #464: the result
// screen also drops a translation that is only the word's pinyin.
func TestQuizAnswer_ResultHidesPinyinTranslation(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	r := newRouter(s)

	id := seedWord(t, s, "南", "nán", []string{"Nan (Eig, Fam)", "south"})
	if err := s.AcknowledgeWord(ctx, int64(2), id); err != nil {
		t.Fatalf("AcknowledgeWord: %v", err)
	}

	rec := do(t, r, "POST", "/api/quiz/answer", map[string]any{
		"word_id": id, "mode": models.ModeZhToTransl, "answer": "south", "langs": []string{"en"},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("answer: want 200, got %d: %s", rec.Code, rec.Body)
	}
	var resp models.AnswerResponse
	decodeJSON(t, rec, &resp)
	if got := resp.Translations["en"]; len(got) != 1 || got[0] != "south" {
		t.Errorf("want result translations [south], got %v", got)
	}
}

// TestQuizNext_IncludesTier covers the redesigned question card, which shows
// the word's current tier chip before the answer.
func TestQuizNext_IncludesTier(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	r := newRouter(s)

	id := seedWord(t, s, "朋友", "péngyou", []string{"friend"})
	if err := s.AcknowledgeWord(ctx, int64(2), id); err != nil {
		t.Fatalf("AcknowledgeWord: %v", err)
	}

	rec := do(t, r, "GET", "/api/quiz/next?mode=zh_to_transl&langs=en", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var card models.QuizCard
	decodeJSON(t, rec, &card)
	if card.Tier != "New" {
		t.Errorf("want tier %q, got %q", "New", card.Tier)
	}
}

// Issue #537: list today's wrong words and make them due again.
func TestWrongToday_ListAndRetrain(t *testing.T) {
	s := openTestDB(t)
	r := newRouter(s)
	ctx := context.Background()
	wrong := seedWord(t, s, "水", "shuǐ", []string{"water"})
	right := seedWord(t, s, "山", "shān", []string{"mountain"})

	for _, a := range []struct {
		id     int64
		answer string
	}{{wrong, "fire"}, {right, "mountain"}} {
		rec := do(t, r, "POST", "/api/quiz/answer", map[string]any{"word_id": a.id, "mode": "zh_to_transl", "answer": a.answer, "langs": []string{"en"}})
		if rec.Code != http.StatusOK {
			t.Fatalf("answer: want 200, got %d: %s", rec.Code, rec.Body)
		}
	}

	rec := do(t, r, "GET", "/api/quiz/wrong-today?langs=en", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("wrong-today: want 200, got %d: %s", rec.Code, rec.Body)
	}
	var list struct {
		Words []models.WrongTodayWord `json:"words"`
	}
	decodeJSON(t, rec, &list)
	if len(list.Words) != 1 || list.Words[0].WordID != wrong || list.Words[0].ZhText != "水" {
		t.Fatalf("wrong-today: want only 水, got %+v", list.Words)
	}
	if got := list.Words[0].Translations["en"]; len(got) != 1 || got[0] != "water" {
		t.Errorf("wrong-today translations: want en=[water], got %v", list.Words[0].Translations)
	}

	p, _ := s.GetSM2Progress(ctx, wrong)
	p.DueDate = time.Now().UTC().Add(48 * time.Hour)
	if err := s.UpdateSM2Progress(ctx, *p); err != nil {
		t.Fatal(err)
	}
	rec = do(t, r, "POST", "/api/quiz/wrong-today/retrain", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("retrain: want 200, got %d: %s", rec.Code, rec.Body)
	}
	var retrain struct {
		Count int `json:"count"`
	}
	decodeJSON(t, rec, &retrain)
	if retrain.Count != 1 {
		t.Errorf("retrain: want count 1, got %d", retrain.Count)
	}
	p, _ = s.GetSM2Progress(ctx, wrong)
	if p.DueDate.After(time.Now().Add(time.Minute)) {
		t.Errorf("retrain: want 水 due now, got %v", p.DueDate)
	}
}

func TestWrongToday_EmptyList(t *testing.T) {
	r := newRouter(openTestDB(t))
	rec := do(t, r, "GET", "/api/quiz/wrong-today", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body)
	}
	if body := strings.TrimSpace(rec.Body.String()); body != `{"words":[]}` {
		t.Errorf("want empty words list, got %s", body)
	}
}
