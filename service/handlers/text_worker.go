package handlers

import (
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"
	"vocabulary_trainer/db"
	"vocabulary_trainer/llm"
	"vocabulary_trainer/models"
	"vocabulary_trainer/tts"
)

// Text worker defaults: one TTS call per textTTSInterval for all users, and
// textTTSMaxAttempts tries per sentence with a backoff from textTTSBackoff.
const (
	textTTSInterval    = 3 * time.Second
	textTTSMaxAttempts = 5
	textTTSBackoff     = 30 * time.Second
)

type textWorkerStore interface {
	ListTextGenerateJobs(ctx context.Context) ([]db.TextJob, error)
	GetText(ctx context.Context, userID, id int64) (*models.Text, error)
	GetSentenceVocab(ctx context.Context, userID int64, tags []string, focus string, even bool, maxFocus int, usage string) (*db.SentenceVocab, error)
	SaveTextResult(ctx context.Context, textID int64, title string, titleTr map[string]string, sentences []models.TextSentence, wordIDs []int64) error
	FailText(ctx context.Context, textID int64, errMsg string) error
	NextTextTTSJob(ctx context.Context, now time.Time) (*db.TextJob, error)
	RescheduleTextTTSJob(ctx context.Context, jobID int64, attempts int, next time.Time) error
	FinishTextTTSJob(ctx context.Context, job db.TextJob, ok bool) error
	LookupPinyin(ctx context.Context, simplified string) (string, error)
	LookupDictionaryBatch(ctx context.Context, texts, langs []string) (map[string]map[string][]string, error)
	GetUserRole(ctx context.Context, userID int64) (string, error)
}

// TextWorker runs the jobs of reading texts: it generates queued texts with
// the LLM, then makes the sentence audio with TTS, one call per Interval for
// all users. The jobs live in the database, so Run resumes them after a
// restart. A personal LLM key can only be decrypted during the request, so
// the handler hands its client over with UseClient; a resumed job without it
// uses ServerLLM (plus or admin users only) or fails with a hint to retry.
type TextWorker struct {
	store     textWorkerStore
	ServerLLM llm.Client
	Synth     func(text string) ([]byte, error)
	AudioDir  string
	Now       func() time.Time
	Interval  time.Duration

	mu      sync.Mutex
	clients map[int64]llm.Client
	lastTTS time.Time
	wake    chan struct{}
}

func NewTextWorker(store textWorkerStore, serverLLM llm.Client, audioDir string) *TextWorker {
	return &TextWorker{
		store: store, ServerLLM: serverLLM, Synth: tts.Synthesize, AudioDir: audioDir,
		Now: time.Now, Interval: textTTSInterval,
		clients: map[int64]llm.Client{}, wake: make(chan struct{}, 1),
	}
}

// TextAudioPath is the MP3 file of sentence pos of a text.
func TextAudioPath(audioDir string, textID int64, pos int) string {
	return filepath.Join(textAudioDir(audioDir, textID), strconv.Itoa(pos)+".mp3")
}

func textAudioDir(audioDir string, textID int64) string {
	return filepath.Join(audioDir, "texts", strconv.FormatInt(textID, 10))
}

// UseClient sets the LLM client for the generate job of a text.
func (w *TextWorker) UseClient(textID int64, client llm.Client) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.clients[textID] = client
}

// Forget drops the client of a text and deletes its audio (text deleted).
func (w *TextWorker) Forget(textID int64) {
	w.mu.Lock()
	delete(w.clients, textID)
	w.mu.Unlock()
	if err := os.RemoveAll(textAudioDir(w.AudioDir, textID)); err != nil {
		log.Printf("text worker: remove audio of text %d: %v", textID, err)
	}
}

// Notify tells a running Run loop that a job was queued.
func (w *TextWorker) Notify() {
	select {
	case w.wake <- struct{}{}:
	default:
	}
}

// Run processes jobs until ctx ends, every Interval and when Notify is called.
func (w *TextWorker) Run(ctx context.Context) {
	for {
		w.RunOnce(ctx)
		select {
		case <-ctx.Done():
			return
		case <-w.wake:
		case <-time.After(w.Interval):
		}
	}
}

// RunOnce runs every queued generate job, then at most one due TTS job if
// Interval has passed since the last TTS call.
func (w *TextWorker) RunOnce(ctx context.Context) {
	jobs, err := w.store.ListTextGenerateJobs(ctx)
	if err != nil {
		log.Printf("text worker: %v", err)
		return
	}
	for _, job := range jobs {
		if err := w.generate(ctx, job); err != nil {
			log.Printf("text worker: text %d: %v", job.TextID, err)
			if err := w.store.FailText(ctx, job.TextID, err.Error()); err != nil {
				log.Printf("text worker: fail text %d: %v", job.TextID, err)
			}
		}
		w.mu.Lock()
		delete(w.clients, job.TextID)
		w.mu.Unlock()
	}
	if err := w.runTTS(ctx); err != nil {
		log.Printf("text worker: tts: %v", err)
	}
}

