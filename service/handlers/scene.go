package handlers

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"unicode/utf8"
	"vocabulary_trainer/db"
	"vocabulary_trainer/models"

	"github.com/go-chi/chi/v5"
)

// sceneSubject is the word or the component that a mnemonic scene belongs to.
type sceneSubject struct {
	kind     string // "word" or "character", for the LLM prompt
	text     string
	pinyin   string
	meanings map[string][]string // by language
	load     func(ctx context.Context) (*models.HMMScene, error)
	save     func(ctx context.Context, initial, final string, tone int, req models.HMMSaveSceneRequest) error
}

// syllable returns the actor, location and room keys of the first syllable.
// They are empty when the subject has no pinyin.
func (s sceneSubject) syllable() (initial, final string, tone int) {
	if s.pinyin == "" {
		return "", "", 0
	}
	return parsePinyin(s.pinyin)
}

// wordSubject finds the word of the {id} route. hmm_scenes has no user_id, so
// load and save are only reachable after GetWordByID found the word for this
// user (ADR-0004). On failure it writes the error response and returns false.
func wordSubject(w http.ResponseWriter, r *http.Request, store *db.Store) (sceneSubject, bool) {
	id, err := parseID(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid word id")
		return sceneSubject{}, false
	}
	userID := UserIDFromContext(r.Context())
	word, err := store.GetWordByID(r.Context(), userID, id)
	if err != nil {
		internalError(w, err)
		return sceneSubject{}, false
	}
	if word == nil {
		writeError(w, http.StatusNotFound, "word not found")
		return sceneSubject{}, false
	}
	subj := sceneSubject{
		kind:     "word",
		text:     word.ZhText,
		meanings: word.Translations,
		load: func(ctx context.Context) (*models.HMMScene, error) {
			return store.GetHMMScene(ctx, id)
		},
		save: func(ctx context.Context, initial, final string, tone int, req models.HMMSaveSceneRequest) error {
			return store.SaveHMMSceneWithLibrary(ctx, userID, id, initial, final, tone, req)
		},
	}
	if word.Pinyin != nil {
		subj.pinyin = *word.Pinyin
	}
	return subj, true
}

// componentSubject finds the component of the {char} route. meanings is empty
// when the component has no definition. On failure it writes the error response
// and returns false.
func componentSubject(w http.ResponseWriter, r *http.Request, store *db.Store) (sceneSubject, bool) {
	char := chi.URLParam(r, "char")
	if char == "" {
		writeError(w, http.StatusBadRequest, "character is required")
		return sceneSubject{}, false
	}
	userID := UserIDFromContext(r.Context())
	defs, err := store.GetComponentDefinitions(r.Context(), userID, char, []string{"en", "de"})
	if err != nil {
		internalError(w, err)
		return sceneSubject{}, false
	}
	meanings := map[string][]string{}
	for lang, def := range defs {
		meanings[lang] = []string{def}
	}
	return sceneSubject{
		kind:     "character",
		text:     char,
		pinyin:   store.GetComponentPinyin(r.Context(), char),
		meanings: meanings,
		load: func(ctx context.Context) (*models.HMMScene, error) {
			return store.GetComponentHMMSceneRecord(ctx, userID, char)
		},
		save: func(ctx context.Context, initial, final string, tone int, req models.HMMSaveSceneRequest) error {
			return store.SaveComponentHMMSceneWithLibrary(ctx, userID, char, initial, final, tone, req)
		},
	}, true
}

// primaryLang returns the primary language of the user, or English when the
// settings cannot be read.
func primaryLang(ctx context.Context, store *db.Store, userID int64) string {
	if st, _ := store.GetUserSettings(ctx, userID); st != nil && st.PrimaryLang != "" {
		return st.PrimaryLang
	}
	return "en"
}

// translateFunc translates Chinese texts into lang.
type translateFunc func(ctx context.Context, texts []string, lang string) ([]string, error)

