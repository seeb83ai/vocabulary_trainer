package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"
	"unicode"
	"vocabulary_trainer/models"
	"vocabulary_trainer/sm2"
)

// InitComponentsForWord adds a component_progress row for every component
// extracted from the hanzi decomposition of each Han rune in zhText.
// Components come from hanzi_decomposition.decomposition (one level deep)
// and are filtered by shouldKeepComponent (etymology label, with pinyin
// similarity fallback) plus the requirement that the component has a
// non-empty definition.
// Rows are INSERT OR IGNORE so calling this multiple times is safe.
// dueDate is copied from the origin zh word's sm2_progress.due_date.
func (s *Store) InitComponentsForWord(ctx context.Context, userID int64, zhText string, dueDate time.Time) error {
	return initComponentsForWord(ctx, s.db, userID, zhText, dueDate)
}

// querier is satisfied by both *sql.DB and *sql.Tx, letting initComponentsForWord
// (and the coverage helpers below) run either standalone or inside an enclosing
// transaction (e.g. CreateWord) — always on the single connection SQLite is
// capped to (db.SetMaxOpenConns(1)), never a fresh one that would deadlock
// against an open transaction.
type querier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

// wordRequiredComponents returns the deduped set of qualifying component
// characters for zhText: the direct sub-parts of each Han character's
// decomposition as the user sees it (hanziRows), filtered by
// shouldKeepComponent (etymology label, with pinyin similarity fallback) and
// requiring the component to have its own non-empty dictionary definition.
// This is the same one-level "character breakdown" rule GetHanziDecomposition
// and train.js use to decide what's shown to a learner.
func wordRequiredComponents(ctx context.Context, q querier, userID int64, zhText string) ([]string, error) {
	components, err := requiredComponents(ctx, q, userID, []string{zhText})
	if err != nil {
		return nil, err
	}
	return components[0], nil
}

// requiredComponents returns the wordRequiredComponents of each text. It needs
// two queries, also for the whole vocabulary of a user.
func requiredComponents(ctx context.Context, q querier, userID int64, zhTexts []string) ([][]string, error) {
	var han []rune
	for _, text := range zhTexts {
		for _, r := range text {
			if unicode.Is(unicode.Han, r) {
				han = append(han, r)
			}
		}
	}
	parents, err := hanziRows(ctx, q, userID, han)
	if err != nil {
		return nil, err
	}
	var compRunes []rune
	for _, p := range parents {
		compRunes = append(compRunes, extractComponents(p.decomposition.String)...)
	}
	comps, err := hanziRows(ctx, q, userID, compRunes)
	if err != nil {
		return nil, err
	}

	out := make([][]string, len(zhTexts))
	for i, text := range zhTexts {
		seen := make(map[string]bool)
		for _, r := range text {
			parent, ok := parents[string(r)]
			if !ok {
				continue
			}
			parentPy := parsePinyinJSON(parent.pinyin.String)
			for _, comp := range extractComponents(parent.decomposition.String) {
				compStr := string(comp)
				if seen[compStr] || comps[compStr].definition.String == "" {
					continue
				}
				if !shouldKeepComponent(r, comp, parent.etymology.String, parent.radical.String, parentPy, parsePinyinJSON(comps[compStr].pinyin.String)) {
					continue
				}
				seen[compStr] = true
				out[i] = append(out[i], compStr)
			}
		}
	}
	return out, nil
}

// getComponentCoverageThreshold reads the user's target word-coverage
// percentage (0-100, default 0 = no filtering) — see selectComponentsForCoverage
// for how it decides which components enter training. A missing user_settings
// row (not yet created) is treated as 0, same as the column's default.
func getComponentCoverageThreshold(ctx context.Context, q querier, userID int64) (float64, error) {
	var threshold float64
	err := q.QueryRowContext(ctx,
		`SELECT COALESCE(component_coverage_threshold, 0) FROM user_settings WHERE user_id = ?`,
		userID,
	).Scan(&threshold)
	if err == sql.ErrNoRows {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("get component coverage threshold: %w", err)
	}
	return threshold, nil
}

