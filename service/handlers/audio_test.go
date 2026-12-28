package handlers_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"
	"vocabulary_trainer/db"
	"vocabulary_trainer/handlers"
	"vocabulary_trainer/models"
)

func newAudioRouter(audioH *handlers.AudioHandler, userID int64) http.Handler {
	api := newTestAPI(audioH.Store)
	api.Audio = audioH
	return newAPIRouter(api, handlers.WithUserID(userID))
}

// speechFile is the cached MP3 of a text.
func speechFile(dir, text string) string {
	return filepath.Join(dir, fmt.Sprintf("t_%x.mp3", sha256.Sum256([]byte(text))))
}

func seedSpeech(t *testing.T, dir, text, audio string) {
	t.Helper()
	if err := os.WriteFile(speechFile(dir, text), []byte(audio), 0644); err != nil {
		t.Fatalf("seed mp3: %v", err)
	}
}

// newSpeechHandler returns an audio handler with a fake speech service. The
// audio of a text is "mp3:<text>".
func newSpeechHandler(t *testing.T, s *db.Store) (*handlers.AudioHandler, *fakeTTS) {
	t.Helper()
	tts := &fakeTTS{}
	return &handlers.AudioHandler{Store: s, AudioDir: t.TempDir(), Synth: tts.synth}, tts
}

func getAudio(audioH *handlers.AudioHandler, userID int64, path string, header ...string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, path, nil)
	for i := 0; i < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	rec := httptest.NewRecorder()
	newAudioRouter(audioH, userID).ServeHTTP(rec, req)
	return rec
}

func dirNames(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	names := []string{}
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

// TestAudio_NotImmutable verifies that the audio handler does NOT mark
// responses as immutable. Marking them so means a regenerated MP3
// (e.g. after a zh_text edit) is served stale for up to a year. The
// existing handler set this and was flagged in the security review.
func TestAudio_NotImmutable(t *testing.T) {
	s := openTestDB(t)
	id := seedWord(t, s, "你好", "nǐ hǎo", []string{"hello"})

	tmpDir := t.TempDir()
	audioH := &handlers.AudioHandler{Store: s, AudioDir: tmpDir}
	seedSpeech(t, tmpDir, "你好", "fake-mp3")

	r := newAudioRouter(audioH, 2)

	req := httptest.NewRequest("GET", fmt.Sprintf("/api/audio/%d", id), nil)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d", rec.Code)
	}
	cc := rec.Header().Get("Cache-Control")
	if cc == "" {
		t.Fatal("Cache-Control header should be set")
	}
	if strings.Contains(cc, "immutable") {
		t.Errorf("Cache-Control must not include 'immutable' (causes stale audio after regeneration): %q", cc)
	}
	if !strings.Contains(cc, "must-revalidate") && !strings.Contains(cc, "no-cache") {
		t.Errorf("Cache-Control should require revalidation (must-revalidate or no-cache): %q", cc)
	}
}

// TestServeAudio_OtherUserForbidden verifies that the cached-audio path enforces
// word ownership: a user must not be able to fetch the cached audio of a word
// they do not own (IDOR). The ownership check must run BEFORE serving the file.
func TestServeAudio_OtherUserForbidden(t *testing.T) {
	s := openTestDB(t)
	// Word belongs to user 2 (seedWord default owner).
	id := seedWord(t, s, "你好", "nǐ hǎo", []string{"hello"})

	tmpDir := t.TempDir()
	audioH := &handlers.AudioHandler{Store: s, AudioDir: tmpDir}
	// Pre-seed a cached MP3 so the lazy-generation branch is skipped.
	seedSpeech(t, tmpDir, "你好", "fake-mp3")

	r := newAudioRouter(audioH, 999) // a different user

	req := httptest.NewRequest("GET", fmt.Sprintf("/api/audio/%d", id), nil)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("want 404 for non-owner, got %d (body: %s)", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "fake-mp3") {
		t.Errorf("must not serve cached audio to non-owner")
	}
}

