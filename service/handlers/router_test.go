package handlers_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"vocabulary_trainer/db"
	"vocabulary_trainer/handlers"
	"vocabulary_trainer/models"

	"github.com/go-chi/chi/v5"
)

var (
	templateOnce sync.Once
	templatePath string
	templateErr  error
)

// buildTemplateDB runs all migrations once into a scratch file so individual
// tests can clone it instead of re-running migrations for every test.
func buildTemplateDB(tb testing.TB) string {
	tb.Helper()
	templateOnce.Do(func() {
		dir, err := os.MkdirTemp("", "vocab-test-template-*")
		if err != nil {
			templateErr = err
			return
		}
		path := filepath.Join(dir, "template.db")
		if err := db.OpenMigratedTemplate(path); err != nil {
			templateErr = err
			return
		}
		templatePath = path
	})
	if templateErr != nil {
		tb.Fatalf("build template db: %v", templateErr)
	}
	return templatePath
}

// openTestDB creates a SQLite store for tests by cloning the pre-migrated
// template database rather than running all migrations from scratch.
func openTestDB(t *testing.T) *db.Store {
	t.Helper()
	tmpl := buildTemplateDB(t)
	data, err := os.ReadFile(tmpl)
	if err != nil {
		t.Fatalf("read template db: %v", err)
	}
	path := filepath.Join(t.TempDir(), "test.db")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatalf("write test db copy: %v", err)
	}
	s, err := db.Open(path)
	if err != nil {
		t.Fatalf("openTestDB: %v", err)
	}
	t.Cleanup(func() { s.Close() })
	clearHMMLibrary(t, s)
	return s
}

// clearHMMLibrary blanks all HMM library names so no entries qualify for the
// mnemonic quiz.  Migration v13 pre-seeds several named entries; this resets
// them so word-quiz tests are not disturbed by interleaved HMM cards.
func clearHMMLibrary(t *testing.T, s *db.Store) {
	t.Helper()
	ctx := context.Background()
	actors, err := s.GetHMMActors(ctx, int64(2))
	if err != nil {
		t.Fatalf("clearHMMLibrary GetHMMActors: %v", err)
	}
	for _, a := range actors {
		if a.ActorName != "" {
			if err := s.UpdateHMMActor(ctx, int64(2), a.Initial, ""); err != nil {
				t.Fatalf("clearHMMLibrary UpdateHMMActor %s: %v", a.Initial, err)
			}
		}
	}
	for tone := 1; tone <= 5; tone++ {
		if err := s.UpdateHMMToneRoom(ctx, int64(2), tone, ""); err != nil {
			t.Fatalf("clearHMMLibrary tone %d: %v", tone, err)
		}
	}
	props, err := s.GetHMMProps(ctx, int64(2))
	if err != nil {
		t.Fatalf("clearHMMLibrary GetHMMProps: %v", err)
	}
	for _, p := range props {
		if err := s.DeleteHMMProp(ctx, int64(2), p.Radical); err != nil {
			t.Fatalf("clearHMMLibrary DeleteHMMProp %s: %v", p.Radical, err)
		}
	}
}

// GitHub issue handler config used by newRouter. Tests point
// testGitHubAPIBaseURL at an httptest mock server before building the router.
var (
	testGitHubToken      = "test-token"
	testGitHubRepo       = "owner/repo"
	testGitHubAPIBaseURL = ""
)

// HIBP range API used by newRouter for the leaked-password check. Empty
// turns the check off; tests point it at a mock with startMockHIBP.
var testPwnedPasswordsURL = ""

func newRouter(s *db.Store) http.Handler {
	return newRouterWithUserID(s, 2)
}

func newRouterWithUserID(s *db.Store, userID int64) http.Handler {
	return newAPIRouter(newTestAPI(s), handlers.WithUserID(userID))
}

// newAPIRouter serves the API routes of the server behind the given
// middleware. Tests that need another handler or limit change the result of
// newTestAPI first.
func newAPIRouter(api handlers.API, middleware ...func(http.Handler) http.Handler) http.Handler {
	r := chi.NewRouter()
	r.Use(middleware...)
	api.Register(r)
	return r
}

// newTestAPI returns the API handlers for tests: no email, no speech
// synthesis, an LLM client that always fails, the default body limits of the
// server, and rate limits that no test reaches.
func newTestAPI(s *db.Store) handlers.API {
	authH, _ := handlers.NewAuthHandlerWithEnv(s, nil, "http://localhost:8080", "", "dev")
	authH.PwnedPasswordsURL = testPwnedPasswordsURL
	settingsH := handlers.NewSettingsHandler(s, authH.Secret())
	llmH := &handlers.LLMHandler{Client: &mockLLMClient{err: errors.New("no LLM in tests")}, Store: s, SettingsHandler: settingsH}
	return handlers.API{
		Auth:      authH,
		Demo:      &handlers.DemoHandler{Store: s},
		Quiz:      &handlers.QuizHandler{Store: s},
		Words:     &handlers.WordsHandler{Store: s},
		UploadCSV: &handlers.UploadCSVHandler{Store: s},
		Anki:      &handlers.AnkiHandler{Store: s},
		Import:    &handlers.ImportHandler{Store: s, Worker: handlers.NewImportWorker(s)},
		Tags:      &handlers.TagsHandler{Store: s},
		LLM:       llmH,
		Texts:     &handlers.TextsHandler{Store: s, LLM: llmH, Worker: handlers.NewTextWorker(s, nil, os.TempDir()), DailyLimit: 20},
		Audio: &handlers.AudioHandler{
			Store:    s,
			AudioDir: filepath.Join(os.TempDir(), "vocab-test-no-audio"),
			Synth:    func(string) ([]byte, error) { return nil, errors.New("no speech synthesis in tests") },
		},
		Mismatches: &handlers.MismatchesHandler{Store: s},
		Hanzi:      &handlers.HanziHandler{Store: s},
		Translate:  &handlers.TranslateHandler{Store: s, APIKey: "test-key", TargetLang: "EN", SettingsHandler: settingsH},
		HMM:        &handlers.HMMHandler{Store: s},
		HMMQuiz:    &handlers.HMMQuizHandler{Store: s},
		PinyinQuiz: &handlers.PinyinQuizHandler{Store: s},
		Components: &handlers.ComponentHandler{Store: s},
		Settings:   settingsH,
		GitHub:     &handlers.GitHubHandler{Store: s, Token: testGitHubToken, Repo: testGitHubRepo, APIBaseURL: testGitHubAPIBaseURL, Labels: []string{"from-app"}},
		Admin:      &handlers.AdminHandler{Store: s},

		AuthPerMin:      1 << 20,
		ExpensivePerMin: 1 << 20,
		IssuesPerMin:    1 << 20,

		MaxBodyBytes:  1 << 20,
		IssueMaxBytes: 6 << 20,
		AnkiMaxBytes:  50 << 20,
	}
}