// componentWordSets returns, for every qualifying component character across
// all of userID's zh words, the set of zh word IDs that require it — the same
// rule wordRequiredComponents applies per word, just accumulated. Also
// returns the total zh word count and a per-word component count map (word ID
// → number of trainable components; 0 means the word is always covered).
func componentWordSets(ctx context.Context, q querier, userID int64) (wordSets map[string]map[int64]bool, wordComponentCounts map[int64]int, totalWords int, err error) {
	rows, err := q.QueryContext(ctx,
		`SELECT id, text FROM words WHERE user_id = ? AND language = 'zh'`, userID)
	if err != nil {
		return nil, nil, 0, fmt.Errorf("list zh words: %w", err)
	}
	type zhWord struct {
		id   int64
		text string
	}
	var words []zhWord
	for rows.Next() {
		var wd zhWord
		if err := rows.Scan(&wd.id, &wd.text); err != nil {
			rows.Close()
			return nil, nil, 0, fmt.Errorf("scan zh word: %w", err)
		}
		words = append(words, wd)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, nil, 0, fmt.Errorf("list zh words rows: %w", err)
	}

	texts := make([]string, len(words))
	for i, wd := range words {
		texts[i] = wd.text
	}
	components, err := requiredComponents(ctx, q, userID, texts)
	if err != nil {
		return nil, nil, 0, err
	}

	wordSets = make(map[string]map[int64]bool)
	wordComponentCounts = make(map[int64]int, len(words))
	for i, wd := range words {
		wordComponentCounts[wd.id] = len(components[i])
		for _, c := range components[i] {
			if wordSets[c] == nil {
				wordSets[c] = make(map[int64]bool)
			}
			wordSets[c][wd.id] = true
		}
	}
	return wordSets, wordComponentCounts, len(words), nil
}

// selectComponentsForCoverage greedily picks components — always the one that
// fully covers the most additional zh words next — until the count of fully-
// covered words reaches targetPct percent of totalWords, or no more progress
// is possible. A word is fully covered when every one of its trainable
// components has been selected. Words with zero trainable components
// (wordComponentCounts[id]==0) are counted as covered from the start.
// Ties are broken by character (ascending) for determinism.
func selectComponentsForCoverage(wordSets map[string]map[int64]bool, wordComponentCounts map[int64]int, totalWords int, targetPct float64) []string {
	if totalWords == 0 || targetPct <= 0 {
		return nil
	}
	// Integer target: ceil(targetPct/100 * totalWords) — "cover at least X% of words".
	target := int(math.Ceil(targetPct / 100 * float64(totalWords)))

	// remaining[wid] = number of components still unselected for that word.
	remaining := make(map[int64]int, len(wordComponentCounts))
	coveredCount := 0
	for wid, cnt := range wordComponentCounts {
		if cnt == 0 {
			coveredCount++
		} else {
			remaining[wid] = cnt
		}
	}

	if coveredCount >= target {
		return nil
	}

	candidates := make([]string, 0, len(wordSets))
	for c := range wordSets {
		candidates = append(candidates, c)
	}
	sort.Strings(candidates)

	var selected []string
	for coveredCount < target && len(candidates) > 0 {
		bestIdx, bestGain := -1, 0
		for i, c := range candidates {
			gain := 0
			for wid := range wordSets[c] {
				if r, ok := remaining[wid]; ok && r == 1 {
					// selecting c would fully cover this word
					gain++
				}
			}
			if gain > bestGain {
				bestGain = gain
				bestIdx = i
			}
		}
		if bestIdx == -1 {
			break
		}
		best := candidates[bestIdx]
		selected = append(selected, best)
		for wid := range wordSets[best] {
			if r, ok := remaining[wid]; ok {
				if r == 1 {
					delete(remaining, wid)
					coveredCount++
				} else {
					remaining[wid] = r - 1
				}
			}
		}
		candidates = append(candidates[:bestIdx], candidates[bestIdx+1:]...)
	}
	return selected
}

func initComponentsForWord(ctx context.Context, q querier, userID int64, zhText string, dueDate time.Time) error {
	dueDateStr := dueDate.UTC().Format("2006-01-02 15:04:05")
	components, err := wordRequiredComponents(ctx, q, userID, zhText)
	if err != nil {
		return err
	}
	if len(components) == 0 {
		return nil
	}

	threshold, err := getComponentCoverageThreshold(ctx, q, userID)
	if err != nil {
		return err
	}
	var selected map[string]bool
	if threshold > 0 {
		wordSets, wordComponentCounts, totalWords, err := componentWordSets(ctx, q, userID)
		if err != nil {
			return err
		}
		sel := selectComponentsForCoverage(wordSets, wordComponentCounts, totalWords, threshold)
		selected = make(map[string]bool, len(sel))
		for _, c := range sel {
			selected[c] = true
		}
	}

	for _, comp := range components {
		if threshold > 0 && !selected[comp] {
			continue
		}
		if _, err := q.ExecContext(ctx,
			`INSERT OR IGNORE INTO component_progress (user_id, character, due_date) VALUES (?, ?, ?)`,
			userID, comp, dueDateStr,
		); err != nil {
			return fmt.Errorf("init component %q: %w", comp, err)
		}
	}
	return nil
}