// TestGenerateAsync_LogsErrorOnFailure asserts the fire-and-forget TTS helper
// logs a failure with word-ID context instead of swallowing the error.
func TestGenerateAsync_LogsErrorOnFailure(t *testing.T) {
	// Force generate() to fail deterministically: point AudioDir at a path whose
	// parent is a regular file, so os.MkdirAll cannot create the directory.
	tmp := t.TempDir()
	blocker := filepath.Join(tmp, "blocker")
	if err := os.WriteFile(blocker, []byte("x"), 0644); err != nil {
		t.Fatalf("seed blocker: %v", err)
	}
	audioH := &handlers.AudioHandler{AudioDir: filepath.Join(blocker, "audio")}

	var buf bytes.Buffer
	log.SetOutput(&buf)
	defer log.SetOutput(os.Stderr)

	audioH.GenerateAsync(4242, "你好")

	if !strings.Contains(buf.String(), "async tts generate word 4242") {
		t.Fatalf("expected async tts error log with word id, got: %q", buf.String())
	}
}

// TestServeAudio_TTSFailureLogged verifies that a TTS synthesis failure is
// logged with word-ID context (and surfaced as 503) instead of being swallowed.
func TestServeAudio_TTSFailureLogged(t *testing.T) {
	s := openTestDB(t)
	id := seedWord(t, s, "你好", "nǐ hǎo", []string{"hello"})

	var buf bytes.Buffer
	old := log.Writer()
	log.SetOutput(&buf)
	defer log.SetOutput(old)

	tmpDir := t.TempDir()
	audioH := &handlers.AudioHandler{
		Store:    s,
		AudioDir: tmpDir,
		Synth:    func(string) ([]byte, error) { return nil, fmt.Errorf("tts boom") },
	}

	r := newAudioRouter(audioH, 2)

	req := httptest.NewRequest("GET", fmt.Sprintf("/api/audio/%d", id), nil)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("want 503, got %d", rec.Code)
	}
	logged := buf.String()
	if !strings.Contains(logged, fmt.Sprint(id)) || !strings.Contains(logged, "tts boom") {
		t.Errorf("expected TTS failure logged with word-ID context, got: %q", logged)
	}
}

func TestServeComponentAudio_ServesPreCachedFile(t *testing.T) {
	tmpDir := t.TempDir()
	audioH := &handlers.AudioHandler{Store: openTestDB(t), AudioDir: tmpDir}

	seedSpeech(t, tmpDir, "木", "fake-mp3-wood")

	r := newAudioRouter(audioH, 2)

	req := httptest.NewRequest("GET", "/api/audio/component/"+url.PathEscape("木"), nil)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "fake-mp3-wood") {
		t.Errorf("want cached content, got %q", rec.Body.String())
	}
}

func TestServeComponentAudio_GeneratesOnDemand(t *testing.T) {
	tmpDir := t.TempDir()
	synthCalled := ""
	audioH := &handlers.AudioHandler{
		Store:    openTestDB(t),
		AudioDir: tmpDir,
		Synth:    func(text string) ([]byte, error) { synthCalled = text; return []byte("synth-mp3"), nil },
	}

	r := newAudioRouter(audioH, 2)

	req := httptest.NewRequest("GET", "/api/audio/component/"+url.PathEscape("女"), nil)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body.String())
	}
	if synthCalled != "女" {
		t.Errorf("want synth called with 女, got %q", synthCalled)
	}
	if _, err := os.Stat(speechFile(tmpDir, "女")); err != nil {
		t.Errorf("expected the file of 女 to exist after generation: %v", err)
	}
}

func TestServeComponentAudio_InvalidChar(t *testing.T) {
	audioH := &handlers.AudioHandler{Store: openTestDB(t), AudioDir: t.TempDir()}

	r := newAudioRouter(audioH, 2)

	// Multi-character value must be rejected with 400.
	req := httptest.NewRequest("GET", "/api/audio/component/"+url.PathEscape("木火"), nil)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("multi-char: want 400, got %d", rec.Code)
	}
}

