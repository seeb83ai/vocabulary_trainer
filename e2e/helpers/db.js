/**
 * Direct-SQLite test helper for scenarios the REST API can't drive — e.g.
 * seeding a *prior day's* daily_stats bucket snapshot so a test can assert
 * on today-vs-yesterday comparisons without waiting for real elapsed time.
 * Reads the DB path that global-setup.js wrote to e2e/.state/server.json.
 */
import { DatabaseSync } from 'node:sqlite';
import { readFileSync } from 'node:fs';
import { join } from 'node:path';

function getDbPath() {
  const state = JSON.parse(readFileSync(join('e2e', '.state', 'server.json'), 'utf8'));
  return state.dbPath;
}

/**
 * Insert (or overwrite) yesterday's daily_stats bucket snapshot for the user
 * with the given email. Buckets not passed default to 0.
 * @param {string} email
 * @param {{bucketNew?: number, bucketStruggling?: number, bucketLearning?: number, bucketPracticing?: number, bucketMastered?: number}} [buckets]
 */
export function seedYesterdayBucketSnapshot(email, buckets = {}) {
  const {
    bucketNew = 0,
    bucketStruggling = 0,
    bucketLearning = 0,
    bucketPracticing = 0,
    bucketMastered = 0,
  } = buckets;

  const db = new DatabaseSync(getDbPath());
  try {
    db.exec('PRAGMA busy_timeout = 5000');
    const userRow = db.prepare('SELECT id FROM users WHERE email = ?').get(email);
    if (!userRow) throw new Error(`seedYesterdayBucketSnapshot: no user found for email ${email}`);
    db.prepare(`
      INSERT INTO daily_stats (user_id, date, bucket_new, bucket_struggling, bucket_learning, bucket_practicing, bucket_mastered)
      VALUES (?, date('now', '-1 day'), ?, ?, ?, ?, ?)
      ON CONFLICT(user_id, date) DO UPDATE SET
        bucket_new        = excluded.bucket_new,
        bucket_struggling = excluded.bucket_struggling,
        bucket_learning   = excluded.bucket_learning,
        bucket_practicing = excluded.bucket_practicing,
        bucket_mastered   = excluded.bucket_mastered
    `).run(userRow.id, bucketNew, bucketStruggling, bucketLearning, bucketPracticing, bucketMastered);
  } finally {
    db.close();
  }
}

/**
 * Record yesterday's number of answers and wrong answers, for the accuracy
 * baseline (min. accuracy of the last 3 days).
 * @param {string} email
 * @param {number} attempts
 * @param {number} mistakes
 */
export function seedYesterdayAnswers(email, attempts, mistakes) {
  const db = new DatabaseSync(getDbPath());
  try {
    db.exec('PRAGMA busy_timeout = 5000');
    const res = db.prepare(`
      INSERT INTO daily_stats (user_id, date, attempts, mistakes)
      SELECT id, date('now', '-1 day'), ?, ? FROM users WHERE email = ?
    `).run(attempts, mistakes, email);
    if (res.changes !== 1) throw new Error(`seedYesterdayAnswers: no user found for email ${email}`);
  } finally {
    db.close();
  }
}

/**
 * Move the due date of the user's zh word.
 * @param {string} email
 * @param {string} zhText
 * @param {string} offset SQLite datetime modifier, for example '+2 days'
 */
export function setWordDue(email, zhText, offset) {
  const db = new DatabaseSync(getDbPath());
  try {
    db.exec('PRAGMA busy_timeout = 5000');
    const res = db.prepare(`
      UPDATE sm2_progress SET due_date = datetime('now', ?)
      WHERE word_id = ${WORD_ID_BY_EMAIL_AND_TEXT}
    `).run(offset, email, zhText);
    if (res.changes !== 1) throw new Error(`setWordDue: no word ${zhText} for ${email}`);
  } finally {
    db.close();
  }
}

const WORD_ID_BY_EMAIL_AND_TEXT = `(SELECT w.id FROM words w JOIN users u ON u.id = w.user_id
  WHERE u.email = ? AND w.text = ? AND w.language = 'zh')`;

