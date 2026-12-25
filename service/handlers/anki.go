package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"log"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"vocabulary_trainer/db"
	"vocabulary_trainer/models"
)

// Default bound for the Anki upload; overridable via main.go env config.
const defaultAnkiMaxBytes = 50 << 20

// AnkiHandler imports Anki deck exports (.apkg). Parse reads the file and
// returns its notes for the review list; the browser keeps them.
type AnkiHandler struct {
	Store *db.Store
	Audio *AudioHandler
	// MaxBytes / MaxRows bound the upload; zero means use the package defaults.
	MaxBytes int64
	MaxRows  int
}

func (h *AnkiHandler) maxBytes() int64 {
	if h.MaxBytes > 0 {
		return h.MaxBytes
	}
	return defaultAnkiMaxBytes
}

func (h *AnkiHandler) maxRows() int {
	if h.MaxRows > 0 {
		return h.MaxRows
	}
	return defaultCSVMaxRows
}

type ankiNoteTypeJSON struct {
	ID      int64    `json:"id"`
	Name    string   `json:"name"`
	Fields  []string `json:"fields"`
	Mapping []string `json:"mapping"`
}

type ankiNoteJSON struct {
	NoteType       int64    `json:"note_type"`
	Fields         []string `json:"fields"`
	Tags           []string `json:"tags"`
	Suspended      bool     `json:"suspended"`
	ExistingFields []int    `json:"existing_fields"`
}

type ankiParseResponse struct {
	Tag       string             `json:"tag"`
	NoteTypes []ankiNoteTypeJSON `json:"note_types"`
	Notes     []ankiNoteJSON     `json:"notes"`
}

// Parse reads an uploaded .apkg file and returns its note types, the
// guessed field mapping and the notes with cleaned field text.
func (h *AnkiHandler) Parse(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, h.maxBytes())
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			writeError(w, http.StatusRequestEntityTooLarge, "file too large: export the deck again without \"Include media\"")
			return
		}
		writeError(w, http.StatusBadRequest, "invalid multipart form")
		return
	}
	f, hdr, err := r.FormFile("file")
	if err != nil {
		writeError(w, http.StatusBadRequest, "file is required")
		return
	}
	defer f.Close()
	pkg, err := db.ReadAnkiPackage(f, hdr.Size)
	if errors.Is(err, db.ErrNotAnkiPackage) {
		writeError(w, http.StatusBadRequest, "not an Anki deck package (.apkg)")
		return
	}
	if err != nil {
		internalError(w, err)
		return
	}

	if len(pkg.Notes) > h.maxRows() {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("too many notes (max %d)", h.maxRows()))
		return
	}

	resp := ankiParseResponse{NoteTypes: []ankiNoteTypeJSON{}, Notes: []ankiNoteJSON{}}
	ctx := r.Context()
	existing, err := h.Store.ZhWordTextsByMatchKey(ctx, UserIDFromContext(ctx))
	if err != nil {
		internalError(w, err)
		return
	}
	values := map[int64][][]string{}
	for _, n := range pkg.Notes {
		fields := make([]string, len(n.Fields))
		for i, v := range n.Fields {
			fields[i] = cleanAnkiField(v)
		}
		values[n.NoteTypeID] = append(values[n.NoteTypeID], fields)
		tags := []string{}
		for _, t := range n.Tags {
			if lt := strings.ToLower(t); lt == "leech" || lt == "marked" {
				continue
			}
			if tag := ankiTag(t); tag != "" && !slices.Contains(tags, tag) {
				tags = append(tags, tag)
			}
		}
		resp.Notes = append(resp.Notes, ankiNoteJSON{
			NoteType: n.NoteTypeID, Fields: fields, Tags: tags, Suspended: n.Suspended,
			ExistingFields: h.existingAnkiFields(ctx, existing, fields),
		})
	}
	resp.Tag = suggestAnkiTag(pkg.Notes)
	for _, nt := range pkg.NoteTypes {
		if len(values[nt.ID]) == 0 {
			continue // a note type the deck does not use
		}
		resp.NoteTypes = append(resp.NoteTypes, ankiNoteTypeJSON{
			ID: nt.ID, Name: nt.Name, Fields: nt.Fields,
			Mapping: h.guessAnkiMapping(ctx, nt.Fields, values[nt.ID]),
		})
	}
	writeJSON(w, http.StatusOK, resp)
}