func TestServeComponentAudio_RadicalUsesCanonicalFormForTTS(t *testing.T) {
	// Radical variant characters (e.g. 扌 U+624C) should have TTS generated
	// using the canonical/pronounceable character (手 U+624B), and share the
	// cached file of that character.
	cases := []struct {
		radical   string // the radical variant shown in the quiz
		canonical string // what TTS should receive
	}{
		{"扌", "手"}, // hand radical
		{"氵", "水"}, // water (3-dot)
		{"亻", "人"}, // person radical
		{"讠", "言"}, // speech radical
	}

	for _, tc := range cases {
		t.Run(tc.radical, func(t *testing.T) {
			tmpDir := t.TempDir()
			var synthGot string
			audioH := &handlers.AudioHandler{
				Store:    openTestDB(t),
				AudioDir: tmpDir,
				Synth:    func(text string) ([]byte, error) { synthGot = text; return []byte("synth-mp3"), nil },
			}

			r := newAudioRouter(audioH, 2)

			req := httptest.NewRequest("GET", "/api/audio/component/"+url.PathEscape(tc.radical), nil)
			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, req)

			if rec.Code != http.StatusOK {
				t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body.String())
			}
			if synthGot != tc.canonical {
				t.Errorf("TTS called with %q, want canonical %q", synthGot, tc.canonical)
			}
			if _, err := os.Stat(speechFile(tmpDir, tc.canonical)); err != nil {
				t.Errorf("expected the file of %s to exist after generation: %v", tc.canonical, err)
			}
		})
	}
}

// serveTextAudio sends GET /api/audio/text?zh=<zh> to the handler (issue #638).
func serveTextAudio(t *testing.T, audioH *handlers.AudioHandler, zh string) *httptest.ResponseRecorder {
	t.Helper()
	r := newAudioRouter(audioH, 2)
	req := httptest.NewRequest("GET", "/api/audio/text?zh="+url.QueryEscape(zh), nil)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	return rec
}

func TestServeTextAudio_GeneratesOnceAndCaches(t *testing.T) {
	var synthCalls []string
	audioH := &handlers.AudioHandler{
		Store:    openTestDB(t),
		AudioDir: t.TempDir(),
		Synth: func(text string) ([]byte, error) {
			synthCalls = append(synthCalls, text)
			return []byte("synth-mp3"), nil
		},
	}

	for i := 0; i < 2; i++ {
		rec := serveTextAudio(t, audioH, "这个")
		if rec.Code != http.StatusOK {
			t.Fatalf("request %d: want 200, got %d: %s", i, rec.Code, rec.Body.String())
		}
		if rec.Body.String() != "synth-mp3" {
			t.Errorf("request %d: want synthesised audio, got %q", i, rec.Body.String())
		}
	}
	if len(synthCalls) != 1 || synthCalls[0] != "这个" {
		t.Errorf("want one synth call with 这个, got %q", synthCalls)
	}
}

func TestServeTextAudio_SentenceWithPunctuation(t *testing.T) {
	var synthGot string
	audioH := &handlers.AudioHandler{
		Store:    openTestDB(t),
		AudioDir: t.TempDir(),
		Synth:    func(text string) ([]byte, error) { synthGot = text; return []byte("synth-mp3"), nil },
	}
	rec := serveTextAudio(t, audioH, " 你好，我是学生。 ")
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body.String())
	}
	if synthGot != "你好，我是学生。" {
		t.Errorf("want trimmed sentence sent to TTS, got %q", synthGot)
	}
}

