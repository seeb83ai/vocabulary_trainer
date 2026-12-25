package db

import (
	"context"
	"database/sql"
	"fmt"
	"time"
	"vocabulary_trainer/models"
	"vocabulary_trainer/sm2"
)

// AnswerSource is the place where the user answered a word. It decides which
// writes RecordAnswer makes, see answerWritesBySource.
type AnswerSource string

const (
	SourceQuiz            AnswerSource = "quiz"
	SourceDrill           AnswerSource = "drill"             // difficult-words drill
	SourceMatch           AnswerSource = "match"             // match game
	SourceMatchNoProgress AnswerSource = "match_no_progress" // match game, match_game_sm2_update excludes the answer
)

// answerWrites lists the writes of one answer.
type answerWrites struct {
	progress   bool // SM-2 progress. Without encounter it also clears prev_state.
	firstTry   bool // known_correct_count
	lapses     bool // lapse counters and leech warning
	timestamps bool // last_attempt_at, last_wrong_at, first_seen_at
	encounter  bool // prev_state, cycle pin and drill flag: set after a wrong answer, cleared after a correct one
	buckets    bool // answer buckets
	dailyStats bool
}

var answerWritesBySource = map[AnswerSource]answerWrites{
	SourceQuiz: {progress: true, firstTry: true, lapses: true, timestamps: true, encounter: true, buckets: true, dailyStats: true},
	// The drill repeats words that are not due, so its answers are not reviews.
	SourceDrill: {progress: true, firstTry: true, timestamps: true, encounter: true, dailyStats: true},
	// No timestamps: they drive the repeat rules of the "newest" and "last
	// mistakes" games and must only show real training answers. Else a word
	// answered in a game appears again in the next round (issue #449).
	SourceMatch:           {progress: true},
	SourceMatchNoProgress: {timestamps: true},
}

// AnswerRecord is one checked answer to a word. Load the user settings before
// the call: RecordAnswer holds the only database connection.
type AnswerRecord struct {
	UserID, WordID int64
	Mode           string // quiz mode of the card
	Correct        bool   // ignored by AcceptAnswer
	Source         AnswerSource
	Buckets        []string // answer and help buckets of the card
	LeechThreshold int      // consecutive lapses per leech warning, 0 = off
	PinCycleMode   bool     // repeat Mode after a wrong answer (cycle_advance_on_known_only / _on_success_only)
}

// AnswerOutcome is the result of a saved answer.
type AnswerOutcome struct {
	Prev, Updated models.SM2Progress // progress before and after the answer
	Graduated     bool               // the word left the learning phase
	LeechLapses   int                // consecutive lapses if this answer reached the leech threshold, else 0
	SessionStreak int                // consecutive correct answers today
}

// RecordAnswer saves an answer completely or not at all. It returns
// sql.ErrNoRows if the word has no progress.
func (s *Store) RecordAnswer(ctx context.Context, a AnswerRecord) (AnswerOutcome, error) {
	var out AnswerOutcome
	writes, ok := answerWritesBySource[a.Source]
	if !ok {
		return out, fmt.Errorf("record answer: unknown source %q", a.Source)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return out, fmt.Errorf("record answer: %w", err)
	}
	defer tx.Rollback()

	if writes.progress {
		if err := recordProgress(ctx, tx, a, writes, &out); err != nil {
			return out, err
		}
	}
	if writes.timestamps {
		if err := recordAnswerTimestamps(ctx, tx, a.WordID, a.Correct); err != nil {
			return out, err
		}
	}
	switch {
	case writes.encounter && a.Correct:
		err = endEncounter(ctx, tx, a.WordID)
	case writes.encounter:
		err = saveSM2PrevState(ctx, tx, a.WordID, out.Prev)
		// Under advance-only-if-known/success a wrong answer does not move the
		// cycle position. Pin the mode just shown, else a tier change from this
		// answer selects a different mode next time (issue #400).
		if err == nil && a.PinCycleMode {
			err = saveCyclePinMode(ctx, tx, a.WordID, a.Mode)
		}
	case writes.progress:
		// An accept of an older wrong answer would overwrite the new progress.
		err = clearSM2PrevState(ctx, tx, a.WordID)
	}
	if err != nil {
		return out, fmt.Errorf("record answer: %w", err)
	}
	if writes.buckets && len(a.Buckets) > 0 {
		if err := recordAnswerBuckets(ctx, tx, a.UserID, a.WordID, a.Buckets, a.Correct); err != nil {
			return out, err
		}
	}
	// Last, because it counts the words per tier.
	if writes.dailyStats {
		if out.SessionStreak, err = recordDailyStat(ctx, tx, a.UserID, a.Correct); err != nil {
			return out, err
		}
	}
	if err := tx.Commit(); err != nil {
		return out, fmt.Errorf("record answer: %w", err)
	}
	return out, nil
}

