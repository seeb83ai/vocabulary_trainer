package migrate

import "testing"

// Issue #715: names from the scene builder had no progress row.
func TestRepairMissingHMMProgress(t *testing.T) {
	db := openRawDB(t)
	migrateUpTo(t, db, 20261225224800-1)

	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.Exec(query, args...); err != nil {
			t.Fatalf("%s: %v", query, err)
		}
	}
	exec(`INSERT OR IGNORE INTO users (id, email, password_hash) VALUES (2, 'a@x', ''), (3, 'b@x', '')`)
	// The migrations seed names and rows for user 2. Start without them.
	for _, table := range []string{"hmm_actors", "hmm_locations", "hmm_tone_rooms", "hmm_props", "hmm_progress"} {
		exec(`DELETE FROM ` + table)
	}
	for _, userID := range []int64{2, 3} {
		exec(`INSERT INTO hmm_actors (user_id, initial, category, actor_name) VALUES
			(?, 'b', 'male', 'Bruce Lee'), (?, 'p', 'male', ''), (?, 'g', 'male', '  ')`, userID, userID, userID)
		exec(`INSERT INTO hmm_locations (user_id, final_key, location_name) VALUES (?, 'an', 'Grand Canyon'), (?, 'a', '')`, userID, userID)
		exec(`INSERT INTO hmm_tone_rooms (user_id, tone, room_name) VALUES (?, 1, 'Entrance'), (?, 2, '')`, userID, userID)
		exec(`INSERT INTO hmm_props (user_id, radical, prop_name) VALUES (?, '王', 'crown'), (?, '木', '')`, userID, userID)
	}
	// User 2 trained the actor before.
	exec(`INSERT INTO hmm_progress (user_id, entity_type, entity_key, repetitions, easiness, interval_days, due_date,
			total_correct, total_attempts, learning, streak_bonus, first_seen_date)
		VALUES (2, 'actor', 'b', 3, 2.1, 7, '2030-01-02 03:04:05', 4, 5, 0, 1, '2020-01-01')`)
	// A name of a user who was deleted without foreign keys (sqlite3 shell).
	exec(`PRAGMA foreign_keys = OFF`)
	exec(`INSERT INTO hmm_props (user_id, radical, prop_name) VALUES (99, '王', 'crown')`)
	exec(`PRAGMA foreign_keys = ON`)

	if err := Migrate(db); err != nil {
		t.Fatalf("Migrate: %v", err)
	}

	type row struct {
		userID     int64
		typ, key   string
		reps, ivl  int
		easiness   float64
		correct    int
		attempts   int
		learning   int
		bonus      int
		due, today bool
	}
	repaired := func(userID int64, typ, key string) row {
		return row{userID: userID, typ: typ, key: key, ivl: 1, easiness: 2.5, learning: 1, due: true, today: true}
	}
	want := []row{
		{userID: 2, typ: "actor", key: "b", reps: 3, ivl: 7, easiness: 2.1, correct: 4, attempts: 5, bonus: 1},
		repaired(2, "location", "an"),
		repaired(2, "prop", "王"),
		repaired(2, "tone_room", "1"),
		repaired(3, "actor", "b"),
		repaired(3, "location", "an"),
		repaired(3, "prop", "王"),
		repaired(3, "tone_room", "1"),
	}
	rows, err := db.Query(`SELECT user_id, entity_type, entity_key, repetitions, interval_days, easiness,
			total_correct, total_attempts, learning, streak_bonus,
			due_date <= CURRENT_TIMESTAMP, first_seen_date = date('now')
		FROM hmm_progress ORDER BY user_id, entity_type, entity_key`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got []row
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.userID, &r.typ, &r.key, &r.reps, &r.ivl, &r.easiness,
			&r.correct, &r.attempts, &r.learning, &r.bonus, &r.due, &r.today); err != nil {
			t.Fatal(err)
		}
		got = append(got, r)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if len(got) != len(want) {
		t.Fatalf("got %d rows, want %d: %+v", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("row %d = %+v, want %+v", i, got[i], want[i])
		}
	}
}
