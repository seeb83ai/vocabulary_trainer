package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"
	"vocabulary_trainer/models"
)

func TestCreateWord_ReturnsID(t *testing.T) {
	s := openTestDB(t)
	id := seedWord(t, s, "你好", "nǐ hǎo", []string{"hello"})
	if id <= 0 {
		t.Errorf("expected positive ID, got %d", id)
	}
}

func TestCreateWord_Idempotent(t *testing.T) {
	s := openTestDB(t)
	id1 := seedWord(t, s, "你好", "nǐ hǎo", []string{"hello"})
	id2 := seedWord(t, s, "你好", "nǐ hǎo", []string{"hello"})
	if id1 != id2 {
		t.Errorf("re-creating the same word should return the same ID: %d vs %d", id1, id2)
	}
}

func TestCreateWord_TranslationsMarkedUserSourcedAndTopRank(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	id := seedWord(t, s, "你好", "nǐ hǎo", []string{"hello"})

	var source string
	var rank int
	if err := s.db.QueryRowContext(ctx,
		`SELECT source, rank FROM translations WHERE zh_word_id = ?`, id,
	).Scan(&source, &rank); err != nil {
		t.Fatalf("query translation source/rank: %v", err)
	}
	if source != "user" {
		t.Errorf("source = %q, want %q", source, "user")
	}
	if rank != 0 {
		t.Errorf("rank = %d, want 0", rank)
	}
}

func TestCreateWord_TranslationSourcesMarksCedictDerivedTranslations(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()

	id, err := s.CreateWord(ctx, 2, models.CreateWordRequest{
		ZhText:       "送",
		Translations: map[string][]string{"en": {"to send", "to deliver"}},
		TranslationSources: map[string][]string{
			"en": {"cedict", "cedict"},
		},
		StartTraining: true,
	})
	if err != nil {
		t.Fatalf("CreateWord: %v", err)
	}

	candidates, err := s.GetTranslationCandidatesForWord(ctx, id, "en")
	if err != nil {
		t.Fatal(err)
	}
	if len(candidates) != 2 {
		t.Fatalf("expected 2 candidates, got %d", len(candidates))
	}
	for _, c := range candidates {
		if c.Source != "cedict" {
			t.Errorf("Text %q: Source = %q, want %q", c.Text, c.Source, "cedict")
		}
	}
}

func TestCreateWord_TranslationSourcesDefaultsToUserWhenMissing(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()

	id, err := s.CreateWord(ctx, 2, models.CreateWordRequest{
		ZhText:        "你好",
		Translations:  map[string][]string{"en": {"hello"}},
		StartTraining: true,
	})
	if err != nil {
		t.Fatalf("CreateWord: %v", err)
	}

	candidates, err := s.GetTranslationCandidatesForWord(ctx, id, "en")
	if err != nil {
		t.Fatal(err)
	}
	if len(candidates) != 1 || candidates[0].Source != "user" {
		t.Errorf("expected 1 user-sourced candidate, got %+v", candidates)
	}
}

func TestUpdateWord_PreservesTranslationSourceWhenResubmitted(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()

	id, err := s.CreateWord(ctx, 2, models.CreateWordRequest{
		ZhText:             "送",
		Translations:       map[string][]string{"en": {"to send"}},
		TranslationSources: map[string][]string{"en": {"cedict"}},
		StartTraining:      true,
	})
	if err != nil {
		t.Fatalf("CreateWord: %v", err)
	}

	// Simulate the edit form: it loads the word (with its stored sources)
	// and resubmits the same translation unchanged, plus fixing the pinyin.
	wd, err := s.GetWordByID(ctx, 2, id)
	if err != nil || wd == nil {
		t.Fatalf("GetWordByID: %v / %v", err, wd)
	}
	if got := wd.TranslationSources["en"]; len(got) != 1 || got[0] != "cedict" {
		t.Fatalf("GetWordByID TranslationSources = %v, want [cedict]", got)
	}

	if err := s.UpdateWord(ctx, 2, id, models.UpdateWordRequest{
		ZhText:             wd.ZhText,
		Pinyin:             "sòng",
		Translations:       wd.Translations,
		TranslationSources: wd.TranslationSources,
	}); err != nil {
		t.Fatalf("UpdateWord: %v", err)
	}

	candidates, err := s.GetTranslationCandidatesForWord(ctx, id, "en")
	if err != nil {
		t.Fatal(err)
	}
	if len(candidates) != 1 || candidates[0].Source != "cedict" {
		t.Errorf("expected source to survive the edit as 'cedict', got %+v", candidates)
	}
}

func TestCreateWord_MultipleTranslations(t *testing.T) {
	s := openTestDB(t)
	id := seedWord(t, s, "吃饭", "chī fàn", []string{"eat", "have a meal"})
	wd, err := s.GetWordByID(context.Background(), int64(2), id)
	if err != nil {
		t.Fatal(err)
	}
	if len(wd.Translations["en"]) != 2 {
		t.Errorf("expected 2 en_texts, got %d: %v", len(wd.Translations["en"]), wd.Translations["en"])
	}
}

func TestGetWordByID_NotFound(t *testing.T) {
	s := openTestDB(t)
	wd, err := s.GetWordByID(context.Background(), int64(2), 9999)
	if err != nil {
		t.Fatal(err)
	}
	if wd != nil {
		t.Error("expected nil for missing word")
	}
}

func TestGetWordByID_ContainsZhAndPinyin(t *testing.T) {
	s := openTestDB(t)
	id := seedWord(t, s, "谢谢", "xiè xiè", []string{"thank you"})
	wd, err := s.GetWordByID(context.Background(), int64(2), id)
	if err != nil {
		t.Fatal(err)
	}
	if wd.ZhText != "谢谢" {
		t.Errorf("ZhText: want 谢谢, got %q", wd.ZhText)
	}
	if wd.Pinyin == nil || *wd.Pinyin != "xiè xiè" {
		t.Errorf("Pinyin: want xiè xiè, got %v", wd.Pinyin)
	}
}

func TestGetWordByID_SM2FieldsPresent(t *testing.T) {
	s := openTestDB(t)
	id := seedWord(t, s, "再见", "zàijiàn", []string{"goodbye"})
	wd, err := s.GetWordByID(context.Background(), int64(2), id)
	if err != nil {
		t.Fatal(err)
	}
	if wd.Easiness != 2.5 {
		t.Errorf("default easiness should be 2.5, got %f", wd.Easiness)
	}
	if wd.Repetitions != 0 {
		t.Errorf("default repetitions should be 0, got %d", wd.Repetitions)
	}
}

func TestGetWords_ReturnsAll(t *testing.T) {
	s := openTestDB(t)
	seedWord(t, s, "你好", "nǐ hǎo", []string{"hello"})
	seedWord(t, s, "谢谢", "xiè xiè", []string{"thank you"})
	words, total, err := s.GetWords(context.Background(), int64(2), WordFilter{}, 1, 20)
	if err != nil {
		t.Fatal(err)
	}
	if total != 2 {
		t.Errorf("total: want 2, got %d", total)
	}
	if len(words) != 2 {
		t.Errorf("len(words): want 2, got %d", len(words))
	}
}

func TestGetWords_IncludesTranslationSources(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	id, err := s.CreateWord(ctx, 2, models.CreateWordRequest{
		ZhText:             "送",
		Translations:       map[string][]string{"en": {"to send"}},
		TranslationSources: map[string][]string{"en": {"cedict"}},
		StartTraining:      true,
	})
	if err != nil {
		t.Fatalf("CreateWord: %v", err)
	}

	words, _, err := s.GetWords(ctx, int64(2), WordFilter{}, 1, 20)
	if err != nil {
		t.Fatal(err)
	}
	var found *models.WordDetail
	for i := range words {
		if words[i].ID == id {
			found = &words[i]
		}
	}
	if found == nil {
		t.Fatal("word not found in list")
	}
	if got := found.TranslationSources["en"]; len(got) != 1 || got[0] != "cedict" {
		t.Errorf("TranslationSources[en] = %v, want [cedict]", got)
	}
}

func TestGetWords_SearchByZh(t *testing.T) {
	s := openTestDB(t)
	seedWord(t, s, "你好", "nǐ hǎo", []string{"hello"})
	seedWord(t, s, "谢谢", "xiè xiè", []string{"thank you"})
	words, total, err := s.GetWords(context.Background(), int64(2), WordFilter{Query: "你好"}, 1, 20)
	if err != nil {
		t.Fatal(err)
	}
	if total != 1 || len(words) != 1 {
		t.Errorf("search by zh: want 1 result, got %d/%d", total, len(words))
	}
	if words[0].ZhText != "你好" {
		t.Errorf("wrong word returned: %q", words[0].ZhText)
	}
}

// TestGetWords_SearchRelevance_ExactZhMatchFirst covers issue #460: an exact
// zh-text match should rank above a partial match, even when the default
// sort (created_at desc) would otherwise put the more-recently-created
// partial match first.
func TestGetWords_SearchRelevance_ExactZhMatchFirst(t *testing.T) {
	s := openTestDB(t)
	seedWord(t, s, "谢谢", "xiè xiè", []string{"thank you"})        // exact match
	seedWord(t, s, "谢谢你", "xiè xiè nǐ", []string{"thanks a lot"}) // partial match

	// "thanks a lot" > "thank you" alphabetically, so sorting by en desc
	// would put the partial match first without the relevance fix.
	words, total, err := s.GetWords(context.Background(), int64(2), WordFilter{Query: "谢谢", SortBy: "en", SortDir: "desc"}, 1, 20)
	if err != nil {
		t.Fatal(err)
	}
	if total != 2 || len(words) != 2 {
		t.Fatalf("want 2 results, got %d/%d", total, len(words))
	}
	if words[0].ZhText != "谢谢" {
		t.Errorf("want exact match 谢谢 first, got %q first", words[0].ZhText)
	}
}

// TestGetWords_SearchRelevance_ExplicitSortBrokenWithinTier covers the grill
// decision that relevance always wins over an explicit column sort, but the
// chosen sort still breaks ties within each relevance tier.
func TestGetWords_SearchRelevance_ExplicitSortBrokenWithinTier(t *testing.T) {
	s := openTestDB(t)
	seedWord(t, s, "谢谢你", "xiè xiè nǐ", []string{"thanks a lot"}) // partial match
	seedWord(t, s, "谢谢", "xiè xiè", []string{"thank you"})        // exact match

	// Sort by zh asc would normally put 谢谢 before 谢谢你 anyway (correct
	// order), so instead sort desc: without relevance ranking this would put
	// 谢谢你 first; with relevance it must still be 谢谢 first.
	words, _, err := s.GetWords(context.Background(), int64(2), WordFilter{Query: "谢谢", SortBy: "zh", SortDir: "desc"}, 1, 20)
	if err != nil {
		t.Fatal(err)
	}
	if len(words) != 2 {
		t.Fatalf("want 2 results, got %d", len(words))
	}
	if words[0].ZhText != "谢谢" {
		t.Errorf("relevance should win over explicit sort: want 谢谢 first, got %q first", words[0].ZhText)
	}
}

// TestGetWords_SearchRelevance_ExactPinyinMatchFirst covers the grill
// decisions to include pinyin in the exact-match tier alongside zh text and
// translations, and to match case-insensitively (ASCII pinyin, no tone
// marks, avoids unicode-casing edge cases in the assertion).
func TestGetWords_SearchRelevance_ExactPinyinMatchFirst(t *testing.T) {
	s := openTestDB(t)
	seedWord(t, s, "买", "mai", []string{"to buy"})        // exact pinyin match
	seedWord(t, s, "买卖", "mai mai", []string{"business"}) // partial pinyin match

	// "business" < "to buy" alphabetically, so sorting by en asc would put
	// the partial match first without the relevance fix. Uppercase query
	// also confirms exact matching is case-insensitive.
	words, total, err := s.GetWords(context.Background(), int64(2), WordFilter{Query: "MAI", SortBy: "en", SortDir: "asc"}, 1, 20)
	if err != nil {
		t.Fatal(err)
	}
	if total != 2 || len(words) != 2 {
		t.Fatalf("want 2 results, got %d/%d", total, len(words))
	}
	if words[0].ZhText != "买" {
		t.Errorf("want exact case-insensitive pinyin match 买 first, got %q first", words[0].ZhText)
	}
}

// TestGetWords_SearchRelevance_ExactTranslationMatchFirst covers the exact
// match tier for translations (single tier — no zh/translation priority
// distinction per the grill decision).
func TestGetWords_SearchRelevance_ExactTranslationMatchFirst(t *testing.T) {
	s := openTestDB(t)
	seedWord(t, s, "书", "shū", []string{"a good book to read"}) // partial translation match
	seedWord(t, s, "本", "běn", []string{"book"})                // exact translation match

	// 书 (U+4E66) < 本 (U+672C), so sorting by zh asc would put the partial
	// match first without the relevance fix.
	words, total, err := s.GetWords(context.Background(), int64(2), WordFilter{Query: "book", SortBy: "zh", SortDir: "asc"}, 1, 20)
	if err != nil {
		t.Fatal(err)
	}
	if total != 2 || len(words) != 2 {
		t.Fatalf("want 2 results, got %d/%d", total, len(words))
	}
	if words[0].ZhText != "本" {
		t.Errorf("want exact translation match 本 first, got %q first", words[0].ZhText)
	}
}

func TestGetWords_IsAlsoComponent(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	seedWord(t, s, "关", "guān", []string{"close"})
	seedWord(t, s, "你好", "nǐ hǎo", []string{"hello"})
	s.InsertComponentProgressForTest(ctx, int64(2), "关", time.Now())

	words, _, err := s.GetWords(ctx, int64(2), WordFilter{SortBy: "zh", SortDir: "asc"}, 1, 20)
	if err != nil {
		t.Fatal(err)
	}
	byText := map[string]bool{}
	for _, w := range words {
		byText[w.ZhText] = w.IsAlsoComponent
	}
	if !byText["关"] {
		t.Error("want 关 flagged as also a component")
	}
	if byText["你好"] {
		t.Error("你好 should not be flagged as also a component")
	}
}

func TestGetWords_SearchByEnText(t *testing.T) {
	s := openTestDB(t)
	seedWord(t, s, "你好", "nǐ hǎo", []string{"hello"})
	seedWord(t, s, "谢谢", "xiè xiè", []string{"thank you"})
	words, total, err := s.GetWords(context.Background(), int64(2), WordFilter{Query: "thank"}, 1, 20)
	if err != nil {
		t.Fatal(err)
	}
	if total != 1 || len(words) != 1 {
		t.Errorf("search by en: want 1 result, got %d/%d", total, len(words))
	}
}

