package db

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"vocabulary_trainer/models"
	"vocabulary_trainer/sm2"
)

// validSortExprs maps allowed sort keys to their SQL ORDER BY expressions.
// Values may contain multiple comma-separated terms; all use the same direction.
var validSortExprs = map[string]string{
	"zh":          "w.text",
	"pinyin":      "w.pinyin",
	"en":          "(SELECT MIN(ew.text) FROM words ew JOIN user_translations t ON t.translation_word_id = ew.id AND t.zh_word_id = w.id WHERE ew.language = 'en')",
	"de":          "(SELECT MIN(ew.text) FROM words ew JOIN user_translations t ON t.translation_word_id = ew.id AND t.zh_word_id = w.id WHERE ew.language = 'de')",
	"repetitions": "COALESCE(p.repetitions, 0)|CAST(COALESCE(p.total_correct + p.streak_bonus, 0) AS REAL) / NULLIF(COALESCE(p.total_attempts, 0), 0)",
	"due_date":    "COALESCE(p.due_date, CURRENT_TIMESTAMP)",
	"accuracy":    "CAST(COALESCE(p.total_correct + p.streak_bonus, 0) AS REAL) / NULLIF(COALESCE(p.total_attempts, 0), 0)|COALESCE(p.total_attempts, 0)",
}

// WordFilter selects and sorts the words of the vocabulary list. An empty
// field does not filter.
type WordFilter struct {
	Query       string   // search in the zh text, pinyin and translations
	Tags        []string // see tagFilterSQL
	Bucket      string   // accuracy tier, see tierFilter
	Due         string   // "today", "tomorrow", "known" or "lapsed"
	ReviewOnly  bool     // only words with needs_review = 1
	HideUnseen  bool     // only words with at least one quiz attempt
	MissingLang string   // "en" or "de": only words without a translation in it
	SortBy      string   // key of validSortExprs, default: creation time
	SortDir     string   // "asc" or "desc" (default)
}

