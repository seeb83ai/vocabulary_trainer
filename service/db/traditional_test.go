package db

import (
	"context"
	"reflect"
	"testing"
	"vocabulary_trainer/models"
)

// importDict stores dictionary entries for lang (append mode).
func importDict(t *testing.T, s *Store, lang string, entries ...models.DictionaryEntry) {
	t.Helper()
	if _, err := s.ImportDictionaryEntries(context.Background(), lang, entries, false); err != nil {
		t.Fatalf("import dictionary: %v", err)
	}
}

func dictEntry(trad, simp, def string) models.DictionaryEntry {
	return models.DictionaryEntry{Traditional: trad, Simplified: simp, Pinyin: "x", Definition: def}
}

func wordTraditional(t *testing.T, s *Store, userID, id int64) string {
	t.Helper()
	wd, err := s.GetWordByID(context.Background(), userID, id)
	if err != nil || wd == nil {
		t.Fatalf("GetWordByID(%d): %v, %v", id, wd, err)
	}
	return wd.Traditional
}

// storedTraditional is the raw words.traditional column ("<nil>" for NULL).
func storedTraditional(t *testing.T, s *Store, id int64) string {
	t.Helper()
	var v *string
	if err := s.db.QueryRow(`SELECT traditional FROM words WHERE id = ?`, id).Scan(&v); err != nil {
		t.Fatal(err)
	}
	if v == nil {
		return "<nil>"
	}
	return *v
}

func TestImportDictionaryEntries_StoresTraditional(t *testing.T) {
	s := openTestDB(t)
	importDict(t, s, "en", dictEntry("說話", "说话", "to speak"))
	var trad string
	if err := s.db.QueryRow(`SELECT traditional FROM cedict_entries WHERE simplified = '说话'`).Scan(&trad); err != nil {
		t.Fatal(err)
	}
	if trad != "說話" {
		t.Errorf("traditional = %q, want 說話", trad)
	}
}

func TestTraditionalForms(t *testing.T) {
	s := openTestDB(t)
	importDict(t, s, "en",
		dictEntry("說話", "说话", "to speak"),
		dictEntry("說", "说", "to say"),
		dictEntry("話", "话", "speech"),
		dictEntry("門", "门", "door"),
		dictEntry("窗", "窗", "window"),
		dictEntry("乾", "干", "dry"),
		dictEntry("幹", "干", "to do"),
		dictEntry("干", "干", "to concern"),
		dictEntry("人", "人", "person"),
	)
	// HanDeDict repeats a form CC-CEDICT has: it counts once.
	importDict(t, s, "de", dictEntry("說話", "说话", "sprechen"))

	got, err := traditionalForms(context.Background(), s.db,
		[]string{"说话", "门窗", "干", "人", "干净", "门x", "说说"})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"说话": "說話",    // word-level entry
		"门窗": "門窗",    // char by char, every char has one form
		"干":  "乾/幹/干", // all forms, in dictionary order
		"人":  "",      // the same form in both scripts
		"干净": "",      // 干 has more than one form, 净 is not in the dictionary
		"门x": "門x",    // a char that is not in the dictionary stays as it is
		"说说": "說說",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("traditionalForms = %v, want %v", got, want)
	}
}

func TestRefreshLibrary_FillsTraditional(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	lib := seedBareLibraryWord(t, s, "说话", "shuō huà")
	importDict(t, s, "en", dictEntry("説話", "说话", "to speak"), dictEntry("說", "说", "to say"), dictEntry("話", "话", "speech"))
	if _, err := s.RefreshLibrary(ctx); err != nil {
		t.Fatal(err)
	}
	if got := wordTraditional(t, s, testLibraryUserID, lib); got != "説話" {
		t.Errorf("library traditional = %q, want 説話", got)
	}

	// A new dictionary version fixes the form: library words take it.
	if _, err := s.ImportDictionaryEntries(ctx, "en", []models.DictionaryEntry{
		dictEntry("說話", "说话", "to speak"), dictEntry("說", "说", "to say"), dictEntry("話", "话", "speech"),
	}, true); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RefreshLibrary(ctx); err != nil {
		t.Fatal(err)
	}
	if got := wordTraditional(t, s, testLibraryUserID, lib); got != "說話" {
		t.Errorf("library traditional after fix = %q, want 說話", got)
	}
}

func TestRefreshLibrary_FillsEmptyTraditionalOfOwnWordsOnly(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	user := newTestUser(t, s, "trad-own@test.local")
	// Own words from before the dictionary had traditional forms.
	empty, err := s.CreateWord(ctx, user, models.CreateWordRequest{ZhText: "门窗", Translations: map[string][]string{"en": {"doors"}}})
	if err != nil {
		t.Fatal(err)
	}
	edited, err := s.CreateWord(ctx, user, models.CreateWordRequest{ZhText: "门口", Traditional: "門口!", Translations: map[string][]string{"en": {"doorway"}}})
	if err != nil {
		t.Fatal(err)
	}
	if got := storedTraditional(t, s, empty); got != "<nil>" {
		t.Fatalf("own word without dictionary data = %q, want NULL", got)
	}

	importDict(t, s, "en", dictEntry("門", "门", "door"), dictEntry("窗", "窗", "window"), dictEntry("口", "口", "mouth"))
	if _, err := s.RefreshLibrary(ctx); err != nil {
		t.Fatal(err)
	}
	if got := wordTraditional(t, s, user, empty); got != "門窗" {
		t.Errorf("own word traditional = %q, want 門窗", got)
	}
	if got := wordTraditional(t, s, user, edited); got != "門口!" {
		t.Errorf("edited own word traditional = %q, want 門口! (kept)", got)
	}
}