func (w *TextWorker) clientFor(ctx context.Context, job db.TextJob) (llm.Client, error) {
	w.mu.Lock()
	client := w.clients[job.TextID]
	w.mu.Unlock()
	if client != nil {
		return client, nil
	}
	if w.ServerLLM != nil {
		if role, err := w.store.GetUserRole(ctx, job.UserID); err == nil && (role == "plus" || role == "admin") {
			return w.ServerLLM, nil
		}
	}
	return nil, fmt.Errorf("the server restarted during the generation, please try again")
}

func (w *TextWorker) generate(ctx context.Context, job db.TextJob) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("panic: %v", r)
		}
	}()
	text, err := w.store.GetText(ctx, job.UserID, job.TextID)
	if err != nil || text == nil {
		return err
	}
	client, err := w.clientFor(ctx, job)
	if err != nil {
		return err
	}
	vocab, err := w.store.GetSentenceVocab(ctx, job.UserID, text.Tags, text.Focus, text.Even, textFocusCount[text.Length], db.SentenceUsageTexts)
	if err != nil {
		return fmt.Errorf("load known words: %w", err)
	}
	if len(vocab.Focus) == 0 {
		return fmt.Errorf("no known words for this focus in the selected tags")
	}
	out, err := generateText(ctx, client, vocab, textSpec{
		Topic: text.Topic, Format: text.Format, Sentences: textSentenceCount[text.Length], Langs: text.Langs,
		Focus: vocab.Focus, Allowed: vocab.Allowed, Pairs: vocab.Pairs,
	})
	if err != nil {
		return err
	}
	if err := w.addDictionaryData(ctx, out.Sentences, text.Langs); err != nil {
		return err
	}
	return w.store.SaveTextResult(ctx, job.TextID, out.Title, out.TitleTranslations, out.Sentences, out.WordIDs)
}

// addDictionaryData fills pinyin and glosses of unknown words from the
// dictionary, where it has them.
func (w *TextWorker) addDictionaryData(ctx context.Context, sentences []models.TextSentence, langs []string) error {
	var words []string
	seen := map[string]bool{}
	for _, s := range sentences {
		for _, seg := range s.Segments {
			if seg.Kind == models.TextSegmentUnknown && !seen[seg.Text] {
				seen[seg.Text] = true
				words = append(words, seg.Text)
			}
		}
	}
	if len(words) == 0 {
		return nil
	}
	glosses, err := w.store.LookupDictionaryBatch(ctx, words, langs)
	if err != nil {
		return fmt.Errorf("look up unknown words: %w", err)
	}
	pinyin := map[string]string{}
	for _, word := range words {
		if p, err := w.store.LookupPinyin(ctx, word); err == nil {
			pinyin[word] = p
		}
	}
	for i := range sentences {
		for j := range sentences[i].Segments {
			seg := &sentences[i].Segments[j]
			if seg.Kind == models.TextSegmentUnknown {
				seg.Pinyin = pinyin[seg.Text]
				if g := glosses[seg.Text]; len(g) > 0 {
					seg.Glosses = g
				}
			}
		}
	}
	return nil
}

func (w *TextWorker) runTTS(ctx context.Context) error {
	now := w.Now()
	if !w.lastTTS.IsZero() && now.Sub(w.lastTTS) < w.Interval {
		return nil
	}
	job, err := w.store.NextTextTTSJob(ctx, now)
	if err != nil || job == nil {
		return err
	}
	w.lastTTS = now
	if err := w.writeAudio(*job); err != nil {
		attempts := job.Attempts + 1
		log.Printf("text worker: tts text %d sentence %d (attempt %d): %v", job.TextID, job.Pos, attempts, err)
		if attempts >= textTTSMaxAttempts {
			return w.store.FinishTextTTSJob(ctx, *job, false)
		}
		return w.store.RescheduleTextTTSJob(ctx, job.ID, attempts, now.Add(textTTSBackoff<<(attempts-1)))
	}
	return w.store.FinishTextTTSJob(ctx, *job, true)
}

func (w *TextWorker) writeAudio(job db.TextJob) error {
	audio, err := w.Synth(job.Zh)
	if err != nil {
		return err
	}
	path := TextAudioPath(w.AudioDir, job.TextID, job.Pos)
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	return os.WriteFile(path, audio, 0644)
}
