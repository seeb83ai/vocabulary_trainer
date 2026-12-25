package handlers_test

import (
	"context"
	"fmt"
	"net/http"
	"testing"
	"vocabulary_trainer/db"
	"vocabulary_trainer/models"
)

// seedTraditionalDict stores dictionary entries with a traditional form that
// differs from the simplified text.
func seedTraditionalDict(t *testing.T, s *db.Store) {
	t.Helper()
	if _, err := s.ImportDictionaryEntries(context.Background(), "en", []models.DictionaryEntry{
		{Traditional: "說話", Simplified: "说话", Pinyin: "shuō huà", Definition: "to speak"},
		{Traditional: "書", Simplified: "书", Pinyin: "shū", Definition: "book"},
		{Traditional: "鞋", Simplified: "鞋", Pinyin: "xié", Definition: "shoe"},
	}, false); err != nil {
		t.Fatal(err)
	}
}

func setShowTraditional(t *testing.T, s *db.Store, on bool) {
	t.Helper()
	ctx := context.Background()
	st, err := s.GetUserSettings(ctx, 2)
	if err != nil {
		t.Fatal(err)
	}
	st.ShowTraditional = on
	if err := s.UpdateUserSettings(ctx, 2, *st); err != nil {
		t.Fatal(err)
	}
}

func TestSettings_ShowTraditional(t *testing.T) {
	s := openTestDB(t)
	r := newRouter(s)

	var st map[string]any
	decodeJSON(t, do(t, r, "GET", "/api/settings", nil), &st)
	if st["show_traditional"] != false {
		t.Errorf("show_traditional: want false by default, got %v", st["show_traditional"])
	}
	if st["traditional_available"] != false {
		t.Errorf("traditional_available: want false without dictionary data, got %v", st["traditional_available"])
	}

	seedTraditionalDict(t, s)
	body := baseSettingsPatch()
	body["show_traditional"] = true
	if rec := do(t, r, "PATCH", "/api/settings", body); rec.Code != http.StatusOK {
		t.Fatalf("patch status %d: %s", rec.Code, rec.Body.String())
	}
	decodeJSON(t, do(t, r, "GET", "/api/settings", nil), &st)
	if st["show_traditional"] != true || st["traditional_available"] != true {
		t.Errorf("after update: show_traditional %v, traditional_available %v, want both true", st["show_traditional"], st["traditional_available"])
	}
}

func TestQuizNext_TraditionalHint(t *testing.T) {
	s := openTestDB(t)
	seedTraditionalDict(t, s)
	id := seedWord(t, s, "说话", "shuō huà", []string{"to speak"})
	if err := s.AcknowledgeWord(context.Background(), 2, id); err != nil {
		t.Fatal(err)
	}
	// Out of the new-word ladder, so the mode parameter counts.
	if _, err := s.ExecForTest(`UPDATE sm2_progress SET learning_new_word = 0 WHERE word_id = ?`, id); err != nil {
		t.Fatal(err)
	}
	r := newRouter(s)
	next := func(mode string) models.QuizCard {
		t.Helper()
		rec := do(t, r, "GET", "/api/quiz/next?mode="+mode+"&langs=en", nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("next %s: %d %s", mode, rec.Code, rec.Body)
		}
		var card models.QuizCard
		decodeJSON(t, rec, &card)
		return card
	}

	if got := next(models.ModeZhToTransl).Traditional; got != "" {
		t.Errorf("setting off: traditional = %q, want empty", got)
	}
	setShowTraditional(t, s, true)
	for _, mode := range []string{models.ModeZhToTransl, models.ModeZhPinyinToTransl, models.ModeZhToTranslNoSound} {
		if got := next(mode).Traditional; got != "說話" {
			t.Errorf("%s: traditional = %q, want 說話", mode, got)
		}
	}
	// The hint gives the answer away when the prompt is not the Chinese text.
	for _, mode := range []string{models.ModeTranslToZh, models.ModeVoiceToZh, models.ModeVoiceToTransl, models.ModeMaskPinyin} {
		if card := next(mode); card.Traditional != "" {
			t.Errorf("%s (card mode %s): traditional = %q, want empty", mode, card.Mode, card.Traditional)
		}
	}
}

