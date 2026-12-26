package db

import (
	"context"
	"testing"
	"time"

	"vocabulary_trainer/models"
)

// markReviewed sets total_attempts/total_correct/due_date/first_seen_at on an
// existing word's sm2_progress row, simulating a word that has already been
// quizzed at least once.
func markReviewed(t *testing.T, s *Store, wordID int64, totalCorrect, totalAttempts int, due time.Time) {
	t.Helper()
	_, err := s.db.ExecContext(context.Background(),
		`UPDATE sm2_progress SET total_attempts = ?, total_correct = ?, due_date = ?, first_seen_at = date('now'), learning_new_word = 0
		 WHERE word_id = ?`,
		totalAttempts, totalCorrect, due.UTC().Format("2006-01-02 15:04:05"), wordID)
	if err != nil {
		t.Fatalf("markReviewed word %d: %v", wordID, err)
	}
}

// ── segmentSentence ──────────────────────────────────────────────────────────

func TestSegmentSentence_FullCoverage(t *testing.T) {
	known := map[string]int64{"我": 1, "买": 2, "牛奶": 3}
	segs, ok := segmentSentence("我买牛奶", known)
	if !ok {
		t.Fatal("expected fullyCovered=true")
	}
	want := []wordSegment{{Text: "我", WordID: 1}, {Text: "买", WordID: 2}, {Text: "牛奶", WordID: 3}}
	if len(segs) != len(want) {
		t.Fatalf("want %d segments, got %d: %+v", len(want), len(segs), segs)
	}
	for i, w := range want {
		if segs[i] != w {
			t.Errorf("segment %d: want %+v, got %+v", i, w, segs[i])
		}
	}
}

func TestSegmentSentence_LongestMatchPreferred(t *testing.T) {
	known := map[string]int64{"我": 1, "们": 2, "我们": 3}
	segs, ok := segmentSentence("我们", known)
	if !ok {
		t.Fatal("expected fullyCovered=true")
	}
	if len(segs) != 1 || segs[0] != (wordSegment{Text: "我们", WordID: 3}) {
		t.Errorf("expected single longest-match segment 我们, got %+v", segs)
	}
}

func TestSegmentSentence_GapNotCovered(t *testing.T) {
	known := map[string]int64{"我": 1, "买": 2} // missing 牛奶
	segs, ok := segmentSentence("我买牛奶", known)
	if ok {
		t.Fatalf("expected fullyCovered=false, got true with segments %+v", segs)
	}
}

func TestSegmentSentence_EmptyKnown(t *testing.T) {
	if _, ok := segmentSentence("我", map[string]int64{}); ok {
		t.Error("expected fullyCovered=false when known is empty")
	}
	if _, ok := segmentSentence("", map[string]int64{}); !ok {
		t.Error("expected fullyCovered=true for empty text regardless of known")
	}
}

// ── locateTranslationBlank ───────────────────────────────────────────────────

func TestLocateTranslationBlank_Found(t *testing.T) {
	blanked, ok := locateTranslationBlank("I buy milk every day.", []string{"milk"})
	if !ok {
		t.Fatal("expected match")
	}
	if blanked != "I buy ___ every day." {
		t.Errorf("got %q", blanked)
	}
}

func TestLocateTranslationBlank_CaseInsensitive(t *testing.T) {
	blanked, ok := locateTranslationBlank("I Buy Milk every day.", []string{"milk"})
	if !ok || blanked != "I Buy ___ every day." {
		t.Errorf("got %q, ok=%v", blanked, ok)
	}
}

func TestLocateTranslationBlank_NotFound(t *testing.T) {
	_, ok := locateTranslationBlank("I bought milk.", []string{"buy"})
	if ok {
		t.Error("expected no match for conjugated form not present verbatim")
	}
}

func TestLocateTranslationBlank_SkipsMatchInsideWord(t *testing.T) {
	// Issue #659: "Sohn" must not blank the "sohn" in "Schwiegersohn".
	blanked, ok := locateTranslationBlank("Der Schwiegersohn schenkt dem Sohn ein Handy.", []string{"Sohn"})
	if !ok || blanked != "Der Schwiegersohn schenkt dem ___ ein Handy." {
		t.Errorf("got %q, ok=%v", blanked, ok)
	}
}