// GetWords returns one page of the vocabulary entries that match the filter (zh words with their
// translations) and the total count. perPage <= 0 returns all entries.
// The list shows the full vocabulary, so it includes words marked as known on
// purpose and does not use wordPool.
func (s *Store) GetWords(ctx context.Context, userID int64, filter WordFilter, page, perPage int) ([]models.WordDetail, int, error) {
	exportAll := perPage <= 0
	if exportAll {
		page = 1
	} else {
		if page < 1 {
			page = 1
		}
		if perPage > 100 {
			perPage = 100
		}
	}
	offset := (page - 1) * perPage

	q := strings.TrimSpace(filter.Query)

	// Build optional tag filter clause
	tagFilter, tagArgs := tagFilterSQL(filter.Tags)

	reviewFilter := ""
	if filter.ReviewOnly {
		reviewFilter = " AND w.needs_review = 1"
	}

	hideUnseenFilter := ""
	if filter.HideUnseen {
		hideUnseenFilter = " AND COALESCE(p.total_attempts, 0) > 0"
	}

	dueFilterSQL := ""
	switch filter.Due {
	case "today":
		dueFilterSQL = " AND p.due_date < date('now', '+1 day')"
	case "tomorrow":
		dueFilterSQL = " AND p.due_date >= date('now', '+1 day') AND p.due_date < date('now', '+2 day')"
	case "known":
		dueFilterSQL = " AND p.is_known = 1"
	case "lapsed":
		dueFilterSQL = " AND p.consecutive_lapses >= 1 AND p.is_known = 0"
	}

	bucketFilter := tierFilter(filter.Bucket)

	missingLangFilter := ""
	var missingLangArgs []any
	if filter.MissingLang == "en" || filter.MissingLang == "de" {
		missingLangFilter = ` AND NOT EXISTS (
			SELECT 1 FROM user_translations t
			JOIN words tw ON t.translation_word_id = tw.id
			WHERE t.zh_word_id = w.id AND tw.language = ?
		)`
		missingLangArgs = []any{filter.MissingLang}
	}

	orderExpr, ok := validSortExprs[filter.SortBy]
	if !ok {
		orderExpr = "w.created_at"
	}
	sortDir := filter.SortDir
	if sortDir != "asc" {
		sortDir = "desc"
	}
	// Build "term1 dir, term2 dir, ..." from a pipe-separated expression.
	orderTerms := strings.Split(orderExpr, "|")
	for i, t := range orderTerms {
		orderTerms[i] = t + " " + sortDir
	}
	orderClause := strings.Join(orderTerms, ", ")
	// When searching, an exact match (zh text, pinyin, or a translation —
	// case-insensitive) always ranks above a partial match, ahead of
	// whatever sort the caller picked; the chosen sort only breaks ties
	// within each relevance tier (issue #460).
	if q != "" {
		orderClause = "match_rank ASC, " + orderClause
	}

	limitClause := "\n\t\tLIMIT ? OFFSET ?"
	if exportAll {
		limitClause = ""
	}

	// Single query: COUNT(*) OVER() returns the total alongside each row,
	// eliminating the separate count query.
	listQuery := `
		SELECT w.id, w.text, w.pinyin, w.created_at,
		       COALESCE(p.repetitions, 0), COALESCE(p.easiness, 2.5),
		       COALESCE(p.interval_days, 1),
		       COALESCE(p.total_correct, 0), COALESCE(p.total_attempts, 0),
		       COALESCE(p.streak_bonus, 0),
		       COALESCE(p.due_date, CURRENT_TIMESTAMP),
		       COALESCE(w.needs_review, 0),
		       COALESCE(p.learning_new_word, 1),
		       COALESCE(p.is_known, 0),
		       cp.character IS NOT NULL AS is_also_component,
		       ` + traditionalExpr + `,
		       CASE WHEN ? != '' AND (
		           w.text = ? COLLATE NOCASE
		           OR w.pinyin = ? COLLATE NOCASE
		           OR EXISTS (
		               SELECT 1 FROM words ew
		               JOIN user_translations t ON t.translation_word_id = ew.id AND t.zh_word_id = w.id
		               WHERE ew.text = ? COLLATE NOCASE
		           )
		       ) THEN 0 ELSE 1 END AS match_rank,
		       COUNT(*) OVER() AS total
		FROM words w
		LEFT JOIN sm2_progress p ON p.word_id = w.id
		LEFT JOIN component_progress cp ON cp.character = w.text AND cp.user_id = w.user_id
		WHERE w.language = 'zh'
		  AND w.user_id = ?
		  AND (? = '' OR w.text LIKE '%' || ? || '%'
		       OR w.pinyin LIKE '%' || ? || '%'
		       OR EXISTS (
		           SELECT 1 FROM words ew
		           JOIN user_translations t ON t.translation_word_id = ew.id AND t.zh_word_id = w.id
		           WHERE ew.text LIKE '%' || ? || '%'
		       ))` + tagFilter + reviewFilter + hideUnseenFilter + bucketFilter + dueFilterSQL + missingLangFilter + `
		ORDER BY ` + orderClause + limitClause
	listArgs := []any{q, q, q, q, userID, q, q, q, q}
	listArgs = append(listArgs, tagArgs...)
	listArgs = append(listArgs, missingLangArgs...)
	if !exportAll {
		listArgs = append(listArgs, perPage, offset)
	}
	rows, err := s.db.QueryContext(ctx, listQuery, listArgs...)
	if err != nil {
		return nil, 0, fmt.Errorf("list words: %w", err)
	}
	defer rows.Close()

	var total int
	var words []models.WordDetail
	for rows.Next() {
		var wd models.WordDetail
		var createdAt, dueDate string
		var needsReview, learning, known, matchRank int
		if err := rows.Scan(
			&wd.ID, &wd.ZhText, &wd.Pinyin, &createdAt,
			&wd.Repetitions, &wd.Easiness, &wd.IntervalDays,
			&wd.TotalCorrect, &wd.TotalAttempts, &wd.StreakBonus,
			&dueDate, &needsReview, &learning, &known, &wd.IsAlsoComponent,
			&wd.Traditional, &matchRank, &total,
		); err != nil {
			return nil, 0, fmt.Errorf("scan word: %w", err)
		}
		wd.NeedsReview = needsReview == 1
		wd.LearningNewWord = learning == 1
		wd.Known = known == 1
		wd.CreatedAt = parseDateTime(createdAt)
		wd.DueDate = parseDateTime(dueDate)
		words = append(words, wd)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	rows.Close()

	// Batch-load translations and tags for all page results.
	if len(words) > 0 {
		ids := make([]int64, len(words))
		idIndex := make(map[int64]int, len(words))
		for i, w := range words {
			ids[i] = w.ID
			idIndex[w.ID] = i
		}
		for i := range words {
			words[i].Translations = map[string][]string{}
			words[i].TranslationSources = map[string][]string{}
		}
		allLangs, err := s.GetTranslationLanguages(ctx)
		if err != nil {
			return nil, 0, err
		}
		for _, lang := range allLangs {
			langMap, sourceMap, err := s.batchLoadTranslationTexts(ctx, ids, lang)
			if err != nil {
				return nil, 0, err
			}
			for i, w := range words {
				if t := langMap[w.ID]; t != nil {
					words[i].Translations[lang] = t
					words[i].TranslationSources[lang] = sourceMap[w.ID]
				}
			}
		}
		if err := s.batchLoadTags(ctx, words, ids, idIndex); err != nil {
			return nil, 0, err
		}
	}
	if words == nil {
		words = []models.WordDetail{}
	}
	return words, total, nil
}

// batchLoadTranslationTexts loads all translation texts and sources for the
// given zh word IDs filtered by the given language ('en' or 'de'), returning
// a map of zhID → texts and a map of zhID → sources (index-aligned with the
// texts map, same order as getTranslationTextsAndSourcesForZhWord).
func (s *Store) batchLoadTranslationTexts(ctx context.Context, ids []int64, lang string) (map[int64][]string, map[int64][]string, error) {
	placeholders := make([]string, len(ids))
	args := make([]any, len(ids)+1)
	args[0] = lang
	for i, id := range ids {
		placeholders[i] = "?"
		args[i+1] = id
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT t.zh_word_id, w.text, t.source FROM words w
		 JOIN user_translations t ON t.translation_word_id = w.id
		 WHERE w.language = ?
		   AND t.zh_word_id IN (`+strings.Join(placeholders, ",")+`)
		 ORDER BY w.text`, args...)
	if err != nil {
		return nil, nil, fmt.Errorf("batch %s texts: %w", lang, err)
	}
	defer rows.Close()
	texts := make(map[int64][]string)
	sources := make(map[int64][]string)
	for rows.Next() {
		var zhID int64
		var text, source string
		if err := rows.Scan(&zhID, &text, &source); err != nil {
			return nil, nil, err
		}
		texts[zhID] = append(texts[zhID], text)
		sources[zhID] = append(sources[zhID], source)
	}
	return texts, sources, rows.Err()
}

func (s *Store) batchLoadTags(ctx context.Context, words []models.WordDetail, ids []int64, idIndex map[int64]int) error {
	placeholders := make([]string, len(ids))
	args := make([]any, len(ids))
	for i, id := range ids {
		placeholders[i] = "?"
		args[i] = id
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT wt.word_id, tg.name FROM tags tg
		 JOIN word_tags wt ON wt.tag_id = tg.id
		 WHERE wt.word_id IN (`+strings.Join(placeholders, ",")+`)
		 ORDER BY tg.name`, args...)
	if err != nil {
		return fmt.Errorf("batch tags: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var wordID int64
		var tag string
		if err := rows.Scan(&wordID, &tag); err != nil {
			return err
		}
		idx := idIndex[wordID]
		words[idx].Tags = append(words[idx].Tags, tag)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for i := range words {
		if words[i].Tags == nil {
			words[i].Tags = []string{}
		}
	}
	return nil
}

// getTranslationTextsAndSourcesForZhWord is like getTranslationTextsForZhWord
// but also returns each translation's source, in the same order (index i of
// each slice describes the same translation) — used by GetWordByID so the
// edit form can resubmit the same source and avoid demoting a cedict-derived
// translation to "user" just because the word was resaved.
func (s *Store) getTranslationTextsAndSourcesForZhWord(ctx context.Context, zhID int64, lang string) (texts []string, sources []string, err error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT w.text, t.source FROM words w
		 JOIN user_translations t ON t.translation_word_id = w.id
		 WHERE t.zh_word_id = ? AND w.language = ?
		 ORDER BY w.text`, zhID, lang)
	if err != nil {
		return nil, nil, fmt.Errorf("get %s texts and sources: %w", lang, err)
	}
	defer rows.Close()
	for rows.Next() {
		var txt, source string
		if err := rows.Scan(&txt, &source); err != nil {
			return nil, nil, err
		}
		texts = append(texts, txt)
		sources = append(sources, source)
	}
	if texts == nil {
		texts = []string{}
		sources = []string{}
	}
	return texts, sources, rows.Err()
}

func (s *Store) getTranslationTextsForZhWord(ctx context.Context, zhID int64, lang string) ([]string, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT w.text FROM words w
		 JOIN user_translations t ON t.translation_word_id = w.id
		 WHERE t.zh_word_id = ? AND w.language = ?
		 ORDER BY w.text`, zhID, lang)
	if err != nil {
		return nil, fmt.Errorf("get %s texts: %w", lang, err)
	}
	defer rows.Close()
	var texts []string
	for rows.Next() {
		var txt string
		if err := rows.Scan(&txt); err != nil {
			return nil, err
		}
		texts = append(texts, txt)
	}
	if texts == nil {
		texts = []string{}
	}
	return texts, rows.Err()
}

// GetTrainingZhWords returns all zh words for userID that are in training
// (first_seen_at IS NOT NULL), ordered by first_seen_at ascending.
func (s *Store) GetTrainingZhWords(ctx context.Context, userID int64) ([]models.Word, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT w.id, w.text FROM words w
		 JOIN sm2_progress p ON p.word_id = w.id
		 WHERE w.user_id = ? AND w.language = 'zh' AND p.first_seen_at IS NOT NULL
		 ORDER BY p.first_seen_at ASC`, userID)
	if err != nil {
		return nil, fmt.Errorf("get training zh words: %w", err)
	}
	defer rows.Close()
	var result []models.Word
	for rows.Next() {
		var w models.Word
		if err := rows.Scan(&w.ID, &w.Text); err != nil {
			return nil, err
		}
		result = append(result, w)
	}
	return result, rows.Err()
}

// IsZhWordForUser reports whether text is an exact zh word in the user's vocabulary.
func (s *Store) IsZhWordForUser(ctx context.Context, userID int64, text string) (bool, error) {
	var count int
	err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM words WHERE user_id = ? AND text = ? AND language = 'zh'`,
		userID, text).Scan(&count)
	return count > 0, err
}

// ZhMatchKey returns the text that finds a word the learner already has:
// full-width brackets count as ASCII brackets and white space is ignored, so
// 花 (动词) and 花（动词） are the same word (issue #631).
func ZhMatchKey(text string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == '（':
			return '('
		case r == '）':
			return ')'
		case unicode.IsSpace(r):
			return -1
		}
		return r
	}, text)
}

