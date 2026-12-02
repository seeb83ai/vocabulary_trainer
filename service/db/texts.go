package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"
	"vocabulary_trainer/models"
)

// Text job kinds: one generate job per text, one tts job per sentence.
const (
	textJobGenerate = "generate"
	textJobTTS      = "tts"
)

// Sort options for ListTexts.
const (
	TextSortNewest    = "newest"
	TextSortLeastRead = "least_read" // never read first, then read longest ago
)

// TextListOptions filters and sorts ListTexts. Empty fields mean no filter.
type TextListOptions struct {
	Sort  string
	Tag   string
	Focus string
}

// TextJob is a queued generate or tts job. Zh is the sentence text (tts only).
type TextJob struct {
	ID       int64
	TextID   int64
	UserID   int64
	Pos      int
	Zh       string
	Attempts int
}

const textColumns = `t.id, t.user_id, t.title, t.title_translations, t.topic, t.format, t.length, t.focus, t.tags, t.even, t.langs,
	t.status, t.error, t.read_count, t.last_read_at, t.created_at,
	(SELECT COUNT(*) FROM text_sentences ts WHERE ts.text_id = t.id),
	(SELECT COUNT(*) FROM text_sentences ts WHERE ts.text_id = t.id AND ts.audio = 'ready')`

func scanText(row interface{ Scan(...any) error }) (*models.Text, error) {
	var t models.Text
	var titleTr, tags, langs, createdAt string
	var lastRead sql.NullString
	if err := row.Scan(&t.ID, &t.UserID, &t.Title, &titleTr, &t.Topic, &t.Format, &t.Length, &t.Focus, &tags, &t.Even, &langs,
		&t.Status, &t.Error, &t.ReadCount, &lastRead, &createdAt, &t.SentenceCount, &t.AudioCount); err != nil {
		return nil, err
	}
	if err := json.Unmarshal([]byte(titleTr), &t.TitleTranslations); err != nil {
		return nil, fmt.Errorf("decode title_translations: %w", err)
	}
	if err := json.Unmarshal([]byte(tags), &t.Tags); err != nil {
		return nil, fmt.Errorf("decode tags: %w", err)
	}
	if err := json.Unmarshal([]byte(langs), &t.Langs); err != nil {
		return nil, fmt.Errorf("decode langs: %w", err)
	}
	if lastRead.Valid {
		at := parseDateTime(lastRead.String)
		t.LastReadAt = &at
	}
	t.CreatedAt = parseDateTime(createdAt)
	return &t, nil
}

