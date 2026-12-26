package handlers_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"vocabulary_trainer/db"
	"vocabulary_trainer/handlers"
	"vocabulary_trainer/llm"
	"vocabulary_trainer/models"
)

// sceneRouter returns the routes for one user, with the given LLM client.
func sceneRouter(s *db.Store, userID int64, client llm.Client) http.Handler {
	api := newTestAPI(s)
	api.LLM.Client = client
	return newAPIRouter(api, handlers.WithUserID(userID))
}

// seedSceneChar stores the decomposition of 班 (bān): 王 and 刂. It returns the
// API path of 班 as a word of user 2 and as a component.
func seedSceneChar(t *testing.T, s *db.Store) (wordPath, componentPath string) {
	t.Helper()
	ctx := context.Background()
	for _, err := range []error{
		s.SeedHanziDecompositionForTest(ctx, "王", "king"),
		s.SeedHanziDecompositionForTest(ctx, "刂", "knife"),
		s.SeedHanziDecompositionWithPinyinForTest(ctx, "班", "class", `["bān"]`),
		s.SeedHanziDecompositionWithDecompForTest(ctx, "班", "class", "⿲王刂王"),
	} {
		if err != nil {
			t.Fatalf("seed decomposition: %v", err)
		}
	}
	id := seedWordForUser(t, s, 2, "班", "bān", []string{"class", "team"})
	return fmt.Sprintf("/api/words/%d", id), "/api/components/班"
}

// Issue #715: words and components share one scene context and one save.
func TestScene_SaveAndContext(t *testing.T) {
	s := openTestDB(t)
	wordPath, componentPath := seedSceneChar(t, s)
	r := sceneRouter(s, 2, nil)

	for _, tc := range []struct{ name, path string }{
		{"word", wordPath}, {"component", componentPath},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if rec := do(t, r, http.MethodPut, tc.path+"/hmm", models.HMMSaveSceneRequest{
				SceneText:    tc.name + " scene",
				ActorName:    "Bruce Lee",
				LocationName: "Grand Canyon",
				RoomName:     "Entrance",
				Props:        []models.HMMProp{{Radical: "王", PropName: "crown"}},
			}); rec.Code != http.StatusOK {
				t.Fatalf("save: want 200, got %d: %s", rec.Code, rec.Body.String())
			}

			rec := do(t, r, http.MethodGet, tc.path+"/hmm/context", nil)
			if rec.Code != http.StatusOK {
				t.Fatalf("context: want 200, got %d: %s", rec.Code, rec.Body.String())
			}
			var got models.HMMSceneContext
			decodeJSON(t, rec, &got)
			if got.Initial != "b" || got.Final != "an" || got.Tone != 1 {
				t.Errorf("syllable = %q %q %d, want b an 1", got.Initial, got.Final, got.Tone)
			}
			if got.MultiChar || got.Decomposition != "⿲王刂王" || !reflect.DeepEqual(got.Radicals, []string{"王", "刂"}) {
				t.Errorf("multi_char %v, decomposition %q, radicals %q", got.MultiChar, got.Decomposition, got.Radicals)
			}
			if want := map[string]string{"王": "king", "刂": "knife"}; !reflect.DeepEqual(got.RadicalDefs, want) {
				t.Errorf("radical_defs = %v, want %v", got.RadicalDefs, want)
			}
			if got.Actor == nil || got.Actor.ActorName != "Bruce Lee" ||
				got.Location == nil || got.Location.LocationName != "Grand Canyon" ||
				got.ToneRoom == nil || got.ToneRoom.RoomName != "Entrance" {
				t.Errorf("actor %+v, location %+v, tone room %+v", got.Actor, got.Location, got.ToneRoom)
			}
			if want := []models.HMMProp{{Radical: "王", PropName: "crown"}}; !reflect.DeepEqual(got.Props, want) {
				t.Errorf("props = %v, want %v", got.Props, want)
			}
			if got.Scene == nil || got.Scene.SceneText != tc.name+" scene" {
				t.Errorf("scene = %+v", got.Scene)
			}
		})
	}
}

// decomposed returns the decomposition of 班 that the scene builder shows, and
// checks that the character breakdown has the same one.
func decomposed(t *testing.T, r http.Handler) string {
	t.Helper()
	var chars []models.HanziDecomposition
	rec := do(t, r, http.MethodGet, "/api/hanzi/decompose?chars=班", nil)
	decodeJSON(t, rec, &chars)
	if len(chars) != 1 {
		t.Fatalf("decompose: want 1 character, got %s", rec.Body.String())
	}
	got := sceneContext(t, r, "/api/components/班").Decomposition
	if chars[0].Decomposition != got {
		t.Errorf("breakdown has %q, scene builder has %q", chars[0].Decomposition, got)
	}
	return got
}