// ZhWordTextsByMatchKey returns ZhMatchKey → text for every zh word of the
// user, so a caller can use the learner's own spelling of a word.
func (s *Store) ZhWordTextsByMatchKey(ctx context.Context, userID int64) (map[string]string, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT text FROM words WHERE user_id = ? AND language = 'zh'`, userID)
	if err != nil {
		return nil, fmt.Errorf("zh word texts: %w", err)
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var text string
		if err := rows.Scan(&text); err != nil {
			return nil, fmt.Errorf("scan zh word text: %w", err)
		}
		out[ZhMatchKey(text)] = text
	}
	return out, rows.Err()
}

// ZhWordTexts returns the text of each zh word of all users by word ID.
func (s *Store) ZhWordTexts(ctx context.Context) (map[int64]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, text FROM words WHERE language = 'zh'`)
	if err != nil {
		return nil, fmt.Errorf("zh word texts: %w", err)
	}
	defer rows.Close()
	out := map[int64]string{}
	for rows.Next() {
		var id int64
		var text string
		if err := rows.Scan(&id, &text); err != nil {
			return nil, fmt.Errorf("scan zh word text: %w", err)
		}
		out[id] = text
	}
	return out, rows.Err()
}

// IsComponentForUser reports whether text is tracked as a hanzi component in
// the user's component_progress — the reciprocal of IsZhWordForUser.
func (s *Store) IsComponentForUser(ctx context.Context, userID int64, text string) (bool, error) {
	var count int
	err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM component_progress WHERE user_id = ? AND character = ?`,
		userID, text).Scan(&count)
	return count > 0, err
}

// GetWordIDByZhText returns the ID of the zh word owned by userID with the given text.
// Returns 0, nil if not found.
func (s *Store) GetWordIDByZhText(ctx context.Context, userID int64, text string) (int64, error) {
	var id int64
	err := s.db.QueryRowContext(ctx,
		`SELECT id FROM words WHERE user_id = ? AND text = ? AND language = 'zh'`,
		userID, text).Scan(&id)
	if err == sql.ErrNoRows {
		return 0, nil
	}
	return id, err
}

// GetPinyinByZhText returns the pinyin for a zh word owned by userID, or nil if the word
// has no pinyin or does not exist.
func (s *Store) GetPinyinByZhText(ctx context.Context, userID int64, text string) (*string, error) {
	var pinyin sql.NullString
	err := s.db.QueryRowContext(ctx,
		`SELECT pinyin FROM words WHERE user_id = ? AND text = ? AND language = 'zh'`,
		userID, text).Scan(&pinyin)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !pinyin.Valid || pinyin.String == "" {
		return nil, nil
	}
	return &pinyin.String, nil
}

// GetZhTextByID returns the text of a zh word owned by userID.
// Returns empty string if the word is not found or not a zh word.
func (s *Store) GetZhTextByID(ctx context.Context, userID, wordID int64) (string, error) {
	var text string
	err := s.db.QueryRowContext(ctx,
		`SELECT text FROM words WHERE id = ? AND user_id = ? AND language = 'zh'`,
		wordID, userID).Scan(&text)
	if err == sql.ErrNoRows {
		return "", nil
	}
	return text, err
}

// GetWordByID returns a single zh word with all its English translations.
func (s *Store) GetWordByID(ctx context.Context, userID, id int64) (*models.WordDetail, error) {
	var wd models.WordDetail
	var createdAt, dueDate string
	var needsReview, learning, known int
	err := s.db.QueryRowContext(ctx,
		`SELECT w.id, w.text, w.pinyin, w.created_at,
		        COALESCE(p.repetitions, 0), COALESCE(p.easiness, 2.5),
		        COALESCE(p.interval_days, 1),
		        COALESCE(p.total_correct, 0), COALESCE(p.total_attempts, 0),
		        COALESCE(p.streak_bonus, 0),
		        COALESCE(p.due_date, CURRENT_TIMESTAMP),
		        COALESCE(w.needs_review, 0), COALESCE(p.learning_new_word, 1),
		        COALESCE(p.is_known, 0),
		        `+traditionalExpr+`
		 FROM words w
		 LEFT JOIN sm2_progress p ON p.word_id = w.id
		 WHERE w.id = ? AND w.language = 'zh' AND w.user_id = ?`, id, userID).
		Scan(&wd.ID, &wd.ZhText, &wd.Pinyin, &createdAt,
			&wd.Repetitions, &wd.Easiness, &wd.IntervalDays,
			&wd.TotalCorrect, &wd.TotalAttempts, &wd.StreakBonus,
			&dueDate, &needsReview, &learning, &known, &wd.Traditional)
	wd.CreatedAt = parseDateTime(createdAt)
	wd.DueDate = parseDateTime(dueDate)
	wd.NeedsReview = needsReview == 1
	wd.LearningNewWord = learning == 1
	wd.Known = known == 1
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get word by id: %w", err)
	}
	wd.Translations = map[string][]string{}
	wd.TranslationSources = map[string][]string{}
	for _, lang := range []string{"en", "de"} {
		texts, sources, err := s.getTranslationTextsAndSourcesForZhWord(ctx, id, lang)
		if err != nil {
			return nil, err
		}
		if len(texts) > 0 {
			wd.Translations[lang] = texts
			wd.TranslationSources[lang] = sources
		}
	}
	wd.Tags, err = s.getTagsForWord(ctx, id)
	if err != nil {
		return nil, err
	}
	wd.SceneText, _ = s.GetHMMSceneText(ctx, id)
	return &wd, nil
}

// CreateWord creates (or reuses) the zh word + en words and links them.
// Returns the zh word ID.
func (s *Store) CreateWord(ctx context.Context, userID int64, req models.CreateWordRequest) (int64, error) {
	// A learner's word that is in the dictionaries becomes a library
	// reference (ADR-0005). This runs before the transaction: with one
	// connection, a second transaction would deadlock.
	var libraryID int64
	if userID != LibraryUserID {
		id, ok, err := s.ensureLibraryWord(ctx, strings.TrimSpace(req.ZhText))
		if err != nil {
			return 0, err
		}
		if ok {
			libraryID = id
		}
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback()

	// Library words are never quizzed, so they get no progress rows.
	library := userID == LibraryUserID
	zhID, err := upsertWord(ctx, tx, req.ZhText, "zh", &req.Pinyin, userID)
	if err != nil {
		return 0, err
	}
	if !library {
		if err := initSM2(ctx, tx, zhID); err != nil {
			return 0, err
		}
	}

	refLibraryID, err := s.linkReference(ctx, tx, userID, zhID, libraryID)
	if err != nil {
		return 0, err
	}
	for lang, texts := range req.Translations {
		if refLibraryID != 0 {
			break
		}
		for i, text := range texts {
			text = strings.TrimSpace(text)
			if text == "" {
				continue
			}
			transID, err := upsertWord(ctx, tx, text, lang, nil, userID)
			if err != nil {
				return 0, err
			}
			if !library {
				if err := initSM2(ctx, tx, transID); err != nil {
					return 0, err
				}
			}
			source := sourceAt(req.TranslationSources[lang], i)
			if err := linkTranslation(ctx, tx, transID, zhID, lang, text, source); err != nil {
				return 0, fmt.Errorf("link %s translation: %w", lang, err)
			}
		}
	}

	if refLibraryID != 0 {
		if err := setReferenceGlosses(ctx, tx, userID, zhID, refLibraryID, req.Translations, req.TranslationSources); err != nil {
			return 0, err
		}
	}
	if req.Traditional != "" {
		if err := setTraditional(ctx, tx, zhID, refLibraryID, req.Traditional); err != nil {
			return 0, err
		}
	} else if refLibraryID == 0 && !library {
		if err := fillOwnTraditional(ctx, tx, []int64{zhID}); err != nil {
			return 0, err
		}
	}

	if err := setWordTags(ctx, tx, zhID, req.Tags); err != nil {
		return 0, err
	}

	// When the caller requests immediate training, acknowledge the new word and
	// initialise its component cards inside the same transaction so the word is
	// never left half-created (e.g. acknowledged but missing component rows).
	if req.StartTraining {
		if _, err := tx.ExecContext(ctx,
			`UPDATE sm2_progress
			 SET total_attempts = CASE WHEN total_attempts = 0 THEN 1 ELSE total_attempts END,
			     first_seen_at   = COALESCE(first_seen_at, CURRENT_TIMESTAMP),
			     due_date = CURRENT_TIMESTAMP
			 WHERE word_id = ?`, zhID); err != nil {
			return 0, fmt.Errorf("acknowledge new word: %w", err)
		}
		if err := initComponentsForWord(ctx, tx, userID, req.ZhText, time.Now()); err != nil {
			return 0, fmt.Errorf("init components: %w", err)
		}
	}

	if err := tx.Commit(); err != nil {
		return 0, err
	}

	// Sub-word creation writes its own new word(s) in their own transaction
	// (it can't share this one — db.SetMaxOpenConns(1) means a second
	// transaction on the same connection while this one is still open would
	// deadlock), so it runs after commit, best-effort like component
	// initialisation at the other two call sites (AcknowledgeWord/
	// AcknowledgeRandomWords).
	if req.StartTraining {
		st, _ := s.GetUserSettings(ctx, userID)
		if st == nil || st.AutoSubwords {
			if err := s.CreateSubwordsForWord(ctx, userID, zhID, req.ZhText); err != nil {
				log.Printf("CreateWord: CreateSubwordsForWord %q: %v", req.ZhText, err)
			}
		}
	}

	return zhID, nil
}

// UpdateWord updates zh word text/pinyin and replaces all translation links.
func (s *Store) UpdateWord(ctx context.Context, userID int64, id int64, req models.UpdateWordRequest) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback()

	var pinyin *string
	if p := strings.TrimSpace(req.Pinyin); p != "" {
		pinyin = &p
	}

	newText := strings.TrimSpace(req.ZhText)

	// Read current text so we can skip updating it when unchanged — avoids
	// a spurious UNIQUE constraint violation caused by duplicate zh rows in
	// the database (e.g. after manual migrations) or by the form's trim().
	var currentText string
	var libraryID sql.NullInt64
	err = tx.QueryRowContext(ctx,
		`SELECT text, library_word_id FROM words WHERE id = ? AND language = 'zh' AND user_id = ?`, id, userID).Scan(&currentText, &libraryID)
	if err == sql.ErrNoRows {
		return sql.ErrNoRows
	} else if err != nil {
		return fmt.Errorf("get current word: %w", err)
	}
	// A library reference whose text changes is a different word now: it
	// becomes an own entry with exactly the requested glosses.
	if libraryID.Valid && currentText != newText {
		if _, err := tx.ExecContext(ctx,
			`UPDATE words SET library_word_id = NULL, overrides_updated_at = NULL WHERE id = ?`, id); err != nil {
			return fmt.Errorf("detach reference: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM translation_deletions WHERE user_word_id = ?`, id); err != nil {
			return fmt.Errorf("detach reference: %w", err)
		}
		libraryID = sql.NullInt64{}
	}

	var res sql.Result
	if currentText == newText {
		res, err = tx.ExecContext(ctx,
			`UPDATE words SET pinyin = ?, needs_review = 0 WHERE id = ? AND language = 'zh' AND user_id = ?`,
			pinyin, id, userID)
	} else {
		res, err = tx.ExecContext(ctx,
			`UPDATE words SET text = ?, pinyin = ?, needs_review = 0 WHERE id = ? AND language = 'zh' AND user_id = ?`,
			newText, pinyin, id, userID)
	}
	if err != nil {
		return fmt.Errorf("update word: %w", err)
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return sql.ErrNoRows
	}

	// No form sent: keep it, unless the text changed (then the form of the
	// new text is looked up again).
	if req.Traditional != nil {
		if err := setTraditional(ctx, tx, id, libraryID.Int64, *req.Traditional); err != nil {
			return err
		}
	} else if currentText != newText {
		if _, err := tx.ExecContext(ctx, `UPDATE words SET traditional = NULL WHERE id = ?`, id); err != nil {
			return fmt.Errorf("clear traditional: %w", err)
		}
		if err := fillOwnTraditional(ctx, tx, []int64{id}); err != nil {
			return err
		}
	}

	if libraryID.Valid {
		if err := setReferenceGlosses(ctx, tx, userID, id, libraryID.Int64, req.Translations, req.TranslationSources); err != nil {
			return err
		}
		if err := setWordTags(ctx, tx, id, req.Tags); err != nil {
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
		return s.cleanOrphanTags(ctx)
	}

	// Remove old translation links (not the en word rows themselves)
	if _, err := tx.ExecContext(ctx, `DELETE FROM translations WHERE zh_word_id = ?`, id); err != nil {
		return fmt.Errorf("delete translations: %w", err)
	}

	for lang, texts := range req.Translations {
		for i, text := range texts {
			text = strings.TrimSpace(text)
			if text == "" {
				continue
			}
			transID, err := upsertWord(ctx, tx, text, lang, nil, userID)
			if err != nil {
				return err
			}
			if err := initSM2(ctx, tx, transID); err != nil {
				return err
			}
			source := sourceAt(req.TranslationSources[lang], i)
			if err := linkTranslation(ctx, tx, transID, id, lang, text, source); err != nil {
				return fmt.Errorf("link %s translation: %w", lang, err)
			}
		}
	}

	if err := setWordTags(ctx, tx, id, req.Tags); err != nil {
		return err
	}

	if err := tx.Commit(); err != nil {
		return err
	}
	return s.cleanOrphanTags(ctx)
}

