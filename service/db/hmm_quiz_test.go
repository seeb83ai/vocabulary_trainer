package db

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"vocabulary_trainer/models"
)

// clearAllHMMNames blanks every library entry name so no entries qualify as
// named. Migration v13 seeds tone rooms (with names) and props; this resets
// them all so tests start from a predictable blank slate.
func clearAllHMMNames(t *testing.T, db *sql.DB) {
	t.Helper()
	stmts := []string{
		`UPDATE hmm_actors SET actor_name = ''`,
		`UPDATE hmm_locations SET location_name = ''`,
		`UPDATE hmm_tone_rooms SET room_name = ''`,
		`UPDATE hmm_props SET prop_name = ''`,
	}
	for _, s := range stmts {
		if _, err := db.Exec(s); err != nil {
			t.Fatalf("clearAllHMMNames: %v", err)
		}
	}
}

// seedHMMLibrary sets up exactly 4 named entries of testUserID: one of each
// entity type.
func seedHMMLibrary(t *testing.T, s *Store) {
	t.Helper()
	ctx := context.Background()
	clearAllHMMNames(t, s.db)
	for _, err := range []error{
		s.UpdateHMMActor(ctx, testUserID, "b", "Bruce Lee"),
		s.UpdateHMMLocation(ctx, testUserID, "an", "Grand Canyon"),
		s.UpdateHMMToneRoom(ctx, testUserID, 1, "Entrance"),
		s.UpsertHMMProp(ctx, testUserID, "一", "razor blade"),
	} {
		if err != nil {
			t.Fatalf("seedHMMLibrary: %v", err)
		}
	}
}

const testUserID = int64(2)

func TestGetHMMProgress_RoundTrip(t *testing.T) {
	store := openTestDB(t)
	seedHMMLibrary(t, store)

	prog, err := store.GetHMMProgress(context.Background(), testUserID, "actor", "b")
	if err != nil {
		t.Fatalf("GetHMMProgress: %v", err)
	}
	if prog == nil {
		t.Fatal("expected progress row")
	}

	// Mutate and save
	prog.Repetitions = 3
	prog.Easiness = 2.8
	prog.TotalCorrect = 3
	prog.TotalAttempts = 4
	prog.Learning = false

	if err := updateHMMProgress(context.Background(), store.db, *prog); err != nil {
		t.Fatalf("updateHMMProgress: %v", err)
	}

	// Read back
	got, err := store.GetHMMProgress(context.Background(), testUserID, "actor", "b")
	if err != nil {
		t.Fatalf("GetHMMProgress after update: %v", err)
	}
	if got.Repetitions != 3 {
		t.Errorf("Repetitions = %d, want 3", got.Repetitions)
	}
	if got.Easiness != 2.8 {
		t.Errorf("Easiness = %f, want 2.8", got.Easiness)
	}
	if got.Learning {
		t.Error("Learning should be false")
	}
}

// A mnemonic answer saves the progress and the statistics. The third correct
// answer in a row ends the learning phase and resets the counters to 3 of 3.
func TestRecordHMMAnswer_SavesAnswer(t *testing.T) {
	store := openTestDB(t)
	seedHMMLibrary(t, store)
	ctx := answerCtx(t)

	for i, correct := range []bool{false, true, true, true} {
		prev, updated, err := store.RecordHMMAnswer(ctx, testUserID, "actor", "b", correct)
		if err != nil {
			t.Fatalf("answer %d: %v", i+1, err)
		}
		if prev.TotalAttempts != i || !prev.LearningNewWord || updated.LearningNewWord != (i < 3) {
			t.Errorf("answer %d: got %+v -> %+v", i+1, prev, updated)
		}
		saved, err := store.GetHMMProgress(ctx, testUserID, "actor", "b")
		if err != nil {
			t.Fatal(err)
		}
		if saved.TotalAttempts != updated.TotalAttempts || saved.TotalCorrect != updated.TotalCorrect ||
			saved.Repetitions != updated.Repetitions || saved.Learning != updated.LearningNewWord {
			t.Errorf("answer %d: saved %+v, returned %+v", i+1, saved, updated)
		}
	}
	if correct, wrong := todayStats(t, store, "hmm_stats"); correct != 3 || wrong != 1 {
		t.Errorf("statistics = %d correct, %d wrong, want 3 and 1", correct, wrong)
	}
}

func TestRecordHMMAnswer_NoProgress(t *testing.T) {
	store := openTestDB(t)
	if _, _, err := store.RecordHMMAnswer(answerCtx(t), testUserID, "actor", "unknown", true); !errors.Is(err, sql.ErrNoRows) {
		t.Errorf("err = %v, want sql.ErrNoRows", err)
	}
	if correct, wrong := todayStats(t, store, "hmm_stats"); correct != 0 || wrong != 0 {
		t.Errorf("statistics = %d correct, %d wrong, want none", correct, wrong)
	}
}

