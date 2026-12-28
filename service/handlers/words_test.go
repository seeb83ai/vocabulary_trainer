package handlers_test

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"vocabulary_trainer/models"
)

func TestWordsList_Empty(t *testing.T) {
	r := newRouter(openTestDB(t))
	rec := do(t, r, "GET", "/api/words?page=1&per_page=20", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d", rec.Code)
	}
	var resp models.WordListResponse
	decodeJSON(t, rec, &resp)
	if resp.Total != 0 || len(resp.Words) != 0 {
		t.Errorf("expected empty list, got total=%d words=%d", resp.Total, len(resp.Words))
	}
}

func TestWordsList_Search(t *testing.T) {
	s := openTestDB(t)
	seedWord(t, s, "你好", "nǐ hǎo", []string{"hello"})
	seedWord(t, s, "谢谢", "xiè xiè", []string{"thank you"})
	r := newRouter(s)

	rec := do(t, r, "GET", "/api/words?q=thank&page=1&per_page=20", nil)
	var resp models.WordListResponse
	decodeJSON(t, rec, &resp)
	if resp.Total != 1 {
		t.Errorf("total: want 1, got %d", resp.Total)
	}
}

// Tags with the same prefix are OR'd, different prefixes are AND'd.
func TestWordsList_TagGroups(t *testing.T) {
	r := newRouter(openTestDB(t))
	for zh, tags := range map[string][]string{
		"米饭": {"hsk3-1", "topic-food"},
		"面条": {"hsk2-2", "topic-food"},
		"你好": {"hsk3-1"},
		"苹果": {"topic-food"},
	} {
		rec := do(t, r, "POST", "/api/words", models.CreateWordRequest{
			ZhText: zh, Translations: map[string][]string{"en": {zh}}, Tags: tags,
		})
		if rec.Code != http.StatusCreated {
			t.Fatalf("create %s: want 201, got %d: %s", zh, rec.Code, rec.Body)
		}
	}

	rec := do(t, r, "GET", "/api/words?tags=hsk3-1,hsk2-2,topic-food", nil)
	var resp models.WordListResponse
	decodeJSON(t, rec, &resp)
	if resp.Total != 2 {
		t.Errorf("(hsk3-1 OR hsk2-2) AND topic-food: want 2, got %d", resp.Total)
	}
}

