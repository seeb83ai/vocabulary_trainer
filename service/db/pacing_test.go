package db

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"
	"vocabulary_trainer/models"
)

// pacingSettings returns st with all gates and the cooldown off and a cap of
// 100, changed by set.
func pacingSettings(st models.UserSettings, set func(*models.UserSettings)) models.UserSettings {
	st.MaxNewWordsPerDay = 100
	st.NewWordCooldownMinutes = 0
	st.BaselineDueTodayEnabled = false
	st.BaselineStrugglingEnabled = false
	st.BaselineLearningEnabled = false
	st.BaselineNewBucketEnabled = false
	st.BaselineAccuracyEnabled = false
	st.BaselineLapsedEnabled = false
	if set != nil {
		set(&st)
	}
	return st
}

func setPacing(t *testing.T, s *Store, userID int64, set func(*models.UserSettings)) {
	t.Helper()
	cur, err := s.GetUserSettings(context.Background(), userID)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateUserSettings(context.Background(), userID, pacingSettings(*cur, set)); err != nil {
		t.Fatal(err)
	}
}

func mustPacing(t *testing.T, s *Store, userID int64, tags ...string) NewWordPacing {
	t.Helper()
	p, err := s.NewWordPacing(context.Background(), userID, tags)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// nextPacedCard returns the card that the quiz serves with the given gates:
// NewWordPacing decides, GetNextCard selects.
func nextPacedCard(ctx context.Context, s *Store, userID int64, tags []string, excludeIDs []int64, gates func(*models.UserSettings)) (*models.Word, error) {
	cur, err := s.GetUserSettings(ctx, userID)
	if err != nil {
		return nil, err
	}
	if err := s.UpdateUserSettings(ctx, userID, pacingSettings(*cur, gates)); err != nil {
		return nil, err
	}
	p, err := s.NewWordPacing(ctx, userID, tags)
	if err != nil {
		return nil, err
	}
	w, _, _, err := s.GetNextCard(ctx, userID, tags, "", p.Block == "", excludeIDs, true)
	return w, err
}

func TestNewWordPacing_CapAndReset(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	setPacing(t, s, 2, func(st *models.UserSettings) { st.MaxNewWordsPerDay = 2 })
	for _, zh := range []string{"一", "二"} {
		if err := s.AcknowledgeWord(ctx, 2, seedWord(t, s, zh, "", []string{zh + "-en"})); err != nil {
			t.Fatal(err)
		}
	}

	if p := mustPacing(t, s, 2); p != (NewWordPacing{PerDay: 2, Cap: 2, NewToday: 2, Block: BlockCap, Value: 2, Limit: 2}) {
		t.Errorf("cap used: got %+v", p)
	}
	if err := s.ResetNewWordCap(ctx, 2); err != nil {
		t.Fatal(err)
	}
	if p := mustPacing(t, s, 2); p != (NewWordPacing{PerDay: 2, Cap: 4, NewToday: 2, Remaining: 2}) {
		t.Errorf("after the reset: got %+v", p)
	}
}

// When more than one gate blocks, the first in the fixed order is the reason
// (issue #703). The cap is behind the baselines, the cooldown is last.
func TestNewWordPacing_GateOrder(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	// 20 introduced words, so the cooldown applies. Three of them are a
	// Struggling, a Learning and a lapsed word. setTierProgress moves the first two
	// out of today, so 18 words are new and due today.
	ids := make([]int64, 20)
	for i := range ids {
		ids[i] = seedWord(t, s, fmt.Sprintf("字%d", i), "", []string{fmt.Sprintf("w%d", i)})
		if err := s.AcknowledgeWord(ctx, 2, ids[i]); err != nil {
			t.Fatal(err)
		}
	}
	setTierProgress(t, s, ids[0], 1, 5, 0, false)
	setTierProgress(t, s, ids[1], 3, 5, 0, false)
	for _, q := range []string{
		fmt.Sprintf(`UPDATE sm2_progress SET consecutive_lapses = 1 WHERE word_id = %d`, ids[2]),
		`INSERT INTO daily_stats (user_id, date, attempts, mistakes) VALUES (2, date('now', '-1 day'), 50, 19)`,
	} {
		if _, err := s.db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}

	// Each step turns off the gate that blocked in the step before.
	steps := []struct {
		block   string
		value   int
		limit   int
		turnOff func(*models.UserSettings)
	}{
		{BlockAccuracy, 62, 70, func(st *models.UserSettings) { st.BaselineAccuracyEnabled = false }},
		{BlockLapsed, 1, 0, func(st *models.UserSettings) { st.BaselineLapsedEnabled = false }},
		{BlockDueToday, 18, 0, func(st *models.UserSettings) { st.BaselineDueTodayEnabled = false }},
		{BlockStruggling, 1, 0, func(st *models.UserSettings) { st.BaselineStrugglingEnabled = false }},
		{BlockLearning, 1, 0, func(st *models.UserSettings) { st.BaselineLearningEnabled = false }},
		{BlockNewBucket, 18, 0, func(st *models.UserSettings) { st.BaselineNewBucketEnabled = false }},
		{BlockCap, 18, 5, func(st *models.UserSettings) { st.MaxNewWordsPerDay = 100 }},
		{BlockCooldown, 18, 0, func(st *models.UserSettings) { st.NewWordCooldownMinutes = 0 }},
	}
	st := pacingSettings(models.UserSettings{}, func(st *models.UserSettings) {
		st.MaxNewWordsPerDay = 5
		st.NewWordCooldownMinutes = 60
		st.BaselineAccuracyEnabled, st.BaselineAccuracyValue = true, 70
		st.BaselineLapsedEnabled, st.BaselineLapsedValue = true, 0
		st.BaselineDueTodayEnabled, st.BaselineDueTodayValue = true, 0
		st.BaselineStrugglingEnabled, st.BaselineStrugglingValue = true, 0
		st.BaselineLearningEnabled, st.BaselineLearningValue = true, 0
		st.BaselineNewBucketEnabled, st.BaselineNewBucketValue = true, 0
	})
	for _, step := range steps {
		if err := s.UpdateUserSettings(ctx, 2, st); err != nil {
			t.Fatal(err)
		}
		if p := mustPacing(t, s, 2); p.Block != step.block || p.Value != step.value || p.Limit != step.limit {
			t.Errorf("want %s %d/%d, got %s %d/%d", step.block, step.value, step.limit, p.Block, p.Value, p.Limit)
		}
		step.turnOff(&st)
	}
	if err := s.UpdateUserSettings(ctx, 2, st); err != nil {
		t.Fatal(err)
	}
	if p := mustPacing(t, s, 2); p.Block != "" {
		t.Errorf("all gates off: want no block, got %s", p.Block)
	}
}

// The due count of the day start is stored on the first call of the day, also
// when another gate blocks. Later the count would be too low.
func TestNewWordPacing_TakesDueSnapshotWhileAnotherGateBlocks(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	id := seedWord(t, s, "水", "", []string{"water"})
	if err := s.AcknowledgeWord(ctx, 2, id); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`INSERT INTO daily_stats (user_id, date, attempts, mistakes) VALUES (2, date('now', '-1 day'), 50, 19)`); err != nil {
		t.Fatal(err)
	}
	gates := func(st *models.UserSettings) {
		st.BaselineAccuracyEnabled, st.BaselineAccuracyValue = true, 70
		st.BaselineDueTodayEnabled, st.BaselineDueTodayValue = true, 0
	}
	setPacing(t, s, 2, gates)
	if p := mustPacing(t, s, 2); p.Block != BlockAccuracy {
		t.Fatalf("want %s, got %s", BlockAccuracy, p.Block)
	}
	// The word is done for today, and the accuracy gate is turned off.
	if _, err := s.db.Exec(`UPDATE sm2_progress SET due_date = datetime('now', '+3 days') WHERE word_id = ?`, id); err != nil {
		t.Fatal(err)
	}
	setPacing(t, s, 2, func(st *models.UserSettings) { gates(st); st.BaselineAccuracyEnabled = false })
	if p := mustPacing(t, s, 2); p.Block != BlockDueToday || p.Value != 1 {
		t.Errorf("want due_today 1, got %s %d", p.Block, p.Value)
	}
}