var (
	ankiSoundRe = regexp.MustCompile(`\[sound:[^\]]*\]`)
	ankiClozeRe = regexp.MustCompile(`\{\{c\d+::(.*?)(::[^}]*)?\}\}`)
	ankiBreakRe = regexp.MustCompile(`(?i)<br\s*/?>|</(div|p|li)>`)
	ankiTagRe   = regexp.MustCompile(`<[^>]*>`)
)

// cleanAnkiField turns Anki field HTML into plain text: no sound tags,
// cloze text without markup, one line per <br>, <div> or <p>.
func cleanAnkiField(v string) string {
	v = ankiSoundRe.ReplaceAllString(v, "")
	v = ankiClozeRe.ReplaceAllString(v, "$1")
	v = ankiBreakRe.ReplaceAllString(v, "\n")
	v = ankiTagRe.ReplaceAllString(v, "")
	v = html.UnescapeString(v)
	var lines []string
	for _, line := range strings.Split(v, "\n") {
		if line = strings.Join(strings.Fields(line), " "); line != "" {
			lines = append(lines, line)
		}
	}
	return strings.Join(lines, "\n")
}

// Column names of an Anki field mapping.
const (
	ankiChinese     = "chinese"
	ankiTraditional = "traditional"
	ankiPinyin      = "pinyin"
	ankiIgnore      = "ignore"
)

// ankiGuessSample bounds the notes per note type that the guess reads.
const ankiGuessSample = 200

var ankiFieldHints = []struct {
	column string
	names  []string
}{
	{ankiTraditional, []string{"traditional", "繁"}},
	{ankiChinese, []string{"hanzi", "simplified", "chinese", "汉字", "中文", "简体", "character"}},
	{ankiPinyin, []string{"pinyin", "拼音", "reading"}},
	{"en", []string{"english", "englisch"}},
	{"de", []string{"deutsch", "german", "bedeutung", "übersetzung"}},
	{"meaning", []string{"meaning", "translation", "definition"}},
}

func ankiFieldHint(name string) string {
	name = strings.ToLower(name)
	for _, h := range ankiFieldHints {
		for _, n := range h.names {
			if strings.Contains(name, n) {
				return h.column
			}
		}
	}
	return ""
}

// ankiFieldKind returns "cjk", "pinyin", "latin" or "" (empty field) for
// the values most of the notes have in one field.
func ankiFieldKind(values []string) string {
	counts := map[string]int{}
	total := 0
	for _, v := range values {
		if v == "" {
			continue
		}
		total++
		switch {
		case isMostlyCJK(v):
			counts["cjk"]++
		case isPinyinText(v):
			counts["pinyin"]++
		default:
			counts["latin"]++
		}
	}
	for _, kind := range []string{"cjk", "pinyin", "latin"} {
		if total > 0 && counts[kind]*2 > total {
			return kind
		}
	}
	if total > 0 {
		return "latin"
	}
	return ""
}

func isMostlyCJK(v string) bool {
	cjk, other := 0, 0
	for _, r := range v {
		switch {
		case unicode.Is(unicode.Han, r):
			cjk++
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			other++
		}
	}
	return cjk > 0 && cjk >= other
}

var pinyinSyllableRe = regexp.MustCompile(`^[a-zāáǎàēéěèīíǐìōóǒòūúǔùüǖǘǚǜ]+[1-5]?$`)

// isPinyinText reports whether every word of v is a pinyin syllable group
// and at least one has a tone mark or a tone number.
func isPinyinText(v string) bool {
	words := strings.FieldsFunc(strings.ToLower(v), func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsPunct(r)
	})
	toned := false
	for _, w := range words {
		if !pinyinSyllableRe.MatchString(w) {
			return false
		}
		if strings.ContainsAny(w, "āáǎàēéěèīíǐìōóǒòūúǔùǖǘǚǜ12345") {
			toned = true
		}
	}
	return toned
}