func TestWordsCreate_Valid(t *testing.T) {
	r := newRouter(openTestDB(t))
	rec := do(t, r, "POST", "/api/words", models.CreateWordRequest{
		ZhText:       "再见",
		Pinyin:       "zàijiàn",
		Translations: map[string][]string{"en": {"goodbye"}},
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("want 201, got %d: %s", rec.Code, rec.Body)
	}
	var resp map[string]int64
	decodeJSON(t, rec, &resp)
	if resp["id"] <= 0 {
		t.Error("id should be positive")
	}
}

// Issue #631: adding 花（动词） when the learner has 花 (动词) updates that
// word and keeps its spelling.
func TestWordsCreate_VariantOfExistingWordKeepsExistingSpelling(t *testing.T) {
	s := openTestDB(t)
	existingID := seedWord(t, s, "花 (动词)", "huā (dòng cí)", []string{"spend"})
	r := newRouter(s)
	rec := do(t, r, "POST", "/api/words", models.CreateWordRequest{
		ZhText:       "花（动词）",
		Pinyin:       "huā",
		Translations: map[string][]string{"en": {"spend money"}},
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("want 201, got %d: %s", rec.Code, rec.Body)
	}
	var resp map[string]int64
	decodeJSON(t, rec, &resp)
	if resp["id"] != existingID {
		t.Errorf("want id %d of the existing word, got %d", existingID, resp["id"])
	}
	listRec := do(t, r, "GET", "/api/words/", nil)
	var list struct {
		Total int `json:"total"`
		Words []struct {
			ZhText       string              `json:"zh_text"`
			Translations map[string][]string `json:"translations"`
		} `json:"words"`
	}
	decodeJSON(t, listRec, &list)
	if list.Total != 1 {
		t.Fatalf("want one word, got %d: %+v", list.Total, list.Words)
	}
	if w := list.Words[0]; w.ZhText != "花 (动词)" || len(w.Translations["en"]) != 2 {
		t.Errorf("want 花 (动词) with both translations, got %+v", w)
	}
}

func TestWordsCreate_TranslationSourcesSurviveBlankEntryFiltering(t *testing.T) {
	s := openTestDB(t)
	r := newRouter(s)
	// A blank translation between two real ones (as the frontend would never
	// send, but a client could) must not shift TranslationSources out of
	// alignment with the translations that survive filtering.
	rec := do(t, r, "POST", "/api/words", models.CreateWordRequest{
		ZhText:       "足球",
		Pinyin:       "zúqiú",
		Translations: map[string][]string{"en": {"football", "", "soccer"}},
		TranslationSources: map[string][]string{
			"en": {"cedict", "cedict", "user"},
		},
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("want 201, got %d: %s", rec.Code, rec.Body)
	}
	var resp map[string]int64
	decodeJSON(t, rec, &resp)

	candidates, err := s.GetTranslationCandidatesForWord(context.Background(), resp["id"], "en")
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, c := range candidates {
		got[c.Text] = c.Source
	}
	if got["football"] != "cedict" {
		t.Errorf("football source = %q, want cedict", got["football"])
	}
	if got["soccer"] != "user" {
		t.Errorf("soccer source = %q, want user", got["soccer"])
	}
}

func TestWordsCreate_MissingZhText(t *testing.T) {
	r := newRouter(openTestDB(t))
	rec := do(t, r, "POST", "/api/words", models.CreateWordRequest{
		Translations: map[string][]string{"en": {"hello"}},
	})
	if rec.Code != http.StatusBadRequest {
		t.Errorf("want 400, got %d", rec.Code)
	}
}

func TestWordsCreate_NoTranslations(t *testing.T) {
	r := newRouter(openTestDB(t))
	rec := do(t, r, "POST", "/api/words", models.CreateWordRequest{
		ZhText: "你好",
	})
	if rec.Code != http.StatusBadRequest {
		t.Errorf("want 400, got %d", rec.Code)
	}
}

func TestWordsCreate_DeOnlyValid(t *testing.T) {
	r := newRouter(openTestDB(t))
	rec := do(t, r, "POST", "/api/words", models.CreateWordRequest{
		ZhText:       "你好",
		Translations: map[string][]string{"de": {"Hallo"}},
	})
	if rec.Code != http.StatusCreated {
		t.Errorf("want 201, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestWordsCreate_InvalidJSON(t *testing.T) {
	r := newRouter(openTestDB(t))
	req := httptest.NewRequest("POST", "/api/words", bytes.NewBufferString("{bad"))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("want 400, got %d", rec.Code)
	}
}

func TestWordsCreate_StartTraining(t *testing.T) {
	s := openTestDB(t)
	r := newRouter(s)

	rec := do(t, r, "POST", "/api/words", models.CreateWordRequest{
		ZhText:        "学习",
		Pinyin:        "xuéxí",
		Translations:  map[string][]string{"en": {"to study"}},
		StartTraining: true,
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("want 201, got %d: %s", rec.Code, rec.Body)
	}
	var resp map[string]int64
	decodeJSON(t, rec, &resp)

	// Fetch the word and verify it was acknowledged (total_attempts = 1).
	rec2 := do(t, r, "GET", fmt.Sprintf("/api/words/%d", resp["id"]), nil)
	var wd models.WordDetail
	decodeJSON(t, rec2, &wd)
	if wd.TotalAttempts != 1 {
		t.Errorf("want TotalAttempts=1 after start_training, got %d", wd.TotalAttempts)
	}
}

func TestWordsUpdate_StartTraining(t *testing.T) {
	s := openTestDB(t)
	id := seedWord(t, s, "你好", "nǐ hǎo", []string{"hello"})
	r := newRouter(s)

	rec := do(t, r, "PUT", fmt.Sprintf("/api/words/%d", id), models.UpdateWordRequest{
		ZhText:        "你好",
		Pinyin:        "nǐ hǎo",
		Translations:  map[string][]string{"en": {"hello"}},
		StartTraining: true,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body)
	}
	var wd models.WordDetail
	decodeJSON(t, rec, &wd)
	if wd.TotalAttempts != 1 {
		t.Errorf("want TotalAttempts=1 after start_training, got %d", wd.TotalAttempts)
	}
}

func TestWordsGetByID_Found(t *testing.T) {
	s := openTestDB(t)
	id := seedWord(t, s, "你好", "nǐ hǎo", []string{"hello"})
	r := newRouter(s)

	rec := do(t, r, "GET", fmt.Sprintf("/api/words/%d", id), nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d", rec.Code)
	}
	var wd models.WordDetail
	decodeJSON(t, rec, &wd)
	if wd.ZhText != "你好" {
		t.Errorf("ZhText: want 你好, got %q", wd.ZhText)
	}
}

func TestWordsGetByID_NotFound(t *testing.T) {
	r := newRouter(openTestDB(t))
	rec := do(t, r, "GET", "/api/words/9999", nil)
	if rec.Code != http.StatusNotFound {
		t.Errorf("want 404, got %d", rec.Code)
	}
}

func TestWordsGetByID_InvalidID(t *testing.T) {
	r := newRouter(openTestDB(t))
	rec := do(t, r, "GET", "/api/words/abc", nil)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("want 400, got %d", rec.Code)
	}
}

func TestWordsUpdate_Valid(t *testing.T) {
	s := openTestDB(t)
	id := seedWord(t, s, "你好", "nǐ hǎo", []string{"hello"})
	r := newRouter(s)

	rec := do(t, r, "PUT", fmt.Sprintf("/api/words/%d", id), models.UpdateWordRequest{
		ZhText:       "你好吗",
		Pinyin:       "nǐ hǎo ma",
		Translations: map[string][]string{"en": {"how are you"}},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body)
	}
	var wd models.WordDetail
	decodeJSON(t, rec, &wd)
	if wd.ZhText != "你好吗" {
		t.Errorf("ZhText: want 你好吗, got %q", wd.ZhText)
	}
}

func TestWordsUpdate_NotFound(t *testing.T) {
	r := newRouter(openTestDB(t))
	rec := do(t, r, "PUT", "/api/words/9999", models.UpdateWordRequest{
		ZhText:       "test",
		Translations: map[string][]string{"en": {"test"}},
	})
	if rec.Code != http.StatusNotFound {
		t.Errorf("want 404, got %d", rec.Code)
	}
}

func TestWordsUpdate_MissingZhText(t *testing.T) {
	s := openTestDB(t)
	id := seedWord(t, s, "你好", "", []string{"hello"})
	r := newRouter(s)

	rec := do(t, r, "PUT", fmt.Sprintf("/api/words/%d", id), models.UpdateWordRequest{
		Translations: map[string][]string{"en": {"hello"}},
	})
	if rec.Code != http.StatusBadRequest {
		t.Errorf("want 400, got %d", rec.Code)
	}
}

func TestWordsDelete_Valid(t *testing.T) {
	s := openTestDB(t)
	id := seedWord(t, s, "你好", "", []string{"hello"})
	r := newRouter(s)

	rec := do(t, r, "DELETE", fmt.Sprintf("/api/words/%d", id), nil)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("want 204, got %d: %s", rec.Code, rec.Body)
	}

	// Confirm it's gone
	rec = do(t, r, "GET", fmt.Sprintf("/api/words/%d", id), nil)
	if rec.Code != http.StatusNotFound {
		t.Errorf("word should be gone after delete, got %d", rec.Code)
	}
}

func TestWordsDelete_NotFound(t *testing.T) {
	r := newRouter(openTestDB(t))
	rec := do(t, r, "DELETE", "/api/words/9999", nil)
	if rec.Code != http.StatusNotFound {
		t.Errorf("want 404, got %d", rec.Code)
	}
}

func TestWordsAddTranslation_Valid(t *testing.T) {
	s := openTestDB(t)
	id := seedWord(t, s, "你好", "nǐ hǎo", []string{"hello"})
	r := newRouter(s)

	rec := do(t, r, "POST", fmt.Sprintf("/api/words/%d/translations", id),
		map[string]string{"text": "hi", "lang": "en"})
	if rec.Code != http.StatusNoContent {
		t.Fatalf("want 204, got %d: %s", rec.Code, rec.Body)
	}

	// Verify it's listed in the word
	rec = do(t, r, "GET", fmt.Sprintf("/api/words/%d", id), nil)
	var wd models.WordDetail
	decodeJSON(t, rec, &wd)
	found := false
	for _, e := range wd.Translations["en"] {
		if e == "hi" {
			found = true
		}
	}
	if !found {
		t.Errorf("'hi' not found in EnTexts after AddTranslation: %v", wd.Translations["en"])
	}
}

func TestWordsAddTranslation_EmptyText(t *testing.T) {
	s := openTestDB(t)
	id := seedWord(t, s, "你好", "", []string{"hello"})
	r := newRouter(s)

	rec := do(t, r, "POST", fmt.Sprintf("/api/words/%d/translations", id),
		map[string]string{"text": "", "lang": "en"})
	if rec.Code != http.StatusBadRequest {
		t.Errorf("want 400, got %d", rec.Code)
	}
}

func TestWordsAddTranslation_TooLong(t *testing.T) {
	s := openTestDB(t)
	id := seedWord(t, s, "你好", "", []string{"hello"})
	rec := do(t, newRouter(s), "POST", fmt.Sprintf("/api/words/%d/translations", id),
		map[string]string{"text": strings.Repeat("x", 501), "lang": "en"})
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "translation too long (max 500 characters)") {
		t.Errorf("want 400 with the limit, got %d: %s", rec.Code, rec.Body)
	}
	if w := wordByText(t, s, "你好"); len(w.Translations["en"]) != 1 {
		t.Errorf("en = %v, want only hello", w.Translations["en"])
	}
}

func TestWordsAddTranslation_NotFound(t *testing.T) {
	r := newRouter(openTestDB(t))
	rec := do(t, r, "POST", "/api/words/9999/translations",
		map[string]string{"text": "hello", "lang": "en"})
	if rec.Code != http.StatusNotFound {
		t.Errorf("want 404, got %d", rec.Code)
	}
}

func TestWordsAddTranslation_Idempotent(t *testing.T) {
	s := openTestDB(t)
	id := seedWord(t, s, "你好", "", []string{"hello"})
	r := newRouter(s)

	body := map[string]string{"text": "hi", "lang": "en"}
	do(t, r, "POST", fmt.Sprintf("/api/words/%d/translations", id), body)
	rec := do(t, r, "POST", fmt.Sprintf("/api/words/%d/translations", id), body)
	if rec.Code != http.StatusNoContent {
		t.Errorf("second identical add should still return 204, got %d", rec.Code)
	}

	rec = do(t, r, "GET", fmt.Sprintf("/api/words/%d", id), nil)
	var wd models.WordDetail
	decodeJSON(t, rec, &wd)
	count := 0
	for _, e := range wd.Translations["en"] {
		if e == "hi" {
			count++
		}
	}
	if count != 1 {
		t.Errorf("'hi' should appear exactly once, got %d", count)
	}
}

func TestWordsExport_ReturnsAllWords(t *testing.T) {
	s := openTestDB(t)
	for i := 0; i < 5; i++ {
		seedWord(t, s, fmt.Sprintf("词%d", i), "", []string{"word"})
	}
	r := newRouter(s)

	rec := do(t, r, "GET", "/api/words/export", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body)
	}
	var words []models.WordDetail
	decodeJSON(t, rec, &words)
	if len(words) != 5 {
		t.Errorf("want 5 words, got %d", len(words))
	}
}

func TestWordsExport_RespectsFilters(t *testing.T) {
	s := openTestDB(t)
	seedWord(t, s, "你好", "nǐ hǎo", []string{"hello"})
	seedWord(t, s, "谢谢", "xièxiè", []string{"thank you"})
	r := newRouter(s)

	rec := do(t, r, "GET", "/api/words/export?q=你好", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body)
	}
	var words []models.WordDetail
	decodeJSON(t, rec, &words)
	if len(words) != 1 {
		t.Errorf("want 1 word matching search, got %d", len(words))
	}
	if len(words) > 0 && words[0].ZhText != "你好" {
		t.Errorf("want 你好, got %s", words[0].ZhText)
	}
}

