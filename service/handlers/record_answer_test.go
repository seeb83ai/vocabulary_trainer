package handlers_test

import (
	"context"
	"errors"
	"net/http"
	"reflect"
	"testing"

	"vocabulary_trainer/db"
	"vocabulary_trainer/handlers"
	"vocabulary_trainer/models"

	"github.com/go-chi/chi/v5"
)

// savedAnswer holds everything that an answer can change (issue #705).
type savedAnswer struct {
	Correct, Attempts, Known int
	Lapses, LapseRun         int
	AttemptedToday           bool // last_attempt_at is stamped
	WrongStamped             bool // last_wrong_at is stamped
	Pending                  bool // prev_state is set: "Accept as correct" is possible
	Pin                      string
	DrillFlag                bool
	Buckets                  map[string]db.AnswerBucketCount
	DayAttempts, DayMistakes int
	DayStreak                int
}

func readSavedAnswer(t *testing.T, s *db.Store, wordID int64) savedAnswer {
	t.Helper()
	ctx := context.Background()
	fatal := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	p, err := s.GetSM2Progress(ctx, wordID)
	fatal(err)
	prev, err := s.GetSM2PrevState(ctx, wordID)
	fatal(err)
	pin, err := s.GetCyclePinMode(ctx, wordID)
	fatal(err)
	attemptAt, wrongAt, err := s.GetAnswerTimestampsForTest(ctx, wordID)
	fatal(err)
	flags, err := s.CountDrillFlags(ctx, 2)
	fatal(err)
	days, err := s.GetDailyStatsHistory(ctx, 2)
	fatal(err)
	got := savedAnswer{
		Correct: p.TotalCorrect, Attempts: p.TotalAttempts, Known: p.KnownCorrectCount,
		Lapses: p.Lapses, LapseRun: p.ConsecutiveLapses,
		AttemptedToday: attemptAt.String != reviewWordAttemptAt, WrongStamped: wrongAt.Valid,
		Pending: prev != nil, Pin: pin, DrillFlag: flags > 0,
		Buckets: todayBuckets(t, s, wordID),
	}
	if len(days) > 0 {
		day := days[len(days)-1]
		got.DayAttempts, got.DayMistakes, got.DayStreak = day.Attempts, day.Mistakes, day.CorrectStreak
	}
	return got
}

const reviewWordAttemptAt = "2026-01-02 03:04:05"

