package handlers

import (
	"context"
	"testing"
	"time"

	"vocabulary_trainer/db"
	"vocabulary_trainer/models"
)

// TestJudgeAnswer checks the verdict on a typed answer without a router.
func TestJudgeAnswer(t *testing.T) {
	const user = int64(2)
	ctx := context.WithValue(context.Background(), userIDCtxKey, user)
	s, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	// Before the words: a new word takes its traditional form from here.
	if _, err := s.ImportDictionaryEntries(ctx, "en", []models.DictionaryEntry{
		{Traditional: "它", Simplified: "它", Pinyin: "tā", Definition: "it"},
		{Traditional: "書", Simplified: "书", Pinyin: "shū", Definition: "book"},
		{Traditional: "輸", Simplified: "输", Pinyin: "shū", Definition: "to lose"},
	}, false); err != nil {
		t.Fatal(err)
	}

	ids, texts := map[string]int64{}, map[int64]string{}
	for _, w := range []struct {
		zh, pinyin string
		en         []string
		seen       bool // only a word the user has seen can be a mix-up
	}{
		{"他", "tā", []string{"he"}, false},
		{"她", "tā", []string{"she"}, true},
		{"你", "nǐ", []string{"you"}, false},
		{"大", "dà", []string{"big"}, true},
		{"她有孩子", "tā yǒu háizi", []string{"she has a child"}, true},
		{"她喜欢什么？", "tā xǐhuan shénme", []string{"what does she like?"}, false},
		{"角", "jiǎo", []string{"corner"}, false},
		{"脚", "jiǎo", []string{"foot", "base of a hill"}, true},
		{"叫", "jiào", []string{"call"}, true},
		{"段", "duàn", []string{"section", "piece"}, false},
		{"块", "kuài", []string{"piece"}, false},
		{"爱", "ài", []string{"love", "fast"}, true},
		{"快", "kuài", []string{"fast"}, true},
		{"知道", "zhīdào", []string{"know"}, false},
		{"认识", "rènshi", []string{"know", "recognize"}, true},
		{"书", "shū", []string{"book"}, false},
		{"输", "shū", []string{"to lose"}, true},
		{"更", "gèng", []string{"more"}, false},
	} {
		id, err := s.CreateWord(ctx, user, models.CreateWordRequest{
			ZhText: w.zh, Pinyin: w.pinyin, Translations: map[string][]string{"en": w.en},
		})
		if err != nil {
			t.Fatal(err)
		}
		ids[w.zh], texts[id] = id, w.zh
		if w.seen {
			if _, err := s.ExecForTest(`UPDATE sm2_progress SET first_seen_at = datetime('now') WHERE word_id = ?`, id); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := s.SeedHanziDecompositionForTest(ctx, "更", "even more; to experience"); err != nil {
		t.Fatal(err)
	}
	s.InsertComponentProgressForTest(ctx, user, "更", time.Now())
	settings, err := s.GetUserSettings(ctx, user)
	if err != nil {
		t.Fatal(err)
	}
	settings.ShowTraditional = true
	if err := s.UpdateUserSettings(ctx, user, *settings); err != nil {
		t.Fatal(err)
	}

	// want is a verdict with the text of the mixed-up word in place of its ID
	// and without the component definitions.
	type want struct {
		correct       bool
		mixedUpWith   string
		homophone     bool
		sharedMeaning string
		typedPinyin   string
	}
	const (
		toZh, voiceToZh       = models.ModeTranslToZh, models.ModeVoiceToZh
		toTransl, voiceTransl = models.ModeZhToTransl, models.ModeVoiceToTransl
	)
	h := &QuizHandler{Store: s}
	for _, tc := range []struct {
		name               string
		word, mode, answer string
		want               want
	}{
		{"correct hanzi", "他", toZh, "他", want{correct: true}},
		{"correct meaning", "他", toTransl, "He", want{correct: true}},
		{"empty answer", "他", voiceToZh, "", want{}},
		{"mix-up", "他", toZh, "大", want{mixedUpWith: "大", typedPinyin: "dà"}},
		{"mix-up of the meaning", "他", toTransl, "big", want{mixedUpWith: "大"}},
		{"not seen before: only the pinyin", "他", toZh, "你", want{typedPinyin: "nǐ"}},

		// The same sound on a voice → Chinese card (#571).
		{"#571 word of the user", "他", voiceToZh, "她", want{mixedUpWith: "她", homophone: true}},
		{"#571 word of the dictionary", "他", voiceToZh, "它", want{homophone: true}},
		{"#571 other sound", "他", voiceToZh, "大", want{mixedUpWith: "大"}},
		{"#571 unknown word", "他", voiceToZh, "踏", want{}},
		{"#571 not on a card with the meaning", "他", toZh, "她", want{mixedUpWith: "她", typedPinyin: "tā"}},

		// Another word with the same meaning (#617).
		{"#617 shared meaning", "知道", toZh, "认识", want{mixedUpWith: "认识", sharedMeaning: "know", typedPinyin: "rènshi"}},
		{"#617 not on a voice card", "知道", voiceToZh, "认识", want{mixedUpWith: "认识"}},

		// A meaning of a word with the same sound (#624).
		{"#624 same sound", "角", voiceTransl, "foot", want{mixedUpWith: "脚", homophone: true}},
		{"#624 meaning of several words", "角", voiceTransl, "base of a hill", want{mixedUpWith: "脚", homophone: true}},
		{"#624 other tone", "角", voiceTransl, "call", want{mixedUpWith: "叫"}},
		{"#624 unknown meaning", "角", voiceTransl, "table", want{}},
		{"#624 not on a card with the hanzi", "角", toTransl, "foot", want{mixedUpWith: "脚"}},

		// One other word or character with the same sound (#628).
		{"#628 one word", "她有孩子", voiceTransl, "He has a child", want{homophone: true}},
		{"#628 one word, other sound", "她有孩子", voiceTransl, "you has a child", want{}},
		{"#628 two words", "她有孩子", voiceTransl, "he has a dog", want{}},
		{"#628 one character", "她有孩子", voiceToZh, "他有孩子", want{homophone: true}},
		{"#628 one character of the dictionary", "她有孩子", voiceToZh, "它有孩子", want{homophone: true}},
		{"#628 one character, other sound", "她有孩子", voiceToZh, "你有孩子", want{}},
		{"#628 two characters", "她有孩子", voiceToZh, "他有孩们", want{}},
		{"#630 without the question mark", "她喜欢什么？", voiceToZh, "他喜欢什么", want{homophone: true}},

		// The sound must be the sound of the card (#655). The word with that
		// sound comes first (#686).
		{"#655 sound of another word", "段", voiceTransl, "love", want{mixedUpWith: "爱"}},
		{"#686 word with the same sound", "块", voiceTransl, "fast", want{mixedUpWith: "快", homophone: true}},

		// Traditional input (#674).
		{"#674 traditional form", "书", toZh, "書", want{correct: true}},
		{"#674 wrong traditional answer", "书", toZh, "輸", want{mixedUpWith: "输", typedPinyin: "shū"}},
		{"#674 traditional homophone", "书", voiceToZh, "輸", want{mixedUpWith: "输", homophone: true}},

		// Component definitions (#651).
		{"#651 component definition", "更", toTransl, "to experience", want{correct: true}},
		{"#651 not as hanzi", "更", toZh, "to experience", want{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			q, err := h.loadQuestion(ctx, ids[tc.word], tc.mode, []string{"en"})
			if err != nil {
				t.Fatal(err)
			}
			v, err := h.judgeAnswer(ctx, q, tc.answer)
			if err != nil {
				t.Fatal(err)
			}
			got := want{v.correct, texts[v.mixedUpWith], v.homophone, v.sharedMeaning, derefPinyin(v.typedPinyin)}
			if got != tc.want {
				t.Errorf("%s on %s (%s):\n got %+v\nwant %+v", tc.answer, tc.word, tc.mode, got, tc.want)
			}
			if hasDefs := v.componentDefs["en"] != ""; hasDefs != (tc.word == "更") {
				t.Errorf("component definitions = %v", v.componentDefs)
			}
		})
	}

	// The check only reads: the caller stores the mix-up after the answer.
	items, err := s.GetConfusions(ctx, user, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 0 {
		t.Errorf("judgeAnswer stored mix-ups: %+v", items)
	}
}
