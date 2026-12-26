package db

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"vocabulary_trainer/models"
)

// GetAllTags returns all tag names for words belonging to the given user, ordered alphabetically.
func (s *Store) GetAllTags(ctx context.Context, userID int64) ([]string, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT DISTINCT tg.name FROM tags tg
		 JOIN word_tags wt ON wt.tag_id = tg.id
		 JOIN words w ON w.id = wt.word_id
		 WHERE w.user_id = ?
		 ORDER BY tg.name`, userID)
	if err != nil {
		return nil, fmt.Errorf("get all tags: %w", err)
	}
	defer rows.Close()
	var tags []string
	for rows.Next() {
		var t string
		if err := rows.Scan(&t); err != nil {
			return nil, err
		}
		tags = append(tags, t)
	}
	if tags == nil {
		tags = []string{}
	}
	return tags, rows.Err()
}

// GetTagDetails returns the tags of the user's words. The description is the
// one that the user wrote, else the one of the library list.
func (s *Store) GetTagDetails(ctx context.Context, userID int64) ([]models.TagDetail, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT DISTINCT tg.name, COALESCE(ud.description, tg.description), tg.importable
		 FROM tags tg
		 JOIN word_tags wt ON wt.tag_id = tg.id
		 JOIN words w ON w.id = wt.word_id
		 LEFT JOIN user_tag_descriptions ud ON ud.tag_id = tg.id AND ud.user_id = w.user_id
		 WHERE w.user_id = ?
		 ORDER BY tg.name`, userID)
	if err != nil {
		return nil, fmt.Errorf("get tag details: %w", err)
	}
	defer rows.Close()
	out := []models.TagDetail{}
	for rows.Next() {
		td := models.TagDetail{Library: userID == LibraryUserID}
		var imp int
		if err := rows.Scan(&td.Name, &td.Description, &imp); err != nil {
			return nil, err
		}
		td.Importable = imp != 0
		out = append(out, td)
	}
	return out, rows.Err()
}

// UpsertTagMeta saves the description of a tag of the user's words. Tag rows
// are shared by all users (see getOrCreateTag), so only the library user
// changes the row itself: the description and importable of an import list. The
// description of another user is private, and importable is ignored.
func (s *Store) UpsertTagMeta(ctx context.Context, userID int64, name, description string, importable bool) error {
	const ownTag = `name = ? AND id IN (
		SELECT wt.tag_id FROM word_tags wt JOIN words w ON w.id = wt.word_id WHERE w.user_id = ?)`
	var err error
	if userID == LibraryUserID {
		_, err = s.db.ExecContext(ctx,
			`UPDATE tags SET description = ?, importable = ? WHERE `+ownTag,
			description, importable, name, userID)
	} else {
		_, err = s.db.ExecContext(ctx,
			`INSERT INTO user_tag_descriptions (user_id, tag_id, description)
			 SELECT ?, id, ? FROM tags WHERE `+ownTag+`
			 ON CONFLICT(user_id, tag_id) DO UPDATE SET description = excluded.description`,
			userID, description, name, userID)
	}
	if err != nil {
		return fmt.Errorf("upsert tag meta: %w", err)
	}
	return nil
}

// GetImportableSourceTags returns tags for userID where importable = 1, ordered alphabetically.
// Each TagDetail includes AvailableLangs listing every translation language present for that tag.
func (s *Store) GetImportableSourceTags(ctx context.Context, userID int64) ([]models.TagDetail, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT tg.name, tg.description, tg.importable, COUNT(DISTINCT w.id)
		FROM tags tg
		JOIN word_tags wt ON wt.tag_id = tg.id
		JOIN words w ON w.id = wt.word_id AND w.language = 'zh'
		WHERE w.user_id = ? AND tg.importable = 1
		GROUP BY tg.id
		ORDER BY tg.name`, userID)
	if err != nil {
		return nil, fmt.Errorf("get importable source tags: %w", err)
	}
	defer rows.Close()
	var out []models.TagDetail
	tagIndex := map[string]int{}
	for rows.Next() {
		var td models.TagDetail
		var imp int
		if err := rows.Scan(&td.Name, &td.Description, &imp, &td.WordCount); err != nil {
			return nil, err
		}
		td.Importable = imp != 0
		td.AvailableLangs = []string{}
		tagIndex[td.Name] = len(out)
		out = append(out, td)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()

	if len(out) == 0 {
		return out, nil
	}

	// Fetch all distinct dictionary languages available per tag in one query.
	// Translations for import come from cedict_entries, not from any
	// translation words stored on the source user — user_id=1 is a
	// zh-words-and-tags-only template.
	langRows, err := s.db.QueryContext(ctx, `
		SELECT tg.name, ce.lang
		FROM tags tg
		JOIN word_tags wt ON wt.tag_id = tg.id
		JOIN words zh ON zh.id = wt.word_id AND zh.user_id = ? AND zh.language = 'zh'
		JOIN cedict_entries ce ON ce.simplified = zh.text
		WHERE tg.importable = 1
		GROUP BY tg.name, ce.lang
		ORDER BY tg.name, ce.lang`, userID)
	if err != nil {
		return nil, fmt.Errorf("get importable source tag langs: %w", err)
	}
	defer langRows.Close()
	for langRows.Next() {
		var tagName, lang string
		if err := langRows.Scan(&tagName, &lang); err != nil {
			return nil, err
		}
		if idx, ok := tagIndex[tagName]; ok {
			out[idx].AvailableLangs = append(out[idx].AvailableLangs, lang)
		}
	}
	return out, langRows.Err()
}

func (s *Store) getTagsForWord(ctx context.Context, wordID int64) ([]string, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT tg.name FROM tags tg
		 JOIN word_tags wt ON wt.tag_id = tg.id
		 WHERE wt.word_id = ?
		 ORDER BY tg.name`, wordID)
	if err != nil {
		return nil, fmt.Errorf("get tags: %w", err)
	}
	defer rows.Close()
	var tags []string
	for rows.Next() {
		var t string
		if err := rows.Scan(&t); err != nil {
			return nil, err
		}
		tags = append(tags, t)
	}
	if tags == nil {
		tags = []string{}
	}
	return tags, rows.Err()
}

