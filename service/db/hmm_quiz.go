package db

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"vocabulary_trainer/models"
	"vocabulary_trainer/sm2"
)

// hmmNameFilter returns the SQL WHERE fragment that filters out entries with
// empty names for the joined library tables.
const hmmNameFilter = `(
       (p.entity_type = 'actor'     AND a.actor_name    != '')
    OR (p.entity_type = 'location'  AND l.location_name != '')
    OR (p.entity_type = 'tone_room' AND tr.room_name    != '')
    OR (p.entity_type = 'prop'      AND pr.prop_name    != '')
  )`

// hmmBaseJoins is the shared LEFT JOIN fragment for all HMM quiz queries.
// Callers must supply p.user_id in the WHERE clause so each JOIN matches the
// same user's library entries (user_id is part of the PK on every hmm_* table).
const hmmBaseJoins = `
LEFT JOIN hmm_actors     a  ON p.entity_type = 'actor'     AND a.initial              = p.entity_key AND a.user_id      = p.user_id
LEFT JOIN hmm_locations  l  ON p.entity_type = 'location'  AND l.final_key             = p.entity_key AND l.user_id      = p.user_id
LEFT JOIN hmm_tone_rooms tr ON p.entity_type = 'tone_room' AND CAST(tr.tone AS TEXT)   = p.entity_key AND tr.user_id     = p.user_id
LEFT JOIN hmm_props      pr ON p.entity_type = 'prop'      AND pr.radical              = p.entity_key AND pr.user_id     = p.user_id`

// hmmPrompt builds the human-readable prompt for a card.
func hmmPrompt(entityType, entityKey string) string {
	switch entityType {
	case models.HMMEntityActor:
		if entityKey == "null" {
			return "(no initial)"
		}
		return entityKey
	case models.HMMEntityLocation:
		if entityKey == "null" {
			return "(no final)"
		}
		return entityKey
	case models.HMMEntityToneRoom:
		return "Tone " + entityKey
	case models.HMMEntityProp:
		return entityKey
	}
	return entityKey
}

// ensureHMMProgressRow creates the missing hmm_progress row of one named
// library entry. Every function that names an entry calls it (UpdateHMMActor,
// UpdateHMMLocation, UpdateHMMToneRoom, UpsertHMMProp and saveScene), because
// no other code creates the row later. It does nothing when name is blank. It
// takes a querier because saveScene runs in a transaction.
func ensureHMMProgressRow(ctx context.Context, q querier, userID int64, entityType, entityKey, name string) error {
	if strings.TrimSpace(name) == "" {
		return nil
	}
	if _, err := q.ExecContext(ctx,
		`INSERT OR IGNORE INTO hmm_progress (user_id, entity_type, entity_key, first_seen_date) VALUES (?, ?, ?, date('now'))`,
		userID, entityType, entityKey); err != nil {
		return fmt.Errorf("seed hmm_progress %s/%s: %w", entityType, entityKey, err)
	}
	return nil
}

// GetNextDueHMMCard returns the next mnemonic library entry to review for the given user.
// Used by the word training page to interleave HMM reviews.
func (s *Store) GetNextDueHMMCard(ctx context.Context, userID int64, types []string) (*models.HMMQuizCard, *models.HMMProgress, error) {
	typeFilter := ""
	var typeArgs []any
	if len(types) > 0 {
		placeholders := make([]string, len(types))
		for i, t := range types {
			placeholders[i] = "?"
			typeArgs = append(typeArgs, t)
		}
		typeFilter = " AND p.entity_type IN (" + strings.Join(placeholders, ",") + ")"
	}

	query := `
SELECT p.entity_type, p.entity_key,
       COALESCE(a.actor_name, l.location_name, tr.room_name, pr.prop_name, '') AS current_name,
       COALESCE(a.category, ''), COALESCE(a.hint, ''),
       p.repetitions, p.easiness, p.interval_days, p.due_date,
       p.total_correct, p.total_attempts, p.learning, p.streak_bonus,
       COALESCE(p.first_seen_date, '')
FROM hmm_progress p` + hmmBaseJoins + `
WHERE p.user_id = ? AND ` + hmmNameFilter + typeFilter + ` %s
ORDER BY p.due_date ASC
LIMIT 1`

	tryQuery := func(extra string) (*models.HMMQuizCard, *models.HMMProgress, error) {
		args := append([]any{userID}, typeArgs...)
		row := s.db.QueryRowContext(ctx, fmt.Sprintf(query, extra), args...)
		var card models.HMMQuizCard
		var prog models.HMMProgress
		var dueDate string
		var learningInt int
		err := row.Scan(
			&card.EntityType, &card.EntityKey,
			new(string),
			&card.Category, &card.Hint,
			&prog.Repetitions, &prog.Easiness, &prog.IntervalDays, &dueDate,
			&prog.TotalCorrect, &prog.TotalAttempts, &learningInt, &prog.StreakBonus,
			&prog.FirstSeenDate,
		)
		if err == sql.ErrNoRows {
			return nil, nil, nil
		}
		if err != nil {
			return nil, nil, fmt.Errorf("get next due hmm card: %w", err)
		}
		prog.UserID = userID
		card.Prompt = hmmPrompt(card.EntityType, card.EntityKey)
		card.DueDate = parseDateTime(dueDate)
		card.IntervalDays = prog.IntervalDays
		card.Learning = learningInt == 1
		prog.EntityType = card.EntityType
		prog.EntityKey = card.EntityKey
		prog.DueDate = card.DueDate
		prog.Learning = card.Learning
		return &card, &prog, nil
	}

	for _, due := range dueLadder("p") {
		card, prog, err := tryQuery(due)
		if err != nil || card != nil {
			return card, prog, err
		}
	}
	return nil, nil, nil
}

