package migrate

import (
	"database/sql"
	"fmt"
)

// v20261129090000: user_settings.show_traditional — show the traditional
// form of a word as a small hint during training; off by default.
func init() {
	register(migration{
		version: 20261129090000,
		fn: func(db *sql.DB) error {
			var count int
			if err := db.QueryRow(
				`SELECT COUNT(*) FROM pragma_table_info('user_settings') WHERE name = 'show_traditional'`,
			).Scan(&count); err != nil {
				return fmt.Errorf("check show_traditional column: %w", err)
			}
			if count == 0 {
				if _, err := db.Exec(
					`ALTER TABLE user_settings ADD COLUMN show_traditional INTEGER NOT NULL DEFAULT 0`,
				); err != nil {
					return fmt.Errorf("add show_traditional column: %w", err)
				}
			}
			return nil
		},
	})
}