// notAlsoWordSQL keeps out components whose character is also a zh word of
// the user: the word is trained instead (issue #651).
const notAlsoWordSQL = `NOT EXISTS (SELECT 1 FROM words w
		WHERE w.user_id = cp.user_id AND w.language = 'zh' AND w.text = cp.character)`

// componentCard is the internal representation (includes definitions per lang for answer checking).
type componentCard struct {
	Character   string
	Pinyin      string
	Definitions map[string]string // lowercase lang → definition
	Progress    models.ComponentProgress
}

// GetNextComponentCard returns the most-overdue component due today for the
// user, considering only characters that have a definition in at least one of
// langs. Returns nil if nothing is due.
//
// excludeChars lists recently-answered components (mirroring GetNextCard's
// excludeIDs for words) so that a component whose SM-2 due date was just
// pushed a few minutes into the future by a wrong answer — but which still
// falls within today's due-date bound — is not immediately re-served while
// another component due today is available. When no other component is
// available, the excluded one is still returned rather than nothing (#391).
func (s *Store) GetNextComponentCard(ctx context.Context, userID int64, langs []string, excludeChars []string) (*componentCard, error) {
	if err := s.backfillComponentsCollidingWithKnownWords(ctx, userID); err != nil {
		return nil, err
	}

	// Only return cards the user can answer in one of langs (defaulting to EN).
	if len(langs) == 0 {
		langs = []string{"en"}
	}
	langPlaceholders := make([]string, len(langs))
	langArgs := make([]any, len(langs))
	for i, lang := range langs {
		langPlaceholders[i] = "?"
		langArgs[i] = strings.ToUpper(lang)
	}

	query := `
		SELECT cp.character, cp.due_date,
		       cp.repetitions, cp.easiness, cp.interval_days,
		       cp.total_correct, cp.total_attempts, cp.first_seen_date
		FROM component_progress cp
		WHERE cp.user_id = ?
		  AND EXISTS (SELECT 1 FROM hanzi_decomposition_translation
		              WHERE character = cp.character AND lang IN (` + strings.Join(langPlaceholders, ",") + `) AND definition != '')
		  AND ` + notAlsoWordSQL + `
		  %s
		ORDER BY cp.due_date ASC
		LIMIT 1`

	tryQuery := func(extra string, extraArgs ...any) (*componentCard, error) {
		args := append([]any{userID}, langArgs...)
		args = append(args, extraArgs...)
		var c componentCard
		var dueDateStr string
		var firstSeenDate sql.NullString
		err := s.db.QueryRowContext(ctx, fmt.Sprintf(query, extra), args...).Scan(
			&c.Character, &dueDateStr,
			&c.Progress.Repetitions, &c.Progress.Easiness, &c.Progress.IntervalDays,
			&c.Progress.TotalCorrect, &c.Progress.TotalAttempts, &firstSeenDate,
		)
		if err == sql.ErrNoRows {
			return nil, nil
		}
		if err != nil {
			return nil, fmt.Errorf("get next component card: %w", err)
		}

		defs, err := s.GetComponentTranslations(ctx, userID, c.Character)
		if err != nil {
			return nil, err
		}
		c.Definitions = defs
		var rawPinyin sql.NullString
		_ = s.db.QueryRowContext(ctx, `SELECT pinyin FROM hanzi_decomposition WHERE character = ?`, c.Character).Scan(&rawPinyin)
		c.Pinyin = joinPinyinJSON(rawPinyin.String)
		c.Progress.UserID = userID
		c.Progress.Character = c.Character
		c.Progress.DueDate = dueDateStr
		if firstSeenDate.Valid {
			c.Progress.FirstSeenDate = &firstSeenDate.String
		}
		return &c, nil
	}

	excludeFilter := ""
	excludeArgs := make([]any, len(excludeChars))
	if len(excludeChars) > 0 {
		placeholders := make([]string, len(excludeChars))
		for i, c := range excludeChars {
			placeholders[i] = "?"
			excludeArgs[i] = c
		}
		excludeFilter = " AND cp.character NOT IN (" + strings.Join(placeholders, ",") + ")"
	}

	ladder := dueLadder("cp")
	for _, due := range ladder {
		c, err := tryQuery(due+excludeFilter, excludeArgs...)
		if err != nil || c != nil {
			return c, err
		}
	}
	// No non-excluded component due today — fall back to repeating an
	// excluded (recently answered) one rather than showing nothing.
	return tryQuery(ladder[len(ladder)-1])
}