/**
 * Turn the zh word into a review word: it left the New bucket, is due now,
 * was last answered yesterday and failed its last `consecutiveLapses` reviews.
 * The next wrong answer in the main quiz is then lapse number consecutiveLapses+1.
 * @param {string} email
 * @param {string} zhText
 * @param {number} consecutiveLapses
 * @param {number} [totalCorrect]
 * @param {number} [totalAttempts]
 */
export function seedReviewWord(email, zhText, consecutiveLapses, totalCorrect = 2, totalAttempts = 6) {
  const db = new DatabaseSync(getDbPath());
  try {
    db.exec('PRAGMA busy_timeout = 5000');
    const res = db.prepare(`
      UPDATE sm2_progress SET learning_new_word = 0, repetitions = 2, interval_days = 3, total_attempts = ?,
        total_correct = ?, first_seen_at = datetime('now', '-10 days'), last_attempt_at = datetime('now', '-1 day'),
        due_date = datetime('now', '-1 hour'), lapses = ?, consecutive_lapses = ?
      WHERE word_id = ${WORD_ID_BY_EMAIL_AND_TEXT}
    `).run(totalAttempts, totalCorrect, consecutiveLapses, consecutiveLapses, email, zhText);
    if (res.changes !== 1) throw new Error(`seedReviewWord: no word ${zhText} for ${email}`);
  } finally {
    db.close();
  }
}

/**
 * Read the SM-2 progress row of the user's zh word.
 * @param {string} email
 * @param {string} zhText
 * @returns {{first_seen_at: string|null, lapses: number, consecutive_lapses: number}}
 */
export function getWordProgress(email, zhText) {
  const db = new DatabaseSync(getDbPath());
  try {
    db.exec('PRAGMA busy_timeout = 5000');
    return /** @type {any} */ (db.prepare(`
      SELECT first_seen_at, lapses, consecutive_lapses FROM sm2_progress
      WHERE word_id = ${WORD_ID_BY_EMAIL_AND_TEXT}
    `).get(email, zhText));
  } finally {
    db.close();
  }
}

/**
 * Read today's answer-bucket counters of the user's zh word.
 * @param {string} email
 * @param {string} zhText
 * @returns {Record<string, {attempts: number, errors: number}>}
 */
export function getTodayAnswerBuckets(email, zhText) {
  const db = new DatabaseSync(getDbPath());
  try {
    db.exec('PRAGMA busy_timeout = 5000');
    const rows = db.prepare(`
      SELECT bucket, attempts, errors FROM answer_stats_daily
      WHERE day = date('now') AND word_id = ${WORD_ID_BY_EMAIL_AND_TEXT}
    `).all(email, zhText);
    return Object.fromEntries(rows.map(r => [r.bucket, { attempts: Number(r.attempts), errors: Number(r.errors) }]));
  } finally {
    db.close();
  }
}

/**
 * Make the user's zh word due now, so it comes back as the next card without
 * waiting for the wrong-answer retry delay.
 * @param {string} email
 * @param {string} zhText
 */
export function makeWordDueNow(email, zhText) {
  const db = new DatabaseSync(getDbPath());
  try {
    db.exec('PRAGMA busy_timeout = 5000');
    const res = db.prepare(`
      UPDATE sm2_progress SET due_date = datetime('now', '-1 minute')
      WHERE word_id = ${WORD_ID_BY_EMAIL_AND_TEXT}
    `).run(email, zhText);
    if (res.changes !== 1) throw new Error(`makeWordDueNow: no word ${zhText} for ${email}`);
  } finally {
    db.close();
  }
}

/**
 * Read the due date of the user's zh word, as SQLite stores it (UTC).
 * @param {string} email
 * @param {string} zhText
 * @returns {string}
 */
export function getWordDueDate(email, zhText) {
  const db = new DatabaseSync(getDbPath());
  try {
    db.exec('PRAGMA busy_timeout = 5000');
    const row = /** @type {any} */ (db.prepare(`
      SELECT due_date FROM sm2_progress WHERE word_id = ${WORD_ID_BY_EMAIL_AND_TEXT}
    `).get(email, zhText));
    return row.due_date;
  } finally {
    db.close();
  }
}

