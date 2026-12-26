package db

import (
	"context"
	"testing"
	"time"
	"vocabulary_trainer/models"
)

// sceneSaver saves a scene for 班 (bān: actor b, location an, tone 1), as a
// word or as a component.
type sceneSaver struct {
	name string
	save func(t *testing.T, s *Store, userID int64, req models.HMMSaveSceneRequest)
	text func(t *testing.T, s *Store, userID int64) string
}

func sceneSavers() []sceneSaver {
	var wordID int64
	return []sceneSaver{
		{
			name: "word",
			save: func(t *testing.T, s *Store, userID int64, req models.HMMSaveSceneRequest) {
				t.Helper()
				if wordID == 0 {
					wordID = seedWord(t, s, "班", "bān", []string{"class"})
				}
				if err := s.SaveHMMSceneWithLibrary(context.Background(), userID, wordID, "b", "an", 1, req); err != nil {
					t.Fatalf("SaveHMMSceneWithLibrary: %v", err)
				}
			},
			text: func(t *testing.T, s *Store, _ int64) string {
				t.Helper()
				text, err := s.GetHMMSceneText(context.Background(), wordID)
				if err != nil {
					t.Fatalf("GetHMMSceneText: %v", err)
				}
				return text
			},
		},
		{
			name: "component",
			save: func(t *testing.T, s *Store, userID int64, req models.HMMSaveSceneRequest) {
				t.Helper()
				if err := s.SaveComponentHMMSceneWithLibrary(context.Background(), userID, "班", "b", "an", 1, req); err != nil {
					t.Fatalf("SaveComponentHMMSceneWithLibrary: %v", err)
				}
			},
			text: func(t *testing.T, s *Store, userID int64) string {
				t.Helper()
				text, err := s.GetComponentHMMSceneText(context.Background(), userID, "班")
				if err != nil {
					t.Fatalf("GetComponentHMMSceneText: %v", err)
				}
				return text
			},
		},
	}
}

// openSceneTestDB returns a store where user 2 has a library without names and
// without progress rows (the migrations seed some of both).
func openSceneTestDB(t *testing.T) *Store {
	t.Helper()
	s := openTestDB(t)
	clearAllHMMNames(t, s.db)
	if _, err := s.db.Exec(`DELETE FROM hmm_progress`); err != nil {
		t.Fatalf("clear hmm_progress: %v", err)
	}
	return s
}

