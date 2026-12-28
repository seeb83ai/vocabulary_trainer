package handlers_test

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"vocabulary_trainer/db"
	"vocabulary_trainer/handlers"
	"vocabulary_trainer/models"
)

const workerTextReply = `{"title":{"zh":"吃饭","en":"Eating"},"sentences":[
	{"zh":"我吃米饭。","translations":{"en":"I eat rice."}},
	{"zh":"我吃面条。","translations":{"en":"I eat noodles."}}]}`

// seedKnownWords adds 我, 吃 and 米饭 as reviewed words of user 2.
func seedKnownWords(t *testing.T, s *db.Store) {
	t.Helper()
	for _, w := range [][2]string{{"我", "wǒ"}, {"吃", "chī"}, {"米饭", "mǐ fàn"}} {
		id := seedWord(t, s, w[0], w[1], []string{w[0]})
		if _, err := s.ExecForTest(`UPDATE sm2_progress SET total_attempts = 1, total_correct = 1, first_seen_at = datetime('now') WHERE word_id = ?`, id); err != nil {
			t.Fatal(err)
		}
	}
}

type fakeTTS struct {
	calls []string
	err   error
}

func (f *fakeTTS) synth(text string) ([]byte, error) {
	f.calls = append(f.calls, text)
	if f.err != nil {
		return nil, f.err
	}
	return []byte("mp3:" + text), nil
}

func newTestWorker(t *testing.T, s *db.Store, now *time.Time) (*handlers.TextWorker, *fakeTTS) {
	t.Helper()
	tts := &fakeTTS{}
	w := handlers.NewTextWorker(s, nil, t.TempDir())
	w.Synth = tts.synth
	w.Now = func() time.Time { return *now }
	return w, tts
}