// AddTranslation appends a single translation word in the given language for the given zh word ID.
// If the translation word already exists it is reused; if the link already exists it is a no-op.
func (s *Store) AddTranslation(ctx context.Context, userID int64, zhID int64, lang, text string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback()

	var libraryID sql.NullInt64
	err = tx.QueryRowContext(ctx,
		`SELECT library_word_id FROM words WHERE id = ? AND user_id = ? AND language = 'zh'`, zhID, userID).Scan(&libraryID)
	if err == sql.ErrNoRows {
		return sql.ErrNoRows
	}
	if err != nil {
		return fmt.Errorf("check word: %w", err)
	}
	if libraryID.Valid {
		texts, sources, err := referenceGlosses(ctx, tx, zhID)
		if err != nil {
			return err
		}
		// Adding a library gloss the learner had deleted restores it.
		library, err := visibleLibraryGlosses(ctx, tx, userID, libraryID.Int64)
		if err != nil {
			return err
		}
		source := "user"
		if _, ok := library[wordKey{strings.TrimSpace(text), lang}]; ok {
			source = "cedict"
		}
		texts[lang] = append(texts[lang], text)
		sources[lang] = append(sources[lang], source)
		if err := setReferenceGlosses(ctx, tx, userID, zhID, libraryID.Int64, texts, sources); err != nil {
			return err
		}
		return tx.Commit()
	}

	transID, err := upsertWord(ctx, tx, text, lang, nil, userID)
	if err != nil {
		return err
	}
	if err := initSM2(ctx, tx, transID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT OR IGNORE INTO translations (translation_word_id, zh_word_id) VALUES (?, ?)`,
		transID, zhID); err != nil {
		return fmt.Errorf("link translation: %w", err)
	}
	return tx.Commit()
}

// DeleteWord deletes a word by ID. Cascades to translations and sm2_progress.
// confusion_pairs is cleaned up explicitly (its zh_word_id/confused_with_id
// columns dropped their FK when components joined the table, see the
// generalize_confusion_pairs migration).
func (s *Store) DeleteWord(ctx context.Context, userID, id int64) error {
	// A deleted library reference leaves a tombstone, so a list sync does
	// not add the word again.
	if _, err := s.db.ExecContext(ctx,
		`INSERT OR IGNORE INTO word_tombstones (user_id, library_word_id)
		 SELECT user_id, library_word_id FROM words
		 WHERE id = ? AND user_id = ? AND library_word_id IS NOT NULL`, id, userID); err != nil {
		return fmt.Errorf("delete word: tombstone: %w", err)
	}
	res, err := s.db.ExecContext(ctx, `DELETE FROM words WHERE id = ? AND user_id = ?`, id, userID)
	if err != nil {
		return fmt.Errorf("delete word: %w", err)
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return sql.ErrNoRows
	}
	if _, err := s.db.ExecContext(ctx,
		`DELETE FROM confusion_pairs WHERE user_id = ? AND (zh_word_id = ? OR confused_with_id = ?)`,
		userID, id, id); err != nil {
		return fmt.Errorf("delete word: clean confusion_pairs: %w", err)
	}
	return s.cleanOrphanTags(ctx)
}

// MarkWordForReview sets needs_review = 1 for the given zh word ID.
func (s *Store) MarkWordForReview(ctx context.Context, userID, id int64) error {
	res, err := s.db.ExecContext(ctx,
		`UPDATE words SET needs_review = 1 WHERE id = ? AND language = 'zh' AND user_id = ?`, id, userID)
	if err != nil {
		return fmt.Errorf("mark for review: %w", err)
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// ClearWordReview sets needs_review = 0 for the given zh word ID.
func (s *Store) ClearWordReview(ctx context.Context, userID, id int64) error {
	res, err := s.db.ExecContext(ctx,
		`UPDATE words SET needs_review = 0 WHERE id = ? AND language = 'zh' AND user_id = ?`, id, userID)
	if err != nil {
		return fmt.Errorf("clear review flag: %w", err)
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// SetWordKnown flags a zh word as known (or clears the flag). Known words are
// never returned as quiz prompts; they stay in the vocabulary and can still
// appear as distractors and in mismatch detection.
func (s *Store) SetWordKnown(ctx context.Context, userID, id int64, known bool) error {
	v := 0
	if known {
		v = 1
	}
	res, err := s.db.ExecContext(ctx,
		`UPDATE sm2_progress SET is_known = ?
		 WHERE word_id IN (SELECT id FROM words WHERE id = ? AND language = 'zh' AND user_id = ?)`,
		v, id, userID)
	if err != nil {
		return fmt.Errorf("set word known: %w", err)
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// GetTranslationLanguages returns the distinct non-zh languages that have at
// least one translation row in the database.
func (s *Store) GetTranslationLanguages(ctx context.Context) ([]string, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT DISTINCT w.language FROM words w
		 JOIN translations t ON t.translation_word_id = w.id
		 WHERE w.language != 'zh'
		 ORDER BY w.language`)
	if err != nil {
		return nil, fmt.Errorf("get translation languages: %w", err)
	}
	defer rows.Close()
	var langs []string
	for rows.Next() {
		var lang string
		if err := rows.Scan(&lang); err != nil {
			return nil, err
		}
		langs = append(langs, lang)
	}
	return langs, rows.Err()
}

