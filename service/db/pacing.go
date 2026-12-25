package db

import (
	"context"
	"fmt"
	"math"
)

// NewWordPacing says if the learner may get a new word now, and how many new
// words are left today.
type NewWordPacing struct {
	PerDay    int // the daily limit from the user settings
	Cap       int // the limit for today, larger than PerDay after a cap reset
	NewToday  int // new words introduced today (UTC date)
	Remaining int // Cap - NewToday, never below 0
	// Block is the reason why no new word may come now, "" when one may come.
	Block string
	// Value and Limit are the numbers of the reason, for example 12 Struggling
	// words with a limit of 10. For BlockAccuracy, Limit is the minimum in percent.
	Value, Limit int
}

// Reasons for NewWordPacing.Block.
const (
	BlockAccuracy   = "accuracy"
	BlockLapsed     = "lapsed"
	BlockDueToday   = "due_today"
	BlockStruggling = "struggling"
	BlockLearning   = "learning"
	BlockNewBucket  = "new_bucket"
	BlockCap        = "cap"
	BlockCooldown   = "cooldown"
)

// AccuracyBaselineDays is how many days before today the accuracy baseline
// pools its answers over (issue #484).
const AccuracyBaselineDays = 3

// newLearnerCooldownBypassThreshold: below this many introduced zh words,
// the cooldown is skipped. It exists to pace new-word introduction for an
// established learner; for a brand-new account it only stalls onboarding,
// since there is nothing yet to space the new word out from.
const newLearnerCooldownBypassThreshold = 20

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

// NewWordPacing decides if the user may get a new word now. Each gate is a user
// setting. When more than one gate blocks, Block is the first one in this
// order: accuracy, lapsed, the other baselines, the daily cap, the cooldown.
// The cap comes after the baselines, because a reset of the cap does not help
// while a baseline blocks. The tags matter only for the New-bucket gate.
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

	// The first call of the day stores the snapshot, so take it also when
	// another gate blocks.
	dueAtDayStart := 0
	if st.BaselineDueTodayEnabled {
		if dueAtDayStart, err = s.EnsureDueTodaySnapshot(ctx, userID); err != nil {
			return NewWordPacing{}, fmt.Errorf("due today snapshot: %w", err)
		}
	}

	if st.BaselineAccuracyEnabled {
		pct, ok, err := s.GetRecentAccuracy(ctx, userID, AccuracyBaselineDays)
		if err != nil {
			return NewWordPacing{}, err
		}
		if ok && pct < float64(st.BaselineAccuracyValue) {
			return p.blocked(BlockAccuracy, int(math.Floor(pct)), st.BaselineAccuracyValue), nil
		}
	}
	if st.BaselineLapsedEnabled {
		lapsed, err := s.CountLapsedWords(ctx, userID)
		if err != nil {
			return NewWordPacing{}, err
		}
		if lapsed > st.BaselineLapsedValue {
			return p.blocked(BlockLapsed, lapsed, st.BaselineLapsedValue), nil
		}
	}
	if st.BaselineDueTodayEnabled && dueAtDayStart > st.BaselineDueTodayValue {
		return p.blocked(BlockDueToday, dueAtDayStart, st.BaselineDueTodayValue), nil
	}
	if st.BaselineStrugglingEnabled {
		n, err := s.countSeenWords(ctx, userID, " AND p.is_known = 0"+tierFilter("0-49"))
		if err != nil {
			return NewWordPacing{}, fmt.Errorf("count struggling: %w", err)
		}
		if n > st.BaselineStrugglingValue {
			return p.blocked(BlockStruggling, n, st.BaselineStrugglingValue), nil
		}
	}
	if st.BaselineLearningEnabled {
		n, err := s.countSeenWords(ctx, userID, " AND p.is_known = 0"+tierFilter("50-69"))
		if err != nil {
			return NewWordPacing{}, fmt.Errorf("count learning: %w", err)
		}
		if n > st.BaselineLearningValue {
			return p.blocked(BlockLearning, n, st.BaselineLearningValue), nil
		}
	}
	if st.BaselineNewBucketEnabled {
		tagFilter, tagArgs := tagFilterSQL(tags)
		n, err := s.countSeenWords(ctx, userID,
			" AND p.is_known = 0 AND p.learning_new_word = 1 AND p.due_date <= CURRENT_TIMESTAMP"+tagFilter, tagArgs...)
		if err != nil {
			return NewWordPacing{}, fmt.Errorf("count new bucket: %w", err)
		}
		if n > st.BaselineNewBucketValue {
			return p.blocked(BlockNewBucket, n, st.BaselineNewBucketValue), nil
		}
	}
	if p.Remaining == 0 {
		return p.blocked(BlockCap, p.NewToday, p.Cap), nil
	}
	if st.NewWordCooldownMinutes > 0 {
		var introduced, recent int
		if err := s.db.QueryRowContext(ctx,
			`SELECT COUNT(*), COALESCE(SUM(p.first_seen_at >= datetime('now', ?)), 0) FROM sm2_progress p
			 JOIN words w ON w.id = p.word_id
			 WHERE w.language = 'zh' AND w.user_id = ? AND p.first_seen_at IS NOT NULL`,
			fmt.Sprintf("-%d minutes", st.NewWordCooldownMinutes), userID).Scan(&introduced, &recent); err != nil {
			return NewWordPacing{}, fmt.Errorf("check cooldown: %w", err)
		}
		if introduced >= newLearnerCooldownBypassThreshold && recent > 0 {
			return p.blocked(BlockCooldown, recent, 0), nil
		}
	}
	return p, nil
}

func (p NewWordPacing) blocked(reason string, value, limit int) NewWordPacing {
	p.Block, p.Value, p.Limit = reason, value, limit
	return p
}

// countSeenWords counts the introduced zh words of the user that match filter,
// a list of " AND ..." conditions on p (sm2_progress) and w (words).
func (s *Store) countSeenWords(ctx context.Context, userID int64, filter string, args ...any) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM sm2_progress p
		 JOIN words w ON w.id = p.word_id
		 WHERE w.language = 'zh' AND w.user_id = ? AND p.first_seen_at IS NOT NULL`+filter,
		append([]any{userID}, args...)...).Scan(&n)
	return n, err
}