// TestAnswerWrites pins which writes each entry point makes: the main quiz,
// the difficult-words drill, "Accept as correct" and the match game. The word
// starts as a due review word with 7 of 10 answers correct, 4 known answers,
// one lapse and a drill flag.
func TestAnswerWrites(t *testing.T) {
	type step struct {
		path string
		body map[string]any
	}
	answer := func(text string, drill bool) step {
		return step{"/api/quiz/answer", map[string]any{"mode": models.ModeZhToTransl, "answer": text,
			"drill": drill, "pinyin_seen": false, "audio_played": false}}
	}
	accept := func(drill bool) step {
		return step{"/api/quiz/accept-correct", map[string]any{"mode": models.ModeZhToTransl,
			"drill": drill, "pinyin_seen": false, "audio_played": false}}
	}
	match := func(correct bool) step {
		return step{"/api/quiz/match-answer", map[string]any{"correct": correct}}
	}
	quizOK, quizWrong := answer("remember", false), answer("xyz", false)
	drillOK, drillWrong := answer("remember", true), answer("xyz", true)
	bucket := func(attempts, errors int) map[string]db.AnswerBucketCount {
		return map[string]db.AnswerBucketCount{"zh_only": {Attempts: attempts, Errors: errors}}
	}
	none := map[string]db.AnswerBucketCount{}
	const pin = models.ModeZhToTransl

	cases := []struct {
		name     string
		matchSM2 string // match_game_sm2_update
		steps    []step
		want     savedAnswer
	}{
		{"quiz correct", "always", []step{quizOK}, savedAnswer{
			Correct: 8, Attempts: 11, Known: 5, Lapses: 1, LapseRun: 0, AttemptedToday: true,
			Buckets: bucket(1, 0), DayAttempts: 1, DayStreak: 1}},
		{"quiz wrong", "always", []step{quizWrong}, savedAnswer{
			Correct: 7, Attempts: 11, Known: 4, Lapses: 2, LapseRun: 2, AttemptedToday: true, WrongStamped: true,
			Pending: true, Pin: pin, DrillFlag: true,
			Buckets: bucket(1, 1), DayAttempts: 1, DayMistakes: 1}},
		{"quiz wrong, then correct", "always", []step{quizWrong, quizOK}, savedAnswer{
			Correct: 8, Attempts: 12, Known: 4, Lapses: 2, LapseRun: 2, AttemptedToday: true, WrongStamped: true,
			Buckets: bucket(2, 1), DayAttempts: 2, DayMistakes: 1, DayStreak: 1}},

		// The drill does not count as a review: no lapses and no buckets.
		{"drill correct", "always", []step{drillOK}, savedAnswer{
			Correct: 8, Attempts: 11, Known: 5, Lapses: 1, LapseRun: 1, AttemptedToday: true,
			Buckets: none, DayAttempts: 1, DayStreak: 1}},
		{"drill wrong", "always", []step{drillWrong}, savedAnswer{
			Correct: 7, Attempts: 11, Known: 4, Lapses: 1, LapseRun: 1, AttemptedToday: true, WrongStamped: true,
			Pending: true, Pin: pin, DrillFlag: true,
			Buckets: none, DayAttempts: 1, DayMistakes: 1}},

		{"quiz wrong, then accept", "always", []step{quizWrong, accept(false)}, savedAnswer{
			Correct: 8, Attempts: 11, Known: 4, Lapses: 1, LapseRun: 0, AttemptedToday: true, WrongStamped: true,
			Buckets: bucket(1, 0), DayAttempts: 1, DayStreak: 1}},
		{"drill wrong, then accept", "always", []step{drillWrong, accept(true)}, savedAnswer{
			Correct: 8, Attempts: 11, Known: 4, Lapses: 1, LapseRun: 1, AttemptedToday: true, WrongStamped: true,
			Buckets: none, DayAttempts: 1, DayStreak: 1}},
		// The accepted drill answer keeps the error of the quiz answer.
		{"quiz wrong, drill wrong, then accept", "always", []step{quizWrong, drillWrong, accept(true)}, savedAnswer{
			Correct: 8, Attempts: 12, Known: 4, Lapses: 2, LapseRun: 2, AttemptedToday: true, WrongStamped: true,
			Buckets: bucket(1, 1), DayAttempts: 2, DayMistakes: 1, DayStreak: 1}},

		// The match game changes the progress only, without timestamps (issue #449).
		{"match correct", "always", []step{match(true)}, savedAnswer{
			Correct: 8, Attempts: 11, Known: 4, Lapses: 1, LapseRun: 1, DrillFlag: true, Buckets: none}},
		{"match wrong", "always", []step{match(false)}, savedAnswer{
			Correct: 7, Attempts: 11, Known: 4, Lapses: 1, LapseRun: 1, DrillFlag: true, Buckets: none}},
		// With match_game_sm2_update off it writes the timestamps only (issue #472).
		{"match correct without progress", "never", []step{match(true)}, savedAnswer{
			Correct: 7, Attempts: 10, Known: 4, Lapses: 1, LapseRun: 1, AttemptedToday: true, DrillFlag: true, Buckets: none}},
		{"match wrong without progress", "never", []step{match(false)}, savedAnswer{
			Correct: 7, Attempts: 10, Known: 4, Lapses: 1, LapseRun: 1, AttemptedToday: true, WrongStamped: true,
			DrillFlag: true, Buckets: none}},

		// New progress ends the chance to accept the wrong answer. The accept
		// would go back to the state before it and lose the match answer.
		{"quiz wrong, then match", "always", []step{quizWrong, match(true)}, savedAnswer{
			Correct: 8, Attempts: 12, Known: 4, Lapses: 2, LapseRun: 2, AttemptedToday: true, WrongStamped: true,
			Pin: pin, DrillFlag: true,
			Buckets: bucket(1, 1), DayAttempts: 1, DayMistakes: 1}},
		{"quiz wrong, then match without progress", "never", []step{quizWrong, match(true)}, savedAnswer{
			Correct: 7, Attempts: 11, Known: 4, Lapses: 2, LapseRun: 2, AttemptedToday: true, WrongStamped: true,
			Pending: true, Pin: pin, DrillFlag: true,
			Buckets: bucket(1, 1), DayAttempts: 1, DayMistakes: 1}},
		// The match game does not end the encounter: the correct answer after
		// it is not a first try.
		{"quiz wrong, match, then correct", "always", []step{quizWrong, match(true), quizOK}, savedAnswer{
			Correct: 9, Attempts: 13, Known: 4, Lapses: 2, LapseRun: 2, AttemptedToday: true, WrongStamped: true,
			Buckets: bucket(2, 1), DayAttempts: 2, DayMistakes: 1, DayStreak: 1}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := openTestDB(t)
			r := newRouter(s)
			id := seedReviewWord(t, s, "记住", "remember", 1)
			if _, err := s.ExecForTest(`UPDATE sm2_progress SET total_correct = 7, total_attempts = 10,
				known_correct_count = 4, last_attempt_at = ?, drill_flag = 1 WHERE word_id = ?`, reviewWordAttemptAt, id); err != nil {
				t.Fatal(err)
			}
			settings := baseSettingsPatch()
			settings["cycle_advance_on_known_only"] = true
			settings["match_game_sm2_update"] = tc.matchSM2
			if rec := do(t, r, "PATCH", "/api/settings", settings); rec.Code != http.StatusOK {
				t.Fatalf("settings: %d %s", rec.Code, rec.Body)
			}

			for i, st := range tc.steps {
				st.body["word_id"], st.body["zh_word_id"] = id, id
				if rec := do(t, r, "POST", st.path, st.body); rec.Code != http.StatusOK {
					t.Fatalf("step %d %s: %d %s", i+1, st.path, rec.Code, rec.Body)
				}
			}

			if got := readSavedAnswer(t, s, id); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("saved:\n got %+v\nwant %+v", got, tc.want)
			}
		})
	}
}

