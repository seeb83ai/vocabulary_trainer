package migrate

// v20261226094236 adds the decompositions that users type in the scene builder.
// Before, a save changed hanzi_decomposition for all users. That table is now
// only the dataset. character has no foreign key: import-hanzi replaces the rows
// of the dataset, and a cascade would delete the edits.
func init() {
	register(migration{
		version: 20261226094236,
		sql: `
CREATE TABLE IF NOT EXISTS user_hanzi_decomposition (
    user_id       INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    character     TEXT NOT NULL,
    decomposition TEXT NOT NULL,
    PRIMARY KEY (user_id, character)
);`,
	})
}