func saveDecomposition(t *testing.T, r http.Handler, path, decomposition string) {
	t.Helper()
	if rec := do(t, r, http.MethodPut, path+"/hmm", map[string]any{"decomposition": decomposition}); rec.Code != http.StatusOK {
		t.Fatalf("save: want 200, got %d: %s", rec.Code, rec.Body.String())
	}
}

// The decomposition that the user types in the builder is saved for both, but
// no other user sees it.
func TestIsolation_SceneDecomposition(t *testing.T) {
	s := openTestDB(t)
	wordPath, componentPath := seedSceneChar(t, s)
	owner := sceneRouter(s, 2, nil)
	other := sceneRouter(s, 1, nil)
	for i, path := range []string{wordPath, componentPath} {
		want := []string{"⿰王王", "⿰王刂"}[i]
		saveDecomposition(t, owner, path, want)
		if got := decomposed(t, owner); got != want {
			t.Errorf("owner: decomposition = %q, want %q", got, want)
		}
		if got := decomposed(t, other); got != "⿲王刂王" {
			t.Errorf("other user: decomposition = %q, want the one of the dataset", got)
		}
	}

	saveDecomposition(t, other, componentPath, "⿰刂刂")
	if got := decomposed(t, owner); got != "⿰王刂" {
		t.Errorf("owner after the edit of the other user: decomposition = %q", got)
	}
}

// The builder sends the decomposition with each save. Only a changed one is an
// edit, so a user without an edit gets a new version of the dataset.
func TestScene_DecompositionOfDatasetIsNoEdit(t *testing.T) {
	s := openTestDB(t)
	_, path := seedSceneChar(t, s)
	r := sceneRouter(s, 2, nil)
	dataset := func(decomposition string) {
		t.Helper()
		if err := s.SeedHanziDecompositionWithDecompForTest(context.Background(), "班", "class", decomposition); err != nil {
			t.Fatalf("seed decomposition: %v", err)
		}
	}

	saveDecomposition(t, r, path, "⿲王刂王")
	dataset("⿰王王")
	if got := decomposed(t, r); got != "⿰王王" {
		t.Errorf("unchanged field: decomposition = %q, want the new dataset", got)
	}

	saveDecomposition(t, r, path, "⿰王刂")
	saveDecomposition(t, r, path, "") // an empty field changes nothing
	if got := decomposed(t, r); got != "⿰王刂" {
		t.Errorf("edit: decomposition = %q, want ⿰王刂", got)
	}
	saveDecomposition(t, r, path, "⿰王王")
	dataset("⿲王刂王")
	if got := decomposed(t, r); got != "⿲王刂王" {
		t.Errorf("edit set back: decomposition = %q, want the new dataset", got)
	}
}

// The builder has no decomposition field for a word with more than one
// character. A decomposition in the request is ignored.
func TestScene_MultiCharWordStoresNoDecomposition(t *testing.T) {
	s := openTestDB(t)
	seedSceneChar(t, s)
	id := seedWordForUser(t, s, 2, "班王", "bān wáng", []string{"test"})
	saveDecomposition(t, sceneRouter(s, 2, nil), fmt.Sprintf("/api/words/%d", id), "⿰班王")
	for _, query := range []string{
		`DELETE FROM hanzi_decomposition WHERE character = '班王'`,
		`DELETE FROM user_hanzi_decomposition`,
	} {
		res, err := s.ExecForTest(query)
		if err != nil {
			t.Fatalf("%s: %v", query, err)
		}
		if n, _ := res.RowsAffected(); n != 0 {
			t.Errorf("%s: want no row, got %d", query, n)
		}
	}
}