// GetTranslationsForWord returns all words in targetLang linked to wordID.
// GetTranslationCandidatesForWord returns a zh word's translations in the
// given language together with the ranking data (source/rank) used to
// decide which ones to show during training. See models.TranslationCandidate.
func (s *Store) GetTranslationCandidatesForWord(ctx context.Context, wordID int64, targetLang string) ([]models.TranslationCandidate, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT w.text, t.source, t.rank
		 FROM words w
		 JOIN user_translations t ON t.translation_word_id = w.id
		 WHERE t.zh_word_id = ? AND w.language = ?`, wordID, targetLang)
	if err != nil {
		return nil, fmt.Errorf("get translation candidates: %w", err)
	}
	defer rows.Close()
	var out []models.TranslationCandidate
	for rows.Next() {
		var c models.TranslationCandidate
		var rank sql.NullInt64
		if err := rows.Scan(&c.Text, &c.Source, &rank); err != nil {
			return nil, err
		}
		if rank.Valid {
			c.Rank = &rank.Int64
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) GetTranslationsForWord(ctx context.Context, wordID int64, targetLang string) ([]models.Word, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT w.id, w.text, w.language, w.pinyin, w.created_at
		 FROM words w
		 JOIN user_translations t ON t.translation_word_id = w.id
		 WHERE t.zh_word_id = ? AND w.language = ?`, wordID, targetLang)
	if err != nil {
		return nil, fmt.Errorf("get translations: %w", err)
	}
	defer rows.Close()
	var words []models.Word
	for rows.Next() {
		var w models.Word
		var createdAt string
		if err := rows.Scan(&w.ID, &w.Text, &w.Language, &w.Pinyin, &createdAt); err != nil {
			return nil, err
		}
		w.CreatedAt = parseDateTime(createdAt)
		words = append(words, w)
	}
	return words, rows.Err()
}