// GetComponentDefinitions returns definitions for a character keyed by lowercase lang code.
// Each definition prefers the user's own override (user_id = userID) and falls back to
// the shared seeded default (user_id IS NULL). Missing/empty definitions are omitted.
func (s *Store) GetComponentDefinitions(ctx context.Context, userID int64, character string, langs []string) (map[string]string, error) {
	defs := make(map[string]string)
	for _, lang := range langs {
		langUpper := strings.ToUpper(lang)
		langLower := strings.ToLower(lang)
		var def string
		err := s.db.QueryRowContext(ctx,
			`SELECT COALESCE(definition, '') FROM hanzi_decomposition_translation
			 WHERE character = ? AND lang = ? AND (user_id = ? OR user_id IS NULL)
			 ORDER BY user_id IS NULL LIMIT 1`,
			character, langUpper, userID,
		).Scan(&def)
		if err != nil && err != sql.ErrNoRows {
			return nil, fmt.Errorf("get %s definition for %q: %w", langLower, character, err)
		}
		if def != "" {
			defs[langLower] = def
		}
	}
	return defs, nil
}

// StoreComponentTranslation upserts a per-user override translation for a hanzi
// component character. Seeded shared defaults (user_id IS NULL) are never touched.
func (s *Store) StoreComponentTranslation(ctx context.Context, userID int64, character, lang, definition string) error {
	langUpper := strings.ToUpper(lang)
	res, err := s.db.ExecContext(ctx,
		`UPDATE hanzi_decomposition_translation SET definition = ?
		 WHERE character = ? AND lang = ? AND user_id = ?`,
		definition, character, langUpper, userID,
	)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n > 0 {
		return nil
	}
	_, err = s.db.ExecContext(ctx,
		`INSERT INTO hanzi_decomposition_translation (character, lang, definition, user_id)
		 VALUES (?, ?, ?, ?)`,
		character, langUpper, definition, userID,
	)
	return err
}

// GetComponentTranslations returns all language translations for a component character,
// keyed by lowercase language code. The user's own overrides take precedence over the
// shared seeded defaults.
func (s *Store) GetComponentTranslations(ctx context.Context, userID int64, character string) (map[string]string, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT lang, definition, user_id FROM hanzi_decomposition_translation
		 WHERE character = ? AND (user_id = ? OR user_id IS NULL)`,
		character, userID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	global := make(map[string]string)
	userDefs := make(map[string]string)
	for rows.Next() {
		var lang, def string
		var uid *int64
		if err := rows.Scan(&lang, &def, &uid); err != nil {
			return nil, err
		}
		if uid != nil {
			userDefs[strings.ToLower(lang)] = def
		} else {
			global[strings.ToLower(lang)] = def
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for lang, def := range userDefs {
		global[lang] = def // user override wins
	}
	return global, nil
}

// MarkComponentForReview sets needs_review = 1 for a component_progress row.
func (s *Store) MarkComponentForReview(userID int64, character string) error {
	_, err := s.db.Exec(
		`UPDATE component_progress SET needs_review = 1 WHERE user_id = ? AND character = ?`,
		userID, character,
	)
	return err
}

// ClearComponentReview sets needs_review = 0 for a component_progress row.
func (s *Store) ClearComponentReview(userID int64, character string) error {
	_, err := s.db.Exec(
		`UPDATE component_progress SET needs_review = 0 WHERE user_id = ? AND character = ?`,
		userID, character,
	)
	return err
}

// backfillComponentsCollidingWithKnownWords handles issue #448: a component
// must not get its own "new component" introduction when a same-text zh word
// is already introduced (known) for this user — that would double-introduce
// the same character. Rather than filtering such a component out of
// selection (which would leave it permanently new, since the collision
// condition stays true once the word is known), it is silently promoted to
// "seen" via MarkComponentSeen. It still enters the normal due-review
// rotation via its existing due_date, it just never shows its own "new
// component" screen.
func (s *Store) backfillComponentsCollidingWithKnownWords(ctx context.Context, userID int64) error {
	rows, err := s.db.QueryContext(ctx,
		`SELECT cp.character FROM component_progress cp
		 WHERE cp.user_id = ? AND cp.first_seen_date IS NULL
		   AND EXISTS (
		       SELECT 1 FROM words w
		       JOIN sm2_progress p ON p.word_id = w.id
		       WHERE w.user_id = cp.user_id AND w.language = 'zh' AND w.text = cp.character
		         AND p.first_seen_at IS NOT NULL)`,
		userID)
	if err != nil {
		return fmt.Errorf("find components colliding with known words: %w", err)
	}
	var chars []string
	for rows.Next() {
		var c string
		if err := rows.Scan(&c); err != nil {
			rows.Close()
			return fmt.Errorf("scan colliding component: %w", err)
		}
		chars = append(chars, c)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()

	for _, c := range chars {
		if err := s.MarkComponentSeen(ctx, userID, c); err != nil {
			return fmt.Errorf("mark component colliding with known word as seen (%q): %w", c, err)
		}
	}
	return nil
}

// MarkComponentSeen sets first_seen_date = date('now') if it is currently NULL.
func (s *Store) MarkComponentSeen(ctx context.Context, userID int64, character string) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE component_progress SET first_seen_date = COALESCE(first_seen_date, date('now'))
		 WHERE user_id = ? AND character = ?`,
		userID, character)
	return err
}