func jsonOf(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// CreateText stores a new text of userID in state generating, with the
// generation options of spec, and queues its generate job.
func (s *Store) CreateText(ctx context.Context, userID int64, spec models.Text) (int64, error) {
	if spec.Tags == nil {
		spec.Tags = []string{}
	}
	if spec.Langs == nil {
		spec.Langs = []string{}
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx,
		`INSERT INTO texts (user_id, topic, format, length, focus, tags, even, langs, status)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, 'generating')`,
		userID, spec.Topic, spec.Format, spec.Length, spec.Focus, jsonOf(spec.Tags), spec.Even, jsonOf(spec.Langs))
	if err != nil {
		return 0, fmt.Errorf("create text: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO text_jobs (text_id, kind) VALUES (?, 'generate')`, id); err != nil {
		return 0, fmt.Errorf("queue text job: %w", err)
	}
	return id, tx.Commit()
}

// GetText returns the text with its sentences if it belongs to userID, or nil.
// A segment whose word the learner deleted since is returned as unknown.
func (s *Store) GetText(ctx context.Context, userID, id int64) (*models.Text, error) {
	t, err := scanText(s.db.QueryRowContext(ctx,
		`SELECT `+textColumns+` FROM texts t WHERE t.id = ? AND t.user_id = ?`, id, userID))
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get text: %w", err)
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT pos, speaker, zh, translations, segments, audio FROM text_sentences WHERE text_id = ? ORDER BY pos`, id)
	if err != nil {
		return nil, fmt.Errorf("get text sentences: %w", err)
	}
	var wordIDs []any
	for rows.Next() {
		var ts models.TextSentence
		var tr, segs string
		if err := rows.Scan(&ts.Pos, &ts.Speaker, &ts.Zh, &tr, &segs, &ts.Audio); err != nil {
			rows.Close()
			return nil, err
		}
		if err := json.Unmarshal([]byte(tr), &ts.Translations); err != nil {
			rows.Close()
			return nil, fmt.Errorf("decode translations: %w", err)
		}
		if err := json.Unmarshal([]byte(segs), &ts.Segments); err != nil {
			rows.Close()
			return nil, fmt.Errorf("decode segments: %w", err)
		}
		for _, seg := range ts.Segments {
			if seg.WordID != 0 {
				wordIDs = append(wordIDs, seg.WordID)
			}
		}
		t.Sentences = append(t.Sentences, ts)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	existing, err := s.existingWordIDs(ctx, userID, wordIDs)
	if err != nil {
		return nil, err
	}
	for i := range t.Sentences {
		for j := range t.Sentences[i].Segments {
			seg := &t.Sentences[i].Segments[j]
			if seg.WordID != 0 && !existing[seg.WordID] {
				seg.WordID = 0
				seg.Kind = models.TextSegmentUnknown
			}
		}
	}
	return t, nil
}

// existingWordIDs returns which of ids are words of userID.
func (s *Store) existingWordIDs(ctx context.Context, userID int64, ids []any) (map[int64]bool, error) {
	out := map[int64]bool{}
	for start := 0; start < len(ids); start += lookupBatchChunk {
		chunk := ids[start:min(start+lookupBatchChunk, len(ids))]
		args := append([]any{userID}, chunk...)
		rows, err := s.db.QueryContext(ctx,
			`SELECT id FROM words WHERE user_id = ? AND id IN (?`+strings.Repeat(",?", len(chunk)-1)+`)`, args...)
		if err != nil {
			return nil, fmt.Errorf("check text words: %w", err)
		}
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return nil, err
			}
			out[id] = true
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

// ListTexts returns userID's texts without sentences, newest first or (with
// TextSortLeastRead) never read first, then read longest ago.
func (s *Store) ListTexts(ctx context.Context, userID int64, opts TextListOptions) ([]models.Text, error) {
	where := `t.user_id = ?`
	args := []any{userID}
	if opts.Focus != "" {
		where += ` AND t.focus = ?`
		args = append(args, opts.Focus)
	}
	if opts.Tag != "" {
		where += ` AND EXISTS (SELECT 1 FROM json_each(t.tags) WHERE json_each.value = ?)`
		args = append(args, opts.Tag)
	}
	order := `t.created_at DESC, t.id DESC`
	if opts.Sort == TextSortLeastRead {
		order = `t.last_read_at IS NOT NULL, t.last_read_at, t.id`
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+textColumns+` FROM texts t WHERE `+where+` ORDER BY `+order, args...)
	if err != nil {
		return nil, fmt.Errorf("list texts: %w", err)
	}
	defer rows.Close()
	out := []models.Text{}
	for rows.Next() {
		t, err := scanText(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *t)
	}
	return out, rows.Err()
}

// DeleteText deletes the text of userID with its sentences, words and jobs
// (ON DELETE CASCADE). It reports false when there is no such text.
func (s *Store) DeleteText(ctx context.Context, userID, id int64) (bool, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM texts WHERE id = ? AND user_id = ?`, id, userID)
	if err != nil {
		return false, fmt.Errorf("delete text: %w", err)
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// SaveTextResult stores the generated title and sentences of a text, the
// known words it uses, sets the state to audio and replaces the generate job
// with one tts job per sentence.
func (s *Store) SaveTextResult(ctx context.Context, textID int64, title string, titleTr map[string]string, sentences []models.TextSentence, wordIDs []int64) error {
	if titleTr == nil {
		titleTr = map[string]string{}
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx,
		`UPDATE texts SET title = ?, title_translations = ?, status = 'audio', error = '' WHERE id = ?`,
		title, jsonOf(titleTr), textID); err != nil {
		return fmt.Errorf("save text: %w", err)
	}
	for _, q := range []string{`DELETE FROM text_sentences WHERE text_id = ?`, `DELETE FROM text_words WHERE text_id = ?`, `DELETE FROM text_jobs WHERE text_id = ?`} {
		if _, err := tx.ExecContext(ctx, q, textID); err != nil {
			return fmt.Errorf("clear text rows: %w", err)
		}
	}
	for pos, ts := range sentences {
		if ts.Translations == nil {
			ts.Translations = map[string]string{}
		}
		if ts.Segments == nil {
			ts.Segments = []models.TextSegment{}
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO text_sentences (text_id, pos, speaker, zh, translations, segments) VALUES (?, ?, ?, ?, ?, ?)`,
			textID, pos, ts.Speaker, ts.Zh, jsonOf(ts.Translations), jsonOf(ts.Segments)); err != nil {
			return fmt.Errorf("save text sentence: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO text_jobs (text_id, kind, pos) VALUES (?, 'tts', ?)`, textID, pos); err != nil {
			return fmt.Errorf("queue tts job: %w", err)
		}
	}
	for _, id := range wordIDs {
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO text_words (text_id, word_id) VALUES (?, ?)`, textID, id); err != nil {
			return fmt.Errorf("save text word: %w", err)
		}
	}
	if len(sentences) == 0 {
		if _, err := tx.ExecContext(ctx, `UPDATE texts SET status = 'ready' WHERE id = ?`, textID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// FailText sets the text to failed with errMsg and drops its generate job.
func (s *Store) FailText(ctx context.Context, textID int64, errMsg string) error {
	if _, err := s.db.ExecContext(ctx, `UPDATE texts SET status = 'failed', error = ? WHERE id = ?`, errMsg, textID); err != nil {
		return fmt.Errorf("fail text: %w", err)
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM text_jobs WHERE text_id = ? AND kind = 'generate'`, textID)
	return err
}

// RetryText queues a new generate job for a failed text of userID. It reports
// false when there is no such text or it is not failed.
func (s *Store) RetryText(ctx context.Context, userID, id int64) (bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx,
		`UPDATE texts SET status = 'generating', error = '' WHERE id = ? AND user_id = ? AND status = 'failed'`, id, userID)
	if err != nil {
		return false, fmt.Errorf("retry text: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return false, nil
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO text_jobs (text_id, kind) VALUES (?, 'generate')`, id); err != nil {
		return false, fmt.Errorf("queue text job: %w", err)
	}
	return true, tx.Commit()
}

// MarkTextRead sets last_read_at and increments read_count of the text of
// userID. It reports false when there is no such text.
func (s *Store) MarkTextRead(ctx context.Context, userID, id int64) (bool, error) {
	res, err := s.db.ExecContext(ctx,
		`UPDATE texts SET read_count = read_count + 1, last_read_at = CURRENT_TIMESTAMP WHERE id = ? AND user_id = ?`, id, userID)
	if err != nil {
		return false, fmt.Errorf("mark text read: %w", err)
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// CountTextsToday returns how many texts userID created today (UTC).
func (s *Store) CountTextsToday(ctx context.Context, userID int64) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM texts WHERE user_id = ? AND created_at >= date('now')`, userID).Scan(&n)
	return n, err
}

// HasGeneratingText reports whether userID has a text in state generating.
func (s *Store) HasGeneratingText(ctx context.Context, userID int64) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM texts WHERE user_id = ? AND status = 'generating'`, userID).Scan(&n)
	return n > 0, err
}

// ListTextGenerateJobs returns every queued generate job, oldest first.
func (s *Store) ListTextGenerateJobs(ctx context.Context) ([]TextJob, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT j.id, j.text_id, t.user_id FROM text_jobs j JOIN texts t ON t.id = j.text_id
		 WHERE j.kind = 'generate' ORDER BY j.id`)
	if err != nil {
		return nil, fmt.Errorf("list text jobs: %w", err)
	}
	defer rows.Close()
	var out []TextJob
	for rows.Next() {
		var j TextJob
		if err := rows.Scan(&j.ID, &j.TextID, &j.UserID); err != nil {
			return nil, err
		}
		out = append(out, j)
	}
	return out, rows.Err()
}

// NextTextTTSJob returns the oldest tts job that is due at now, or nil.
func (s *Store) NextTextTTSJob(ctx context.Context, now time.Time) (*TextJob, error) {
	var j TextJob
	err := s.db.QueryRowContext(ctx,
		`SELECT j.id, j.text_id, t.user_id, j.pos, ts.zh, j.attempts FROM text_jobs j
		 JOIN texts t ON t.id = j.text_id
		 JOIN text_sentences ts ON ts.text_id = j.text_id AND ts.pos = j.pos
		 WHERE j.kind = 'tts' AND j.next_run_at <= ? ORDER BY j.next_run_at, j.id LIMIT 1`,
		now.UTC().Format("2006-01-02 15:04:05")).Scan(&j.ID, &j.TextID, &j.UserID, &j.Pos, &j.Zh, &j.Attempts)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("next tts job: %w", err)
	}
	return &j, nil
}

