package handlers_test

import (
	"context"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"vocabulary_trainer/db"
	"vocabulary_trainer/models"
)

// intakeWord is one word as a source has it: English translations only.
type intakeWord struct {
	zh, pinyin string
	en         []string
}

// intakeSources save words that have the tag week1, each through its endpoint.
// They return the number of saved and of rejected words.
var intakeSources = []struct {
	name    string
	replace bool
	save    func(t *testing.T, s *db.Store, words ...intakeWord) (saved, rejected int)
}{
	{"add word", false, func(t *testing.T, s *db.Store, words ...intakeWord) (saved, rejected int) {
		for _, w := range words {
			rec := do(t, newRouter(s), http.MethodPost, "/api/words", models.CreateWordRequest{
				ZhText: w.zh, Pinyin: w.pinyin, Tags: []string{"week1"}, Translations: map[string][]string{"en": w.en},
			})
			switch rec.Code {
			case http.StatusCreated:
				saved++
			case http.StatusBadRequest:
				rejected++
			default:
				t.Fatalf("add word: %d %s", rec.Code, rec.Body)
			}
		}
		return saved, rejected
	}},
	{"csv", true, func(t *testing.T, s *db.Store, words ...intakeWord) (saved, rejected int) {
		csv := "chinese,pinyin,en,de\n"
		for _, w := range words {
			csv += fmt.Sprintf("%s,%s,%s,\n", w.zh, w.pinyin, strings.Join(w.en, ";"))
		}
		rec := doMultipart(t, newRouter(s), "/api/words/upload-csv", map[string]string{"tags": "week1"}, csv)
		if rec.Code != http.StatusOK {
			t.Fatalf("upload: %d %s", rec.Code, rec.Body)
		}
		var resp map[string]int
		decodeJSON(t, rec, &resp)
		return resp["total"], resp["skipped"]
	}},
	{"anki add", false, ankiSource("add")},
	{"anki replace", true, ankiSource("replace")},
}

func ankiSource(existing string) func(*testing.T, *db.Store, ...intakeWord) (int, int) {
	return func(t *testing.T, s *db.Store, words ...intakeWord) (saved, rejected int) {
		req := ankiImportRequest{Tags: []string{"week1"}, Existing: existing}
		for _, w := range words {
			req.Words = append(req.Words, ankiImportWord{Chinese: w.zh, Pinyin: w.pinyin, Translations: map[string][]string{"en": w.en}})
		}
		resp := importAnki(t, newRouter(s), req)
		return resp["total"], resp["skipped"]
	}
}

