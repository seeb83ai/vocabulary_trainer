package db

import (
	"context"
	"os"
	"reflect"
	"testing"

	"vocabulary_trainer/models"
)

func readAnkiFixture(t *testing.T, name string) *models.AnkiPackage {
	t.Helper()
	f, err := os.Open("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		t.Fatal(err)
	}
	pkg, err := ReadAnkiPackage(f, st.Size())
	if err != nil {
		t.Fatalf("ReadAnkiPackage(%s): %v", name, err)
	}
	return pkg
}

func TestReadAnkiPackage_ReadsNoteTypesAndNotes(t *testing.T) {
	for _, name := range []string{"anki-modern.apkg", "anki-legacy.apkg"} {
		t.Run(name, func(t *testing.T) {
			pkg := readAnkiFixture(t, name)

			fields := map[string][]string{}
			for _, nt := range pkg.NoteTypes {
				fields[nt.Name] = nt.Fields
			}
			if got, want := fields["Chinese (basic)"], []string{"Hanzi", "Pinyin", "Meaning", "Example"}; !reflect.DeepEqual(got, want) {
				t.Errorf("Chinese (basic) fields = %v, want %v", got, want)
			}
			if got, want := fields["Vokabeln"], []string{"Front", "Back", "Extra"}; !reflect.DeepEqual(got, want) {
				t.Errorf("Vokabeln fields = %v, want %v", got, want)
			}

			if len(pkg.Notes) != 10 {
				t.Fatalf("got %d notes, want 10", len(pkg.Notes))
			}
			first := pkg.Notes[0]
			if want := []string{"你好", "nǐ hǎo", "hello; hi", "你好，老师！"}; !reflect.DeepEqual(first.Fields, want) {
				t.Errorf("first note fields = %q, want %q", first.Fields, want)
			}
		})
	}
}

func TestReadAnkiPackage_ReadsDecksTagsAndSuspended(t *testing.T) {
	for _, name := range []string{"anki-modern.apkg", "anki-legacy.apkg"} {
		t.Run(name, func(t *testing.T) {
			pkg := readAnkiFixture(t, name)
			byFirst := map[string]models.AnkiNote{}
			for _, n := range pkg.Notes {
				byFirst[n.Fields[0]] = n
			}

			hello := byFirst["你好"]
			if want := []string{"Chinese::HSK1"}; !reflect.DeepEqual(hello.Decks, want) {
				t.Errorf("你好 decks = %v, want %v", hello.Decks, want)
			}
			if want := []string{"lesson1"}; !reflect.DeepEqual(hello.Tags, want) {
				t.Errorf("你好 tags = %v, want %v", hello.Tags, want)
			}
			if hello.Suspended {
				t.Error("你好 is not suspended")
			}

			speak := byFirst["說話"]
			if want := []string{"Chinese::HSK1::Lesson 2"}; !reflect.DeepEqual(speak.Decks, want) {
				t.Errorf("說話 decks = %v, want %v", speak.Decks, want)
			}
			if !byFirst["再见"].Suspended {
				t.Error("再见 has only suspended cards, want Suspended")
			}
		})
	}
}

func TestReadAnkiPackage_RejectsOtherFiles(t *testing.T) {
	f, err := os.Open("testdata/make_anki_fixtures.py")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	st, _ := f.Stat()
	if _, err := ReadAnkiPackage(f, st.Size()); err != ErrNotAnkiPackage {
		t.Errorf("err = %v, want ErrNotAnkiPackage", err)
	}
}

func TestGuessTranslationLang(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	cases := []struct {
		texts []string
		want  string
	}{
		{[]string{"hello; hi", "thank you", "to speak"}, "en"},
		{[]string{"essen; die Mahlzeit", "trinken"}, "de"},
		{[]string{"Größe", "Fuß"}, "de"},
		{[]string{"xyzzy"}, "en"},
	}
	for _, c := range cases {
		got, err := s.GuessTranslationLang(ctx, c.texts)
		if err != nil {
			t.Fatal(err)
		}
		if got != c.want {
			t.Errorf("GuessTranslationLang(%q) = %q, want %q", c.texts, got, c.want)
		}
	}
}
