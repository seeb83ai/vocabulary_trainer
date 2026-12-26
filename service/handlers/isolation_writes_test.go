package handlers_test

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"
	"vocabulary_trainer/db"
	"vocabulary_trainer/models"

	"github.com/go-chi/chi/v5"
)

// ownRows selects the rows of a user in the tables that have no user_id. A
// table that is not here and has no user_id is shared: a request of a learner
// must not change its rows.
var ownRows = map[string]string{
	"users":                 `id = ?`,
	"sm2_progress":          `word_id IN (SELECT id FROM words WHERE user_id = ?)`,
	"translations":          `zh_word_id IN (SELECT id FROM words WHERE user_id = ?)`,
	"translation_deletions": `user_word_id IN (SELECT id FROM words WHERE user_id = ?)`,
	"word_tags":             `word_id IN (SELECT id FROM words WHERE user_id = ?)`,
	"hmm_scenes":            `word_id IN (SELECT id FROM words WHERE user_id = ?)`,
	"text_jobs":             `text_id IN (SELECT id FROM texts WHERE user_id = ?)`,
	"text_sentences":        `text_id IN (SELECT id FROM texts WHERE user_id = ?)`,
	"text_words":            `text_id IN (SELECT id FROM texts WHERE user_id = ?)`,
}

// rowsOfOthers reads all rows of the database that do not belong to the user.
func rowsOfOthers(t *testing.T, s *db.Store, userID int64) map[string][]string {
	t.Helper()
	query := func(q string, args ...any) []string {
		t.Helper()
		rows, err := s.QueryForTest(q, args...)
		if err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		return rows
	}
	withUserID := query(`SELECT m.name FROM sqlite_master m JOIN pragma_table_info(m.name) p
		WHERE m.type = 'table' AND p.name = 'user_id' AND m.name != 'tags'`)
	// Large word lists: the sum is enough.
	sums := map[string]string{}
	for _, table := range []string{"word_frequency", "word_frequency_lang", "gloss_rank"} {
		sums[table] = `SELECT COUNT(*), TOTAL(rank) FROM ` + table
	}
	out := map[string][]string{}
	for _, table := range query(`SELECT name FROM sqlite_master WHERE type = 'table' AND name != 'sqlite_sequence'`) {
		own, isOwn := ownRows[table]
		if slices.Contains(withUserID, table) {
			own, isOwn = `user_id = ?`, true
		}
		if sum, ok := sums[table]; ok {
			out[table] = query(sum)
		} else if isOwn {
			out[table] = query(`SELECT * FROM `+table+` WHERE NOT (`+own+`)`, userID)
		} else {
			out[table] = query(`SELECT * FROM ` + table)
		}
	}
	return out
}

// mayGrow lists the shared tables where a request may add rows: a new word
// gets its library entry from the dictionary, and a new tag name gets a row.
// The rows must not have text that the user typed for the word.
var mayGrow = map[string]bool{"words": true, "translations": true, "tags": true}

// noUserData lists the routes that TestWrites_ChangeOnlyOwnData does not call.
var noUserData = map[string]string{
	"POST /api/login":           "own session only",
	"POST /api/logout":          "own session only",
	"POST /api/register":        "creates a new user",
	"POST /api/change-password": "own user row and sessions, needs the login middleware",
	"POST /api/demo/answer":     "saves nothing",
	"POST /api/pinyin":          "saves nothing",
	"POST /api/chinese-forms":   "saves nothing",
	"POST /api/translate":       "saves nothing",
	"POST /api/github/issues":   "saves nothing here",

	"POST /api/words/{id}/hmm/generate-scene":        "saves nothing",
	"POST /api/components/{char}/hmm/generate-scene": "saves nothing",
	"POST /api/sentences/generate":                   "saves nothing",
	"POST /api/texts":                                "needs an LLM, creates own rows",
	"POST /api/texts/{id}/retry":                     "needs an LLM, changes own rows",
	"POST /api/words/anki/parse":                     "saves nothing",
	"POST /api/words/upload-csv":                     "multipart, saves words like POST /api/words",
}

