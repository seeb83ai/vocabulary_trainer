package db

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"testing"
	"time"
	"vocabulary_trainer/models"
)

func TestGetSentenceVocab_FocusIsKnownWordsOfTags_AllowedIsAllKnownWords(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	now := time.Now().UTC()
	rice := seedWordWithTags(t, s, "米饭", "mǐ fàn", []string{"rice"}, []string{"topic-food"})
	eat := seedWordWithTags(t, s, "吃", "chī", []string{"eat"}, []string{"topic-food"})
	seedWordWithTags(t, s, "面条", "miàn tiáo", []string{"noodles"}, []string{"topic-food"}) // never reviewed
	wo := seedWordWithTags(t, s, "我", "wǒ", []string{"I"}, []string{"hsk1"})
	markReviewed(t, s, rice, 1, 1, now)
	markReviewed(t, s, eat, 1, 1, now)
	markReviewed(t, s, wo, 1, 1, now)

	v, err := s.GetSentenceVocab(ctx, testUserID, []string{"topic-food"}, SentenceFocusAll, true, 30, SentenceUsageSentences)
	if err != nil {
		t.Fatal(err)
	}
	focus := slices.Sorted(slices.Values(v.Focus))
	if !slices.Equal(focus, []string{"吃", "米饭"}) {
		t.Errorf("focus = %v, want [吃 米饭]", focus)
	}
	allowed := slices.Sorted(slices.Values(v.Allowed))
	if !slices.Equal(allowed, []string{"吃", "我", "米饭"}) {
		t.Errorf("allowed = %v, want [吃 我 米饭]", allowed)
	}
}

func TestGetSentenceVocab_FocusPrefersWordsLeastUsedInSentences(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	now := time.Now().UTC()
	for _, id := range []int64{
		seedWordWithTags(t, s, "米饭", "mǐ fàn", []string{"rice"}, []string{"topic-food"}),
		seedWordWithTags(t, s, "吃", "chī", []string{"eat"}, []string{"topic-food"}),
		seedWordWithTags(t, s, "面条", "miàn tiáo", []string{"noodles"}, []string{"topic-food"}),
		seedWord(t, s, "我", "wǒ", []string{"I"}),
	} {
		markReviewed(t, s, id, 1, 1, now)
	}
	seedWordWithTags(t, s, "我吃米饭。", "wǒ chī mǐ fàn.", []string{"I eat rice."}, []string{"food_s"})
	seedWordWithTags(t, s, "米饭，米饭！", "mǐ fàn, mǐ fàn!", []string{"Rice, rice!"}, []string{"food_s"})

	v, err := s.GetSentenceVocab(ctx, testUserID, []string{"topic-food"}, SentenceFocusAll, true, 2, SentenceUsageSentences)
	if err != nil {
		t.Fatal(err)
	}
	// 面条 is in no sentence, 吃 in one, 米饭 three times.
	if !slices.Equal(v.Focus, []string{"面条", "吃"}) {
		t.Errorf("focus = %v, want [面条 吃]", v.Focus)
	}
}

func TestSentenceVocabCheck_AcceptsKnownWordsOnlyAndBuildsPinyin(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	now := time.Now().UTC()
	for _, id := range []int64{
		seedWord(t, s, "我", "wǒ", []string{"I"}),
		seedWord(t, s, "吃", "chī", []string{"eat"}),
		seedWord(t, s, "米饭", "mǐ fàn", []string{"rice"}),
		seedWord(t, s, "你", "nǐ", []string{"you"}),
	} {
		markReviewed(t, s, id, 1, 1, now)
	}
	seedWordWithTags(t, s, "我吃米饭。", "wǒ chī mǐ fàn.", []string{"I eat rice."}, []string{"food_s"})
	seedWord(t, s, "你吃", "nǐ chī", []string{"not reviewed yet"})

	v, err := s.GetSentenceVocab(ctx, testUserID, nil, SentenceFocusAll, true, 30, SentenceUsageSentences)
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		text, pinyin string
		ok           bool
	}{
		{"你吃米饭，我吃米饭！", "nǐ chī mǐ fàn, wǒ chī mǐ fàn!", true},
		{"你吃面条。", "", false},  // 面条 is not known
		{" 我吃米饭。", "", false}, // the user already has this sentence
		{"你吃？", "", false},    // the user has this word (not reviewed yet)
		{"米饭！", "", false},    // one word is no sentence: adding it would tag the word as a sentence
	}
	for _, c := range cases {
		pinyin, ok := v.Check(c.text)
		if ok != c.ok || pinyin != c.pinyin {
			t.Errorf("Check(%q) = %q, %v; want %q, %v", c.text, pinyin, ok, c.pinyin, c.ok)
		}
	}
}

