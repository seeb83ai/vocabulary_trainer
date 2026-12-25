package handlers_test

import (
	"context"
	"net/http"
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
