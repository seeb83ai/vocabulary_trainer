package handlers_test

import (
	"net/http"
	"net/url"
	"testing"
	"vocabulary_trainer/models"
)

// TestStatsAgreeWithNext covers issue #714: if the stats report a due or a new
// word, Next returns a card, and the reverse. Word A goes through all states of
// a word, word B is unseen. Both are tested as normal and as known word.
func TestStatsAgreeWithNext(t *testing.T) {
	s := openTestDB(t)
	r := newRouter(s)
	setPacing(t, s, 2, func(st *models.UserSettings) { st.MaxNewWordsPerDay = 100 })
	a := seedWord(t, s, "旧", "", []string{"old"})
	b := seedWord(t, s, "新", "", []string{"new"})

	const seen = `first_seen_at = datetime('now', '-5 days'), `
	const overdue = `due_date = datetime('now', '-1 hour'), `
	progress := func(correct, attempts string) string {
		return `learning_new_word = 0, total_correct = ` + correct + `, total_attempts = ` + attempts
	}
	states := []struct{ name, set, tier string }{
		{"unseen", `first_seen_at = NULL, ` + overdue + `learning_new_word = 1, total_correct = 0, total_attempts = 0`, ""},
		{"unseen without learning flag", `first_seen_at = NULL, ` + overdue + progress("0", "0"), ""},
		{"learning phase", seen + overdue + `learning_new_word = 1, total_correct = 1, total_attempts = 1`, "new"},
		{"struggling", seen + overdue + progress("1", "10"), "0-49"},
		{"learning", seen + overdue + progress("6", "10"), "50-69"},
		{"practicing", seen + overdue + progress("8", "10"), "70-84"},
		{"mastered", seen + overdue + progress("10", "10"), "85-100"},
		{"due later today", seen + `due_date = datetime(date('now', '+1 day'), '-1 second'), ` + progress("1", "10"), "0-49"},
		{"due tomorrow", seen + `due_date = datetime(date('now', '+1 day'), '+1 second'), ` + progress("1", "10"), "0-49"},
	}
	for _, st := range states {
		if _, err := s.ExecForTest(`UPDATE sm2_progress SET `+st.set+` WHERE word_id = ?`, a); err != nil {
			t.Fatal(err)
		}
		for _, aKnown := range []bool{false, true} {
			for _, bKnown := range []bool{false, true} {
				for id, known := range map[int64]bool{a: aKnown, b: bKnown} {
					if _, err := s.ExecForTest(`UPDATE sm2_progress SET is_known = ? WHERE word_id = ?`, known, id); err != nil {
						t.Fatal(err)
					}
				}
				for _, tier := range []string{"", "new", "0-49", "50-69", "70-84", "85-100"} {
					query := "?mnemonics=false&bucket=" + url.QueryEscape(tier)
					stats := getStatsMap(t, r, query)
					due, fresh := stats["due_today"].(float64), stats["new_available"].(float64)
					rec := do(t, r, "GET", "/api/quiz/next"+query, nil)
					if served := rec.Code == http.StatusOK; served != (due+fresh > 0) {
						t.Errorf("A %s (known %v), B known %v, tier %q: stats say %v due and %v new, next returns %d",
							st.name, aKnown, bKnown, tier, due, fresh, rec.Code)
						continue
					} else if !served {
						continue
					}
					var card models.QuizCard
					decodeJSON(t, rec, &card)
					if (card.WordID == a && aKnown) || (card.WordID == b && bKnown) {
						t.Errorf("A %s (known %v), B known %v, tier %q: next asks for a known word", st.name, aKnown, bKnown, tier)
					}
					if tier != "" && (card.WordID != a || st.tier != tier) {
						t.Errorf("A %s (known %v), B known %v, tier %q: next returns word %d of another tier", st.name, aKnown, bKnown, tier, card.WordID)
					}
				}
			}
		}
	}
}

// TestQuizNext_SentenceCardUsesTierFilter checks that Next passes the tier
// filter on to the sentence cards.
func TestQuizNext_SentenceCardUsesTierFilter(t *testing.T) {
	s := openTestDB(t)
	_, mai, _ := seedSentenceScenario(t, s, 2)
	enableSentenceBlank(t, s, 2, true, 100)
	if _, err := s.ExecForTest(`UPDATE sm2_progress SET learning_new_word = 0, total_correct = 10, total_attempts = 10,
		due_date = datetime('now', '-1 hour') WHERE word_id = ?`, mai); err != nil {
		t.Fatal(err)
	}
	r := newRouter(s)
	for _, c := range []struct {
		tier string
		want int
	}{{"85-100", http.StatusOK}, {"0-49", http.StatusNotFound}} {
		rec := do(t, r, "GET", "/api/quiz/next?mnemonics=false&bucket="+c.tier, nil)
		if rec.Code != c.want {
			t.Errorf("tier %s: want %d, got %d: %s", c.tier, c.want, rec.Code, rec.Body)
		}
	}
}
