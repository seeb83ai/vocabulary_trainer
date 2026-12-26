package handlers_test

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"strings"
	"testing"
	"time"

	"vocabulary_trainer/db"
	"vocabulary_trainer/models"
)

// sm2Step is the saved progress after one answer, and the tier that the
// response shows. It is one line of a want list below.
func sm2Step(t *testing.T, answer rune, p models.SM2Progress, tier, prevTier string, graduated bool) string {
	t.Helper()
	// The due date has a random part: 2-9 minutes, or up to 2 hours around full days.
	wait := time.Until(p.DueDate)
	days := math.Round(wait.Hours() / 24)
	if off := wait - time.Duration(days*24)*time.Hour; off < -121*time.Minute || off > 121*time.Minute ||
		(days == 0 && (off < time.Minute || off > 9*time.Minute)) {
		t.Errorf("due in %v, want 2-9 minutes or full days", wait)
	}
	line := fmt.Sprintf("%c reps=%d ef=%v interval=%d due=%vd counts=%d/%d bonus=%d tier=%s", answer,
		p.Repetitions, p.Easiness, p.IntervalDays, days, p.TotalCorrect, p.TotalAttempts, p.StreakBonus, tier)
	if prevTier != "" {
		line += " from " + prevTier
	}
	if p.LearningNewWord {
		line += " learning"
	}
	if graduated {
		line += " graduated"
	}
	return line
}

// Pins the exact progress after each step of a long series of answers to a
// component, a mnemonic card and a pinyin sound (issue #716). C is a correct
// answer, W a wrong one and A "Accept as correct".
func TestSM2Steps(t *testing.T) {
	ctx := context.Background()
	answerText := func(answer rune, correct, wrong string) string {
		if answer == 'C' {
			return correct
		}
		return wrong
	}
	const mnemonicSeries = "CWCCCCWWWWWWCCCCCCCCCCW"

	cases := []struct {
		name, series string
		step         func(t *testing.T, s *db.Store, r http.Handler, answer rune) string
		want         string
	}{
		{"component", "CCWAWWWWWWWCCCCCCCCCCWAC", func(t *testing.T, s *db.Store, r http.Handler, answer rune) string {
			path := "/api/component/answer"
			if answer == 'A' {
				path = "/api/component/accept-correct"
			}
			rec := do(t, r, "POST", path, map[string]string{"character": "女", "answer": answerText(answer, "woman", "xyz")})
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d (body: %s)", rec.Code, rec.Body)
			}
			var resp models.ComponentAnswerResponse
			decodeJSON(t, rec, &resp)
			p, due, err := s.GetComponentProgressForTest(ctx, 2, "女")
			if err != nil {
				t.Fatal(err)
			}
			if resp.Repetitions != p.Repetitions || resp.IntervalDays != p.IntervalDays ||
				resp.TotalCorrect != p.TotalCorrect || resp.TotalAttempts != p.TotalAttempts {
				t.Errorf("response %+v does not match the saved progress %+v", resp, p)
			}
			return sm2Step(t, answer, models.SM2Progress{Repetitions: p.Repetitions, Easiness: p.Easiness, IntervalDays: p.IntervalDays,
				DueDate: due, TotalCorrect: p.TotalCorrect, TotalAttempts: p.TotalAttempts}, resp.Tier, resp.PrevTier, false)
		}, componentSteps},
		{"mnemonic", mnemonicSeries, func(t *testing.T, s *db.Store, r http.Handler, answer rune) string {
			rec := do(t, r, "POST", "/api/hmm-quiz/answer", models.HMMAnswerRequest{
				EntityType: models.HMMEntityActor, EntityKey: "b", Answer: answerText(answer, "Bruce Lee", "xyz")})
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d (body: %s)", rec.Code, rec.Body)
			}
			var resp models.HMMAnswerResponse
			decodeJSON(t, rec, &resp)
			p, err := s.GetHMMProgress(ctx, 2, models.HMMEntityActor, "b")
			if err != nil {
				t.Fatal(err)
			}
			if resp.Repetitions != p.Repetitions || resp.IntervalDays != p.IntervalDays || resp.StreakBonus != p.StreakBonus ||
				resp.TotalCorrect != p.TotalCorrect || resp.TotalAttempts != p.TotalAttempts || resp.Learning != p.Learning {
				t.Errorf("response %+v does not match the saved progress %+v", resp, p)
			}
			return sm2Step(t, answer, models.SM2Progress{Repetitions: p.Repetitions, Easiness: p.Easiness, IntervalDays: p.IntervalDays,
				DueDate: p.DueDate, TotalCorrect: p.TotalCorrect, TotalAttempts: p.TotalAttempts, StreakBonus: p.StreakBonus,
				LearningNewWord: p.Learning}, resp.Tier, resp.PrevTier, resp.Graduated)
		}, mnemonicSteps},
		{"pinyin", mnemonicSeries, func(t *testing.T, s *db.Store, r http.Handler, answer rune) string {
			rec := do(t, r, "POST", "/api/pinyin-quiz/answer", models.PinyinAnswerRequest{
				SoundID: 1, Mode: models.PinyinModeTypeAnswer, Answer: answerText(answer, "ba1", "ba2")})
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d (body: %s)", rec.Code, rec.Body)
			}
			var resp models.PinyinAnswerResponse
			decodeJSON(t, rec, &resp)
			p, err := s.GetPinyinProgress(ctx, 2, 1)
			if err != nil {
				t.Fatal(err)
			}
			if resp.Repetitions != p.Repetitions || resp.IntervalDays != p.IntervalDays || resp.StreakBonus != p.StreakBonus ||
				resp.TotalCorrect != p.TotalCorrect || resp.TotalAttempts != p.TotalAttempts || resp.Learning != p.LearningNewWord {
				t.Errorf("response %+v does not match the saved progress %+v", resp, p)
			}
			return sm2Step(t, answer, *p, resp.Tier, resp.PrevTier, resp.Graduated)
		}, pinyinSteps},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := openTestDB(t)
			seedComponentAndMnemonic(t, s)
			seedPinyinSounds(t, s)
			r := newRouter(s)
			var got []string
			for _, answer := range tc.series {
				got = append(got, tc.step(t, s, r, answer))
			}
			for i, want := range strings.Split(strings.TrimSpace(tc.want), "\n") {
				if got[i] != want {
					t.Errorf("step %d:\n got %s\nwant %s", i+1, got[i], want)
				}
			}
		})
	}
}