// writeSceneContext answers with the data of the scene builder: the parsed
// pinyin, the radicals, the library entries and the saved scene. translate is
// nil when no translation service may be called.
func writeSceneContext(w http.ResponseWriter, r *http.Request, store *db.Store, subj sceneSubject, translate translateFunc) {
	ctx := r.Context()
	userID := UserIDFromContext(ctx)
	initial, final, tone := subj.syllable()

	resp := models.HMMSceneContext{
		Initial: initial,
		Final:   final,
		Tone:    tone,
		Pinyin:  subj.pinyin,
	}

	// The props of a word with more than one character are its characters. The
	// props of one character are its components.
	runes := []rune(subj.text)
	resp.MultiChar = len(runes) > 1
	enDefs := map[string]string{}
	decomps, _ := store.GetHanziDecomposition(ctx, userID, runes)
	if resp.MultiChar {
		for _, ru := range runes {
			resp.Radicals = append(resp.Radicals, string(ru))
		}
		for _, d := range decomps {
			if d.Definition != "" {
				enDefs[d.Character] = d.Definition
			}
		}
	} else if len(decomps) > 0 {
		resp.Radicals = collectRadicals(decomps[0])
		enDefs = collectRadicalDefs(decomps[0])
		resp.Decomposition = decomps[0].Decomposition
	}
	if len(resp.Radicals) > 0 {
		resp.Props, _ = store.GetHMMPropsByRadicals(ctx, userID, resp.Radicals)
	}

	// Only the characters of a longer word may go to the translation service,
	// and only if the page shows the gloss: a saved prop name hides it.
	if !resp.MultiChar {
		translate = nil
	}
	hidden := map[string]bool{}
	for _, p := range resp.Props {
		hidden[p.Radical] = p.PropName != ""
	}
	resp.RadicalDefs = radicalGlosses(ctx, store, userID, resp.Radicals, enDefs, hidden, translate)

	if initial != "" {
		resp.Actor, _ = store.GetHMMActorByInitial(ctx, userID, initial)
	}
	if final != "" {
		resp.Location, _ = store.GetHMMLocationByFinal(ctx, userID, final)
	}
	if tone >= 1 && tone <= 5 {
		resp.ToneRoom, _ = store.GetHMMToneRoom(ctx, userID, tone)
	}
	if resp.Props == nil {
		resp.Props = []models.HMMProp{}
	}
	if resp.Radicals == nil {
		resp.Radicals = []string{}
	}
	resp.Scene, _ = subj.load(ctx)

	writeJSON(w, http.StatusOK, resp)
}

// radicalGlosses returns one gloss for each radical, in the primary language of
// the user or else in English. Radicals without a gloss are missing in the
// result. enDefs has the English definitions of the hanzi decomposition data.
// translate (nil = off) is called for radicals that have no definition there
// and no gloss in the primary language, except the ones in hidden. The result
// is stored, so there is one call for each character and language.
func radicalGlosses(ctx context.Context, store *db.Store, userID int64, radicals []string, enDefs map[string]string, hidden map[string]bool, translate translateFunc) map[string]string {
	glosses := map[string]string{}
	missing := func() []string {
		var out []string
		for _, ch := range radicals {
			if glosses[ch] == "" && !slices.Contains(out, ch) {
				out = append(out, ch)
			}
		}
		return out
	}
	// addStored fills missing glosses from the component definitions and the
	// character translations.
	addStored := func(lang string) {
		for _, ch := range missing() {
			defs, _ := store.GetComponentDefinitions(ctx, userID, ch, []string{lang})
			if def := defs[lang]; def != "" {
				glosses[ch] = def
			} else if lang == "en" && enDefs[ch] != "" {
				glosses[ch] = enDefs[ch]
			}
		}
		texts, _ := store.GetTranslationsByZhTexts(ctx, missing(), lang)
		for ch, text := range texts {
			glosses[ch] = text
		}
	}

	lang := primaryLang(ctx, store, userID)
	addStored(lang)
	if translate != nil {
		var texts []string
		for _, ch := range missing() {
			if enDefs[ch] == "" && !hidden[ch] {
				texts = append(texts, ch)
			}
		}
		if len(texts) > 0 {
			if translated, err := translate(ctx, texts, lang); err == nil {
				for i, ch := range texts {
					if translated[i] != "" {
						glosses[ch] = translated[i]
						_ = store.StoreTranslationForZhChar(ctx, ch, translated[i], lang)
					}
				}
			}
		}
	}
	if lang != "en" {
		addStored("en")
	}
	return glosses
}

// saveScene stores the scene and its library names. A decomposition that the
// user typed in the builder is stored too, for this user only. The builder has
// no decomposition field for a word with more than one character.
func saveScene(w http.ResponseWriter, r *http.Request, store *db.Store, subj sceneSubject) {
	var req models.HMMSaveSceneRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	initial, final, tone := subj.syllable()
	if err := subj.save(r.Context(), initial, final, tone, req); err != nil {
		internalError(w, err)
		return
	}
	if req.Decomposition != "" && utf8.RuneCountInString(subj.text) == 1 {
		if err := store.SaveUserHanziDecomposition(r.Context(), UserIDFromContext(r.Context()), subj.text, req.Decomposition); err != nil {
			internalError(w, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}