/**
 * Give the user a component that is due now, with an English definition, so
 * the Train page can serve and check it. hanzi_decomposition is shared by all
 * users; the rows are only inserted when missing.
 * @param {string} email
 * @param {string} character
 * @param {string} definition
 * @param {string} [dueOffset] SQLite datetime modifier for the due date
 */
export function seedDueComponent(email, character, definition, dueOffset = '-1 minute') {
  const db = new DatabaseSync(getDbPath());
  try {
    db.exec('PRAGMA busy_timeout = 5000');
    const userRow = db.prepare('SELECT id FROM users WHERE email = ?').get(email);
    if (!userRow) throw new Error(`seedDueComponent: no user found for email ${email}`);
    db.prepare('INSERT OR IGNORE INTO hanzi_decomposition (character, definition) VALUES (?, ?)').run(character, definition);
    db.prepare(`INSERT INTO hanzi_decomposition_translation (character, lang, definition)
      SELECT ?, 'EN', ? WHERE NOT EXISTS (
        SELECT 1 FROM hanzi_decomposition_translation WHERE character = ? AND lang = 'EN' AND user_id IS NULL)`)
      .run(character, definition, character);
    db.prepare(`INSERT OR REPLACE INTO component_progress (user_id, character, due_date)
      VALUES (?, ?, datetime('now', ?))`).run(userRow.id, character, dueOffset);
  } finally {
    db.close();
  }
}

/**
 * Add a character to the hanzi decomposition data, as import-hanzi and
 * fill-hanzi-translations would.
 * @param {string} character
 * @param {{en: string, de?: string, pinyin?: string, decomposition?: string}} data
 */
export function seedHanzi(character, { en, de, pinyin, decomposition }) {
  const db = new DatabaseSync(getDbPath());
  try {
    db.exec('PRAGMA busy_timeout = 5000');
    db.prepare('INSERT INTO hanzi_decomposition (character, definition, pinyin, decomposition) VALUES (?, ?, ?, ?)')
      .run(character, en, pinyin ? JSON.stringify([pinyin]) : null, decomposition || null);
    const insert = db.prepare('INSERT INTO hanzi_decomposition_translation (character, lang, definition) VALUES (?, ?, ?)');
    insert.run(character, 'EN', en);
    if (de) insert.run(character, 'DE', de);
  } finally {
    db.close();
  }
}

/**
 * Add a dictionary entry (cedict_entries), as import-cedict would.
 * @param {string} simplified
 * @param {string} lang 'en' or 'de'
 * @param {string} pinyin
 * @param {string} definition
 */
export function seedCedictEntry(simplified, lang, pinyin, definition) {
  const db = new DatabaseSync(getDbPath());
  try {
    db.exec('PRAGMA busy_timeout = 5000');
    db.prepare('INSERT INTO cedict_entries (simplified, lang, pinyin, definition) VALUES (?, ?, ?, ?)')
      .run(simplified, lang, pinyin, definition);
  } finally {
    db.close();
  }
}

/**
 * Give the user blank mnemonic library rows for one syllable (actor, location,
 * tone room). The migrations create these rows only for user 2.
 * @param {string} email
 * @param {{initial: string, category: string, final: string, tone: number}} syllable
 */
export function seedBlankMnemonicLibrary(email, { initial, category, final, tone }) {
  const db = new DatabaseSync(getDbPath());
  try {
    db.exec('PRAGMA busy_timeout = 5000');
    const userRow = db.prepare('SELECT id FROM users WHERE email = ?').get(email);
    if (!userRow) throw new Error(`seedBlankMnemonicLibrary: no user found for email ${email}`);
    db.prepare('INSERT INTO hmm_actors (user_id, initial, category) VALUES (?, ?, ?)').run(userRow.id, initial, category);
    db.prepare('INSERT INTO hmm_locations (user_id, final_key) VALUES (?, ?)').run(userRow.id, final);
    db.prepare('INSERT INTO hmm_tone_rooms (user_id, tone) VALUES (?, ?)').run(userRow.id, tone);
  } finally {
    db.close();
  }
}