// ADR-0004: hmm_scenes has no user_id. Each path must check the owner of the
// word before it reads or writes the scene.
func TestIsolation_WordScene_OtherUserGets404(t *testing.T) {
	s := openTestDB(t)
	wordPath, _ := seedSceneChar(t, s)
	owner := sceneRouter(s, 2, nil)
	if rec := do(t, owner, http.MethodPut, wordPath+"/hmm", map[string]any{"scene_text": "private"}); rec.Code != http.StatusOK {
		t.Fatalf("save: want 200, got %d: %s", rec.Code, rec.Body.String())
	}

	var sent llm.Request
	// User 1 is an admin, so the LLM role check does not stop the request.
	other := sceneRouter(s, 1, &captureLLMClient{out: &sent, text: "x"})
	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, wordPath + "/hmm/context"},
		{http.MethodPut, wordPath + "/hmm"},
		{http.MethodDelete, wordPath + "/hmm"},
		{http.MethodPost, wordPath + "/hmm/generate-scene"},
	} {
		rec := do(t, other, tc.method, tc.path, map[string]any{"scene_text": "changed"})
		if rec.Code != http.StatusNotFound {
			t.Errorf("%s %s: want 404, got %d: %s", tc.method, tc.path, rec.Code, rec.Body.String())
		}
	}
	if sent.User != "" {
		t.Errorf("prompt was sent for the word of another user: %q", sent.User)
	}
	rec := do(t, owner, http.MethodGet, wordPath+"/hmm/context", nil)
	if !strings.Contains(rec.Body.String(), `"scene_text":"private"`) {
		t.Errorf("scene of the owner changed: %s", rec.Body.String())
	}
}

func TestScene_InvalidRequests(t *testing.T) {
	s := openTestDB(t)
	wordPath, componentPath := seedSceneChar(t, s)
	r := sceneRouter(s, 2, &mockLLMClient{text: "x"})
	for _, tc := range []struct {
		method, path string
		body         any
		want         int
	}{
		{http.MethodGet, "/api/words/abc/hmm/context", nil, http.StatusBadRequest},
		{http.MethodPut, "/api/words/abc/hmm", nil, http.StatusBadRequest},
		{http.MethodPut, wordPath + "/hmm", "no object", http.StatusBadRequest},
		{http.MethodPut, componentPath + "/hmm", "no object", http.StatusBadRequest},
		{http.MethodPost, componentPath + "/hmm/generate-scene", "no object", http.StatusBadRequest},
		{http.MethodPost, "/api/components/丂/hmm/generate-scene", map[string]any{}, http.StatusNotFound},
		// The scene builder also opens for a component without data.
		{http.MethodGet, "/api/components/丂/hmm/context", nil, http.StatusOK},
	} {
		if rec := do(t, r, tc.method, tc.path, tc.body); rec.Code != tc.want {
			t.Errorf("%s %s: want %d, got %d: %s", tc.method, tc.path, tc.want, rec.Code, rec.Body.String())
		}
	}
}

// setPrimaryLang stores the primary language of a user.
func setPrimaryLang(t *testing.T, s *db.Store, userID int64, lang string) {
	t.Helper()
	ctx := context.Background()
	st, err := s.GetUserSettings(ctx, userID)
	if err != nil {
		t.Fatalf("GetUserSettings: %v", err)
	}
	updated := *st
	updated.PrimaryLang = lang
	updated.SecondaryLang = map[string]string{"en": "de", "de": "en"}[lang]
	if err := s.UpdateUserSettings(ctx, userID, updated); err != nil {
		t.Fatalf("UpdateUserSettings: %v", err)
	}
}

// The answer language is the primary language of the user (issue #715), and
// the meanings in this language come first.
func TestLLMGenerateScene_Prompt(t *testing.T) {
	s := openTestDB(t)
	_, componentPath := seedSceneChar(t, s)
	if err := s.SeedHanziTranslationForTest(context.Background(), "班", "de", "Klasse"); err != nil {
		t.Fatalf("seed translation: %v", err)
	}
	wordID, err := s.CreateWord(context.Background(), 2, models.CreateWordRequest{
		ZhText: "班", Pinyin: "bān", Translations: map[string][]string{"en": {"class", "team"}, "de": {"Klasse", "Gruppe"}},
	})
	if err != nil {
		t.Fatalf("CreateWord: %v", err)
	}
	wordPath := fmt.Sprintf("/api/words/%d", wordID)
	var sent llm.Request
	r := sceneRouter(s, 2, &captureLLMClient{out: &sent, text: "scene"})

	for _, tc := range []struct{ lang, language, path, kind, meaning string }{
		{"en", "English", wordPath, "word", "class, team, Gruppe, Klasse"},
		{"en", "English", componentPath, "character", "class, Klasse"},
		{"de", "German", wordPath, "word", "Gruppe, Klasse, class, team"},
		{"de", "German", componentPath, "character", "Klasse, class"},
	} {
		t.Run(tc.lang+" "+tc.kind, func(t *testing.T) {
			setPrimaryLang(t, s, 2, tc.lang)
			rec := do(t, r, http.MethodPost, tc.path+"/hmm/generate-scene", map[string]any{
				"actor": "Bruce Lee", "location": "Grand Canyon", "room": "Entrance", "props": []string{"crown", " ", "knife"},
			})
			if rec.Code != http.StatusOK {
				t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body.String())
			}
			want := "Chinese " + tc.kind + ": <word>班</word>\n" +
				"Meaning: <meaning>" + tc.meaning + "</meaning>\n" +
				"Actor: <actor>Bruce Lee</actor> (initial consonant: <initial>b</initial>)\n" +
				"Location: <location>Grand Canyon</location> (final sound: <final>an</final>)\n" +
				"Room: <room>Entrance</room> (tone: <tone>1</tone>)\n" +
				"Props: <props>crown, knife</props>\n\n" +
				"Answer in " + tc.language + "\n" +
				"Write one vivid, memorable movie scene where the actor is in the location, " +
				"in the room, interacting with the props in a way that encodes the " + tc.kind + "'s meaning. " +
				"Be concrete, visual, and strange enough to be memorable."
			if sent.User != want {
				t.Errorf("prompt =\n%s\nwant\n%s", sent.User, want)
			}
		})
	}
}

