package db

import (
	"context"
	"testing"
	"time"
	"vocabulary_trainer/models"
)

// These tests cover issue #714: the cards and the counts must use the same
// words (not marked as known, tag filter, tier filter) and the same day limit.

// mustSetKnown marks a word of user 2 as known.
func mustSetKnown(t *testing.T, s *Store, id int64) {
	t.Helper()
	if err := s.SetWordKnown(context.Background(), 2, id, true); err != nil {
		t.Fatal(err)
	}
}

// setDue sets the due date of a word to a SQLite expression.
func setDue(t *testing.T, s *Store, id int64, expr string) {
	t.Helper()
	if _, err := s.db.Exec(`UPDATE sm2_progress SET due_date = `+expr+` WHERE word_id = ?`, id); err != nil {
		t.Fatal(err)
	}
}

// One second before and after the end of today (UTC).
const (
	lastSecondToday     = `datetime(date('now', '+1 day'), '-1 second')`
	firstSecondTomorrow = `datetime(date('now', '+1 day'), '+1 second')`
)

func TestSentenceCard_NeverAsksForKnownWord(t *testing.T) {
	s := openTestDB(t)
	wo, mai, niunai, _ := seedSentenceScenario(t, s)
	now := time.Now().UTC()
	markReviewed(t, s, wo, 1, 1, now.Add(48*time.Hour))
	markReviewed(t, s, mai, 1, 1, now.Add(-2*time.Hour)) // earliest due, but known
	markReviewed(t, s, niunai, 1, 1, now.Add(-1*time.Hour))
	mustSetKnown(t, s, mai)

	card, err := s.NextSentenceBlankCard(context.Background(), 2, []string{"en"}, nil, "", fixedMode(models.ModeTranslToZh))
	if err != nil {
		t.Fatal(err)
	}
	if card == nil || card.WordID != niunai {
		t.Errorf("card = %+v, want a card for word %d (牛奶)", card, niunai)
	}
}

func TestSentenceCard_RespectsTierFilter(t *testing.T) {
	s := openTestDB(t)
	wo, mai, niunai, _ := seedSentenceScenario(t, s)
	now := time.Now().UTC()
	markReviewed(t, s, wo, 1, 1, now.Add(48*time.Hour))
	markReviewed(t, s, mai, 10, 10, now.Add(-2*time.Hour)) // earliest due, but mastered
	markReviewed(t, s, niunai, 0, 3, now.Add(-1*time.Hour))

	card, err := s.NextSentenceBlankCard(context.Background(), 2, []string{"en"}, nil, "0-49", fixedMode(models.ModeTranslToZh))
	if err != nil {
		t.Fatal(err)
	}
	if card == nil || card.WordID != niunai {
		t.Errorf("card = %+v, want a card for word %d (牛奶)", card, niunai)
	}
}

func TestGetNextCard_NoNewWordWithTierFilter(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	unseen := seedWord(t, s, "新", "", []string{"new"})

	next := func(step, bucket string) *models.Word {
		t.Helper()
		w, _, _, err := s.GetNextCard(ctx, 2, nil, bucket, true, nil, true)
		if err != nil {
			t.Fatalf("%s: %v", step, err)
		}
		return w
	}
	if w := next("only unseen", "0-49"); w != nil {
		t.Errorf("only an unseen word: got %q, want no card", w.Text)
	}
	struggling := seedWord(t, s, "旧", "", []string{"old"})
	markReviewed(t, s, struggling, 0, 3, time.Now().Add(-time.Hour))
	if w := next("with a due word", "0-49"); w == nil || w.ID != struggling {
		t.Errorf("with a due word of the tier: got %+v, want 旧", w)
	}
	// A graduated word without a first_seen_at must not slip in as Struggling.
	if _, err := s.db.Exec(`UPDATE sm2_progress SET learning_new_word = 0 WHERE word_id = ?`, unseen); err != nil {
		t.Fatal(err)
	}
	mustSetKnown(t, s, struggling)
	if w := next("unseen word without the learning flag", "0-49"); w != nil {
		t.Errorf("unseen word without the learning flag: got %q, want no card", w.Text)
	}
	if w := next("no filter", ""); w == nil || w.ID != unseen {
		t.Errorf("without a tier filter: got %+v, want 新", w)
	}
}

func TestCountUnseenZhWords_IgnoresKnownWords(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	mustSetKnown(t, s, seedWord(t, s, "一", "", []string{"one"}))
	if n, err := s.CountUnseenZhWords(ctx, 2, nil); err != nil || n != 0 {
		t.Errorf("only a known word: got %d (err %v), want 0", n, err)
	}
	seedWord(t, s, "二", "", []string{"two"})
	if n, err := s.CountUnseenZhWords(ctx, 2, nil); err != nil || n != 1 {
		t.Errorf("one more word: got %d (err %v), want 1", n, err)
	}
}

