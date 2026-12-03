package db

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"
)

// traditionalSep joins the forms of a word with more than one traditional
// form (干 → 乾/幹/干).
const traditionalSep = "/"

// hasTraditionalData reports whether the dictionaries were imported with
// their traditional column (import-cedict after the traditional migration).
func hasTraditionalData(ctx context.Context, q querier) (bool, error) {
	var n int
	err := q.QueryRowContext(ctx, `SELECT 1 FROM cedict_entries WHERE traditional IS NOT NULL LIMIT 1`).Scan(&n)
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("check traditional data: %w", err)
	}
	return true, nil
}

// traditionalForms returns the traditional form of each zh text: all forms of
// the word-level dictionary entries, in dictionary order and joined with
// traditionalSep. A text without a word-level entry is converted char by
// char, but only when each char has one form (a char the dictionaries do not
// have stays as it is). The form is "" when it is the same as the text or
// when a char has more than one form.
func traditionalForms(ctx context.Context, q querier, texts []string) (map[string]string, error) {
	keys := map[string]bool{}
	for _, t := range texts {
		keys[t] = true
		for _, r := range t {
			keys[string(r)] = true
		}
	}
	list := make([]string, 0, len(keys))
	for k := range keys {
		list = append(list, k)
	}

	forms := map[string][]string{}
	for start := 0; start < len(list); start += lookupBatchChunk {
		chunk := list[start:min(start+lookupBatchChunk, len(list))]
		args := make([]any, len(chunk))
		for i, k := range chunk {
			args[i] = k
		}
		rows, err := q.QueryContext(ctx,
			`SELECT simplified, traditional FROM cedict_entries
			 WHERE traditional IS NOT NULL AND simplified IN (?`+strings.Repeat(",?", len(chunk)-1)+`)
			 ORDER BY id`, args...)
		if err != nil {
			return nil, fmt.Errorf("lookup traditional forms: %w", err)
		}
		for rows.Next() {
			var simp, trad string
			if err := rows.Scan(&simp, &trad); err != nil {
				rows.Close()
				return nil, err
			}
			if !slices.Contains(forms[simp], trad) {
				forms[simp] = append(forms[simp], trad)
			}
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, err
		}
	}

	out := make(map[string]string, len(texts))
	for _, t := range texts {
		form := ""
		if f := forms[t]; len(f) > 0 {
			form = strings.Join(f, traditionalSep)
		} else {
			form = charByCharTraditional(t, forms)
		}
		if form == t {
			form = ""
		}
		out[t] = form
	}
	return out, nil
}

// charByCharTraditional converts text char by char with forms (simplified
// char → its traditional forms). It returns "" when a char has more than one
// form.
func charByCharTraditional(text string, forms map[string][]string) string {
	var b strings.Builder
	for _, r := range text {
		switch f := forms[string(r)]; len(f) {
		case 0:
			b.WriteRune(r)
		case 1:
			b.WriteString(f[0])
		default:
			return ""
		}
	}
	return b.String()
}

// setLibraryTraditional sets the traditional form of the given library words
// from the dictionaries. Library words have no edits, so a new dictionary
// version replaces the form.
func setLibraryTraditional(ctx context.Context, tx *sql.Tx, words []libraryWord) error {
	if ok, err := hasTraditionalData(ctx, tx); err != nil || !ok {
		return err
	}
	texts := make([]string, len(words))
	for i, w := range words {
		texts[i] = w.text
	}
	forms, err := traditionalForms(ctx, tx, texts)
	if err != nil {
		return err
	}
	for _, w := range words {
		if _, err := tx.ExecContext(ctx,
			`UPDATE words SET traditional = ? WHERE id = ? AND traditional IS NOT ?`, forms[w.text], w.id, forms[w.text]); err != nil {
			return fmt.Errorf("set library traditional: %w", err)
		}
	}
	return nil
}