func TestGetHMMStats(t *testing.T) {
	store := openTestDB(t)
	seedHMMLibrary(t, store)

	stats, err := store.GetHMMStats(context.Background(), testUserID, nil)
	if err != nil {
		t.Fatalf("GetHMMStats: %v", err)
	}

	// We seeded 4 named entries
	if stats.Total != 4 {
		t.Errorf("Total = %d, want 4", stats.Total)
	}
	// All entries have due_date = CURRENT_TIMESTAMP (today), so all 4 are due
	if stats.DueToday != 4 {
		t.Errorf("DueToday = %d, want 4", stats.DueToday)
	}

	// Type filter: only actors
	stats, err = store.GetHMMStats(context.Background(), testUserID, []string{models.HMMEntityActor})
	if err != nil {
		t.Fatalf("GetHMMStats actor filter: %v", err)
	}
	if stats.Total != 1 {
		t.Errorf("actor Total = %d, want 1", stats.Total)
	}
}

// TestUpdateHMMActor_SeedsProgressRow checks that naming an actor creates its
// hmm_progress row. No other code creates the row later.
func TestUpdateHMMActor_SeedsProgressRow(t *testing.T) {
	store := openTestDB(t)
	clearAllHMMNames(t, store.db)
	ctx := context.Background()

	if err := store.UpdateHMMActor(ctx, testUserID, "b", "Bruce Lee"); err != nil {
		t.Fatalf("UpdateHMMActor: %v", err)
	}

	prog, err := store.GetHMMProgress(ctx, testUserID, "actor", "b")
	if err != nil {
		t.Fatalf("GetHMMProgress: %v", err)
	}
	if prog == nil {
		t.Fatal("want a progress row created directly by UpdateHMMActor")
	}
	if prog.FirstSeenDate == "" {
		t.Error("want first_seen_date set")
	}
}

// TestUpdateHMMActor_BlankNameDoesNotSeedProgress checks that only named
// entries get a progress row.
func TestUpdateHMMActor_BlankNameDoesNotSeedProgress(t *testing.T) {
	store := openTestDB(t)
	clearAllHMMNames(t, store.db)
	ctx := context.Background()

	if err := store.UpdateHMMActor(ctx, testUserID, "b", ""); err != nil {
		t.Fatalf("UpdateHMMActor: %v", err)
	}

	prog, err := store.GetHMMProgress(ctx, testUserID, "actor", "b")
	if err != nil {
		t.Fatalf("GetHMMProgress: %v", err)
	}
	if prog != nil {
		t.Error("want no progress row for a blank actor name")
	}
}

func TestUpdateHMMLocation_SeedsProgressRow(t *testing.T) {
	store := openTestDB(t)
	clearAllHMMNames(t, store.db)
	ctx := context.Background()

	if err := store.UpdateHMMLocation(ctx, testUserID, "an", "Grand Canyon"); err != nil {
		t.Fatalf("UpdateHMMLocation: %v", err)
	}

	prog, err := store.GetHMMProgress(ctx, testUserID, "location", "an")
	if err != nil {
		t.Fatalf("GetHMMProgress: %v", err)
	}
	if prog == nil {
		t.Fatal("want a progress row created directly by UpdateHMMLocation")
	}
}

func TestUpdateHMMToneRoom_SeedsProgressRow(t *testing.T) {
	store := openTestDB(t)
	clearAllHMMNames(t, store.db)
	ctx := context.Background()
	// A pre-existing test fixture (migration v13's default seeded tone-room
	// names, carried forward to user 2 by the v31 per-user backfill) already
	// has a progress row for tone 1 independent of naming; delete it so this
	// test actually exercises UpdateHMMToneRoom's new seeding behavior.
	if _, err := store.db.ExecContext(ctx, `DELETE FROM hmm_progress WHERE user_id = ? AND entity_type = 'tone_room' AND entity_key = '1'`, testUserID); err != nil {
		t.Fatalf("delete pre-existing progress: %v", err)
	}

	if err := store.UpdateHMMToneRoom(ctx, testUserID, 1, "Entrance"); err != nil {
		t.Fatalf("UpdateHMMToneRoom: %v", err)
	}

	prog, err := store.GetHMMProgress(ctx, testUserID, "tone_room", "1")
	if err != nil {
		t.Fatalf("GetHMMProgress: %v", err)
	}
	if prog == nil {
		t.Fatal("want a progress row created directly by UpdateHMMToneRoom")
	}
}

func TestUpsertHMMProp_SeedsProgressRow(t *testing.T) {
	store := openTestDB(t)
	clearAllHMMNames(t, store.db)
	ctx := context.Background()
	// See TestUpdateHMMToneRoom_SeedsProgressRow: this radical already carries
	// a pre-existing progress row from the same test-fixture migration quirk.
	if _, err := store.db.ExecContext(ctx, `DELETE FROM hmm_progress WHERE user_id = ? AND entity_type = 'prop' AND entity_key = '一'`, testUserID); err != nil {
		t.Fatalf("delete pre-existing progress: %v", err)
	}

	if err := store.UpsertHMMProp(ctx, testUserID, "一", "razor blade"); err != nil {
		t.Fatalf("UpsertHMMProp: %v", err)
	}

	prog, err := store.GetHMMProgress(ctx, testUserID, "prop", "一")
	if err != nil {
		t.Fatalf("GetHMMProgress: %v", err)
	}
	if prog == nil {
		t.Fatal("want a progress row created directly by UpsertHMMProp")
	}
}
