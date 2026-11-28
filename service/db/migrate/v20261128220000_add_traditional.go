package migrate

import (
	"database/sql"
	"fmt"
)

// v20261128220000: the traditional form of a dictionary entry
// (cedict_entries.traditional, filled by import-cedict) and of a zh word
// (words.traditional). On a library reference, NULL means "use the library
// word's form"; a value is the learner's override.
func init() {
	register(migration{
		version: 20261128220000,
		fn: func(db *sql.DB) error {
			for _, table := range []string{"cedict_entries", "words"} {
				var count int
				if err := db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info(?) WHERE name = 'traditional'`, table).Scan(&count); err != nil {
					return fmt.Errorf("check %s.traditional column: %w", table, err)
				}
				if count == 0 {
					if _, err := db.Exec(`ALTER TABLE ` + table + ` ADD COLUMN traditional TEXT`); err != nil {
						return fmt.Errorf("add %s.traditional column: %w", table, err)
					}
				}
			}
			return nil
		},
	})
}
