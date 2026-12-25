package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"vocabulary_trainer/models"
)

// dumpAnswerTables returns every row that an answer can change.
func dumpAnswerTables(t *testing.T, s *Store) []string {
	t.Helper()
	var out []string
	for _, table := range []string{"sm2_progress", "answer_stats_daily", "answer_stats_monthly", "daily_stats"} {
		rows, err := s.db.Query(`SELECT * FROM ` + table)
		if err != nil {
			t.Fatal(err)
		}
		cols, _ := rows.Columns()
		for rows.Next() {
			vals := make([]any, len(cols))
			for i := range vals {
				vals[i] = new(any)
			}
			if err := rows.Scan(vals...); err != nil {
				t.Fatal(err)
			}
			row := table
			for i, c := range cols {
				row += fmt.Sprintf(" %s=%v", c, *vals[i].(*any))
			}
			out = append(out, row)
		}
		rows.Close()
	}
	return out
}

// seedAnswerWord adds a due review word with a drill flag, 7 of 10 answers
// correct and one lapse.
func seedAnswerWord(t *testing.T, s *Store) int64 {
	t.Helper()
	id := seedWord(t, s, "记住", "jì zhù", []string{"remember"})
	if _, err := s.db.Exec(`UPDATE sm2_progress SET learning_new_word = 0, repetitions = 2, interval_days = 3,
		total_correct = 7, total_attempts = 10, known_correct_count = 4, lapses = 1, consecutive_lapses = 1, drill_flag = 1,
		first_seen_at = datetime('now', '-10 days'), last_attempt_at = datetime('now', '-1 day'),
		due_date = datetime('now', '-1 hour') WHERE word_id = ?`, id); err != nil {
		t.Fatal(err)
	}
	return id
}

func answerRecord(wordID int64, source AnswerSource, correct bool) AnswerRecord {
	return AnswerRecord{UserID: 2, WordID: wordID, Mode: models.ModeZhToTransl, Correct: correct, Source: source,
		Buckets: []string{"zh_only"}, LeechThreshold: 2, PinCycleMode: true}
}

// The source decides which writes happen.
func TestRecordAnswer_WritesBySource(t *testing.T) {
	// The writes of a wrong answer, seen from outside.
	type writes struct{ progress, lapses, timestamps, prevState, pin, buckets, dailyStats bool }
	all := writes{progress: true, lapses: true, timestamps: true, prevState: true, pin: true, buckets: true, dailyStats: true}
	drill := all
	drill.lapses, drill.buckets = false, false

	for source, want := range map[AnswerSource]writes{
		SourceQuiz:            all,
		SourceDrill:           drill,
		SourceMatch:           {progress: true},
		SourceMatchNoProgress: {timestamps: true},
	} {
		t.Run(string(source), func(t *testing.T) {
			s := openTestDB(t)
			ctx := context.Background()
			id := seedAnswerWord(t, s)
			out, err := s.RecordAnswer(ctx, answerRecord(id, source, false))
			if err != nil {
				t.Fatal(err)
			}
			var got writes
			if err := s.db.QueryRow(`SELECT total_attempts = 11, lapses = 2, last_wrong_at IS NOT NULL,
				prev_state IS NOT NULL, cycle_pin_mode IS NOT NULL,
				EXISTS (SELECT 1 FROM answer_stats_daily), EXISTS (SELECT 1 FROM daily_stats)
				FROM sm2_progress WHERE word_id = ?`, id).Scan(&got.progress, &got.lapses, &got.timestamps,
				&got.prevState, &got.pin, &got.buckets, &got.dailyStats); err != nil {
				t.Fatal(err)
			}
			if got != want {
				t.Errorf("writes of a wrong answer:\n got %+v\nwant %+v", got, want)
			}
			if leech := out.LeechLapses == 2; leech != want.lapses {
				t.Errorf("LeechLapses = %d, lapses counted = %v", out.LeechLapses, want.lapses)
			}
			if want.progress && (out.Prev.TotalAttempts != 10 || out.Updated.TotalAttempts != 11) {
				t.Errorf("outcome attempts = %d -> %d, want 10 -> 11", out.Prev.TotalAttempts, out.Updated.TotalAttempts)
			}
		})
	}
}

func TestRecordAnswer_UnknownSource(t *testing.T) {
	s := openTestDB(t)
	id := seedAnswerWord(t, s)
	before := dumpAnswerTables(t, s)
	if _, err := s.RecordAnswer(context.Background(), answerRecord(id, "", true)); err == nil {
		t.Error("want an error for an answer without a source")
	}
	if got := dumpAnswerTables(t, s); !reflect.DeepEqual(got, before) {
		t.Error("an answer without a source was saved")
	}
}