// The export has the same words in the same order as the list, for each filter.
func TestWordsExport_SameWordsAsList(t *testing.T) {
	s := openTestDB(t)
	seedWordFull(t, s, 2, "你好", "nǐ hǎo", []string{"hello"}, []string{"hallo"}, []string{"greetings"})
	review := seedWordFull(t, s, 2, "鞋", "xié", []string{"shoe"}, nil, []string{"topic-clothes"})
	known := seedWordFull(t, s, 2, "山", "shān", []string{"mountain"}, []string{"Berg"}, nil)
	seedLapsedWord(t, s, "记住")
	mastered := seedWordFull(t, s, 2, "水", "shuǐ", nil, []string{"Wasser"}, nil)
	execSQL(t, s, `UPDATE words SET needs_review = 1 WHERE id = ?`, review)
	execSQL(t, s, `UPDATE sm2_progress SET is_known = 1, due_date = datetime('now', '+9 days') WHERE word_id = ?`, known)
	execSQL(t, s, `UPDATE sm2_progress SET learning_new_word = 0, first_seen_at = datetime('now', '-9 days'),
		due_date = datetime('now', '+9 days'), total_attempts = 20, total_correct = 20 WHERE word_id = ?`, mastered)
	r := newRouter(s)

	texts := func(words []models.WordDetail) string {
		var zh []string
		for _, w := range words {
			zh = append(zh, w.ZhText)
		}
		return strings.Join(zh, " ")
	}
	// Every query sorts by a unique value, so that the order is fixed.
	for query, want := range map[string]string{
		"sort=zh&order=asc":                              "你好 山 水 记住 鞋",
		"sort=zh&order=desc":                             "鞋 记住 水 山 你好",
		"sort=zh&order=asc&q=shoe":                       "鞋",
		"sort=zh&order=asc&tags=greetings":               "你好",
		"sort=zh&order=asc&tags=greetings,topic-clothes": "",
		"sort=zh&order=asc&review=1":                     "鞋",
		"sort=zh&order=asc&hide_unseen=1":                "水 记住",
		"sort=zh&order=asc&bucket=85-100":                "水",
		"sort=zh&order=asc&due=today":                    "你好 鞋",
		"sort=zh&order=asc&due=tomorrow":                 "记住",
		"sort=zh&order=asc&due=known":                    "山",
		"sort=zh&order=asc&due=lapsed":                   "记住",
		"sort=zh&order=asc&missing_lang=de":              "记住 鞋",
		"sort=zh&order=asc&missing_lang=en":              "水",
	} {
		rec := do(t, r, "GET", "/api/words?"+query, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("list %s: want 200, got %d: %s", query, rec.Code, rec.Body)
		}
		var list models.WordListResponse
		decodeJSON(t, rec, &list)
		rec = do(t, r, "GET", "/api/words/export?"+query, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("export %s: want 200, got %d: %s", query, rec.Code, rec.Body)
		}
		var export []models.WordDetail
		decodeJSON(t, rec, &export)
		if got := texts(list.Words); got != want {
			t.Errorf("list %s: want %q, got %q", query, want, got)
		}
		if got := texts(export); got != want {
			t.Errorf("export %s: want %q, got %q", query, want, got)
		}
	}
}