func countHMMProgress(t *testing.T, s *Store) int {
	t.Helper()
	var n int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM hmm_progress`).Scan(&n); err != nil {
		t.Fatalf("count hmm_progress: %v", err)
	}
	return n
}

var newSceneNames = models.HMMSaveSceneRequest{
	SceneText:    "Bruce Lee cuts the canyon",
	ActorName:    "Bruce Lee",
	LocationName: "Grand Canyon",
	RoomName:     "Entrance",
	Props:        []models.HMMProp{{Radical: "王", PropName: "crown"}},
}

func TestSaveScene_NewNamesGetProgressRows(t *testing.T) {
	for _, sc := range sceneSavers() {
		t.Run(sc.name, func(t *testing.T) {
			s := openSceneTestDB(t)
			ctx := context.Background()

			sc.save(t, s, testUserID, newSceneNames)

			if got := sc.text(t, s, testUserID); got != newSceneNames.SceneText {
				t.Errorf("scene text = %q, want %q", got, newSceneNames.SceneText)
			}
			for _, e := range []struct{ typ, key string }{
				{"actor", "b"}, {"location", "an"}, {"tone_room", "1"}, {"prop", "王"},
			} {
				prog, err := s.GetHMMProgress(ctx, testUserID, e.typ, e.key)
				if err != nil {
					t.Fatalf("GetHMMProgress %s/%s: %v", e.typ, e.key, err)
				}
				if prog == nil {
					t.Errorf("want a progress row for %s/%s", e.typ, e.key)
				} else if prog.FirstSeenDate == "" {
					t.Errorf("want first_seen_date set for %s/%s", e.typ, e.key)
				}
			}
			stats, err := s.GetHMMStats(ctx, testUserID, nil)
			if err != nil {
				t.Fatalf("GetHMMStats: %v", err)
			}
			if stats.Total != 4 || stats.DueToday != 4 {
				t.Errorf("total/due = %d/%d, want 4/4", stats.Total, stats.DueToday)
			}
		})
	}
}

func TestSaveScene_EmptyNamesGetNoProgressRow(t *testing.T) {
	for _, sc := range sceneSavers() {
		t.Run(sc.name, func(t *testing.T) {
			s := openSceneTestDB(t)

			sc.save(t, s, testUserID, models.HMMSaveSceneRequest{
				SceneText: "only text",
				Props:     []models.HMMProp{{Radical: "王"}, {PropName: "no radical"}},
			})

			if got := sc.text(t, s, testUserID); got != "only text" {
				t.Errorf("scene text = %q, want %q", got, "only text")
			}
			if n := countHMMProgress(t, s); n != 0 {
				t.Errorf("progress rows = %d, want 0", n)
			}
		})
	}
}

// A user without a library row for the initial, final or tone: the save does
// not store the name, so it must not create a progress row for it either.
func TestSaveScene_NameNotStoredGetsNoProgressRow(t *testing.T) {
	for _, sc := range sceneSavers() {
		t.Run(sc.name, func(t *testing.T) {
			s := openSceneTestDB(t)
			for _, table := range []string{"hmm_actors", "hmm_locations", "hmm_tone_rooms"} {
				if _, err := s.db.Exec(`DELETE FROM ` + table); err != nil {
					t.Fatalf("clear %s: %v", table, err)
				}
			}

			req := newSceneNames
			req.Props = nil
			sc.save(t, s, testUserID, req)

			if n := countHMMProgress(t, s); n != 0 {
				t.Errorf("progress rows = %d, want 0", n)
			}
		})
	}
}

func TestSaveScene_SecondSaveKeepsProgress(t *testing.T) {
	for _, sc := range sceneSavers() {
		t.Run(sc.name, func(t *testing.T) {
			s := openSceneTestDB(t)
			ctx := context.Background()
			sc.save(t, s, testUserID, newSceneNames)

			due := time.Now().UTC().Add(72 * time.Hour).Truncate(time.Second)
			entries := []struct{ typ, key string }{
				{"actor", "b"}, {"location", "an"}, {"tone_room", "1"}, {"prop", "王"},
			}
			for _, e := range entries {
				if err := updateHMMProgress(ctx, s.db, models.HMMProgress{
					UserID: testUserID, EntityType: e.typ, EntityKey: e.key,
					Repetitions: 3, Easiness: 2.1, IntervalDays: 7, DueDate: due,
					TotalCorrect: 4, TotalAttempts: 5,
				}); err != nil {
					t.Fatalf("updateHMMProgress %s/%s: %v", e.typ, e.key, err)
				}
			}

			req := newSceneNames
			req.SceneText = "second text"
			req.ActorName = "Brad Pitt"
			sc.save(t, s, testUserID, req)

			if got := sc.text(t, s, testUserID); got != "second text" {
				t.Errorf("scene text = %q, want %q", got, "second text")
			}
			actor, err := s.GetHMMActorByInitial(ctx, testUserID, "b")
			if err != nil {
				t.Fatalf("GetHMMActorByInitial: %v", err)
			}
			if actor.ActorName != "Brad Pitt" {
				t.Errorf("actor = %q, want Brad Pitt", actor.ActorName)
			}
			for _, e := range entries {
				prog, err := s.GetHMMProgress(ctx, testUserID, e.typ, e.key)
				if err != nil {
					t.Fatalf("GetHMMProgress %s/%s: %v", e.typ, e.key, err)
				}
				if prog.Repetitions != 3 || prog.TotalAttempts != 5 || !prog.DueDate.Equal(due) {
					t.Errorf("%s/%s: progress was reset: %+v", e.typ, e.key, *prog)
				}
			}
			if n := countHMMProgress(t, s); n != 4 {
				t.Errorf("progress rows = %d, want 4", n)
			}
		})
	}
}