// SkipComponent moves a component's due date forward by the given number of days
// without touching attempt counters or SM-2 state.
func (s *Store) SkipComponent(ctx context.Context, userID int64, character string, days int) error {
	res, err := s.db.ExecContext(ctx,
		`UPDATE component_progress SET due_date = datetime('now', ?)
		 WHERE user_id = ? AND character = ?`,
		fmt.Sprintf("+%d days", days), userID, character)
	if err != nil {
		return fmt.Errorf("skip component: %w", err)
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// GetComponentProgress returns the total_correct/total_attempts counts for a
// component, or nil if no progress row exists yet.
func (s *Store) GetComponentProgress(ctx context.Context, userID int64, character string) (*models.ComponentProgress, error) {
	var p models.ComponentProgress
	err := s.db.QueryRowContext(ctx,
		`SELECT total_correct, total_attempts, needs_review FROM component_progress WHERE user_id = ? AND character = ?`,
		userID, character,
	).Scan(&p.TotalCorrect, &p.TotalAttempts, &p.NeedsReview)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get component progress: %w", err)
	}
	return &p, nil
}

// RecordComponentAnswer saves an answer to a component, completely or not at
// all: the progress, prev_state for "Accept as correct" and the statistics. It
// returns the progress before and after the answer, or sql.ErrNoRows if the
// component has no progress.
func (s *Store) RecordComponentAnswer(ctx context.Context, userID int64, character string, correct bool) (prev, updated models.SM2Progress, err error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return prev, updated, fmt.Errorf("record component answer: %w", err)
	}
	defer tx.Rollback()

	var dueDate string
	if err := tx.QueryRowContext(ctx,
		`SELECT repetitions, easiness, interval_days, due_date, total_correct, total_attempts
		 FROM component_progress WHERE user_id = ? AND character = ?`,
		userID, character,
	).Scan(&prev.Repetitions, &prev.Easiness, &prev.IntervalDays, &dueDate,
		&prev.TotalCorrect, &prev.TotalAttempts); err != nil {
		return prev, updated, fmt.Errorf("get progress of component %q: %w", character, err)
	}
	prev.DueDate = parseDateTime(dueDate)

	var prevState sql.NullString
	if !correct {
		blob, err := json.Marshal(componentPrevState{
			Repetitions:   prev.Repetitions,
			Easiness:      prev.Easiness,
			IntervalDays:  prev.IntervalDays,
			TotalCorrect:  prev.TotalCorrect,
			TotalAttempts: prev.TotalAttempts,
		})
		if err != nil {
			return prev, updated, fmt.Errorf("marshal component prev state: %w", err)
		}
		prevState = sql.NullString{String: string(blob), Valid: true}
	}
	updated = processComponentAnswer(prev, correct)
	if err := updateComponentProgress(ctx, tx, userID, character, updated, prevState); err != nil {
		return prev, updated, err
	}
	if err := recordComponentStat(ctx, tx, userID, correct); err != nil {
		return prev, updated, err
	}
	if err := tx.Commit(); err != nil {
		return prev, updated, fmt.Errorf("record component answer: %w", err)
	}
	return prev, updated, nil
}