// unseenCandidate holds one never-presented zh word considered by nextUnseenCard,
// along with the data needed to rank it: its optional frequency rank (lower is
// more frequent; nil means "not in the imported frequency list") and whether it
// is a multi-character compound built from component words the user already has
// in their vocabulary but has not yet introduced (see issue #340).
type unseenCandidate struct {
	word    models.Word
	prog    models.SM2Progress
	rank    *int
	blocked bool // has an un-introduced component word as a substring
}

// nextUnseenCard picks the best never-presented zh word to introduce next for
// userID, implementing the ordering from issue #340:
//  1. A multi-character word whose text contains a substring that is itself an
//     existing, not-yet-introduced zh word in the user's vocabulary is
//     deprioritized in favor of introducing that component word first
//     (e.g. 还 and 可以 before 还可以).
//  2. Among words with the same priority, the one with the lower (more
//     frequent) frequency_rank is preferred; words absent from the imported
//     frequency list sort last.
//  3. Ties are broken by due_date, preserving prior behavior.
//
// Returns (nil, nil, nil) if there are no unseen candidates.
func (s *Store) nextUnseenCard(ctx context.Context, userID int64, tags []string) (*models.Word, *models.SM2Progress, error) {
	tagFilter, tagArgs := tagFilterSQL(tags)
	if err := s.backfillWordsCollidingWithKnownComponents(ctx, userID, tagFilter, tagArgs); err != nil {
		return nil, nil, err
	}

	where, args := wordPool{UserID: userID, Tags: tags}.where()
	candQuery := `
		SELECT w.id, w.text, w.language, w.pinyin, w.created_at,
		       p.repetitions, p.easiness, p.interval_days, p.due_date,
		       p.total_correct, p.total_attempts, p.streak_bonus, p.learning_new_word,
		       wf.rank
		` + wordPoolTables + `
		LEFT JOIN word_frequency wf ON wf.word = w.text
		WHERE ` + where + poolUnseen + `
		ORDER BY p.due_date ASC`
	rows, err := s.db.QueryContext(ctx, candQuery, args...)
	if err != nil {
		return nil, nil, fmt.Errorf("get unseen candidates: %w", err)
	}
	var candidates []unseenCandidate
	for rows.Next() {
		var c unseenCandidate
		var createdAt, dueDate string
		var learning int
		var rank sql.NullInt64
		if err := rows.Scan(
			&c.word.ID, &c.word.Text, &c.word.Language, &c.word.Pinyin, &createdAt,
			&c.prog.Repetitions, &c.prog.Easiness, &c.prog.IntervalDays, &dueDate,
			&c.prog.TotalCorrect, &c.prog.TotalAttempts, &c.prog.StreakBonus, &learning,
			&rank,
		); err != nil {
			rows.Close()
			return nil, nil, fmt.Errorf("scan unseen candidate: %w", err)
		}
		c.word.CreatedAt = parseDateTime(createdAt)
		c.prog.DueDate = parseDateTime(dueDate)
		c.prog.LearningNewWord = learning == 1
		c.prog.WordID = c.word.ID
		if rank.Valid {
			r := int(rank.Int64)
			c.rank = &r
		}
		candidates = append(candidates, c)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, nil, err
	}
	rows.Close()
	if len(candidates) == 0 {
		return nil, nil, nil
	}

	// Only bother loading the user's full vocab (for the substring check) when
	// at least one candidate is a multi-character word that could be a compound.
	// A word marked as known counts as introduced: it never gets an introduction.
	needsVocab := false
	for _, c := range candidates {
		if len([]rune(c.word.Text)) > 1 {
			needsVocab = true
			break
		}
	}
	if needsVocab {
		vocabRows, err := s.db.QueryContext(ctx,
			`SELECT w.text, p.first_seen_at IS NOT NULL OR p.is_known = 1 FROM words w
			 JOIN sm2_progress p ON p.word_id = w.id
			 WHERE w.language = 'zh' AND w.user_id = ?`, userID)
		if err != nil {
			return nil, nil, fmt.Errorf("get vocab for compound check: %w", err)
		}
		var vocab []struct {
			text       string
			introduced bool
		}
		for vocabRows.Next() {
			var v struct {
				text       string
				introduced bool
			}
			if err := vocabRows.Scan(&v.text, &v.introduced); err != nil {
				vocabRows.Close()
				return nil, nil, fmt.Errorf("scan vocab for compound check: %w", err)
			}
			vocab = append(vocab, v)
		}
		if err := vocabRows.Err(); err != nil {
			vocabRows.Close()
			return nil, nil, err
		}
		vocabRows.Close()

		for i := range candidates {
			text := candidates[i].word.Text
			if len([]rune(text)) <= 1 {
				continue
			}
			for _, v := range vocab {
				if v.text == "" || v.text == text || v.introduced {
					continue
				}
				if strings.Contains(text, v.text) {
					candidates[i].blocked = true
					break
				}
			}
		}
	}

	sort.SliceStable(candidates, func(i, j int) bool {
		a, b := candidates[i], candidates[j]
		if a.blocked != b.blocked {
			return !a.blocked // unblocked (component-ready) words come first
		}
		if (a.rank == nil) != (b.rank == nil) {
			return a.rank != nil // ranked words come before unranked ones
		}
		if a.rank != nil && b.rank != nil && *a.rank != *b.rank {
			return *a.rank < *b.rank // lower rank = more frequent = first
		}
		return a.prog.DueDate.Before(b.prog.DueDate)
	})

	best := candidates[0]
	return &best.word, &best.prog, nil
}