func TestLocateTranslationBlank_OnlyInsideWord(t *testing.T) {
	_, ok := locateTranslationBlank("Der Schwiegersohn schenkt ihr ein Handy.", []string{"Sohn"})
	if ok {
		t.Error("expected no match when the translation is only part of another word")
	}
}

func TestLocateTranslationBlank_WholeWordAtEdges(t *testing.T) {
	blanked, ok := locateTranslationBlank("Milch, bitte", []string{"milch"})
	if !ok || blanked != "___, bitte" {
		t.Errorf("got %q, ok=%v", blanked, ok)
	}
	blanked, ok = locateTranslationBlank("Ich trinke Milch.", []string{"milch"})
	if !ok || blanked != "Ich trinke ___." {
		t.Errorf("got %q, ok=%v", blanked, ok)
	}
}

func TestLocateTranslationBlank_UmlautBoundary(t *testing.T) {
	// "ä" is a letter: "Bär" must not match inside "Bärchen".
	_, ok := locateTranslationBlank("Das Bärchen schläft.", []string{"Bär"})
	if ok {
		t.Error("expected no match inside a word that continues with a letter")
	}
}

// ── locateContextHighlight (issue #640) ─────────────────────────────────────

func TestLocateContextHighlight(t *testing.T) {
	cases := []struct {
		name         string
		context      string
		translations []string
		want         string
	}{
		{"whole word", "I buy milk every day.", []string{"milk"}, "milk"},
		{"keeps the sentence's case", "Milk is good.", []string{"milk"}, "Milk"},
		{"not inside another word", "Der Mann kommt.", []string{"an"}, ""},
		{"longest match wins", "Beim letzten Mal war ich da.", []string{"Mal", "letzten Mal"}, "letzten Mal"},
		{"earlier part-word occurrence would bold the wrong text", "Malerei, ein Mal.", []string{"Mal"}, ""},
		{"no match", "I bought milk.", []string{"buy", "to buy"}, ""},
		{"blank translation ignored", "I buy milk.", []string{"  ", "buy"}, "buy"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := locateContextHighlight(c.context, c.translations); got != c.want {
				t.Errorf("locateContextHighlight(%q, %q) = %q, want %q", c.context, c.translations, got, c.want)
			}
		})
	}
}

// ── findSentenceBlank ─────────────────────────────────────────────────────────

func seedSentenceScenario(t *testing.T, s *Store) (wo, mai, niunai, sentence int64) {
	t.Helper()
	wo = seedWord(t, s, "我", "wǒ", []string{"I"})
	mai = seedWord(t, s, "买", "mǎi", []string{"buy"})
	niunai = seedWord(t, s, "牛奶", "niú nǎi", []string{"milk"})
	sentence = seedWordWithTags(t, s, "我买牛奶", "wǒ mǎi niú nǎi", []string{"I buy milk"}, []string{"test_s"})
	return
}

