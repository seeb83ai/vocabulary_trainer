package handlers

import (
	"bufio"
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"log"
	"math/rand"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"vocabulary_trainer/db"
	"vocabulary_trainer/models"
)

// Default DoS bounds for the CSV upload path; overridable via main.go env config.
const (
	defaultCSVMaxBytes = 8 << 20 // 8 MB request-body cap
	defaultCSVMaxRows  = 5000    // max data rows per upload
	ttsWorkers         = 4       // bound on concurrent background TTS jobs
)

type UploadCSVHandler struct {
	Store *db.Store
	Audio *AudioHandler
	// MaxBytes / MaxRows bound the upload; zero means use the package defaults.
	MaxBytes int64
	MaxRows  int
}

func (h *UploadCSVHandler) maxBytes() int64 {
	if h.MaxBytes > 0 {
		return h.MaxBytes
	}
	return defaultCSVMaxBytes
}

func (h *UploadCSVHandler) maxRows() int {
	if h.MaxRows > 0 {
		return h.MaxRows
	}
	return defaultCSVMaxRows
}

func (h *UploadCSVHandler) UploadCSV(w http.ResponseWriter, r *http.Request) {
	if rejectLibraryWrite(w, r) {
		return
	}
	// Cap the request body so an oversized upload can't exhaust memory/disk.
	r.Body = http.MaxBytesReader(w, r.Body, h.maxBytes())
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			writeError(w, http.StatusRequestEntityTooLarge, "upload too large")
			return
		}
		writeError(w, http.StatusBadRequest, "invalid multipart form")
		return
	}

	// Parse and validate tags (required).
	tags, msg := cleanImportTags(strings.Split(r.FormValue("tags"), ","))
	if msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}
	if len(tags) == 0 {
		writeError(w, http.StatusBadRequest, "tags is required")
		return
	}

	startTrainingCount := 0
	if v := r.FormValue("start_training_count"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			writeError(w, http.StatusBadRequest, "invalid start_training_count")
			return
		}
		startTrainingCount = n
	}

	defaultSource := r.FormValue("default_source")
	switch defaultSource {
	case "":
		defaultSource = "user"
	case "user", "cedict":
	default:
		writeError(w, http.StatusBadRequest, "default_source must be user or cedict")
		return
	}

	f, _, err := r.FormFile("file")
	if err != nil {
		writeError(w, http.StatusBadRequest, "file is required")
		return
	}
	defer f.Close()

	// The download of the vocabulary and Excel write a BOM at the start.
	file := bufio.NewReader(f)
	if bom, _ := file.Peek(3); string(bom) == "\uFEFF" {
		file.Discard(3)
	}
	reader := csv.NewReader(file)
	reader.TrimLeadingSpace = true

	header, err := reader.Read()
	if err != nil {
		writeError(w, http.StatusBadRequest, "could not read CSV header")
		return
	}
	if len(header) < 2 {
		writeError(w, http.StatusBadRequest, "CSV must have at least 2 columns: chinese, <lang>")
		return
	}
	if !strings.EqualFold(strings.TrimSpace(header[0]), "chinese") {
		writeError(w, http.StatusBadRequest, "first CSV column must be 'chinese'")
		return
	}
	hasPinyin := strings.EqualFold(strings.TrimSpace(header[1]), "pinyin")
	langStart := 1
	if hasPinyin {
		langStart = 2
		if len(header) < 3 {
			writeError(w, http.StatusBadRequest, "CSV with pinyin column must have at least 3 columns: chinese, pinyin, <lang>")
			return
		}
	}
	// Every column after chinese[/pinyin] is a language, except an optional
	// "source" column that sets user or cedict per row, an optional "tags"
	// column, and the progress columns of the download, which are not read.
	type langCol struct {
		idx  int
		lang string
	}
	sourceIdx, tagsIdx := -1, -1
	var langCols []langCol
	for i := langStart; i < len(header); i++ {
		name := strings.ToLower(strings.TrimSpace(header[i]))
		switch name {
		case "source":
			sourceIdx = i
		case "tags":
			tagsIdx = i
		case "level", "accuracy", "attempts", "due date":
		case "translations":
			writeError(w, http.StatusBadRequest, "the column 'Translations' of an older download mixes the languages: download the vocabulary again, or use one column per language (en, de)")
			return
		default:
			if !slices.Contains(dictLangs, name) {
				writeError(w, http.StatusBadRequest, fmt.Sprintf("unknown CSV column %q: use a language (en, de), source or tags", header[i]))
				return
			}
			langCols = append(langCols, langCol{idx: i, lang: name})
		}
	}
	if len(langCols) == 0 {
		writeError(w, http.StatusBadRequest, "CSV needs at least one language column besides 'source'")
		return
	}

	userID := UserIDFromContext(r.Context())
	ctx := r.Context()

	// Read all data rows up front, enforcing the row cap before importing
	// anything so an over-cap upload is rejected atomically (no partial import).
	var rows [][]string
	for {
		row, err := reader.Read()
		if err != nil {
			break // io.EOF or parse error — stop reading
		}
		rows = append(rows, row)
		if len(rows) > h.maxRows() {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("too many rows (max %d)", h.maxRows()))
			return
		}
	}

	var importedIDs []int64
	var updatedIDs []int64
	var ttsTasks []ttsTask
	skipped := 0
	intake, err := h.Store.NewWordIntake(ctx, userID, db.IntakeOptions{Replace: true, ClearReview: true, ToPinyin: toPinyin})
	if err != nil {
		internalError(w, err)
		return
	}

	for _, row := range rows {
		if len(row) < langStart+1 {
			skipped++
			continue
		}
		pinyin := ""
		if hasPinyin {
			pinyin = row[1]
		}

		rowSource := defaultSource
		if sourceIdx >= 0 && sourceIdx < len(row) {
			if v := strings.ToLower(strings.TrimSpace(row[sourceIdx])); v != "" {
				if v != "user" && v != "cedict" {
					skipped++
					continue
				}
				rowSource = v
			}
		}

		translations := map[string][]string{}
		sources := map[string][]string{}
		for _, col := range langCols {
			if col.idx >= len(row) {
				continue
			}
			for _, seg := range splitCSVCell(row[col.idx]) {
				translations[col.lang] = append(translations[col.lang], seg)
				sources[col.lang] = append(sources[col.lang], rowSource)
			}
		}
		rowTags := slices.Clone(tags)
		if tagsIdx >= 0 && tagsIdx < len(row) {
			for _, t := range splitCSVCell(row[tagsIdx]) {
				if !slices.Contains(rowTags, t) {
					rowTags = append(rowTags, t)
				}
			}
		}

		zhText, traditional := simplifiedZhText(ctx, h.Store, row[0])
		word, err := intake.Save(ctx, models.CreateWordRequest{
			ZhText:             zhText,
			Pinyin:             pinyin,
			Translations:       translations,
			TranslationSources: sources,
			Tags:               rowTags,
			Traditional:        traditional,
		})
		if err != nil {
			logSaveError("upload-csv", zhText, err)
			skipped++
			continue
		}
		if h.Audio != nil {
			ttsTasks = append(ttsTasks, ttsTask{id: word.ID, text: word.ZhText})
		}
		if word.Created {
			importedIDs = append(importedIDs, word.ID)
		} else {
			updatedIDs = append(updatedIDs, word.ID)
		}
	}

	runTTSTasks(h.Audio, ttsTasks)

	// Apply start_training to a random subset of all processed words.
	allIDs := append(importedIDs, updatedIDs...)
	if startTrainingCount > len(allIDs) {
		startTrainingCount = len(allIDs)
	}
	if startTrainingCount > 0 {
		rand.Shuffle(len(allIDs), func(i, j int) { allIDs[i], allIDs[j] = allIDs[j], allIDs[i] })
		for _, id := range allIDs[:startTrainingCount] {
			if err := h.Store.EnterTraining(ctx, userID, id); err != nil {
				log.Printf("upload-csv EnterTraining %d: %v", id, err)
			}
		}
	}

	writeJSON(w, http.StatusOK, map[string]int{
		"imported": len(importedIDs),
		"updated":  len(updatedIDs),
		"total":    len(importedIDs) + len(updatedIDs),
		"skipped":  skipped,
	})
}