// GET /api/words/{id} gives the same learning_new_word as the list, also after
// an edit, so that the page shows the same tier for both.
func TestGetWord_LearningNewWordSameAsList(t *testing.T) {
	s := openTestDB(t)
	id := seedWord(t, s, "你好", "nǐ hǎo", []string{"hello"})
	r := newRouter(s)
	check := func(step string, want bool) {
		t.Helper()
		var list models.WordListResponse
		decodeJSON(t, do(t, r, "GET", "/api/words", nil), &list)
		if len(list.Words) != 1 || list.Words[0].LearningNewWord != want {
			t.Fatalf("%s: list: want learning_new_word=%v, got %+v", step, want, list.Words)
		}
		var word models.WordDetail
		decodeJSON(t, do(t, r, "GET", fmt.Sprintf("/api/words/%d", id), nil), &word)
		if word.LearningNewWord != want {
			t.Errorf("%s: word: want learning_new_word=%v, got %v", step, want, word.LearningNewWord)
		}
	}
	check("new word", true)
	rec := do(t, r, "PUT", fmt.Sprintf("/api/words/%d", id), models.UpdateWordRequest{
		ZhText: "你好", Pinyin: "nǐ hǎo", Translations: map[string][]string{"en": {"hi"}},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("update: want 200, got %d: %s", rec.Code, rec.Body)
	}
	check("after an edit", true)
	execSQL(t, s, `UPDATE sm2_progress SET learning_new_word = 0 WHERE word_id = ?`, id)
	check("graduated word", false)
}

func TestMarkReview_SetsFlag(t *testing.T) {
	s := openTestDB(t)
	id := seedWord(t, s, "你好", "nǐ hǎo", []string{"hello"})
	r := newRouter(s)

	rec := do(t, r, "POST", fmt.Sprintf("/api/words/%d/review", id), nil)
	if rec.Code != http.StatusNoContent {
		t.Errorf("want 204, got %d: %s", rec.Code, rec.Body)
	}

	// Confirm via GET /api/words/{id}
	rec2 := do(t, r, "GET", fmt.Sprintf("/api/words/%d", id), nil)
	var wd models.WordDetail
	decodeJSON(t, rec2, &wd)
	if !wd.NeedsReview {
		t.Error("expected needs_review = true after POST /review")
	}
}

func TestMarkReview_NotFound(t *testing.T) {
	r := newRouter(openTestDB(t))
	rec := do(t, r, "POST", "/api/words/9999/review", nil)
	if rec.Code != http.StatusNotFound {
		t.Errorf("want 404, got %d", rec.Code)
	}
}

func TestClearReview_ClearsFlag(t *testing.T) {
	s := openTestDB(t)
	id := seedWord(t, s, "你好", "nǐ hǎo", []string{"hello"})
	r := newRouter(s)
	do(t, r, "POST", fmt.Sprintf("/api/words/%d/review", id), nil)

	rec := do(t, r, "DELETE", fmt.Sprintf("/api/words/%d/review", id), nil)
	if rec.Code != http.StatusNoContent {
		t.Errorf("want 204, got %d: %s", rec.Code, rec.Body)
	}

	rec2 := do(t, r, "GET", fmt.Sprintf("/api/words/%d", id), nil)
	var wd models.WordDetail
	decodeJSON(t, rec2, &wd)
	if wd.NeedsReview {
		t.Error("expected needs_review = false after DELETE /review")
	}
}

func TestClearReview_NotFound(t *testing.T) {
	r := newRouter(openTestDB(t))
	rec := do(t, r, "DELETE", "/api/words/9999/review", nil)
	if rec.Code != http.StatusNotFound {
		t.Errorf("want 404, got %d", rec.Code)
	}
}

func TestMarkReview_ClearedOnUpdate(t *testing.T) {
	s := openTestDB(t)
	id := seedWord(t, s, "你好", "nǐ hǎo", []string{"hello"})
	r := newRouter(s)

	do(t, r, "POST", fmt.Sprintf("/api/words/%d/review", id), nil)

	rec := do(t, r, "PUT", fmt.Sprintf("/api/words/%d", id), models.UpdateWordRequest{
		ZhText:       "你好",
		Pinyin:       "nǐ hǎo",
		Translations: map[string][]string{"en": {"hello"}},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT: want 200, got %d: %s", rec.Code, rec.Body)
	}

	var wd models.WordDetail
	decodeJSON(t, rec, &wd)
	if wd.NeedsReview {
		t.Error("expected needs_review = false after PUT update")
	}
}

func TestResetProgress_RestoresUnseenState(t *testing.T) {
	s := openTestDB(t)
	id := seedWord(t, s, "水", "shuǐ", []string{"water"})
	r := newRouter(s)

	if err := s.AcknowledgeWord(context.Background(), 2, id); err != nil {
		t.Fatal(err)
	}

	rec := do(t, r, "POST", fmt.Sprintf("/api/words/%d/reset", id), nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body)
	}
	var wd models.WordDetail
	decodeJSON(t, rec, &wd)
	if wd.TotalAttempts != 0 {
		t.Errorf("expected total_attempts = 0 after reset, got %d", wd.TotalAttempts)
	}

	rec2 := do(t, r, "GET", fmt.Sprintf("/api/words/%d", id), nil)
	var wd2 models.WordDetail
	decodeJSON(t, rec2, &wd2)
	if wd2.TotalAttempts != 0 {
		t.Errorf("expected total_attempts = 0 on refetch after reset, got %d", wd2.TotalAttempts)
	}
}

func TestResetProgress_NotFound(t *testing.T) {
	r := newRouter(openTestDB(t))
	rec := do(t, r, "POST", "/api/words/9999/reset", nil)
	if rec.Code != http.StatusNotFound {
		t.Errorf("want 404, got %d", rec.Code)
	}
}

func TestWordList_ReviewFilter(t *testing.T) {
	s := openTestDB(t)
	id1 := seedWord(t, s, "你好", "nǐ hǎo", []string{"hello"})
	_ = seedWord(t, s, "再见", "zài jiàn", []string{"goodbye"})
	r := newRouter(s)

	do(t, r, "POST", fmt.Sprintf("/api/words/%d/review", id1), nil)

	rec := do(t, r, "GET", "/api/words/?review=1", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body)
	}
	var resp models.WordListResponse
	decodeJSON(t, rec, &resp)
	if resp.Total != 1 {
		t.Errorf("review filter: want total=1, got %d", resp.Total)
	}
	if len(resp.Words) != 1 || resp.Words[0].ID != id1 {
		t.Errorf("review filter: expected word %d, got %v", id1, resp.Words)
	}
}

