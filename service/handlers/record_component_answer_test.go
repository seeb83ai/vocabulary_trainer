package handlers_test

import (
	"context"
	"net/http"
	"testing"
	"time"

	"vocabulary_trainer/db"
	"vocabulary_trainer/models"
)

// savedReview holds what an answer to a component or a mnemonic card changes
// (issue #716).
type savedReview struct {
	Correct, Attempts, Reps int
	Due                     time.Time
	Pending                 bool // prev_state is set: "Accept as correct" is possible
	DayAttempts, DayWrong   int
}

func readSavedComponent(t *testing.T, s *db.Store) savedReview {
	t.Helper()
	ctx := context.Background()
	p, due, err := s.GetComponentProgressForTest(ctx, 2, "女")
	if err != nil {
		t.Fatal(err)
	}
	prev, err := s.GetComponentPrevState(ctx, 2, "女")
	if err != nil {
		t.Fatal(err)
	}
	return withDayCounts(t, s, savedReview{Correct: p.TotalCorrect, Attempts: p.TotalAttempts, Reps: p.Repetitions,
		Due: due, Pending: prev != nil})
}

func readSavedMnemonic(t *testing.T, s *db.Store) savedReview {
	t.Helper()
	p, err := s.GetHMMProgress(context.Background(), 2, models.HMMEntityActor, "b")
	if err != nil {
		t.Fatal(err)
	}
	return withDayCounts(t, s, savedReview{Correct: p.TotalCorrect, Attempts: p.TotalAttempts, Reps: p.Repetitions, Due: p.DueDate})
}

func withDayCounts(t *testing.T, s *db.Store, r savedReview) savedReview {
	t.Helper()
	var err error
	if r.DayAttempts, r.DayWrong, _, err = s.GetTodaySessionInfo(context.Background(), 2); err != nil {
		t.Fatal(err)
	}
	return r
}

// seedComponentAndMnemonic adds the due component 女 (woman) and the mnemonic
// actor of the initial b (Bruce Lee).
func seedComponentAndMnemonic(t *testing.T, s *db.Store) {
	t.Helper()
	ctx := context.Background()
	if err := s.SeedHanziDecompositionForTest(ctx, "女", "woman"); err != nil {
		t.Fatal(err)
	}
	s.InsertComponentProgressForTest(ctx, 2, "女", time.Now().Add(-time.Hour))
	if err := s.UpdateHMMActor(ctx, 2, "b", "Bruce Lee"); err != nil {
		t.Fatal(err)
	}
}

// A component or mnemonic answer is saved completely or not at all, like a
// word answer (issue #716). A failed write gives a 500, and the same answer
// counts once when the learner sends it again.
func TestComponentAndMnemonicAnswer_FailedWriteSavesNothing(t *testing.T) {
	component := func(answer string) map[string]any { return map[string]any{"character": "女", "answer": answer} }
	tile := func(correct bool) map[string]any {
		return map[string]any{"kind": "component", "character": "女", "correct": correct}
	}
	mnemonic := func(answer string) map[string]any {
		return map[string]any{"entity_type": models.HMMEntityActor, "entity_key": "b", "answer": answer}
	}
	const saveComponentStat, saveMnemonicStat = "INSERT ON component_stats", "INSERT ON hmm_stats"

	cases := []struct {
		name        string
		wrongBefore bool // a wrong component answer comes first
		path        string
		body        map[string]any
		fail        string
		read        func(*testing.T, *db.Store) savedReview
		want        savedReview // after the second try, without Due
	}{
		{"component correct", false, "/api/component/answer", component("woman"), saveComponentStat, readSavedComponent,
			savedReview{Correct: 1, Attempts: 1, Reps: 1, DayAttempts: 1}},
		{"component wrong", false, "/api/component/answer", component("xyz"), saveComponentStat, readSavedComponent,
			savedReview{Attempts: 1, Pending: true, DayAttempts: 1, DayWrong: 1}},
		{"match game tile correct", false, "/api/quiz/match-answer", tile(true), saveComponentStat, readSavedComponent,
			savedReview{Correct: 1, Attempts: 1, Reps: 1, DayAttempts: 1}},
		{"match game tile wrong", false, "/api/quiz/match-answer", tile(false), saveComponentStat, readSavedComponent,
			savedReview{Attempts: 1, Pending: true, DayAttempts: 1, DayWrong: 1}},
		{"component accept", true, "/api/component/accept-correct", component(""), "UPDATE ON component_stats", readSavedComponent,
			savedReview{Correct: 1, Attempts: 1, Reps: 1, DayAttempts: 1}},
		{"mnemonic correct", false, "/api/hmm-quiz/answer", mnemonic("Bruce Lee"), saveMnemonicStat, readSavedMnemonic,
			savedReview{Correct: 1, Attempts: 1, Reps: 1, DayAttempts: 1}},
		{"mnemonic wrong", false, "/api/hmm-quiz/answer", mnemonic("xyz"), saveMnemonicStat, readSavedMnemonic,
			savedReview{Attempts: 1, DayAttempts: 1, DayWrong: 1}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := openTestDB(t)
			r := newRouter(s)
			seedComponentAndMnemonic(t, s)
			if tc.wrongBefore {
				do(t, r, "POST", "/api/component/answer", component("xyz"))
			}
			before := tc.read(t, s)

			failWrite(t, s, tc.fail)
			if rec := do(t, r, "POST", tc.path, tc.body); rec.Code != http.StatusInternalServerError {
				t.Errorf("status = %d, want 500 (body: %s)", rec.Code, rec.Body)
			}
			if got := tc.read(t, s); got != before {
				t.Errorf("a failed answer was saved in part:\n got %+v\nwant %+v", got, before)
			}

			allowWrite(t, s)
			if rec := do(t, r, "POST", tc.path, tc.body); rec.Code != http.StatusOK {
				t.Errorf("retry: status = %d, want 200 (body: %s)", rec.Code, rec.Body)
			}
			got := tc.read(t, s)
			got.Due = time.Time{}
			if got != tc.want {
				t.Errorf("saved after the retry:\n got %+v\nwant %+v", got, tc.want)
			}
		})
	}
}

// A named mnemonic entry without a progress row gives a 404.
func TestHMMQuizAnswer_NoProgress(t *testing.T) {
	s := openTestDB(t)
	seedComponentAndMnemonic(t, s)
	if _, err := s.ExecForTest(`DELETE FROM hmm_progress`); err != nil {
		t.Fatal(err)
	}
	rec := do(t, newRouter(s), "POST", "/api/hmm-quiz/answer", models.HMMAnswerRequest{
		EntityType: models.HMMEntityActor, EntityKey: "b", Answer: "Bruce Lee"})
	if rec.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404 (body: %s)", rec.Code, rec.Body)
	}
}
