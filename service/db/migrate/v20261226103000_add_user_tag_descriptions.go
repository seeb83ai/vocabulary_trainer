package migrate

// v20261226103000 moves the descriptions that learners write for their tags
// out of tags, whose rows all users share. A shared text goes to every learner
// who has the tag, because all of them saw it. Descriptions of library lists
// stay on the tag row, and importable has a meaning only there.
func init() {
	register(migration{
		version: 20261226103000,
		sql: `
CREATE TABLE IF NOT EXISTS user_tag_descriptions (
	user_id     INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	tag_id      INTEGER NOT NULL REFERENCES tags(id) ON DELETE CASCADE,
	description TEXT NOT NULL,
	PRIMARY KEY (user_id, tag_id)
);

INSERT OR IGNORE INTO user_tag_descriptions (user_id, tag_id, description)
SELECT DISTINCT w.user_id, tg.id, tg.description
FROM tags tg
JOIN word_tags wt ON wt.tag_id = tg.id
JOIN words w ON w.id = wt.word_id
WHERE tg.description != ''
  AND NOT EXISTS (SELECT 1 FROM word_tags lt JOIN words l ON l.id = lt.word_id
                  WHERE lt.tag_id = tg.id AND l.user_id = 1);

UPDATE tags SET description = '', importable = 1
WHERE NOT EXISTS (SELECT 1 FROM word_tags lt JOIN words l ON l.id = lt.word_id
                  WHERE lt.tag_id = tags.id AND l.user_id = 1);`,
	})
}
