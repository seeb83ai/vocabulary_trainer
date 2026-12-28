package db

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"vocabulary_trainer/models"
)

func intakeSave(t *testing.T, s *Store, opts IntakeOptions, req models.CreateWordRequest) SavedWord {
	t.Helper()
	ctx := context.Background()
	in, err := s.NewWordIntake(ctx, 2, opts)
	if err != nil {
		t.Fatal(err)
	}
	word, err := in.Save(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	return word
}

func TestNormalizeWord(t *testing.T) {
	valid := func() models.CreateWordRequest {
		return models.CreateWordRequest{ZhText: " 喝茶 ", Pinyin: " hē chá ", Traditional: " 喝茶 ",
			Translations:       map[string][]string{"en": {" ", " to drink tea "}, "de": {""}},
			TranslationSources: map[string][]string{"en": {"user", "cedict"}}}
	}
	req := valid()
	if err := NormalizeWord(&req); err != nil {
		t.Fatal(err)
	}
	want := models.CreateWordRequest{ZhText: "喝茶", Pinyin: "hē chá", Traditional: "喝茶",
		Translations:       map[string][]string{"en": {"to drink tea"}},
		TranslationSources: map[string][]string{"en": {"cedict"}}}
	if !reflect.DeepEqual(req, want) {
		t.Errorf("got %+v, want %+v", req, want)
	}

	cases := map[string]func(*models.CreateWordRequest){
		"zh_text is required":                       func(r *models.CreateWordRequest) { r.ZhText = " " },
		"zh_text too long (max 200 characters)":     func(r *models.CreateWordRequest) { r.ZhText = strings.Repeat("茶", 201) },
		"pinyin too long (max 200 characters)":      func(r *models.CreateWordRequest) { r.Pinyin = strings.Repeat("á", 201) },
		"traditional too long (max 200 characters)": func(r *models.CreateWordRequest) { r.Traditional = strings.Repeat("茶", 201) },
		"at least one translation is required":      func(r *models.CreateWordRequest) { r.Translations = map[string][]string{"en": {" "}} },
		"translation too long (max 500 characters)": func(r *models.CreateWordRequest) { r.Translations["de"] = []string{strings.Repeat("ü", 501)} },
		"too many translations (max 40)":            func(r *models.CreateWordRequest) { r.Translations["en"] = strings.Split(strings.Repeat("x,", 41), ",") },
		"too many tags (max 20)":                    func(r *models.CreateWordRequest) { r.Tags = make([]string, 21) },
		"tag too long (max 50 characters)":          func(r *models.CreateWordRequest) { r.Tags = []string{strings.Repeat("x", 51)} },
	}
	for msg, change := range cases {
		req := valid()
		change(&req)
		var invalid InvalidWordError
		if err := NormalizeWord(&req); !errors.As(err, &invalid) || err.Error() != msg {
			t.Errorf("got %v, want %q", err, msg)
		}
	}
}

func TestWordIntake_AddRestoresDeletedLibraryGloss(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	lib := seedLibraryWord(t, s, "吃", "chī", map[string][]string{"en": {"to eat", "to consume"}, "de": {"essen"}})
	ref := seedReference(t, s, 2, lib)
	if err := s.UpdateWord(ctx, 2, ref, models.UpdateWordRequest{ZhText: "吃", Pinyin: "chī",
		Translations:       map[string][]string{"en": {"to eat"}},
		TranslationSources: map[string][]string{"en": {"cedict"}}}); err != nil {
		t.Fatal(err)
	}

	// "To Eat" is the visible library gloss, "to consume" comes back, and the
	// deleted German gloss stays deleted.
	intakeSave(t, s, IntakeOptions{}, models.CreateWordRequest{ZhText: "吃", Translations: map[string][]string{"en": {"To Eat", "to consume"}}})
	wd, err := s.GetWordByID(ctx, 2, ref)
	if err != nil {
		t.Fatal(err)
	}
	if want := map[string][]string{"en": {"to consume", "to eat"}}; !reflect.DeepEqual(wd.Translations, want) {
		t.Errorf("translations = %v, want %v", wd.Translations, want)
	}
	if want := map[string][]string{"en": {"cedict", "cedict"}}; !reflect.DeepEqual(wd.TranslationSources, want) {
		t.Errorf("sources = %v, want %v", wd.TranslationSources, want)
	}
}

func TestWordIntake_AddOfKnownGlossesIsNoOverride(t *testing.T) {
	s := openTestDB(t)
	lib := seedLibraryWord(t, s, "吃", "chī", map[string][]string{"en": {"to eat"}})
	ref := seedReference(t, s, 2, lib)
	intakeSave(t, s, IntakeOptions{}, models.CreateWordRequest{ZhText: "吃", Translations: map[string][]string{"en": {"to eat"}}})
	if got := overridesUpdatedAt(t, s, ref); got != "" {
		t.Errorf("overrides_updated_at = %q, want none", got)
	}
}

func TestWordIntake_Traditional(t *testing.T) {
	word := func(zh, trad string) models.CreateWordRequest {
		return models.CreateWordRequest{ZhText: zh, Traditional: trad, Translations: map[string][]string{"en": {"x"}}}
	}
	for _, replace := range []bool{false, true} {
		s := openTestDB(t)
		opts := IntakeOptions{Replace: replace}
		with := intakeSave(t, s, opts, word("说话", "說話"))
		without := intakeSave(t, s, opts, word("门窗", ""))

		intakeSave(t, s, opts, word("说话", ""))
		if got := wordTraditional(t, s, 2, with.ID); got != "說話" {
			t.Errorf("replace=%v: no form in the source: got %q, want 說話 kept", replace, got)
		}
		intakeSave(t, s, opts, word("说话", "説話"))
		want := "說話"
		if replace {
			want = "説話"
		}
		if got := wordTraditional(t, s, 2, with.ID); got != want {
			t.Errorf("replace=%v: other form in the source: got %q, want %q", replace, got, want)
		}
		intakeSave(t, s, opts, word("门窗", "門窗"))
		if got := wordTraditional(t, s, 2, without.ID); got != "門窗" {
			t.Errorf("replace=%v: word without a form: got %q, want 門窗", replace, got)
		}
	}
}

func TestWordIntake_FailedSaveChangesNothing(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	id := seedWord(t, s, "喝茶", "hē chá", []string{"to drink tea"})
	if _, err := s.ExecForTest(`CREATE TRIGGER no_tags BEFORE INSERT ON word_tags BEGIN SELECT RAISE(ABORT, 'no tags'); END`); err != nil {
		t.Fatal(err)
	}
	in, err := s.NewWordIntake(ctx, 2, IntakeOptions{Replace: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := in.Save(ctx, models.CreateWordRequest{ZhText: "喝茶", Pinyin: "he1 cha2", Tags: []string{"week1"},
		Translations: map[string][]string{"en": {"to have tea"}}}); err == nil {
		t.Fatal("want an error")
	}
	wd, err := s.GetWordByID(ctx, 2, id)
	if err != nil {
		t.Fatal(err)
	}
	if *wd.Pinyin != "hē chá" || !reflect.DeepEqual(wd.Translations["en"], []string{"to drink tea"}) {
		t.Errorf("word changed: %q %v", *wd.Pinyin, wd.Translations)
	}
}
