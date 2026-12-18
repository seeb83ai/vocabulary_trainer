package db

import (
	"archive/zip"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"unicode"

	"github.com/klauspost/compress/zstd"
	"modernc.org/sqlite"

	"vocabulary_trainer/models"
)

// maxAnkiCollectionBytes caps the unpacked collection so a small zip cannot
// fill the disk.
const maxAnkiCollectionBytes = 512 << 20

// ErrNotAnkiPackage is returned for a file that is not an Anki deck export.
var ErrNotAnkiPackage = errors.New("not an Anki deck package (.apkg)")

var registerUnicase sync.Once

// ReadAnkiPackage reads the note types and notes of an Anki deck export.
// It reads collection.anki21b (zstd, the default since Anki 23.10) before
// collection.anki21 and collection.anki2: a new export also has an
// anki2 file, but that only holds an "update Anki" note.
func ReadAnkiPackage(r io.ReaderAt, size int64) (*models.AnkiPackage, error) {
	zr, err := zip.NewReader(r, size)
	if err != nil {
		return nil, ErrNotAnkiPackage
	}
	files := map[string]*zip.File{}
	for _, f := range zr.File {
		files[f.Name] = f
	}
	var entry *zip.File
	for _, name := range []string{"collection.anki21b", "collection.anki21", "collection.anki2"} {
		if f, ok := files[name]; ok {
			entry = f
			break
		}
	}
	if entry == nil {
		return nil, ErrNotAnkiPackage
	}

	path, err := unpackAnkiCollection(entry)
	if err != nil {
		return nil, err
	}
	defer os.Remove(path)

	registerUnicase.Do(func() {
		// Anki's tables use its own case-insensitive collation.
		_ = sqlite.RegisterCollationUtf8("unicase", func(a, b string) int {
			return strings.Compare(strings.ToLower(a), strings.ToLower(b))
		})
	})
	conn, err := sql.Open("sqlite", "file:"+path+"?mode=ro")
	if err != nil {
		return nil, fmt.Errorf("open anki collection: %w", err)
	}
	defer conn.Close()
	conn.SetMaxOpenConns(1)
	return readAnkiCollection(conn)
}

func unpackAnkiCollection(entry *zip.File) (string, error) {
	rc, err := entry.Open()
	if err != nil {
		return "", ErrNotAnkiPackage
	}
	defer rc.Close()
	var src io.Reader = rc
	if strings.HasSuffix(entry.Name, ".anki21b") {
		dec, err := zstd.NewReader(rc)
		if err != nil {
			return "", ErrNotAnkiPackage
		}
		defer dec.Close()
		src = dec
	}
	tmp, err := os.CreateTemp("", "anki-*.db")
	if err != nil {
		return "", fmt.Errorf("anki temp file: %w", err)
	}
	n, err := io.Copy(tmp, io.LimitReader(src, maxAnkiCollectionBytes+1))
	closeErr := tmp.Close()
	if err == nil {
		err = closeErr
	}
	if err == nil && n > maxAnkiCollectionBytes {
		err = errors.New("anki collection too large")
	}
	if err != nil {
		os.Remove(tmp.Name())
		return "", fmt.Errorf("unpack anki collection: %w", err)
	}
	return tmp.Name(), nil
}

