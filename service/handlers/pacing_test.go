package handlers_test

import (
	"context"
	"net/http"
	"strconv"
	"testing"
	"vocabulary_trainer/db"
	"vocabulary_trainer/handlers"
	"vocabulary_trainer/models"

	"github.com/go-chi/chi/v5"
)

// pacingRouters returns one router per user on one shared QuizHandler, as in
// the server.
func pacingRouters(s *db.Store, userIDs ...int64) []http.Handler {
	quizH := &handlers.QuizHandler{Store: s}
	routers := make([]http.Handler, len(userIDs))
	for i, id := range userIDs {
		r := chi.NewRouter()
		r.Use(handlers.WithUserID(id))
		r.Get("/api/quiz/next", quizH.Next)
		r.Get("/api/quiz/stats", quizH.Stats)
		r.Post("/api/quiz/advance", quizH.Advance)
		r.Post("/api/quiz/acknowledge", quizH.Acknowledge)
		r.Post("/api/quiz/acknowledge-random", quizH.AcknowledgeRandom)
		routers[i] = r
	}
	return routers
}

func getStatsMap(t *testing.T, r http.Handler, query string) map[string]any {
	t.Helper()
	rec := do(t, r, "GET", "/api/quiz/stats"+query, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("stats: want 200, got %d: %s", rec.Code, rec.Body)
	}
	var stats map[string]any
	decodeJSON(t, rec, &stats)
	return stats
}

func resetNewCap(t *testing.T, r http.Handler) {
	t.Helper()
	rec := do(t, r, "POST", "/api/quiz/advance", map[string]any{"count": 0, "reset_new_cap": true})
	if rec.Code != http.StatusOK {
		t.Fatalf("reset cap: want 200, got %d: %s", rec.Code, rec.Body)
	}
}

// TestCapReset_IsPerUser covers issue #703: "Introduce new words" of one user
// must not change the daily cap of another user.
func TestCapReset_IsPerUser(t *testing.T) {
	s := openTestDB(t)
	a, b := newLearner(t, s), newLearner(t, s)
	for _, id := range []int64{a, b} {
		setPacing(t, s, id, func(st *models.UserSettings) { st.MaxNewWordsPerDay = 2 })
		for _, zh := range []string{"一", "二", "三", "四", "五", "六"} {
			seedWordForUser(t, s, id, zh, "", []string{zh + "-en"})
		}
	}
	routers := pacingRouters(s, a, b)
	ra, rb := routers[0], routers[1]
	// A uses the cap of 2.
	if rec := do(t, ra, "POST", "/api/quiz/acknowledge-random", map[string]any{"count": 2}); rec.Code != http.StatusOK {
		t.Fatalf("acknowledge-random: %d %s", rec.Code, rec.Body)
	}

	check := func(step string, wantA, wantB float64) {
		t.Helper()
		if got := getStatsMap(t, ra, "")["new_available"]; got != wantA {
			t.Errorf("%s: A new_available: want %v, got %v", step, wantA, got)
		}
		if got := getStatsMap(t, rb, "")["new_available"]; got != wantB {
			t.Errorf("%s: B new_available: want %v, got %v", step, wantB, got)
		}
	}
	check("start", 0, 2)
	resetNewCap(t, ra)
	check("A resets the cap", 2, 2)
	resetNewCap(t, rb)
	check("B resets the cap", 2, 2)

	// The onboarding endpoint uses the same cap.
	rec := do(t, rb, "POST", "/api/quiz/acknowledge-random", map[string]any{"count": 6})
	var resp map[string]int
	decodeJSON(t, rec, &resp)
	if resp["acknowledged"] != 2 {
		t.Errorf("B acknowledge-random: want 2, got %d", resp["acknowledged"])
	}
}

// setPacing stores user settings with all gates and the cooldown off, changed
// by set.
func setPacing(t *testing.T, s *db.Store, userID int64, set func(*models.UserSettings)) {
	t.Helper()
	ctx := context.Background()
	cur, err := s.GetUserSettings(ctx, userID)
	if err != nil {
		t.Fatal(err)
	}
	st := *cur
	st.BaselineLapsedEnabled = false
	st.NewWordCooldownMinutes = 0
	set(&st)
	if err := s.UpdateUserSettings(ctx, userID, st); err != nil {
		t.Fatal(err)
	}
}

