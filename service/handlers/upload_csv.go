package handlers

import (
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"log"
	"math/rand"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"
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
	Store uploadCSVStore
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
	rawTags := strings.TrimSpace(r.FormValue("tags"))
	if rawTags == "" {
		writeError(w, http.StatusBadRequest, "tags is required")
		return
	}
	var tags []string
	for _, t := range strings.Split(rawTags, ",") {
		t = strings.TrimSpace(t)
		if t == "" {
			continue
		}
		if utf8.RuneCountInString(t) > 50 {
			writeError(w, http.StatusBadRequest, "tag too long (max 50 characters)")
			return
		}
		tags = append(tags, t)
	}
	if len(tags) == 0 {
		writeError(w, http.StatusBadRequest, "tags is required")
		return
	}
	if len(tags) > 20 {
		writeError(w, http.StatusBadRequest, "too many tags (max 20)")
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

	reader := csv.NewReader(f)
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
	// "source" column that sets user or cedict per row.
	type langCol struct {
		idx  int
		lang string
	}
	sourceIdx := -1
	var langCols []langCol
	for i := langStart; i < len(header); i++ {
		name := strings.ToLower(strings.TrimSpace(header[i]))
		if name == "source" && sourceIdx < 0 {
			sourceIdx = i
			continue
		}
		langCols = append(langCols, langCol{idx: i, lang: name})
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
	// A variant of a word the learner has (花（动词） for 花 (动词)) updates
	// that word and keeps its spelling (issue #631).
	existing, err := h.Store.ZhWordTextsByMatchKey(ctx, userID)
	if err != nil {
		internalError(w, err)
		return
	}

	for _, row := range rows {
		if len(row) < langStart+1 {
			skipped++
			continue
		}
		zhText := strings.TrimSpace(row[0])
		pinyin := ""
		if hasPinyin && len(row) > 1 {
			pinyin = strings.TrimSpace(row[1])
		} else if !hasPinyin {
			pinyin = toPinyin(zhText)
		}
		if zhText == "" {
			skipped++
			continue
		}
		zhText, traditional := canonicalZhText(ctx, h.Store, existing, zhText)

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
			for _, seg := range strings.Split(row[col.idx], ";") {
				seg = strings.TrimSpace(seg)
				if seg != "" {
					translations[col.lang] = append(translations[col.lang], seg)
					sources[col.lang] = append(sources[col.lang], rowSource)
				}
			}
		}
		totalTr := 0
		for _, v := range translations {
			totalTr += len(v)
		}
		if totalTr == 0 {
			skipped++
			continue
		}

		req := models.CreateWordRequest{
			ZhText:             zhText,
			Pinyin:             pinyin,
			Translations:       translations,
			TranslationSources: sources,
			Tags:               tags,
			Traditional:        traditional,
		}

		exists, err := h.Store.IsZhWordForUser(ctx, userID, zhText)
		if err != nil {
			log.Printf("upload-csv IsZhWordForUser %q: %v", zhText, err)
			skipped++
			continue
		}

		if !exists {
			id, err := h.Store.CreateWord(ctx, userID, req)
			if err != nil {
				log.Printf("upload-csv CreateWord %q: %v", zhText, err)
				skipped++
				continue
			}
			if h.Audio != nil {
				ttsTasks = append(ttsTasks, ttsTask{id: id, text: zhText})
			}
			importedIDs = append(importedIDs, id)
		} else {
			id, err := h.Store.GetWordIDByZhText(ctx, userID, zhText)
			if err != nil || id == 0 {
				log.Printf("upload-csv GetWordIDByZhText %q: %v", zhText, err)
				skipped++
				continue
			}
			updateReq := models.UpdateWordRequest{
				ZhText:             req.ZhText,
				Pinyin:             req.Pinyin,
				Translations:       req.Translations,
				TranslationSources: req.TranslationSources,
				Tags:               req.Tags,
			}
			if traditional != "" {
				updateReq.Traditional = &traditional
			}
			if err := h.Store.UpdateWord(ctx, userID, id, updateReq); err != nil {
				log.Printf("upload-csv UpdateWord %q: %v", zhText, err)
				skipped++
				continue
			}
			if h.Audio != nil {
				ttsTasks = append(ttsTasks, ttsTask{id: id, text: zhText, regen: true})
			}
			updatedIDs = append(updatedIDs, id)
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
			if err := h.Store.AcknowledgeWord(ctx, userID, id); err != nil {
				log.Printf("upload-csv AcknowledgeWord %d: %v", id, err)
				continue
			}
			wd, err := h.Store.GetWordByID(ctx, userID, id)
			if err == nil && wd != nil {
				initComponents(ctx, h.Store, userID, id, wd.ZhText)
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

// canonicalZhText returns the text an imported word is stored under: a word
// in traditional characters becomes the simplified word, with the input as
// its traditional form, and a variant of a word the learner has (花（动词）
// for 花 (动词)) takes that word's spelling (issue #631). existing maps
// match keys to texts and gets the new word.
func canonicalZhText(ctx context.Context, store uploadCSVStore, existing map[string]string, zhText string) (string, string) {
	traditional := ""
	if simp, trad, err := store.ChineseForms(ctx, zhText); err != nil {
		log.Printf("import ChineseForms %q: %v", zhText, err)
	} else if simp != zhText {
		zhText, traditional = simp, trad
	}
	if text, ok := existing[db.ZhMatchKey(zhText)]; ok {
		zhText = text
	} else {
		existing[db.ZhMatchKey(zhText)] = zhText
	}
	return zhText, traditional
}

// ttsTask records a deferred TTS (re)generation to run in a bounded pool.
type ttsTask struct {
	id    int64
	text  string
	regen bool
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
				if t.regen {
					audio.RegenerateAsync(t.id, t.text)
				} else {
					audio.GenerateAsync(t.id, t.text)
				}
			}(t)
		}
		wg.Wait()
	}()
}
