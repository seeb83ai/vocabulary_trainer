package migrate

import "testing"

// A description that a learner wrote was on the tag row, which all users share.
func TestMoveTagDescriptionsToUsers(t *testing.T) {
	db := openRawDB(t)
	migrateUpTo(t, db, 20261226103000-1)

	exec := func(query string) {
		t.Helper()
		if _, err := db.Exec(query); err != nil {
			t.Fatalf("%s: %v", query, err)
		}
	}
	exec(`INSERT OR IGNORE INTO users (id, email, password_hash) VALUES (1, 'lib@x', ''), (2, 'a@x', ''), (3, 'b@x', '')`)
	exec(`DELETE FROM word_tags`)
	exec(`DELETE FROM tags`)
	exec(`INSERT INTO words (id, user_id, text, language) VALUES (9001, 1, '甲', 'zh'), (9002, 2, '甲', 'zh'), (9003, 3, '甲', 'zh'), (9004, 2, '乙', 'zh')`)
	exec(`INSERT INTO tags (id, name, description, importable) VALUES
		(91, 'hsk3-1', 'HSK 3.0 level 1', 0), (92, 'travel', 'shared text', 0), (93, 'mine', 'my text', 1), (94, 'plain', '', 0)`)
	exec(`INSERT INTO word_tags (word_id, tag_id) VALUES
		(9001, 91), (9002, 91), (9002, 92), (9003, 92), (9002, 93), (9004, 93), (9003, 94)`)

	if err := Migrate(db); err != nil {
		t.Fatalf("Migrate: %v", err)
	}

	read := func(query string) string {
		t.Helper()
		var got string
		if err := db.QueryRow(query).Scan(&got); err != nil {
			t.Fatalf("%s: %v", query, err)
		}
		return got
	}
	// A library tag stays as it is. The other tags lose the shared text and
	// the flag, and every learner who saw the text keeps it.
	if got, want := read(`SELECT group_concat(name || '=' || description || '/' || importable, ', ') FROM (SELECT * FROM tags ORDER BY id)`),
		"hsk3-1=HSK 3.0 level 1/0, travel=/1, mine=/1, plain=/1"; got != want {
		t.Errorf("tags = %s, want %s", got, want)
	}
	if got, want := read(`SELECT group_concat(user_id || ':' || tag_id || '=' || description, ', ') FROM (SELECT * FROM user_tag_descriptions ORDER BY tag_id, user_id)`),
		"2:92=shared text, 3:92=shared text, 2:93=my text"; got != want {
		t.Errorf("descriptions = %s, want %s", got, want)
	}
}
