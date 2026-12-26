package db

import (
	"context"
	"testing"
	"time"
	"vocabulary_trainer/models"
)

func TestGetAllTags(t *testing.T) {
	s := openTestDB(t)
	seedWordWithTags(t, s, "你好", "", []string{"hello"}, []string{"B-tag", "A-tag"})
	tags, err := s.GetAllTags(context.Background(), int64(2))
	if err != nil {
		t.Fatal(err)
	}
	if len(tags) != 2 || tags[0] != "A-tag" || tags[1] != "B-tag" {
		t.Errorf("expected [A-tag, B-tag], got %v", tags)
	}
}

func TestGetAllTags_UserIsolation(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	// User 2 owns words with tags (user 2 is created by openTestDB)
	seedWordWithTags(t, s, "你好", "", []string{"hello"}, []string{"user2-tag"})
	// Create user 3 and give them their own word+tag
	user3ID, err := s.CreateUser(ctx, "user3@example.com", "hash", "tok-u3", time.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateWord(ctx, user3ID, models.CreateWordRequest{
		ZhText: "再见", Translations: map[string][]string{"en": {"goodbye"}}, Tags: []string{"user3-tag"},
	}); err != nil {
		t.Fatal(err)
	}
	tags2, err := s.GetAllTags(ctx, int64(2))
	if err != nil {
		t.Fatal(err)
	}
	if len(tags2) != 1 || tags2[0] != "user2-tag" {
		t.Errorf("user 2 should only see user2-tag, got %v", tags2)
	}
	tags3, err := s.GetAllTags(ctx, user3ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(tags3) != 1 || tags3[0] != "user3-tag" {
		t.Errorf("user 3 should only see user3-tag, got %v", tags3)
	}
}

func TestGetTagDetails_Empty(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()

	tags, err := s.GetTagDetails(ctx, int64(2))
	if err != nil {
		t.Fatalf("GetTagDetails: %v", err)
	}
	if len(tags) != 0 {
		t.Errorf("expected 0 tags, got %d", len(tags))
	}
}

func TestUpsertTagMeta_AndGetTagDetails(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()

	// Seed a word with a tag so the tag appears in GetTagDetails.
	if _, err := s.CreateWord(ctx, int64(2), models.CreateWordRequest{
		ZhText:       "测试",
		Translations: map[string][]string{"en": {"test"}},
		Tags:         []string{"hsk1"},
	}); err != nil {
		t.Fatalf("CreateWord: %v", err)
	}

	// Initially description is empty, importable defaults to true.
	tags, err := s.GetTagDetails(ctx, int64(2))
	if err != nil {
		t.Fatalf("GetTagDetails: %v", err)
	}
	if len(tags) != 1 {
		t.Fatalf("expected 1 tag, got %d", len(tags))
	}
	if tags[0].Name != "hsk1" {
		t.Errorf("expected name hsk1, got %q", tags[0].Name)
	}
	if tags[0].Description != "" {
		t.Errorf("expected empty description, got %q", tags[0].Description)
	}
	if tags[0].Library {
		t.Errorf("expected library=false for the tag of a learner")
	}

	// Update meta.
	if err := s.UpsertTagMeta(ctx, int64(2), "hsk1", "HSK level 1 vocabulary", true); err != nil {
		t.Fatalf("UpsertTagMeta: %v", err)
	}

	tags, err = s.GetTagDetails(ctx, int64(2))
	if err != nil {
		t.Fatalf("GetTagDetails after upsert: %v", err)
	}
	if len(tags) != 1 {
		t.Fatalf("expected 1 tag, got %d", len(tags))
	}
	if tags[0].Description != "HSK level 1 vocabulary" {
		t.Errorf("expected updated description, got %q", tags[0].Description)
	}
}

// Tags are shared between users, but a learner's description is private and
// only the library user controls which lists can be imported.
func TestUpsertTagMeta_ChangesNothingForOtherUsers(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	other := newTestUser(t, s, "other@example.com")
	for _, w := range []struct {
		userID int64
		tags   []string
	}{{LibraryUserID, []string{"hsk3-1"}}, {2, []string{"hsk3-1", "travel"}}, {other, []string{"hsk3-1", "travel"}}} {
		if _, err := s.CreateWord(ctx, w.userID, models.CreateWordRequest{
			ZhText: "你好", Translations: map[string][]string{"en": {"hello"}}, Tags: w.tags,
		}); err != nil {
			t.Fatalf("CreateWord: %v", err)
		}
	}
	if err := s.UpsertTagMeta(ctx, LibraryUserID, "hsk3-1", "HSK 3.0 level 1", true); err != nil {
		t.Fatalf("UpsertTagMeta: %v", err)
	}
	details := func(userID int64) map[string]models.TagDetail {
		t.Helper()
		tags, err := s.GetTagDetails(ctx, userID)
		if err != nil {
			t.Fatalf("GetTagDetails: %v", err)
		}
		out := map[string]models.TagDetail{}
		for _, td := range tags {
			out[td.Name] = td
		}
		return out
	}
	for _, name := range []string{"hsk3-1", "travel"} {
		if err := s.UpsertTagMeta(ctx, 2, name, "private note", false); err != nil {
			t.Fatalf("UpsertTagMeta: %v", err)
		}
		if got := details(2)[name].Description; got != "private note" {
			t.Errorf("%s: own description = %q, want private note", name, got)
		}
	}

	if got := details(other); got["hsk3-1"].Description != "HSK 3.0 level 1" || got["travel"].Description != "" {
		t.Errorf("another learner sees %+v", got)
	}
	if got := details(LibraryUserID)["hsk3-1"]; got.Description != "HSK 3.0 level 1" || !got.Importable || !got.Library {
		t.Errorf("library tag = %+v", got)
	}
	lists, err := s.GetImportableSourceTags(ctx, LibraryUserID)
	if err != nil {
		t.Fatalf("GetImportableSourceTags: %v", err)
	}
	if len(lists) != 1 || lists[0].Description != "HSK 3.0 level 1" {
		t.Errorf("import lists = %+v, want hsk3-1 with the library description", lists)
	}

	// The own description can be changed and emptied.
	for _, text := range []string{"other note", ""} {
		if err := s.UpsertTagMeta(ctx, 2, "hsk3-1", text, true); err != nil {
			t.Fatalf("UpsertTagMeta: %v", err)
		}
		if got := details(2)["hsk3-1"].Description; got != text {
			t.Errorf("own description = %q, want %q", got, text)
		}
	}
}

func TestGetImportableSourceTags_FiltersImportable(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()

	// Seed two tags for user 1 (source/library user). User 1 is a
	// zh-words-and-tags-only template; translations come from cedict_entries.
	for _, tag := range []string{"hsk1", "hsk2"} {
		if _, err := s.CreateWord(ctx, int64(1), models.CreateWordRequest{
			ZhText: tag + "字",
			Tags:   []string{tag},
		}); err != nil {
			t.Fatalf("CreateWord %s: %v", tag, err)
		}
	}

	// Mark hsk2 as not importable.
	if err := s.UpsertTagMeta(ctx, int64(1), "hsk2", "", false); err != nil {
		t.Fatalf("UpsertTagMeta: %v", err)
	}

	tags, err := s.GetImportableSourceTags(ctx, int64(1))
	if err != nil {
		t.Fatalf("GetImportableSourceTags: %v", err)
	}
	if len(tags) != 1 {
		t.Fatalf("expected 1 importable tag, got %d", len(tags))
	}
	if tags[0].Name != "hsk1" {
		t.Errorf("expected hsk1, got %q", tags[0].Name)
	}
}

func TestGetImportableSourceTags_AvailableLangs(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()

	if _, err := s.CreateWord(ctx, int64(1), models.CreateWordRequest{
		ZhText: "你好",
		Tags:   []string{"greetings"},
	}); err != nil {
		t.Fatalf("CreateWord: %v", err)
	}
	if err := s.SeedCedictEntryForTest(ctx, "你好", "en", "", "hello"); err != nil {
		t.Fatalf("seed en cedict entry: %v", err)
	}
	if err := s.SeedCedictEntryForTest(ctx, "你好", "de", "", "hallo"); err != nil {
		t.Fatalf("seed de cedict entry: %v", err)
	}

	tags, err := s.GetImportableSourceTags(ctx, int64(1))
	if err != nil {
		t.Fatalf("GetImportableSourceTags: %v", err)
	}
	if len(tags) != 1 {
		t.Fatalf("expected 1 tag, got %d", len(tags))
	}
	langs := map[string]bool{}
	for _, l := range tags[0].AvailableLangs {
		langs[l] = true
	}
	if !langs["en"] {
		t.Error("expected 'en' in available_langs")
	}
	if !langs["de"] {
		t.Error("expected 'de' in available_langs")
	}
}

func TestGetImportableSourceTags_WithDescription(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()

	if _, err := s.CreateWord(ctx, int64(1), models.CreateWordRequest{
		ZhText: "你好",
		Tags:   []string{"greetings"},
	}); err != nil {
		t.Fatalf("CreateWord: %v", err)
	}
	if err := s.UpsertTagMeta(ctx, int64(1), "greetings", "Basic greeting words", true); err != nil {
		t.Fatalf("UpsertTagMeta: %v", err)
	}

	tags, err := s.GetImportableSourceTags(ctx, int64(1))
	if err != nil {
		t.Fatalf("GetImportableSourceTags: %v", err)
	}
	if len(tags) != 1 || tags[0].Description != "Basic greeting words" {
		t.Errorf("expected description 'Basic greeting words', got %+v", tags)
	}
}

func TestAddWordTags_KeepsExistingTags(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	id := seedWordWithTags(t, s, "你好", "", []string{"hello"}, []string{"hsk2-1"})

	if err := s.AddWordTags(ctx, 2, id, []string{"hsk3-1", "hsk2-1", " "}); err != nil {
		t.Fatal(err)
	}
	tags, err := s.GetAllTags(ctx, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(tags) != 2 || tags[0] != "hsk2-1" || tags[1] != "hsk3-1" {
		t.Errorf("want [hsk2-1 hsk3-1], got %v", tags)
	}
}

func TestAddWordTags_IgnoresOtherUsersWord(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	id := seedWordWithTags(t, s, "你好", "", []string{"hello"}, nil)

	if err := s.AddWordTags(ctx, 99, id, []string{"hsk3-1"}); err != nil {
		t.Fatal(err)
	}
	tags, err := s.GetAllTags(ctx, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(tags) != 0 {
		t.Errorf("want no tags on user 2's word, got %v", tags)
	}
}

func TestGetImportableSourceTags_ReportsWordCount(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	seedWordWithTags(t, s, "你好", "nǐ hǎo", []string{"hello"}, []string{"hsk3-1"})
	seedWordWithTags(t, s, "谢谢", "xiè xie", []string{"thanks"}, []string{"hsk3-1"})
	seedWordWithTags(t, s, "再见", "zài jiàn", []string{"bye"}, []string{"hsk3-2"})
	for _, name := range []string{"hsk3-1", "hsk3-2"} {
		if err := s.UpsertTagMeta(ctx, int64(2), name, "", true); err != nil {
			t.Fatal(err)
		}
	}
	tags, err := s.GetImportableSourceTags(ctx, int64(2))
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]int{}
	for _, tg := range tags {
		got[tg.Name] = tg.WordCount
	}
	if got["hsk3-1"] != 2 || got["hsk3-2"] != 1 {
		t.Errorf("word counts = %v, want hsk3-1=2 hsk3-2=1", got)
	}
}

func TestSetWordTags_ReusesSingleTagRow(t *testing.T) {
	s := openTestDB(t)
	seedWordWithTags(t, s, "你好", "", []string{"hello"}, []string{"hsk3-5"})
	seedWordWithTags(t, s, "谢谢", "", []string{"thanks"}, []string{"hsk3-5"})
	seedWordWithTags(t, s, "再见", "", []string{"bye"}, []string{"hsk3-5"})

	var n int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM tags WHERE name = 'hsk3-5'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Errorf("want 1 tag row named hsk3-5, got %d", n)
	}
}

func TestGetTopicCandidates(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()

	for _, w := range []struct{ zh, tag string }{
		{"你好", "hsk2-1"},
		{"护照", "hsk3-4"},
		{"护照", "hsk2-3"},
		{"随便", "a1"},
	} {
		if _, err := s.CreateWord(ctx, int64(1), models.CreateWordRequest{ZhText: w.zh, Tags: []string{w.tag}}); err != nil {
			t.Fatalf("CreateWord %s: %v", w.zh, err)
		}
	}
	// A user-owned HSK-tagged word is not a library word and must be ignored.
	seedWordWithTags(t, s, "私人", "", []string{"private"}, []string{"hsk2-1"})

	// The legacy word_frequency table is no longer read; ranks come from word_frequency_lang.
	if _, err := s.ExecForTest(`DELETE FROM word_frequency`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ExecForTest(`DELETE FROM word_frequency_lang WHERE lang = 'zh'`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ExecForTest(`INSERT INTO word_frequency_lang (word, lang, rank) VALUES ('常用', 'zh', 10), ('你好', 'zh', 20), ('罕见', 'zh', 9000), ('无词典', 'zh', 30)`); err != nil {
		t.Fatal(err)
	}
	for _, e := range [][3]string{
		{"你好", "en", "hello"},
		{"你好", "de", "hallo"},
		{"护照", "en", "passport"},
		{"护照", "en", "second gloss"},
		{"常用", "en", "common"},
		{"罕见", "en", "rare"},
	} {
		if err := s.SeedCedictEntryForTest(ctx, e[0], e[1], "", e[2]); err != nil {
			t.Fatal(err)
		}
	}

	got, err := s.GetTopicCandidates(ctx, 8000)
	if err != nil {
		t.Fatalf("GetTopicCandidates: %v", err)
	}
	want := []models.TopicCandidate{
		{Zh: "你好", En: "hello"},
		{Zh: "护照", En: "passport"},
		{Zh: "常用", En: "common"},
	}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	byZh := map[string]string{}
	for _, c := range got {
		byZh[c.Zh] = c.En
	}
	for _, w := range want {
		if en, ok := byZh[w.Zh]; !ok || en != w.En {
			t.Errorf("candidate %s: got %q (present=%v), want %q", w.Zh, en, ok, w.En)
		}
	}
}