// useDailyCapOfOne sets the daily cap of user 2 to 1 and uses it with a word
// that is due next week, so new words are blocked and no card is due.
func useDailyCapOfOne(t *testing.T, s *db.Store) {
	t.Helper()
	setPacing(t, s, 2, func(st *models.UserSettings) { st.MaxNewWordsPerDay = 1 })
	id := seedWord(t, s, "旧词", "", []string{"old word"})
	if err := s.AcknowledgeWord(context.Background(), 2, id); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ExecForTest(`UPDATE sm2_progress SET due_date = datetime('now', '+7 days') WHERE word_id = ?`, id); err != nil {
		t.Fatal(err)
	}
}

// TestStatsAndNext_AgreeOnEveryGate covers issue #703: when Next does not
// serve a new word, the stats must not offer one, and they say why.
func TestStatsAndNext_AgreeOnEveryGate(t *testing.T) {
	const seen = `UPDATE sm2_progress SET first_seen_at = datetime('now', '-5 days'), learning_new_word = 0, `
	gates := []struct {
		name string
		// reason is the expected new_pause.reason, "" for none.
		reason       string
		value, limit float64
		newAvailable float64
		set          func(*models.UserSettings)
		progress     string // progress of the seen word 水
	}{
		{"no gate", "", 0, 0, 1, func(st *models.UserSettings) {},
			seen + `total_attempts = 5, total_correct = 5, due_date = datetime('now', '+2 days')`},
		{"cap", "", 0, 0, 0, func(st *models.UserSettings) { st.MaxNewWordsPerDay = 1 },
			`UPDATE sm2_progress SET first_seen_at = CURRENT_TIMESTAMP, due_date = datetime('now', '+2 days')`},
		{"due today", "due_today", 1, 0, 0, func(st *models.UserSettings) { st.BaselineDueTodayEnabled, st.BaselineDueTodayValue = true, 0 },
			seen + `total_attempts = 5, total_correct = 5, due_date = datetime('now', '-1 hour')`},
		{"struggling", "struggling", 1, 0, 0, func(st *models.UserSettings) { st.BaselineStrugglingEnabled, st.BaselineStrugglingValue = true, 0 },
			seen + `total_attempts = 5, total_correct = 1, due_date = datetime('now', '+2 days')`},
		{"learning", "learning", 1, 0, 0, func(st *models.UserSettings) { st.BaselineLearningEnabled, st.BaselineLearningValue = true, 0 },
			seen + `total_attempts = 5, total_correct = 3, due_date = datetime('now', '+2 days')`},
		{"new bucket", "new_bucket", 1, 0, 0, func(st *models.UserSettings) { st.BaselineNewBucketEnabled, st.BaselineNewBucketValue = true, 0 },
			`UPDATE sm2_progress SET first_seen_at = datetime('now', '-1 day'), learning_new_word = 1, due_date = datetime('now', '-1 hour')`},
		{"accuracy", "accuracy", 62, 70, 0, func(st *models.UserSettings) { st.BaselineAccuracyEnabled, st.BaselineAccuracyValue = true, 70 },
			seen + `total_attempts = 5, total_correct = 5, due_date = datetime('now', '+2 days')`},
		{"lapsed", "lapsed", 1, 0, 0, func(st *models.UserSettings) { st.BaselineLapsedEnabled, st.BaselineLapsedValue = true, 0 },
			seen + `total_attempts = 5, total_correct = 5, consecutive_lapses = 1, due_date = datetime('now', '+2 days')`},
	}
	for _, g := range gates {
		t.Run(g.name, func(t *testing.T) {
			s := openTestDB(t)
			r := pacingRouters(s, 2)[0]
			seenID := seedWord(t, s, "水", "", []string{"water"})
			if _, err := s.ExecForTest(g.progress+` WHERE word_id = ?`, seenID); err != nil {
				t.Fatal(err)
			}
			seedWord(t, s, "火", "", []string{"fire"})
			if _, err := s.ExecForTest(`INSERT INTO daily_stats (user_id, date, attempts, mistakes) VALUES (2, date('now', '-1 day'), 50, 19)`); err != nil {
				t.Fatal(err)
			}
			setPacing(t, s, 2, g.set)

			stats := getStatsMap(t, r, "")
			if stats["new_available"] != g.newAvailable || stats["has_unseen"] != float64(1) {
				t.Errorf("want new_available %v and has_unseen 1, got %v and %v", g.newAvailable, stats["new_available"], stats["has_unseen"])
			}
			pause, _ := stats["new_pause"].(map[string]any)
			if g.reason == "" {
				if _, ok := stats["new_pause"]; ok {
					t.Errorf("want no new_pause, got %v", stats["new_pause"])
				}
			} else if pause["reason"] != g.reason || pause["value"] != g.value || pause["limit"] != g.limit {
				t.Errorf("new_pause: want %s %v/%v, got %v", g.reason, g.value, g.limit, stats["new_pause"])
			}

			// With exclude, Next can serve a card that is not due, but never the
			// new word that the stats do not offer.
			for _, query := range []string{"", "&exclude=" + strconv.FormatInt(seenID, 10)} {
				rec := do(t, r, "GET", "/api/quiz/next?langs=en"+query, nil)
				served := false
				if rec.Code == http.StatusOK {
					var card models.QuizCard
					decodeJSON(t, rec, &card)
					served = card.Prompt == "火"
				}
				if want := g.newAvailable > 0; served != want {
					t.Errorf("next %q: new word served = %v, stats offer one = %v", query, served, want)
				}
			}
		})
	}
}