// RescheduleTextTTSJob sets the attempts of a tts job and when it runs next.
func (s *Store) RescheduleTextTTSJob(ctx context.Context, jobID int64, attempts int, next time.Time) error {
	_, err := s.db.ExecContext(ctx, `UPDATE text_jobs SET attempts = ?, next_run_at = ? WHERE id = ?`,
		attempts, next.UTC().Format("2006-01-02 15:04:05"), jobID)
	return err
}

// FinishTextTTSJob sets the sentence audio of the job to ready (ok) or
// failed, drops the job, and sets the text to ready when it was the last one.
func (s *Store) FinishTextTTSJob(ctx context.Context, job TextJob, ok bool) error {
	audio := models.TextAudioFailed
	if ok {
		audio = models.TextAudioReady
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `UPDATE text_sentences SET audio = ? WHERE text_id = ? AND pos = ?`, audio, job.TextID, job.Pos); err != nil {
		return fmt.Errorf("set sentence audio: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM text_jobs WHERE id = ?`, job.ID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE texts SET status = 'ready' WHERE id = ? AND status = 'audio'
		   AND NOT EXISTS (SELECT 1 FROM text_jobs WHERE text_id = ? AND kind = 'tts')`, job.TextID, job.TextID); err != nil {
		return err
	}
	return tx.Commit()
}

// textWordUses counts in how many of userID's texts each known word is used.
func (s *Store) textWordUses(ctx context.Context, userID int64) (map[int64]int, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT tw.word_id, COUNT(*) FROM text_words tw JOIN texts t ON t.id = tw.text_id
		 WHERE t.user_id = ? GROUP BY tw.word_id`, userID)
	if err != nil {
		return nil, fmt.Errorf("count text words: %w", err)
	}
	defer rows.Close()
	out := map[int64]int{}
	for rows.Next() {
		var id int64
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			return nil, err
		}
		out[id] = n
	}
	return out, rows.Err()
}

// GetTextSubtitleModes returns how the reader shows pinyin and translations
// for userID ("on", "off" or "tap"; default "tap").
func (s *Store) GetTextSubtitleModes(ctx context.Context, userID int64) (pinyin, translation string, err error) {
	err = s.db.QueryRowContext(ctx,
		`SELECT text_pinyin_mode, text_translation_mode FROM user_settings WHERE user_id = ?`, userID).Scan(&pinyin, &translation)
	if err == sql.ErrNoRows {
		return "tap", "tap", nil
	}
	return pinyin, translation, err
}

// SetTextSubtitleModes stores the reader subtitle modes of userID.
func (s *Store) SetTextSubtitleModes(ctx context.Context, userID int64, pinyin, translation string) error {
	if err := s.ensureUserSettings(ctx, userID); err != nil {
		return err
	}
	if _, err := s.db.ExecContext(ctx,
		`UPDATE user_settings SET text_pinyin_mode = ?, text_translation_mode = ? WHERE user_id = ?`,
		pinyin, translation, userID); err != nil {
		return fmt.Errorf("set text subtitle modes: %w", err)
	}
	s.invalidateSettingsCache(userID)
	return nil
}