// backfillWordsCollidingWithKnownComponents handles issue #448: a
// single-character zh word must not get its own "new word" introduction when
// the same character is already an introduced (known) component for this
// user — that would double-introduce the same character. Rather than simply
// filtering such a word out of the unseen-word candidates (which would drop
// it from training forever, since the collision condition stays true once
// the component is known), it is silently promoted to "seen" via
// AcknowledgeWord, the same as AcknowledgeRandomWords does when skipping the
// new-word introduction flow. It still enters the normal due-review rotation,
// it just never shows its own "new word" screen. Only words of the active
// tags (tagFilter) are promoted, so training one tag never marks words of
// another tag as seen.
func (s *Store) backfillWordsCollidingWithKnownComponents(ctx context.Context, userID int64, tagFilter string, tagArgs []any) error {
	rows, err := s.db.QueryContext(ctx,
		`SELECT w.id FROM words w
		 JOIN sm2_progress p ON p.word_id = w.id
		 WHERE w.user_id = ? AND w.language = 'zh' AND p.first_seen_at IS NULL`+tagFilter+`
		   AND LENGTH(w.text) = 1
		   AND EXISTS (
		       SELECT 1 FROM component_progress cp
		       WHERE cp.user_id = w.user_id AND cp.character = w.text AND cp.first_seen_date IS NOT NULL)`,
		append([]any{userID}, tagArgs...)...)
	if err != nil {
		return fmt.Errorf("find words colliding with known components: %w", err)
	}
	var wordIDs []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return fmt.Errorf("scan colliding word: %w", err)
		}
		wordIDs = append(wordIDs, id)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()

	for _, id := range wordIDs {
		if err := s.AcknowledgeWord(ctx, userID, id); err != nil {
			return fmt.Errorf("acknowledge word colliding with known component (word_id=%d): %w", id, err)
		}
	}
	return nil
}

// tagGroupKey returns the group a tag belongs to: the lowercased text before
// the first "-". All hsk… tags (hsk2-N, hsk3-N) form one "hsk" group. Tags
// without "-" (or with an empty prefix) form the "" group.
func tagGroupKey(name string) string {
	prefix, _, found := strings.Cut(strings.ToLower(name), "-")
	if !found {
		return ""
	}
	if strings.HasPrefix(prefix, "hsk") {
		return "hsk"
	}
	return prefix
}

// tagFilterSQL builds the word tag filter used by training and the
// vocabulary list: a word must carry at least one of the selected tags of
// every selected tag group (OR inside a group, AND across groups — see
// tagGroupKey). It returns "" and no args when tags is empty.
func tagFilterSQL(tags []string) (string, []any) {
	var order []string
	groups := map[string][]string{}
	for _, t := range tags {
		k := tagGroupKey(t)
		if _, ok := groups[k]; !ok {
			order = append(order, k)
		}
		groups[k] = append(groups[k], t)
	}
	var sb strings.Builder
	var args []any
	for _, k := range order {
		names := groups[k]
		sb.WriteString(` AND EXISTS (
			SELECT 1 FROM word_tags wt
			JOIN tags tg ON tg.id = wt.tag_id
			WHERE wt.word_id = w.id AND tg.name IN (` + strings.TrimSuffix(strings.Repeat("?,", len(names)), ",") + `))`)
		for _, n := range names {
			args = append(args, n)
		}
	}
	return sb.String(), args
}