func TestServeTextAudio_RejectsNonChineseText(t *testing.T) {
	cases := map[string]string{
		"empty":      "",
		"latin":      "abc",
		"mixed":      "这a",
		"pinyin":     "zhè",
		"only punct": "。",
		"path chars": "../这",
		"too long":   strings.Repeat("这", 41),
	}
	for name, zh := range cases {
		t.Run(name, func(t *testing.T) {
			synthCalled := false
			audioH := &handlers.AudioHandler{
				Store:    openTestDB(t),
				AudioDir: t.TempDir(),
				Synth:    func(string) ([]byte, error) { synthCalled = true; return []byte("x"), nil },
			}
			rec := serveTextAudio(t, audioH, zh)
			if rec.Code != http.StatusBadRequest {
				t.Errorf("want 400, got %d", rec.Code)
			}
			if synthCalled {
				t.Error("TTS must not be called for rejected text")
			}
		})
	}
}

func TestServeTextAudio_TTSFailure(t *testing.T) {
	audioH := &handlers.AudioHandler{
		Store:    openTestDB(t),
		AudioDir: t.TempDir(),
		Synth:    func(string) ([]byte, error) { return nil, fmt.Errorf("tts boom") },
	}
	rec := serveTextAudio(t, audioH, "这")
	if rec.Code != http.StatusServiceUnavailable {
		t.Errorf("want 503, got %d", rec.Code)
	}
}

func TestAudio_OneCallPerText(t *testing.T) {
	s := openTestDB(t)
	audioH, tts := newSpeechHandler(t, s)
	mine := seedWord(t, s, "手", "shǒu", []string{"hand"})
	other := newLearner(t, s)
	theirs := seedWordForUser(t, s, other, "手", "shǒu", []string{"hand"})

	for _, req := range []struct {
		userID int64
		path   string
	}{
		{2, fmt.Sprintf("/api/audio/%d", mine)},
		{other, fmt.Sprintf("/api/audio/%d", theirs)},
		{2, "/api/audio/text?zh=" + url.QueryEscape(" 手 ")},
		{2, "/api/audio/component/" + url.PathEscape("手")},
		{2, "/api/audio/component/" + url.PathEscape("扌")},
	} {
		rec := getAudio(audioH, req.userID, req.path)
		if rec.Code != http.StatusOK || rec.Body.String() != "mp3:手" {
			t.Errorf("%s = %d %q, want the audio of 手", req.path, rec.Code, rec.Body.String())
		}
	}
	if !slices.Equal(tts.calls, []string{"手"}) {
		t.Errorf("speech calls = %q, want one for 手", tts.calls)
	}
}

func TestAudio_RequestsAtTheSameTimeMakeOneCall(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		audioH, tts := newSpeechHandler(t, openTestDB(t))
		release := make(chan struct{})
		audioH.Synth = func(text string) ([]byte, error) {
			<-release
			return tts.synth(text)
		}
		recs := make([]*httptest.ResponseRecorder, 5)
		for i := range recs {
			go func() { recs[i] = getAudio(audioH, 2, "/api/audio/text?zh="+url.QueryEscape("你好")) }()
		}
		synctest.Wait()
		close(release)
		synctest.Wait()
		for i, rec := range recs {
			if rec.Code != http.StatusOK || rec.Body.String() != "mp3:你好" {
				t.Errorf("request %d = %d %q, want the audio", i, rec.Code, rec.Body.String())
			}
		}
		if len(tts.calls) != 1 {
			t.Errorf("speech calls = %d, want 1", len(tts.calls))
		}
	})
}

// A slow call for one text must not hold back the audio of another text.
func TestAudio_SlowCallDoesNotBlockOtherTexts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		audioH, _ := newSpeechHandler(t, openTestDB(t))
		seedSpeech(t, audioH.AudioDir, "水", "water")
		release := make(chan struct{})
		audioH.Synth = func(string) ([]byte, error) { <-release; return []byte("x"), nil }
		go audioH.GenerateAsync(1, "你好")
		synctest.Wait()
		if rec := getAudio(audioH, 2, "/api/audio/text?zh="+url.QueryEscape("水")); rec.Body.String() != "water" {
			t.Errorf("audio of another text = %d %q", rec.Code, rec.Body.String())
		}
		close(release)
	})
}

