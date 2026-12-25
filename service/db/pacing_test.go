package db

import (
	"context"
	"sync"
	"testing"
	"time"
	"vocabulary_trainer/models"
)

// setPacing stores the settings of user 2 with all gates and the cooldown off
// and a cap of 100, changed by set.
func setPacing(t *testing.T, s *Store, userID int64, set func(*models.UserSettings)) {
	t.Helper()
	ctx := context.Background()
	cur, err := s.GetUserSettings(ctx, userID)
	if err != nil {
		t.Fatal(err)
	}
	st := *cur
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
	if err := s.UpdateUserSettings(ctx, userID, st); err != nil {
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

func TestNewWordPacing_CapAndReset(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	setPacing(t, s, 2, func(st *models.UserSettings) { st.MaxNewWordsPerDay = 2 })
	for _, zh := range []string{"一", "二"} {
		if err := s.AcknowledgeWord(ctx, 2, seedWord(t, s, zh, "", []string{zh + "-en"})); err != nil {
			t.Fatal(err)
		}
	}

	if p := mustPacing(t, s, 2); p != (NewWordPacing{PerDay: 2, Cap: 2, NewToday: 2, Block: "cap", Value: 2, Limit: 2}) {
		t.Errorf("cap used: got %+v", p)
	}
	if err := s.ResetNewWordCap(ctx, 2); err != nil {
		t.Fatal(err)
	}
	if p := mustPacing(t, s, 2); p != (NewWordPacing{PerDay: 2, Cap: 4, NewToday: 2, Remaining: 2}) {
		t.Errorf("after the reset: got %+v", p)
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
