package handlers

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
	"vocabulary_trainer/db"
	"vocabulary_trainer/tts"

	"github.com/go-chi/chi/v5"
)

// AudioHandler makes and serves the speech audio of Chinese text. The cached
// MP3 belongs to the text (t_{sha256}.mp3), so words, components and typed
// answers of all users share it.
type AudioHandler struct {
	Store    *db.Store
	AudioDir string // absolute path where MP3 files are stored, e.g. /data/audio
	// Synth synthesises speech for the given text. Defaults to tts.Synthesize
	// when nil; overridable in tests to exercise the failure path.
	Synth func(string) ([]byte, error)

	mu    sync.Mutex
	calls map[string]*speechCall // running speech calls by file path
}

// speechCall is a running speech call. err is set before done is closed.
type speechCall struct {
	done chan struct{}
	err  error
}

// ServeAudio handles GET /api/audio/{id}.
// It serves the MP3 for the text of the given zh word, generating it on demand if missing.
func (h *AudioHandler) ServeAudio(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid id")
		return
	}

	// Enforce word ownership BEFORE serving any cached file. Running this check
	// only in the lazy-generation branch left an IDOR: a cached file was
	// served to any authenticated user regardless of who owns the word.
	wd, err := h.Store.GetWordByID(r.Context(), UserIDFromContext(r.Context()), id)
	if err != nil {
		internalError(w, err)
		return
	}
	if wd == nil {
		writeError(w, http.StatusNotFound, "word not found")
		return
	}

	h.serveSpeech(w, r, wd.ZhText, fmt.Sprintf("word %d", id))
}

// radicalToCanonical maps radical-only Unicode codepoints (which TTS engines
// often mispronounce or cannot handle) to the standalone character they derive
// from and whose pronunciation the TTS should use instead.
var radicalToCanonical = map[rune]rune{
	'亻': '人', // person radical
	'刂': '刀', // knife radical
	'扌': '手', // hand radical
	'氵': '水', // water radical (3-dot)
	'灬': '火', // fire radical (bottom form)
	'犭': '犬', // dog radical
	'礻': '示', // spirit/altar radical
	'纟': '糸', // silk radical (simplified)
	'衤': '衣', // clothing radical
	'讠': '言', // speech radical (simplified)
	'钅': '金', // metal/gold radical (simplified)
	'饣': '食', // food radical (simplified)
}

// canonicalForTTS returns the pronounceable standalone character for TTS. If r
// is a known radical-only variant, it returns the canonical form; otherwise r.
func canonicalForTTS(r rune) rune {
	if c, ok := radicalToCanonical[r]; ok {
		return c
	}
	return r
}

// ServeComponentAudio handles GET /api/audio/component/{char}.
// It serves TTS audio for a single component character, generating on demand.
// Radical-variant characters (e.g. 扌) use the audio of their canonical
// pronounceable form (e.g. 手).
func (h *AudioHandler) ServeComponentAudio(w http.ResponseWriter, r *http.Request) {
	char := strings.TrimSpace(chi.URLParam(r, "char"))
	runes := []rune(char)
	if len(runes) != 1 {
		writeError(w, http.StatusBadRequest, "char must be a single character")
		return
	}

	h.serveSpeech(w, r, string(canonicalForTTS(runes[0])), fmt.Sprintf("component %q", char))
}

// maxTextAudioRunes caps the text ServeTextAudio sends to TTS: long enough for
// a typed sentence, short enough to keep the TTS proxy from being abused.
const maxTextAudioRunes = 40

// zhSentencePunct is the punctuation a typed Chinese answer may contain.
const zhSentencePunct = "，。！？、；：,.!?"

// isSpeakableZh reports whether s is Chinese text TTS may read aloud: only
// Han characters and sentence punctuation, with at least one Han character.
func isSpeakableZh(s string) bool {
	han := false
	for _, r := range s {
		switch {
		case unicode.Is(unicode.Han, r):
			han = true
		case strings.ContainsRune(zhSentencePunct, r):
		default:
			return false
		}
	}
	return han
}

// ServeTextAudio handles GET /api/audio/text?zh=….
// It serves TTS audio for Chinese text that is not one of the user's words,
// e.g. a wrong typed answer (issue #638).
func (h *AudioHandler) ServeTextAudio(w http.ResponseWriter, r *http.Request) {
	text := strings.TrimSpace(r.URL.Query().Get("zh"))
	if utf8.RuneCountInString(text) > maxTextAudioRunes || !isSpeakableZh(text) {
		writeError(w, http.StatusBadRequest, "zh must be Chinese text")
		return
	}

	h.serveSpeech(w, r, text, fmt.Sprintf("text %q", text))
}

// serveSpeech serves the MP3 of text. what names the request in the log.
func (h *AudioHandler) serveSpeech(w http.ResponseWriter, r *http.Request, text, what string) {
	path, err := h.prepare(text)
	if err != nil {
		log.Printf("tts generate %s: %v", what, err)
		writeError(w, http.StatusServiceUnavailable, "tts unavailable")
		return
	}
	f, err := os.Open(path)
	if err != nil {
		internalError(w, err)
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		internalError(w, err)
		return
	}

	// The URL of a word stays the same when its text changes, and the file of
	// the new text can be older than the file of the old text. So the client
	// must ask each time (no-cache), and only the ETag may give a 304: the zero
	// time turns Last-Modified off. The file time in the ETag changes when the
	// file was deleted and made again.
	hash := strings.TrimSuffix(filepath.Base(path), ".mp3")
	w.Header().Set("ETag", fmt.Sprintf(`"%s-%x"`, hash, info.ModTime().UnixNano()))
	w.Header().Set("Cache-Control", "public, no-cache")
	w.Header().Set("Content-Type", "audio/mpeg")
	http.ServeContent(w, r, "", time.Time{}, f)
}