// setDifficulty sets the fields that rank a word for the Hardest focus.
func setDifficulty(t *testing.T, s *Store, wordID int64, correct, attempts int, easiness float64) {
	t.Helper()
	markReviewed(t, s, wordID, correct, attempts, time.Now())
	if _, err := s.db.Exec(`UPDATE sm2_progress SET easiness = ? WHERE word_id = ?`, easiness, wordID); err != nil {
		t.Fatal(err)
	}
}

func TestGetSentenceVocab_HardestFocusRanksLowAccuracyThenLowEasinessFirst(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	setDifficulty(t, s, seedWord(t, s, "米饭", "mǐ fàn", []string{"rice"}), 9, 10, 2.5)
	setDifficulty(t, s, seedWord(t, s, "吃", "chī", []string{"eat"}), 3, 10, 2.5)
	setDifficulty(t, s, seedWord(t, s, "面条", "miàn tiáo", []string{"noodles"}), 0, 2, 1.3) // too few attempts
	setDifficulty(t, s, seedWord(t, s, "喝", "hē", []string{"drink"}), 3, 10, 1.5)

	v, err := s.GetSentenceVocab(ctx, testUserID, nil, SentenceFocusHardest, false, 30, SentenceUsageSentences)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"喝", "吃", "米饭", "面条"}; !slices.Equal(v.Focus, want) {
		t.Errorf("focus = %v, want %v", v.Focus, want)
	}
}

func TestGetSentenceVocab_EvenCoverageComesFirstAndFocusBreaksTies(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	setDifficulty(t, s, seedWord(t, s, "米饭", "mǐ fàn", []string{"rice"}), 9, 10, 2.5)
	setDifficulty(t, s, seedWord(t, s, "吃", "chī", []string{"eat"}), 1, 10, 2.5) // hardest, but already in a sentence
	setDifficulty(t, s, seedWord(t, s, "喝", "hē", []string{"drink"}), 5, 10, 2.5)
	seedWordWithTags(t, s, "吃米饭！", "chī mǐ fàn!", []string{"Eat rice!"}, []string{"food_s"})
	seedWordWithTags(t, s, "吃，吃！", "chī, chī!", []string{"Eat, eat!"}, []string{"food_s"})

	v, err := s.GetSentenceVocab(ctx, testUserID, nil, SentenceFocusHardest, true, 30, SentenceUsageSentences)
	if err != nil {
		t.Fatal(err)
	}
	// 喝 is in no sentence, 米饭 in one, 吃 in two.
	if want := []string{"喝", "米饭", "吃"}; !slices.Equal(v.Focus, want) {
		t.Errorf("focus = %v, want %v", v.Focus, want)
	}
}

func TestGetSentenceVocab_FrequentFocusRanksCommonWordsFirst(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	now := time.Now()
	markReviewed(t, s, seedWord(t, s, "米饭", "mǐ fàn", []string{"rice"}), 1, 1, now)
	markReviewed(t, s, seedWord(t, s, "吃", "chī", []string{"eat"}), 1, 1, now)
	markReviewed(t, s, seedWord(t, s, "无频词", "wú pín cí", []string{"not in the list"}), 1, 1, now)
	markReviewed(t, s, seedWord(t, s, "喝", "hē", []string{"drink"}), 1, 1, now)
	if _, err := s.db.Exec(`DELETE FROM word_frequency_lang WHERE lang = 'zh' AND word IN ('米饭','吃','无频词','喝')`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`INSERT INTO word_frequency_lang (word, lang, rank) VALUES ('米饭','zh',900), ('吃','zh',50), ('喝','zh',300), ('喝','en',1)`); err != nil {
		t.Fatal(err)
	}

	v, err := s.GetSentenceVocab(ctx, testUserID, nil, SentenceFocusFrequent, false, 30, SentenceUsageSentences)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"吃", "喝", "米饭", "无频词"}; !slices.Equal(v.Focus, want) {
		t.Errorf("focus = %v, want %v", v.Focus, want)
	}
}