// splitCSVCell splits the values of a cell at ";", trims them and drops empty
// ones. "\;" is a semicolon in a value (csvList in vocab-download.js).
func splitCSVCell(cell string) []string {
	var values []string
	for _, v := range strings.Split(strings.ReplaceAll(cell, `\;`, "\x00"), ";") {
		if v = strings.TrimSpace(strings.ReplaceAll(v, "\x00", ";")); v != "" {
			values = append(values, v)
		}
	}
	return values
}

// simplifiedZhText returns the text an imported word is stored under: a word
// in traditional characters becomes the simplified word, with the input as
// its traditional form.
func simplifiedZhText(ctx context.Context, store *db.Store, zhText string) (string, string) {
	simp, trad, err := store.ChineseForms(ctx, zhText)
	if err != nil {
		log.Printf("import ChineseForms %q: %v", zhText, err)
		return zhText, ""
	}
	if simp == strings.TrimSpace(zhText) {
		trad = ""
	}
	return simp, trad
}

// logSaveError logs why an import skips a word, except when the word itself
// is not valid.
func logSaveError(source, zhText string, err error) {
	var invalid db.InvalidWordError
	if !errors.As(err, &invalid) {
		log.Printf("%s: save %q: %v", source, zhText, err)
	}
}

// ttsTask records a deferred TTS generation to run in a bounded pool.
type ttsTask struct {
	id   int64
	text string
}

// runTTSTasks runs the deferred TTS jobs in a background worker pool with
// bounded concurrency so a large import can't spawn thousands of TTS
// goroutines.
func runTTSTasks(audio *AudioHandler, tasks []ttsTask) {
	if audio == nil || len(tasks) == 0 {
		return
	}
	go func() {
		sem := make(chan struct{}, ttsWorkers)
		var wg sync.WaitGroup
		for _, t := range tasks {
			sem <- struct{}{}
			wg.Add(1)
			go func(t ttsTask) {
				defer wg.Done()
				defer func() { <-sem }()
				audio.GenerateAsync(t.id, t.text)
			}(t)
		}
		wg.Wait()
	}()
}