// recordProgress applies the answer to the SM-2 progress and fills out.
func recordProgress(ctx context.Context, q querier, a AnswerRecord, writes answerWrites, out *AnswerOutcome) error {
	progress, err := getSM2Progress(ctx, q, a.WordID)
	if err != nil {
		return err
	}
	if progress == nil {
		return sql.ErrNoRows
	}
	updated := sm2.ProcessAnswer(*progress, a.Correct)

	if writes.firstTry && a.Correct {
		// Without a wrong answer in this encounter, the word is known. A match
		// answer clears prev_state, but the pin stays until the encounter ends.
		var open bool
		if err := q.QueryRowContext(ctx,
			`SELECT COALESCE(prev_state, '') <> '' OR COALESCE(cycle_pin_mode, '') <> '' FROM sm2_progress WHERE word_id = ?`, a.WordID).Scan(&open); err != nil {
			return fmt.Errorf("record answer: read encounter: %w", err)
		}
		if !open {
			updated.KnownCorrectCount++
		}
	}
	if writes.lapses {
		// This checks the state before the answer (due, New bucket, last
		// attempt), not the state from ProcessAnswer.
		if reviewed, counted := sm2.RecordReview(*progress, a.Correct, time.Now()); counted {
			updated.Lapses, updated.ConsecutiveLapses = reviewed.Lapses, reviewed.ConsecutiveLapses
			if !a.Correct && a.LeechThreshold > 0 && updated.ConsecutiveLapses%a.LeechThreshold == 0 {
				out.LeechLapses = updated.ConsecutiveLapses
			}
		}
	}
	if err := updateSM2Progress(ctx, q, updated); err != nil {
		return err
	}
	out.Prev, out.Updated = *progress, updated
	out.Graduated = progress.LearningNewWord && !updated.LearningNewWord
	return nil
}

// AcceptAnswer turns the last wrong answer into a correct one ("Accept as
// correct"), completely or not at all. It starts from the progress before that
// answer and removes its mistake from the statistics. Send the same source and
// buckets as with the answer. It returns sql.ErrNoRows if the word has no
// wrong answer to accept.
func (s *Store) AcceptAnswer(ctx context.Context, a AnswerRecord) (AnswerOutcome, error) {
	var out AnswerOutcome
	writes, ok := answerWritesBySource[a.Source]
	if !ok {
		return out, fmt.Errorf("accept answer: unknown source %q", a.Source)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return out, fmt.Errorf("accept answer: %w", err)
	}
	defer tx.Rollback()

	prev, err := getSM2PrevState(ctx, tx, a.WordID)
	if err != nil {
		return out, err
	}
	cur, err := getSM2Progress(ctx, tx, a.WordID)
	if err != nil {
		return out, err
	}
	if prev == nil || cur == nil {
		return out, sql.ErrNoRows
	}

	updated := sm2.ProcessAnswer(*prev, true)
	// prev holds the lapse counters from before the wrong answer. If that
	// answer counted a lapse, the accepted answer replaces it as a correct
	// review, which also ends the run of consecutive lapses.
	if cur.Lapses > prev.Lapses {
		updated.ConsecutiveLapses = 0
	}
	if err := updateSM2Progress(ctx, tx, updated); err != nil {
		return out, err
	}
	if err := recordAnswerTimestamps(ctx, tx, a.WordID, true); err != nil {
		return out, err
	}
	if err := endEncounter(ctx, tx, a.WordID); err != nil {
		return out, fmt.Errorf("accept answer: %w", err)
	}
	if writes.buckets && len(a.Buckets) > 0 {
		if err := acceptAnswerBuckets(ctx, tx, a.UserID, a.WordID, a.Buckets); err != nil {
			return out, err
		}
	}
	streak, err := acceptDailyStat(ctx, tx, a.UserID)
	if err != nil {
		return out, err
	}
	if err := tx.Commit(); err != nil {
		return out, fmt.Errorf("accept answer: %w", err)
	}
	return AnswerOutcome{
		Prev: *prev, Updated: updated,
		Graduated:     prev.LearningNewWord && !updated.LearningNewWord,
		SessionStreak: streak,
	}, nil
}

// endEncounter clears what a wrong answer left on the word, after a correct or
// accepted answer: the state to go back to, the pinned cycle mode and the
// drill flag.
func endEncounter(ctx context.Context, q querier, wordID int64) error {
	if err := clearSM2PrevState(ctx, q, wordID); err != nil {
		return err
	}
	if err := clearCyclePinMode(ctx, q, wordID); err != nil {
		return err
	}
	return clearDrillFlag(ctx, q, wordID)
}