func TestWordList_HideUnseenFilter(t *testing.T) {
	s := openTestDB(t)
	id1 := seedWord(t, s, "你好", "nǐ hǎo", []string{"hello"})
	_ = seedWord(t, s, "再见", "zài jiàn", []string{"goodbye"})
	r := newRouter(s)

	// Submit an answer for id1 to mark it as seen (increments total_attempts)
	do(t, r, "POST", "/api/quiz/answer", models.AnswerRequest{
		WordID: id1,
		Mode:   "zh_to_transl",
		Answer: "hello",
	})

	// With hide_unseen=1, only id1 (seen) should appear
	rec := do(t, r, "GET", "/api/words/?hide_unseen=1", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body)
	}
	var resp models.WordListResponse
	decodeJSON(t, rec, &resp)
	if resp.Total != 1 {
		t.Errorf("hide_unseen=1: want total=1, got %d", resp.Total)
	}
	if len(resp.Words) != 1 || resp.Words[0].ID != id1 {
		t.Errorf("hide_unseen=1: expected word %d, got %v", id1, resp.Words)
	}

	// Without hide_unseen, both words should appear
	rec2 := do(t, r, "GET", "/api/words/", nil)
	if rec2.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", rec2.Code, rec2.Body)
	}
	var resp2 models.WordListResponse
	decodeJSON(t, rec2, &resp2)
	if resp2.Total != 2 {
		t.Errorf("no hide_unseen param: want total=2, got %d", resp2.Total)
	}
}