func readAnkiCollection(conn *sql.DB) (*models.AnkiPackage, error) {
	var newSchema int
	if err := conn.QueryRow(
		`SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'notetypes'`).Scan(&newSchema); err != nil {
		return nil, ErrNotAnkiPackage
	}
	var (
		pkg   models.AnkiPackage
		decks map[int64]string
		err   error
	)
	if newSchema > 0 {
		pkg.NoteTypes, decks, err = readAnkiSchema18(conn)
	} else {
		pkg.NoteTypes, decks, err = readAnkiSchema11(conn)
	}
	if err != nil {
		return nil, err
	}

	rows, err := conn.Query(`SELECT id, mid, tags, flds FROM notes ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("read anki notes: %w", err)
	}
	index := map[int64]int{}
	for rows.Next() {
		var n models.AnkiNote
		var tags, flds string
		if err := rows.Scan(&n.ID, &n.NoteTypeID, &tags, &flds); err != nil {
			rows.Close()
			return nil, fmt.Errorf("scan anki note: %w", err)
		}
		n.Fields = strings.Split(flds, "\x1f")
		n.Tags = strings.Fields(tags)
		index[n.ID] = len(pkg.Notes)
		pkg.Notes = append(pkg.Notes, n)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()

	rows, err = conn.Query(`SELECT nid, did, queue FROM cards ORDER BY nid, ord`)
	if err != nil {
		return nil, fmt.Errorf("read anki cards: %w", err)
	}
	active := map[int64]bool{}
	for rows.Next() {
		var nid, did int64
		var queue int
		if err := rows.Scan(&nid, &did, &queue); err != nil {
			rows.Close()
			return nil, fmt.Errorf("scan anki card: %w", err)
		}
		i, ok := index[nid]
		if !ok {
			continue
		}
		n := &pkg.Notes[i]
		if name, ok := decks[did]; ok && !slices.Contains(n.Decks, name) {
			n.Decks = append(n.Decks, name)
		}
		if queue != -1 {
			active[nid] = true
		}
		n.Suspended = !active[nid]
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	return &pkg, nil
}

// readAnkiSchema18 reads note types and decks from the tables of the
// collection format of Anki 2.1.28 and later.
func readAnkiSchema18(conn *sql.DB) ([]models.AnkiNoteType, map[int64]string, error) {
	rows, err := conn.Query(`SELECT id, name FROM notetypes ORDER BY id`)
	if err != nil {
		return nil, nil, fmt.Errorf("read anki note types: %w", err)
	}
	var types []models.AnkiNoteType
	index := map[int64]int{}
	for rows.Next() {
		var nt models.AnkiNoteType
		if err := rows.Scan(&nt.ID, &nt.Name); err != nil {
			rows.Close()
			return nil, nil, fmt.Errorf("scan anki note type: %w", err)
		}
		index[nt.ID] = len(types)
		types = append(types, nt)
	}
	rows.Close()

	rows, err = conn.Query(`SELECT ntid, name FROM fields ORDER BY ntid, ord`)
	if err != nil {
		return nil, nil, fmt.Errorf("read anki fields: %w", err)
	}
	for rows.Next() {
		var ntid int64
		var name string
		if err := rows.Scan(&ntid, &name); err != nil {
			rows.Close()
			return nil, nil, fmt.Errorf("scan anki field: %w", err)
		}
		if i, ok := index[ntid]; ok {
			types[i].Fields = append(types[i].Fields, name)
		}
	}
	rows.Close()

	rows, err = conn.Query(`SELECT id, name FROM decks`)
	if err != nil {
		return nil, nil, fmt.Errorf("read anki decks: %w", err)
	}
	decks := map[int64]string{}
	for rows.Next() {
		var id int64
		var name string
		if err := rows.Scan(&id, &name); err != nil {
			rows.Close()
			return nil, nil, fmt.Errorf("scan anki deck: %w", err)
		}
		decks[id] = strings.ReplaceAll(name, "\x1f", "::")
	}
	rows.Close()
	return types, decks, nil
}

// readAnkiSchema11 reads note types and decks from the JSON columns of the
// col table (collection.anki2 / collection.anki21).
func readAnkiSchema11(conn *sql.DB) ([]models.AnkiNoteType, map[int64]string, error) {
	var modelsJSON, decksJSON string
	if err := conn.QueryRow(`SELECT models, decks FROM col`).Scan(&modelsJSON, &decksJSON); err != nil {
		return nil, nil, ErrNotAnkiPackage
	}
	var rawModels map[string]struct {
		Name string `json:"name"`
		Flds []struct {
			Name string `json:"name"`
			Ord  int    `json:"ord"`
		} `json:"flds"`
	}
	if err := json.Unmarshal([]byte(modelsJSON), &rawModels); err != nil {
		return nil, nil, fmt.Errorf("parse anki note types: %w", err)
	}
	var types []models.AnkiNoteType
	for key, m := range rawModels {
		id, err := strconv.ParseInt(key, 10, 64)
		if err != nil {
			continue
		}
		sort.Slice(m.Flds, func(i, j int) bool { return m.Flds[i].Ord < m.Flds[j].Ord })
		nt := models.AnkiNoteType{ID: id, Name: m.Name}
		for _, f := range m.Flds {
			nt.Fields = append(nt.Fields, f.Name)
		}
		types = append(types, nt)
	}
	sort.Slice(types, func(i, j int) bool { return types[i].ID < types[j].ID })

	var rawDecks map[string]struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal([]byte(decksJSON), &rawDecks); err != nil {
		return nil, nil, fmt.Errorf("parse anki decks: %w", err)
	}
	decks := map[int64]string{}
	for key, d := range rawDecks {
		if id, err := strconv.ParseInt(key, 10, 64); err == nil {
			decks[id] = d.Name
		}
	}
	return types, decks, nil
}

// maxGuessWords bounds the words GuessTranslationLang looks up.
const maxGuessWords = 500

// GuessTranslationLang returns "en" or "de" for translation texts. Both
// frequency lists come from subtitles and share many words (you, hello,
// essen), so each word counts for the language where it ranks better. A
// word with ä, ö, ü or ß counts twice for German. A tie is English.
func (s *Store) GuessTranslationLang(ctx context.Context, texts []string) (string, error) {
	var words []string
	umlauts := 0
	for _, text := range texts {
		for _, w := range strings.FieldsFunc(strings.ToLower(text), func(r rune) bool { return !unicode.IsLetter(r) }) {
			if len(words) == maxGuessWords {
				break
			}
			if strings.ContainsAny(w, "äöüß") {
				umlauts++
			}
			words = append(words, w)
		}
	}
	if len(words) == 0 {
		return "en", nil
	}
	unique := map[string]bool{}
	args := []any{}
	for _, w := range words {
		if !unique[w] {
			unique[w] = true
			args = append(args, w)
		}
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT word, lang, rank FROM word_frequency_lang
		 WHERE lang IN ('en', 'de') AND word IN (?`+strings.Repeat(", ?", len(args)-1)+`)`, args...)
	if err != nil {
		return "", fmt.Errorf("guess translation lang: %w", err)
	}
	ranks := map[string]map[string]int{"en": {}, "de": {}}
	for rows.Next() {
		var word, lang string
		var rank int
		if err := rows.Scan(&word, &lang, &rank); err != nil {
			rows.Close()
			return "", fmt.Errorf("scan frequency rank: %w", err)
		}
		ranks[lang][word] = rank
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return "", err
	}
	rows.Close()

	rankOf := func(lang, w string) int {
		if r, ok := ranks[lang][w]; ok {
			return r
		}
		return math.MaxInt
	}
	en, de := 0, 2*umlauts
	for _, w := range words {
		switch re, rd := rankOf("en", w), rankOf("de", w); {
		case re < rd:
			en++
		case rd < re:
			de++
		}
	}
	if de > en {
		return "de", nil
	}
	return "en", nil
}