// GetHMMProgress loads the progress record for a specific entity and user.
func (s *Store) GetHMMProgress(ctx context.Context, userID int64, entityType, entityKey string) (*models.HMMProgress, error) {
	return getHMMProgress(ctx, s.db, userID, entityType, entityKey)
}

func getHMMProgress(ctx context.Context, q querier, userID int64, entityType, entityKey string) (*models.HMMProgress, error) {
	var p models.HMMProgress
	var dueDate string
	var learningInt int
	err := q.QueryRowContext(ctx,
		`SELECT entity_type, entity_key, repetitions, easiness, interval_days, due_date,
		        total_correct, total_attempts, learning, streak_bonus,
		        COALESCE(first_seen_date, '')
		 FROM hmm_progress WHERE user_id = ? AND entity_type = ? AND entity_key = ?`,
		userID, entityType, entityKey).
		Scan(&p.EntityType, &p.EntityKey, &p.Repetitions, &p.Easiness, &p.IntervalDays, &dueDate,
			&p.TotalCorrect, &p.TotalAttempts, &learningInt, &p.StreakBonus, &p.FirstSeenDate)
	p.DueDate = parseDateTime(dueDate)
	p.Learning = learningInt == 1
	p.UserID = userID
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get hmm progress: %w", err)
	}
	return &p, nil
}