// The reset is valid for the UTC day, because the count of today's new words
// uses date('now').
func TestResetNewWordCap_UsesUTCDate(t *testing.T) {
	// Move the server to a time zone where the local date is not the UTC date.
	old := time.Local
	t.Cleanup(func() { time.Local = old })
	offset := 14 * 3600
	if time.Now().UTC().Hour() < 11 {
		offset = -12 * 3600
	}
	time.Local = time.FixedZone("test", offset)

	s := openTestDB(t)
	if err := s.ResetNewWordCap(context.Background(), 2); err != nil {
		t.Fatal(err)
	}
	if got, want := s.capResets[2].date, time.Now().UTC().Format("2006-01-02"); got != want {
		t.Errorf("reset date: want %s (UTC), got %s", want, got)
	}
}

// A reset ends with its day, and the next reset removes the old entries of all
// users, so the map holds only users who reset the cap today.
func TestResetNewWordCap_OldDatesAreIgnoredAndRemoved(t *testing.T) {
	s := openTestDB(t)
	setPacing(t, s, 2, func(st *models.UserSettings) { st.MaxNewWordsPerDay = 2 })
	s.capResets = map[int64]capReset{
		2:  {date: "2020-01-01", base: 50},
		77: {date: "2020-01-01", base: 3},
	}
	if p := mustPacing(t, s, 2); p.Cap != 2 {
		t.Errorf("a reset of an old day must not count: want cap 2, got %d", p.Cap)
	}
	if err := s.ResetNewWordCap(context.Background(), 2); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.capResets[77]; ok || len(s.capResets) != 1 {
		t.Errorf("old entries must be removed, got %v", s.capResets)
	}
}

func TestNewWordPacing_ConcurrentResets(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		userID := int64(1 + i%2)
		wg.Add(2)
		go func() {
			defer wg.Done()
			if err := s.ResetNewWordCap(ctx, userID); err != nil {
				t.Error(err)
			}
		}()
		go func() {
			defer wg.Done()
			if _, err := s.NewWordPacing(ctx, userID, nil); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
}