// What a user edits belongs to that user. The test sends every request that
// writes, and compares all rows of the other users and of the shared tables.
func TestWrites_ChangeOnlyOwnData(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	for _, err := range []error{
		s.SeedHanziDecompositionForTest(ctx, "女", "woman"),
		s.SeedHanziDecompositionForTest(ctx, "子", "child"),
		s.SeedHanziDecompositionWithDecompForTest(ctx, "好", "good", "⿰女子"),
		s.SeedHanziTranslationForTest(ctx, "女", "de", "Frau"),
		s.SeedCedictEntryForTest(ctx, "好", "en", "hǎo", "good"),
		s.SeedCedictEntryForTest(ctx, "明天", "en", "míng tiān", "tomorrow"),
		s.SeedCedictEntryForTest(ctx, "再见", "en", "zài jiàn", "goodbye"),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	var libraryIDs []int64
	for _, zh := range []string{"好", "明天"} {
		id, err := s.CreateWord(ctx, db.LibraryUserID, models.CreateWordRequest{ZhText: zh, Tags: []string{"hsk3-1"}})
		if err != nil {
			t.Fatal(err)
		}
		libraryIDs = append(libraryIDs, id)
	}
	if err := s.UpsertTagMeta(ctx, db.LibraryUserID, "hsk3-1", "HSK 3.0 level 1", true); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RefreshLibrary(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ExecForTest(`INSERT OR IGNORE INTO pinyin_sounds (id, initial, final, tone, syllable, filename, tag) VALUES (1, 'b', 'a', 1, 'ba', 'ba1.mp3', 'b')`); err != nil {
		t.Fatal(err)
	}
	learner := newLearner(t, s)
	other := newLearner(t, s)
	router := func(userID int64) http.Handler { return newRouterWithUserID(s, userID) }

	// Both learners have the same words, components, scenes and texts.
	ids := map[int64]map[string]int64{learner: {}, other: {}}
	for _, uid := range []int64{learner, other} {
		refs, err := s.CreateReferences(ctx, uid, libraryIDs, []string{"hsk3-1"})
		if err != nil {
			t.Fatal(err)
		}
		ids[uid]["reference"], ids[uid]["other reference"] = refs[0], refs[1]
		ids[uid]["word"] = seedWordForUser(t, s, uid, "你", "nǐ", []string{"you"})
		ids[uid]["deleted"] = seedWordForUser(t, s, uid, "我", "wǒ", []string{"I", "me"})
		s.InsertComponentProgressForTest(ctx, uid, "女", time.Now())
		for table, row := range map[string]string{
			"hmm_actors":      `(user_id, initial, category, actor_name) VALUES (?, 'h', 'male', 'Harry')`,
			"hmm_locations":   `(user_id, final_key, location_name) VALUES (?, 'ao', 'harbour')`,
			"pinyin_progress": `(user_id, sound_id) VALUES (?, 1)`,
			"hmm_tone_rooms":  `(user_id, tone, room_name) VALUES (?, 3, 'cellar')`,
		} {
			if _, err := s.ExecForTest(`INSERT OR REPLACE INTO `+table+` `+row, uid); err != nil {
				t.Fatal(err)
			}
		}
		textID, err := s.CreateText(ctx, uid, models.Text{Topic: "zoo", Format: "story", Length: "short", Focus: "all"})
		if err != nil {
			t.Fatal(err)
		}
		ids[uid]["text"] = textID
	}
	scene := models.HMMSaveSceneRequest{SceneText: "scene", ActorName: "Hans", LocationName: "Hamburg", RoomName: "roof",
		Props: []models.HMMProp{{Radical: "女", PropName: "queen"}}, Decomposition: "⿱子女"}
	word := func(kind string) string { return fmt.Sprintf("/api/words/%d", ids[learner][kind]) }
	id := func(kind string) int64 { return ids[learner][kind] }
	type body = map[string]any

	requests := []struct {
		method, path string
		body         any
	}{
		{"PUT", "/api/tags/hsk3-1", body{"description": "mine", "importable": false}},
		{"PUT", word("reference") + "/hmm", scene},
		{"PUT", "/api/components/女/hmm", scene},
		{"PUT", "/api/components/女/translation", body{"lang": "de", "definition": "Dame"}},
		{"POST", "/api/components/女/review", nil},
		{"DELETE", "/api/components/女/review", nil},
		{"PUT", "/api/hmm/actors/h", body{"actor_name": "Hugo"}},
		{"PUT", "/api/hmm/locations/ao", body{"location_name": "house"}},
		{"PUT", "/api/hmm/tone-rooms/3", body{"room_name": "attic"}},
		{"PUT", "/api/hmm/props", body{"radical": "子", "prop_name": "doll"}},
		{"POST", "/api/hmm-quiz/answer", body{"entity_type": "actor", "entity_key": "h", "answer": "Hugo"}},
		{"POST", "/api/hmm-quiz/skip", body{"entity_type": "actor", "entity_key": "h", "days": 1}},
		{"DELETE", "/api/hmm/props/子", nil},

		{"POST", "/api/words/", body{"zh_text": "再见", "pinyin": "my own pinyin", "traditional": "再見", "translations": body{"en": []string{"my own gloss"}}, "tags": []string{"hsk3-1", "own"}, "start_training": true}},
		{"PUT", word("reference") + "/", body{"zh_text": "好", "pinyin": "changed", "traditional": "嘢", "translations": body{"en": []string{"changed"}}, "tags": []string{"own"}, "start_training": true}},
		{"POST", word("reference") + "/translations", body{"text": "added", "lang": "en"}},
		{"POST", word("reference") + "/review", nil},
		{"DELETE", word("reference") + "/review", nil},
		{"POST", word("other reference") + "/known", body{"known": true}},
		{"POST", word("other reference") + "/reset", nil},
		{"DELETE", word("reference") + "/hmm", nil},
		{"POST", word("reference") + "/reset-library", nil},
		{"DELETE", word("other reference") + "/", nil},
		{"DELETE", word("deleted") + "/", nil},
		{"POST", "/api/words/anki/import", body{"tags": []string{"hsk3-1"}, "existing": "replace", "words": []body{
			{"chinese": "好", "pinyin": "deck", "translations": body{"en": []string{"deck gloss"}}}}}},
		{"POST", "/api/import", body{"tag": "hsk3-1", "apply_tags": []string{"hsk3-1"}}},

		{"GET", "/api/quiz/next", nil},
		{"POST", "/api/quiz/acknowledge", body{"word_id": id("word")}},
		{"POST", "/api/quiz/acknowledge-random", body{"count": 1}},
		{"POST", "/api/quiz/answer", body{"word_id": id("word"), "mode": "zh_to_transl", "answer": "wrong"}},
		{"POST", "/api/quiz/accept-correct", body{"word_id": id("word"), "mode": "zh_to_transl"}},
		{"POST", "/api/quiz/match-answer", body{"kind": "word", "zh_word_id": id("word"), "correct": false}},
		{"POST", "/api/quiz/difficult", body{"count": 1}},
		{"POST", "/api/quiz/difficult/clear", nil},
		{"POST", "/api/quiz/wrong-today/retrain", nil},
		{"POST", "/api/quiz/skip", body{"word_id": id("word"), "days": 1}},
		{"POST", "/api/quiz/advance", body{"count": 1, "reset_new_cap": true}},
		{"POST", "/api/quiz/record-time", body{"seconds": 5}},
		{"POST", "/api/component/seen", body{"character": "女"}},
		{"POST", "/api/component/answer", body{"character": "女", "answer": "wrong"}},
		{"POST", "/api/component/accept-correct", body{"character": "女"}},
		{"POST", "/api/component/skip", body{"character": "女", "days": 1}},
		{"POST", "/api/pinyin-quiz/answer", body{"sound_id": 1, "answer": "ba1", "mode": "multiple_choice"}},

		{"PUT", "/api/texts/subtitles", body{"pinyin_mode": "tap", "translation_mode": "tap"}},
		{"POST", fmt.Sprintf("/api/texts/%d/read", id("text")), nil},
		{"DELETE", fmt.Sprintf("/api/texts/%d", id("text")), nil},
		{"PATCH", "/api/settings", nil}, // the body is read below
		{"PUT", "/api/settings/api-keys", nil},
		{"PUT", "/api/settings/ui-lang", body{"ui_lang": "de"}},
		{"PATCH", "/api/training-filters", body{"mode": "", "bucket": "", "langs": []string{"en"}, "tags": []string{"own"}}},
		{"POST", "/api/settings/backfill-subwords", nil},
	}

	routes := router(learner).(chi.Routes)
	called := map[string]bool{}
	before := rowsOfOthers(t, s, learner)
	for _, req := range requests {
		rctx := chi.NewRouteContext()
		if !routes.Match(rctx, req.method, req.path) {
			t.Fatalf("no route for %s %s", req.method, req.path)
		}
		route := strings.TrimSuffix(req.method+" "+rctx.RoutePattern(), "/")
		called[route] = true
		switch route {
		case "PATCH /api/settings":
			var settings map[string]any
			decodeJSON(t, do(t, router(learner), "GET", "/api/settings", nil), &settings)
			settings["max_new_words_per_day"] = 7
			req.body = settings
		case "PUT /api/settings/api-keys": // the key cookie comes with the login
			continue
		}
		if rec := do(t, router(learner), req.method, req.path, req.body); rec.Code >= 300 {
			t.Errorf("%s: %d %s", route, rec.Code, rec.Body)
		}

		after := rowsOfOthers(t, s, learner)
		for table, rows := range after {
			for _, row := range before[table] {
				if !slices.Contains(rows, row) {
					t.Errorf("%s changed a row of %s that is not the user's: %s", route, table, row)
				}
			}
			for _, row := range rows {
				if !slices.Contains(before[table], row) && !(mayGrow[table] && !strings.Contains(row, "my own")) {
					t.Errorf("%s added a row to %s that is not the user's: %s", route, table, row)
				}
			}
		}
		before = after
	}

	chi.Walk(routes, func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		route = strings.TrimSuffix(method+" "+route, "/")
		if method != "GET" && !called[route] && noUserData[route] == "" {
			t.Errorf("%s: add the route to this test", route)
		}
		return nil
	})
}