// sceneContext reads the scene context at path and checks that the response
// has no separate map with German glosses.
func sceneContext(t *testing.T, r http.Handler, path string) models.HMMSceneContext {
	t.Helper()
	rec := do(t, r, http.MethodGet, path+"/hmm/context", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("context: want 200, got %d: %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "radical_de_defs") {
		t.Errorf("response has radical_de_defs: %s", rec.Body.String())
	}
	var got models.HMMSceneContext
	decodeJSON(t, rec, &got)
	return got
}

// Issue #715: the glosses of the radicals are in the primary language of the
// user, with English as fallback.
func TestSceneContext_RadicalDefsInPrimaryLang(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	wordPath, componentPath := seedSceneChar(t, s)
	// 刂 has no German gloss.
	if err := s.SeedHanziTranslationForTest(ctx, "王", "de", "König"); err != nil {
		t.Fatalf("seed translation: %v", err)
	}
	r := sceneRouter(s, 2, nil)

	for _, tc := range []struct {
		lang string
		want map[string]string
	}{
		{"en", map[string]string{"王": "king", "刂": "knife"}},
		{"de", map[string]string{"王": "König", "刂": "knife"}},
	} {
		setPrimaryLang(t, s, 2, tc.lang)
		for _, path := range []string{wordPath, componentPath} {
			if got := sceneContext(t, r, path).RadicalDefs; !reflect.DeepEqual(got, tc.want) {
				t.Errorf("%s %s: radical_defs = %v, want %v", tc.lang, path, got, tc.want)
			}
		}
	}

	// The definition that the user wrote for a component wins.
	if err := s.StoreComponentTranslation(ctx, 2, "王", "de", "Herrscher"); err != nil {
		t.Fatalf("StoreComponentTranslation: %v", err)
	}
	if got := sceneContext(t, r, wordPath).RadicalDefs["王"]; got != "Herrscher" {
		t.Errorf("own definition: got %q, want Herrscher", got)
	}
}

// A word with more than one character asks DeepL only for the primary
// language, and only for characters whose gloss the page would show as a hint.
func TestSceneContext_DeepLOnlyForShownGlosses(t *testing.T) {
	for _, tc := range []struct {
		lang string
		want map[string]string
	}{
		// 班 has a definition, 甲 has a library gloss, 乙 has a saved prop
		// name, 丙 comes from DeepL.
		{"en", map[string]string{"班": "class", "甲": "first", "丙": "丙 EN"}},
		// 班 and 甲 have only an English gloss.
		{"de", map[string]string{"班": "class", "甲": "甲 DE", "丙": "丙 DE"}},
	} {
		t.Run(tc.lang, func(t *testing.T) {
			s := openTestDB(t)
			ctx := context.Background()
			wordPath, componentPath := seedSceneChar(t, s)
			setPrimaryLang(t, s, 2, tc.lang)
			if err := s.StoreTranslationForZhChar(ctx, "甲", "first", "en"); err != nil {
				t.Fatalf("StoreTranslationForZhChar: %v", err)
			}
			if err := s.UpsertHMMProp(ctx, 2, "乙", "second prize"); err != nil {
				t.Fatalf("UpsertHMMProp: %v", err)
			}
			id := seedWordForUser(t, s, 2, "班甲乙丙丙", "bān jiǎ yǐ bǐng bǐng", []string{"test"})
			path := fmt.Sprintf("/api/words/%d", id)

			var calls []string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body struct {
					Text       []string `json:"text"`
					TargetLang string   `json:"target_lang"`
				}
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Errorf("decode DeepL request: %v", err)
				}
				calls = append(calls, body.TargetLang+": "+strings.Join(body.Text, " "))
				var out []map[string]string
				for _, text := range body.Text {
					out = append(out, map[string]string{"text": text + " " + body.TargetLang})
				}
				json.NewEncoder(w).Encode(map[string]any{"translations": out})
			}))
			defer srv.Close()

			api := newTestAPI(s)
			api.Translate.APIKey, api.Translate.BaseURL = "key", srv.URL
			r := newAPIRouter(api, handlers.WithUserID(2))

			// Two reads: the second one uses the stored translation.
			for range 2 {
				if got := sceneContext(t, r, path).RadicalDefs; !reflect.DeepEqual(got, tc.want) {
					t.Errorf("radical_defs = %v, want %v", got, tc.want)
				}
			}
			// The radicals of one character never go to DeepL.
			if _, err := s.ExecForTest(`UPDATE hanzi_decomposition SET definition = NULL`); err != nil {
				t.Fatal(err)
			}
			if _, err := s.ExecForTest(`DELETE FROM hanzi_decomposition_translation`); err != nil {
				t.Fatal(err)
			}
			sceneContext(t, r, wordPath)
			sceneContext(t, r, componentPath)

			want := map[string][]string{"en": {"EN: 丙"}, "de": {"DE: 甲 丙"}}[tc.lang]
			if !reflect.DeepEqual(calls, want) {
				t.Errorf("DeepL calls = %q, want %q", calls, want)
			}

			// Without a key there is no call and no gloss for 丙.
			calls = nil
			if _, err := s.ExecForTest(`DELETE FROM zh_char_translations WHERE text = '丙'`); err != nil {
				t.Fatal(err)
			}
			api.Translate.APIKey = ""
			if got, ok := sceneContext(t, r, path).RadicalDefs["丙"]; ok || calls != nil {
				t.Errorf("no key: gloss %q, calls %q", got, calls)
			}
		})
	}
}