func TestRecordAnswer_NoProgress(t *testing.T) {
	s := openTestDB(t)
	if _, err := s.RecordAnswer(context.Background(), answerRecord(99999, SourceQuiz, true)); !errors.Is(err, sql.ErrNoRows) {
		t.Errorf("RecordAnswer: err = %v, want sql.ErrNoRows", err)
	}
	id := seedAnswerWord(t, s)
	if _, err := s.AcceptAnswer(context.Background(), answerRecord(id, SourceQuiz, true)); !errors.Is(err, sql.ErrNoRows) {
		t.Errorf("AcceptAnswer without a pending answer: err = %v, want sql.ErrNoRows", err)
	}
}

func TestRecordAnswer_Graduates(t *testing.T) {
	s := openTestDB(t)
	id := seedWord(t, s, "你好", "nǐ hǎo", []string{"hello"})
	for i := 1; i <= 3; i++ {
		out, err := s.RecordAnswer(context.Background(), answerRecord(id, SourceQuiz, true))
		if err != nil {
			t.Fatal(err)
		}
		if out.Graduated != (i == 3) || out.SessionStreak != i {
			t.Errorf("answer %d: graduated = %v, session streak = %d", i, out.Graduated, out.SessionStreak)
		}
	}
}

// Each write in turn fails. Then nothing is saved, and the same answer works
// as soon as the write works again.
func TestRecordAnswer_AllOrNothing(t *testing.T) {
	cases := []struct {
		name       string
		wrongFirst bool // a wrong quiz answer comes first
		accept     bool
		rec        AnswerRecord
		targets    []string
	}{
		{name: "quiz correct", rec: answerRecord(0, SourceQuiz, true), targets: []string{
			"UPDATE OF total_attempts ON sm2_progress", "UPDATE OF last_attempt_at ON sm2_progress",
			"UPDATE OF prev_state ON sm2_progress", "UPDATE OF cycle_pin_mode ON sm2_progress", "UPDATE OF drill_flag ON sm2_progress",
			"INSERT ON answer_stats_daily", "INSERT ON answer_stats_monthly", "INSERT ON daily_stats"}},
		{name: "quiz wrong", rec: answerRecord(0, SourceQuiz, false), targets: []string{
			"UPDATE OF prev_state ON sm2_progress", "UPDATE OF cycle_pin_mode ON sm2_progress", "INSERT ON daily_stats"}},
		{name: "drill wrong", rec: answerRecord(0, SourceDrill, false), targets: []string{"INSERT ON daily_stats"}},
		{name: "match", wrongFirst: true, rec: answerRecord(0, SourceMatch, true), targets: []string{
			"UPDATE OF total_attempts ON sm2_progress", "UPDATE OF prev_state ON sm2_progress"}},
		{name: "match without progress", rec: answerRecord(0, SourceMatchNoProgress, true), targets: []string{
			"UPDATE OF last_attempt_at ON sm2_progress"}},
		{name: "accept", wrongFirst: true, accept: true, rec: answerRecord(0, SourceQuiz, true), targets: []string{
			"UPDATE OF total_attempts ON sm2_progress", "UPDATE OF last_attempt_at ON sm2_progress",
			"UPDATE OF prev_state ON sm2_progress", "UPDATE OF cycle_pin_mode ON sm2_progress", "UPDATE OF drill_flag ON sm2_progress",
			"UPDATE ON answer_stats_daily", "UPDATE ON answer_stats_monthly", "UPDATE ON daily_stats"}},
	}
	for _, tc := range cases {
		for _, target := range tc.targets {
			t.Run(tc.name+"/"+strings.TrimSuffix(target, " ON sm2_progress"), func(t *testing.T) {
				s := openTestDB(t)
				ctx := context.Background()
				id := seedAnswerWord(t, s)
				if tc.wrongFirst {
					if _, err := s.RecordAnswer(ctx, answerRecord(id, SourceQuiz, false)); err != nil {
						t.Fatal(err)
					}
				}
				save := s.RecordAnswer
				if tc.accept {
					save = s.AcceptAnswer
				}
				rec := tc.rec
				rec.WordID = id
				before := dumpAnswerTables(t, s)

				if _, err := s.db.Exec(`CREATE TRIGGER fail_write BEFORE ` + target + ` BEGIN SELECT RAISE(ABORT, 'write failed'); END`); err != nil {
					t.Fatal(err)
				}
				if _, err := save(ctx, rec); err == nil {
					t.Error("want an error when a write fails")
				}
				if got := dumpAnswerTables(t, s); !reflect.DeepEqual(got, before) {
					t.Errorf("saved in part:\n got %v\nwant %v", got, before)
				}

				if _, err := s.db.Exec(`DROP TRIGGER fail_write`); err != nil {
					t.Fatal(err)
				}
				if _, err := save(ctx, rec); err != nil {
					t.Fatalf("retry: %v", err)
				}
				if got := dumpAnswerTables(t, s); reflect.DeepEqual(got, before) {
					t.Error("the retry was not saved")
				}
			})
		}
	}
}