func TestAudio_FailedCallLeavesNoFileAndIsTriedAgain(t *testing.T) {
	for name, synth := range map[string]func(string) ([]byte, error){
		"error":       func(string) ([]byte, error) { return nil, errors.New("rate limited") },
		"empty audio": func(string) ([]byte, error) { return nil, nil },
	} {
		t.Run(name, func(t *testing.T) {
			audioH, tts := newSpeechHandler(t, openTestDB(t))
			audioH.Synth = synth
			if rec := serveTextAudio(t, audioH, "你好"); rec.Code != http.StatusServiceUnavailable {
				t.Errorf("failed call = %d, want 503", rec.Code)
			}
			if names := dirNames(t, audioH.AudioDir); len(names) != 0 {
				t.Errorf("files after a failed call = %q, want none", names)
			}
			audioH.Synth = tts.synth
			if rec := serveTextAudio(t, audioH, "你好"); rec.Code != http.StatusOK || rec.Body.String() != "mp3:你好" {
				t.Errorf("next request = %d %q, want the audio", rec.Code, rec.Body.String())
			}
			if names := dirNames(t, audioH.AudioDir); !slices.Equal(names, []string{filepath.Base(speechFile("", "你好"))}) {
				t.Errorf("files = %q, want only the MP3", names)
			}
		})
	}
}

// The URL of a word stays the same when its text changes, and the file of the
// new text can be older than the file of the old text. A client that asks for
// a revalidation must get the new audio.
func TestServeAudio_ChangedTextIsNot304(t *testing.T) {
	s := openTestDB(t)
	audioH, _ := newSpeechHandler(t, s)
	id := seedWord(t, s, "你好", "nǐ hǎo", []string{"hello"})
	path := fmt.Sprintf("/api/audio/%d", id)
	seedSpeech(t, audioH.AudioDir, "你好", "old text")
	seedSpeech(t, audioH.AudioDir, "您好", "new text")
	lastYear := time.Now().AddDate(-1, 0, 0)
	if err := os.Chtimes(speechFile(audioH.AudioDir, "您好"), lastYear, lastYear); err != nil {
		t.Fatal(err)
	}

	etag := getAudio(audioH, 2, path).Header().Get("ETag")
	if etag == "" {
		t.Fatal("ETag header should be set")
	}
	if rec := getAudio(audioH, 2, path, "If-None-Match", etag); rec.Code != http.StatusNotModified {
		t.Errorf("same text = %d, want 304", rec.Code)
	}

	if err := s.UpdateWord(t.Context(), 2, id, models.UpdateWordRequest{ZhText: "您好", Translations: map[string][]string{"en": {"hello"}}}); err != nil {
		t.Fatal(err)
	}
	for name, header := range map[string][]string{
		"ETag":                       {"If-None-Match", etag},
		"Last-Modified (old client)": {"If-Modified-Since", time.Now().UTC().Format(http.TimeFormat)},
		"range of the old audio":     {"Range", "bytes=4-", "If-Range", etag},
	} {
		if rec := getAudio(audioH, 2, path, header...); rec.Code != http.StatusOK || rec.Body.String() != "new text" {
			t.Errorf("%s: changed text = %d %q, want 200 with the new audio", name, rec.Code, rec.Body.String())
		}
	}
}

// The admin can delete the files to make the audio again with another voice.
func TestAudio_RemadeFileIsNot304(t *testing.T) {
	audioH, _ := newSpeechHandler(t, openTestDB(t))
	path := "/api/audio/text?zh=" + url.QueryEscape("你好")
	etag := getAudio(audioH, 2, path).Header().Get("ETag")
	if err := os.Remove(speechFile(audioH.AudioDir, "你好")); err != nil {
		t.Fatal(err)
	}
	audioH.Synth = func(string) ([]byte, error) { return []byte("other voice"), nil }
	if rec := getAudio(audioH, 2, path, "If-None-Match", etag); rec.Code != http.StatusOK || rec.Body.String() != "other voice" {
		t.Errorf("remade file = %d %q, want 200 with the new audio", rec.Code, rec.Body.String())
	}
}