const componentSteps = `
C reps=1 ef=2.5 interval=1 due=1d counts=1/1 bonus=0 tier=Struggling
C reps=2 ef=2.5 interval=6 due=6d counts=2/2 bonus=0 tier=Struggling
W reps=0 ef=1.7000000000000002 interval=0 due=0d counts=2/3 bonus=0 tier=Learning from Struggling
A reps=3 ef=2.5 interval=15 due=15d counts=3/3 bonus=0 tier=Learning from Struggling
W reps=0 ef=1.7000000000000002 interval=0 due=0d counts=3/4 bonus=0 tier=Learning
W reps=0 ef=1.3 interval=0 due=0d counts=3/5 bonus=0 tier=Learning
W reps=0 ef=1.3 interval=0 due=0d counts=3/6 bonus=0 tier=Learning
W reps=0 ef=1.3 interval=0 due=0d counts=3/7 bonus=0 tier=Struggling from Learning
W reps=0 ef=1.3 interval=0 due=0d counts=3/8 bonus=0 tier=Struggling
W reps=0 ef=1.3 interval=0 due=0d counts=3/9 bonus=0 tier=Struggling
W reps=0 ef=1.3 interval=0 due=0d counts=3/10 bonus=0 tier=Struggling
C reps=1 ef=1.3 interval=1 due=1d counts=4/11 bonus=0 tier=Struggling
C reps=2 ef=1.3 interval=6 due=6d counts=5/12 bonus=0 tier=Struggling
C reps=3 ef=1.3 interval=8 due=8d counts=6/13 bonus=0 tier=Struggling
C reps=4 ef=1.3 interval=10 due=10d counts=7/14 bonus=0 tier=Learning from Struggling
C reps=5 ef=1.3 interval=13 due=13d counts=8/15 bonus=0 tier=Learning
C reps=6 ef=1.3 interval=17 due=17d counts=9/16 bonus=0 tier=Learning
C reps=7 ef=1.3 interval=22 due=22d counts=10/17 bonus=0 tier=Learning
C reps=8 ef=1.3 interval=29 due=29d counts=11/18 bonus=0 tier=Learning
C reps=9 ef=1.3 interval=38 due=38d counts=12/19 bonus=0 tier=Learning
C reps=10 ef=1.3 interval=49 due=49d counts=13/20 bonus=0 tier=Learning
W reps=0 ef=1.3 interval=0 due=0d counts=13/21 bonus=0 tier=Learning
A reps=11 ef=1.3 interval=64 due=64d counts=14/21 bonus=0 tier=Learning
C reps=12 ef=1.3 interval=83 due=83d counts=15/22 bonus=0 tier=Learning
`