// GenerateAsync makes the audio of a new or changed word if it is missing. It
// runs in a fire-and-forget context, so it logs a failure with the word ID.
func (h *AudioHandler) GenerateAsync(wordID int64, zhText string) {
	if _, err := h.prepare(zhText); err != nil {
		log.Printf("async tts generate word %d: %v", wordID, err)
	}
}

// speechPath returns the path of the MP3 of text.
func (h *AudioHandler) speechPath(text string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(text)))
	return filepath.Join(h.AudioDir, "t_"+hex.EncodeToString(sum[:])+".mp3")
}

// prepare returns the path of the MP3 of text and makes the file if it is
// missing. Requests for the same text at the same time share one speech call.
func (h *AudioHandler) prepare(text string) (string, error) {
	text = strings.TrimSpace(text)
	path := h.speechPath(text)

	h.mu.Lock()
	if _, err := os.Stat(path); err == nil {
		h.mu.Unlock()
		return path, nil
	}
	if call, ok := h.calls[path]; ok {
		h.mu.Unlock()
		<-call.done
		return path, call.err
	}
	// The error stays when generateToPath panics, so that waiters get it.
	call := &speechCall{done: make(chan struct{}), err: errors.New("speech call did not finish")}
	if h.calls == nil {
		h.calls = map[string]*speechCall{}
	}
	h.calls[path] = call
	h.mu.Unlock()

	defer func() {
		h.mu.Lock()
		delete(h.calls, path)
		h.mu.Unlock()
		close(call.done)
	}()
	call.err = h.generateToPath(path, text)
	return path, call.err
}

// Names of the MP3 files of older versions: {word id}.mp3 and
// c_{hex codepoint}.mp3 (a component).
var (
	oldWordFile      = regexp.MustCompile(`^([0-9]+)\.mp3$`)
	oldComponentFile = regexp.MustCompile(`^c_([0-9a-f]+)\.mp3$`)
)

// ConvertOldFiles gives the MP3 files of older versions the name of their
// text. When a text has more than one file, the file with the new name stays,
// else the newest one. An empty file is deleted. A file of a deleted word stays,
// because its text is not known. Call it before the server handles requests.
func (h *AudioHandler) ConvertOldFiles(ctx context.Context) error {
	entries, err := os.ReadDir(h.AudioDir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	type oldFile struct {
		info   os.FileInfo
		wordID int64  // 0 for a component
		text   string // "" for a word
	}
	var files []oldFile
	words := false
	for _, e := range entries {
		f := oldFile{}
		if m := oldWordFile.FindStringSubmatch(e.Name()); m != nil {
			if f.wordID, err = strconv.ParseInt(m[1], 10, 64); err != nil {
				continue
			}
			words = true
		} else if m := oldComponentFile.FindStringSubmatch(e.Name()); m != nil {
			char, err := strconv.ParseInt(m[1], 16, 32)
			if err != nil {
				continue
			}
			f.text = string(canonicalForTTS(rune(char)))
		} else {
			continue
		}
		if f.info, err = e.Info(); err != nil {
			return err
		}
		if f.info.Mode().IsRegular() {
			files = append(files, f)
		}
	}
	if len(files) == 0 {
		return nil
	}
	var texts map[int64]string
	if words {
		if texts, err = h.Store.ZhWordTexts(ctx); err != nil {
			return err
		}
	}
	slices.SortStableFunc(files, func(a, b oldFile) int { return b.info.ModTime().Compare(a.info.ModTime()) })

	renamed, deleted, unknown := 0, 0, 0
	for _, f := range files {
		text := f.text
		if f.wordID != 0 {
			text = texts[f.wordID]
		}
		old := filepath.Join(h.AudioDir, f.info.Name())
		if text == "" {
			unknown++
			continue
		}
		path := h.speechPath(text)
		_, err := os.Stat(path)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if err == nil || f.info.Size() == 0 {
			if err := os.Remove(old); err != nil {
				return err
			}
			deleted++
			continue
		}
		if err := os.Rename(old, path); err != nil {
			return err
		}
		renamed++
	}
	log.Printf("Audio files of older versions: %d renamed, %d deleted (duplicate or empty), %d kept (no word)", renamed, deleted, unknown)
	return nil
}

// generateToPath calls the TTS service and writes the result to mp3Path.
func (h *AudioHandler) generateToPath(mp3Path, text string) error {
	if err := os.MkdirAll(h.AudioDir, 0755); err != nil {
		return err
	}
	synth := h.Synth
	if synth == nil {
		synth = tts.Synthesize
	}
	data, err := synth(text)
	if err != nil {
		return err
	}
	if len(data) == 0 {
		return errors.New("empty audio")
	}
	return writeFileAtomic(mp3Path, data)
}

// writeFileAtomic writes data to a temporary file in the same folder and
// renames it, so that a reader never gets a part of the file.
func writeFileAtomic(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name()) // does nothing after the rename
	_, err = f.Write(data)
	if chmodErr := f.Chmod(0644); err == nil {
		err = chmodErr
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