func TestWordsCreate_StartTraining_SetsLearningPhase(t *testing.T) {
	s := openTestDB(t)
	r := newRouter(s)
	ctx := context.Background()

	rec := do(t, r, "POST", "/api/words", models.CreateWordRequest{
		ZhText:        "学",
		Translations:  map[string][]string{"en": {"study"}},
		StartTraining: true,
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("want 201, got %d: %s", rec.Code, rec.Body)
	}
	var resp map[string]int64
	decodeJSON(t, rec, &resp)

	p, err := s.GetSM2Progress(ctx, resp["id"])
	if err != nil || p == nil {
		t.Fatalf("GetSM2Progress: %v / %v", err, p)
	}
	if !p.LearningNewWord {
		t.Error("start_training=true must set learning_new_word=1 so the word enters the learning phase")
	}
}

func TestWordsCreate_ZhTextTooLong(t *testing.T) {
	r := newRouter(openTestDB(t))
	long201 := ""
	for i := 0; i < 201; i++ {
		long201 += "好"
	}
	rec := do(t, r, "POST", "/api/words", models.CreateWordRequest{
		ZhText:       long201,
		Translations: map[string][]string{"en": {"ok"}},
	})
	if rec.Code != http.StatusBadRequest {
		t.Errorf("want 400 for zh_text > 200 chars, got %d", rec.Code)
	}
}

func TestWordsCreate_TooManyTranslations(t *testing.T) {
	r := newRouter(openTestDB(t))
	texts := make([]string, 41)
	for i := range texts {
		texts[i] = fmt.Sprintf("translation %d", i)
	}
	rec := do(t, r, "POST", "/api/words", models.CreateWordRequest{
		ZhText:       "好",
		Translations: map[string][]string{"en": texts},
	})
	if rec.Code != http.StatusBadRequest {
		t.Errorf("want 400 for > 40 translations, got %d", rec.Code)
	}
}

func TestWordsCreate_TooManyTags(t *testing.T) {
	r := newRouter(openTestDB(t))
	tags := make([]string, 21)
	for i := range tags {
		tags[i] = fmt.Sprintf("tag%d", i)
	}
	rec := do(t, r, "POST", "/api/words", models.CreateWordRequest{
		ZhText:       "好",
		Translations: map[string][]string{"en": {"ok"}},
		Tags:         tags,
	})
	if rec.Code != http.StatusBadRequest {
		t.Errorf("want 400 for > 20 tags, got %d", rec.Code)
	}
}

func TestWordsUpdate_SameZhText_NoUniqueError(t *testing.T) {
	s := openTestDB(t)
	id := seedWord(t, s, "你好", "nǐ hǎo", []string{"hello"})
	r := newRouter(s)

	// Re-save with the exact same zh_text — should not return 500.
	rec := do(t, r, "PUT", fmt.Sprintf("/api/words/%d", id), models.UpdateWordRequest{
		ZhText:       "你好",
		Pinyin:       "nǐ hǎo",
		Translations: map[string][]string{"en": {"hello", "hi"}},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body)
	}
	var wd models.WordDetail
	decodeJSON(t, rec, &wd)
	if wd.ZhText != "你好" {
		t.Errorf("ZhText: want 你好, got %q", wd.ZhText)
	}
}

func TestWordsList_MissingLangDE(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()

	// Word with EN only.
	seedWord(t, s, "你好", "nǐ hǎo", []string{"hello"})

	// Word with both EN and DE.
	_, err := s.CreateWord(ctx, int64(2), models.CreateWordRequest{
		ZhText:       "再见",
		Pinyin:       "zàijiàn",
		Translations: map[string][]string{"en": {"goodbye"}, "de": {"auf Wiedersehen"}},
	})
	if err != nil {
		t.Fatal(err)
	}

	r := newRouter(s)
	rec := do(t, r, "GET", "/api/words?page=1&per_page=20&missing_lang=de", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body)
	}
	var resp models.WordListResponse
	decodeJSON(t, rec, &resp)
	if resp.Total != 1 {
		t.Errorf("missing_lang=de: want 1 result, got %d", resp.Total)
	}
	if len(resp.Words) != 1 || resp.Words[0].ZhText != "你好" {
		t.Errorf("unexpected words: %v", resp.Words)
	}
}