func TestFindSentenceBlank_ReturnsEarliestDueWordInEligibleSentence(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	wo, mai, niunai, sentence := seedSentenceScenario(t, s)

	now := time.Now().UTC()
	markReviewed(t, s, wo, 1, 1, now.Add(2*time.Hour))
	markReviewed(t, s, mai, 1, 1, now.Add(-1*time.Hour)) // earliest due
	markReviewed(t, s, niunai, 1, 1, now.Add(3*time.Hour))

	match, err := s.findSentenceBlank(ctx, testUserID, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if match == nil {
		t.Fatal("expected a match")
	}
	if match.TargetWordID != mai {
		t.Errorf("want target word %d (买), got %d", mai, match.TargetWordID)
	}
	if match.SentenceID != sentence {
		t.Errorf("want sentence %d, got %d", sentence, match.SentenceID)
	}
	if match.TargetText != "买" {
		t.Errorf("want target text 买, got %q", match.TargetText)
	}
}

func TestFindSentenceBlank_NoDueWords_ReturnsNil(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	wo, mai, niunai, _ := seedSentenceScenario(t, s)

	future := time.Now().UTC().Add(48 * time.Hour)
	markReviewed(t, s, wo, 1, 1, future)
	markReviewed(t, s, mai, 1, 1, future)
	markReviewed(t, s, niunai, 1, 1, future)

	match, err := s.findSentenceBlank(ctx, testUserID, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if match != nil {
		t.Errorf("expected nil match when nothing is due, got %+v", match)
	}
}

func TestFindSentenceBlank_SPrefixTagIsNotASentence(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	wo := seedWord(t, s, "我", "wǒ", []string{"I"})
	mai := seedWord(t, s, "买", "mǎi", []string{"buy"})
	niunai := seedWord(t, s, "牛奶", "niú nǎi", []string{"milk"})
	seedWordWithTags(t, s, "我买牛奶", "wǒ mǎi niú nǎi", []string{"I buy milk"}, []string{"s_test"})

	now := time.Now().UTC()
	markReviewed(t, s, wo, 1, 1, now.Add(-1*time.Hour))
	markReviewed(t, s, mai, 1, 1, now.Add(-1*time.Hour))
	markReviewed(t, s, niunai, 1, 1, now.Add(-1*time.Hour))

	match, err := s.findSentenceBlank(ctx, testUserID, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if match != nil {
		t.Errorf("s_ prefix must not mark a sentence (suffix _s does), got match %+v", match)
	}
}

func TestFindSentenceBlank_SentenceNotFullyCovered_NotEligible(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	wo, mai, _, _ := seedSentenceScenario(t, s)
	// 牛奶 (niunai) deliberately left unreviewed (total_attempts=0) — the
	// sentence 我买牛奶 can't be fully segmented from the known-word set, so
	// it must not be eligible even though 我 and 买 are due.
	now := time.Now().UTC()
	markReviewed(t, s, wo, 1, 1, now.Add(-2*time.Hour))
	markReviewed(t, s, mai, 1, 1, now.Add(-1*time.Hour))

	match, err := s.findSentenceBlank(ctx, testUserID, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if match != nil {
		t.Errorf("expected nil match when the sentence isn't fully covered, got %+v", match)
	}
}

func TestFindSentenceBlank_OneWordSentence_NotEligible(t *testing.T) {
	// Issue #621: a sentence that is only the due word would be blanked
	// completely ("___"). At least one other word must stay next to the blank.
	s := openTestDB(t)
	ctx := context.Background()
	conglai := seedWord(t, s, "从来", "cóng lái", []string{"always"})
	seedWordWithTags(t, s, "从来！", "cóng lái!", []string{"Always!"}, []string{"test_s"})
	markReviewed(t, s, conglai, 1, 1, time.Now().UTC().Add(-1*time.Hour))

	match, err := s.findSentenceBlank(ctx, testUserID, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if match != nil {
		t.Errorf("expected nil match for a one-word sentence, got %+v", match)
	}
}

func TestFindSentenceBlank_DictionaryWordSentence_NotEligible(t *testing.T) {
	// Issue #621: 从来 from an old HSK "sentence" list is one dictionary word.
	// With 从 and 来 known it splits into two characters, but it is still not
	// a sentence and must not be used.
	s := openTestDB(t)
	ctx := context.Background()
	cong := seedWord(t, s, "从", "cóng", []string{"from", "ever"})
	lai := seedWord(t, s, "来", "lái", []string{"to come"})
	seedWordWithTags(t, s, "从来", "cóng lái", []string{"always", "ever"}, []string{"hsk2-1_s"})
	if err := s.SeedCedictEntryForTest(ctx, "从来", "en", "cong2 lai2", "always/at all times"); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	markReviewed(t, s, cong, 1, 1, now.Add(-1*time.Hour))
	markReviewed(t, s, lai, 1, 1, now.Add(-1*time.Hour))

	match, err := s.findSentenceBlank(ctx, testUserID, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if match != nil {
		t.Errorf("expected nil match for a dictionary word tagged as a sentence, got %+v", match)
	}
}

func TestFindSentenceBlank_TagFilterRestrictsToTrainedWords(t *testing.T) {
	// Verify that the tag filter is applied: a due word in an untrained tag
	// must not be selected as the blank target, even when it appears in an
	// eligible sentence.
	s := openTestDB(t)
	ctx := context.Background()

	wo, mai, niunai, _ := seedSentenceScenario(t, s)
	now := time.Now().UTC()
	// All three words are due and known.
	markReviewed(t, s, wo, 1, 1, now.Add(-3*time.Hour))
	markReviewed(t, s, mai, 1, 1, now.Add(-2*time.Hour))
	markReviewed(t, s, niunai, 1, 1, now.Add(-1*time.Hour))

	// Tag all three as "other" only (not in the training tag the caller requests).
	addTag := func(wordID int64, tagName string) {
		t.Helper()
		s.db.ExecContext(ctx, `INSERT OR IGNORE INTO tags (name, user_id) VALUES (?, ?)`, tagName, testUserID)
		var tagID int64
		s.db.QueryRowContext(ctx, `SELECT id FROM tags WHERE name=? AND user_id=?`, tagName, testUserID).Scan(&tagID)
		s.db.ExecContext(ctx, `INSERT OR IGNORE INTO word_tags (word_id, tag_id) VALUES (?, ?)`, wordID, tagID)
	}
	addTag(wo, "other")
	addTag(mai, "other")
	addTag(niunai, "other")

	// With filter ["trained"]: none of wo/mai/niunai are in that tag →
	// due-word set is empty → no sentence blank card.
	match, err := s.findSentenceBlank(ctx, testUserID, []string{"trained"}, "")
	if err != nil {
		t.Fatal(err)
	}
	if match != nil {
		t.Errorf("expected nil when no due word is in the trained tag, got %+v", match)
	}

	// With filter ["other"]: all words are in that tag → sentence blank found.
	match, err = s.findSentenceBlank(ctx, testUserID, []string{"other", "test_s"}, "")
	if err != nil {
		t.Fatal(err)
	}
	if match == nil {
		t.Fatal("expected a match when tag filter includes sentence-word candidates")
	}
}

// ── NextSentenceBlankCard ────────────────────────────────────────────────────

// fixedMode is a NextSentenceBlankCard mode selector that always returns mode.
func fixedMode(mode string) func(models.SM2Progress) string {
	return func(models.SM2Progress) string { return mode }
}

func TestNextSentenceBlankCard_ZhBlankDirection(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	wo, mai, niunai, sentence := seedSentenceScenario(t, s)
	now := time.Now().UTC()
	markReviewed(t, s, wo, 1, 1, now.Add(1*time.Hour))
	markReviewed(t, s, mai, 0, 1, now.Add(-1*time.Hour))
	markReviewed(t, s, niunai, 1, 1, now.Add(2*time.Hour))

	card, err := s.NextSentenceBlankCard(ctx, testUserID, []string{"en"}, nil, "", fixedMode(models.ModeTranslToZh))
	if err != nil {
		t.Fatal(err)
	}
	if card == nil {
		t.Fatal("expected a card")
	}
	if card.CardType != "sentence" {
		t.Errorf("want card_type=sentence, got %q", card.CardType)
	}
	if card.WordID != mai {
		t.Errorf("want word_id=%d, got %d", mai, card.WordID)
	}
	if card.Mode != models.ModeTranslToZh {
		t.Errorf("want mode=transl_to_zh, got %q", card.Mode)
	}
	if card.SentenceBlank != "我___牛奶" {
		t.Errorf("want blanked sentence 我___牛奶, got %q", card.SentenceBlank)
	}
	if card.SentenceContext != "I buy milk" {
		t.Errorf("want context %q, got %q", "I buy milk", card.SentenceContext)
	}
	if card.AnswerLang != "zh" {
		t.Errorf("want answer_lang=zh, got %q", card.AnswerLang)
	}
	// Issue #640: the blanked word's translation is marked in the context.
	if card.SentenceContextHighlight != "buy" {
		t.Errorf("want context highlight %q, got %q", "buy", card.SentenceContextHighlight)
	}
	assertFullSentence(t, card, sentence)
}

// TestNextSentenceBlankCard_SelectModeGetsTargetProgress checks that the
// caller picks the direction from the blanked word's own progress, so the
// sentence card follows the same training mode as a word card (issue #626).
func TestNextSentenceBlankCard_SelectModeGetsTargetProgress(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	wo, mai, niunai, _ := seedSentenceScenario(t, s)
	now := time.Now().UTC()
	markReviewed(t, s, wo, 1, 1, now.Add(1*time.Hour))
	markReviewed(t, s, mai, 2, 3, now.Add(-1*time.Hour))
	markReviewed(t, s, niunai, 1, 1, now.Add(2*time.Hour))

	var got models.SM2Progress
	_, err := s.NextSentenceBlankCard(ctx, testUserID, []string{"en"}, nil, "", func(p models.SM2Progress) string {
		got = p
		return models.ModeTranslToZh
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.WordID != mai || got.TotalCorrect != 2 || got.TotalAttempts != 3 {
		t.Errorf("want progress of 买 (id %d, 2/3), got id %d, %d/%d", mai, got.WordID, got.TotalCorrect, got.TotalAttempts)
	}
}

// TestNextSentenceBlankCard_ModeMapsByAnswerLanguage covers issue #626: a
// sentence card has two forms only. Each mode keeps its answer language:
// modes that ask for Chinese blank the Chinese sentence, all others blank
// the translation.
func TestNextSentenceBlankCard_ModeMapsByAnswerLanguage(t *testing.T) {
	tests := []struct {
		mode      string
		wantMode  string
		wantBlank string
	}{
		{models.ModeTranslToZh, models.ModeTranslToZh, "我买___"},
		{models.ModeMaskPinyin, models.ModeTranslToZh, "我买___"},
		{models.ModeVoiceToZh, models.ModeTranslToZh, "我买___"},
		{models.ModeZhToTransl, models.ModeZhToTransl, "I buy ___"},
		{models.ModeZhPinyinToTransl, models.ModeZhToTransl, "I buy ___"},
		{models.ModeZhToTranslNoSound, models.ModeZhToTransl, "I buy ___"},
		{models.ModeVoiceToTransl, models.ModeZhToTransl, "I buy ___"},
	}
	for _, tc := range tests {
		t.Run(tc.mode, func(t *testing.T) {
			s := openTestDB(t)
			ctx := context.Background()
			wo, mai, niunai, _ := seedSentenceScenario(t, s)
			now := time.Now().UTC()
			markReviewed(t, s, wo, 1, 1, now.Add(1*time.Hour))
			markReviewed(t, s, mai, 1, 1, now.Add(2*time.Hour))
			markReviewed(t, s, niunai, 10, 10, now.Add(-1*time.Hour))

			card, err := s.NextSentenceBlankCard(ctx, testUserID, []string{"en"}, nil, "", fixedMode(tc.mode))
			if err != nil {
				t.Fatal(err)
			}
			if card == nil {
				t.Fatal("expected a card")
			}
			if card.Mode != tc.wantMode {
				t.Errorf("want mode=%s, got %q", tc.wantMode, card.Mode)
			}
			if card.SentenceBlank != tc.wantBlank {
				t.Errorf("want blank %q, got %q", tc.wantBlank, card.SentenceBlank)
			}
		})
	}
}

// assertFullSentence checks the full-sentence fields the result screen shows
// above the answer word (issue #557), whichever side was blanked.
func assertFullSentence(t *testing.T, card *models.QuizCard, sentenceID int64) {
	t.Helper()
	if card.SentenceID != sentenceID {
		t.Errorf("want sentence_id=%d, got %d", sentenceID, card.SentenceID)
	}
	if card.SentenceText != "我买牛奶" {
		t.Errorf("want sentence_text 我买牛奶, got %q", card.SentenceText)
	}
	if card.SentenceTranslation != "I buy milk" {
		t.Errorf("want sentence_translation %q, got %q", "I buy milk", card.SentenceTranslation)
	}
	if card.SentencePinyin != "wǒ mǎi niú nǎi" {
		t.Errorf("want sentence_pinyin %q, got %q", "wǒ mǎi niú nǎi", card.SentencePinyin)
	}
}

func TestNextSentenceBlankCard_TranslationBlankDirection(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	wo, mai, niunai, sentence := seedSentenceScenario(t, s)
	now := time.Now().UTC()
	markReviewed(t, s, wo, 1, 1, now.Add(1*time.Hour))
	markReviewed(t, s, mai, 1, 1, now.Add(2*time.Hour))
	// Earliest due date of the three, so it's the target word.
	markReviewed(t, s, niunai, 10, 10, now.Add(-1*time.Hour))

	card, err := s.NextSentenceBlankCard(ctx, testUserID, []string{"en"}, nil, "", fixedMode(models.ModeZhToTransl))
	if err != nil {
		t.Fatal(err)
	}
	if card == nil {
		t.Fatal("expected a card")
	}
	if card.WordID != niunai {
		t.Errorf("want word_id=%d (牛奶), got %d", niunai, card.WordID)
	}
	if card.Mode != models.ModeZhToTransl {
		t.Errorf("want mode=zh_to_transl, got %q", card.Mode)
	}
	if card.SentenceBlank != "I buy ___" {
		t.Errorf("want blanked translation 'I buy ___', got %q", card.SentenceBlank)
	}
	if card.SentenceContext != "我买牛奶" {
		t.Errorf("want context 我买牛奶, got %q", card.SentenceContext)
	}
	if card.AnswerLang != "en" {
		t.Errorf("want answer_lang=en, got %q", card.AnswerLang)
	}
	// Issue #640: the blanked word itself is marked in the zh sentence.
	if card.SentenceContextHighlight != "牛奶" {
		t.Errorf("want context highlight 牛奶, got %q", card.SentenceContextHighlight)
	}
	assertFullSentence(t, card, sentence)
}

func TestNextSentenceBlankCard_TranslationBlankInSecondLanguage_AnswerLangDE(t *testing.T) {
	// Issue #621: with EN and DE selected, only the DE translation has the
	// word, so the card asks for German.
	s := openTestDB(t)
	ctx := context.Background()
	create := func(zh, pinyin string, tr map[string][]string, tags []string) int64 {
		t.Helper()
		id, err := s.CreateWord(ctx, testUserID, models.CreateWordRequest{ZhText: zh, Pinyin: pinyin, Translations: tr, Tags: tags})
		if err != nil {
			t.Fatalf("create %q: %v", zh, err)
		}
		return id
	}
	wo := create("我", "wǒ", map[string][]string{"en": {"I"}, "de": {"ich"}}, nil)
	mai := create("买", "mǎi", map[string][]string{"en": {"buy"}, "de": {"kaufen"}}, nil)
	niunai := create("牛奶", "niú nǎi", map[string][]string{"en": {"cow's milk"}, "de": {"Milch"}}, nil)
	create("我买牛奶", "wǒ mǎi niú nǎi", map[string][]string{"en": {"I buy milk"}, "de": {"Ich kaufe Milch"}}, []string{"test_s"})

	now := time.Now().UTC()
	markReviewed(t, s, wo, 1, 1, now.Add(1*time.Hour))
	markReviewed(t, s, mai, 1, 1, now.Add(2*time.Hour))
	markReviewed(t, s, niunai, 10, 10, now.Add(-1*time.Hour))

	card, err := s.NextSentenceBlankCard(ctx, testUserID, []string{"en", "de"}, nil, "", fixedMode(models.ModeZhToTransl))
	if err != nil {
		t.Fatal(err)
	}
	if card == nil {
		t.Fatal("expected a card")
	}
	if card.SentenceBlank != "Ich kaufe ___" {
		t.Errorf("want blanked translation 'Ich kaufe ___', got %q", card.SentenceBlank)
	}
	if card.AnswerLang != "de" {
		t.Errorf("want answer_lang=de, got %q", card.AnswerLang)
	}
}

// TestNextSentenceBlankCard_TranslationUnsupported_ReturnsNil covers issue
// #626: when the translation side has no blank, the card must not switch to
// the Chinese side — the caller shows a word card in the chosen direction.
func TestNextSentenceBlankCard_TranslationUnsupported_ReturnsNil(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	// Sentence translation uses a conjugated form ("bought") that never
	// appears verbatim in the word's own translation ("buy").
	wo := seedWord(t, s, "我", "wǒ", []string{"I"})
	mai := seedWord(t, s, "买", "mǎi", []string{"buy"})
	niunai := seedWord(t, s, "牛奶", "niú nǎi", []string{"milk"})
	seedWordWithTags(t, s, "我买牛奶", "wǒ mǎi niú nǎi", []string{"I bought milk"}, []string{"test_s"})

	now := time.Now().UTC()
	markReviewed(t, s, wo, 1, 1, now.Add(1*time.Hour))
	markReviewed(t, s, mai, 10, 10, now.Add(-1*time.Hour))
	markReviewed(t, s, niunai, 1, 1, now.Add(2*time.Hour))

	card, err := s.NextSentenceBlankCard(ctx, testUserID, []string{"en"}, nil, "", fixedMode(models.ModeZhToTransl))
	if err != nil {
		t.Fatal(err)
	}
	if card != nil {
		t.Errorf("want no sentence card, got mode %q blank %q", card.Mode, card.SentenceBlank)
	}
}

func TestNextSentenceBlankCard_TranslationAllBlank_ReturnsNil(t *testing.T) {
	// Issue #621: the word's translation is the whole sentence translation,
	// so the translation blank would be "___" alone. Issue #626: no switch
	// to the Chinese side either.
	s := openTestDB(t)
	ctx := context.Background()
	xiexie := seedWord(t, s, "谢谢", "xiè xie", []string{"thank you"})
	ni := seedWord(t, s, "你", "nǐ", []string{"you"})
	seedWordWithTags(t, s, "谢谢你。", "xiè xie nǐ.", []string{"Thank you."}, []string{"test_s"})

	now := time.Now().UTC()
	markReviewed(t, s, xiexie, 10, 10, now.Add(-1*time.Hour))
	markReviewed(t, s, ni, 1, 1, now.Add(2*time.Hour))

	card, err := s.NextSentenceBlankCard(ctx, testUserID, []string{"en"}, nil, "", fixedMode(models.ModeZhToTransl))
	if err != nil {
		t.Fatal(err)
	}
	if card != nil {
		t.Errorf("want no sentence card, got mode %q blank %q", card.Mode, card.SentenceBlank)
	}
}

func TestNextSentenceBlankCard_NoEligibleSentence_ReturnsNil(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	id := seedWord(t, s, "水", "shuǐ", []string{"water"})
	markReviewed(t, s, id, 1, 1, time.Now().UTC().Add(-1*time.Hour))

	card, err := s.NextSentenceBlankCard(ctx, testUserID, []string{"en"}, nil, "", fixedMode(models.ModeTranslToZh))
	if err != nil {
		t.Fatal(err)
	}
	if card != nil {
		t.Errorf("expected nil card when no sentence exists, got %+v", card)
	}
}

// TestSegmentSentence_InternalPunctuationIsIgnored reproduces the production
// symptom from issue #351: real-world multi-clause sentences almost always
// contain internal punctuation (commas, colons, quotation marks — not just
// the trailing full stop stripSentencePunctuation already handles). Before
// the fix, segmentSentence had no notion of punctuation at all, so a single
// internal comma between two otherwise fully-known clauses made the whole
// sentence unsegmentable forever, regardless of how complete the known-word
// set was — silently starving the feature of any eligible sentence on a
// realistic vocabulary. Punctuation characters must be skipped (not counted
// as blank-worthy "words") rather than breaking coverage.
func TestSegmentSentence_InternalPunctuationIsIgnored(t *testing.T) {
	known := map[string]int64{"我": 1, "买": 2, "牛奶": 3, "你": 4, "喜欢": 5, "茶": 6}
	// "I buy milk, you like tea" — every real word is known; only the comma
	// between the two clauses is not itself a "known word".
	segs, ok := segmentSentence("我买牛奶，你喜欢茶", known)
	if !ok {
		t.Fatalf("expected fullyCovered=true once internal punctuation is skipped, got segments %+v", segs)
	}
	want := []wordSegment{
		{Text: "我", WordID: 1}, {Text: "买", WordID: 2}, {Text: "牛奶", WordID: 3},
		{Text: "你", WordID: 4}, {Text: "喜欢", WordID: 5}, {Text: "茶", WordID: 6},
	}
	if len(segs) != len(want) {
		t.Fatalf("want %d segments, got %d: %+v", len(want), len(segs), segs)
	}
	for i, w := range want {
		if segs[i] != w {
			t.Errorf("segment %d: want %+v, got %+v", i, w, segs[i])
		}
	}
}

// TestSegmentSentence_UnknownNonPunctuationStillBreaksCoverage guards against
// an overly-broad fix: a genuinely unknown word/character (not punctuation)
// must still make the sentence ineligible.
func TestSegmentSentence_UnknownNonPunctuationStillBreaksCoverage(t *testing.T) {
	known := map[string]int64{"我": 1, "买": 2} // 牛奶 deliberately missing
	segs, ok := segmentSentence("我买牛奶，你好", known)
	if ok {
		t.Fatalf("expected fullyCovered=false for a genuinely unknown word, got segments %+v", segs)
	}
}
