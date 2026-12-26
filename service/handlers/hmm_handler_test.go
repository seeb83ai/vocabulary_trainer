package handlers_test

import (
	"context"
	"fmt"
	"net/http"
	"testing"
	"vocabulary_trainer/models"
)

// TestHMMBreakdown_Empty exercises HMMHandler.GetBreakdown over HTTP; it lives
// in a separate handlers_test-package file from hmm_test.go (package handlers,
// unit tests for unexported helpers like parsePinyin/collectRadicalDefs) since
// it needs the shared router_test.go fixtures (newRouter, openTestDB, do, decodeJSON).
func TestHMMBreakdown_Empty(t *testing.T) {
	r := newRouter(openTestDB(t))
	rec := do(t, r, http.MethodGet, "/api/hmm/breakdown", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var resp map[string]any
	decodeJSON(t, rec, &resp)
	items, _ := resp["breakdown"].([]any)
	if len(items) != 0 {
		t.Errorf("want empty breakdown on fresh DB, got %d items", len(items))
	}
}

// Issue #715: the names of a scene save must reach the mnemonic quiz.
func TestSaveScene_NewNamesAreTrained(t *testing.T) {
	for _, tc := range []struct {
		name string
		path func(t *testing.T, r http.Handler) string
	}{
		{"word", func(t *testing.T, r http.Handler) string {
			rec := do(t, r, http.MethodPost, "/api/words", models.CreateWordRequest{
				ZhText: "班", Pinyin: "bān", Translations: map[string][]string{"en": {"class"}},
			})
			if rec.Code != http.StatusCreated {
				t.Fatalf("create word: want 201, got %d: %s", rec.Code, rec.Body.String())
			}
			var word struct {
				ID int64 `json:"id"`
			}
			decodeJSON(t, rec, &word)
			return fmt.Sprintf("/api/words/%d/hmm", word.ID)
		}},
		{"component", func(*testing.T, http.Handler) string { return "/api/components/班/hmm" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := openTestDB(t)
			if err := s.SeedHanziDecompositionWithPinyinForTest(context.Background(), "班", "class", `["bān"]`); err != nil {
				t.Fatalf("seed decomposition: %v", err)
			}
			if _, err := s.ExecForTest(`DELETE FROM hmm_progress`); err != nil {
				t.Fatalf("clear hmm_progress: %v", err)
			}
			r := newRouter(s)

			rec := do(t, r, http.MethodPut, tc.path(t, r), models.HMMSaveSceneRequest{
				SceneText:    "Bruce Lee cuts the canyon",
				ActorName:    "Bruce Lee",
				LocationName: "Grand Canyon",
				RoomName:     "Entrance",
				Props:        []models.HMMProp{{Radical: "王", PropName: "crown"}},
			})
			if rec.Code != http.StatusOK {
				t.Fatalf("save scene: want 200, got %d: %s", rec.Code, rec.Body.String())
			}

			rec = do(t, r, http.MethodGet, "/api/quiz/stats", nil)
			if rec.Code != http.StatusOK {
				t.Fatalf("stats: want 200, got %d: %s", rec.Code, rec.Body.String())
			}
			var stats struct {
				HMMTotal    int `json:"hmm_total"`
				HMMDueToday int `json:"hmm_due_today"`
			}
			decodeJSON(t, rec, &stats)
			if stats.HMMTotal != 4 || stats.HMMDueToday != 4 {
				t.Errorf("hmm_total/hmm_due_today = %d/%d, want 4/4", stats.HMMTotal, stats.HMMDueToday)
			}
		})
	}
}