// guessAnkiMapping maps each field of a note type to a column: field names
// first, then the content. The Chinese word is the shortest Chinese field;
// longer ones (example sentences) are ignored. Without any meaning field
// name, every Latin field gets a language from its content, but each
// language only once.
func (h *AnkiHandler) guessAnkiMapping(ctx context.Context, names []string, notes [][]string) []string {
	if len(notes) > ankiGuessSample {
		notes = notes[:ankiGuessSample]
	}
	mapping := make([]string, len(names))
	kinds := make([]string, len(names))
	hints := make([]string, len(names))
	avgLen := make([]float64, len(names))
	column := func(i int) []string {
		var vals []string
		for _, n := range notes {
			if i < len(n) {
				vals = append(vals, n[i])
			}
		}
		return vals
	}
	hasMeaningHint := false
	for i, name := range names {
		mapping[i] = ankiIgnore
		vals := column(i)
		kinds[i] = ankiFieldKind(vals)
		hints[i] = ankiFieldHint(name)
		if hints[i] == "en" || hints[i] == "de" || hints[i] == "meaning" {
			hasMeaningHint = true
		}
		runes, n := 0, 0
		for _, v := range vals {
			if v != "" {
				runes += utf8.RuneCountInString(v)
				n++
			}
		}
		if n > 0 {
			avgLen[i] = float64(runes) / float64(n)
		}
	}

	pick := func(match func(i int) bool) int {
		best := -1
		for i := range names {
			if mapping[i] == ankiIgnore && match(i) && (best < 0 || avgLen[i] < avgLen[best]) {
				best = i
			}
		}
		return best
	}
	if i := pick(func(i int) bool { return kinds[i] == "cjk" && hints[i] == ankiChinese }); i >= 0 {
		mapping[i] = ankiChinese
	} else if i := pick(func(i int) bool { return kinds[i] == "cjk" && hints[i] != ankiTraditional }); i >= 0 {
		mapping[i] = ankiChinese
	}
	if i := pick(func(i int) bool { return kinds[i] == "cjk" && hints[i] == ankiTraditional }); i >= 0 {
		mapping[i] = ankiTraditional
	} else if c := slices.Index(mapping, ankiChinese); c >= 0 {
		chinese := column(c)
		if i := pick(func(i int) bool { return kinds[i] == "cjk" && h.isTraditionalOf(ctx, column(i), chinese) }); i >= 0 {
			mapping[i] = ankiTraditional
		}
	}
	if i := pick(func(i int) bool { return kinds[i] == ankiPinyin || (kinds[i] != "" && hints[i] == ankiPinyin) }); i >= 0 {
		mapping[i] = ankiPinyin
	}

	used := map[string]bool{}
	for i := range names {
		if mapping[i] != ankiIgnore || kinds[i] != "latin" {
			continue
		}
		lang := hints[i]
		switch {
		case lang == "en" || lang == "de":
		case lang == "meaning" || !hasMeaningHint:
			guess, err := h.Store.GuessTranslationLang(ctx, column(i))
			if err != nil {
				guess = "en"
			}
			if lang != "meaning" && used[guess] {
				continue
			}
			lang = guess
		default:
			continue
		}
		mapping[i] = lang
		used[lang] = true
	}
	return mapping
}

// ankiTag turns an Anki deck or tag name into a tag of this app:
// "Chinese::HSK1" → "anki-chinese-hsk1". It keeps letters (Chinese
// included) and digits, and is at most 50 characters long.
func ankiTag(name string) string {
	var b strings.Builder
	b.WriteString("anki")
	dash := true
	for _, r := range strings.ToLower(name) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			if dash {
				b.WriteByte('-')
				dash = false
			}
			b.WriteRune(r)
		} else {
			dash = true
		}
	}
	tag := b.String()
	if tag == "anki" {
		return ""
	}
	if runes := []rune(tag); len(runes) > 50 {
		tag = strings.TrimRight(string(runes[:50]), "-")
	}
	return tag
}

// suggestAnkiTag returns the tag for the whole import: the deck all notes
// share ("Chinese::HSK1" for its subdecks), else the deck with most notes.
func suggestAnkiTag(notes []models.AnkiNote) string {
	var common []string
	first := true
	counts := map[string]int{}
	for _, n := range notes {
		for _, d := range n.Decks {
			counts[d]++
			parts := strings.Split(d, "::")
			if first {
				common, first = parts, false
				continue
			}
			i := 0
			for i < len(common) && i < len(parts) && common[i] == parts[i] {
				i++
			}
			common = common[:i]
		}
	}
	deck := strings.Join(common, "::")
	if deck == "" {
		for d, c := range counts {
			if deck == "" || c > counts[deck] || (c == counts[deck] && d < deck) {
				deck = d
			}
		}
	}
	if tag := ankiTag(deck); tag != "" {
		return tag
	}
	return "anki"
}