const mnemonicSteps = `
C reps=1 ef=2.5 interval=1 due=0d counts=1/1 bonus=0 tier=New learning
W reps=0 ef=2.5 interval=1 due=0d counts=1/2 bonus=0 tier=New learning
C reps=1 ef=2.5 interval=1 due=0d counts=2/3 bonus=0 tier=New learning
C reps=2 ef=2.5 interval=1 due=0d counts=3/4 bonus=0 tier=New learning
C reps=0 ef=2.5 interval=1 due=1d counts=3/3 bonus=0 tier=Learning from New graduated
C reps=1 ef=2.5 interval=1 due=1d counts=4/4 bonus=0 tier=Learning
W reps=0 ef=1.7000000000000002 interval=0 due=0d counts=4/5 bonus=0 tier=Learning
W reps=0 ef=1.3 interval=0 due=0d counts=4/6 bonus=0 tier=Learning
W reps=0 ef=1.3 interval=0 due=0d counts=4/7 bonus=0 tier=Learning
W reps=0 ef=1.3 interval=0 due=0d counts=4/8 bonus=0 tier=Learning
W reps=0 ef=1.3 interval=0 due=0d counts=4/9 bonus=0 tier=Struggling from Learning
W reps=0 ef=1.3 interval=0 due=0d counts=4/10 bonus=0 tier=Struggling
C reps=1 ef=1.3 interval=1 due=1d counts=5/11 bonus=0 tier=Struggling
C reps=2 ef=1.3 interval=6 due=6d counts=6/12 bonus=0 tier=Learning from Struggling
C reps=3 ef=1.3 interval=8 due=8d counts=7/13 bonus=0 tier=Learning
C reps=4 ef=1.3 interval=10 due=10d counts=8/14 bonus=0 tier=Learning
C reps=5 ef=1.3 interval=13 due=13d counts=9/15 bonus=0 tier=Learning
C reps=6 ef=1.3 interval=17 due=17d counts=10/16 bonus=2 tier=Practicing from Learning
C reps=7 ef=1.3 interval=22 due=22d counts=11/17 bonus=2 tier=Practicing
C reps=8 ef=1.3 interval=29 due=29d counts=12/18 bonus=2 tier=Practicing
C reps=9 ef=1.3 interval=38 due=38d counts=13/19 bonus=4 tier=Mastered from Practicing
C reps=10 ef=1.3 interval=49 due=49d counts=14/20 bonus=4 tier=Mastered
W reps=0 ef=1.3 interval=0 due=0d counts=14/21 bonus=4 tier=Mastered
`

const pinyinSteps = `
C reps=1 ef=2.5 interval=1 due=0d counts=1/1 bonus=0 tier=New learning
W reps=0 ef=2.5 interval=1 due=0d counts=1/2 bonus=0 tier= learning
C reps=1 ef=2.5 interval=1 due=0d counts=2/3 bonus=0 tier=New learning
C reps=2 ef=2.5 interval=1 due=0d counts=3/4 bonus=0 tier=New learning
C reps=0 ef=2.5 interval=1 due=1d counts=3/3 bonus=0 tier=Learning from New graduated
C reps=1 ef=2.5 interval=1 due=1d counts=4/4 bonus=0 tier=Learning
W reps=0 ef=1.7000000000000002 interval=0 due=0d counts=4/5 bonus=0 tier=
W reps=0 ef=1.3 interval=0 due=0d counts=4/6 bonus=0 tier=
W reps=0 ef=1.3 interval=0 due=0d counts=4/7 bonus=0 tier=
W reps=0 ef=1.3 interval=0 due=0d counts=4/8 bonus=0 tier=
W reps=0 ef=1.3 interval=0 due=0d counts=4/9 bonus=0 tier=
W reps=0 ef=1.3 interval=0 due=0d counts=4/10 bonus=0 tier=
C reps=1 ef=1.3 interval=1 due=1d counts=5/11 bonus=0 tier=Struggling
C reps=2 ef=1.3 interval=6 due=6d counts=6/12 bonus=0 tier=Learning from Struggling
C reps=3 ef=1.3 interval=8 due=8d counts=7/13 bonus=0 tier=Learning
C reps=4 ef=1.3 interval=10 due=10d counts=8/14 bonus=0 tier=Learning
C reps=5 ef=1.3 interval=13 due=13d counts=9/15 bonus=0 tier=Learning
C reps=6 ef=1.3 interval=17 due=17d counts=10/16 bonus=2 tier=Practicing from Learning
C reps=7 ef=1.3 interval=22 due=22d counts=11/17 bonus=2 tier=Practicing
C reps=8 ef=1.3 interval=29 due=29d counts=12/18 bonus=2 tier=Practicing
C reps=9 ef=1.3 interval=38 due=38d counts=13/19 bonus=4 tier=Mastered from Practicing
C reps=10 ef=1.3 interval=49 due=49d counts=14/20 bonus=4 tier=Mastered
W reps=0 ef=1.3 interval=0 due=0d counts=14/21 bonus=4 tier=
`
