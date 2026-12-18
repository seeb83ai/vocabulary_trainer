package handlers_test

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"reflect"
	"sort"
	"strings"
	"testing"
	"vocabulary_trainer/db"
	"vocabulary_trainer/handlers"
	"vocabulary_trainer/models"

	"github.com/go-chi/chi/v5"
)

type ankiParseResponse struct {
	Tag       string `json:"tag"`
	NoteTypes []struct {
		ID      int64    `json:"id"`
		Name    string   `json:"name"`
		Fields  []string `json:"fields"`
		Mapping []string `json:"mapping"`
	} `json:"note_types"`
	Notes []struct {
		NoteType       int64    `json:"note_type"`
		Fields         []string `json:"fields"`
		Tags           []string `json:"tags"`
		Suspended      bool     `json:"suspended"`
		ExistingFields []int    `json:"existing_fields"`
	} `json:"notes"`
}

func parseAnkiFixture(t *testing.T, r http.Handler, name string) ankiParseResponse {
	t.Helper()
	data, err := os.ReadFile("../db/testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	rec := doMultipart(t, r, "/api/words/anki/parse", nil, string(data))
	if rec.Code != http.StatusOK {
		t.Fatalf("parse %s: status %d: %s", name, rec.Code, rec.Body.String())
	}
	var resp ankiParseResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	return resp
}

func TestAnkiParse_ReturnsCleanedNoteFields(t *testing.T) {
	r := newRouter(openTestDB(t))
	resp := parseAnkiFixture(t, r, "anki-modern.apkg")

	byFirst := map[string][]string{}
	for _, n := range resp.Notes {
		byFirst[n.Fields[0]] = n.Fields
	}
	if want := []string{"谢谢", "xiè xie", "thank you\nthanks", ""}; !reflect.DeepEqual(byFirst["谢谢"], want) {
		t.Errorf("谢谢 fields = %q, want %q", byFirst["谢谢"], want)
	}
	if got := byFirst["再见"]; len(got) < 3 || got[2] != "goodbye" {
		t.Errorf("再见 fields = %q, want meaning %q without the sound tag", got, "goodbye")
	}
}

func TestAnkiParse_RemovesClozeMarkup(t *testing.T) {
	r := newRouter(openTestDB(t))
	resp := parseAnkiFixture(t, r, "anki-legacy.apkg")
	for _, n := range resp.Notes {
		if n.Fields[0] == "学习" {
			return
		}
	}
	t.Errorf("no note with the cloze text 学习: %+v", resp.Notes)
}

func TestAnkiParse_GuessesFieldMapping(t *testing.T) {
	r := newRouter(openTestDB(t))
	for _, name := range []string{"anki-modern.apkg", "anki-legacy.apkg"} {
		t.Run(name, func(t *testing.T) {
			resp := parseAnkiFixture(t, r, name)
			got := map[string][]string{}
			for _, nt := range resp.NoteTypes {
				got[nt.Name] = nt.Mapping
			}
			want := map[string][]string{
				// By field name; Example is a second, longer Chinese field.
				"Chinese (basic)": {"chinese", "pinyin", "en", "ignore"},
				// By content: German meanings, pinyin in Extra.
				"Vokabeln": {"chinese", "de", "pinyin"},
				"Cloze":    {"chinese", "pinyin"},
			}
			for nt, w := range want {
				if !reflect.DeepEqual(got[nt], w) {
					t.Errorf("%s mapping = %v, want %v", nt, got[nt], w)
				}
			}
		})
	}
}

func TestAnkiParse_SuggestsDeckTagAndPrefixesNoteTags(t *testing.T) {
	r := newRouter(openTestDB(t))
	resp := parseAnkiFixture(t, r, "anki-modern.apkg")
	// Common deck of Chinese::HSK1 and Chinese::HSK1::Lesson 2.
	if resp.Tag != "anki-chinese-hsk1" {
		t.Errorf("tag = %q, want anki-chinese-hsk1", resp.Tag)
	}
	tags := map[string][]string{}
	for _, n := range resp.Notes {
		tags[n.Fields[0]] = n.Tags
	}
	// leech and marked are Anki system tags.
	if want := []string{"anki-lesson1"}; !reflect.DeepEqual(tags["谢谢"], want) {
		t.Errorf("谢谢 tags = %v, want %v", tags["谢谢"], want)
	}
	if want := []string{"anki-lesson-two"}; !reflect.DeepEqual(tags["說話"], want) {
		t.Errorf("說話 tags = %v, want %v", tags["說話"], want)
	}
	if tags["再见"] == nil || len(tags["再见"]) != 0 {
		t.Errorf("再见 tags = %#v, want empty list", tags["再见"])
	}
}

func TestAnkiParse_MarksFieldsThatMatchExistingWords(t *testing.T) {
	r := newRouter(openTestDB(t))
	rec := do(t, r, http.MethodPost, "/api/words", models.CreateWordRequest{
		ZhText: "你好", Translations: map[string][]string{"en": {"hi"}},
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create word: %d %s", rec.Code, rec.Body.String())
	}
	resp := parseAnkiFixture(t, r, "anki-modern.apkg")
	for _, n := range resp.Notes {
		switch n.Fields[0] {
		case "你好":
			// The Example field 你好，老师！ is another word.
			if !reflect.DeepEqual(n.ExistingFields, []int{0}) {
				t.Errorf("你好 existing_fields = %v, want [0]", n.ExistingFields)
			}
		case "谢谢":
			if n.ExistingFields == nil || len(n.ExistingFields) != 0 {
				t.Errorf("谢谢 existing_fields = %#v, want empty list", n.ExistingFields)
			}
		}
	}
}

func TestAnkiParse_GuessesTraditionalFieldFromDictionary(t *testing.T) {
	s := openTestDB(t)
	seedTraditionalDict(t, s)
	resp := parseAnkiFixture(t, newRouter(s), "anki-modern.apkg")
	for _, nt := range resp.NoteTypes {
		if nt.Name != "Pairs" {
			continue
		}
		if want := []string{"chinese", "traditional", "en"}; !reflect.DeepEqual(nt.Mapping, want) {
			t.Errorf("Pairs mapping = %v, want %v", nt.Mapping, want)
		}
		return
	}
	t.Fatal("no Pairs note type")
}

func ankiRouterWithLimits(s *db.Store, maxBytes int64, maxRows int) http.Handler {
	h := &handlers.AnkiHandler{Store: s, MaxBytes: maxBytes, MaxRows: maxRows}
	r := chi.NewRouter()
	r.Use(handlers.WithUserID(2))
	r.Post("/api/words/anki/parse", h.Parse)
	return r
}

func TestAnkiParse_Errors(t *testing.T) {
	s := openTestDB(t)
	apkg, err := os.ReadFile("../db/testdata/anki-modern.apkg")
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name     string
		router   http.Handler
		file     string
		wantCode int
		wantText string
	}{
		{"no file", newRouter(s), "", http.StatusBadRequest, "file is required"},
		{"not apkg", newRouter(s), "chinese,en\n你好,hello\n", http.StatusBadRequest, "not an Anki deck"},
		{"too many notes", ankiRouterWithLimits(s, 0, 3), string(apkg), http.StatusBadRequest, "too many notes (max 3)"},
		{"too large", ankiRouterWithLimits(s, 1024, 0), string(apkg), http.StatusRequestEntityTooLarge, "Include media"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rec := doMultipart(t, c.router, "/api/words/anki/parse", nil, c.file)
			if rec.Code != c.wantCode || !strings.Contains(rec.Body.String(), c.wantText) {
				t.Errorf("got %d %s, want %d with %q", rec.Code, rec.Body.String(), c.wantCode, c.wantText)
			}
		})
	}
}