func TestGetNextCard_KnownLearningWordDoesNotDelayNewWord(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	review := seedWord(t, s, "旧", "", []string{"old"})
	markReviewed(t, s, review, 5, 5, time.Now().Add(-time.Hour))
	learning := seedWord(t, s, "学", "", []string{"learn"})
	if err := s.AcknowledgeWord(ctx, 2, learning); err != nil {
		t.Fatal(err)
	}
	mustSetKnown(t, s, learning)
	unseen := seedWord(t, s, "新", "", []string{"new"})

	w, _, _, err := s.GetNextCard(ctx, 2, nil, "", true, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	if w == nil || w.ID != unseen {
		t.Errorf("got %+v, want the new word 新", w)
	}
}

func TestCountDrillFlags_IgnoresKnownWords(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	a := seedWord(t, s, "一", "", []string{"one"})
	b := seedWord(t, s, "二", "", []string{"two"})
	makeDifficult(t, s, a, 1, 5, 1.5, 24*time.Hour)
	makeDifficult(t, s, b, 1, 5, 1.5, 24*time.Hour)
	if n, err := s.FlagDifficultWords(ctx, 2, 5); err != nil || n != 2 {
		t.Fatalf("FlagDifficultWords = %d, %v, want 2", n, err)
	}
	for i, id := range []int64{a, b} {
		mustSetKnown(t, s, id)
		if n, err := s.CountDrillFlags(ctx, 2); err != nil || n != 1-i {
			t.Errorf("after %d known words: got %d (err %v), want %d", i+1, n, err, 1-i)
		}
	}
	if w, _, err := s.GetNextDrillCard(ctx, 2); err != nil || w != nil {
		t.Errorf("GetNextDrillCard = %+v, %v, want no card", w, err)
	}
}

func TestGetNextCard_KnownComponentWordDoesNotBlockCompound(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	mustSetKnown(t, s, seedWord(t, s, "你", "", []string{"you"}))
	compound := seedWord(t, s, "你好", "", []string{"hello"})
	seedWord(t, s, "水", "", []string{"water"})
	setWordFrequency(t, s, "你好", 1)
	setWordFrequency(t, s, "水", 2)

	w, _, _, err := s.GetNextCard(ctx, 2, nil, "", true, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	if w == nil || w.ID != compound {
		t.Errorf("got %+v, want 你好 (more frequent, its component is known)", w)
	}
}

func TestGetHMMBreakdown_DueTodayEndsAtMidnight(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	seedHMMLibrary(t, s.db)
	if err := s.EnsureHMMProgress(ctx, testUserID); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		due  string
		want int
	}{{lastSecondToday, 1}, {firstSecondTomorrow, 0}} {
		if _, err := s.db.Exec(`UPDATE hmm_progress SET due_date = ` + c.due); err != nil {
			t.Fatal(err)
		}
		rows, err := s.GetHMMBreakdown(ctx, testUserID)
		if err != nil || len(rows) == 0 {
			t.Fatalf("GetHMMBreakdown = %v, %v", rows, err)
		}
		due := 0
		for _, r := range rows {
			if r.EntityType == models.HMMEntityActor {
				due = r.DueToday
			}
		}
		stats, err := s.GetHMMStats(ctx, testUserID, []string{models.HMMEntityActor})
		if err != nil {
			t.Fatal(err)
		}
		if due != c.want || due != stats.DueToday {
			t.Errorf("due at %s: breakdown %d, stats %d, want %d", c.due, due, stats.DueToday, c.want)
		}
	}
}

func TestGetPinyinStats_CountsSoundsDueLaterToday(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	id := seedPinyinSounds(t, s)[0].ID
	if err := s.AcknowledgePinyinSound(ctx, pinyinTestUserID, id); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		due  string
		want int
	}{{lastSecondToday, 1}, {firstSecondTomorrow, 0}} {
		if _, err := s.db.Exec(`UPDATE pinyin_progress SET due_date = `+c.due+` WHERE sound_id = ?`, id); err != nil {
			t.Fatal(err)
		}
		due, _, err := s.GetPinyinStats(ctx, pinyinTestUserID, nil)
		if err != nil {
			t.Fatal(err)
		}
		card, _, err := s.GetNextPinyinCard(ctx, pinyinTestUserID, nil, true)
		if err != nil {
			t.Fatal(err)
		}
		if due != c.want || (card != nil) != (c.want > 0) {
			t.Errorf("due at %s: stats %d, next card %v, want %d", c.due, due, card != nil, c.want)
		}
	}
}