// fillOwnTraditional fills the empty (NULL) traditional form of the learners'
// own zh words (not library references, which use the library form). ids
// limits it to those words; nil fills every own word. A form the learner
// edited is never overwritten.
func fillOwnTraditional(ctx context.Context, q querier, ids []int64) error {
	if ok, err := hasTraditionalData(ctx, q); err != nil || !ok {
		return err
	}
	query := `SELECT id, text FROM words
	          WHERE language = 'zh' AND user_id != ? AND library_word_id IS NULL AND traditional IS NULL`
	args := []any{LibraryUserID}
	if ids != nil {
		if len(ids) == 0 {
			return nil
		}
		query += ` AND id IN (?` + strings.Repeat(",?", len(ids)-1) + `)`
		for _, id := range ids {
			args = append(args, id)
		}
	}
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return fmt.Errorf("load own words: %w", err)
	}
	type own struct {
		id   int64
		text string
	}
	var words []own
	var texts []string
	for rows.Next() {
		var w own
		if err := rows.Scan(&w.id, &w.text); err != nil {
			rows.Close()
			return err
		}
		words = append(words, w)
		texts = append(texts, w.text)
	}
	err = rows.Err()
	rows.Close()
	if err != nil || len(words) == 0 {
		return err
	}
	forms, err := traditionalForms(ctx, q, texts)
	if err != nil {
		return err
	}
	for _, w := range words {
		if _, err := q.ExecContext(ctx, `UPDATE words SET traditional = ? WHERE id = ?`, forms[w.text], w.id); err != nil {
			return fmt.Errorf("fill traditional: %w", err)
		}
	}
	return nil
}

// HasTraditionalData reports whether the dictionaries have traditional
// forms, so the "Show Traditional Chinese" setting has something to show.
func (s *Store) HasTraditionalData(ctx context.Context) (bool, error) {
	return hasTraditionalData(ctx, s.db)
}