// Only plus and admin users may use the DeepL key of the server. A personal
// key works for every user, and it is used instead of the key of the server.
func TestSceneContext_DeepLNeedsPlusOrPersonalKey(t *testing.T) {
	for _, tc := range []struct {
		role, serverKey, personalKey string
		wantKey                      string // the key DeepL gets, "" for no call
	}{
		{role: "free", serverKey: "server"},
		{role: "plus", serverKey: "server", wantKey: "server"},
		{role: "admin", serverKey: "server", wantKey: "server"},
		{role: "plus"},
		{role: "free", serverKey: "server", personalKey: "own", wantKey: "own"},
		{role: "free", personalKey: "own", wantKey: "own"},
		{role: "plus", serverKey: "server", personalKey: "own", wantKey: "own"},
	} {
		t.Run(fmt.Sprintf("%s server=%q own=%q", tc.role, tc.serverKey, tc.personalKey), func(t *testing.T) {
			var gotKey string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				gotKey = strings.TrimPrefix(r.Header.Get("Authorization"), "DeepL-Auth-Key ")
				w.Write([]byte(`{"translations":[{"text":"third"}]}`))
			}))
			defer srv.Close()

			s := openTestDB(t)
			api := newTestAPI(s)
			api.Translate.APIKey, api.Translate.BaseURL = tc.serverKey, srv.URL
			r := newAPIRouter(api, api.Auth.Middleware)
			d, uid := registerFreeDevice(t, r, s, "scene@example.com")
			if _, err := s.ExecForTest(`UPDATE users SET role = ? WHERE id = ?`, tc.role, uid); err != nil {
				t.Fatal(err)
			}
			if tc.personalKey != "" {
				body := `{"deepl_key":"` + tc.personalKey + `"}`
				if rec := d.do(t, r, http.MethodPut, "/api/settings/api-keys", body); rec.Code != http.StatusOK {
					t.Fatalf("save key: %d %s", rec.Code, rec.Body)
				}
			}
			id := seedWordForUser(t, s, uid, "丙丙", "bǐng bǐng", []string{"test"})

			rec := d.do(t, r, http.MethodGet, fmt.Sprintf("/api/words/%d/hmm/context", id), "")
			if rec.Code != http.StatusOK {
				t.Fatalf("context: want 200, got %d: %s", rec.Code, rec.Body)
			}
			var got models.HMMSceneContext
			decodeJSON(t, rec, &got)
			wantGloss := ""
			if tc.wantKey != "" {
				wantGloss = "third"
			}
			if gotKey != tc.wantKey || got.RadicalDefs["丙"] != wantGloss {
				t.Errorf("DeepL key %q, gloss %q; want key %q, gloss %q", gotKey, got.RadicalDefs["丙"], tc.wantKey, wantGloss)
			}
		})
	}
}