// tierFilter returns the SQL WHERE fragment (prefixed with AND) that restricts
// rows to the given accuracy/attempt bucket. The alias "p" must refer to
// sm2_progress in the enclosing query. Returns "" for an empty/unknown key.
//
// The SQL gets its thresholds from the sm2 Tier constants, so the
// accuracy/attempt boundaries are defined in exactly one place (sm2.ClassifyTier).
// "0-49" includes graduated words without attempts.
func tierFilter(bucket string) string {
	const acc = `CAST(p.total_correct + p.streak_bonus AS REAL) / p.total_attempts`
	switch bucket {
	case "new":
		return ` AND p.learning_new_word = 1 AND p.first_seen_at IS NOT NULL`
	case "0-49": // Struggling
		return fmt.Sprintf(` AND p.learning_new_word = 0 AND (p.total_attempts < %d OR %s < %g)`,
			sm2.TierLearningAttempts, acc, sm2.TierLearningAccuracy)
	case "50-69": // Learning
		return fmt.Sprintf(` AND p.learning_new_word = 0 AND p.total_attempts >= %d AND %s >= %g AND NOT (p.total_attempts >= %d AND %s >= %g)`,
			sm2.TierLearningAttempts, acc, sm2.TierLearningAccuracy, sm2.TierGraduatedAttempts, acc, sm2.TierPracticingAccuracy)
	case "70-84": // Practicing
		return fmt.Sprintf(` AND p.learning_new_word = 0 AND p.total_attempts >= %d AND %s >= %g AND %s < %g`,
			sm2.TierGraduatedAttempts, acc, sm2.TierPracticingAccuracy, acc, sm2.TierMasteredAccuracy)
	case "85-100": // Mastered
		return fmt.Sprintf(` AND p.learning_new_word = 0 AND p.total_attempts >= %d AND %s >= %g`,
			sm2.TierGraduatedAttempts, acc, sm2.TierMasteredAccuracy)
	}
	return ""
}

// GetNextCard returns the most-overdue card. Falls back to nearest upcoming if none are due.
// Returns (word, progress, extended, nil) or (nil, nil, false, nil) if no words exist.
// allowNew says if an unseen word (first_seen_at IS NULL) may be returned; the
// caller decides it with NewWordPacing. With a tier filter (bucket) no unseen
// word is returned.
// allowSessionExtension controls whether GetNextCard may widen the search beyond
// today's due-date bound to avoid immediately repeating an excluded (recently
// answered) word — see the excludeFilter-only fallback below. When false, only
// genuinely due-today cards are ever returned (excluded words may repeat instead).
// extended is true when the returned card was pulled in via that widened search,
// i.e. it is not actually due today; callers should reflect this in any due-today
// count shown to the user.
func (s *Store) GetNextCard(ctx context.Context, userID int64, tags []string, bucket string, allowNew bool, excludeIDs []int64, allowSessionExtension bool) (*models.Word, *models.SM2Progress, bool, error) {
	// An unseen word has no tier, so a tier filter means no new words.
	allowNew = allowNew && bucket == ""
	from, args := wordPool{UserID: userID, Tags: tags, Bucket: bucket}.from()

	newWordFilter := ""
	if !allowNew {
		newWordFilter = poolSeen
	}

	// Only quiz on zh words — they are the canonical unit; en words are just
	// answer targets and should never appear as quiz prompts on their own.
	query := `
		SELECT w.id, w.text, w.language, w.pinyin, w.created_at,
		       p.repetitions, p.easiness, p.interval_days, p.due_date,
		       p.total_correct, p.total_attempts, p.streak_bonus, p.learning_new_word, p.known_correct_count
		` + from + newWordFilter + ` %s
		ORDER BY p.due_date ASC
		LIMIT 1`

	tryQuery := func(extra string) (*models.Word, *models.SM2Progress, error) {
		row := s.db.QueryRowContext(ctx, fmt.Sprintf(query, extra), args...)
		var w models.Word
		var p models.SM2Progress
		var createdAt, dueDate string
		var learning int
		err := row.Scan(
			&w.ID, &w.Text, &w.Language, &w.Pinyin, &createdAt,
			&p.Repetitions, &p.Easiness, &p.IntervalDays, &dueDate,
			&p.TotalCorrect, &p.TotalAttempts, &p.StreakBonus, &learning, &p.KnownCorrectCount,
		)
		w.CreatedAt = parseDateTime(createdAt)
		p.DueDate = parseDateTime(dueDate)
		p.LearningNewWord = learning == 1
		if err == sql.ErrNoRows {
			return nil, nil, nil
		}
		if err != nil {
			return nil, nil, fmt.Errorf("get next card: %w", err)
		}
		p.WordID = w.ID
		return &w, &p, nil
	}

	// When new words are allowed, prefer unseen words — but only when
	// there are no learning_new_word=1 cards currently due. Advanced seen words
	// may have due_dates shifted far into the past (larger interval = larger
	// shift), so ORDER BY due_date alone would pick them ahead of unseen words.
	if allowNew {
		var learningDue int
		if err := s.db.QueryRowContext(ctx,
			`SELECT COUNT(*) `+from+poolSeen+dueNow+` AND p.learning_new_word = 1`,
			args...).Scan(&learningDue); err != nil {
			return nil, nil, false, fmt.Errorf("count learning due: %w", err)
		}
		if learningDue == 0 {
			uw, up, err := s.nextUnseenCard(ctx, userID, tags)
			if err != nil {
				return nil, nil, false, err
			}
			if uw != nil {
				return uw, up, false, nil
			}
		}
	}

	// Build exclusion filter for recently answered words (at most 2 IDs).
	// Applied to priority queries; the final fallback ignores it so we never
	// return nil when excluded words are the only option.
	excludeFilter := ""
	if len(excludeIDs) > 0 {
		parts := make([]string, len(excludeIDs))
		for i, id := range excludeIDs {
			parts[i] = strconv.FormatInt(id, 10)
		}
		excludeFilter = " AND w.id NOT IN (" + strings.Join(parts, ",") + ")"
	}

	// The ladder only has cards due by end of today, so we don't pull in future
	// cards and inflate the session beyond what due_today reports.
	for _, due := range dueLadder("p") {
		w, p, err := tryQuery(due + excludeFilter)
		if err != nil || w != nil {
			return w, p, false, err
		}
	}
	// No eligible card within today's bound — widen the search to any due date
	// (still honoring exclusion) before resorting to repeating a recent word.
	// Otherwise a non-excluded word due further out (e.g. after a long SM2
	// interval from a correct answer) would be skipped in favor of an
	// excluded one just because dueToday ruled it out. This is the "session
	// extension" fallback: the returned card is not actually due today, so
	// callers must report it as such (extended=true) — see allowSessionExtension.
	if excludeFilter != "" && allowSessionExtension {
		w, p, err := tryQuery(excludeFilter)
		if err != nil || w != nil {
			return w, p, w != nil, err
		}
	}
	// Absolute fallback: ignore excludeIDs when no other cards are available.
	// Still bounded by dueToday, so this never serves a future (not-yet-due)
	// card — at worst it repeats a recently answered word.
	w, p, err := tryQuery(dueToday)
	return w, p, false, err
}
