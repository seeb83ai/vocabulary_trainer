package handlers

import (
	"context"
	"encoding/json"
	"net/http"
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

// writeSceneContext answers with the data of the scene builder: the parsed
// pinyin, the radicals, the library entries and the saved scene.
func writeSceneContext(w http.ResponseWriter, r *http.Request, store *db.Store, subj sceneSubject, deepLAPIKey string) {
	ctx := r.Context()
	userID := UserIDFromContext(ctx)
	initial, final, tone := subj.syllable()

	runes := []rune(subj.text)
	isMultiChar := len(runes) > 1

	var radicals []string
	radicalDefs := map[string]string{}
	var decompositionStr string

	radicalDeDefs := map[string]string{}

	if isMultiChar {
		// For multi-character words each character becomes a prop.
		for _, ru := range runes {
			radicals = append(radicals, string(ru))
		}

		// 1. Use hanzi_decomposition definitions where available — no word storage
		//    or DeepL call needed for these characters.
		hanziDefs := map[string]string{}
		if decomps, _ := store.GetHanziDecomposition(ctx, runes); len(decomps) > 0 {
			for _, d := range decomps {
				if d.Character != "" && d.Definition != "" {
					hanziDefs[d.Character] = d.Definition
				}
			}
		}

		// Split radicals into those covered by hanzi_decomposition and those that need
		// translation lookup / DeepL.
		var needTranslation []string
		for _, ch := range radicals {
			if def := hanziDefs[ch]; def != "" {
				radicalDefs[ch] = def
			} else {
				needTranslation = append(needTranslation, ch)
			}
		}

		// 2. For the remainder, load cached EN and DE translations from the DB.
		if len(needTranslation) > 0 {
			if enDefs, _ := store.GetTranslationsByZhTexts(ctx, needTranslation, "en"); enDefs != nil {
				for ch, v := range enDefs {
					radicalDefs[ch] = v
				}
			}
			if deDefs, _ := store.GetTranslationsByZhTexts(ctx, needTranslation, "de"); deDefs != nil {
				radicalDeDefs = deDefs
			}

			// 3. Fetch from DeepL for any still-missing translations.
			if deepLAPIKey != "" {
				var missingEN, missingDE []string
				for _, ch := range needTranslation {
					if radicalDefs[ch] == "" {
						missingEN = append(missingEN, ch)
					}
					if radicalDeDefs[ch] == "" {
						missingDE = append(missingDE, ch)
					}
				}
				if len(missingEN) > 0 {
					if translated, err := deeplTranslate(ctx, "", missingEN, "EN", "ZH", deepLAPIKey, nil); err == nil {
						for i, ch := range missingEN {
							if translated[i] != "" {
								radicalDefs[ch] = translated[i]
								_ = store.StoreTranslationForZhChar(ctx, ch, translated[i], "en")
							}
						}
					}
				}
				if len(missingDE) > 0 {
					if translated, err := deeplTranslate(ctx, "", missingDE, "DE", "ZH", deepLAPIKey, nil); err == nil {
						for i, ch := range missingDE {
							if translated[i] != "" {
								radicalDeDefs[ch] = translated[i]
								_ = store.StoreTranslationForZhChar(ctx, ch, translated[i], "de")
							}
						}
					}
				}
			}
		}
	} else {
		// Single character: decompose into components.
		decomps, _ := store.GetHanziDecomposition(ctx, runes)
		if len(decomps) > 0 {
			radicals = collectRadicals(decomps[0])
			radicalDefs = collectRadicalDefs(decomps[0])
			decompositionStr = decomps[0].Decomposition
		}
	}

	resp := models.HMMSceneContext{
		Initial:       initial,
		Final:         final,
		Tone:          tone,
		Pinyin:        subj.pinyin,
		Decomposition: decompositionStr,
		Radicals:      radicals,
		RadicalDefs:   radicalDefs,
		RadicalDeDefs: radicalDeDefs,
		MultiChar:     isMultiChar,
	}
	if initial != "" {
		resp.Actor, _ = store.GetHMMActorByInitial(ctx, userID, initial)
	}
	if final != "" {
		resp.Location, _ = store.GetHMMLocationByFinal(ctx, userID, final)
	}
	if tone >= 1 && tone <= 5 {
		resp.ToneRoom, _ = store.GetHMMToneRoom(ctx, userID, tone)
	}
	if len(radicals) > 0 {
		resp.Props, _ = store.GetHMMPropsByRadicals(ctx, userID, radicals)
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

// saveScene stores the scene and its library names. A decomposition that the
// user typed in the builder is stored too.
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
	if req.Decomposition != "" {
		_ = store.UpsertHanziDecomposition(r.Context(), subj.text, req.Decomposition)
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}
