package db

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"sync"
	"time"
	"vocabulary_trainer/models"

	_ "modernc.org/sqlite"
)

type Store struct {
	db                 *sql.DB
	DefaultMaxNewWords int // used as initial value when creating user_settings rows

	// settingsCache is a short-TTL per-user cache of GetUserSettings results so
	// the hot quiz path (Next + Answer in one round) reads settings from the DB
	// once rather than on every request. Invalidated on any settings write.
	settingsMu    sync.Mutex
	settingsCache map[int64]settingsCacheEntry

	// capResets holds, per user, today's reset of the daily new-word cap (see
	// ResetNewWordCap). In memory only, see ADR-0004.
	capResetsMu sync.Mutex
	capResets   map[int64]capReset

	// componentInitWG tracks the background work of EnterTrainingAsync.
	componentInitWG sync.WaitGroup
}

type settingsCacheEntry struct {
	settings *models.UserSettings
	expires  time.Time
}

// settingsCacheTTL bounds how long a stale settings snapshot may be served.
const settingsCacheTTL = 5 * time.Second

func (s *Store) invalidateSettingsCache(userID int64) {
	s.settingsMu.Lock()
	delete(s.settingsCache, userID)
	s.settingsMu.Unlock()
}

// Open opens (or creates) the SQLite database at the given path and runs schema migrations.
func Open(path string) (*Store, error) {
	dsn := fmt.Sprintf("file:%s?_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)&_pragma=foreign_keys(ON)", path)
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open db: %w", err)
	}
	db.SetMaxOpenConns(1)
	if err := db.Ping(); err != nil {
		return nil, fmt.Errorf("ping db: %w", err)
	}
	if err := Migrate(db); err != nil {
		return nil, fmt.Errorf("migrate: %w", err)
	}
	return &Store{db: db}, nil
}

func (s *Store) Close() error {
	return s.db.Close()
}

// ExecForTest executes a raw SQL statement. Only for use in tests.
func (s *Store) ExecForTest(query string, args ...any) (sql.Result, error) {
	return s.db.Exec(query, args...)
}

// QueryForTest returns the rows of a query, each as one string. Only for use
// in tests.
func (s *Store) QueryForTest(query string, args ...any) ([]string, error) {
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	var out []string
	for rows.Next() {
		vals, ptrs := make([]any, len(cols)), make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return nil, err
		}
		out = append(out, fmt.Sprint(vals...))
	}
	return out, rows.Err()
}

// GetAnswerTimestampsForTest reads sm2_progress.last_attempt_at/last_wrong_at
// for a word. Only for use in tests (e.g. to assert a match-game answer does
// NOT touch these match-game repeat-avoidance timestamps, issue #449).
func (s *Store) GetAnswerTimestampsForTest(ctx context.Context, wordID int64) (attemptAt, wrongAt sql.NullString, err error) {
	err = s.db.QueryRowContext(ctx,
		`SELECT last_attempt_at, last_wrong_at FROM sm2_progress WHERE word_id = ?`, wordID,
	).Scan(&attemptAt, &wrongAt)
	return
}

// OpenMigratedTemplate creates a fresh SQLite database file at path with all
// schema migrations applied, using the default journal mode (not WAL) so the
// resulting file is self-contained and safe to copy byte-for-byte. Only for
// use in tests: build one template per test binary and copy it per test
// instead of re-running all migrations for every test.
func OpenMigratedTemplate(path string) error {
	database, err := sql.Open("sqlite", fmt.Sprintf("file:%s?_pragma=foreign_keys(ON)", path))
	if err != nil {
		return fmt.Errorf("open template db: %w", err)
	}
	defer database.Close()
	if err := database.Ping(); err != nil {
		return fmt.Errorf("ping template db: %w", err)
	}
	return Migrate(database)
}

// ParseDateTime parses SQLite datetime strings into time.Time.
// SQLite stores datetimes as "2006-01-02 15:04:05" or RFC3339; handle both.
func ParseDateTime(s string) time.Time {
	return parseDateTime(s)
}

// parseDateTime is the package-internal implementation.
func parseDateTime(s string) time.Time {
	for _, layout := range []string{
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02 15:04:05.000000000",
		"2006-01-02 15:04:05",
		"2006-01-02T15:04:05",
	} {
		if t, err := time.ParseInLocation(layout, s, time.UTC); err == nil {
			return t
		}
	}
	return time.Time{}
}

// upsertWord inserts a word for the given user if it doesn't exist and returns its ID.
func upsertWord(ctx context.Context, tx *sql.Tx, text, lang string, pinyin *string, userID int64) (int64, error) {
	text = strings.TrimSpace(text)
	if _, err := tx.ExecContext(ctx,
		`INSERT OR IGNORE INTO words (text, language, pinyin, user_id) VALUES (?, ?, ?, ?)`,
		text, lang, pinyin, userID); err != nil {
		return 0, fmt.Errorf("upsert word: %w", err)
	}
	var id int64
	if err := tx.QueryRowContext(ctx,
		`SELECT id FROM words WHERE text = ? AND language = ? AND user_id = ?`, text, lang, userID).Scan(&id); err != nil {
		return 0, fmt.Errorf("get word id: %w", err)
	}
	return id, nil
}

// initSM2 inserts a sm2_progress row for wordID if one doesn't exist yet.
func initSM2(ctx context.Context, tx *sql.Tx, wordID int64) error {
	_, err := tx.ExecContext(ctx,
		`INSERT OR IGNORE INTO sm2_progress (word_id) VALUES (?)`, wordID)
	if err != nil {
		return fmt.Errorf("init sm2: %w", err)
	}
	return nil
}