// The due date is stored without a time here: "<= tomorrow" counts it as due
// today, "< tomorrow" does not.
func TestEnsureDueTodaySnapshot_UsesSameDayLimitAsStats(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	id := seedWord(t, s, "一", "", []string{"one"})
	markReviewed(t, s, id, 1, 3, time.Now())
	setDue(t, s, id, `date('now', '+1 day')`)

	due, _, _, err := s.GetStats(ctx, 2, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := s.EnsureDueTodaySnapshot(ctx, 2)
	if err != nil {
		t.Fatal(err)
	}
	if due != 0 || snapshot != 0 {
		t.Errorf("word due tomorrow: stats %d, snapshot %d, want 0 and 0", due, snapshot)
	}
}

func TestAdvanceDueDates_ResultIgnoresKnownWords(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	known := seedWord(t, s, "一", "", []string{"one"})
	markReviewed(t, s, known, 1, 3, time.Now().Add(-time.Hour))
	mustSetKnown(t, s, known)
	markReviewed(t, s, seedWord(t, s, "二", "", []string{"two"}), 1, 3, time.Now().Add(48*time.Hour))

	n, err := s.AdvanceDueDates(ctx, 2, 5)
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Errorf("due after the advance = %d, want 1 (the known word does not count)", n)
	}
}

// TestNextCard_SearchOrder checks that words, components, mnemonics and pinyin
// search their next card in the same order: overdue, then due today outside the
// wrong-retry window, then the cards that just failed.
func TestNextCard_SearchOrder(t *testing.T) {
	if now := time.Now().UTC(); now.Add(10*time.Minute).Day() != now.Day() {
		t.Skip("the test needs 10 minutes before midnight UTC")
	}
	s := openTestDB(t)
	ctx := context.Background()

	for _, zh := range []string{"甲", "乙"} {
		markReviewed(t, s, seedWord(t, s, zh, "", []string{zh + "-en"}), 1, 3, time.Now())
	}
	for _, c := range []string{"口", "木"} {
		seedHanziDef(t, s, c, c+"-en")
		if _, err := s.db.Exec(`INSERT INTO component_progress (user_id, character) VALUES (2, ?)`, c); err != nil {
			t.Fatal(err)
		}
	}
	seedHMMLibrary(t, s.db)
	if err := s.EnsureHMMProgress(ctx, 2); err != nil {
		t.Fatal(err)
	}
	seedPinyinSounds(t, s)

	quizzes := []struct {
		name string
		// setDue sets the due date of one of the two cards.
		setDue string
		a, b   any
		next   func() (any, error)
	}{
		{"words", `UPDATE sm2_progress SET due_date = datetime('now', ?) WHERE word_id = (SELECT id FROM words WHERE user_id = 2 AND text = ?)`, "甲", "乙",
			func() (any, error) {
				w, _, _, err := s.GetNextCard(ctx, 2, nil, "", false, nil, false)
				if w == nil {
					return nil, err
				}
				return w.Text, err
			}},
		{"components", `UPDATE component_progress SET due_date = datetime('now', ?) WHERE user_id = 2 AND character = ?`, "口", "木",
			func() (any, error) {
				c, err := s.GetNextComponentCard(ctx, 2, []string{"en"}, nil)
				if c == nil {
					return nil, err
				}
				return c.Character, err
			}},
		{"mnemonics", `UPDATE hmm_progress SET due_date = datetime('now', ?) WHERE user_id = 2 AND entity_type = ?`, "actor", "prop",
			func() (any, error) {
				c, _, err := s.GetNextDueHMMCard(ctx, 2, []string{"actor", "prop"})
				if c == nil {
					return nil, err
				}
				return c.EntityType, err
			}},
		{"pinyin", `UPDATE pinyin_progress SET due_date = datetime('now', ?) WHERE user_id = 2 AND sound_id = (SELECT id FROM pinyin_sounds WHERE filename = ?)`, "zhi1.mp3", "a1.mp3",
			func() (any, error) {
				p, _, err := s.GetNextPinyinCard(ctx, pinyinTestUserID, []string{"zh_ch_sh_r", "vowels"}, false)
				if p == nil {
					return nil, err
				}
				return p.Filename, err
			}},
	}
	steps := []struct {
		name, aDue, bDue string
		want             func(a, b any) any
	}{
		{"overdue first", "-1 minutes", "+5 minutes", func(a, b any) any { return a }},
		{"outside the retry window before inside", "+1 minutes", "+5 minutes", func(a, b any) any { return b }},
		{"both inside the retry window", "+1 minutes", "+2 minutes", func(a, b any) any { return a }},
		{"nothing due today", "+2 days", "+3 days", func(a, b any) any { return nil }},
	}
	for _, q := range quizzes {
		for _, st := range steps {
			for card, due := range map[any]string{q.a: st.aDue, q.b: st.bDue} {
				if _, err := s.db.Exec(q.setDue, due, card); err != nil {
					t.Fatal(err)
				}
			}
			got, err := q.next()
			if err != nil {
				t.Fatalf("%s: %s: %v", q.name, st.name, err)
			}
			if want := st.want(q.a, q.b); got != want {
				t.Errorf("%s: %s: got %v, want %v", q.name, st.name, got, want)
			}
		}
	}
}