// AcceptComponentAnswer turns the last wrong answer to a component into a
// correct one ("Accept as correct"), completely or not at all. It starts from
// the progress before that answer and corrects the statistics. It returns that
// progress and the new one, or sql.ErrNoRows if there is no wrong answer to
// accept.
func (s *Store) AcceptComponentAnswer(ctx context.Context, userID int64, character string) (prev, updated models.SM2Progress, err error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return prev, updated, fmt.Errorf("accept component answer: %w", err)
	}
	defer tx.Rollback()

	pending, err := getComponentPrevState(ctx, tx, userID, character)
	if err != nil {
		return prev, updated, err
	}
	if pending == nil {
		return prev, updated, sql.ErrNoRows
	}
	prev = *pending
	updated = processComponentAnswer(prev, true)
	if err := updateComponentProgress(ctx, tx, userID, character, updated, sql.NullString{}); err != nil {
		return prev, updated, err
	}
	if err := acceptComponentStat(ctx, tx, userID); err != nil {
		return prev, updated, err
	}
	if err := tx.Commit(); err != nil {
		return prev, updated, fmt.Errorf("accept component answer: %w", err)
	}
	return prev, updated, nil
}

// processComponentAnswer is the SM-2 step of a component. component_progress
// has no streak bonus, so the bonus must not reach the tier in a response.
func processComponentAnswer(p models.SM2Progress, correct bool) models.SM2Progress {
	updated := sm2.ProcessAnswer(p, correct)
	updated.StreakBonus = 0
	return updated
}

// updateComponentProgress saves the progress after an answer and the state to
// go back to. The first answer also marks the component as seen.
func updateComponentProgress(ctx context.Context, q querier, userID int64, character string, p models.SM2Progress, prevState sql.NullString) error {
	if _, err := q.ExecContext(ctx,
		`UPDATE component_progress
		 SET repetitions = ?, easiness = ?, interval_days = ?, due_date = ?,
		     total_correct = ?, total_attempts = ?,
		     first_seen_date = COALESCE(first_seen_date, date('now')),
		     prev_state = ?
		 WHERE user_id = ? AND character = ?`,
		p.Repetitions, p.Easiness, p.IntervalDays, p.DueDate.UTC().Format("2006-01-02 15:04:05"),
		p.TotalCorrect, p.TotalAttempts, prevState,
		userID, character,
	); err != nil {
		return fmt.Errorf("update component progress: %w", err)
	}
	return nil
}

// componentPrevState is the JSON-serialisable snapshot stored in component_progress.prev_state.
type componentPrevState struct {
	Repetitions   int     `json:"reps"`
	Easiness      float64 `json:"ef"`
	IntervalDays  int     `json:"iv"`
	TotalCorrect  int     `json:"tc"`
	TotalAttempts int     `json:"ta"`
}

// GetComponentPrevState reads the stored pre-answer state for a component.
// Returns nil, nil when no previous state is stored.
func (s *Store) GetComponentPrevState(ctx context.Context, userID int64, character string) (*models.SM2Progress, error) {
	return getComponentPrevState(ctx, s.db, userID, character)
}

func getComponentPrevState(ctx context.Context, q querier, userID int64, character string) (*models.SM2Progress, error) {
	var raw sql.NullString
	err := q.QueryRowContext(ctx,
		`SELECT prev_state FROM component_progress WHERE user_id = ? AND character = ?`,
		userID, character).Scan(&raw)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get component prev state: %w", err)
	}
	if !raw.Valid || raw.String == "" {
		return nil, nil
	}
	var prev componentPrevState
	if err := json.Unmarshal([]byte(raw.String), &prev); err != nil {
		return nil, fmt.Errorf("unmarshal component prev state: %w", err)
	}
	return &models.SM2Progress{
		Repetitions:   prev.Repetitions,
		Easiness:      prev.Easiness,
		IntervalDays:  prev.IntervalDays,
		TotalCorrect:  prev.TotalCorrect,
		TotalAttempts: prev.TotalAttempts,
	}, nil
}