func TestQuizNext_TraditionalHintOnNewWord(t *testing.T) {
	s := openTestDB(t)
	seedTraditionalDict(t, s)
	seedWord(t, s, "说话", "shuō huà", []string{"to speak"})
	setShowTraditional(t, s, true)
	var card models.QuizCard
	decodeJSON(t, do(t, newRouter(s), "GET", "/api/quiz/next?langs=en", nil), &card)
	if card.Mode != models.ModeNewWord || card.Traditional != "說話" {
		t.Errorf("new word card: mode %q traditional %q, want new_word with 說話", card.Mode, card.Traditional)
	}
}

func TestQuizAnswer_TraditionalOnResult(t *testing.T) {
	s := openTestDB(t)
	seedTraditionalDict(t, s)
	xie := seedWord(t, s, "鞋", "xié", []string{"shoe"})
	book := seedWord(t, s, "书", "shū", []string{"book"})
	markWordTrained(t, s, book)
	r := newRouter(s)
	answer := func() models.AnswerResponse {
		t.Helper()
		rec := do(t, r, "POST", "/api/quiz/answer", map[string]any{
			"word_id": xie, "mode": models.ModeZhToTransl, "answer": "book", "langs": []string{"en"},
		})
		if rec.Code != http.StatusOK {
			t.Fatalf("answer: %d %s", rec.Code, rec.Body)
		}
		var resp models.AnswerResponse
		decodeJSON(t, rec, &resp)
		return resp
	}

	if resp := answer(); resp.Traditional != "" || (resp.ConfusedWith != nil && resp.ConfusedWith.ConfusedWithTraditional != "") {
		t.Errorf("setting off: traditional %q, confused with %+v, want none", resp.Traditional, resp.ConfusedWith)
	}
	setShowTraditional(t, s, true)
	resp := answer()
	// 鞋 has the same form in both scripts: no hint.
	if resp.Traditional != "" {
		t.Errorf("traditional = %q, want empty for 鞋", resp.Traditional)
	}
	if resp.ConfusedWith == nil || resp.ConfusedWith.ConfusedWithTraditional != "書" {
		t.Errorf("confused with = %+v, want 書", resp.ConfusedWith)
	}

	// The mismatches page shows the forms too.
	rec := do(t, r, "GET", "/api/mismatches", nil)
	var items []models.ConfusionDetail
	decodeJSON(t, rec, &items)
	if len(items) != 1 || items[0].ConfusedWithTraditional != "書" || items[0].ZhTraditional != "" {
		t.Errorf("mismatches = %+v, want 鞋 (no hint) mixed up with 書", items)
	}
}

// Issue #717: the "Skipped" screen shows the form too.
func TestQuizSkip_RevealReturnsTraditional(t *testing.T) {
	s := openTestDB(t)
	seedTraditionalDict(t, s)
	id := seedWord(t, s, "说话", "shuō huà", []string{"to speak"})
	r := newRouter(s)
	for _, tc := range []struct {
		on   bool
		want string
	}{{false, ""}, {true, "說話"}} {
		setShowTraditional(t, s, tc.on)
		rec := do(t, r, "POST", "/api/quiz/skip", map[string]any{"word_id": id, "days": 1, "reveal": true})
		if rec.Code != http.StatusOK {
			t.Fatalf("skip: %d %s", rec.Code, rec.Body)
		}
		var resp models.AnswerResponse // the field has the same name as on the answer
		decodeJSON(t, rec, &resp)
		if resp.Traditional != tc.want {
			t.Errorf("show_traditional %v: traditional = %q, want %q", tc.on, resp.Traditional, tc.want)
		}
	}
}

