package migrate

import (
	"database/sql"
	"fmt"
)

// v20261202100100: user_settings.text_pinyin_mode and text_translation_mode —
// how the reader of reading texts shows pinyin and translations (on, off or
// tap to reveal per sentence).
func init() {
	register(migration{
		version: 20261202100100,
		fn: func(db *sql.DB) error {
			for _, col := range []string{"text_pinyin_mode", "text_translation_mode"} {
				var count int
				if err := db.QueryRow(
					`SELECT COUNT(*) FROM pragma_table_info('user_settings') WHERE name = ?`, col,
				).Scan(&count); err != nil {
					return fmt.Errorf("check %s column: %w", col, err)
				}
				if count == 0 {
					if _, err := db.Exec(`ALTER TABLE user_settings ADD COLUMN ` + col + ` TEXT NOT NULL DEFAULT 'tap'`); err != nil {
						return fmt.Errorf("add %s column: %w", col, err)
					}
				}
			}
			return nil
		},
	})
}