func TestCreateWord_FillsTraditional(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	user := newTestUser(t, s, "trad-create@test.local")
	importDict(t, s, "en", dictEntry("說話", "说话", "to speak"), dictEntry("門", "门", "door"), dictEntry("窗", "窗", "window"))

	// 说话 is in the dictionary: a library reference that inherits the form.
	ref, err := s.CreateWord(ctx, user, models.CreateWordRequest{ZhText: "说话", Translations: map[string][]string{"en": {"to speak"}}})
	if err != nil {
		t.Fatal(err)
	}
	if got := wordTraditional(t, s, user, ref); got != "說話" {
		t.Errorf("reference traditional = %q, want 說話", got)
	}
	if got := storedTraditional(t, s, ref); got != "<nil>" {
		t.Errorf("reference stores %q, want NULL (inherits)", got)
	}

	// 门窗 is not: an own word, filled char by char.
	own, err := s.CreateWord(ctx, user, models.CreateWordRequest{ZhText: "门窗", Translations: map[string][]string{"en": {"doors"}}})
	if err != nil {
		t.Fatal(err)
	}
	if got := wordTraditional(t, s, user, own); got != "門窗" {
		t.Errorf("own word traditional = %q, want 門窗", got)
	}
}

func TestUpdateWord_Traditional(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	user := newTestUser(t, s, "trad-update@test.local")
	importDict(t, s, "en", dictEntry("說話", "说话", "to speak"))
	ref, err := s.CreateWord(ctx, user, models.CreateWordRequest{ZhText: "说话", Translations: map[string][]string{"en": {"to speak"}}})
	if err != nil {
		t.Fatal(err)
	}
	update := func(trad *string) {
		t.Helper()
		if err := s.UpdateWord(ctx, user, ref, models.UpdateWordRequest{
			ZhText: "说话", Traditional: trad,
			Translations: map[string][]string{"en": {"to speak"}}, TranslationSources: map[string][]string{"en": {"cedict"}},
		}); err != nil {
			t.Fatal(err)
		}
	}
	str := func(v string) *string { return &v }

	update(str("説話"))
	if got := wordTraditional(t, s, user, ref); got != "説話" {
		t.Errorf("override = %q, want 説話", got)
	}
	update(nil) // a client that does not send the field keeps it
	if got := wordTraditional(t, s, user, ref); got != "説話" {
		t.Errorf("after update without the field = %q, want 説話", got)
	}
	diff, err := s.LibraryDiff(ctx, user, ref)
	if err != nil {
		t.Fatal(err)
	}
	if want := (&models.PinyinChange{Mine: "説話", Library: "說話"}); !reflect.DeepEqual(diff.Traditional, want) {
		t.Errorf("diff.Traditional = %+v, want %+v", diff.Traditional, want)
	}
	if err := s.ResetToLibrary(ctx, user, ref); err != nil {
		t.Fatal(err)
	}
	if got := storedTraditional(t, s, ref); got != "<nil>" {
		t.Errorf("after reset stores %q, want NULL", got)
	}
	if got := wordTraditional(t, s, user, ref); got != "說話" {
		t.Errorf("after reset = %q, want 說話", got)
	}

	// Saving the library form again stores no override.
	update(str("說話"))
	if got := storedTraditional(t, s, ref); got != "<nil>" {
		t.Errorf("library form stores %q, want NULL", got)
	}
	if diff, _ := s.LibraryDiff(ctx, user, ref); diff.Traditional != nil {
		t.Errorf("diff.Traditional = %+v, want nil", diff.Traditional)
	}
}

func TestGetWords_ReturnsTraditional(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	user := newTestUser(t, s, "trad-list@test.local")
	importDict(t, s, "en", dictEntry("說話", "说话", "to speak"))
	if _, err := s.CreateWord(ctx, user, models.CreateWordRequest{ZhText: "说话", Translations: map[string][]string{"en": {"to speak"}}}); err != nil {
		t.Fatal(err)
	}
	words, _, err := s.GetWords(ctx, user, "", 1, 50, "", "", nil, false, false, "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(words) != 1 || words[0].Traditional != "說話" {
		t.Errorf("words = %+v, want 说话 with 說話", words)
	}
}