// failWrite makes every UPDATE of the given sm2_progress columns, or every
// write to the given table, fail until allowWrite.
func failWrite(t *testing.T, s *db.Store, event string) {
	t.Helper()
	if _, err := s.ExecForTest(`CREATE TRIGGER fail_write BEFORE ` + event +
		` BEGIN SELECT RAISE(ABORT, 'write failed'); END`); err != nil {
		t.Fatal(err)
	}
}

func allowWrite(t *testing.T, s *db.Store) {
	t.Helper()
	if _, err := s.ExecForTest(`DROP TRIGGER fail_write`); err != nil {
		t.Fatal(err)
	}
}

// Wrong answer (1st attempt), match game (2nd), accept: the accept used to go
// back to the state before the wrong answer, so one attempt was lost.
func TestAcceptCorrect_AfterMatchAnswerKeepsAttempts(t *testing.T) {
	s := openTestDB(t)
	r := newRouter(s)
	id := seedReviewWord(t, s, "记住", "remember", 0)
	do(t, r, "POST", "/api/quiz/answer", map[string]any{"word_id": id, "mode": "zh_to_transl", "answer": "remembr"})
	do(t, r, "POST", "/api/quiz/match-answer", map[string]any{"zh_word_id": id, "correct": true})

	rec := do(t, r, "POST", "/api/quiz/accept-correct", map[string]any{"word_id": id, "mode": "zh_to_transl"})
	if rec.Code != http.StatusNotFound {
		t.Errorf("accept after a match answer: status = %d, want 404 (body: %s)", rec.Code, rec.Body)
	}
	p, err := s.GetSM2Progress(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	if p.TotalAttempts != 2 || p.TotalCorrect != 1 {
		t.Errorf("counters = %d/%d, want 1/2", p.TotalCorrect, p.TotalAttempts)
	}
}

// An answer is saved completely or not at all (issue #705). A failed write
// gives a 500, and the learner can send the same answer again.
func TestAnswer_FailedWriteSavesNothing(t *testing.T) {
	quiz := func(text string) map[string]any {
		return map[string]any{"mode": models.ModeZhToTransl, "answer": text, "pinyin_seen": false, "audio_played": false}
	}
	cases := []struct {
		name, matchSM2 string
		before         map[string]any // a quiz answer that comes first
		path           string
		body           map[string]any
		fail           string
	}{
		{"wrong answer, prev_state", "always", nil, "/api/quiz/answer", quiz("xyz"), "UPDATE OF prev_state ON sm2_progress"},
		{"correct answer, daily stats", "always", nil, "/api/quiz/answer", quiz("remember"), "INSERT ON daily_stats"},
		{"accept, answer buckets", "always", quiz("xyz"), "/api/quiz/accept-correct", quiz(""), "UPDATE ON answer_stats_monthly"},
		{"accept, daily stats", "always", quiz("xyz"), "/api/quiz/accept-correct", quiz(""), "UPDATE ON daily_stats"},
		{"match, prev_state", "always", quiz("xyz"), "/api/quiz/match-answer", map[string]any{"correct": true}, "UPDATE OF prev_state ON sm2_progress"},
		{"match, timestamps", "never", nil, "/api/quiz/match-answer", map[string]any{"correct": false}, "UPDATE OF last_attempt_at ON sm2_progress"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := openTestDB(t)
			r := newRouter(s)
			setMatchGameSM2Update(t, r, tc.matchSM2)
			id := seedReviewWord(t, s, "记住", "remember", 1)
			if tc.before != nil {
				tc.before["word_id"] = id
				do(t, r, "POST", "/api/quiz/answer", tc.before)
			}
			before := readSavedAnswer(t, s, id)

			failWrite(t, s, tc.fail)
			tc.body["word_id"], tc.body["zh_word_id"] = id, id
			if rec := do(t, r, "POST", tc.path, tc.body); rec.Code != http.StatusInternalServerError {
				t.Errorf("status = %d, want 500 (body: %s)", rec.Code, rec.Body)
			}
			if got := readSavedAnswer(t, s, id); !reflect.DeepEqual(got, before) {
				t.Errorf("a failed answer was saved in part:\n got %+v\nwant %+v", got, before)
			}

			allowWrite(t, s)
			if rec := do(t, r, "POST", tc.path, tc.body); rec.Code != http.StatusOK {
				t.Errorf("retry: status = %d, want 200 (body: %s)", rec.Code, rec.Body)
			}
			if got := readSavedAnswer(t, s, id); reflect.DeepEqual(got, before) {
				t.Errorf("the retry was not saved: %+v", got)
			}
		})
	}
}

