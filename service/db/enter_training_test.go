package db

import (
	"context"
	"database/sql"
	"errors"
	"testing"
)

func TestEnterTraining_StartedWordKeepsAttemptsAndDatesComponents(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	seedHanziDecomp(t, s, "妈", "⿰女马")
	seedHanziDef(t, s, "女", "woman")
	id := seedWord(t, s, "妈妈", "māma", []string{"mom"})
	if _, err := s.db.Exec(`UPDATE sm2_progress SET total_attempts = 7, first_seen_at = '2020-01-01 00:00:00',
		due_date = '2099-01-01 00:00:00' WHERE word_id = ?`, id); err != nil {
		t.Fatal(err)
	}

	if err := s.EnterTraining(ctx, 2, id); err != nil {
		t.Fatalf("EnterTraining: %v", err)
	}

	var attempts int
	var firstSeen, wordDue, componentDue string
	if err := s.db.QueryRow(`SELECT p.total_attempts, p.first_seen_at, p.due_date, cp.due_date
		FROM sm2_progress p JOIN component_progress cp ON cp.user_id = 2 AND cp.character = '女'
		WHERE p.word_id = ?`, id).Scan(&attempts, &firstSeen, &wordDue, &componentDue); err != nil {
		t.Fatalf("read progress: %v", err)
	}
	if attempts != 7 || parseDateTime(firstSeen).Year() != 2020 {
		t.Errorf("want 7 attempts since 2020, got %d since %s", attempts, firstSeen)
	}
	if parseDateTime(wordDue).Year() == 2099 {
		t.Error("the word must be due now")
	}
	if !parseDateTime(componentDue).Equal(parseDateTime(wordDue)) {
		t.Errorf("component due %s, want the due date of the word %s", componentDue, wordDue)
	}
}

func TestEnterTraining_OtherUsersWord(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	seedHanziDecomp(t, s, "妈", "⿰女马")
	seedHanziDef(t, s, "女", "woman")
	id := seedWord(t, s, "妈妈", "māma", []string{"mom"})

	for name, enter := range map[string]func(context.Context, int64, int64) error{
		"EnterTraining":      s.EnterTraining,
		"EnterTrainingAsync": s.EnterTrainingAsync,
		"StartQuickReview":   s.StartQuickReview,
	} {
		if err := enter(ctx, 3, id); !errors.Is(err, sql.ErrNoRows) {
			t.Errorf("%s: want sql.ErrNoRows, got %v", name, err)
		}
	}
	s.WaitForComponentInit()

	var started, components int
	if err := s.db.QueryRow(`SELECT (SELECT COUNT(*) FROM sm2_progress WHERE first_seen_at IS NOT NULL),
		(SELECT COUNT(*) FROM component_progress)`).Scan(&started, &components); err != nil {
		t.Fatal(err)
	}
	if started != 0 || components != 0 {
		t.Errorf("want no started word and no component, got %d and %d", started, components)
	}
}