func TestWordsList_MissingLangEmpty_ReturnsAll(t *testing.T) {
	s := openTestDB(t)
	seedWord(t, s, "你好", "", []string{"hello"})
	seedWord(t, s, "再见", "", []string{"goodbye"})
	r := newRouter(s)

	rec := do(t, r, "GET", "/api/words?page=1&per_page=20", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body)
	}
	var resp models.WordListResponse
	decodeJSON(t, rec, &resp)
	if resp.Total != 2 {
		t.Errorf("no missing_lang filter: want 2 results, got %d", resp.Total)
	}
}

func TestSetKnown_TogglesFlag(t *testing.T) {
	s := openTestDB(t)
	r := newRouter(s)
	id := seedWordFull(t, s, 2, "你好", "nǐ hǎo", []string{"hello"}, nil, nil)

	rec := do(t, r, "POST", fmt.Sprintf("/api/words/%d/known", id), map[string]any{"known": true})
	if rec.Code != http.StatusNoContent {
		t.Fatalf("want 204, got %d: %s", rec.Code, rec.Body)
	}
	if rec := do(t, r, "GET", "/api/quiz/next", nil); rec.Code != http.StatusNotFound {
		t.Errorf("known word must not be quizzed, got %d", rec.Code)
	}

	rec = do(t, r, "POST", fmt.Sprintf("/api/words/%d/known", id), map[string]any{"known": false})
	if rec.Code != http.StatusNoContent {
		t.Fatalf("want 204, got %d: %s", rec.Code, rec.Body)
	}
	if rec := do(t, r, "GET", "/api/quiz/next", nil); rec.Code != http.StatusOK {
		t.Errorf("word must return to training, got %d", rec.Code)
	}
}

func TestSetKnown_UnknownWordIs404(t *testing.T) {
	s := openTestDB(t)
	r := newRouter(s)
	rec := do(t, r, "POST", "/api/words/9999/known", map[string]any{"known": true})
	if rec.Code != http.StatusNotFound {
		t.Errorf("want 404, got %d", rec.Code)
	}
}

func TestWords_LibraryUserCannotChangeWords(t *testing.T) {
	s := openTestDB(t)
	id := seedWordForUser(t, s, 1, "你好", "nǐ hǎo", []string{"hello"})
	r := newRouterWithUserID(s, 1)

	for _, c := range []struct {
		method, path string
		body         any
	}{
		{"POST", "/api/words/", map[string]any{"zh_text": "谢谢", "translations": map[string][]string{"en": {"thanks"}}}},
		{"PUT", fmt.Sprintf("/api/words/%d", id), map[string]any{"zh_text": "你好", "translations": map[string][]string{"en": {"hi"}}}},
		{"POST", fmt.Sprintf("/api/words/%d/translations", id), map[string]any{"text": "hi", "lang": "en"}},
		{"DELETE", fmt.Sprintf("/api/words/%d", id), nil},
	} {
		rec := do(t, r, c.method, c.path, c.body)
		if rec.Code != http.StatusForbidden {
			t.Errorf("%s %s: want 403, got %d: %s", c.method, c.path, rec.Code, rec.Body)
		}
	}
}