// The cooldown ends after a minute, so the stats still offer new words and
// show no pause. Next holds the new word back (issue #703).
func TestStats_CooldownKeepsNewAvailable(t *testing.T) {
	s := openTestDB(t)
	r := pacingRouters(s, 2)[0]
	ctx := context.Background()
	for i := 0; i < 20; i++ { // below 20 introduced words there is no cooldown
		if err := s.AcknowledgeWord(ctx, 2, seedWord(t, s, "字"+strconv.Itoa(i), "", []string{"w" + strconv.Itoa(i)})); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.ExecForTest(`UPDATE sm2_progress SET due_date = datetime('now', '+2 days') WHERE first_seen_at IS NOT NULL`); err != nil {
		t.Fatal(err)
	}
	seedWord(t, s, "火", "", []string{"fire"})
	setPacing(t, s, 2, func(st *models.UserSettings) { st.MaxNewWordsPerDay, st.NewWordCooldownMinutes = 100, 60 })

	stats := getStatsMap(t, r, "")
	if stats["new_available"] != float64(1) {
		t.Errorf("new_available: want 1 during the cooldown, got %v", stats["new_available"])
	}
	if _, ok := stats["new_pause"]; ok {
		t.Errorf("want no new_pause during the cooldown, got %v", stats["new_pause"])
	}
	if rec := do(t, r, "GET", "/api/quiz/next?langs=en", nil); rec.Code != http.StatusNotFound {
		t.Errorf("next during the cooldown: want 404, got %d: %s", rec.Code, rec.Body)
	}
}

// "Introduce new words" resets only the cap. When a gate blocks too, the stats
// must name the gate, so the page can hide the button.
func TestStats_GateIsShownWhenCapIsUsed(t *testing.T) {
	s := openTestDB(t)
	r := pacingRouters(s, 2)[0]
	useDailyCapOfOne(t, s)
	seedWord(t, s, "火", "", []string{"fire"})
	seedLapsedWord(t, s, "山")
	setPacing(t, s, 2, func(st *models.UserSettings) {
		st.MaxNewWordsPerDay = 1
		st.BaselineLapsedEnabled, st.BaselineLapsedValue = true, 0
	})
	for _, step := range []string{"cap used", "cap reset"} {
		stats := getStatsMap(t, r, "")
		pause, _ := stats["new_pause"].(map[string]any)
		if pause["reason"] != "lapsed" || stats["new_available"] != float64(0) {
			t.Errorf("%s: want reason lapsed and new_available 0, got %v and %v", step, stats["new_pause"], stats["new_available"])
		}
		resetNewCap(t, r)
	}
}
