package db

import (
	"fmt"
	"strings"
	"vocabulary_trainer/sm2"
)

// wordPool describes the zh words of a user that training may use. It is the
// only place with the rule "not marked as known". Every query that serves or
// counts training words builds on it, so the cards and the counts agree
// (issue #714).
type wordPool struct {
	UserID int64
	Tags   []string // tag groups, see tagFilterSQL
	Bucket string   // tier filter, see tierFilter. An unseen word has no tier.
}

// wordPoolTables gives the aliases that where and the conditions below use:
// "w" for words and "p" for sm2_progress.
const wordPoolTables = `FROM words w JOIN sm2_progress p ON p.word_id = w.id`

// where returns the conditions of the pool, for a query on wordPoolTables with
// more joins.
func (wp wordPool) where() (string, []any) {
	tagFilter, tagArgs := tagFilterSQL(wp.Tags)
	sql := `w.language = 'zh' AND w.user_id = ? AND p.is_known = 0` + tagFilter
	if wp.Bucket != "" {
		sql += poolSeen + tierFilter(wp.Bucket)
	}
	return sql, append([]any{wp.UserID}, tagArgs...)
}

// from returns the FROM and WHERE clause of the pool. The caller can add more
// conditions, for example poolSeen + dueToday.
func (wp wordPool) from() (string, []any) {
	where, args := wp.where()
	return wordPoolTables + ` WHERE ` + where, args
}

// Conditions on sm2_progress "p". dueNow and dueToday also fit the other
// progress tables with a due_date column. A day ends at midnight UTC.
const (
	poolSeen   = ` AND p.first_seen_at IS NOT NULL`
	poolUnseen = ` AND p.first_seen_at IS NULL`
	dueNow     = ` AND p.due_date <= CURRENT_TIMESTAMP`
	dueToday   = ` AND p.due_date < date('now', '+1 day')`
)

// dueLadder returns the due conditions in the order in which a quiz looks for
// its next card: overdue, then due today but outside the wrong-retry window (so
// that a card that just failed does not come back at once), then all cards of
// today. alias is the progress table in the query.
func dueLadder(alias string) []string {
	ladder := []string{
		dueNow,
		fmt.Sprintf(` AND p.due_date > datetime('now', '+%d seconds')`, int(sm2.WrongRetryDelay.Seconds())) + dueToday,
		dueToday,
	}
	for i := range ladder {
		ladder[i] = strings.ReplaceAll(ladder[i], "p.due_date", alias+".due_date")
	}
	return ladder
}