type ankiImportWord struct {
	Chinese      string              `json:"chinese"`
	Pinyin       string              `json:"pinyin,omitempty"`
	Traditional  string              `json:"traditional,omitempty"`
	Translations map[string][]string `json:"translations"`
	Tags         []string            `json:"tags,omitempty"`
}

type ankiImportRequest struct {
	Tags     []string         `json:"tags"`
	Existing string           `json:"existing,omitempty"`
	Words    []ankiImportWord `json:"words"`
}

func importAnki(t *testing.T, r http.Handler, req ankiImportRequest) map[string]int {
	t.Helper()
	rec := do(t, r, http.MethodPost, "/api/words/anki/import", req)
	if rec.Code != http.StatusOK {
		t.Fatalf("import: %d %s", rec.Code, rec.Body.String())
	}
	var resp map[string]int
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	return resp
}

func wordByText(t *testing.T, s *db.Store, zh string) *models.WordDetail {
	t.Helper()
	ctx := context.Background()
	id, err := s.GetWordIDByZhText(ctx, 2, zh)
	if err != nil || id == 0 {
		t.Fatalf("no word %s: %v", zh, err)
	}
	w, err := s.GetWordByID(ctx, 2, id)
	if err != nil {
		t.Fatal(err)
	}
	return w
}

