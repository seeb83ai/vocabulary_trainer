package handlers_test

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"vocabulary_trainer/db"
	"vocabulary_trainer/handlers"
	"vocabulary_trainer/llm"
	"vocabulary_trainer/models"

	"github.com/go-chi/chi/v5"
)

// buildTextsRouter registers the reading text routes for userID with the
// given server LLM client (nil: no LLM). User 2 is a plus user.
func buildTextsRouter(t *testing.T, s *db.Store, userID int64, client llm.Client, worker *handlers.TextWorker, limit int) http.Handler {
	t.Helper()
	if _, err := s.ExecForTest(`UPDATE users SET role = 'plus' WHERE id = 2`); err != nil {
		t.Fatal(err)
	}
	h := &handlers.TextsHandler{Store: s, LLM: &handlers.LLMHandler{Client: client, Store: s}, Worker: worker, DailyLimit: limit}
	r := chi.NewRouter()
	r.Use(handlers.WithUserID(userID))
	registerTextRoutes(r, h)
	return r
}

func registerTextRoutes(r chi.Router, h *handlers.TextsHandler) {
	r.Get("/api/texts", h.List)
	r.Post("/api/texts", h.Create)
	r.Put("/api/texts/subtitles", h.PutSubtitles)
	r.Get("/api/texts/{id}", h.Get)
	r.Delete("/api/texts/{id}", h.Delete)
	r.Post("/api/texts/{id}/retry", h.Retry)
	r.Post("/api/texts/{id}/read", h.MarkRead)
	r.Get("/api/texts/{id}/sentences/{pos}/audio", h.Audio)
}

func newTextsSetup(t *testing.T, client llm.Client, limit int) (*db.Store, http.Handler, *handlers.TextWorker) {
	t.Helper()
	s := openTestDB(t)
	seedKnownWords(t, s)
	w := handlers.NewTextWorker(s, nil, t.TempDir())
	w.Synth = func(text string) ([]byte, error) { return []byte("mp3"), nil }
	w.Interval = 0
	return s, buildTextsRouter(t, s, 2, client, w, limit), w
}

func createText(t *testing.T, r http.Handler, body map[string]any) int64 {
	t.Helper()
	rec := do(t, r, http.MethodPost, "/api/texts", body)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("POST /api/texts = %d %s", rec.Code, rec.Body)
	}
	var resp struct {
		ID     int64  `json:"id"`
		Status string `json:"status"`
	}
	decodeJSON(t, rec, &resp)
	if resp.Status != models.TextStatusGenerating {
		t.Errorf("status = %q", resp.Status)
	}
	return resp.ID
}

var shortStory = map[string]any{"topic": "dinner", "format": "story", "length": "short", "focus": "all", "tags": []string{}, "even": true}

func TestTexts_CreateQueuesJobThatTheWorkerRunsWithTheRequestClient(t *testing.T) {
	_, r, w := newTextsSetup(t, &mockLLMClient{text: workerTextReply}, 0)
	id := createText(t, r, shortStory)
	w.RunOnce(context.Background())

	rec := do(t, r, http.MethodGet, fmt.Sprintf("/api/texts/%d", id), nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET = %d %s", rec.Code, rec.Body)
	}
	var got models.Text
	decodeJSON(t, rec, &got)
	if got.Title != "吃饭" || got.Topic != "dinner" || len(got.Sentences) != 2 || got.Langs[0] != "en" {
		t.Errorf("text = %+v", got)
	}
	if got.Status != models.TextStatusAudio && got.Status != models.TextStatusReady {
		t.Errorf("status = %q", got.Status)
	}
}

func TestTexts_CreateValidation(t *testing.T) {
	_, r, _ := newTextsSetup(t, &mockLLMClient{text: workerTextReply}, 0)
	long := make([]rune, 101)
	for i := range long {
		long[i] = 'a'
	}
	for name, body := range map[string]map[string]any{
		"format": {"format": "poem", "length": "short", "focus": "all"},
		"length": {"format": "story", "length": "huge", "focus": "all"},
		"focus":  {"format": "story", "length": "short", "focus": "random"},
		"topic":  {"topic": string(long), "format": "story", "length": "short", "focus": "all"},
		"empty":  {"format": "story", "length": "short", "focus": "all", "tags": []string{"no-such-tag"}},
	} {
		if rec := do(t, r, http.MethodPost, "/api/texts", body); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: code = %d, want 400", name, rec.Code)
		}
	}
	if rec := do(t, r, http.MethodPost, "/api/texts", map[string]any{"format": "story", "length": "short", "focus": "recent"}); rec.Code != http.StatusAccepted {
		t.Errorf("focus recent: code = %d %s, want 202", rec.Code, rec.Body)
	}
}