func TestGetSentenceVocab_MixUpsFocusUsesKnownPairsMostMixedUpFirst(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	now := time.Now()
	rice := seedWord(t, s, "米饭", "mǐ fàn", []string{"rice"})
	eat := seedWord(t, s, "吃", "chī", []string{"eat"})
	drink := seedWord(t, s, "喝", "hē", []string{"drink"})
	noodles := seedWord(t, s, "面条", "miàn tiáo", []string{"noodles"})
	you := seedWord(t, s, "你", "nǐ", []string{"you"})  // known, no mix-up
	tea := seedWord(t, s, "茶", "chá", []string{"tea"}) // not reviewed yet
	for _, id := range []int64{rice, eat, drink, noodles, you} {
		markReviewed(t, s, id, 1, 1, now)
	}
	mixUp := func(a, b int64, mode string, n int) {
		for range n {
			if err := s.UpsertConfusion(ctx, testUserID, a, b, mode); err != nil {
				t.Fatal(err)
			}
		}
	}
	mixUp(eat, drink, "zh_to_transl", 3)
	mixUp(drink, eat, "transl_to_zh", 1)
	mixUp(eat, rice, "zh_to_transl", 2)
	mixUp(rice, noodles, "zh_to_transl", 1)
	mixUp(eat, tea, "zh_to_transl", 9) // 茶 is not known: no pair
	if _, err := s.db.Exec(`INSERT INTO confusion_pairs (user_id, zh_word_id, confused_with_component, mode, count)
		VALUES (?, ?, '米', 'zh_to_transl', 9)`, testUserID, noodles); err != nil {
		t.Fatal(err)
	}

	v, err := s.GetSentenceVocab(ctx, testUserID, nil, SentenceFocusMixUps, false, 30, SentenceUsageSentences)
	if err != nil {
		t.Fatal(err)
	}
	// 吃 6 mix-ups, 喝 4, 米饭 3, 面条 1 (component mix-ups do not count).
	if want := []string{"吃", "喝", "米饭", "面条"}; !slices.Equal(v.Focus, want) {
		t.Errorf("focus = %v, want %v", v.Focus, want)
	}
	var pairs []string
	for _, p := range v.Pairs {
		pair := []string{p[0], p[1]}
		slices.Sort(pair)
		pairs = append(pairs, pair[0]+"/"+pair[1])
	}
	slices.Sort(pairs)
	if want := []string{"吃/喝", "吃/米饭", "米饭/面条"}; !slices.Equal(pairs, want) {
		t.Errorf("pairs = %v, want %v", pairs, want)
	}
}

func TestGetSentenceVocab_RecentFocusIsFirstSeenInLast30DaysNewestFirst(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	seen := func(text string, daysAgo int) {
		id := seedWord(t, s, text, "", []string{text})
		markReviewed(t, s, id, 1, 1, time.Now())
		if _, err := s.db.Exec(`UPDATE sm2_progress SET first_seen_at = datetime('now', ?) WHERE word_id = ?`,
			fmt.Sprintf("-%d days", daysAgo), id); err != nil {
			t.Fatal(err)
		}
	}
	seen("米饭", 20)
	seen("吃", 2)
	seen("喝", 40)                                 // too old
	seedWord(t, s, "面条", "", []string{"noodles"}) // never seen

	v, err := s.GetSentenceVocab(ctx, testUserID, nil, SentenceFocusRecent, false, 30, SentenceUsageSentences)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"吃", "米饭"}; !slices.Equal(v.Focus, want) {
		t.Errorf("focus = %v, want %v", v.Focus, want)
	}
	if !slices.Contains(v.Allowed, "喝") {
		t.Errorf("allowed = %v, want 喝 as allowed word", v.Allowed)
	}
}

func TestGetSentenceVocab_TextUsageCountsWordsInTexts(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	rice := seedWord(t, s, "米饭", "mǐ fàn", []string{"rice"})
	eat := seedWord(t, s, "吃", "chī", []string{"eat"})
	for _, id := range []int64{rice, eat} {
		markReviewed(t, s, id, 1, 1, time.Now())
	}
	// 吃 is in a sentence, 米饭 in a text.
	seedWordWithTags(t, s, "吃，吃！", "chī, chī!", []string{"Eat, eat!"}, []string{"food_s"})
	id := newTestText(t, s, testUserID)
	if err := s.SaveTextResult(ctx, id, "米饭", nil, nil, []int64{rice}); err != nil {
		t.Fatal(err)
	}

	v, err := s.GetSentenceVocab(ctx, testUserID, nil, SentenceFocusAll, true, 1, SentenceUsageTexts)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(v.Focus, []string{"吃"}) {
		t.Errorf("texts usage focus = %v, want [吃]", v.Focus)
	}
	v, _ = s.GetSentenceVocab(ctx, testUserID, nil, SentenceFocusAll, true, 1, SentenceUsageSentences)
	if !slices.Equal(v.Focus, []string{"米饭"}) {
		t.Errorf("sentence usage focus = %v, want [米饭]", v.Focus)
	}
}