// existingAnkiFields returns the indexes of the Chinese fields that are a
// word the learner has (same match rule as the CSV upload; a traditional
// field matches its simplified word).
func (h *AnkiHandler) existingAnkiFields(ctx context.Context, existing map[string]string, fields []string) []int {
	idx := []int{}
	for i, v := range fields {
		if v == "" || !isMostlyCJK(v) {
			continue
		}
		if _, ok := existing[db.ZhMatchKey(v)]; ok {
			idx = append(idx, i)
			continue
		}
		if simp, _, err := h.Store.ChineseForms(ctx, v); err == nil && simp != v {
			if _, ok := existing[db.ZhMatchKey(simp)]; ok {
				idx = append(idx, i)
			}
		}
	}
	return idx
}

// isTraditionalOf reports whether most values are the traditional form of
// (or the same as) the Chinese word of their note, and one differs.
func (h *AnkiHandler) isTraditionalOf(ctx context.Context, values, chinese []string) bool {
	match, differ, total := 0, 0, 0
	for i, v := range values {
		if v == "" || i >= len(chinese) {
			continue
		}
		total++
		if v == chinese[i] {
			match++
			continue
		}
		if simp, _, err := h.Store.ChineseForms(ctx, v); err == nil && simp == chinese[i] {
			match++
			differ++
		}
	}
	return differ > 0 && match*2 > total
}

type ankiImportWord struct {
	Chinese      string              `json:"chinese"`
	Pinyin       string              `json:"pinyin"`
	Traditional  string              `json:"traditional"`
	Translations map[string][]string `json:"translations"`
	Tags         []string            `json:"tags"`
}

type ankiImportRequest struct {
	Tags []string `json:"tags"`
	// Existing words: "add" (default) keeps their translations and adds
	// the new ones; "replace" replaces translations and pinyin. Both keep
	// the word's tags and add the import tags.
	Existing string           `json:"existing"`
	Words    []ankiImportWord `json:"words"`
}

// maxWordTags bounds the tags of one imported word, as the CSV upload does.
const maxWordTags = 20

// Import adds the words the learner checked in the review list.
func (h *AnkiHandler) Import(w http.ResponseWriter, r *http.Request) {
	if rejectLibraryWrite(w, r) {
		return
	}
	var req ankiImportRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	tags, msg := cleanImportTags(req.Tags)
	if msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}
	if len(tags) == 0 {
		writeError(w, http.StatusBadRequest, "tags is required")
		return
	}
	switch req.Existing {
	case "":
		req.Existing = "add"
	case "add", "replace":
	default:
		writeError(w, http.StatusBadRequest, "existing must be add or replace")
		return
	}
	if len(req.Words) > h.maxRows() {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("too many words (max %d)", h.maxRows()))
		return
	}

	ctx := r.Context()
	userID := UserIDFromContext(ctx)
	existing, err := h.Store.ZhWordTextsByMatchKey(ctx, userID)
	if err != nil {
		internalError(w, err)
		return
	}
	imported, updated, skipped := 0, 0, 0
	var ttsTasks []ttsTask
	for _, word := range req.Words {
		zhText := strings.TrimSpace(word.Chinese)
		translations, sources := cleanImportTranslations(word.Translations)
		if zhText == "" || len(translations) == 0 {
			skipped++
			continue
		}
		zhText, traditional := canonicalZhText(ctx, h.Store, existing, zhText)
		if t := strings.TrimSpace(word.Traditional); t != "" {
			traditional = t
		}
		pinyin := strings.TrimSpace(word.Pinyin)
		if pinyin == "" {
			pinyin = toPinyin(zhText)
		}
		wordTags := append([]string(nil), tags...)
		for _, t := range word.Tags {
			t = strings.TrimSpace(t)
			if t != "" && utf8.RuneCountInString(t) <= 50 && len(wordTags) < maxWordTags && !slices.Contains(wordTags, t) {
				wordTags = append(wordTags, t)
			}
		}

		exists, err := h.Store.IsZhWordForUser(ctx, userID, zhText)
		if err != nil {
			log.Printf("anki import IsZhWordForUser %q: %v", zhText, err)
			skipped++
			continue
		}
		if !exists {
			id, err := h.Store.CreateWord(ctx, userID, models.CreateWordRequest{
				ZhText: zhText, Pinyin: pinyin, Traditional: traditional,
				Translations: translations, TranslationSources: sources, Tags: wordTags,
			})
			if err != nil {
				log.Printf("anki import CreateWord %q: %v", zhText, err)
				skipped++
				continue
			}
			ttsTasks = append(ttsTasks, ttsTask{id: id, text: zhText})
			imported++
			continue
		}
		id, err := h.updateImportedWord(ctx, userID, zhText, req.Existing, pinyin, traditional, translations, sources, wordTags)
		if err != nil {
			log.Printf("anki import update %q: %v", zhText, err)
			skipped++
			continue
		}
		ttsTasks = append(ttsTasks, ttsTask{id: id, text: zhText, regen: true})
		updated++
	}
	runTTSTasks(h.Audio, ttsTasks)
	writeJSON(w, http.StatusOK, map[string]int{
		"imported": imported,
		"updated":  updated,
		"total":    imported + updated,
		"skipped":  skipped,
	})
}