func TestGetWords_Pagination(t *testing.T) {
	s := openTestDB(t)
	for i := 0; i < 5; i++ {
		seedWord(t, s, string(rune(0x4e00+i)), "", []string{"word"})
	}
	words, total, err := s.GetWords(context.Background(), int64(2), WordFilter{}, 1, 3)
	if err != nil {
		t.Fatal(err)
	}
	if total != 5 {
		t.Errorf("total: want 5, got %d", total)
	}
	if len(words) != 3 {
		t.Errorf("page 1 per_page 3: want 3 results, got %d", len(words))
	}

	words2, _, err := s.GetWords(context.Background(), int64(2), WordFilter{}, 2, 3)
	if err != nil {
		t.Fatal(err)
	}
	if len(words2) != 2 {
		t.Errorf("page 2 per_page 3: want 2 results, got %d", len(words2))
	}
}

func TestUpdateWord_ChangesZhText(t *testing.T) {
	s := openTestDB(t)
	id := seedWord(t, s, "你好", "nǐ hǎo", []string{"hello"})
	err := s.UpdateWord(context.Background(), int64(2), id, models.UpdateWordRequest{
		ZhText:       "妳好",
		Pinyin:       "nǐ hǎo",
		Translations: map[string][]string{"en": {"hello (female)"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	wd, _ := s.GetWordByID(context.Background(), int64(2), id)
	if wd.ZhText != "妳好" {
		t.Errorf("ZhText: want 妳好, got %q", wd.ZhText)
	}
	if len(wd.Translations["en"]) != 1 || wd.Translations["en"][0] != "hello (female)" {
		t.Errorf("Translations[en]: want [hello (female)], got %v", wd.Translations["en"])
	}
}

func TestUpdateWord_NotFound(t *testing.T) {
	s := openTestDB(t)
	err := s.UpdateWord(context.Background(), int64(2), 9999, models.UpdateWordRequest{
		ZhText:       "test",
		Translations: map[string][]string{"en": {"test"}},
	})
	if err == nil {
		t.Error("expected error for unknown id")
	}
}

func TestDeleteWord_Removes(t *testing.T) {
	s := openTestDB(t)
	id := seedWord(t, s, "你好", "nǐ hǎo", []string{"hello"})
	if err := s.DeleteWord(context.Background(), int64(2), id); err != nil {
		t.Fatal(err)
	}
	wd, _ := s.GetWordByID(context.Background(), int64(2), id)
	if wd != nil {
		t.Error("word should be gone after delete")
	}
}

func TestDeleteWord_NotFound(t *testing.T) {
	s := openTestDB(t)
	err := s.DeleteWord(context.Background(), int64(2), 9999)
	if err == nil {
		t.Error("expected error when deleting non-existent word")
	}
}

func TestAddTranslation_AddsNewEN(t *testing.T) {
	s := openTestDB(t)
	id := seedWord(t, s, "你好", "nǐ hǎo", []string{"hello"})
	if err := s.AddTranslation(context.Background(), int64(2), id, "en", "hi"); err != nil {
		t.Fatal(err)
	}
	wd, _ := s.GetWordByID(context.Background(), int64(2), id)
	found := false
	for _, e := range wd.Translations["en"] {
		if e == "hi" {
			found = true
		}
	}
	if !found {
		t.Errorf("expected 'hi' in Translations[en], got %v", wd.Translations["en"])
	}
}

func TestAddTranslation_Idempotent(t *testing.T) {
	s := openTestDB(t)
	id := seedWord(t, s, "你好", "nǐ hǎo", []string{"hello"})
	s.AddTranslation(context.Background(), int64(2), id, "en", "hi")
	s.AddTranslation(context.Background(), int64(2), id, "en", "hi") // second call is no-op
	wd, _ := s.GetWordByID(context.Background(), int64(2), id)
	count := 0
	for _, e := range wd.Translations["en"] {
		if e == "hi" {
			count++
		}
	}
	if count != 1 {
		t.Errorf("expected 'hi' to appear exactly once, got %d", count)
	}
}

func TestAddTranslation_NotFound(t *testing.T) {
	s := openTestDB(t)
	err := s.AddTranslation(context.Background(), int64(2), 9999, "en", "hello")
	if err == nil {
		t.Error("expected error for unknown zh word id")
	}
}

func TestGetNextCard_NilWhenEmpty(t *testing.T) {
	s := openTestDB(t)
	w, p, _, err := s.GetNextCard(context.Background(), int64(2), nil, "", true, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	if w != nil || p != nil {
		t.Error("expected nil word and progress when DB is empty")
	}
}

func TestGetNextCard_ReturnsZhWord(t *testing.T) {
	s := openTestDB(t)
	seedWord(t, s, "你好", "nǐ hǎo", []string{"hello"})
	w, p, _, err := s.GetNextCard(context.Background(), int64(2), nil, "", true, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	if w == nil {
		t.Fatal("expected a word, got nil")
	}
	if w.Language != "zh" {
		t.Errorf("GetNextCard should always return zh words, got language=%q", w.Language)
	}
	if p == nil {
		t.Error("expected progress, got nil")
	}
}

func TestGetNextCard_DoesNotStampFirstSeenDate(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	id := seedWord(t, s, "你好", "nǐ hǎo", []string{"hello"})

	// GetNextCard should return the word but NOT set first_seen_at.
	w, _, _, err := s.GetNextCard(ctx, int64(2), nil, "", true, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	if w == nil || w.ID != id {
		t.Fatalf("expected word id=%d, got %v", id, w)
	}

	var firstSeen *string
	s.db.QueryRowContext(ctx, `SELECT first_seen_at FROM sm2_progress WHERE word_id = ?`, id).Scan(&firstSeen)
	if firstSeen != nil {
		t.Errorf("GetNextCard should not set first_seen_at, but got %q", *firstSeen)
	}
}

func TestGetNextCard_MostOverduFirst(t *testing.T) {
	s := openTestDB(t)
	// Use words absent from the (now auto-imported, see issue #340) bundled
	// word_frequency list — "一"/"二" would otherwise be picked by frequency
	// rank regardless of due_date, since unseen-word ordering prefers a lower
	// frequency rank over due_date (see TestGetNextCard_FrequencyRankTiebreak).
	// This test is specifically about the due_date fallback when neither
	// candidate has a frequency ranking.
	id1 := seedWord(t, s, "罕见词甲", "", []string{"rare word a"})
	id2 := seedWord(t, s, "罕见词乙", "", []string{"rare word b"})

	// Set id2's due_date far in the past so it's more overdue
	ctx := context.Background()
	past := time.Now().UTC().Add(-48 * time.Hour).Format("2006-01-02 15:04:05")
	s.db.ExecContext(ctx, `UPDATE sm2_progress SET due_date = ? WHERE word_id = ?`, past, id2)
	_ = id1

	w, _, _, err := s.GetNextCard(ctx, int64(2), nil, "", true, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	if w.ID != id2 {
		t.Errorf("expected most-overdue word (id=%d), got id=%d", id2, w.ID)
	}
}

// TestGetNextCard_SkipsNewWordAlreadyKnownAsComponent covers issue #448: a
// single-character zh word must not get its own "new word" introduction when
// the same character is already an introduced (known) component for this
// user. The word should be silently promoted to "seen" (so it still enters
// normal review rotation via first_seen_at) rather than being dropped from
// candidate selection or shown as new.
func TestGetNextCard_SkipsNewWordAlreadyKnownAsComponent(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	seedHanziDef(t, s, "口", "mouth")
	idKnownAsComponent := seedWord(t, s, "口", "kǒu", []string{"mouth"})

	// "口" is already an introduced (known) component for this user.
	s.InsertComponentProgressForTest(ctx, int64(2), "口", time.Now().Add(-time.Hour))
	s.SetComponentSeenForTest(ctx, int64(2), "口")

	idOther := seedWord(t, s, "二", "èr", []string{"two"})

	w, _, _, err := s.GetNextCard(ctx, int64(2), nil, "", true, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	if w == nil || w.ID != idOther {
		t.Fatalf("expected the other unseen word (id=%d) to be introduced instead, got %v", idOther, w)
	}

	// The colliding word must not simply vanish from training — it should be
	// promoted to "seen" so it still enters the normal due-review rotation.
	var firstSeen sql.NullString
	if err := s.db.QueryRowContext(ctx,
		`SELECT first_seen_at FROM sm2_progress WHERE word_id = ?`, idKnownAsComponent).Scan(&firstSeen); err != nil {
		t.Fatal(err)
	}
	if !firstSeen.Valid {
		t.Error("expected first_seen_at to be set for the word colliding with a known component, got NULL")
	}
}

// TestGetNextCard_KnownComponentBackfillRespectsTags makes sure the issue #448
// backfill only promotes single-character words of the active tags. A word of
// an inactive tag stays unseen until the user trains that tag.
func TestGetNextCard_KnownComponentBackfillRespectsTags(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	seedHanziDef(t, s, "口", "mouth")
	idInactive := seedWordWithTags(t, s, "口", "kǒu", []string{"mouth"}, []string{"hsk2-6"})
	s.InsertComponentProgressForTest(ctx, int64(2), "口", time.Now().Add(-time.Hour))
	s.SetComponentSeenForTest(ctx, int64(2), "口")
	seedWordWithTags(t, s, "二", "èr", []string{"two"}, []string{"hsk2-1"})

	if _, _, _, err := s.GetNextCard(ctx, int64(2), []string{"hsk2-1"}, "", true, nil, true); err != nil {
		t.Fatal(err)
	}
	var firstSeen sql.NullString
	if err := s.db.QueryRowContext(ctx,
		`SELECT first_seen_at FROM sm2_progress WHERE word_id = ?`, idInactive).Scan(&firstSeen); err != nil {
		t.Fatal(err)
	}
	if firstSeen.Valid {
		t.Error("word of an inactive tag was marked as seen")
	}

	if _, _, _, err := s.GetNextCard(ctx, int64(2), []string{"hsk2-6"}, "", true, nil, true); err != nil {
		t.Fatal(err)
	}
	if err := s.db.QueryRowContext(ctx,
		`SELECT first_seen_at FROM sm2_progress WHERE word_id = ?`, idInactive).Scan(&firstSeen); err != nil {
		t.Fatal(err)
	}
	if !firstSeen.Valid {
		t.Error("word of the active tag should be marked as seen without the new-word screen")
	}
}

func TestGetNextCard_DailyNewWordLimit(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()

	// Seed 3 words; none have been seen yet (first_seen_at IS NULL).
	id1 := seedWord(t, s, "一", "", []string{"one"})
	seedWord(t, s, "二", "", []string{"two"})
	seedWord(t, s, "三", "", []string{"three"})

	// Simulate having already introduced 1 word today by stamping its first_seen_at.
	s.db.ExecContext(ctx, `UPDATE sm2_progress SET first_seen_at = date('now') WHERE word_id = ?`, id1)

	// With a cap of 1 the daily cap is reached; only id1 (already introduced) should be returned.
	w, err := nextPacedCard(ctx, s, int64(2), nil, nil, func(st *models.UserSettings) { st.MaxNewWordsPerDay = 1 })
	if err != nil {
		t.Fatal(err)
	}
	if w == nil {
		t.Fatal("expected a card even when new-word cap is reached")
	}
	if w.ID != id1 {
		t.Errorf("expected already-seen word (id=%d) when cap is reached, got id=%d", id1, w.ID)
	}

	// With a cap of 5 new words are still allowed; any of the three words may be returned.
	w2, err := nextPacedCard(ctx, s, int64(2), nil, nil, func(st *models.UserSettings) { st.MaxNewWordsPerDay = 5 })
	if err != nil {
		t.Fatal(err)
	}
	if w2 == nil {
		t.Fatal("expected a card when cap is not yet reached")
	}
}

func TestGetNextCard_SkipNewExcludesUnseenWords(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()

	// id1: already introduced (first_seen_at set).
	id1 := seedWord(t, s, "一", "", []string{"one"})
	s.db.ExecContext(ctx, `UPDATE sm2_progress SET first_seen_at = date('now') WHERE word_id = ?`, id1)

	// id2: never presented (first_seen_at IS NULL).
	seedWord(t, s, "二", "", []string{"two"})

	// With skipNew=true, only the already-seen word should be returned.
	w, _, _, err := s.GetNextCard(ctx, int64(2), nil, "", false, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	if w == nil {
		t.Fatal("expected the already-seen word to be returned")
	}
	if w.ID != id1 {
		t.Errorf("expected already-seen word (id=%d), got id=%d", id1, w.ID)
	}
}

func TestGetNextCard_BlocksUnseenWhenLearningWordsExist(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()

	// idLearning: already seen today, still in learning phase (learning_new_word=1).
	idLearning := seedWord(t, s, "一", "", []string{"one"})
	s.db.ExecContext(ctx,
		`UPDATE sm2_progress SET first_seen_at = date('now'), learning_new_word = 1 WHERE word_id = ?`,
		idLearning)

	// idUnseen: never presented (first_seen_at IS NULL).
	seedWord(t, s, "二", "", []string{"two"})

	// Even though the daily cap (100) is not reached, the unseen word must not
	// be returned while a learning word exists.
	w, _, _, err := s.GetNextCard(ctx, int64(2), nil, "", true, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	if w == nil {
		t.Fatal("expected a card to be returned")
	}
	if w.ID != idLearning {
		t.Errorf("expected learning word (id=%d), got id=%d — unseen word was returned while learning words existed", idLearning, w.ID)
	}
}

func TestGetNextCard_LearningWordOutsideTagFilterDoesNotBlockUnseen(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()

	// A learning-phase word tagged "other" — outside the active tag filter.
	idOther := seedWordWithTags(t, s, "一", "", []string{"one"}, []string{"other"})
	s.db.ExecContext(ctx,
		`UPDATE sm2_progress SET first_seen_at = date('now'), learning_new_word = 1 WHERE word_id = ?`,
		idOther)

	// An unseen word tagged "active" — matches the session tag filter.
	idActive := seedWordWithTags(t, s, "二", "", []string{"two"}, []string{"active"})

	// With the "active" tag filter, the learning word (tagged "other") must not
	// block the unseen word from being returned.
	w, _, _, err := s.GetNextCard(ctx, int64(2), []string{"active"}, "", true, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	if w == nil {
		t.Fatal("expected the unseen active-tagged word to be returned")
	}
	if w.ID != idActive {
		t.Errorf("expected unseen word (id=%d), got id=%d — learning word outside tag filter should not block new introductions", idActive, w.ID)
	}
}

func TestGetNextCard_BaselineNewBucket_OutsideTagFilterDoesNotBlockUnseen(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()

	// A word in the New bucket (learning_new_word=1, first_seen_at set) tagged
	// "hsk4" — a tag the user is not currently training.
	idHSK4 := seedWordWithTags(t, s, "水", "", []string{"water"}, []string{"hsk4"})
	if err := s.AcknowledgeWord(ctx, int64(2), idHSK4); err != nil {
		t.Fatal(err)
	}

	// An unseen word tagged "active" — matches the session tag filter.
	idActive := seedWordWithTags(t, s, "火", "", []string{"fire"}, []string{"active"})

	// The New-bucket baseline threshold is 1. The only New-bucket word is
	// tagged "hsk4", outside the "active" tag filter, so it must not count
	// against this session's cap.
	gates := func(st *models.UserSettings) { st.BaselineNewBucketEnabled, st.BaselineNewBucketValue = true, 1 }
	w, err := nextPacedCard(ctx, s, int64(2), []string{"active"}, nil, gates)
	if err != nil {
		t.Fatal(err)
	}
	if w == nil {
		t.Fatal("expected the unseen active-tagged word to be returned")
	}
	if w.ID != idActive {
		t.Errorf("expected unseen word (id=%d), got id=%d — new-bucket word outside tag filter should not block new introductions", idActive, w.ID)
	}
}

func TestGetTranslationsForWord_EN(t *testing.T) {
	s := openTestDB(t)
	id := seedWord(t, s, "你好", "nǐ hǎo", []string{"hello", "hi"})
	words, err := s.GetTranslationsForWord(context.Background(), id, "en")
	if err != nil {
		t.Fatal(err)
	}
	if len(words) != 2 {
		t.Errorf("expected 2 EN translations, got %d", len(words))
	}
}

func TestGetTranslationCandidatesForWord(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	id := seedWord(t, s, "你好", "nǐ hǎo", []string{"hello"})

	candidates, err := s.GetTranslationCandidatesForWord(ctx, id, "en")
	if err != nil {
		t.Fatal(err)
	}
	if len(candidates) != 1 {
		t.Fatalf("expected 1 candidate, got %d", len(candidates))
	}
	c := candidates[0]
	if c.Text != "hello" {
		t.Errorf("Text = %q, want %q", c.Text, "hello")
	}
	if c.Source != "user" {
		t.Errorf("Source = %q, want %q", c.Source, "user")
	}
	if c.Rank == nil || *c.Rank != 0 {
		t.Errorf("Rank = %v, want pointer to 0", c.Rank)
	}
}

func TestGetTranslationsForWord_EmptyWhenNone(t *testing.T) {
	s := openTestDB(t)
	// Manually insert a zh word with no en links
	s.db.Exec(`INSERT INTO words (text, language) VALUES ('孤独', 'zh')`)
	var id int64
	s.db.QueryRow(`SELECT id FROM words WHERE text='孤独'`).Scan(&id)

	words, err := s.GetTranslationsForWord(context.Background(), id, "en")
	if err != nil {
		t.Fatal(err)
	}
	if len(words) != 0 {
		t.Errorf("expected 0 translations, got %d", len(words))
	}
}

func TestCreateWord_WithTags(t *testing.T) {
	s := openTestDB(t)
	id := seedWordWithTags(t, s, "你好", "nǐ hǎo", []string{"hello"}, []string{"greetings", "HSK1"})
	wd, err := s.GetWordByID(context.Background(), int64(2), id)
	if err != nil {
		t.Fatal(err)
	}
	if len(wd.Tags) != 2 {
		t.Fatalf("expected 2 tags, got %d: %v", len(wd.Tags), wd.Tags)
	}
	if wd.Tags[0] != "HSK1" || wd.Tags[1] != "greetings" {
		t.Errorf("tags should be sorted alphabetically, got %v", wd.Tags)
	}
}

func TestUpdateWord_ReplacesTags(t *testing.T) {
	s := openTestDB(t)
	id := seedWordWithTags(t, s, "你好", "nǐ hǎo", []string{"hello"}, []string{"old-tag"})
	err := s.UpdateWord(context.Background(), int64(2), id, models.UpdateWordRequest{
		ZhText:       "你好",
		Pinyin:       "nǐ hǎo",
		Translations: map[string][]string{"en": {"hello"}},
		Tags:         []string{"new-tag"},
	})
	if err != nil {
		t.Fatal(err)
	}
	wd, _ := s.GetWordByID(context.Background(), int64(2), id)
	if len(wd.Tags) != 1 || wd.Tags[0] != "new-tag" {
		t.Errorf("expected [new-tag], got %v", wd.Tags)
	}
	tags, _ := s.GetAllTags(context.Background(), int64(2))
	for _, tg := range tags {
		if tg == "old-tag" {
			t.Error("orphan tag 'old-tag' should have been cleaned up")
		}
	}
}

func TestGetWords_FilterByTag(t *testing.T) {
	s := openTestDB(t)
	seedWordWithTags(t, s, "你好", "nǐ hǎo", []string{"hello"}, []string{"greetings"})
	seedWordWithTags(t, s, "吃饭", "chī fàn", []string{"eat"}, []string{"food"})
	seedWordWithTags(t, s, "谢谢", "xiè xiè", []string{"thanks"}, []string{"greetings"})

	words, total, err := s.GetWords(context.Background(), int64(2), WordFilter{Tags: []string{"greetings"}}, 1, 20)
	if err != nil {
		t.Fatal(err)
	}
	if total != 2 {
		t.Errorf("tag filter: want 2, got %d", total)
	}
	if len(words) != 2 {
		t.Errorf("tag filter: want 2 words, got %d", len(words))
	}
}

func TestGetWords_FilterByMultipleTags_OR(t *testing.T) {
	s := openTestDB(t)
	seedWordWithTags(t, s, "你好", "", []string{"hello"}, []string{"greetings"})
	seedWordWithTags(t, s, "吃饭", "", []string{"eat"}, []string{"food"})
	seedWordWithTags(t, s, "书", "", []string{"book"}, []string{"school"})

	words, total, err := s.GetWords(context.Background(), int64(2), WordFilter{Tags: []string{"greetings", "food"}}, 1, 20)
	if err != nil {
		t.Fatal(err)
	}
	if total != 2 {
		t.Errorf("multi-tag OR filter: want 2, got %d", total)
	}
	if len(words) != 2 {
		t.Errorf("multi-tag OR filter: want 2 words, got %d", len(words))
	}
}

func TestGetNextCard_DoesNotReturnFutureCards(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()

	id := seedWord(t, s, "一", "", []string{"one"})

	// Mark the word as seen (first_seen_at set) and place its due_date
	// 2 days in the future — it should NOT be returned by GetNextCard.
	future := time.Now().UTC().Add(48 * time.Hour).Format("2006-01-02 15:04:05")
	s.db.ExecContext(ctx, `UPDATE sm2_progress SET due_date = ?, first_seen_at = date('now') WHERE word_id = ?`, future, id)

	w, _, _, err := s.GetNextCard(ctx, int64(2), nil, "", true, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	if w != nil {
		t.Errorf("expected nil for a card due in the future (id=%d), but got id=%d", id, w.ID)
	}
}

func TestGetNextCard_ReturnsTodayNotYetOverdue(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()

	id := seedWord(t, s, "一", "", []string{"one"})

	// Place due_date 5 minutes from now (today but not yet overdue).
	soon := time.Now().UTC().Add(5 * time.Minute).Format("2006-01-02 15:04:05")
	s.db.ExecContext(ctx, `UPDATE sm2_progress SET due_date = ?, first_seen_at = date('now') WHERE word_id = ?`, soon, id)

	w, _, _, err := s.GetNextCard(ctx, int64(2), nil, "", true, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	if w == nil {
		t.Fatal("expected a card due today (in 5 min) to be returned")
	}
	if w.ID != id {
		t.Errorf("expected word id=%d, got id=%d", id, w.ID)
	}
}

func TestGetNextCard_FilterByTag(t *testing.T) {
	s := openTestDB(t)
	seedWordWithTags(t, s, "你好", "", []string{"hello"}, []string{"greetings"})
	id2 := seedWordWithTags(t, s, "吃饭", "", []string{"eat"}, []string{"food"})

	w, _, _, err := s.GetNextCard(context.Background(), int64(2), []string{"food"}, "", true, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	if w == nil {
		t.Fatal("expected a card")
	}
	if w.ID != id2 {
		t.Errorf("expected food-tagged word (id=%d), got id=%d", id2, w.ID)
	}
}

func TestGetNextCard_NoMatchingTag_ReturnsNil(t *testing.T) {
	s := openTestDB(t)
	seedWordWithTags(t, s, "你好", "", []string{"hello"}, []string{"greetings"})

	w, _, _, err := s.GetNextCard(context.Background(), int64(2), []string{"nonexistent"}, "", true, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	if w != nil {
		t.Error("expected nil when no words match tag filter")
	}
}

func TestGetNextCard_ExcludeIDs_SkipsWhenOthersAvailable(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()

	idA := seedWord(t, s, "一", "", []string{"one"})
	idB := seedWord(t, s, "二", "", []string{"two"})
	// Both words are seeded with due_date = now (unseen); make them seen and due.
	past := time.Now().UTC().Add(-1 * time.Hour).Format("2006-01-02 15:04:05")
	s.db.ExecContext(ctx, `UPDATE sm2_progress SET due_date = ?, first_seen_at = date('now'), total_attempts = 1 WHERE word_id IN (?, ?)`, past, idA, idB)

	// Excluding idA should return idB.
	w, _, _, err := s.GetNextCard(ctx, int64(2), nil, "", true, []int64{idA}, true)
	if err != nil {
		t.Fatal(err)
	}
	if w == nil {
		t.Fatal("expected a word, got nil")
	}
	if w.ID != idB {
		t.Errorf("expected excluded word to be skipped: want id=%d, got id=%d", idB, w.ID)
	}
}

func TestGetNextCard_ExcludeIDs_FallsBackToExcludedWhenNoOthers(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()

	idA := seedWord(t, s, "一", "", []string{"one"})
	past := time.Now().UTC().Add(-1 * time.Hour).Format("2006-01-02 15:04:05")
	s.db.ExecContext(ctx, `UPDATE sm2_progress SET due_date = ?, first_seen_at = date('now'), total_attempts = 1 WHERE word_id = ?`, past, idA)

	// With only one word, excluding it must still return it (no other option).
	w, _, _, err := s.GetNextCard(ctx, int64(2), nil, "", true, []int64{idA}, true)
	if err != nil {
		t.Fatal(err)
	}
	if w == nil {
		t.Fatal("expected fallback to excluded word, got nil")
	}
	if w.ID != idA {
		t.Errorf("expected fallback to excluded word id=%d, got id=%d", idA, w.ID)
	}
}

// TestGetNextCard_ExcludeIDs_PrefersFarFutureOverExcluded reproduces a bug where
// a non-excluded word due beyond today's bound was skipped in favor of repeating
// an excluded word, because the final fallback tier dropped the exclusion filter
// but kept the todayBound restriction.
func TestGetNextCard_ExcludeIDs_PrefersFarFutureOverExcluded(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()

	idA := seedWord(t, s, "一", "", []string{"one"})
	idB := seedWord(t, s, "二", "", []string{"two"})
	idC := seedWord(t, s, "三", "", []string{"three"})

	past := time.Now().UTC().Add(-1 * time.Hour).Format("2006-01-02 15:04:05")
	farFuture := time.Now().UTC().Add(30 * 24 * time.Hour).Format("2006-01-02 15:04:05")
	if _, err := s.db.ExecContext(ctx,
		`UPDATE sm2_progress SET due_date = ?, first_seen_at = date('now'), total_attempts = 1 WHERE word_id IN (?, ?)`,
		past, idA, idB); err != nil {
		t.Fatal(err)
	}
	// idC was answered correctly and its interval pushed it weeks into the future.
	if _, err := s.db.ExecContext(ctx,
		`UPDATE sm2_progress SET due_date = ?, first_seen_at = date('now'), total_attempts = 1 WHERE word_id = ?`,
		farFuture, idC); err != nil {
		t.Fatal(err)
	}

	// Excluding idA and idB should still return idC rather than repeating an
	// excluded word, even though idC's due_date is beyond today's bound.
	w, _, _, err := s.GetNextCard(ctx, int64(2), nil, "", true, []int64{idA, idB}, true)
	if err != nil {
		t.Fatal(err)
	}
	if w == nil {
		t.Fatal("expected a word, got nil")
	}
	if w.ID != idC {
		t.Errorf("expected non-excluded far-future word to win over excluded words: want id=%d, got id=%d", idC, w.ID)
	}
}

// TestGetNextCard_SessionExtension_FlagsFutureCardAsExtended reproduces the
// due_today display bug (#186): when the only due-today card is excluded to
// avoid immediate repetition, GetNextCard widens the search beyond today and
// serves a genuinely non-due future card. Callers must be told this happened
// (via the extended return value) so the displayed due-today count can be
// corrected to match what the user will actually be asked.
func TestGetNextCard_SessionExtension_FlagsFutureCardAsExtended(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()

	idA := seedWord(t, s, "一", "", []string{"one"}) // due today, will be excluded
	idB := seedWord(t, s, "二", "", []string{"two"}) // due in the far future

	past := time.Now().UTC().Add(-1 * time.Hour).Format("2006-01-02 15:04:05")
	farFuture := time.Now().UTC().Add(30 * 24 * time.Hour).Format("2006-01-02 15:04:05")
	if _, err := s.db.ExecContext(ctx,
		`UPDATE sm2_progress SET due_date = ?, first_seen_at = date('now'), total_attempts = 1 WHERE word_id = ?`,
		past, idA); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx,
		`UPDATE sm2_progress SET due_date = ?, first_seen_at = date('now'), total_attempts = 1 WHERE word_id = ?`,
		farFuture, idB); err != nil {
		t.Fatal(err)
	}

	// idA is the only due-today card but it is excluded (just answered) — with
	// session extension allowed, GetNextCard must fall back to idB and report
	// extended=true so the frontend can inflate its due-today display by 1.
	w, _, extended, err := s.GetNextCard(ctx, int64(2), nil, "", true, []int64{idA}, true)
	if err != nil {
		t.Fatal(err)
	}
	if w == nil {
		t.Fatal("expected a word, got nil")
	}
	if w.ID != idB {
		t.Errorf("expected the non-due future word: want id=%d, got id=%d", idB, w.ID)
	}
	if !extended {
		t.Error("expected extended=true when a non-due card was served to avoid repetition")
	}
}

// TestGetNextCard_SessionExtensionDisabled_NeverServesFutureCard verifies the
// new user setting: when allowSessionExtension=false, GetNextCard must never
// widen beyond today's due-date bound. It should repeat the excluded (but
// genuinely due) word rather than serve a not-yet-due word.
func TestGetNextCard_SessionExtensionDisabled_NeverServesFutureCard(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()

	idA := seedWord(t, s, "一", "", []string{"one"}) // due today, will be excluded
	idB := seedWord(t, s, "二", "", []string{"two"}) // due in the far future

	past := time.Now().UTC().Add(-1 * time.Hour).Format("2006-01-02 15:04:05")
	farFuture := time.Now().UTC().Add(30 * 24 * time.Hour).Format("2006-01-02 15:04:05")
	if _, err := s.db.ExecContext(ctx,
		`UPDATE sm2_progress SET due_date = ?, first_seen_at = date('now'), total_attempts = 1 WHERE word_id = ?`,
		past, idA); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx,
		`UPDATE sm2_progress SET due_date = ?, first_seen_at = date('now'), total_attempts = 1 WHERE word_id = ?`,
		farFuture, idB); err != nil {
		t.Fatal(err)
	}

	w, _, extended, err := s.GetNextCard(ctx, int64(2), nil, "", true, []int64{idA}, false)
	if err != nil {
		t.Fatal(err)
	}
	if w == nil {
		t.Fatal("expected a word, got nil")
	}
	if w.ID != idA {
		t.Errorf("expected the genuinely due-today word to repeat rather than pulling in a future word: want id=%d, got id=%d", idA, w.ID)
	}
	if extended {
		t.Error("expected extended=false when session extension is disabled")
	}
}

// A user must not be able to attach a translation to another user's word.
func TestAddTranslation_UserIsolation(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()

	// User 3 owns a word.
	user3ID, err := s.CreateUser(ctx, "user3@example.com", "hash", "tok-u3", time.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	victimID, err := s.CreateWord(ctx, user3ID, models.CreateWordRequest{
		ZhText: "再见", Translations: map[string][]string{"en": {"goodbye"}},
	})
	if err != nil {
		t.Fatal(err)
	}

	// User 2 (created by openTestDB) tries to attach a translation to user 3's word.
	err = s.AddTranslation(ctx, int64(2), victimID, "en", "intruder")
	if err == nil {
		t.Fatal("expected AddTranslation to reject a word the caller does not own")
	}

	// User 3's word must be untouched.
	wd, err := s.GetWordByID(ctx, user3ID, victimID)
	if err != nil {
		t.Fatal(err)
	}
	for _, txt := range wd.Translations["en"] {
		if txt == "intruder" {
			t.Errorf("victim word gained an unauthorized translation: %v", wd.Translations["en"])
		}
	}
}

func TestGetNextCard_BaselineStruggling_BlocksNewWords(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	userID := int64(2)

	// Create a seen word and put it in the struggling bucket:
	// learning_new_word=0, total_attempts=5, total_correct=1 → accuracy=20%
	wordID, err := s.CreateWord(ctx, userID, models.CreateWordRequest{
		ZhText: "水", Translations: map[string][]string{"en": {"water"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx,
		`UPDATE sm2_progress SET first_seen_at = date('now'), learning_new_word = 0,
		 total_attempts = 5, total_correct = 1, due_date = CURRENT_TIMESTAMP
		 WHERE word_id = ?`, wordID); err != nil {
		t.Fatal(err)
	}

	// Create an unseen word.
	if _, err := s.CreateWord(ctx, userID, models.CreateWordRequest{
		ZhText: "火", Translations: map[string][]string{"en": {"fire"}},
	}); err != nil {
		t.Fatal(err)
	}

	// Struggling count is 1; threshold is 1 (the max allowed) → new word still introducible.
	gates := func(st *models.UserSettings) { st.BaselineStrugglingEnabled, st.BaselineStrugglingValue = true, 1 }
	w, err := nextPacedCard(ctx, s, userID, nil, nil, gates)
	if err != nil {
		t.Fatal(err)
	}
	if w == nil || w.Text != "火" {
		t.Fatalf("at the limit: want 火, got %+v", w)
	}

	// Struggling count is 1; threshold is 0 → block new words.
	gates = func(st *models.UserSettings) { st.BaselineStrugglingEnabled, st.BaselineStrugglingValue = true, 0 }
	w, err = nextPacedCard(ctx, s, userID, nil, nil, gates)
	if err != nil {
		t.Fatal(err)
	}
	// The unseen word should be blocked; GetNextCard returns the seen struggling word instead.
	if w == nil {
		t.Fatal("expected a word, got nil")
	}
	if w.Text == "火" {
		t.Error("baseline struggling should have blocked the unseen word 火")
	}
}

func TestGetNextCard_BaselineDueToday_BlocksNewWords(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	userID := int64(2)

	// Create and acknowledge a seen word so there is 1 due word today.
	wordID, err := s.CreateWord(ctx, userID, models.CreateWordRequest{
		ZhText: "水", Translations: map[string][]string{"en": {"water"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AcknowledgeWord(ctx, userID, wordID); err != nil {
		t.Fatal(err)
	}

	// Create an unseen word.
	if _, err := s.CreateWord(ctx, userID, models.CreateWordRequest{
		ZhText: "火", Translations: map[string][]string{"en": {"fire"}},
	}); err != nil {
		t.Fatal(err)
	}

	// Threshold is 0 — due_at_day_start (1) > 0 → block new words.
	gates := func(st *models.UserSettings) { st.BaselineDueTodayEnabled, st.BaselineDueTodayValue = true, 0 }
	w, err := nextPacedCard(ctx, s, userID, nil, nil, gates)
	if err != nil {
		t.Fatal(err)
	}
	if w != nil && w.Text == "火" {
		t.Error("baseline due-today should have blocked the unseen word 火")
	}
}

// Regression: the due-today gate must also block new words when no New-bucket
// card is due, i.e. the only due word has already graduated.
func TestGetNextCard_BaselineDueToday_BlocksNewWordsWithGraduatedDueWord(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	userID := int64(2)

	wordID, err := s.CreateWord(ctx, userID, models.CreateWordRequest{
		ZhText: "水", Translations: map[string][]string{"en": {"water"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`UPDATE sm2_progress
		SET first_seen_at = datetime('now', '-5 days'), learning_new_word = 0,
		    total_attempts = 5, total_correct = 5, due_date = datetime('now', '-1 hour')
		WHERE word_id = ?`, wordID); err != nil {
		t.Fatal(err)
	}

	if _, err := s.CreateWord(ctx, userID, models.CreateWordRequest{
		ZhText: "火", Translations: map[string][]string{"en": {"fire"}},
	}); err != nil {
		t.Fatal(err)
	}

	// due_at_day_start (1) is at the threshold (1, the max allowed) → new word still introducible.
	gates := func(st *models.UserSettings) { st.BaselineDueTodayEnabled, st.BaselineDueTodayValue = true, 1 }
	w, err := nextPacedCard(ctx, s, userID, nil, nil, gates)
	if err != nil {
		t.Fatal(err)
	}
	if w == nil || w.Text != "火" {
		t.Fatalf("at the limit: want 火, got %+v", w)
	}

	// Threshold 0 → block new words.
	gates = func(st *models.UserSettings) { st.BaselineDueTodayEnabled, st.BaselineDueTodayValue = true, 0 }
	w, err = nextPacedCard(ctx, s, userID, nil, nil, gates)
	if err != nil {
		t.Fatal(err)
	}
	if w == nil {
		t.Fatal("expected the due word 水, got nil")
	}
	if w.Text != "水" {
		t.Errorf("baseline due-today should have blocked the unseen word, got %q", w.Text)
	}
}

func TestGetNextCard_BaselineNewBucket_BlocksNewWords(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	userID := int64(2)

	// Create and acknowledge a word so it lands in the New bucket:
	// learning_new_word=1, first_seen_at IS NOT NULL.
	wordID, err := s.CreateWord(ctx, userID, models.CreateWordRequest{
		ZhText: "水", Translations: map[string][]string{"en": {"water"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AcknowledgeWord(ctx, userID, wordID); err != nil {
		t.Fatal(err)
	}

	// Create an unseen word (first_seen_at IS NULL).
	if _, err := s.CreateWord(ctx, userID, models.CreateWordRequest{
		ZhText: "火", Translations: map[string][]string{"en": {"fire"}},
	}); err != nil {
		t.Fatal(err)
	}

	// New-bucket count is 1; threshold is 0 → block new words.
	gates := func(st *models.UserSettings) { st.BaselineNewBucketEnabled, st.BaselineNewBucketValue = true, 0 }
	w, err := nextPacedCard(ctx, s, userID, nil, nil, gates)
	if err != nil {
		t.Fatal(err)
	}
	if w == nil {
		t.Fatal("expected a word, got nil")
	}
	if w.Text == "火" {
		t.Error("baseline new-bucket should have blocked the unseen word 火")
	}
}

// TestGetNextCard_BaselineNewBucket_NotYetDueDoesNotBlockNewWords guards
// against issue #398: a new-bucket word whose due_date has been pushed days
// into the future (e.g. by the match-game bug that used to strand words in
// learning_new_word=1 with a real SM2-scale due date) must not count against
// the NewBucketEnabled cap, since it isn't actually reachable today anyway.
// Without this, such a word permanently occupies a "new bucket" slot and
// blocks introduction of genuinely new words until its bogus due date passes.
func TestGetNextCard_BaselineNewBucket_NotYetDueDoesNotBlockNewWords(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	userID := int64(2)

	// Create and acknowledge a word so it lands in the New bucket, then push
	// its due_date days into the future — as if it were stranded there by
	// the match-game bug rather than being freshly introduced today.
	wordID, err := s.CreateWord(ctx, userID, models.CreateWordRequest{
		ZhText: "水", Translations: map[string][]string{"en": {"water"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AcknowledgeWord(ctx, userID, wordID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx,
		`UPDATE sm2_progress SET due_date = datetime('now', '+7 days') WHERE word_id = ?`, wordID); err != nil {
		t.Fatal(err)
	}

	// Create an unseen word.
	if _, err := s.CreateWord(ctx, userID, models.CreateWordRequest{
		ZhText: "火", Translations: map[string][]string{"en": {"fire"}},
	}); err != nil {
		t.Fatal(err)
	}

	// New-bucket count would be 1 with threshold 1 — but the stuck word isn't
	// due today, so it shouldn't count, and the unseen word should still show.
	gates := func(st *models.UserSettings) { st.BaselineNewBucketEnabled, st.BaselineNewBucketValue = true, 1 }
	w, err := nextPacedCard(ctx, s, userID, nil, nil, gates)
	if err != nil {
		t.Fatal(err)
	}
	if w == nil {
		t.Fatal("expected a word, got nil")
	}
	if w.Text != "火" {
		t.Errorf("expected unseen word 火 to still be introducible since the stuck new-bucket word isn't due, got %s", w.Text)
	}
}

func TestGetNextCard_BaselineLearning(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	userID := int64(2)

	// A Learning-bucket word (60% accuracy over 5 attempts), due tomorrow, and one unseen word.
	wordID, err := s.CreateWord(ctx, userID, models.CreateWordRequest{
		ZhText: "水", Translations: map[string][]string{"en": {"water"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx,
		`UPDATE sm2_progress SET first_seen_at = date('now', '-5 days'), learning_new_word = 0,
		 total_attempts = 5, total_correct = 3, due_date = datetime('now', '+1 day')
		 WHERE word_id = ?`, wordID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateWord(ctx, userID, models.CreateWordRequest{
		ZhText: "火", Translations: map[string][]string{"en": {"fire"}},
	}); err != nil {
		t.Fatal(err)
	}

	// Learning count is 1; threshold is 1 (the max allowed) → new word still introducible.
	w, err := nextPacedCard(ctx, s, userID, nil, nil, func(st *models.UserSettings) { st.BaselineLearningEnabled, st.BaselineLearningValue = true, 1 })
	if err != nil {
		t.Fatal(err)
	}
	if w == nil || w.Text != "火" {
		t.Fatalf("at the limit: want 火, got %+v", w)
	}

	// Threshold 0 → new words blocked. Nothing else is due today, so no card is served.
	w, err = nextPacedCard(ctx, s, userID, nil, nil, func(st *models.UserSettings) { st.BaselineLearningEnabled, st.BaselineLearningValue = true, 0 })
	if err != nil {
		t.Fatal(err)
	}
	if w != nil {
		t.Errorf("over the limit: the unseen word 火 must be blocked, got %+v", w)
	}
}

// The threshold is the max allowed: a due New-bucket count equal to it does not
// block new words. The New-bucket word is excluded (as if just answered) so it
// does not win as the most overdue card.
func TestGetNextCard_BaselineNewBucket_AtThreshold_StillShowsNewWord(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	userID := int64(2)

	wordID, err := s.CreateWord(ctx, userID, models.CreateWordRequest{
		ZhText: "水", Translations: map[string][]string{"en": {"water"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AcknowledgeWord(ctx, userID, wordID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx,
		`UPDATE sm2_progress SET due_date = datetime('now', '-1 hour') WHERE word_id = ?`, wordID); err != nil {
		t.Fatal(err)
	}

	if _, err := s.CreateWord(ctx, userID, models.CreateWordRequest{
		ZhText: "火", Translations: map[string][]string{"en": {"fire"}},
	}); err != nil {
		t.Fatal(err)
	}

	// New-bucket count is 1; threshold is 1 → new word still introducible.
	gates := func(st *models.UserSettings) { st.BaselineNewBucketEnabled, st.BaselineNewBucketValue = true, 1 }
	w, err := nextPacedCard(ctx, s, userID, nil, []int64{wordID}, gates)
	if err != nil {
		t.Fatal(err)
	}
	if w == nil || w.Text != "火" {
		t.Fatalf("at the limit: want 火, got %+v", w)
	}

	// Threshold 0 → new words blocked; only the excluded New-bucket word is left.
	gates = func(st *models.UserSettings) { st.BaselineNewBucketEnabled, st.BaselineNewBucketValue = true, 0 }
	w, err = nextPacedCard(ctx, s, userID, nil, []int64{wordID}, gates)
	if err != nil {
		t.Fatal(err)
	}
	if w == nil || w.Text != "水" {
		t.Errorf("over the limit: want 水, got %+v", w)
	}
}

func TestGetNextCard_BaselineNewBucket_BelowThreshold_StillShowsNewWord(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	userID := int64(2)

	// Create and acknowledge a word so it lands in the New bucket, then push its
	// due_date into the future so it doesn't compete as the "most overdue" card
	// (see the learningDue check in GetNextCard) — only its bucket membership matters here.
	wordID, err := s.CreateWord(ctx, userID, models.CreateWordRequest{
		ZhText: "水", Translations: map[string][]string{"en": {"water"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AcknowledgeWord(ctx, userID, wordID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx,
		`UPDATE sm2_progress SET due_date = datetime('now', '+30 days') WHERE word_id = ?`, wordID); err != nil {
		t.Fatal(err)
	}

	// Create an unseen word.
	if _, err := s.CreateWord(ctx, userID, models.CreateWordRequest{
		ZhText: "火", Translations: map[string][]string{"en": {"fire"}},
	}); err != nil {
		t.Fatal(err)
	}

	// New-bucket count is 1; threshold is 3 → new word still introducible.
	gates := func(st *models.UserSettings) { st.BaselineNewBucketEnabled, st.BaselineNewBucketValue = true, 3 }
	w, err := nextPacedCard(ctx, s, userID, nil, nil, gates)
	if err != nil {
		t.Fatal(err)
	}
	if w == nil {
		t.Fatal("expected a word, got nil")
	}
	if w.Text != "火" {
		t.Errorf("expected unseen word 火 to still be introducible below threshold, got %s", w.Text)
	}
}

func TestGetNextCard_Baselines_AllDisabled_StillShowsNewWord(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	userID := int64(2)

	if _, err := s.CreateWord(ctx, userID, models.CreateWordRequest{
		ZhText: "火", Translations: map[string][]string{"en": {"fire"}},
	}); err != nil {
		t.Fatal(err)
	}

	w, err := nextPacedCard(ctx, s, userID, nil, nil, nil) // all gates disabled
	if err != nil {
		t.Fatal(err)
	}
	if w == nil {
		t.Fatal("expected the unseen word to be returned when all gates are disabled")
	}
	if w.Text != "火" {
		t.Errorf("expected 火, got %s", w.Text)
	}
}

func TestGetNextCard_Cooldown_BlocksSecondNewWord(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	userID := int64(2)

	// Seed and acknowledge enough words to be past the new-learner cooldown
	// bypass threshold, so the cooldown baseline actually applies below.
	seedIntroducedWords(t, s, userID, newLearnerCooldownBypassThreshold)

	// Create one more unseen word.
	if _, err := s.CreateWord(ctx, userID, models.CreateWordRequest{
		ZhText: "火", Translations: map[string][]string{"en": {"fire"}},
	}); err != nil {
		t.Fatal(err)
	}

	// With a 60-minute cooldown, the new unseen word should be blocked.
	gates := func(st *models.UserSettings) { st.NewWordCooldownMinutes = 60 }
	w, err := nextPacedCard(ctx, s, userID, nil, nil, gates)
	if err != nil {
		t.Fatal(err)
	}
	if w != nil && w.Text == "火" {
		t.Error("cooldown should have blocked the new unseen word 火")
	}
}

// seedIntroducedWords creates and acknowledges n distinct zh words for userID,
// used to push the account past newLearnerCooldownBypassThreshold in tests.
func seedIntroducedWords(t *testing.T, s *Store, userID int64, n int) {
	t.Helper()
	ctx := context.Background()
	for i := 0; i < n; i++ {
		id, err := s.CreateWord(ctx, userID, models.CreateWordRequest{
			ZhText: fmt.Sprintf("字%d", i), Translations: map[string][]string{"en": {fmt.Sprintf("char%d", i)}},
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := s.AcknowledgeWord(ctx, userID, id); err != nil {
			t.Fatal(err)
		}
	}
}

func TestGetNextCard_Cooldown_BypassedForNewLearner(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	userID := int64(2)

	// Only one introduced word — well under newLearnerCooldownBypassThreshold.
	id1, err := s.CreateWord(ctx, userID, models.CreateWordRequest{
		ZhText: "水", Translations: map[string][]string{"en": {"water"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AcknowledgeWord(ctx, userID, id1); err != nil {
		t.Fatal(err)
	}
	// Push 水's due date into the future so it isn't itself due for review —
	// otherwise GetNextCard would return it regardless of the cooldown baseline,
	// since a due learning card always takes priority over an unseen word.
	if _, err := s.db.ExecContext(ctx,
		`UPDATE sm2_progress SET due_date = datetime('now', '+1 day') WHERE word_id = ?`, id1); err != nil {
		t.Fatal(err)
	}

	// Create a second unseen word.
	if _, err := s.CreateWord(ctx, userID, models.CreateWordRequest{
		ZhText: "火", Translations: map[string][]string{"en": {"fire"}},
	}); err != nil {
		t.Fatal(err)
	}

	// Even with a 60-minute cooldown, a new learner (few introduced words)
	// should not be blocked from seeing the next new word.
	gates := func(st *models.UserSettings) { st.NewWordCooldownMinutes = 60 }
	w, err := nextPacedCard(ctx, s, userID, nil, nil, gates)
	if err != nil {
		t.Fatal(err)
	}
	if w == nil || w.Text != "火" {
		t.Errorf("expected cooldown to be bypassed for a new learner and return 火, got %v", w)
	}
}

func TestGetNextCard_Cooldown_Zero_DoesNotBlock(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	userID := int64(2)

	// Acknowledge a first word.
	id1, err := s.CreateWord(ctx, userID, models.CreateWordRequest{
		ZhText: "水", Translations: map[string][]string{"en": {"water"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AcknowledgeWord(ctx, userID, id1); err != nil {
		t.Fatal(err)
	}

	// Create a second unseen word.
	if _, err := s.CreateWord(ctx, userID, models.CreateWordRequest{
		ZhText: "火", Translations: map[string][]string{"en": {"fire"}},
	}); err != nil {
		t.Fatal(err)
	}

	// CooldownMinutes=0 means disabled — second unseen word should appear.
	gates := func(st *models.UserSettings) { st.NewWordCooldownMinutes = 0 }
	w, err := nextPacedCard(ctx, s, userID, nil, nil, gates)
	if err != nil {
		t.Fatal(err)
	}
	if w == nil {
		t.Fatal("expected a word with cooldown disabled")
	}
}

func TestDeleteWord_CleansOrphanTags(t *testing.T) {
	s := openTestDB(t)
	id := seedWordWithTags(t, s, "你好", "", []string{"hello"}, []string{"unique-tag"})
	if err := s.DeleteWord(context.Background(), int64(2), id); err != nil {
		t.Fatal(err)
	}
	tags, _ := s.GetAllTags(context.Background(), int64(2))
	if len(tags) != 0 {
		t.Errorf("expected no tags after deleting only word, got %v", tags)
	}
}

func TestDeleteWord_SharedTagRetained(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()

	id1 := seedWordWithTags(t, s, "一", "", []string{"one"}, []string{"shared-tag"})
	seedWordWithTags(t, s, "二", "", []string{"two"}, []string{"shared-tag"})

	if err := s.DeleteWord(ctx, int64(2), id1); err != nil {
		t.Fatal(err)
	}

	tags, _ := s.GetAllTags(ctx, int64(2))
	found := false
	for _, tg := range tags {
		if tg == "shared-tag" {
			found = true
		}
	}
	if !found {
		t.Error("shared-tag should be retained when another word still uses it")
	}
}

func TestDeleteWord_CascadesToConfusionPairs(t *testing.T) {
	s := openTestDB(t)
	idA := seedWord(t, s, "鞋", "xié", []string{"Schuh"})
	idB := seedWord(t, s, "书", "shū", []string{"Buch"})

	if err := s.UpsertConfusion(context.Background(), int64(2), idA, idB, "zh_to_transl"); err != nil {
		t.Fatal(err)
	}

	if err := s.DeleteWord(context.Background(), int64(2), idA); err != nil {
		t.Fatal(err)
	}

	items, err := s.GetConfusions(context.Background(), int64(2), time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 0 {
		t.Errorf("confusion_pairs should be cascade-deleted, got %d rows", len(items))
	}
}

func TestMarkWordForReview_SetsFlag(t *testing.T) {
	s := openTestDB(t)
	id := seedWord(t, s, "你好", "nǐ hǎo", []string{"hello"})

	if err := s.MarkWordForReview(context.Background(), int64(2), id); err != nil {
		t.Fatalf("MarkWordForReview: %v", err)
	}

	wd, err := s.GetWordByID(context.Background(), int64(2), id)
	if err != nil {
		t.Fatal(err)
	}
	if !wd.NeedsReview {
		t.Error("expected NeedsReview = true after marking")
	}
}

func TestMarkWordForReview_NotFound(t *testing.T) {
	s := openTestDB(t)
	err := s.MarkWordForReview(context.Background(), int64(2), 9999)
	if err == nil {
		t.Error("expected error for missing word, got nil")
	}
}

func TestClearWordReview_ClearsFlag(t *testing.T) {
	s := openTestDB(t)
	id := seedWord(t, s, "你好", "nǐ hǎo", []string{"hello"})
	if err := s.MarkWordForReview(context.Background(), int64(2), id); err != nil {
		t.Fatal(err)
	}

	if err := s.ClearWordReview(context.Background(), int64(2), id); err != nil {
		t.Fatalf("ClearWordReview: %v", err)
	}

	wd, err := s.GetWordByID(context.Background(), int64(2), id)
	if err != nil {
		t.Fatal(err)
	}
	if wd.NeedsReview {
		t.Error("expected NeedsReview = false after clearing")
	}
}

func TestClearWordReview_NotFound(t *testing.T) {
	s := openTestDB(t)
	err := s.ClearWordReview(context.Background(), int64(2), 9999)
	if !errors.Is(err, sql.ErrNoRows) {
		t.Errorf("want sql.ErrNoRows for missing word, got %v", err)
	}
}

func TestUpdateWord_ClearsReviewFlag(t *testing.T) {
	s := openTestDB(t)
	id := seedWord(t, s, "你好", "nǐ hǎo", []string{"hello"})

	if err := s.MarkWordForReview(context.Background(), int64(2), id); err != nil {
		t.Fatal(err)
	}

	if err := s.UpdateWord(context.Background(), int64(2), id, models.UpdateWordRequest{
		ZhText:       "你好",
		Pinyin:       "nǐ hǎo",
		Translations: map[string][]string{"en": {"hello"}},
	}); err != nil {
		t.Fatalf("UpdateWord: %v", err)
	}

	wd, err := s.GetWordByID(context.Background(), int64(2), id)
	if err != nil {
		t.Fatal(err)
	}
	if wd.NeedsReview {
		t.Error("expected NeedsReview = false after update")
	}
}

func TestGetWords_ReviewOnlyFilter(t *testing.T) {
	s := openTestDB(t)
	id1 := seedWord(t, s, "你好", "nǐ hǎo", []string{"hello"})
	_ = seedWord(t, s, "再见", "zài jiàn", []string{"goodbye"})

	if err := s.MarkWordForReview(context.Background(), int64(2), id1); err != nil {
		t.Fatal(err)
	}

	words, total, err := s.GetWords(context.Background(), int64(2), WordFilter{ReviewOnly: true, SortDir: "desc"}, 1, 20)
	if err != nil {
		t.Fatal(err)
	}
	if total != 1 {
		t.Errorf("expected 1 review word, got %d", total)
	}
	if len(words) != 1 || words[0].ID != id1 {
		t.Errorf("expected word id %d in review filter result", id1)
	}
}

func TestGetWords_HideUnseenFilter(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	id1 := seedWord(t, s, "你好", "nǐ hǎo", []string{"hello"})
	_ = seedWord(t, s, "再见", "zài jiàn", []string{"goodbye"})

	// Mark id1 as seen by incrementing total_attempts
	if _, err := s.db.ExecContext(ctx,
		`UPDATE sm2_progress SET total_attempts = 1 WHERE word_id = ?`, id1); err != nil {
		t.Fatal(err)
	}

	words, total, err := s.GetWords(ctx, int64(2), WordFilter{HideUnseen: true, SortDir: "desc"}, 1, 20)
	if err != nil {
		t.Fatal(err)
	}
	if total != 1 {
		t.Errorf("hide unseen filter: want total=1, got %d", total)
	}
	if len(words) != 1 || words[0].ID != id1 {
		t.Errorf("hide unseen filter: expected word %d, got %v", id1, words)
	}
}

func TestGetZhTextByID_Found(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	req := models.CreateWordRequest{ZhText: "你好", Translations: map[string][]string{"en": {"hello"}}}
	id, err := s.CreateWord(ctx, 2, req)
	if err != nil {
		t.Fatalf("CreateWord: %v", err)
	}
	text, err := s.GetZhTextByID(ctx, 2, id)
	if err != nil {
		t.Fatalf("GetZhTextByID: %v", err)
	}
	if text != "你好" {
		t.Errorf("want 你好, got %q", text)
	}
}

func TestGetZhTextByID_NotFound(t *testing.T) {
	s := openTestDB(t)
	text, err := s.GetZhTextByID(context.Background(), 2, 9999)
	if err != nil {
		t.Fatalf("want no error for missing word, got: %v", err)
	}
	if text != "" {
		t.Errorf("want empty string for missing word, got %q", text)
	}
}

func TestZhWordTexts_AllUsersOnlyZh(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	want := map[int64]string{}
	for userID, zh := range map[int64]string{1: "茶", 2: "女"} {
		id, err := s.CreateWord(ctx, userID, models.CreateWordRequest{ZhText: zh, Translations: map[string][]string{"en": {"x"}}})
		if err != nil {
			t.Fatal(err)
		}
		want[id] = zh
	}
	got, err := s.ZhWordTexts(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !maps.Equal(got, want) {
		t.Errorf("texts = %v, want %v", got, want)
	}
}

func TestIsZhWordForUser_True(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	_, err := s.CreateWord(ctx, 2, models.CreateWordRequest{
		ZhText: "女", Translations: map[string][]string{"en": {"woman"}},
	})
	if err != nil {
		t.Fatalf("CreateWord: %v", err)
	}
	ok, err := s.IsZhWordForUser(ctx, 2, "女")
	if err != nil {
		t.Fatalf("IsZhWordForUser: %v", err)
	}
	if !ok {
		t.Error("want true for existing zh word")
	}
}

func TestIsZhWordForUser_False(t *testing.T) {
	s := openTestDB(t)
	ok, err := s.IsZhWordForUser(context.Background(), 2, "女")
	if err != nil {
		t.Fatalf("IsZhWordForUser: %v", err)
	}
	if ok {
		t.Error("want false for non-existent zh word")
	}
}

func TestIsZhWordForUser_DifferentUser(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	_, err := s.CreateWord(ctx, 2, models.CreateWordRequest{
		ZhText: "女", Translations: map[string][]string{"en": {"woman"}},
	})
	if err != nil {
		t.Fatalf("CreateWord: %v", err)
	}
	ok, err := s.IsZhWordForUser(ctx, 99, "女")
	if err != nil {
		t.Fatalf("IsZhWordForUser: %v", err)
	}
	if ok {
		t.Error("want false for word owned by a different user")
	}
}

func TestIsComponentForUser_True(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	s.InsertComponentProgressForTest(ctx, int64(2), "女", time.Now())

	ok, err := s.IsComponentForUser(ctx, 2, "女")
	if err != nil {
		t.Fatalf("IsComponentForUser: %v", err)
	}
	if !ok {
		t.Error("want true for existing component")
	}
}

func TestIsComponentForUser_False(t *testing.T) {
	s := openTestDB(t)
	ok, err := s.IsComponentForUser(context.Background(), 2, "女")
	if err != nil {
		t.Fatalf("IsComponentForUser: %v", err)
	}
	if ok {
		t.Error("want false for non-existent component")
	}
}

func TestIsComponentForUser_DifferentUser(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	s.InsertComponentProgressForTest(ctx, int64(2), "女", time.Now())

	ok, err := s.IsComponentForUser(ctx, 99, "女")
	if err != nil {
		t.Fatalf("IsComponentForUser: %v", err)
	}
	if ok {
		t.Error("want false for component owned by a different user")
	}
}

func TestGetTranslationLanguages_EmptyDB(t *testing.T) {
	s := openTestDB(t)
	langs, err := s.GetTranslationLanguages(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(langs) != 0 {
		t.Errorf("expected empty slice, got %v", langs)
	}
}

func TestGetTranslationLanguages_OnlyEN(t *testing.T) {
	s := openTestDB(t)
	seedWord(t, s, "你好", "nǐ hǎo", []string{"hello"})
	langs, err := s.GetTranslationLanguages(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(langs) != 1 || langs[0] != "en" {
		t.Errorf("expected [en], got %v", langs)
	}
}

func TestGetTranslationLanguages_ENandDE(t *testing.T) {
	s := openTestDB(t)
	// Create a word with both EN and DE translations.
	id, err := s.CreateWord(context.Background(), int64(2), models.CreateWordRequest{
		ZhText:       "你好",
		Pinyin:       "nǐ hǎo",
		Translations: map[string][]string{"en": {"hello"}, "de": {"hallo"}},
	})
	if err != nil || id <= 0 {
		t.Fatalf("CreateWord: %v / id=%d", err, id)
	}
	langs, err := s.GetTranslationLanguages(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(langs) != 2 {
		t.Fatalf("expected 2 languages, got %v", langs)
	}
	// Results are ORDER BY language, so "de" < "en".
	if langs[0] != "de" || langs[1] != "en" {
		t.Errorf("expected [de en], got %v", langs)
	}
}

// A language counts when any user has a word with a linked translation in it.
// A word without a link does not count.
func TestGetTranslationLanguages_AnyUserLinkedOnly(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	for userID, tr := range map[int64]map[string][]string{1: {"de": {"hallo"}}, 2: {"en": {"hello"}}} {
		if _, err := s.CreateWord(ctx, userID, models.CreateWordRequest{ZhText: "你好", Pinyin: "nǐ hǎo", Translations: tr}); err != nil {
			t.Fatal(err)
		}
	}
	langs, err := s.GetTranslationLanguages(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(langs, []string{"de", "en"}) {
		t.Errorf("want [de en], got %v", langs)
	}

	if _, err := s.ExecForTest(`DELETE FROM translations WHERE translation_word_id IN (SELECT id FROM words WHERE language = 'de')`); err != nil {
		t.Fatal(err)
	}
	langs, err = s.GetTranslationLanguages(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(langs, []string{"en"}) {
		t.Errorf("after the unlink: want [en], got %v", langs)
	}
}

func TestGetTranslationsForWord_DE(t *testing.T) {
	s := openTestDB(t)
	id, err := s.CreateWord(context.Background(), int64(2), models.CreateWordRequest{
		ZhText:       "再见",
		Pinyin:       "zàijiàn",
		Translations: map[string][]string{"en": {"goodbye"}, "de": {"auf Wiedersehen", "tschüss"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	words, err := s.GetTranslationsForWord(context.Background(), id, "de")
	if err != nil {
		t.Fatal(err)
	}
	if len(words) != 2 {
		t.Errorf("expected 2 DE translations, got %d: %v", len(words), words)
	}
	for _, w := range words {
		if w.Language != "de" {
			t.Errorf("expected language=de, got %q", w.Language)
		}
	}
}

func TestGetTranslationsForWord_DEvsEN_NoMix(t *testing.T) {
	s := openTestDB(t)
	id, err := s.CreateWord(context.Background(), int64(2), models.CreateWordRequest{
		ZhText:       "吃",
		Pinyin:       "chī",
		Translations: map[string][]string{"en": {"eat"}, "de": {"essen"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	enWords, err := s.GetTranslationsForWord(context.Background(), id, "en")
	if err != nil {
		t.Fatal(err)
	}
	if len(enWords) != 1 || enWords[0].Text != "eat" {
		t.Errorf("EN: expected [eat], got %v", enWords)
	}
	deWords, err := s.GetTranslationsForWord(context.Background(), id, "de")
	if err != nil {
		t.Fatal(err)
	}
	if len(deWords) != 1 || deWords[0].Text != "essen" {
		t.Errorf("DE: expected [essen], got %v", deWords)
	}
}

func TestGetWords_MissingLangEN(t *testing.T) {
	s := openTestDB(t)
	// Word with EN only (no DE).
	seedWord(t, s, "你好", "nǐ hǎo", []string{"hello"})
	// Word with both EN and DE.
	_, err := s.CreateWord(context.Background(), int64(2), models.CreateWordRequest{
		ZhText:       "再见",
		Pinyin:       "zàijiàn",
		Translations: map[string][]string{"en": {"goodbye"}, "de": {"auf Wiedersehen"}},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Filter words missing DE — should return only 你好.
	words, total, err := s.GetWords(context.Background(), int64(2), WordFilter{MissingLang: "de"}, 1, 20)
	if err != nil {
		t.Fatal(err)
	}
	if total != 1 || len(words) != 1 {
		t.Errorf("missing_lang=de: want 1 result, got total=%d len=%d", total, len(words))
	}
	if words[0].ZhText != "你好" {
		t.Errorf("expected 你好, got %q", words[0].ZhText)
	}
}

func TestGetWords_MissingLangDE(t *testing.T) {
	s := openTestDB(t)
	// Word missing EN (raw insert to bypass CreateWord EN requirement).
	s.db.Exec(`INSERT INTO words (text, language, user_id) VALUES ('孤独', 'zh', 2)`)
	var zhID int64
	s.db.QueryRow(`SELECT id FROM words WHERE text = '孤独'`).Scan(&zhID)
	s.db.Exec(`INSERT INTO sm2_progress (word_id, repetitions, easiness, interval_days, due_date, total_correct, total_attempts, streak_bonus) VALUES (?, 0, 2.5, 1, CURRENT_TIMESTAMP, 0, 0, 0)`, zhID)
	// DE word linked to it.
	s.db.Exec(`INSERT INTO words (text, language, user_id) VALUES ('Einsamkeit', 'de', 2)`)
	var deID int64
	s.db.QueryRow(`SELECT id FROM words WHERE text = 'Einsamkeit'`).Scan(&deID)
	s.db.Exec(`INSERT INTO translations (translation_word_id, zh_word_id) VALUES (?, ?)`, deID, zhID)

	// Word with both EN and DE.
	s.CreateWord(context.Background(), int64(2), models.CreateWordRequest{
		ZhText:       "你好",
		Pinyin:       "nǐ hǎo",
		Translations: map[string][]string{"en": {"hello"}, "de": {"hallo"}},
	})

	// Filter missing EN — should return only 孤独.
	words, total, err := s.GetWords(context.Background(), int64(2), WordFilter{MissingLang: "en"}, 1, 20)
	if err != nil {
		t.Fatal(err)
	}
	if total != 1 || len(words) != 1 {
		t.Errorf("missing_lang=en: want 1 result, got total=%d len=%d", total, len(words))
	}
	if words[0].ZhText != "孤独" {
		t.Errorf("expected 孤独, got %q", words[0].ZhText)
	}
}

func TestGetWords_MissingLangEmpty_ReturnsAll(t *testing.T) {
	s := openTestDB(t)
	seedWord(t, s, "你好", "", []string{"hello"})
	seedWord(t, s, "再见", "", []string{"goodbye"})
	words, total, err := s.GetWords(context.Background(), int64(2), WordFilter{}, 1, 20)
	if err != nil {
		t.Fatal(err)
	}
	if total != 2 || len(words) != 2 {
		t.Errorf("empty missingLang: want 2 results, got total=%d len=%d", total, len(words))
	}
}

func TestUpdateWord_UnchangedZhText_NoError(t *testing.T) {
	s := openTestDB(t)
	id := seedWord(t, s, "你好", "nǐ hǎo", []string{"hello"})
	// Save with the exact same ZhText — should not cause a UNIQUE constraint error.
	err := s.UpdateWord(context.Background(), int64(2), id, models.UpdateWordRequest{
		ZhText:       "你好",
		Pinyin:       "nǐ hǎo",
		Translations: map[string][]string{"en": {"hello", "hi"}},
	})
	if err != nil {
		t.Fatalf("UpdateWord with unchanged ZhText should not fail: %v", err)
	}
	wd, _ := s.GetWordByID(context.Background(), int64(2), id)
	if wd.ZhText != "你好" {
		t.Errorf("ZhText should be unchanged, got %q", wd.ZhText)
	}
	if len(wd.Translations["en"]) != 2 {
		t.Errorf("expected 2 EnTexts after update, got %d: %v", len(wd.Translations["en"]), wd.Translations["en"])
	}
}

func TestCreateWord_WithDeTexts(t *testing.T) {
	s := openTestDB(t)
	id, err := s.CreateWord(context.Background(), int64(2), models.CreateWordRequest{
		ZhText:       "你好",
		Pinyin:       "nǐ hǎo",
		Translations: map[string][]string{"en": {"hello"}, "de": {"hallo", "guten tag"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	wd, err := s.GetWordByID(context.Background(), int64(2), id)
	if err != nil {
		t.Fatal(err)
	}
	if len(wd.Translations["de"]) != 2 {
		t.Errorf("expected 2 DeTexts, got %d: %v", len(wd.Translations["de"]), wd.Translations["de"])
	}
}

func TestUpdateWord_ReplacesDeTexts(t *testing.T) {
	s := openTestDB(t)
	id, err := s.CreateWord(context.Background(), int64(2), models.CreateWordRequest{
		ZhText:       "再见",
		Pinyin:       "zàijiàn",
		Translations: map[string][]string{"en": {"goodbye"}, "de": {"auf Wiedersehen"}},
	})
	if err != nil {
		t.Fatal(err)
	}

	err = s.UpdateWord(context.Background(), int64(2), id, models.UpdateWordRequest{
		ZhText:       "再见",
		Pinyin:       "zàijiàn",
		Translations: map[string][]string{"en": {"goodbye"}, "de": {"tschüss", "ciao"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	wd, _ := s.GetWordByID(context.Background(), int64(2), id)
	if len(wd.Translations["de"]) != 2 {
		t.Errorf("expected 2 DeTexts after update, got %d: %v", len(wd.Translations["de"]), wd.Translations["de"])
	}
	for _, dt := range wd.Translations["de"] {
		if dt == "auf Wiedersehen" {
			t.Error("old DE translation should have been removed")
		}
	}
}

func TestGetNextCard_PrefersUnseenOverAdvancedSeen(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()

	// Seen word: shift due_date 30 days into the past (simulates a high-interval
	// word that was advanced), clear learning_new_word so it doesn't block the
	// unseen-priority path.
	idSeen := seedWord(t, s, "一", "", []string{"one"})
	s.db.ExecContext(ctx,
		`UPDATE sm2_progress SET first_seen_at = date('now'), due_date = datetime('now', '-30 days'), learning_new_word = 0 WHERE word_id = ?`,
		idSeen)

	// Unseen word whose due_date is the default CURRENT_TIMESTAMP (recent).
	idUnseen := seedWord(t, s, "二", "", []string{"two"})

	// cap=100, no learning_new_word=1 words due → unseen should be preferred
	// even though the seen word has an older due_date.
	w, _, _, err := s.GetNextCard(ctx, int64(2), nil, "", true, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	if w == nil {
		t.Fatal("expected a card")
	}
	if w.ID != idUnseen {
		t.Errorf("want unseen word (id=%d), got id=%d — advanced seen word took priority", idUnseen, w.ID)
	}
}

func TestGetWordIDByZhText_Found(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	req := models.CreateWordRequest{ZhText: "你好", Translations: map[string][]string{"en": {"hello"}}}
	id, err := s.CreateWord(ctx, 2, req)
	if err != nil {
		t.Fatalf("CreateWord: %v", err)
	}
	got, err := s.GetWordIDByZhText(ctx, 2, "你好")
	if err != nil {
		t.Fatalf("GetWordIDByZhText: %v", err)
	}
	if got != id {
		t.Errorf("want id=%d, got %d", id, got)
	}
}

func TestGetWordIDByZhText_NotFound(t *testing.T) {
	s := openTestDB(t)
	got, err := s.GetWordIDByZhText(context.Background(), 2, "你好")
	if err != nil {
		t.Fatalf("want no error for missing word, got: %v", err)
	}
	if got != 0 {
		t.Errorf("want 0 for missing word, got %d", got)
	}
}

func TestGetPinyinByZhText_Found(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	seedWord(t, s, "看书", "kàn shū", []string{"to read"})
	got, err := s.GetPinyinByZhText(ctx, 2, "看书")
	if err != nil {
		t.Fatalf("GetPinyinByZhText: %v", err)
	}
	if got == nil {
		t.Fatal("expected non-nil pinyin")
	}
	if *got != "kàn shū" {
		t.Errorf("want %q, got %q", "kàn shū", *got)
	}
}

func TestGetPinyinByZhText_NoPinyin(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	seedWord(t, s, "看书", "", []string{"to read"})
	got, err := s.GetPinyinByZhText(ctx, 2, "看书")
	if err != nil {
		t.Fatalf("GetPinyinByZhText: %v", err)
	}
	if got != nil {
		t.Errorf("expected nil for empty pinyin, got %q", *got)
	}
}

func TestGetPinyinByZhText_NotFound(t *testing.T) {
	s := openTestDB(t)
	got, err := s.GetPinyinByZhText(context.Background(), 2, "不存在")
	if err != nil {
		t.Fatalf("want no error for missing word, got: %v", err)
	}
	if got != nil {
		t.Errorf("want nil for missing word, got %q", *got)
	}
}

// TestCreateWord_StartTraining covers issue 13 (5.5): CreateWord with
// StartTraining=true atomically acknowledges the word (first_seen_date set) and
// initialises its component cards, inside the same transaction.
func TestCreateWord_StartTraining(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	seedHanziDecomp(t, s, "好", "⿰女子")
	seedHanziDef(t, s, "女", "woman; female")
	seedHanziDef(t, s, "子", "child; son")

	id, err := s.CreateWord(ctx, 2, models.CreateWordRequest{
		ZhText:        "好",
		Translations:  map[string][]string{"en": {"good"}},
		StartTraining: true,
	})
	if err != nil {
		t.Fatalf("CreateWord: %v", err)
	}

	var firstSeen *string
	if err := s.db.QueryRowContext(ctx,
		`SELECT first_seen_at FROM sm2_progress WHERE word_id = ?`, id).Scan(&firstSeen); err != nil {
		t.Fatalf("read first_seen_date: %v", err)
	}
	if firstSeen == nil {
		t.Errorf("StartTraining=true should set first_seen_date, got NULL")
	}
	var comps int
	s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM component_progress WHERE user_id = 2`).Scan(&comps)
	if comps != 2 {
		t.Errorf("StartTraining=true should create 2 component rows (女, 子), got %d", comps)
	}
}

// TestCreateWord_NoStartTraining verifies StartTraining=false leaves the word
// unseen (first_seen_date NULL) and creates no component rows.
func TestCreateWord_NoStartTraining(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	seedHanziDecomp(t, s, "明", "⿰日月")
	seedHanziDef(t, s, "日", "sun; day")
	seedHanziDef(t, s, "月", "moon; month")

	id, err := s.CreateWord(ctx, 2, models.CreateWordRequest{
		ZhText:        "明",
		Translations:  map[string][]string{"en": {"bright"}},
		StartTraining: false,
	})
	if err != nil {
		t.Fatalf("CreateWord: %v", err)
	}

	var firstSeen *string
	if err := s.db.QueryRowContext(ctx,
		`SELECT first_seen_at FROM sm2_progress WHERE word_id = ?`, id).Scan(&firstSeen); err != nil {
		t.Fatalf("read first_seen_date: %v", err)
	}
	if firstSeen != nil {
		t.Errorf("StartTraining=false should leave first_seen_date NULL, got %q", *firstSeen)
	}
	var comps int
	s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM component_progress WHERE user_id = 2`).Scan(&comps)
	if comps != 0 {
		t.Errorf("StartTraining=false should create no component rows, got %d", comps)
	}
}

// setWordFrequency inserts (or replaces) a row in word_frequency for use in
// ordering tests — mirrors what cmd/import-frequency would populate.
func setWordFrequency(t *testing.T, s *Store, word string, rank int) {
	t.Helper()
	if _, err := s.db.ExecContext(context.Background(),
		`INSERT INTO word_frequency (word, rank) VALUES (?, ?)
		 ON CONFLICT(word) DO UPDATE SET rank = excluded.rank`, word, rank); err != nil {
		t.Fatalf("setWordFrequency(%q, %d): %v", word, rank, err)
	}
}

// TestGetNextCard_PrefersComponentWordsOverCompound verifies the compound-prerequisite
// rule from issue #340: when an unseen compound word (e.g. 还可以) is made up of
// substrings that are themselves existing, not-yet-introduced zh words for the same
// user (还 and 可以), GetNextCard should introduce a component word first rather than
// the compound.
func TestGetNextCard_PrefersComponentWordsOverCompound(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()

	compoundID := seedWord(t, s, "还可以", "hái kěyǐ", []string{"okay"})
	part1ID := seedWord(t, s, "还", "hái", []string{"still"})
	part2ID := seedWord(t, s, "可以", "kěyǐ", []string{"can"})

	w, _, _, err := s.GetNextCard(ctx, int64(2), nil, "", true, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	if w == nil {
		t.Fatal("expected a card, got nil")
	}
	if w.ID == compoundID {
		t.Errorf("expected a component word to be introduced before the compound, got compound %q", w.Text)
	}
	if w.ID != part1ID && w.ID != part2ID {
		t.Errorf("expected one of the compound's component words (id=%d or id=%d), got id=%d (%q)", part1ID, part2ID, w.ID, w.Text)
	}
}

// TestGetNextCard_IntroducesCompoundOnceComponentsAreSeen verifies that once all
// of a compound word's component words have been introduced (first_seen_at set),
// the compound is no longer deprioritized.
func TestGetNextCard_IntroducesCompoundOnceComponentsAreSeen(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()

	compoundID := seedWord(t, s, "还可以", "hái kěyǐ", []string{"okay"})
	part1ID := seedWord(t, s, "还", "hái", []string{"still"})
	part2ID := seedWord(t, s, "可以", "kěyǐ", []string{"can"})
	s.db.ExecContext(ctx, `UPDATE sm2_progress SET first_seen_at = datetime('now') WHERE word_id IN (?, ?)`, part1ID, part2ID)

	w, _, _, err := s.GetNextCard(ctx, int64(2), nil, "", true, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	if w == nil || w.ID != compoundID {
		t.Fatalf("expected the compound word (id=%d) once components are seen, got %v", compoundID, w)
	}
}

// TestGetNextCard_FrequencyRankTiebreak verifies that among unseen words with no
// compound-prerequisite relationship, the word with the lower (more frequent)
// frequency_rank is introduced first.
func TestGetNextCard_FrequencyRankTiebreak(t *testing.T) {
	s := openTestDB(t)

	rareID := seedWord(t, s, "罕见词", "hǎn jiàn cí", []string{"rare word"})
	commonID := seedWord(t, s, "常见词", "cháng jiàn cí", []string{"common word"})
	setWordFrequency(t, s, "罕见词", 5000)
	setWordFrequency(t, s, "常见词", 10)

	w, _, _, err := s.GetNextCard(context.Background(), int64(2), nil, "", true, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	if w == nil || w.ID != commonID {
		t.Fatalf("expected the more frequent word (id=%d) to be introduced first, got %v (rare id=%d)", commonID, w, rareID)
	}
}

// TestGetNextCard_UnrankedWordsSortAfterRankedWords verifies that a word with no
// frequency_rank entry (e.g. not present in the imported frequency list) is not
// preferred over a ranked word.
func TestGetNextCard_UnrankedWordsSortAfterRankedWords(t *testing.T) {
	s := openTestDB(t)

	unrankedID := seedWord(t, s, "生僻字", "shēng pì zì", []string{"obscure character"})
	rankedID := seedWord(t, s, "常见词", "cháng jiàn cí", []string{"common word"})
	setWordFrequency(t, s, "常见词", 42)

	w, _, _, err := s.GetNextCard(context.Background(), int64(2), nil, "", true, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	if w == nil || w.ID != rankedID {
		t.Fatalf("expected the ranked word (id=%d) before the unranked word (id=%d), got %v", rankedID, unrankedID, w)
	}
}

func wordTagsForText(t *testing.T, s *Store, userID int64, text string) []string {
	t.Helper()
	rows, err := s.db.Query(`
		SELECT tg.name FROM words w
		JOIN word_tags wt ON wt.word_id = w.id
		JOIN tags tg ON tg.id = wt.tag_id
		WHERE w.user_id = ? AND w.text = ? AND w.language = 'zh'
		ORDER BY tg.name`, userID, text)
	if err != nil {
		t.Fatalf("query word tags: %v", err)
	}
	defer rows.Close()
	var tags []string
	for rows.Next() {
		var tag string
		if err := rows.Scan(&tag); err != nil {
			t.Fatalf("scan tag: %v", err)
		}
		tags = append(tags, tag)
	}
	return tags
}

func enTranslationForText(t *testing.T, s *Store, userID int64, text string) string {
	t.Helper()
	var en string
	err := s.db.QueryRow(`
		SELECT ew.text FROM words w
		JOIN user_translations t ON t.zh_word_id = w.id
		JOIN words ew ON ew.id = t.translation_word_id AND ew.language = 'en'
		WHERE w.user_id = ? AND w.text = ? AND w.language = 'zh'`, userID, text).Scan(&en)
	if err != nil && err != sql.ErrNoRows {
		t.Fatalf("query en translation: %v", err)
	}
	return en
}

func TestCreateWord_StartTraining_MultiCharWord_AddsTopLevelCharAndSubword(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	seedHanziDef(t, s, "踢", "to kick")
	if err := s.SeedCedictEntryForTest(ctx, "足球", "en", "zú qiú", "football"); err != nil {
		t.Fatal(err)
	}

	_, err := s.CreateWord(ctx, 2, models.CreateWordRequest{
		ZhText:        "踢足球",
		Translations:  map[string][]string{"en": {"play football"}},
		Tags:          []string{"HSK1"},
		StartTraining: true,
	})
	if err != nil {
		t.Fatalf("CreateWord: %v", err)
	}

	var compCount int
	s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM component_progress WHERE user_id = 2 AND character = '踢'`).Scan(&compCount)
	if compCount != 1 {
		t.Errorf("want a component_progress row for 踢, got count=%d", compCount)
	}

	exists, err := s.IsZhWordForUser(ctx, 2, "足球")
	if err != nil {
		t.Fatal(err)
	}
	if !exists {
		t.Fatal("want 足球 auto-created as a zh word")
	}
	if got := wordTagsForText(t, s, 2, "足球"); len(got) != 1 || got[0] != "HSK1" {
		t.Errorf("want 足球 tagged [HSK1], got %v", got)
	}
	if got := enTranslationForText(t, s, 2, "足球"); got != "football" {
		t.Errorf("want 足球's EN translation \"football\", got %q", got)
	}

	var firstSeen *string
	s.db.QueryRowContext(ctx, `
		SELECT p.first_seen_at FROM sm2_progress p
		JOIN words w ON w.id = p.word_id
		WHERE w.user_id = 2 AND w.text = '足球' AND w.language = 'zh'`).Scan(&firstSeen)
	if firstSeen != nil {
		t.Errorf("auto-created subword must stay inert (unacknowledged), got first_seen_at=%q", *firstSeen)
	}
}

func TestCreateWord_StartTraining_Subword_MultipleParentTags(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	seedHanziDef(t, s, "踢", "to kick")
	if err := s.SeedCedictEntryForTest(ctx, "足球", "en", "zú qiú", "football"); err != nil {
		t.Fatal(err)
	}

	_, err := s.CreateWord(ctx, 2, models.CreateWordRequest{
		ZhText:        "踢足球",
		Translations:  map[string][]string{"en": {"play football"}},
		Tags:          []string{"HSK1", "sports"},
		StartTraining: true,
	})
	if err != nil {
		t.Fatalf("CreateWord: %v", err)
	}

	got := wordTagsForText(t, s, 2, "足球")
	want := map[string]bool{"HSK1": true, "sports": true}
	if len(got) != 2 || !want[got[0]] || !want[got[1]] {
		t.Errorf("want 足球 tagged [HSK1 sports], got %v", got)
	}
}

func TestCreateWord_StartTraining_Subword_NoParentTags_GetsGenericSubTag(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	seedHanziDef(t, s, "踢", "to kick")
	if err := s.SeedCedictEntryForTest(ctx, "足球", "en", "zú qiú", "football"); err != nil {
		t.Fatal(err)
	}

	_, err := s.CreateWord(ctx, 2, models.CreateWordRequest{
		ZhText:        "踢足球",
		Translations:  map[string][]string{"en": {"play football"}},
		StartTraining: true,
	})
	if err != nil {
		t.Fatalf("CreateWord: %v", err)
	}

	if got := wordTagsForText(t, s, 2, "足球"); len(got) != 0 {
		t.Errorf("want 足球 untagged (parent has no tags), got %v", got)
	}
}

func TestCreateWord_StartTraining_Subword_SkippedWhenAlreadyOwnWord(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	seedHanziDef(t, s, "踢", "to kick")
	if err := s.SeedCedictEntryForTest(ctx, "足球", "en", "zú qiú", "football"); err != nil {
		t.Fatal(err)
	}

	if _, err := s.CreateWord(ctx, 2, models.CreateWordRequest{
		ZhText:        "足球",
		Translations:  map[string][]string{"en": {"soccer"}},
		Tags:          []string{"favourites"},
		StartTraining: false,
	}); err != nil {
		t.Fatalf("seed existing 足球: %v", err)
	}

	if _, err := s.CreateWord(ctx, 2, models.CreateWordRequest{
		ZhText:        "踢足球",
		Translations:  map[string][]string{"en": {"play football"}},
		Tags:          []string{"HSK1"},
		StartTraining: true,
	}); err != nil {
		t.Fatalf("CreateWord: %v", err)
	}

	var count int
	s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM words WHERE user_id = 2 AND text = '足球' AND language = 'zh'`).Scan(&count)
	if count != 1 {
		t.Errorf("want exactly 1 zh word for 足球 (no duplicate created), got %d", count)
	}
	if got := wordTagsForText(t, s, 2, "足球"); len(got) != 1 || got[0] != "favourites" {
		t.Errorf("existing 足球's tags must be untouched, got %v", got)
	}
}

func TestCreateWord_StartTraining_NoCedictData_TopLevelCharsBecomeComponents(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	seedHanziDecomp(t, s, "明", "⿰日月")
	seedHanziDef(t, s, "明", "bright")
	seedHanziDef(t, s, "日", "sun; day")
	seedHanziDef(t, s, "月", "moon; month")

	if _, err := s.CreateWord(ctx, 2, models.CreateWordRequest{
		ZhText:        "明月",
		Translations:  map[string][]string{"en": {"bright moon"}},
		StartTraining: true,
	}); err != nil {
		t.Fatalf("CreateWord: %v", err)
	}

	for _, char := range []string{"明", "月", "日"} {
		var count int
		s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM component_progress WHERE user_id = 2 AND character = ?`, char).Scan(&count)
		if count != 1 {
			t.Errorf("want a component_progress row for %q, got count=%d", char, count)
		}
	}

	exists, err := s.IsZhWordForUser(ctx, 2, "月")
	if err != nil {
		t.Fatal(err)
	}
	if exists {
		t.Error("no cedict data means no sub-word should be auto-created")
	}
}

// TestGetNextCard_UsesUserLanguageIndex verifies a plain index exists on
// words(user_id, language) and that the query planner uses it for the
// language+user_id lookup GetNextCard (and several other hot-path queries)
// depend on. Without it, SQLite falls back to a full scan of the words
// table ordered by rowid, which scales with total row count instead of the
// user's own word count.
func TestGetNextCard_UsesUserLanguageIndex(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()

	var count int
	if err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM sqlite_master WHERE type = 'index' AND tbl_name = 'words' AND sql LIKE '%(user_id, language)%'`,
	).Scan(&count); err != nil {
		t.Fatalf("query sqlite_master: %v", err)
	}
	if count == 0 {
		t.Fatal("want a plain index on words(user_id, language)")
	}

	rows, err := s.db.QueryContext(ctx, `EXPLAIN QUERY PLAN
		SELECT w.id, w.text FROM words w
		JOIN sm2_progress p ON p.word_id = w.id
		WHERE w.language = 'zh' AND w.user_id = ?
		ORDER BY p.due_date ASC LIMIT 1`,
		int64(2),
	)
	if err != nil {
		t.Fatalf("explain query plan: %v", err)
	}
	defer rows.Close()
	var sawIndexedScan bool
	for rows.Next() {
		var id, parent, notUsed int
		var detail string
		if err := rows.Scan(&id, &parent, &notUsed, &detail); err != nil {
			t.Fatalf("scan explain row: %v", err)
		}
		if strings.Contains(detail, "USING INDEX") && strings.Contains(detail, "w") {
			sawIndexedScan = true
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("explain rows: %v", err)
	}
	if !sawIndexedScan {
		t.Error("want words scan to use an index, got a full table scan")
	}
}

// TestGetNextCard_BaselineAccuracy covers issue #484: new words are blocked
// while the pooled accuracy of the previous 3 days is below the threshold.
func TestGetNextCard_BaselineAccuracy(t *testing.T) {
	tests := []struct {
		name               string
		attempts, mistakes int
		wantNew            bool
	}{
		{"below threshold blocks", 10, 4, false},
		{"at threshold allows", 10, 3, true},
		{"no data allows", 0, 0, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := openTestDB(t)
			ctx := context.Background()
			seen := seedWord(t, s, "水", "", []string{"water"})
			if err := s.AcknowledgeWord(ctx, 2, seen); err != nil {
				t.Fatal(err)
			}
			if _, err := s.db.Exec(`UPDATE sm2_progress SET due_date = datetime('now', '+1 day') WHERE word_id = ?`, seen); err != nil {
				t.Fatal(err)
			}
			seedWord(t, s, "火", "", []string{"fire"})
			if tt.attempts > 0 {
				if _, err := s.db.Exec(`INSERT INTO daily_stats (user_id, date, attempts, mistakes) VALUES (2, date('now', '-1 day'), ?, ?)`, tt.attempts, tt.mistakes); err != nil {
					t.Fatal(err)
				}
			}

			gates := func(st *models.UserSettings) { st.BaselineAccuracyEnabled, st.BaselineAccuracyValue = true, 70 }
			w, err := nextPacedCard(ctx, s, 2, nil, nil, gates)
			if err != nil {
				t.Fatal(err)
			}
			if got := w != nil && w.Text == "火"; got != tt.wantNew {
				t.Errorf("new word 火 served = %v, want %v (got %+v)", got, tt.wantNew, w)
			}
		})
	}
}

func TestSetWordKnown_HidesUnseenWordFromNextCard(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	id := seedWord(t, s, "你好", "nǐ hǎo", []string{"hello"})

	if err := s.SetWordKnown(ctx, int64(2), id, true); err != nil {
		t.Fatal(err)
	}
	w, _, _, err := s.GetNextCard(ctx, int64(2), nil, "", true, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	if w != nil {
		t.Errorf("known word %q must never be returned as a card", w.Text)
	}

	if err := s.SetWordKnown(ctx, int64(2), id, false); err != nil {
		t.Fatal(err)
	}
	w, _, _, err = s.GetNextCard(ctx, int64(2), nil, "", true, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	if w == nil || w.ID != id {
		t.Error("word must return to training once it is no longer known")
	}
}

func TestSetWordKnown_HidesSeenDueWordFromNextCard(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	id := seedWord(t, s, "你好", "nǐ hǎo", []string{"hello"})
	if _, err := s.db.Exec(`UPDATE sm2_progress SET first_seen_at = CURRENT_TIMESTAMP WHERE word_id = ?`, id); err != nil {
		t.Fatal(err)
	}
	if err := s.SetWordKnown(ctx, int64(2), id, true); err != nil {
		t.Fatal(err)
	}
	w, _, _, err := s.GetNextCard(ctx, int64(2), nil, "", true, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	if w != nil {
		t.Errorf("known word %q must never be returned as a card", w.Text)
	}
}

func TestSetWordKnown_OtherUsersWordIsUntouched(t *testing.T) {
	s := openTestDB(t)
	id := seedWord(t, s, "你好", "nǐ hǎo", []string{"hello"})
	if err := s.SetWordKnown(context.Background(), int64(99), id, true); err == nil {
		t.Error("expected error when the word belongs to another user")
	}
}

func TestGetWords_ExposesKnownFlagAndFilter(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	knownID := seedWord(t, s, "你好", "nǐ hǎo", []string{"hello"})
	seedWord(t, s, "谢谢", "xiè xie", []string{"thanks"})
	if err := s.SetWordKnown(ctx, int64(2), knownID, true); err != nil {
		t.Fatal(err)
	}

	all, _, err := s.GetWords(ctx, int64(2), WordFilter{}, 1, 50)
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range all {
		if want := w.ID == knownID; w.Known != want {
			t.Errorf("word %q: Known=%v, want %v", w.ZhText, w.Known, want)
		}
	}

	only, total, err := s.GetWords(ctx, int64(2), WordFilter{Due: "known"}, 1, 50)
	if err != nil {
		t.Fatal(err)
	}
	if total != 1 || len(only) != 1 || only[0].ID != knownID {
		t.Errorf("known filter: total=%d words=%v, want only the known word", total, only)
	}
}

func TestGetWordByID_ExposesKnownFlag(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	id := seedWord(t, s, "你好", "nǐ hǎo", []string{"hello"})
	if err := s.SetWordKnown(ctx, int64(2), id, true); err != nil {
		t.Fatal(err)
	}
	w, err := s.GetWordByID(ctx, int64(2), id)
	if err != nil {
		t.Fatal(err)
	}
	if w == nil || !w.Known {
		t.Errorf("GetWordByID should report Known=true, got %+v", w)
	}
}

func TestGetWordByID_LearningNewWord(t *testing.T) {
	s := openTestDB(t)
	id := seedWord(t, s, "你好", "nǐ hǎo", []string{"hello"})
	for _, want := range []bool{true, false} {
		if _, err := s.db.Exec(`UPDATE sm2_progress SET learning_new_word = ? WHERE word_id = ?`, want, id); err != nil {
			t.Fatal(err)
		}
		w, err := s.GetWordByID(context.Background(), int64(2), id)
		if err != nil {
			t.Fatal(err)
		}
		if w == nil || w.LearningNewWord != want {
			t.Errorf("want LearningNewWord=%v, got %+v", want, w)
		}
	}
}

func TestGetNextCard_BaselineLapsed_BlocksNewWords(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	userID := int64(2)

	// Two reviewed words whose last review failed (consecutive_lapses >= 1),
	// due tomorrow, and one unseen word.
	for _, zh := range []string{"水", "山"} {
		id, err := s.CreateWord(ctx, userID, models.CreateWordRequest{
			ZhText: zh, Translations: map[string][]string{"en": {zh}},
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.db.ExecContext(ctx,
			`UPDATE sm2_progress SET first_seen_at = date('now', '-5 days'), learning_new_word = 0,
			 total_attempts = 5, total_correct = 3, lapses = 2, consecutive_lapses = 1,
			 due_date = datetime('now', '+1 day') WHERE word_id = ?`, id); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.CreateWord(ctx, userID, models.CreateWordRequest{
		ZhText: "火", Translations: map[string][]string{"en": {"fire"}},
	}); err != nil {
		t.Fatal(err)
	}

	n, err := s.CountLapsedWords(ctx, userID)
	if err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Errorf("CountLapsedWords: want 2, got %d", n)
	}

	// 2 lapsed words, limit 2: the limit is the max allowed, so the unseen word is served.
	w, err := nextPacedCard(ctx, s, userID, nil, nil, func(st *models.UserSettings) { st.BaselineLapsedEnabled, st.BaselineLapsedValue = true, 2 })
	if err != nil {
		t.Fatal(err)
	}
	if w == nil || w.Text != "火" {
		t.Fatalf("at the limit: want 火, got %+v", w)
	}

	// 2 lapsed words, limit 1: new words are blocked. Nothing else is due
	// today, so no card at all is served.
	w, err = nextPacedCard(ctx, s, userID, nil, nil, func(st *models.UserSettings) { st.BaselineLapsedEnabled, st.BaselineLapsedValue = true, 1 })
	if err != nil {
		t.Fatal(err)
	}
	if w != nil {
		t.Errorf("over the limit: the unseen word 火 must be blocked, got %+v", w)
	}
}

func TestGetWords_DueFilterLapsed(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	lapsed := seedWord(t, s, "记住", "", []string{"remember"})
	seedWord(t, s, "山", "", []string{"mountain"})
	knownLapsed := seedWord(t, s, "水", "", []string{"water"})
	if _, err := s.db.ExecContext(ctx,
		`UPDATE sm2_progress SET consecutive_lapses = 2, lapses = 3, first_seen_at = datetime('now') WHERE word_id IN (?, ?)`,
		lapsed, knownLapsed); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE sm2_progress SET is_known = 1 WHERE word_id = ?`, knownLapsed); err != nil {
		t.Fatal(err)
	}

	words, total, err := s.GetWords(ctx, int64(2), WordFilter{Due: "lapsed"}, 1, 50)
	if err != nil {
		t.Fatal(err)
	}
	if total != 1 || len(words) != 1 || words[0].ID != lapsed {
		t.Errorf("due=lapsed: want only 记住, got total=%d %+v", total, words)
	}
}

// The cases are shared with the Vitest test of tagGroupKey in frontend/app.js.
func TestTagGroupKey(t *testing.T) {
	var cases []struct{ In, Want string }
	readSharedCases(t, "tag_group_cases.json", &cases)
	for _, c := range cases {
		if got := tagGroupKey(c.In); got != c.Want {
			t.Errorf("tagGroupKey(%q) = %q, want %q", c.In, got, c.Want)
		}
	}
}

// seedTagGroupWords seeds words for the tag group tests: 米饭 and 面条 carry an
// HSK tag and topic-food, 你好 only an HSK tag, 苹果 only topic-food, 鞋 and
// 书 only a custom tag without "-".
func seedTagGroupWords(t *testing.T, s *Store) {
	t.Helper()
	seedWordWithTags(t, s, "米饭", "", []string{"rice"}, []string{"hsk3-1", "topic-food"})
	seedWordWithTags(t, s, "面条", "", []string{"noodles"}, []string{"hsk2-2", "topic-food"})
	seedWordWithTags(t, s, "你好", "", []string{"hello"}, []string{"hsk3-1"})
	seedWordWithTags(t, s, "苹果", "", []string{"apple"}, []string{"topic-food"})
	seedWordWithTags(t, s, "鞋", "", []string{"shoe"}, []string{"lesson1"})
	seedWordWithTags(t, s, "书", "", []string{"book"}, []string{"lesson2"})
}

func TestGetWords_TagGroups(t *testing.T) {
	s := openTestDB(t)
	seedTagGroupWords(t, s)

	cases := []struct {
		tags []string
		want []string
	}{
		// OR inside a group; hsk2 and hsk3 are one group.
		{[]string{"hsk3-1", "hsk2-2"}, []string{"你好", "米饭", "面条"}},
		// AND across groups.
		{[]string{"hsk3-1", "topic-food"}, []string{"米饭"}},
		{[]string{"hsk3-1", "hsk2-2", "topic-food"}, []string{"米饭", "面条"}},
		// Tags without "-" are one group (OR).
		{[]string{"lesson1", "lesson2"}, []string{"书", "鞋"}},
		{[]string{"lesson1", "topic-food"}, nil},
	}
	for _, c := range cases {
		words, total, err := s.GetWords(context.Background(), int64(2), WordFilter{Tags: c.tags, SortBy: "zh", SortDir: "asc"}, 1, 20)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, w := range words {
			got = append(got, w.ZhText)
		}
		sort.Strings(got)
		want := append([]string(nil), c.want...)
		sort.Strings(want)
		if strings.Join(got, ",") != strings.Join(want, ",") || total != len(want) {
			t.Errorf("tags %v: got %v (total %d), want %v", c.tags, got, total, want)
		}
	}
}

func TestGetNextCard_TagGroupsAndAcrossGroups(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	seedTagGroupWords(t, s)

	w, _, _, err := s.GetNextCard(ctx, int64(2), []string{"hsk3-1", "topic-food"}, "", true, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	if w == nil || w.Text != "米饭" {
		t.Fatalf("expected 米饭 (hsk3-1 AND topic-food), got %+v", w)
	}
}