func TestTexts_CreateWithoutLLMIs503(t *testing.T) {
	_, r, _ := newTextsSetup(t, nil, 0)
	if rec := do(t, r, http.MethodPost, "/api/texts", shortStory); rec.Code != http.StatusServiceUnavailable {
		t.Errorf("code = %d, want 503", rec.Code)
	}
}

func TestTexts_OneGeneratingTextAndDailyLimit(t *testing.T) {
	s, r, _ := newTextsSetup(t, &mockLLMClient{text: workerTextReply}, 2)
	id := createText(t, r, shortStory)
	if rec := do(t, r, http.MethodPost, "/api/texts", shortStory); rec.Code != http.StatusConflict {
		t.Errorf("second text while generating = %d, want 409", rec.Code)
	}
	s.FailText(context.Background(), id, "x")
	id2 := createText(t, r, shortStory)
	s.FailText(context.Background(), id2, "x")
	if rec := do(t, r, http.MethodPost, "/api/texts", shortStory); rec.Code != http.StatusTooManyRequests {
		t.Errorf("third text with limit 2 = %d, want 429", rec.Code)
	}
}

func TestTexts_ListWithSubtitleModesAndFilters(t *testing.T) {
	_, r, _ := newTextsSetup(t, &mockLLMClient{text: workerTextReply}, 0)
	createText(t, r, shortStory)
	if rec := do(t, r, http.MethodPut, "/api/texts/subtitles", map[string]string{"pinyin_mode": "on", "translation_mode": "nope"}); rec.Code != http.StatusBadRequest {
		t.Errorf("bad mode = %d, want 400", rec.Code)
	}
	if rec := do(t, r, http.MethodPut, "/api/texts/subtitles", map[string]string{"pinyin_mode": "on", "translation_mode": "off"}); rec.Code != http.StatusNoContent {
		t.Errorf("PUT subtitles = %d %s", rec.Code, rec.Body)
	}
	var resp struct {
		Texts           []models.Text `json:"texts"`
		PinyinMode      string        `json:"pinyin_mode"`
		TranslationMode string        `json:"translation_mode"`
		Generating      bool          `json:"generating"`
		LLMAvailable    bool          `json:"llm_available"`
	}
	decodeJSON(t, do(t, r, http.MethodGet, "/api/texts", nil), &resp)
	if len(resp.Texts) != 1 || resp.PinyinMode != "on" || resp.TranslationMode != "off" || !resp.Generating || !resp.LLMAvailable {
		t.Errorf("list = %+v", resp)
	}
	decodeJSON(t, do(t, r, http.MethodGet, "/api/texts?focus=hardest&sort=least_read", nil), &resp)
	if len(resp.Texts) != 0 {
		t.Errorf("focus filter = %+v", resp.Texts)
	}
	if rec := do(t, r, http.MethodGet, "/api/texts?sort=random", nil); rec.Code != http.StatusBadRequest {
		t.Errorf("bad sort = %d, want 400", rec.Code)
	}
}

func TestTexts_OtherUserGets404(t *testing.T) {
	s, r, w := newTextsSetup(t, &mockLLMClient{text: workerTextReply}, 0)
	id := createText(t, r, shortStory)
	other := buildTextsRouter(t, s, 1, nil, w, 0)
	for _, req := range [][2]string{
		{http.MethodGet, "/api/texts/%d"}, {http.MethodDelete, "/api/texts/%d"},
		{http.MethodPost, "/api/texts/%d/retry"}, {http.MethodPost, "/api/texts/%d/read"},
		{http.MethodGet, "/api/texts/%d/sentences/0/audio"},
	} {
		if rec := do(t, other, req[0], fmt.Sprintf(req[1], id), nil); rec.Code != http.StatusNotFound {
			t.Errorf("%s %s = %d, want 404", req[0], req[1], rec.Code)
		}
	}
}