func do(t *testing.T, r http.Handler, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatalf("encode body: %v", err)
		}
	}
	req := httptest.NewRequest(method, path, &buf)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	return rec
}

func decodeJSON(t *testing.T, rec *httptest.ResponseRecorder, v any) {
	t.Helper()
	if err := json.NewDecoder(rec.Body).Decode(v); err != nil {
		t.Fatalf("decode response: %v (body: %s)", err, rec.Body.String())
	}
}

func seedWord(t *testing.T, s *db.Store, zhText, pinyin string, enTexts []string) int64 {
	t.Helper()
	id, err := s.CreateWord(context.Background(), int64(2), models.CreateWordRequest{
		ZhText:       zhText,
		Pinyin:       pinyin,
		Translations: map[string][]string{"en": enTexts},
	})
	if err != nil {
		t.Fatalf("seedWord: %v", err)
	}
	return id
}

// markWordTrained flips a word's SM2 progress to look like it has actually
// been trained (as opposed to merely existing in the vocabulary list, which
// initSM2 sets up for every word at creation time regardless of training).
// Mismatch detection only considers already-trained words as confusion candidates.
func markWordTrained(t *testing.T, s *db.Store, wordID int64) {
	t.Helper()
	if _, err := s.ExecForTest(`UPDATE sm2_progress SET repetitions = 1, first_seen_at = datetime('now') WHERE word_id = ?`, wordID); err != nil {
		t.Fatalf("markWordTrained %d: %v", wordID, err)
	}
}

func seedWordFull(t *testing.T, s *db.Store, userID int64, zhText, pinyin string, enTexts, deTexts, tags []string) int64 {
	t.Helper()
	tr := map[string][]string{"en": enTexts}
	if len(deTexts) > 0 {
		tr["de"] = deTexts
	}
	id, err := s.CreateWord(context.Background(), userID, models.CreateWordRequest{
		ZhText:       zhText,
		Pinyin:       pinyin,
		Translations: tr,
		Tags:         tags,
	})
	if err != nil {
		t.Fatalf("seedWordFull: %v", err)
	}
	return id
}

// seedCedictEntry inserts a cedict_entries row used as the dictionary source
// for tag-based import — user_id=1 stores only zh words and tags, never
// translations, so tests that exercise import must seed cedict_entries
// directly instead of linking translations onto user 1's words.
func seedCedictEntry(t *testing.T, s *db.Store, simplified, lang, definition string) {
	t.Helper()
	if err := s.SeedCedictEntryForTest(context.Background(), simplified, lang, "", definition); err != nil {
		t.Fatalf("seedCedictEntry: %v", err)
	}
}

// seedHMMCard names an actor so EnsureHMMProgress creates a due progress row.
func seedHMMCard(t *testing.T, s *db.Store) {
	t.Helper()
	ctx := context.Background()
	actors, err := s.GetHMMActors(ctx, int64(2))
	if err != nil || len(actors) == 0 {
		t.Skip("no actor slots available for HMM seeding")
	}
	if err := s.UpdateHMMActor(ctx, int64(2), actors[0].Initial, "TestActor"); err != nil {
		t.Fatalf("seedHMMCard: %v", err)
	}
	if err := s.EnsureHMMProgress(ctx, int64(2)); err != nil {
		t.Fatalf("seedHMMCard EnsureHMMProgress: %v", err)
	}
}

// baseSettingsPatch returns a minimal valid PATCH /api/settings payload.
func baseSettingsPatch() map[string]any {
	return map[string]any{
		"primary_lang":         "en",
		"prog_new":             "zh_to_transl",
		"prog_tier_struggling": "transl_to_zh",
		"prog_tier_learning":   "zh_pinyin_to_transl",
		"prog_tier_practicing": "zh_to_transl",
		"prog_tier_mastered":   "random",
		"new_word_mode_0":      "transl_to_zh",
		"new_word_mode_1":      "zh_pinyin_to_transl",
		"new_word_mode_2":      "zh_to_transl",
	}
}

// TestMain sets migration credential env vars once for the entire test binary
// so all in-memory DBs get consistent user seeds regardless of the host environment.
func TestMain(m *testing.M) {
	os.Setenv("ADMIN_EMAIL", "admin@example.de")
	os.Setenv("ADMIN_PASSWORD", "I am the admin")
	os.Setenv("USER_EMAIL", "me@example.de")
	os.Setenv("USER_PASSWORD", "I learn zh")
	os.Setenv("BCRYPT_COST", "min") // speed up bcrypt in tests
	os.Exit(m.Run())
}