func createTestText(t *testing.T, s *db.Store, focus string) int64 {
	t.Helper()
	id, err := s.CreateText(context.Background(), 2, models.Text{
		Format: models.TextFormatStory, Length: models.TextLengthShort, Focus: focus, Even: true, Langs: []string{"en"},
	})
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestTextWorker_GeneratesTextAndMarksUnknownWords(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	seedKnownWords(t, s)
	now := time.Now()
	w, _ := newTestWorker(t, s, &now)
	w.Interval = time.Hour // no TTS in this test
	id := createTestText(t, s, db.SentenceFocusAll)
	w.UseClient(id, &mockLLMClient{text: workerTextReply})
	w.RunOnce(ctx) // the first TTS call runs at once
	now = now.Add(time.Minute)

	got, err := s.GetText(ctx, 2, id)
	if err != nil || got == nil {
		t.Fatalf("GetText: %v %v", got, err)
	}
	if got.Status != models.TextStatusAudio || got.Title != "吃饭" || len(got.Sentences) != 2 {
		t.Fatalf("text = %+v", got)
	}
	unknown := got.Sentences[1].Segments[2]
	if unknown.Text != "面条" || unknown.Kind != models.TextSegmentUnknown {
		t.Errorf("unknown segment = %+v, want 面条 marked unknown", unknown)
	}
}

func TestTextWorker_ResumedJobNeedsServerLLMAndPlusRole(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	seedKnownWords(t, s)
	now := time.Now()

	w, _ := newTestWorker(t, s, &now)
	id := createTestText(t, s, db.SentenceFocusAll)
	w.RunOnce(ctx) // no remembered client, no server LLM
	if got, _ := s.GetText(ctx, 2, id); got.Status != models.TextStatusFailed || !strings.Contains(got.Error, "try again") {
		t.Errorf("without a client = %q %q, want failed with a hint", got.Status, got.Error)
	}

	if _, err := s.ExecForTest(`UPDATE users SET role = 'free' WHERE id = 2`); err != nil {
		t.Fatal(err)
	}
	w2, _ := newTestWorker(t, s, &now)
	w2.ServerLLM = &mockLLMClient{text: workerTextReply}
	id2 := createTestText(t, s, db.SentenceFocusAll)
	w2.RunOnce(ctx)
	if got, _ := s.GetText(ctx, 2, id2); got.Status != models.TextStatusFailed {
		t.Errorf("server LLM for a user without plus = %q, want failed", got.Status)
	}

	if _, err := s.ExecForTest(`UPDATE users SET role = 'plus' WHERE id = 2`); err != nil {
		t.Fatal(err)
	}
	id3 := createTestText(t, s, db.SentenceFocusAll)
	w2.RunOnce(ctx)
	if got, _ := s.GetText(ctx, 2, id3); got.Status != models.TextStatusAudio {
		t.Errorf("server LLM for a plus user = %q %q, want audio", got.Status, got.Error)
	}
}

func TestTextWorker_FailsWithoutFocusWordsAndOnLLMError(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	now := time.Now()
	w, _ := newTestWorker(t, s, &now)
	id := createTestText(t, s, db.SentenceFocusAll) // no known words at all
	w.UseClient(id, &mockLLMClient{text: workerTextReply})
	w.RunOnce(ctx)
	if got, _ := s.GetText(ctx, 2, id); got.Status != models.TextStatusFailed || !strings.Contains(got.Error, "known words") {
		t.Errorf("no focus words = %q %q", got.Status, got.Error)
	}

	seedKnownWords(t, s)
	id2 := createTestText(t, s, db.SentenceFocusAll)
	w.UseClient(id2, &mockLLMClient{err: errors.New("LLM down")})
	w.RunOnce(ctx)
	if got, _ := s.GetText(ctx, 2, id2); got.Status != models.TextStatusFailed || !strings.Contains(got.Error, "LLM down") {
		t.Errorf("LLM error = %q %q", got.Status, got.Error)
	}
}

func TestTextWorker_TTSIsThrottledAndWritesAudio(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	seedKnownWords(t, s)
	now := time.Now()
	w, tts := newTestWorker(t, s, &now)
	w.Interval = 3 * time.Second
	id := createTestText(t, s, db.SentenceFocusAll)
	w.UseClient(id, &mockLLMClient{text: workerTextReply})

	w.RunOnce(ctx)
	if len(tts.calls) != 1 || tts.calls[0] != "我吃米饭。" {
		t.Fatalf("first run TTS calls = %v, want the first sentence", tts.calls)
	}
	now = now.Add(time.Second)
	w.RunOnce(ctx)
	if len(tts.calls) != 1 {
		t.Fatalf("TTS calls 1 s later = %d, want still 1", len(tts.calls))
	}
	if got, _ := s.GetText(ctx, 2, id); got.Status != models.TextStatusAudio || got.AudioCount != 1 {
		t.Errorf("after one sentence = %q %d", got.Status, got.AudioCount)
	}
	now = now.Add(3 * time.Second)
	w.RunOnce(ctx)
	if len(tts.calls) != 2 {
		t.Fatalf("TTS calls 4 s later = %d, want 2", len(tts.calls))
	}
	got, _ := s.GetText(ctx, 2, id)
	if got.Status != models.TextStatusReady || got.AudioCount != 2 {
		t.Errorf("after all sentences = %q %d, want ready 2", got.Status, got.AudioCount)
	}
	data, err := os.ReadFile(handlers.TextAudioPath(w.AudioDir, id, 1))
	if err != nil || string(data) != "mp3:我吃面条。" {
		t.Errorf("audio file = %q, %v", data, err)
	}
}

func TestTextWorker_TTSErrorsBackOffThenGiveUp(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	seedKnownWords(t, s)
	now := time.Now()
	w, tts := newTestWorker(t, s, &now)
	tts.err = errors.New("rate limited")
	id := createTestText(t, s, db.SentenceFocusAll)
	w.UseClient(id, &mockLLMClient{text: `{"title":{"zh":"饭"},"sentences":[{"zh":"我吃米饭。","translations":{"en":"I eat rice."}}]}`})

	w.RunOnce(ctx)
	now = now.Add(10 * time.Second)
	w.RunOnce(ctx)
	if len(tts.calls) != 1 {
		t.Fatalf("TTS calls during backoff = %d, want 1", len(tts.calls))
	}
	for i := 0; i < 10; i++ {
		now = now.Add(time.Hour)
		w.RunOnce(ctx)
	}
	if len(tts.calls) != 5 {
		t.Errorf("TTS calls = %d, want 5 attempts", len(tts.calls))
	}
	got, _ := s.GetText(ctx, 2, id)
	if got.Status != models.TextStatusReady || got.Sentences[0].Audio != models.TextAudioFailed {
		t.Errorf("after giving up = %q %q, want ready with failed audio", got.Status, got.Sentences[0].Audio)
	}
}

// A reader that has the old file open keeps the complete old audio, because
// the worker replaces the file and does not write into it.
func TestTextWorker_ReplacesAudioFileAtOnce(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	seedKnownWords(t, s)
	now := time.Now()
	w, _ := newTestWorker(t, s, &now)
	id := createTestText(t, s, db.SentenceFocusAll)
	w.UseClient(id, &mockLLMClient{text: workerTextReply})
	path := handlers.TextAudioPath(w.AudioDir, id, 0)
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("old audio"), 0644); err != nil {
		t.Fatal(err)
	}
	reader, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()

	w.RunOnce(ctx)
	if data, err := io.ReadAll(reader); err != nil || string(data) != "old audio" {
		t.Errorf("open reader = %q, %v, want the old audio", data, err)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "mp3:我吃米饭。" {
		t.Errorf("file = %q, %v, want the new audio", data, err)
	}
	if names := dirNames(t, filepath.Dir(path)); len(names) != 1 {
		t.Errorf("files = %q, want only the MP3", names)
	}
}