func TestTexts_AudioReadRetryAndDelete(t *testing.T) {
	s, r, w := newTextsSetup(t, &mockLLMClient{text: workerTextReply}, 0)
	ctx := context.Background()
	id := createText(t, r, shortStory)
	path := fmt.Sprintf("/api/texts/%d/sentences/0/audio", id)
	if rec := do(t, r, http.MethodGet, path, nil); rec.Code != http.StatusNotFound {
		t.Errorf("audio before ready = %d, want 404", rec.Code)
	}
	w.RunOnce(ctx)
	rec := do(t, r, http.MethodGet, path, nil)
	if rec.Code != http.StatusOK || rec.Body.String() != "mp3" || rec.Header().Get("Content-Type") != "audio/mpeg" {
		t.Errorf("audio = %d %q %q", rec.Code, rec.Body, rec.Header().Get("Content-Type"))
	}
	if rec := do(t, r, http.MethodGet, fmt.Sprintf("/api/texts/%d/sentences/9/audio", id), nil); rec.Code != http.StatusNotFound {
		t.Errorf("audio of a missing sentence = %d, want 404", rec.Code)
	}

	if rec := do(t, r, http.MethodPost, fmt.Sprintf("/api/texts/%d/read", id), nil); rec.Code != http.StatusNoContent {
		t.Errorf("read = %d", rec.Code)
	}
	if got, _ := s.GetText(ctx, 2, id); got.ReadCount != 1 {
		t.Errorf("read count = %d", got.ReadCount)
	}

	if rec := do(t, r, http.MethodPost, fmt.Sprintf("/api/texts/%d/retry", id), nil); rec.Code != http.StatusBadRequest {
		t.Errorf("retry of a good text = %d, want 400", rec.Code)
	}
	s.FailText(ctx, id, "x")
	if rec := do(t, r, http.MethodPost, fmt.Sprintf("/api/texts/%d/retry", id), nil); rec.Code != http.StatusAccepted {
		t.Errorf("retry of a failed text = %d %s, want 202", rec.Code, rec.Body)
	}

	dir := filepath.Dir(handlers.TextAudioPath(w.AudioDir, id, 0))
	if _, err := os.Stat(dir); err != nil {
		t.Fatalf("audio dir: %v", err)
	}
	if rec := do(t, r, http.MethodDelete, fmt.Sprintf("/api/texts/%d", id), nil); rec.Code != http.StatusNoContent {
		t.Errorf("delete = %d", rec.Code)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Errorf("audio dir after delete: %v", err)
	}
	if rec := do(t, r, http.MethodGet, fmt.Sprintf("/api/texts/%d", id), nil); rec.Code != http.StatusNotFound {
		t.Errorf("get after delete = %d", rec.Code)
	}
}

func TestTexts_GetAddsTraditionalFormsWhenTurnedOn(t *testing.T) {
	s, r, w := newTextsSetup(t, &mockLLMClient{text: workerTextReply}, 0)
	id := createText(t, r, shortStory)
	w.RunOnce(context.Background())
	if _, err := s.ExecForTest(`UPDATE words SET traditional = '米飯' WHERE text = '米饭' AND user_id = 2`); err != nil {
		t.Fatal(err)
	}
	get := func() models.TextSegment {
		var got models.Text
		decodeJSON(t, do(t, r, http.MethodGet, fmt.Sprintf("/api/texts/%d", id), nil), &got)
		return got.Sentences[0].Segments[2]
	}
	if seg := get(); seg.Text != "米饭" || seg.Traditional != "" {
		t.Errorf("setting off: %+v", seg)
	}
	setShowTraditional(t, s, true)
	if seg := get(); seg.Traditional != "米飯" {
		t.Errorf("setting on: %+v, want 米飯", seg)
	}
}

// readerTextReply has a name without pinyin, an unknown word from the
// dictionary (面条) and unknown words without a dictionary entry (菜和汤).
const readerTextReply = `{"title":{"zh":"吃饭","en":"Eating"},"names":["小李"],"sentences":[
	{"zh":"小李吃面条。","translations":{"en":"Xiao Li eats noodles."}},
	{"zh":"我吃菜和汤。","translations":{"en":"I eat vegetables and soup."}}]}`

func getText(t *testing.T, r http.Handler, id int64) models.Text {
	t.Helper()
	var got models.Text
	decodeJSON(t, do(t, r, http.MethodGet, fmt.Sprintf("/api/texts/%d", id), nil), &got)
	return got
}

func TestTexts_GetFillsPinyinForNamesAndUnknownWords(t *testing.T) {
	s, r, w := newTextsSetup(t, &mockLLMClient{text: readerTextReply}, 0)
	if err := s.SeedCedictEntryForTest(context.Background(), "面条", "en", "miàn tiáo", "noodles"); err != nil {
		t.Fatal(err)
	}
	id := createText(t, r, shortStory)
	w.RunOnce(context.Background())

	got := getText(t, r, id)
	name, noodles := got.Sentences[0].Segments[0], got.Sentences[0].Segments[2]
	if name.Text != "小李" || name.Kind != models.TextSegmentName || name.Pinyin != "xiǎo lǐ" {
		t.Errorf("name = %+v, want go-pinyin for a name without LLM pinyin", name)
	}
	if noodles.Text != "面条" || noodles.Pinyin != "miàn tiáo" {
		t.Errorf("unknown word in the dictionary = %+v, want the dictionary pinyin", noodles)
	}
	if rest := got.Sentences[1].Segments[2]; rest.Text != "菜和汤" || rest.Kind != models.TextSegmentUnknown || rest.Pinyin != "cài hé tāng" {
		t.Errorf("unknown words without a dictionary entry = %+v, want go-pinyin", rest)
	}
}

