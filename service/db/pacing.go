package db

import (
	"context"
	"fmt"
)

// NewWordPacing says if the learner may get a new word now, and how many new
// words are left today.
type NewWordPacing struct {
	PerDay    int // the daily limit from the user settings
	Cap       int // the limit for today, larger than PerDay after a cap reset
	NewToday  int // new words introduced today (UTC date)
	Remaining int // Cap - NewToday, never below 0
	// Block is the reason why no new word may come now: "" (none) or "cap".
	Block string
	// Value is the count that blocks, Limit is the most that is allowed.
	Value, Limit int
}

// capReset says that a user reset the daily new-word cap on date (UTC). base
// is the number of new words introduced that day before the reset.
type capReset struct {
	date string
	base int
}

// newWordsToday returns the current UTC date and the number of zh words that
// the user started on it. One statement reads both, so they always match.
func (s *Store) newWordsToday(ctx context.Context, userID int64) (date string, n int, err error) {
	if err := s.db.QueryRowContext(ctx,
		`SELECT date('now'), COUNT(*) FROM sm2_progress p
		 JOIN words w ON w.id = p.word_id
		 WHERE w.language = 'zh' AND w.user_id = ? AND date(p.first_seen_at) = date('now')`,
		userID).Scan(&date, &n); err != nil {
		return "", 0, fmt.Errorf("count new today: %w", err)
	}
	return date, n, nil
}

// ResetNewWordCap gives the user the full daily number of new words again for
// the rest of the UTC day. The reset is in memory only (ADR-0004).
func (s *Store) ResetNewWordCap(ctx context.Context, userID int64) error {
	date, newToday, err := s.newWordsToday(ctx, userID)
	if err != nil {
		return err
	}
	s.capResetsMu.Lock()
	defer s.capResetsMu.Unlock()
	if s.capResets == nil {
		s.capResets = make(map[int64]capReset)
	}
	for id, r := range s.capResets {
		if r.date != date {
			delete(s.capResets, id)
		}
	}
	s.capResets[userID] = capReset{date: date, base: newToday}
	return nil
}

// NewWordPacing decides if the user may get a new word now.
func (s *Store) NewWordPacing(ctx context.Context, userID int64, tags []string) (NewWordPacing, error) {
	st, err := s.GetUserSettings(ctx, userID)
	if err != nil {
		return NewWordPacing{}, err
	}
	date, newToday, err := s.newWordsToday(ctx, userID)
	if err != nil {
		return NewWordPacing{}, err
	}
	p := NewWordPacing{PerDay: st.MaxNewWordsPerDay, Cap: st.MaxNewWordsPerDay, NewToday: newToday}
	s.capResetsMu.Lock()
	if r, ok := s.capResets[userID]; ok && r.date == date {
		p.Cap += r.base
	}
	s.capResetsMu.Unlock()
	p.Remaining = max(p.Cap-p.NewToday, 0)

	if p.Remaining == 0 {
		p.Block, p.Value, p.Limit = "cap", p.NewToday, p.Cap
	}
	return p, nil
}