// SkipHMM moves an HMM entity's due date forward by the given number of days
// without touching attempt counters or SM-2 state.
func (s *Store) SkipHMM(ctx context.Context, userID int64, entityType, entityKey string, days int) error {
	res, err := s.db.ExecContext(ctx,
		`UPDATE hmm_progress SET due_date = datetime('now', ?)
		 WHERE user_id = ? AND entity_type = ? AND entity_key = ?`,
		fmt.Sprintf("+%d days", days), userID, entityType, entityKey)
	if err != nil {
		return fmt.Errorf("skip hmm: %w", err)
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// RecordHMMAnswer saves an answer to a mnemonic card, completely or not at
// all: the progress and the statistics. It returns the progress before and
// after the answer, or sql.ErrNoRows if the entity has no progress.
func (s *Store) RecordHMMAnswer(ctx context.Context, userID int64, entityType, entityKey string, correct bool) (prev, updated models.SM2Progress, err error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return prev, updated, fmt.Errorf("record hmm answer: %w", err)
	}
	defer tx.Rollback()

	progress, err := getHMMProgress(ctx, tx, userID, entityType, entityKey)
	if err != nil {
		return prev, updated, err
	}
	if progress == nil {
		return prev, updated, sql.ErrNoRows
	}
	prev = models.SM2Progress{
		Repetitions:     progress.Repetitions,
		Easiness:        progress.Easiness,
		IntervalDays:    progress.IntervalDays,
		DueDate:         progress.DueDate,
		TotalCorrect:    progress.TotalCorrect,
		TotalAttempts:   progress.TotalAttempts,
		StreakBonus:     progress.StreakBonus,
		LearningNewWord: progress.Learning,
	}
	updated = sm2.ProcessAnswer(prev, correct)
	if err := updateHMMProgress(ctx, tx, models.HMMProgress{
		UserID:        userID,
		EntityType:    entityType,
		EntityKey:     entityKey,
		Repetitions:   updated.Repetitions,
		Easiness:      updated.Easiness,
		IntervalDays:  updated.IntervalDays,
		DueDate:       updated.DueDate,
		TotalCorrect:  updated.TotalCorrect,
		TotalAttempts: updated.TotalAttempts,
		StreakBonus:   updated.StreakBonus,
		Learning:      updated.LearningNewWord,
	}); err != nil {
		return prev, updated, err
	}
	if err := recordHMMStat(ctx, tx, userID, correct); err != nil {
		return prev, updated, err
	}
	if err := tx.Commit(); err != nil {
		return prev, updated, fmt.Errorf("record hmm answer: %w", err)
	}
	return prev, updated, nil
}

// recordHMMStat counts one mnemonic scene answer in today's hmm_stats row.
func recordHMMStat(ctx context.Context, q querier, userID int64, correct bool) error {
	c, w := 0, 1
	if correct {
		c, w = 1, 0
	}
	if _, err := q.ExecContext(ctx,
		`INSERT INTO hmm_stats (user_id, date, correct, wrong) VALUES (?, date('now'), ?, ?)
		 ON CONFLICT(user_id, date) DO UPDATE SET correct = correct + excluded.correct, wrong = wrong + excluded.wrong`,
		userID, c, w); err != nil {
		return fmt.Errorf("record hmm stat: %w", err)
	}
	return nil
}

// updateHMMProgress saves updated progress for an HMM entity.
func updateHMMProgress(ctx context.Context, q querier, p models.HMMProgress) error {
	learningInt := 0
	if p.Learning {
		learningInt = 1
	}
	res, err := q.ExecContext(ctx,
		`UPDATE hmm_progress
		 SET repetitions = ?, easiness = ?, interval_days = ?, due_date = ?,
		     total_correct = ?, total_attempts = ?, learning = ?, streak_bonus = ?
		 WHERE user_id = ? AND entity_type = ? AND entity_key = ?`,
		p.Repetitions, p.Easiness, p.IntervalDays,
		p.DueDate.UTC().Format("2006-01-02 15:04:05"),
		p.TotalCorrect, p.TotalAttempts, learningInt, p.StreakBonus,
		p.UserID, p.EntityType, p.EntityKey)
	if err != nil {
		return fmt.Errorf("update hmm progress: %w", err)
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// GetHMMStats returns the number of entries due today and the total number of
// named entries with progress rows for the given user. Optionally filtered by entity types.
func (s *Store) GetHMMStats(ctx context.Context, userID int64, types []string) (models.HMMQuizStats, error) {
	typeFilter := ""
	var typeArgs []any
	if len(types) > 0 {
		placeholders := make([]string, len(types))
		for i, t := range types {
			placeholders[i] = "?"
			typeArgs = append(typeArgs, t)
		}
		typeFilter = " AND p.entity_type IN (" + strings.Join(placeholders, ",") + ")"
	}

	baseQuery := `FROM hmm_progress p` + hmmBaseJoins + `
WHERE p.user_id = ? AND ` + hmmNameFilter + typeFilter

	var stats models.HMMQuizStats

	totalArgs := append([]any{userID}, typeArgs...)
	if err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) `+baseQuery, totalArgs...).Scan(&stats.Total); err != nil {
		return stats, fmt.Errorf("count hmm total: %w", err)
	}

	dueArgs := append([]any{userID}, typeArgs...)
	if err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) `+baseQuery+dueToday,
		dueArgs...).Scan(&stats.DueToday); err != nil {
		return stats, fmt.Errorf("count hmm due: %w", err)
	}

	return stats, nil
}

// HMMEntityBreakdown holds aggregate stats for one entity type.
type HMMEntityBreakdown struct {
	EntityType    string  `json:"entity_type"`
	Total         int     `json:"total"`
	DueToday      int     `json:"due_today"`
	TotalCorrect  int     `json:"total_correct"`
	TotalAttempts int     `json:"total_attempts"`
	Accuracy      float64 `json:"accuracy"`
}

// GetHMMBreakdown returns per-entity-type aggregate stats for the given user.
func (s *Store) GetHMMBreakdown(ctx context.Context, userID int64) ([]HMMEntityBreakdown, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT p.entity_type,
		       COUNT(*) AS total,
		       SUM(CASE WHEN 1 = 1`+dueToday+` THEN 1 ELSE 0 END) AS due_today,
		       SUM(p.total_correct)  AS total_correct,
		       SUM(p.total_attempts) AS total_attempts
		FROM hmm_progress p`+hmmBaseJoins+`
		WHERE p.user_id = ? AND `+hmmNameFilter+`
		GROUP BY p.entity_type
		ORDER BY p.entity_type`,
		userID,
	)
	if err != nil {
		return nil, fmt.Errorf("hmm breakdown: %w", err)
	}
	var out []HMMEntityBreakdown
	for rows.Next() {
		var b HMMEntityBreakdown
		if err := rows.Scan(&b.EntityType, &b.Total, &b.DueToday, &b.TotalCorrect, &b.TotalAttempts); err != nil {
			rows.Close()
			return nil, fmt.Errorf("scan hmm breakdown: %w", err)
		}
		if b.TotalAttempts > 0 {
			b.Accuracy = float64(b.TotalCorrect) / float64(b.TotalAttempts) * 100
		}
		out = append(out, b)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("hmm breakdown rows: %w", err)
	}
	return out, nil
}
