package migrate

// v20261202100000: generated reading texts (texts, text_sentences,
// text_words) and their background jobs (text_jobs).
func init() {
	register(migration{
		version: 20261202100000,
		sql: `
CREATE TABLE IF NOT EXISTS texts (
	id                 INTEGER PRIMARY KEY AUTOINCREMENT,
	user_id            INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	title              TEXT NOT NULL DEFAULT '',
	title_translations TEXT NOT NULL DEFAULT '{}',
	topic              TEXT NOT NULL DEFAULT '',
	format             TEXT NOT NULL DEFAULT 'story',
	length             TEXT NOT NULL DEFAULT 'short',
	focus              TEXT NOT NULL DEFAULT 'all',
	tags               TEXT NOT NULL DEFAULT '[]',
	even               INTEGER NOT NULL DEFAULT 1,
	langs              TEXT NOT NULL DEFAULT '[]',
	status             TEXT NOT NULL DEFAULT 'generating',
	error              TEXT NOT NULL DEFAULT '',
	read_count         INTEGER NOT NULL DEFAULT 0,
	last_read_at       DATETIME,
	created_at         DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_texts_user ON texts(user_id, created_at);
CREATE TABLE IF NOT EXISTS text_sentences (
	text_id      INTEGER NOT NULL REFERENCES texts(id) ON DELETE CASCADE,
	pos          INTEGER NOT NULL,
	speaker      TEXT NOT NULL DEFAULT '',
	zh           TEXT NOT NULL,
	translations TEXT NOT NULL DEFAULT '{}',
	segments     TEXT NOT NULL DEFAULT '[]',
	audio        TEXT NOT NULL DEFAULT 'pending',
	PRIMARY KEY (text_id, pos)
);
CREATE TABLE IF NOT EXISTS text_words (
	text_id INTEGER NOT NULL REFERENCES texts(id) ON DELETE CASCADE,
	word_id INTEGER NOT NULL,
	PRIMARY KEY (text_id, word_id)
);
CREATE INDEX IF NOT EXISTS idx_text_words_word ON text_words(word_id);
CREATE TABLE IF NOT EXISTS text_jobs (
	id          INTEGER PRIMARY KEY AUTOINCREMENT,
	text_id     INTEGER NOT NULL REFERENCES texts(id) ON DELETE CASCADE,
	kind        TEXT NOT NULL,
	pos         INTEGER NOT NULL DEFAULT 0,
	attempts    INTEGER NOT NULL DEFAULT 0,
	next_run_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_text_jobs_kind ON text_jobs(kind, next_run_at);
`,
	})
}