func TestUpdateWord_TextChangeLooksUpTraditionalAgain(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	user := newTestUser(t, s, "trad-rename@test.local")
	importDict(t, s, "en", dictEntry("說話", "说话", "to speak"), dictEntry("門", "门", "door"), dictEntry("窗", "窗", "window"))
	ref, err := s.CreateWord(ctx, user, models.CreateWordRequest{ZhText: "说话", Translations: map[string][]string{"en": {"to speak"}}})
	if err != nil {
		t.Fatal(err)
	}
	override := "説話"
	if err := s.UpdateWord(ctx, user, ref, models.UpdateWordRequest{
		ZhText: "说话", Traditional: &override, Translations: map[string][]string{"en": {"to speak"}},
	}); err != nil {
		t.Fatal(err)
	}
	// The reference becomes an own word 门窗: its form is 門窗, not the old one.
	if err := s.UpdateWord(ctx, user, ref, models.UpdateWordRequest{
		ZhText: "门窗", Translations: map[string][]string{"en": {"doors"}},
	}); err != nil {
		t.Fatal(err)
	}
	if got := wordTraditional(t, s, user, ref); got != "門窗" {
		t.Errorf("traditional = %q, want 門窗", got)
	}
	// A form sent with a text change is stored as it is: the word is no
	// reference any more, so even the old library form is an own value.
	ref2, err := s.CreateWord(ctx, user, models.CreateWordRequest{ZhText: "说话", Translations: map[string][]string{"en": {"to speak"}}})
	if err != nil {
		t.Fatal(err)
	}
	ref = ref2
	form := "說話"
	if err := s.UpdateWord(ctx, user, ref, models.UpdateWordRequest{
		ZhText: "门口", Traditional: &form, Translations: map[string][]string{"en": {"doors"}},
	}); err != nil {
		t.Fatal(err)
	}
	if got := storedTraditional(t, s, ref); got != "說話" {
		t.Errorf("stored = %q, want 說話", got)
	}
}

func TestToSimplified(t *testing.T) {
	s := openTestDB(t)
	importDict(t, s, "en",
		dictEntry("說", "说", "to say"),
		dictEntry("話", "话", "speech"),
		dictEntry("乾", "干", "dry"),
		dictEntry("乾", "乾", "male principle"),
		dictEntry("髮", "发", "hair"),
		dictEntry("說話", "说话", "to speak"),
		dictEntry("麼", "么", "interrogative suffix"),
		dictEntry("么", "幺", "youngest"),
	)
	cases := []struct{ text, hint, want string }{
		{"說話", "说话", "说话"},
		{"說话", "说话", "说话"}, // mixed scripts
		{"说话", "说话", "说话"}, // already simplified
		{"乾", "干", "干"},    // more than one simplified form: the hint picks it
		{"乾", "乾坤", "乾"},   // the hint wants 乾 itself
		{"乾", "", "乾"},     // ambiguous without a hint: kept as typed
		{"髮", "", "发"},     // one simplified form
		{"說x", "", "说x"},   // a char the dictionary does not have stays
		{"么", "么", "么"},    // already simplified, also the traditional of 幺 (issue #674)
		{"什么", "", "什么"},   // the same without a hint
		{"什麼", "什么", "什么"}, // traditional form still converts
	}
	for _, c := range cases {
		got, err := s.ToSimplified(context.Background(), c.text, c.hint)
		if err != nil {
			t.Fatal(err)
		}
		if got != c.want {
			t.Errorf("ToSimplified(%q, %q) = %q, want %q", c.text, c.hint, got, c.want)
		}
	}
}

func TestChineseForms(t *testing.T) {
	s := openTestDB(t)
	importDict(t, s, "en",
		dictEntry("說", "说", "to say"),
		dictEntry("話", "话", "speech"),
		dictEntry("門", "门", "door"),
		dictEntry("乾", "干", "dry"),
		dictEntry("幹", "干", "to do"),
		dictEntry("乾", "乾", "male principle"),
		dictEntry("說話", "说话", "to speak"),
		dictEntry("頭髮", "头发", "hair"),
		dictEntry("發", "发", "to send"),
		dictEntry("髮", "发", "hair"),
	)
	cases := []struct{ text, simplified, traditional string }{
		{"说话", "说话", "說話"}, // simplified word in the dictionary
		{"說話", "说话", "說話"}, // traditional word in the dictionary
		{"门窗", "门窗", "門窗"}, // not in the dictionary: char by char
		{"門窗", "门窗", "門窗"}, // traditional, char by char
		{"頭髮", "头发", "頭髮"}, // the word picks 髮 (发 has two forms)
		{"干", "干", "乾/幹"},  // all forms of an ambiguous word
		{"乾", "乾", ""},     // also a simplified word: kept
		{"人", "人", ""},     // the same in both scripts
		{"", "", ""},
	}
	for _, c := range cases {
		simp, trad, err := s.ChineseForms(context.Background(), c.text)
		if err != nil {
			t.Fatal(err)
		}
		if simp != c.simplified || trad != c.traditional {
			t.Errorf("ChineseForms(%q) = %q, %q; want %q, %q", c.text, simp, trad, c.simplified, c.traditional)
		}
	}
}