func TestAnkiImport_CreatesWords(t *testing.T) {
	s := openTestDB(t)
	r := newRouter(s)
	resp := importAnki(t, r, ankiImportRequest{
		Tags: []string{"anki-hsk1"},
		Words: []ankiImportWord{
			{Chinese: "你好", Pinyin: "nǐ hǎo", Translations: map[string][]string{"en": {"hello", "hi"}}, Tags: []string{"anki-lesson1"}},
			{Chinese: "喝", Translations: map[string][]string{"de": {"trinken"}}},
		},
	})
	if resp["imported"] != 2 || resp["updated"] != 0 || resp["skipped"] != 0 {
		t.Errorf("resp = %v, want 2 imported", resp)
	}
	hello := wordByText(t, s, "你好")
	if !reflect.DeepEqual(hello.Translations["en"], []string{"hello", "hi"}) {
		t.Errorf("你好 en = %v", hello.Translations["en"])
	}
	if hello.Pinyin == nil || *hello.Pinyin != "nǐ hǎo" {
		t.Errorf("你好 pinyin = %v", hello.Pinyin)
	}
	if want := []string{"anki-hsk1", "anki-lesson1"}; !reflect.DeepEqual(sortedCopy(hello.Tags), want) {
		t.Errorf("你好 tags = %v, want %v", hello.Tags, want)
	}
	if drink := wordByText(t, s, "喝"); drink.Pinyin == nil || *drink.Pinyin == "" {
		t.Error("喝 has no pinyin, want the generated pinyin")
	}
}

func sortedCopy(list []string) []string {
	out := append([]string(nil), list...)
	sort.Strings(out)
	return out
}