// updateImportedWord updates a word the learner has (see
// ankiImportRequest.Existing) and returns its id.
func (h *AnkiHandler) updateImportedWord(ctx context.Context, userID int64, zhText, mode, pinyin, traditional string, translations, sources map[string][]string, tags []string) (int64, error) {
	id, err := h.Store.GetWordIDByZhText(ctx, userID, zhText)
	if err != nil {
		return 0, err
	}
	cur, err := h.Store.GetWordByID(ctx, userID, id)
	if err != nil {
		return 0, err
	}
	allTags := append([]string(nil), cur.Tags...)
	for _, t := range tags {
		if !slices.Contains(allTags, t) {
			allTags = append(allTags, t)
		}
	}
	req := models.UpdateWordRequest{ZhText: cur.ZhText, Pinyin: pinyin, Tags: allTags,
		Translations: translations, TranslationSources: sources}
	if mode == "replace" {
		if traditional != "" {
			req.Traditional = &traditional
		}
		return id, h.Store.UpdateWord(ctx, userID, id, req)
	}
	if cur.Pinyin != nil && *cur.Pinyin != "" {
		req.Pinyin = *cur.Pinyin
	}
	req.Translations, req.TranslationSources = map[string][]string{}, map[string][]string{}
	for lang, texts := range cur.Translations {
		req.Translations[lang] = append([]string(nil), texts...)
		req.TranslationSources[lang] = append([]string(nil), cur.TranslationSources[lang]...)
		for len(req.TranslationSources[lang]) < len(texts) {
			req.TranslationSources[lang] = append(req.TranslationSources[lang], "user")
		}
	}
	for lang, texts := range translations {
		for _, text := range texts {
			if !slices.ContainsFunc(req.Translations[lang], func(t string) bool { return strings.EqualFold(t, text) }) {
				req.Translations[lang] = append(req.Translations[lang], text)
				req.TranslationSources[lang] = append(req.TranslationSources[lang], "user")
			}
		}
	}
	return id, h.Store.UpdateWord(ctx, userID, id, req)
}

// cleanImportTags trims tags, drops empty ones and duplicates, and returns
// an error message for a tag that is too long or too many tags.
func cleanImportTags(raw []string) ([]string, string) {
	var tags []string
	for _, t := range raw {
		t = strings.TrimSpace(t)
		if t == "" || slices.Contains(tags, t) {
			continue
		}
		if utf8.RuneCountInString(t) > 50 {
			return nil, "tag too long (max 50 characters)"
		}
		tags = append(tags, t)
	}
	if len(tags) > maxWordTags {
		return nil, "too many tags (max 20)"
	}
	return tags, ""
}

// cleanImportTranslations trims the translations, drops empty ones and
// duplicates, and marks them as the learner's own (source user).
func cleanImportTranslations(raw map[string][]string) (map[string][]string, map[string][]string) {
	translations, sources := map[string][]string{}, map[string][]string{}
	for lang, texts := range raw {
		lang = strings.ToLower(strings.TrimSpace(lang))
		for _, text := range texts {
			text = strings.TrimSpace(text)
			if lang == "" || text == "" || slices.Contains(translations[lang], text) {
				continue
			}
			translations[lang] = append(translations[lang], text)
			sources[lang] = append(sources[lang], "user")
		}
	}
	return translations, sources
}