func TestSentenceVocabSegments_MarksKnownUnknownNamesAndPunctuation(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	wo := seedWord(t, s, "我", "wǒ", []string{"I"})
	chi := seedWord(t, s, "吃", "chī", []string{"eat"})
	rice := seedWord(t, s, "米饭", "mǐ fàn", []string{"rice"})
	for _, id := range []int64{wo, chi, rice} {
		markReviewed(t, s, id, 1, 1, time.Now())
	}
	v, err := s.GetSentenceVocab(ctx, testUserID, nil, SentenceFocusAll, false, 30, SentenceUsageTexts)
	if err != nil {
		t.Fatal(err)
	}
	got := v.Segments("小明，我吃3碗米饭和面条。", []string{"小明"})
	want := []models.TextSegment{
		{Text: "小明", Kind: models.TextSegmentName},
		{Text: "，", Kind: models.TextSegmentPunct},
		{Text: "我", Pinyin: "wǒ", WordID: wo, Kind: models.TextSegmentWord},
		{Text: "吃", Pinyin: "chī", WordID: chi, Kind: models.TextSegmentWord},
		{Text: "3", Kind: models.TextSegmentOther},
		{Text: "碗", Kind: models.TextSegmentUnknown},
		{Text: "米饭", Pinyin: "mǐ fàn", WordID: rice, Kind: models.TextSegmentWord},
		{Text: "和面条", Kind: models.TextSegmentUnknown},
		{Text: "。", Kind: models.TextSegmentPunct},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Segments =\n%+v\nwant\n%+v", got, want)
	}
}

func TestGetKnownVocab_SegmentsWithTheKnownWordsOnly(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	wo := seedWord(t, s, "我", "wǒ", []string{"I"})
	seedWord(t, s, "吃", "chī", []string{"eat"}) // never trained: unknown
	markReviewed(t, s, wo, 1, 1, time.Now())

	v, err := s.GetKnownVocab(ctx, testUserID)
	if err != nil {
		t.Fatal(err)
	}
	got := v.Segments("我吃。", nil)
	want := []models.TextSegment{
		{Text: "我", Pinyin: "wǒ", WordID: wo, Kind: models.TextSegmentWord},
		{Text: "吃", Kind: models.TextSegmentUnknown},
		{Text: "。", Kind: models.TextSegmentPunct},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Segments =\n%+v\nwant\n%+v", got, want)
	}
}

// TestKnownVocab_CountsWordsMarkedAsKnownBeforeTraining covers issue #714: a
// word marked as known before its first training counts as known in generated
// sentences, reading texts and sentence cards. It has no answers, so the
// focus options must handle 0 attempts and an empty first_seen_at.
func TestKnownVocab_CountsWordsMarkedAsKnownBeforeTraining(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	reviewed := seedWord(t, s, "米饭", "mǐ fàn", []string{"rice"})
	setDifficulty(t, s, reviewed, 1, 10, 2.5)
	if _, err := s.db.Exec(`UPDATE sm2_progress SET first_seen_at = CURRENT_TIMESTAMP WHERE word_id = ?`, reviewed); err != nil {
		t.Fatal(err)
	}
	marked := seedWord(t, s, "吃", "chī", []string{"eat"})
	mustSetKnown(t, s, marked)
	seedWord(t, s, "喝", "hē", []string{"drink"}) // unseen and not known

	v, err := s.GetKnownVocab(ctx, testUserID)
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(v.Allowed)
	if want := []string{"吃", "米饭"}; !slices.Equal(v.Allowed, want) {
		t.Errorf("allowed = %v, want %v", v.Allowed, want)
	}
	segs := v.Segments("吃米饭", nil)
	if len(segs) != 2 || segs[0].Kind != models.TextSegmentWord || segs[0].WordID != marked {
		t.Errorf("segments = %+v, want 吃 as a known word", segs)
	}

	for focus, want := range map[string][]string{
		SentenceFocusHardest: {"米饭", "吃"}, // words with fewer than 3 answers come last
		SentenceFocusRecent:  {"米饭"},      // 吃 has no first training day
	} {
		v, err := s.GetSentenceVocab(ctx, testUserID, nil, focus, false, 30, SentenceUsageSentences)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(v.Focus, want) {
			t.Errorf("%s: focus = %v, want %v", focus, v.Focus, want)
		}
		if pinyin, ok := v.Check("吃米饭。"); !ok || pinyin != "chī mǐ fàn." {
			t.Errorf("%s: Check(吃米饭。) = %q, %v, want it accepted", focus, pinyin, ok)
		}
	}
}

// TestSentenceCard_AllowsUntrainedKnownWordInSentence checks that a sentence
// with a word marked as known before its first training is eligible, and that
// the card asks for another word.
func TestSentenceCard_AllowsUntrainedKnownWordInSentence(t *testing.T) {
	s := openTestDB(t)
	wo, mai, niunai, _ := seedSentenceScenario(t, s)
	mustSetKnown(t, s, wo)
	mustSetKnown(t, s, niunai)
	markReviewed(t, s, mai, 1, 1, time.Now().Add(-time.Hour))

	card, err := s.NextSentenceBlankCard(context.Background(), testUserID, []string{"en"}, nil, "", fixedMode(models.ModeTranslToZh))
	if err != nil {
		t.Fatal(err)
	}
	if card == nil || card.WordID != mai {
		t.Errorf("card = %+v, want a card for word %d (买)", card, mai)
	}
}