func TestWordStats_Traditional(t *testing.T) {
	s := openTestDB(t)
	seedTraditionalDict(t, s)
	id := seedWord(t, s, "说话", "shuō huà", []string{"to speak"})
	if _, err := s.ExecForTest(`UPDATE sm2_progress SET total_attempts = 4, total_correct = 1, repetitions = 1, first_seen_at = CURRENT_TIMESTAMP WHERE word_id = ?`, id); err != nil {
		t.Fatal(err)
	}
	setShowTraditional(t, s, true)
	rec := do(t, newRouter(s), "GET", "/api/quiz/word-stats", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("word stats: %d %s", rec.Code, rec.Body)
	}
	var stats models.WordStatsResponse
	decodeJSON(t, rec, &stats)
	found := false
	for _, list := range [][]models.WordStatDetail{stats.Hardest, stats.MostPract} {
		for _, w := range list {
			if w.WordID == id {
				found = true
				if w.Traditional != "說話" {
					t.Errorf("word stats traditional = %q, want 說話", w.Traditional)
				}
			}
		}
	}
	if !found {
		t.Fatal(fmt.Sprintf("word %d not in word stats %+v", id, stats))
	}
}

func TestQuizAnswer_TraditionalInput(t *testing.T) {
	for _, tc := range []struct {
		name   string
		on     bool
		mode   string
		answer string
		want   bool
	}{
		{"setting on", true, models.ModeTranslToZh, "說話", true},
		{"mixed scripts are not a stored form", true, models.ModeTranslToZh, "說话", false},
		{"voice to zh", true, models.ModeVoiceToZh, "說話", true},
		{"setting off", false, models.ModeTranslToZh, "說話", false},
		{"translation mode is not converted", true, models.ModeZhToTransl, "說話", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := openTestDB(t)
			if _, err := s.ImportDictionaryEntries(context.Background(), "en", []models.DictionaryEntry{
				{Traditional: "說話", Simplified: "说话", Pinyin: "shuō huà", Definition: "to speak"},
				{Traditional: "說", Simplified: "说", Pinyin: "shuō", Definition: "to say"},
				{Traditional: "話", Simplified: "话", Pinyin: "huà", Definition: "speech"},
			}, false); err != nil {
				t.Fatal(err)
			}
			id := seedWord(t, s, "说话", "shuō huà", []string{"to speak"})
			setShowTraditional(t, s, tc.on)
			rec := do(t, newRouter(s), "POST", "/api/quiz/answer", map[string]any{
				"word_id": id, "mode": tc.mode, "answer": tc.answer, "langs": []string{"en"},
			})
			if rec.Code != http.StatusOK {
				t.Fatalf("answer: %d %s", rec.Code, rec.Body)
			}
			var resp models.AnswerResponse
			decodeJSON(t, rec, &resp)
			if resp.Correct != tc.want {
				t.Errorf("correct = %v, want %v", resp.Correct, tc.want)
			}
			if resp.YourAnswer != tc.answer {
				t.Errorf("your_answer = %q, want the typed %q", resp.YourAnswer, tc.answer)
			}
		})
	}
}