// ComponentListItem is one row in the component list view.
type ComponentListItem struct {
	Character     string  `json:"character"`
	Pinyin        string  `json:"pinyin,omitempty"`
	DefinitionEN  string  `json:"definition_en"`
	DefinitionDE  string  `json:"definition_de"`
	DueDate       string  `json:"due_date"`
	TotalCorrect  int     `json:"total_correct"`
	TotalAttempts int     `json:"total_attempts"`
	Easiness      float64 `json:"easiness"`
	IntervalDays  int     `json:"interval_days"`
	FirstSeenDate *string `json:"first_seen_date,omitempty"`
	IsAlsoWord    bool    `json:"is_also_word,omitempty"`
}

// GetComponentList returns a paginated list of component_progress rows for a user,
// optionally filtered by a search string matched against character or EN definition,
// and optionally restricted to rows with needs_review = 1.
func (s *Store) GetComponentList(ctx context.Context, userID int64, search string, page, perPage int, reviewOnly bool) ([]ComponentListItem, int, error) {
	if page < 1 {
		page = 1
	}
	offset := (page - 1) * perPage

	var args []any
	whereExtra := ""
	if search != "" {
		// Match the definitions the user sees in any language: the user's own
		// override, else the shared default.
		whereExtra += ` AND (cp.character LIKE ? OR EXISTS (
			SELECT 1 FROM hanzi_decomposition_translation t
			WHERE t.character = cp.character
			  AND (t.user_id = cp.user_id OR (t.user_id IS NULL AND NOT EXISTS (
			       SELECT 1 FROM hanzi_decomposition_translation o
			       WHERE o.character = t.character AND o.lang = t.lang AND o.user_id = cp.user_id)))
			  AND LOWER(t.definition) LIKE LOWER(?)))`
		like := "%" + search + "%"
		args = append(args, like, like)
	}
	if reviewOnly {
		whereExtra += " AND cp.needs_review = 1"
	}

	countArgs := append([]any{userID}, args...)
	var total int
	err := s.db.QueryRowContext(ctx, `
		SELECT COUNT(*)
		FROM component_progress cp
		WHERE cp.user_id = ?`+whereExtra,
		countArgs...,
	).Scan(&total)
	if err != nil {
		return nil, 0, fmt.Errorf("count components: %w", err)
	}

	listArgs := append([]any{userID}, args...)
	listArgs = append(listArgs, perPage, offset)
	rows, err := s.db.QueryContext(ctx, `
		SELECT cp.character,
		       COALESCE(hd.pinyin, '') AS pinyin,
		       COALESCE(hdt_en.definition, '') AS def_en,
		       COALESCE(hdt_de.definition, '') AS def_de,
		       date(cp.due_date) AS due_date,
		       cp.total_correct, cp.total_attempts,
		       cp.easiness, cp.interval_days,
		       cp.first_seen_date,
		       w.id IS NOT NULL AS is_also_word
		FROM component_progress cp
		LEFT JOIN hanzi_decomposition hd ON hd.character = cp.character
		LEFT JOIN hanzi_decomposition_translation hdt_en
		       ON hdt_en.character = cp.character AND hdt_en.lang = 'EN'
		      AND (hdt_en.user_id = cp.user_id OR (hdt_en.user_id IS NULL AND NOT EXISTS (
		           SELECT 1 FROM hanzi_decomposition_translation o
		           WHERE o.character = cp.character AND o.lang = 'EN' AND o.user_id = cp.user_id)))
		LEFT JOIN hanzi_decomposition_translation hdt_de
		       ON hdt_de.character = cp.character AND hdt_de.lang = 'DE'
		      AND (hdt_de.user_id = cp.user_id OR (hdt_de.user_id IS NULL AND NOT EXISTS (
		           SELECT 1 FROM hanzi_decomposition_translation o
		           WHERE o.character = cp.character AND o.lang = 'DE' AND o.user_id = cp.user_id)))
		LEFT JOIN words w ON w.text = cp.character AND w.user_id = cp.user_id AND w.language = 'zh'
		WHERE cp.user_id = ?`+whereExtra+`
		ORDER BY cp.due_date ASC
		LIMIT ? OFFSET ?`,
		listArgs...,
	)
	if err != nil {
		return nil, 0, fmt.Errorf("list components: %w", err)
	}
	var items []ComponentListItem
	for rows.Next() {
		var it ComponentListItem
		var rawPinyin string
		var firstSeen sql.NullString
		if err := rows.Scan(
			&it.Character, &rawPinyin, &it.DefinitionEN, &it.DefinitionDE,
			&it.DueDate, &it.TotalCorrect, &it.TotalAttempts,
			&it.Easiness, &it.IntervalDays, &firstSeen, &it.IsAlsoWord,
		); err != nil {
			rows.Close()
			return nil, 0, fmt.Errorf("scan component list: %w", err)
		}
		it.Pinyin = joinPinyinJSON(rawPinyin)
		if firstSeen.Valid {
			it.FirstSeenDate = &firstSeen.String
		}
		items = append(items, it)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("component list rows: %w", err)
	}
	return items, total, nil
}

