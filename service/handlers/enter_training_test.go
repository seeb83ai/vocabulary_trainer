package handlers_test

import (
	"context"
	"database/sql/driver"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
	"vocabulary_trainer/db"
	"vocabulary_trainer/models"

	"modernc.org/sqlite"
)

// seedKickBall seeds the dictionary data of 踢足球: training it adds the
// component 足 (a part of 踢) and, with the sub-words setting on, the word 球.
func seedKickBall(t *testing.T, s *db.Store) {
	t.Helper()
	ctx := context.Background()
	if err := s.SeedHanziDecompositionForTest(ctx, "足", "foot"); err != nil {
		t.Fatal(err)
	}
	if err := s.SeedHanziDecompositionWithDecompForTest(ctx, "踢", "to kick", "⿰足易"); err != nil {
		t.Fatal(err)
	}
	seedCedictEntry(t, s, "踢足球", "en", "to play football")
	seedCedictEntry(t, s, "球", "en", "ball")
	seedWordFull(t, s, 1, "踢足球", "tī zúqiú", nil, nil, []string{"HSK1"})
}

func countRows(t *testing.T, s *db.Store, query string, args ...any) string {
	t.Helper()
	rows, err := s.QueryForTest(query, args...)
	if err != nil {
		t.Fatal(err)
	}
	return rows[0]
}

// TestEnterTraining_AllPaths covers issue #735: every way to start a word adds
// its components, and its sub-words only when the setting is on. Quick review
// adds neither.
func TestEnterTraining_AllPaths(t *testing.T) {
	translations := map[string][]string{"en": {"to play football"}}
	wantCode := func(t *testing.T, rec *httptest.ResponseRecorder, code int) {
		t.Helper()
		if rec.Code != code {
			t.Fatalf("want %d, got %d: %s", code, rec.Code, rec.Body)
		}
	}
	paths := []struct {
		name  string
		parts bool // the path adds components and sub-words
		start func(t *testing.T, s *db.Store, r http.Handler)
	}{
		{"got it", true, func(t *testing.T, s *db.Store, r http.Handler) {
			id := seedWord(t, s, "踢足球", "", translations["en"])
			wantCode(t, do(t, r, "POST", "/api/quiz/acknowledge", map[string]int64{"word_id": id}), http.StatusNoContent)
			s.WaitForComponentInit()
		}},
		{"add word", true, func(t *testing.T, s *db.Store, r http.Handler) {
			wantCode(t, do(t, r, "POST", "/api/words/", models.CreateWordRequest{
				ZhText: "踢足球", Translations: translations, StartTraining: true}), http.StatusCreated)
		}},
		{"edit word", true, func(t *testing.T, s *db.Store, r http.Handler) {
			id := seedWord(t, s, "踢足球", "", translations["en"])
			wantCode(t, do(t, r, "PUT", fmt.Sprintf("/api/words/%d/", id), models.UpdateWordRequest{
				ZhText: "踢足球", Translations: translations, StartTraining: true}), http.StatusOK)
		}},
		{"csv upload", true, func(t *testing.T, s *db.Store, r http.Handler) {
			wantCode(t, doMultipart(t, r, "/api/words/upload-csv",
				map[string]string{"tags": "test", "start_training_count": "1"},
				"chinese,pinyin,en\n踢足球,,to play football"), http.StatusOK)
		}},
		{"import with quick review", false, func(t *testing.T, s *db.Store, r http.Handler) {
			runImport(t, s, r, map[string]any{"tag": "HSK1", "import_langs": []string{"en"},
				"apply_tags": []string{"HSK1"}, "import_mode": "review"})
		}},
	}
	for _, p := range paths {
		for _, subwords := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s, sub-words %v", p.name, subwords), func(t *testing.T) {
				s := openTestDB(t)
				seedKickBall(t, s)
				setPacing(t, s, 2, func(st *models.UserSettings) { st.AutoSubwords = subwords })

				p.start(t, s, newRouter(s))

				if got := countRows(t, s, `SELECT COUNT(*) FROM sm2_progress p JOIN words w ON w.id = p.word_id
					WHERE w.user_id = 2 AND w.text = '踢足球' AND p.total_attempts = 1
					  AND p.first_seen_at IS NOT NULL AND p.due_date <= CURRENT_TIMESTAMP`); got != "1" {
					t.Errorf("踢足球 is not in training")
				}
				if got, want := countRows(t, s, `SELECT COUNT(*) > 0 FROM component_progress
					WHERE user_id = 2 AND character = '足'`), oneIf(p.parts); got != want {
					t.Errorf("component 足: want %s, got %s", want, got)
				}
				if got, want := countRows(t, s, `SELECT COUNT(*) FROM words
					WHERE user_id = 2 AND language = 'zh' AND text = '球'`), oneIf(p.parts && subwords); got != want {
					t.Errorf("sub-word 球: want %s, got %s", want, got)
				}
			})
		}
	}
}

func oneIf(b bool) string {
	if b {
		return "1"
	}
	return "0"
}

// componentInsertGate blocks the SQL function wait_for_test() until the test
// closes open. started says that a statement waits.
var componentInsertGate struct{ started, open chan struct{} }

func init() {
	sqlite.MustRegisterScalarFunction("wait_for_test", 0, func(*sqlite.FunctionContext, []driver.Value) (driver.Value, error) {
		close(componentInsertGate.started)
		<-componentInsertGate.open
		return nil, nil
	})
}

// TestQuizAcknowledge_AnswersBeforeComponentsAreSaved locks in the fix for slow
// "Got it" clicks: the components need the scores of the whole vocabulary, so
// the request saves only the progress and must not wait for them.
func TestQuizAcknowledge_AnswersBeforeComponentsAreSaved(t *testing.T) {
	componentInsertGate.started, componentInsertGate.open = make(chan struct{}), make(chan struct{})
	s := openTestDB(t)
	seedKickBall(t, s)
	id := seedWord(t, s, "踢足球", "", []string{"to play football"})
	if _, err := s.ExecForTest(`CREATE TRIGGER block_component BEFORE INSERT ON component_progress
		WHEN NEW.character = '足' BEGIN SELECT wait_for_test(); END`); err != nil {
		t.Fatal(err)
	}

	answered := make(chan *httptest.ResponseRecorder, 1)
	r := newRouter(s)
	go func() { answered <- do(t, r, "POST", "/api/quiz/acknowledge", map[string]int64{"word_id": id}) }()
	select {
	case rec := <-answered:
		if rec.Code != http.StatusNoContent {
			t.Errorf("want 204, got %d: %s", rec.Code, rec.Body)
		}
	case <-time.After(5 * time.Second):
		t.Error("acknowledge must answer without waiting for the components")
	}
	select {
	case <-componentInsertGate.started:
	case <-time.After(5 * time.Second):
		t.Error("the components were never added")
	}
	close(componentInsertGate.open)
	s.WaitForComponentInit()

	if got := countRows(t, s, `SELECT COUNT(*) FROM component_progress WHERE user_id = 2 AND character = '足'`); got != "1" {
		t.Errorf("component 足 after WaitForComponentInit: want 1 row, got %s", got)
	}
}