func TestAudio_ServesRanges(t *testing.T) {
	audioH, _ := newSpeechHandler(t, openTestDB(t))
	seedSpeech(t, audioH.AudioDir, "你好", "0123456789")
	rec := getAudio(audioH, 2, "/api/audio/text?zh="+url.QueryEscape("你好"), "Range", "bytes=2-4")
	if rec.Code != http.StatusPartialContent || rec.Body.String() != "234" {
		t.Errorf("range = %d %q, want 206 with 234", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "audio/mpeg" {
		t.Errorf("Content-Type = %q, want audio/mpeg", ct)
	}
}

// The files of older versions ({word id}.mp3, c_{hex}.mp3) get the name of
// their text, so the upgrade needs no new speech calls.
func TestAudio_ConvertOldFiles(t *testing.T) {
	ctx := context.Background()
	s := openTestDB(t)
	audioH, tts := newSpeechHandler(t, s)
	dir := audioH.AudioDir
	hello := seedWord(t, s, "你好", "nǐ hǎo", []string{"hello"})
	tea := seedWord(t, s, "茶", "chá", []string{"tea"})
	bye := seedWord(t, s, "再见", "zài jiàn", []string{"bye"})
	otherTea, err := s.CreateWord(ctx, 1, models.CreateWordRequest{ZhText: "茶", Translations: map[string][]string{"en": {"tea"}}})
	if err != nil {
		t.Fatal(err)
	}

	write := func(name, audio string, age time.Duration) {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(audio), 0644); err != nil {
			t.Fatal(err)
		}
		at := time.Now().Add(-age)
		if err := os.Chtimes(path, at, at); err != nil {
			t.Fatal(err)
		}
	}
	write(fmt.Sprintf("%d.mp3", hello), "hello", time.Hour)
	// Two words with the same text: the newest file wins.
	write(fmt.Sprintf("%d.mp3", tea), "old tea", 2*time.Hour)
	write(fmt.Sprintf("%d.mp3", otherTea), "new tea", time.Hour)
	// A file with the new name wins over an old file.
	write(filepath.Base(speechFile(dir, "再见")), "bye", 2*time.Hour)
	write(fmt.Sprintf("%d.mp3", bye), "old bye", time.Hour)
	write("c_6728.mp3", "wood", time.Hour)
	write("c_624c.mp3", "hand", time.Hour) // 扌 has the audio of 手
	write("c_6c34.mp3", "", time.Hour)     // empty: a failed speech call
	// These files stay: no word, or not a file of an older version.
	write("999999.mp3", "no word", time.Hour)
	write("c_xyz.mp3", "other", time.Hour)
	write("notes.txt", "other", time.Hour)
	if err := os.MkdirAll(filepath.Join(dir, "texts", "1"), 0755); err != nil {
		t.Fatal(err)
	}

	want := []string{"999999.mp3", "c_xyz.mp3", "notes.txt", "texts"}
	for _, text := range []string{"你好", "茶", "再见", "木", "手"} {
		want = append(want, filepath.Base(speechFile(dir, text)))
	}
	slices.Sort(want)
	for run := 1; run <= 2; run++ {
		if err := audioH.ConvertOldFiles(ctx); err != nil {
			t.Fatalf("run %d: %v", run, err)
		}
		if got := dirNames(t, dir); !slices.Equal(got, want) {
			t.Fatalf("run %d: files = %v, want %v", run, got, want)
		}
	}
	for path, audio := range map[string]string{
		fmt.Sprintf("/api/audio/%d", hello):           "hello",
		fmt.Sprintf("/api/audio/%d", tea):             "new tea",
		fmt.Sprintf("/api/audio/%d", bye):             "bye",
		"/api/audio/component/" + url.PathEscape("木"): "wood",
		"/api/audio/component/" + url.PathEscape("扌"): "hand",
	} {
		if rec := getAudio(audioH, 2, path); rec.Body.String() != audio {
			t.Errorf("%s = %d %q, want %q", path, rec.Code, rec.Body.String(), audio)
		}
	}
	if n := len(tts.calls); n != 0 {
		t.Errorf("%d speech calls, want 0", n)
	}
}

// A new installation has no audio folder yet.
func TestAudio_ConvertOldFiles_NoFolder(t *testing.T) {
	audioH := &handlers.AudioHandler{Store: openTestDB(t), AudioDir: filepath.Join(t.TempDir(), "audio")}
	if err := audioH.ConvertOldFiles(context.Background()); err != nil {
		t.Error(err)
	}
}

// An update of a word prepares the audio only when it is missing: an edit of a
// tag makes no speech call and keeps the audio when the service is down.
func TestAudio_WordUpdatePreparesOnlyMissingAudio(t *testing.T) {
	updates := map[string]func(t *testing.T, r http.Handler, id int64, zh string){
		"edit": func(t *testing.T, r http.Handler, id int64, zh string) {
			rec := do(t, r, http.MethodPut, fmt.Sprintf("/api/words/%d", id), models.UpdateWordRequest{
				ZhText: zh, Translations: map[string][]string{"en": {"hello"}}, Tags: []string{"new"}})
			if rec.Code != http.StatusOK {
				t.Fatalf("PUT = %d: %s", rec.Code, rec.Body.String())
			}
		},
		"csv": func(t *testing.T, r http.Handler, _ int64, zh string) {
			rec := doMultipart(t, r, "/api/words/upload-csv", map[string]string{"tags": "new"}, "chinese,en\n"+zh+",hello")
			if rec.Code != http.StatusOK {
				t.Fatalf("CSV upload = %d: %s", rec.Code, rec.Body.String())
			}
		},
		"anki": func(t *testing.T, r http.Handler, _ int64, zh string) {
			rec := do(t, r, http.MethodPost, "/api/words/anki/import", map[string]any{
				"words": []map[string]any{{"chinese": zh, "translations": map[string][]string{"en": {"hello"}}}}, "tags": []string{"new"}})
			if rec.Code != http.StatusOK {
				t.Fatalf("Anki import = %d: %s", rec.Code, rec.Body.String())
			}
		},
	}
	for name, update := range updates {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s := openTestDB(t)
				audioH, tts := newSpeechHandler(t, s)
				api := newTestAPI(s)
				api.Audio, api.Words.Audio, api.UploadCSV.Audio, api.Anki.Audio = audioH, audioH, audioH, audioH
				r := newAPIRouter(api, handlers.WithUserID(2))
				rec := do(t, r, http.MethodPost, "/api/words", models.CreateWordRequest{ZhText: "你好", Translations: map[string][]string{"en": {"hello"}}})
				var created struct{ ID int64 }
				decodeJSON(t, rec, &created)
				synctest.Wait()
				if !slices.Equal(tts.calls, []string{"你好"}) {
					t.Fatalf("speech calls after the create = %q, want one", tts.calls)
				}

				tts.err = errors.New("speech service is down")
				update(t, r, created.ID, "你好")
				synctest.Wait()
				if len(tts.calls) != 1 {
					t.Errorf("speech calls after an update with the same text = %q, want no new call", tts.calls)
				}
				if rec := getAudio(audioH, 2, fmt.Sprintf("/api/audio/%d", created.ID)); rec.Code != http.StatusOK || rec.Body.String() != "mp3:你好" {
					t.Errorf("audio after the update = %d %q, want the audio from before", rec.Code, rec.Body.String())
				}

				tts.err = nil
				update(t, r, created.ID, "您好")
				synctest.Wait()
				if !slices.Equal(tts.calls, []string{"你好", "您好"}) {
					t.Errorf("speech calls after a new text = %q, want one more", tts.calls)
				}
			})
		})
	}
}