func TestTexts_GetSegmentsAgainWithWordsTrainedLater(t *testing.T) {
	s, r, w := newTextsSetup(t, &mockLLMClient{text: readerTextReply}, 0)
	id := createText(t, r, shortStory)
	w.RunOnce(context.Background())

	soup := seedWord(t, s, "汤", "tāng", []string{"soup"})
	if _, err := s.ExecForTest(`UPDATE sm2_progress SET total_attempts = 1 WHERE word_id = ?`, soup); err != nil {
		t.Fatal(err)
	}
	segs := getText(t, r, id).Sentences[1].Segments
	if len(segs) != 5 || segs[2].Text != "菜和" || segs[2].Kind != models.TextSegmentUnknown ||
		segs[3].Text != "汤" || segs[3].WordID != soup || segs[3].Kind != models.TextSegmentWord {
		t.Errorf("segments = %+v, want 汤 as a known word now", segs)
	}
	if name := getText(t, r, id).Sentences[0].Segments[0]; name.Kind != models.TextSegmentName {
		t.Errorf("name = %+v, want the name kept", name)
	}
}

func TestTexts_GetGlossesLikeTrainingWithExtrasFolded(t *testing.T) {
	s, r, w := newTextsSetup(t, &mockLLMClient{text: readerTextReply}, 0)
	ctx := context.Background()
	for _, def := range []string{"noodles", "Bsp.: 我吃面条。 -- I eat noodles."} {
		if err := s.SeedCedictEntryForTest(ctx, "面条", "en", "miàn tiáo", def); err != nil {
			t.Fatal(err)
		}
	}
	id := createText(t, r, shortStory)
	w.RunOnce(ctx)
	soup := seedWord(t, s, "汤", "tāng", []string{"soup", "broth"})
	if _, err := s.ExecForTest(`UPDATE sm2_progress SET total_attempts = 1 WHERE word_id = ?`, soup); err != nil {
		t.Fatal(err)
	}
	st, err := s.GetUserSettings(ctx, 2)
	if err != nil {
		t.Fatal(err)
	}
	st.TranslationRankingEnabled = true
	st.MaxTranslationsShown = 1
	if err := s.UpdateUserSettings(ctx, 2, *st); err != nil {
		t.Fatal(err)
	}

	got := getText(t, r, id)
	noodles := got.Sentences[0].Segments[2]
	if fmt.Sprint(noodles.Glosses["en"]) != "[noodles]" || len(noodles.GlossesExtra["en"]) != 1 {
		t.Errorf("unknown word glosses = %v extra %v, want the example folded", noodles.Glosses, noodles.GlossesExtra)
	}
	soupSeg := got.Sentences[1].Segments[3]
	if fmt.Sprint(soupSeg.Glosses["en"]) != "[soup]" || fmt.Sprint(soupSeg.GlossesExtra["en"]) != "[broth]" {
		t.Errorf("known word glosses = %v extra %v, want the cap of the settings", soupSeg.Glosses, soupSeg.GlossesExtra)
	}
}

func TestTexts_GetShowsOnlyTheFirstTraditionalForm(t *testing.T) {
	s, r, w := newTextsSetup(t, &mockLLMClient{text: workerTextReply}, 0)
	id := createText(t, r, shortStory)
	w.RunOnce(context.Background())
	if _, err := s.ExecForTest(`UPDATE words SET traditional = '米飯/米飰' WHERE text = '米饭' AND user_id = 2`); err != nil {
		t.Fatal(err)
	}
	setShowTraditional(t, s, true)
	if seg := getText(t, r, id).Sentences[0].Segments[2]; seg.Traditional != "米飯" {
		t.Errorf("traditional = %q, want only the first form", seg.Traditional)
	}
}

func TestTexts_GetTraditionalOfUnknownWords(t *testing.T) {
	s, r, w := newTextsSetup(t, &mockLLMClient{text: readerTextReply}, 0)
	if _, err := s.ExecForTest(`INSERT INTO cedict_entries (simplified, traditional, lang, pinyin, definition) VALUES ('面条', '麵條', 'en', 'miàn tiáo', 'noodles')`); err != nil {
		t.Fatal(err)
	}
	id := createText(t, r, shortStory)
	w.RunOnce(context.Background())
	if seg := getText(t, r, id).Sentences[0].Segments[2]; seg.Traditional != "" {
		t.Errorf("setting off: %+v", seg)
	}
	setShowTraditional(t, s, true)
	if seg := getText(t, r, id).Sentences[0].Segments[2]; seg.Text != "面条" || seg.Traditional != "麵條" {
		t.Errorf("unknown word = %+v, want its traditional form", seg)
	}
}