// A simplified char that the dictionary also has as the traditional form of
// another char (么 → 幺) stays as typed (issue #674).
func TestQuizAnswer_TraditionalInputKeepsSimplifiedChars(t *testing.T) {
	s := openTestDB(t)
	if _, err := s.ImportDictionaryEntries(context.Background(), "en", []models.DictionaryEntry{
		{Traditional: "為什麼", Simplified: "为什么", Pinyin: "wèi shén me", Definition: "why?"},
		{Traditional: "為", Simplified: "为", Pinyin: "wèi", Definition: "because of"},
		{Traditional: "麼", Simplified: "么", Pinyin: "me", Definition: "interrogative suffix"},
		{Traditional: "么", Simplified: "幺", Pinyin: "yāo", Definition: "youngest"},
	}, false); err != nil {
		t.Fatal(err)
	}
	id := seedWord(t, s, "为什么", "wèishénme", []string{"why"})
	setShowTraditional(t, s, true)
	for _, answer := range []string{"为什么", "為什麼"} {
		rec := do(t, newRouter(s), "POST", "/api/quiz/answer", map[string]any{
			"word_id": id, "mode": models.ModeTranslToZh, "answer": answer, "langs": []string{"en"},
		})
		if rec.Code != http.StatusOK {
			t.Fatalf("answer: %d %s", rec.Code, rec.Body)
		}
		var resp models.AnswerResponse
		decodeJSON(t, rec, &resp)
		if !resp.Correct {
			t.Errorf("answer %q: correct = false, want true", answer)
		}
	}
}

// The answer is checked against the stored traditional forms, without a
// dictionary conversion: every form of "為什麼 / 為甚麼" counts.
func TestQuizAnswer_TraditionalInputUsesStoredForms(t *testing.T) {
	s := openTestDB(t)
	id, err := s.CreateWord(context.Background(), 2, models.CreateWordRequest{
		ZhText: "为什么", Pinyin: "wèishénme", Traditional: "為什麼 / 為甚麼",
		Translations: map[string][]string{"en": {"why"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	r := newRouter(s)
	answer := func(text string) bool {
		t.Helper()
		rec := do(t, r, "POST", "/api/quiz/answer", map[string]any{
			"word_id": id, "mode": models.ModeTranslToZh, "answer": text, "langs": []string{"en"},
		})
		if rec.Code != http.StatusOK {
			t.Fatalf("answer: %d %s", rec.Code, rec.Body)
		}
		var resp models.AnswerResponse
		decodeJSON(t, rec, &resp)
		return resp.Correct
	}
	if answer("為什麼") {
		t.Errorf("setting off: 為什麼 correct, want wrong")
	}
	setShowTraditional(t, s, true)
	for _, text := range []string{"为什么", "為什麼", "為甚麼", "為甚麼？"} {
		if !answer(text) {
			t.Errorf("answer %q: wrong, want correct", text)
		}
	}
	if answer("為什") {
		t.Errorf("answer 為什: correct, want wrong")
	}
}

// A wrong traditional answer still finds the word the learner mixed up.
func TestQuizAnswer_WrongTraditionalAnswerFindsMixUp(t *testing.T) {
	s := openTestDB(t)
	seedTraditionalDict(t, s)
	if _, err := s.ImportDictionaryEntries(context.Background(), "en", []models.DictionaryEntry{
		{Traditional: "說", Simplified: "说", Pinyin: "shuō", Definition: "to say"},
		{Traditional: "話", Simplified: "话", Pinyin: "huà", Definition: "speech"},
	}, false); err != nil {
		t.Fatal(err)
	}
	xie := seedWord(t, s, "鞋", "xié", []string{"shoe"})
	book := seedWord(t, s, "书", "shū", []string{"book"})
	markWordTrained(t, s, book)
	setShowTraditional(t, s, true)
	rec := do(t, newRouter(s), "POST", "/api/quiz/answer", map[string]any{
		"word_id": xie, "mode": models.ModeTranslToZh, "answer": "書", "langs": []string{"en"},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("answer: %d %s", rec.Code, rec.Body)
	}
	var resp models.AnswerResponse
	decodeJSON(t, rec, &resp)
	if resp.Correct {
		t.Fatal("書 for 鞋: correct, want wrong")
	}
	if resp.ConfusedWith == nil || resp.ConfusedWith.ConfusedWithID != book {
		t.Errorf("confused with = %+v, want 书 (%d)", resp.ConfusedWith, book)
	}
	if resp.YourAnswer != "書" {
		t.Errorf("your_answer = %q, want the typed 書", resp.YourAnswer)
	}
}