func getOrCreateTag(ctx context.Context, tx *sql.Tx, name string) (int64, error) {
	var id int64
	err := tx.QueryRowContext(ctx,
		`SELECT id FROM tags WHERE name = ? ORDER BY id LIMIT 1`, name).Scan(&id)
	if err == nil {
		return id, nil
	}
	if err != sql.ErrNoRows {
		return 0, fmt.Errorf("get tag id: %w", err)
	}
	// user_id is NULL here, and NULLs never collide in UNIQUE(name, user_id),
	// so INSERT OR IGNORE would add a duplicate row on every call.
	res, err := tx.ExecContext(ctx, `INSERT INTO tags (name) VALUES (?)`, name)
	if err != nil {
		return 0, fmt.Errorf("insert tag: %w", err)
	}
	return res.LastInsertId()
}

func setWordTags(ctx context.Context, tx *sql.Tx, wordID int64, tags []string) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM word_tags WHERE word_id = ?`, wordID); err != nil {
		return fmt.Errorf("delete word tags: %w", err)
	}
	for _, name := range tags {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		tagID, err := getOrCreateTag(ctx, tx, name)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT OR IGNORE INTO word_tags (word_id, tag_id) VALUES (?, ?)`,
			wordID, tagID); err != nil {
			return fmt.Errorf("link tag: %w", err)
		}
	}
	return nil
}

// AddWordTags links the given tags to the word without removing its existing
// tags. It does nothing when the word does not belong to userID.
func (s *Store) AddWordTags(ctx context.Context, userID, wordID int64, tags []string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var owned int
	if err := tx.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM words WHERE id = ? AND user_id = ?`, wordID, userID).Scan(&owned); err != nil {
		return fmt.Errorf("check word owner: %w", err)
	}
	if owned == 0 {
		return nil
	}
	for _, name := range tags {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		tagID, err := getOrCreateTag(ctx, tx, name)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT OR IGNORE INTO word_tags (word_id, tag_id) VALUES (?, ?)`,
			wordID, tagID); err != nil {
			return fmt.Errorf("link tag: %w", err)
		}
	}
	return tx.Commit()
}

func (s *Store) cleanOrphanTags(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx,
		`DELETE FROM tags WHERE id NOT IN (SELECT DISTINCT tag_id FROM word_tags)`)
	if err != nil {
		return fmt.Errorf("clean orphan tags: %w", err)
	}
	return nil
}

// GetTopicCandidates returns the words to classify into topic lists: every
// library (user 1) zh word tagged with an HSK 2.0 or 3.0 level (hsk2-N,
// hsk3-N), plus every word within the top maxFreqRank of the zh word_frequency_lang list that
// has a CC-CEDICT entry. Each word appears once, with its first English gloss.
func (s *Store) GetTopicCandidates(ctx context.Context, maxFreqRank int) ([]models.TopicCandidate, error) {
	rows, err := s.db.QueryContext(ctx, `
		WITH cand AS (
			SELECT w.text AS zh
			FROM words w
			JOIN word_tags wt ON wt.word_id = w.id
			JOIN tags tg ON tg.id = wt.tag_id
			WHERE w.user_id = 1 AND w.language = 'zh'
			  AND (tg.name LIKE 'hsk2-%' OR tg.name LIKE 'hsk3-%')
			UNION
			SELECT f.word
			FROM word_frequency_lang f
			WHERE f.lang = 'zh' AND f.rank <= ?
			  AND EXISTS (SELECT 1 FROM cedict_entries ce WHERE ce.simplified = f.word)
		)
		SELECT cand.zh,
		       COALESCE((SELECT ce.definition FROM cedict_entries ce
		                 WHERE ce.simplified = cand.zh AND ce.lang = 'en'
		                 ORDER BY ce.id LIMIT 1), '')
		FROM cand
		ORDER BY cand.zh`, maxFreqRank)
	if err != nil {
		return nil, fmt.Errorf("get topic candidates: %w", err)
	}
	defer rows.Close()
	var out []models.TopicCandidate
	for rows.Next() {
		var c models.TopicCandidate
		if err := rows.Scan(&c.Zh, &c.En); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}