// brokenTranslations is a store that cannot read translations.
type brokenTranslations struct{ *db.Store }

func (brokenTranslations) GetTranslationsForWord(context.Context, int64, string) ([]models.Word, error) {
	return nil, errors.New("read failed")
}

// A 500 always means that the answer is not saved, also when the error is not
// in the save itself. Else a second try counts the answer twice.
func TestAnswer_FailedReadSavesNothing(t *testing.T) {
	s := openTestDB(t)
	h := &handlers.QuizHandler{Store: brokenTranslations{s}}
	r := chi.NewRouter()
	r.Use(handlers.WithUserID(2))
	r.Post("/api/quiz/answer", h.Answer)
	r.Post("/api/quiz/accept-correct", h.AcceptCorrect)
	id := seedReviewWord(t, s, "记住", "remember", 1)
	body := map[string]any{"word_id": id, "mode": models.ModeTranslToZh, "answer": "水"}

	for _, path := range []string{"/api/quiz/answer", "/api/quiz/accept-correct"} {
		before := readSavedAnswer(t, s, id)
		if rec := do(t, r, "POST", path, body); rec.Code != http.StatusInternalServerError {
			t.Errorf("%s: status = %d, want 500", path, rec.Code)
		}
		if got := readSavedAnswer(t, s, id); !reflect.DeepEqual(got, before) {
			t.Errorf("%s: saved an answer that failed:\n got %+v\nwant %+v", path, got, before)
		}
		// A saved wrong answer, for the accept.
		do(t, newRouter(s), "POST", "/api/quiz/answer", body)
	}
}