func TestLibraryDiffAndResetToLibrary(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	seedWordFull(t, s, 1, "吃", "chī", nil, nil, []string{"hsk3-1"})
	seedCedictEntry(t, s, "吃", "en", "to eat")
	r := newRouter(s)
	runImport(t, s, r, map[string]any{"tag": "hsk3-1", "apply_tags": []string{"hsk3-1"}})
	id, _ := s.GetWordIDByZhText(ctx, 2, "吃")
	if rec := do(t, r, "POST", fmt.Sprintf("/api/words/%d/translations", id), map[string]string{"text": "to munch", "lang": "en"}); rec.Code != http.StatusNoContent {
		t.Fatalf("add translation: %d %s", rec.Code, rec.Body)
	}

	rec := do(t, r, "GET", fmt.Sprintf("/api/words/%d/library-diff", id), nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("library-diff: want 200, got %d: %s", rec.Code, rec.Body)
	}
	var diff models.LibraryDiff
	decodeJSON(t, rec, &diff)
	if fmt.Sprint(diff.Remove) != "map[en:[to munch]]" || len(diff.Restore) != 0 || diff.Pinyin != nil {
		t.Errorf("diff = %+v, want to munch removed", diff)
	}

	rec = do(t, r, "POST", fmt.Sprintf("/api/words/%d/reset-library", id), nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("reset-library: want 200, got %d: %s", rec.Code, rec.Body)
	}
	var wd models.WordDetail
	decodeJSON(t, rec, &wd)
	if fmt.Sprint(wd.Translations["en"]) != "[to eat]" {
		t.Errorf("en = %v, want the library glosses", wd.Translations["en"])
	}

	if rec := do(t, r, "GET", "/api/words/999999/library-diff", nil); rec.Code != http.StatusNotFound {
		t.Errorf("unknown word diff: want 404, got %d", rec.Code)
	}
	if rec := do(t, r, "POST", "/api/words/999999/reset-library", nil); rec.Code != http.StatusNotFound {
		t.Errorf("unknown word reset: want 404, got %d", rec.Code)
	}
}

func TestListWords_DueLapsed(t *testing.T) {
	s := openTestDB(t)
	r := newRouter(s)
	lapsed := seedLapsedWord(t, s, "记住")
	seedWord(t, s, "山", "", []string{"mountain"})

	rec := do(t, r, "GET", "/api/words?due=lapsed", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body)
	}
	var resp models.WordListResponse
	decodeJSON(t, rec, &resp)
	if resp.Total != 1 || len(resp.Words) != 1 || resp.Words[0].ID != lapsed {
		t.Errorf("due=lapsed: want only 记住, got %+v", resp)
	}
}

func TestWordTraditional_RoundTrip(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	if _, err := s.ImportDictionaryEntries(ctx, "en", []models.DictionaryEntry{
		{Traditional: "說話", Simplified: "说话", Pinyin: "shuō huà", Definition: "to speak"},
	}, false); err != nil {
		t.Fatal(err)
	}
	r := newRouter(s)
	rec := do(t, r, "POST", "/api/words", map[string]any{
		"zh_text": "说话", "translations": map[string][]string{"en": {"to speak"}},
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", rec.Code, rec.Body)
	}
	var created struct{ ID int64 }
	decodeJSON(t, rec, &created)
	get := func() models.WordDetail {
		t.Helper()
		rec := do(t, r, "GET", fmt.Sprintf("/api/words/%d", created.ID), nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("get: %d %s", rec.Code, rec.Body)
		}
		var wd models.WordDetail
		decodeJSON(t, rec, &wd)
		return wd
	}
	if got := get().Traditional; got != "說話" {
		t.Errorf("traditional = %q, want 說話", got)
	}

	rec = do(t, r, "PUT", fmt.Sprintf("/api/words/%d", created.ID), map[string]any{
		"zh_text": "说话", "traditional": "説話", "translations": map[string][]string{"en": {"to speak"}},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("update: %d %s", rec.Code, rec.Body)
	}
	if got := get().Traditional; got != "説話" {
		t.Errorf("traditional after update = %q, want 説話", got)
	}
	rec = do(t, r, "GET", fmt.Sprintf("/api/words/%d/library-diff", created.ID), nil)
	var diff models.LibraryDiff
	decodeJSON(t, rec, &diff)
	if diff.Traditional == nil || diff.Traditional.Mine != "説話" || diff.Traditional.Library != "說話" {
		t.Errorf("diff.Traditional = %+v", diff.Traditional)
	}

	rec = do(t, r, "PUT", fmt.Sprintf("/api/words/%d", created.ID), map[string]any{
		"zh_text": "说话", "traditional": strings.Repeat("說", 201), "translations": map[string][]string{"en": {"to speak"}},
	})
	if rec.Code != http.StatusBadRequest {
		t.Errorf("too long traditional: want 400, got %d", rec.Code)
	}
}
