package migrate

// v20261225224800 creates the missing hmm_progress rows of named mnemonic
// library entries (issue #715). The scene builder saved these names without a
// row, so the training never asked for them. Like v19, the new rows are due
// now. Existing rows do not change. Names without a user are skipped, because
// the foreign key of hmm_progress would stop the migration.
func init() {
	register(migration{
		version: 20261225224800,
		sql: `
INSERT OR IGNORE INTO hmm_progress (user_id, entity_type, entity_key, first_seen_date)
SELECT user_id, 'actor', initial, date('now') FROM hmm_actors
WHERE TRIM(actor_name) != '' AND user_id IN (SELECT id FROM users);

INSERT OR IGNORE INTO hmm_progress (user_id, entity_type, entity_key, first_seen_date)
SELECT user_id, 'location', final_key, date('now') FROM hmm_locations
WHERE TRIM(location_name) != '' AND user_id IN (SELECT id FROM users);

INSERT OR IGNORE INTO hmm_progress (user_id, entity_type, entity_key, first_seen_date)
SELECT user_id, 'tone_room', CAST(tone AS TEXT), date('now') FROM hmm_tone_rooms
WHERE TRIM(room_name) != '' AND user_id IN (SELECT id FROM users);

INSERT OR IGNORE INTO hmm_progress (user_id, entity_type, entity_key, first_seen_date)
SELECT user_id, 'prop', radical, date('now') FROM hmm_props
WHERE TRIM(prop_name) != '' AND user_id IN (SELECT id FROM users);`,
	})
}