func joinPinyinJSON(s string) string {
	if s == "" {
		return ""
	}
	var parts []string
	if err := json.Unmarshal([]byte(s), &parts); err != nil {
		return ""
	}
	return strings.Join(parts, " / ")
}

// GetComponentPinyin returns the first pinyin value (e.g. "mù") for a component
// character by reading hanzi_decomposition.pinyin (a JSON array). Returns "" if
// no pinyin is stored.
func (s *Store) GetComponentPinyin(ctx context.Context, character string) string {
	var raw sql.NullString
	_ = s.db.QueryRowContext(ctx,
		`SELECT pinyin FROM hanzi_decomposition WHERE character = ?`, character,
	).Scan(&raw)
	return joinPinyinJSON(raw.String)
}

// GetComponentCountByDueDate returns the number of seen components grouped by
// due date, covering overdue (grouped as today), today, and the next 30 days.
// Unseen components (first_seen_date IS NULL) are excluded.
func (s *Store) GetComponentCountByDueDate(ctx context.Context, userID int64) ([]models.DueDateCount, error) {
	query := `SELECT
		CASE
			WHEN date(cp.due_date) <= date('now') THEN date('now')
			ELSE date(cp.due_date)
		END AS bucket_date,
		COUNT(*) AS cnt
	FROM component_progress cp
	WHERE cp.user_id = ?
	  AND cp.first_seen_date IS NOT NULL
	  AND ` + notAlsoWordSQL + `
	  AND date(cp.due_date) <= date('now', '+30 days')
	GROUP BY bucket_date
	ORDER BY bucket_date`
	rows, err := s.db.QueryContext(ctx, query, userID)
	if err != nil {
		return nil, fmt.Errorf("get component count by due date: %w", err)
	}
	defer rows.Close()
	var result []models.DueDateCount
	for rows.Next() {
		var d models.DueDateCount
		if err := rows.Scan(&d.Date, &d.Count); err != nil {
			return nil, fmt.Errorf("scan component due date count: %w", err)
		}
		result = append(result, d)
	}
	return result, rows.Err()
}

// GetComponentCounts returns the number of components due today and the total
// number of components in training for the given user. dueToday is filtered
// to components with a translation in one of langs (defaulting to EN when
// langs is empty), matching the language filter GetNextComponentCard uses —
// otherwise a component due only in a non-English language would be served
// as a card while being undercounted here (#230, #232).
func (s *Store) GetComponentCounts(ctx context.Context, userID int64, langs []string) (dueToday, total int, err error) {
	if len(langs) == 0 {
		langs = []string{"en"}
	}
	placeholders := make([]string, len(langs))
	langArgs := make([]any, len(langs))
	for i, lang := range langs {
		placeholders[i] = "?"
		langArgs[i] = strings.ToUpper(lang)
	}

	args := append([]any{userID}, langArgs...)
	err = s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM component_progress cp
		 WHERE cp.user_id = ?
		   AND EXISTS (SELECT 1 FROM hanzi_decomposition_translation
		               WHERE character = cp.character AND lang IN (`+strings.Join(placeholders, ",")+`) AND definition != '')
		   AND `+notAlsoWordSQL+`
		   AND cp.due_date < date('now', '+1 day')`,
		args...,
	).Scan(&dueToday)
	if err != nil {
		return 0, 0, fmt.Errorf("get component due count: %w", err)
	}
	err = s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM component_progress cp WHERE cp.user_id = ? AND `+notAlsoWordSQL,
		userID,
	).Scan(&total)
	if err != nil {
		return 0, 0, fmt.Errorf("get component total count: %w", err)
	}
	return dueToday, total, nil
}