func seedOwnWord(t *testing.T, r http.Handler) {
	t.Helper()
	rec := do(t, r, http.MethodPost, "/api/words", models.CreateWordRequest{
		ZhText: "你好", Pinyin: "ni3 hao3", Translations: map[string][]string{"en": {"hello"}}, Tags: []string{"mine"},
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create word: %d %s", rec.Code, rec.Body.String())
	}
}

func TestAnkiImport_ExistingWordAddKeepsTranslationsAndTags(t *testing.T) {
	s := openTestDB(t)
	r := newRouter(s)
	seedOwnWord(t, r)
	resp := importAnki(t, r, ankiImportRequest{
		Tags: []string{"anki-hsk1"},
		Words: []ankiImportWord{{Chinese: "你好", Pinyin: "nǐ hǎo",
			Translations: map[string][]string{"en": {"Hello", "hi"}, "de": {"hallo"}}}},
	})
	if resp["imported"] != 0 || resp["updated"] != 1 {
		t.Errorf("resp = %v, want 1 updated", resp)
	}
	w := wordByText(t, s, "你好")
	if want := []string{"hello", "hi"}; !reflect.DeepEqual(w.Translations["en"], want) {
		t.Errorf("en = %v, want %v (Hello is the same as hello)", w.Translations["en"], want)
	}
	if want := []string{"hallo"}; !reflect.DeepEqual(w.Translations["de"], want) {
		t.Errorf("de = %v, want %v", w.Translations["de"], want)
	}
	if w.Pinyin == nil || *w.Pinyin != "ni3 hao3" {
		t.Errorf("pinyin = %v, want the learner's ni3 hao3", w.Pinyin)
	}
	if want := []string{"anki-hsk1", "mine"}; !reflect.DeepEqual(sortedCopy(w.Tags), want) {
		t.Errorf("tags = %v, want %v", w.Tags, want)
	}
}

func TestAnkiImport_ExistingWordReplace(t *testing.T) {
	s := openTestDB(t)
	r := newRouter(s)
	seedOwnWord(t, r)
	importAnki(t, r, ankiImportRequest{
		Tags: []string{"anki-hsk1"}, Existing: "replace",
		Words: []ankiImportWord{{Chinese: "你好", Pinyin: "nǐ hǎo",
			Translations: map[string][]string{"en": {"hi"}}}},
	})
	w := wordByText(t, s, "你好")
	if want := []string{"hi"}; !reflect.DeepEqual(w.Translations["en"], want) {
		t.Errorf("en = %v, want %v", w.Translations["en"], want)
	}
	if w.Pinyin == nil || *w.Pinyin != "nǐ hǎo" {
		t.Errorf("pinyin = %v, want nǐ hǎo", w.Pinyin)
	}
	if want := []string{"anki-hsk1", "mine"}; !reflect.DeepEqual(sortedCopy(w.Tags), want) {
		t.Errorf("tags = %v, want %v", w.Tags, want)
	}
}

func TestAnkiImport_TraditionalWordBecomesSimplified(t *testing.T) {
	s := openTestDB(t)
	seedTraditionalDict(t, s)
	importAnki(t, newRouter(s), ankiImportRequest{
		Tags:  []string{"anki"},
		Words: []ankiImportWord{{Chinese: "說話", Translations: map[string][]string{"en": {"to speak"}}}},
	})
	if w := wordByText(t, s, "说话"); w.Traditional != "說話" {
		t.Errorf("traditional = %q, want 說話", w.Traditional)
	}
}

func TestAnkiImport_Validation(t *testing.T) {
	s := openTestDB(t)
	r := newRouter(s)
	words := []ankiImportWord{{Chinese: "你好", Translations: map[string][]string{"en": {"hi"}}}}
	cases := []struct {
		name string
		req  ankiImportRequest
		want string
	}{
		{"no tags", ankiImportRequest{Words: words}, "tags is required"},
		{"long tag", ankiImportRequest{Tags: []string{strings.Repeat("x", 51)}, Words: words}, "tag too long"},
		{"bad mode", ankiImportRequest{Tags: []string{"a"}, Existing: "merge", Words: words}, "existing must be add or replace"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rec := do(t, r, http.MethodPost, "/api/words/anki/import", c.req)
			if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), c.want) {
				t.Errorf("got %d %s, want 400 with %q", rec.Code, rec.Body.String(), c.want)
			}
		})
	}

	resp := importAnki(t, r, ankiImportRequest{Tags: []string{"a"}, Words: []ankiImportWord{
		{Chinese: "你好", Translations: map[string][]string{"en": {" "}}},
		{Chinese: " ", Translations: map[string][]string{"en": {"x"}}},
	}})
	if resp["skipped"] != 2 || resp["imported"] != 0 {
		t.Errorf("resp = %v, want 2 skipped", resp)
	}
}