// TraditionalOf returns the traditional form of the given zh words (a
// reference without an override uses its library word's form). Words without
// a form, or with the same form as their text, are left out.
func (s *Store) TraditionalOf(ctx context.Context, ids []int64) (map[int64]string, error) {
	out := map[int64]string{}
	for start := 0; start < len(ids); start += lookupBatchChunk {
		chunk := ids[start:min(start+lookupBatchChunk, len(ids))]
		args := make([]any, len(chunk))
		for i, id := range chunk {
			args[i] = id
		}
		rows, err := s.db.QueryContext(ctx,
			`SELECT w.id, w.text, `+traditionalExpr+` FROM words w
			 WHERE w.id IN (?`+strings.Repeat(",?", len(chunk)-1)+`)`, args...)
		if err != nil {
			return nil, fmt.Errorf("load traditional forms: %w", err)
		}
		for rows.Next() {
			var id int64
			var text, trad string
			if err := rows.Scan(&id, &text, &trad); err != nil {
				rows.Close()
				return nil, err
			}
			if trad != "" && trad != text {
				out[id] = trad
			}
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

// ChineseForms returns the simplified and the traditional form of a Chinese
// text that the learner typed in either script. A word that the dictionaries
// have as a simplified headword stays as it is; a traditional headword gives
// its simplified word; else the text is converted char by char (ToSimplified).
// The traditional form is the typed text when it was traditional, else the
// dictionary form (all forms of an ambiguous word, see traditionalForms); ""
// when it is the same as the simplified text.
func (s *Store) ChineseForms(ctx context.Context, text string) (simplified, traditional string, err error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return "", "", nil
	}
	simplified = text
	var isSimplified int
	err = s.db.QueryRowContext(ctx, `SELECT 1 FROM cedict_entries WHERE simplified = ? LIMIT 1`, text).Scan(&isSimplified)
	if err == sql.ErrNoRows {
		err = s.db.QueryRowContext(ctx,
			`SELECT simplified FROM cedict_entries WHERE traditional = ? ORDER BY id LIMIT 1`, text).Scan(&simplified)
		if err == sql.ErrNoRows {
			simplified, err = s.ToSimplified(ctx, text, "")
		}
	}
	if err != nil {
		return "", "", fmt.Errorf("chinese forms %q: %w", text, err)
	}
	if simplified != text {
		return simplified, text, nil
	}
	forms, err := traditionalForms(ctx, s.db, []string{text})
	if err != nil {
		return "", "", err
	}
	return text, forms[text], nil
}

// ToSimplified converts typed traditional chars to simplified with the
// single-char dictionary entries. A char with more than one simplified form
// (乾 → 干 or 乾) takes the char of hint at the same position when that is one
// of its forms, else it stays as typed. Chars the dictionaries do not have,
// and chars that are a simplified form themselves, stay as typed. hint is
// the expected answer.
func (s *Store) ToSimplified(ctx context.Context, text, hint string) (string, error) {
	runes := []rune(text)
	seen := map[string]bool{}
	var args []any
	for _, r := range runes {
		if !seen[string(r)] {
			seen[string(r)] = true
			args = append(args, string(r))
		}
	}
	if len(args) == 0 {
		return text, nil
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT traditional, simplified FROM cedict_entries
		 WHERE length(simplified) = 1 AND traditional IN (?`+strings.Repeat(",?", len(args)-1)+`)
		 ORDER BY id`, args...)
	if err != nil {
		return "", fmt.Errorf("lookup simplified forms: %w", err)
	}
	forms := map[string][]string{}
	for rows.Next() {
		var trad, simp string
		if err := rows.Scan(&trad, &simp); err != nil {
			rows.Close()
			return "", err
		}
		if !slices.Contains(forms[trad], simp) {
			forms[trad] = append(forms[trad], simp)
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return "", err
	}

	// A char that is a simplified form itself stays as typed, e.g. 么, which
	// the dictionary also has as the traditional form of 幺 (issue #674).
	simplifiedChars := map[string]bool{}
	rows, err = s.db.QueryContext(ctx,
		`SELECT DISTINCT simplified FROM cedict_entries
		 WHERE simplified IN (?`+strings.Repeat(",?", len(args)-1)+`)`, args...)
	if err != nil {
		return "", fmt.Errorf("lookup simplified chars: %w", err)
	}
	for rows.Next() {
		var simp string
		if err := rows.Scan(&simp); err != nil {
			rows.Close()
			return "", err
		}
		simplifiedChars[simp] = true
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return "", err
	}

	hintRunes := []rune(hint)
	var b strings.Builder
	for i, r := range runes {
		f := forms[string(r)]
		switch {
		case i < len(hintRunes) && slices.Contains(f, string(hintRunes[i])):
			b.WriteRune(hintRunes[i])
		case simplifiedChars[string(r)]:
			b.WriteRune(r)
		case len(f) == 1:
			b.WriteString(f[0])
		default:
			b.WriteRune(r)
		}
	}
	return b.String(), nil
}

// traditionalExpr is the traditional form of the zh word w: its own form, or
// for a library reference without an override the library word's form.
const traditionalExpr = `COALESCE(w.traditional, (SELECT l.traditional FROM words l WHERE l.id = w.library_word_id), '')`

// setTraditional stores the traditional form the learner entered for a zh
// word. On a library reference (libraryID != 0) the library's form stores no
// override, so later library fixes still reach the word.
func setTraditional(ctx context.Context, tx *sql.Tx, wordID, libraryID int64, value string) error {
	value = strings.TrimSpace(value)
	var stored any = value
	if libraryID != 0 {
		var library string
		if err := tx.QueryRowContext(ctx,
			`SELECT COALESCE(traditional, '') FROM words WHERE id = ?`, libraryID).Scan(&library); err != nil {
			return fmt.Errorf("library traditional: %w", err)
		}
		if value == library {
			stored = nil
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE words SET traditional = ? WHERE id = ?`, stored, wordID); err != nil {
		return fmt.Errorf("set traditional: %w", err)
	}
	return nil
}
