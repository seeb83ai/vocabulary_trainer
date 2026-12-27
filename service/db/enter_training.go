package db

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"time"
)

// This file owns the step "a word enters training": first the progress row,
// then the components of the word, then its sub-words when the user has
// auto_subwords on. CreateWord uses the same helpers, because it saves the
// progress and the components in its own transaction.

// startProgress marks the word as introduced and due now, and returns its due
// date. A word that was introduced before keeps its attempts. It returns
// sql.ErrNoRows when the word is not a word of the user.
func startProgress(ctx context.Context, q querier, userID, wordID int64) (time.Time, error) {
	res, err := q.ExecContext(ctx,
		`UPDATE sm2_progress
		 SET total_attempts = CASE WHEN total_attempts = 0 THEN 1 ELSE total_attempts END,
		     first_seen_at   = COALESCE(first_seen_at, CURRENT_TIMESTAMP),
		     due_date = CURRENT_TIMESTAMP
		 WHERE word_id = ? AND word_id IN (SELECT id FROM words WHERE user_id = ?)`,
		wordID, userID)
	if err != nil {
		return time.Time{}, fmt.Errorf("acknowledge word: %w", err)
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return time.Time{}, sql.ErrNoRows
	}
	p, err := getSM2Progress(ctx, q, wordID)
	if err != nil {
		return time.Time{}, err
	}
	return p.DueDate, nil
}

// addWordParts adds the components and the sub-words of a word that entered
// training. The word is in training already, so errors are only logged.
func (s *Store) addWordParts(ctx context.Context, userID, wordID int64, dueDate time.Time) {
	zhText, err := s.GetZhTextByID(ctx, userID, wordID)
	if err != nil {
		log.Printf("enter training, word %d: %v", wordID, err)
		return
	}
	if err := s.InitComponentsForWord(ctx, userID, zhText, dueDate); err != nil {
		log.Printf("InitComponentsForWord %q: %v", zhText, err)
	}
	s.addSubwords(ctx, userID, wordID, zhText)
}

// addSubwords creates the sub-words of the word when the user has
// auto_subwords on. It opens its own transactions, so no transaction may be
// open (one connection).
func (s *Store) addSubwords(ctx context.Context, userID, wordID int64, zhText string) {
	st, _ := s.GetUserSettings(ctx, userID)
	if st != nil && !st.AutoSubwords {
		return
	}
	if err := s.CreateSubwordsForWord(ctx, userID, wordID, zhText); err != nil {
		log.Printf("CreateSubwordsForWord %q: %v", zhText, err)
	}
}

// EnterTraining starts the training of a word and adds its components and
// sub-words. It returns sql.ErrNoRows when the user has no such word.
func (s *Store) EnterTraining(ctx context.Context, userID, wordID int64) error {
	dueDate, err := startProgress(ctx, s.db, userID, wordID)
	if err != nil {
		return err
	}
	s.addWordParts(ctx, userID, wordID, dueDate)
	return nil
}

// EnterTrainingAsync is EnterTraining for a request that must answer fast: it
// saves the progress and adds the components and sub-words in the background.
// They are slow (the component coverage looks at the whole vocabulary), and
// only a later card needs them.
func (s *Store) EnterTrainingAsync(ctx context.Context, userID, wordID int64) error {
	dueDate, err := startProgress(ctx, s.db, userID, wordID)
	if err != nil {
		return err
	}
	s.componentInitWG.Add(1)
	go func() {
		defer s.componentInitWG.Done()
		// The context of the request ends with the response.
		s.addWordParts(context.Background(), userID, wordID, dueDate)
	}()
	return nil
}

// WaitForComponentInit blocks until the background work of EnterTrainingAsync
// is done. Tests use it.
func (s *Store) WaitForComponentInit() {
	s.componentInitWG.Wait()
}

// StartQuickReview starts a word that the learner says they know already
// (import with Quick review). It adds no components and no sub-words on
// purpose: such an import can have thousands of words.
func (s *Store) StartQuickReview(ctx context.Context, userID, wordID int64) error {
	return s.AcknowledgeWord(ctx, userID, wordID)
}

// AcknowledgeWord is only the progress step: the word is introduced and due
// now. Handlers use one of the functions above. A character that the learner
// knows as a component also needs only this step (see
// backfillWordsCollidingWithKnownComponents).
func (s *Store) AcknowledgeWord(ctx context.Context, userID, wordID int64) error {
	_, err := startProgress(ctx, s.db, userID, wordID)
	return err
}