// seedTeaWord saves 喝茶 with pinyin, two tags and a dictionary translation
// per language. With reference, the word is in the dictionaries.
func seedTeaWord(t *testing.T, s *db.Store, reference bool) int64 {
	t.Helper()
	if reference {
		seedCedictEntry(t, s, "喝茶", "en", "to drink tea")
		seedCedictEntry(t, s, "喝茶", "de", "Tee trinken")
	}
	id, err := s.CreateWord(context.Background(), 2, models.CreateWordRequest{
		ZhText: "喝茶", Pinyin: "hē chá", Tags: []string{"HSK1", "food"},
		Translations:       map[string][]string{"en": {"to drink tea"}, "de": {"Tee trinken"}},
		TranslationSources: map[string][]string{"en": {"cedict"}, "de": {"cedict"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// The rules for a word that the learner has are the same for all sources
// (issue #732). They differ only in "add" or "replace".
func TestWordIntake_ExistingWord(t *testing.T) {
	for _, src := range intakeSources {
		for _, reference := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/reference=%v", src.name, reference), func(t *testing.T) {
				s := openTestDB(t)
				id := seedTeaWord(t, s, reference)

				if saved, rejected := src.save(t, s, intakeWord{zh: "喝 茶", en: []string{"to have tea"}}); saved != 1 || rejected != 0 {
					t.Fatalf("saved %d, rejected %d, want 1 and 0", saved, rejected)
				}

				w := wordByText(t, s, "喝茶")
				if w.ID != id {
					t.Errorf("id = %d, want the learner's word %d", w.ID, id)
				}
				if w.Pinyin == nil || *w.Pinyin != "hē chá" {
					t.Errorf("pinyin = %v, want hē chá", w.Pinyin)
				}
				if want := []string{"HSK1", "food", "week1"}; !reflect.DeepEqual(sortedCopy(w.Tags), want) {
					t.Errorf("tags = %v, want %v", w.Tags, want)
				}
				want := map[string][]string{"en": {"to drink tea", "to have tea"}, "de": {"Tee trinken"}}
				sources := map[string][]string{"en": {"cedict", "user"}, "de": {"cedict"}}
				deletions := 0
				if src.replace {
					want["en"], sources["en"] = []string{"to have tea"}, []string{"user"}
					if reference {
						deletions = 1
					}
				}
				if !reflect.DeepEqual(w.Translations, want) {
					t.Errorf("translations = %v, want %v", w.Translations, want)
				}
				if !reflect.DeepEqual(w.TranslationSources, sources) {
					t.Errorf("sources = %v, want %v", w.TranslationSources, sources)
				}
				rows, err := s.QueryForTest(`SELECT translation_word_id FROM translation_deletions`)
				if err != nil {
					t.Fatal(err)
				}
				if len(rows) != deletions {
					t.Errorf("%d library translations deleted, want %d", len(rows), deletions)
				}
			})
		}
	}
}

func TestWordIntake_PinyinOfTheSource(t *testing.T) {
	for _, src := range intakeSources {
		t.Run(src.name, func(t *testing.T) {
			s := openTestDB(t)
			seedTeaWord(t, s, false)
			seedWord(t, s, "喝水", "", []string{"to drink water"})
			src.save(t, s,
				intakeWord{zh: "喝茶", pinyin: "he1 cha2", en: []string{"to have tea"}},
				intakeWord{zh: "喝水", pinyin: "hē shuǐ", en: []string{"to have water"}},
				intakeWord{zh: "喝酒", en: []string{"to drink alcohol"}})
			want := map[string]string{"喝茶": "hē chá", "喝水": "hē shuǐ", "喝酒": "hē jiǔ"}
			if src.replace {
				want["喝茶"] = "he1 cha2"
			}
			for zh, pinyin := range want {
				if w := wordByText(t, s, zh); w.Pinyin == nil || *w.Pinyin != pinyin {
					t.Errorf("pinyin of %s = %q, want %q", zh, *w.Pinyin, pinyin)
				}
			}
		})
	}
}

// A new word of the dictionaries takes their pinyin before the computed one.
func TestWordIntake_NewReferenceTakesLibraryPinyin(t *testing.T) {
	for _, src := range intakeSources {
		t.Run(src.name, func(t *testing.T) {
			s := openTestDB(t)
			if err := s.SeedCedictEntryForTest(context.Background(), "银行", "en", "yín háng", "bank"); err != nil {
				t.Fatal(err)
			}
			src.save(t, s, intakeWord{zh: "银行", en: []string{"bank"}})
			w := wordByText(t, s, "银行")
			library, err := s.GetPinyinByZhText(context.Background(), db.LibraryUserID, "银行")
			if err != nil || library == nil {
				t.Fatalf("library pinyin: %v, %v", library, err)
			}
			if w.Pinyin == nil || *w.Pinyin != *library {
				t.Errorf("pinyin = %v, want %q of the library", w.Pinyin, *library)
			}
		})
	}
}

func TestWordIntake_SameWordTwice(t *testing.T) {
	for _, src := range intakeSources {
		t.Run(src.name, func(t *testing.T) {
			s := openTestDB(t)
			saved, _ := src.save(t, s,
				intakeWord{zh: "喝茶", pinyin: "hē chá", en: []string{"to drink tea"}},
				intakeWord{zh: "喝 茶", en: []string{"to have tea"}})
			if saved != 2 {
				t.Errorf("saved = %d, want 2", saved)
			}
			assertOnlyWord(t, newRouter(s), "喝茶")
			w := wordByText(t, s, "喝茶")
			want := []string{"to drink tea", "to have tea"}
			if src.replace {
				want = want[1:]
			}
			if !reflect.DeepEqual(w.Translations["en"], want) {
				t.Errorf("en = %v, want %v", w.Translations["en"], want)
			}
			if w.Pinyin == nil || *w.Pinyin != "hē chá" {
				t.Errorf("pinyin = %v, want hē chá", w.Pinyin)
			}
			if want := []string{"week1"}; !reflect.DeepEqual(w.Tags, want) {
				t.Errorf("tags = %v, want %v", w.Tags, want)
			}
		})
	}
}

func TestWordIntake_SameLimitsForAllSources(t *testing.T) {
	many := make([]string, 41)
	for i := range many {
		many[i] = fmt.Sprintf("meaning %d", i)
	}
	tooLong := map[string]intakeWord{
		"text":         {zh: strings.Repeat("茶", 201), pinyin: "chá", en: []string{"tea"}},
		"pinyin":       {zh: "喝茶", pinyin: strings.Repeat("a", 201), en: []string{"tea"}},
		"translation":  {zh: "喝茶", en: []string{strings.Repeat("x", 501)}},
		"translations": {zh: "喝茶", en: many},
	}
	for _, src := range intakeSources {
		for name, word := range tooLong {
			t.Run(src.name+"/"+name, func(t *testing.T) {
				s := openTestDB(t)
				saved, rejected := src.save(t, s, word, intakeWord{zh: "喝 茶", en: []string{strings.Repeat("ü", 500)}})
				if saved != 1 || rejected != 1 {
					t.Errorf("saved %d, rejected %d, want 1 and 1", saved, rejected)
				}
				// The rejected word leaves nothing behind, not even its spelling.
				assertOnlyWord(t, newRouter(s), "喝 茶")
			})
		}
	}
}

// Only the imports clear the review flag, as before.
func TestWordIntake_ReviewFlag(t *testing.T) {
	for _, src := range intakeSources {
		t.Run(src.name, func(t *testing.T) {
			s := openTestDB(t)
			id := seedTeaWord(t, s, false)
			if err := s.MarkWordForReview(context.Background(), 2, id); err != nil {
				t.Fatal(err)
			}
			src.save(t, s, intakeWord{zh: "喝茶", en: []string{"to have tea"}})
			if got, want := wordByText(t, s, "喝茶").NeedsReview, src.name == "add word"; got != want {
				t.Errorf("needs_review = %v, want %v", got, want)
			}
		})
	}
}
