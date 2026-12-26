package handlers

import (
	"context"
	"log"
	"slices"
	"strings"

	"vocabulary_trainer/models"
	"vocabulary_trainer/sm2"
)

// question is a word card, with everything that the check and the result of an
// answer need.
type question struct {
	word         *models.WordDetail
	mode         string
	settings     *models.UserSettings // nil when they could not be loaded
	langs        []string
	correctTexts []string
	traditional  string              // "" with show_traditional off
	shown, extra map[string][]string // the translations of the result
}

// loadQuestion loads the question of an answer to the user's word, or nil when
// the user has no such word. Without langs, the primary language counts. The
// caller calls it before the save, because loading can fail (issue #705).
func (h *QuizHandler) loadQuestion(ctx context.Context, wordID int64, mode string, langs []string) (*question, error) {
	userID := UserIDFromContext(ctx)
	word, err := h.Store.GetWordByID(ctx, userID, wordID)
	if err != nil || word == nil {
		return nil, err
	}
	q := &question{word: word, mode: mode, langs: langs}
	q.settings, _ = h.Store.GetUserSettings(ctx, userID)
	if len(q.langs) == 0 {
		if q.settings != nil {
			q.langs = []string{q.settings.PrimaryLang}
		} else {
			q.langs = []string{"en"}
		}
	}
	if models.IsZhAnswerMode(mode) {
		q.correctTexts = []string{word.ZhText}
	} else {
		for _, lang := range q.langs {
			transWords, err := h.Store.GetTranslationsForWord(ctx, wordID, lang)
			if err != nil {
				return nil, err
			}
			for _, tw := range transWords {
				q.correctTexts = append(q.correctTexts, tw.Text)
			}
		}
	}
	q.traditional = traditionalForms(ctx, h.Store, q.settings, wordID)[wordID]
	q.shown, q.extra, err = loadTranslationsForResult(ctx, h.Store, wordID, derefPinyin(word.Pinyin), word.Translations, q.settings)
	if err != nil {
		return nil, err
	}
	return q, nil
}

// verdict is what the server finds out about a typed answer.
type verdict struct {
	correct bool
	// componentDefs has the definitions (lang → definition) of the component
	// with the same character, also for a correct answer.
	componentDefs map[string]string

	// For a wrong answer only:
	mixedUpWith   int64   // the word that the answer belongs to, 0 for none
	homophone     bool    // the answer sounds like the word
	sharedMeaning string  // the meaning that the typed word shares with the word
	typedPinyin   *string // the pinyin of the typed word
}

// judgeAnswer checks the typed answer. It only reads, so the caller can call
// it before the save: after an error nothing is saved (issue #705). An error
// in the search for the reason of a wrong answer only costs the reason.
func (h *QuizHandler) judgeAnswer(ctx context.Context, q *question, answer string) (verdict, error) {
	var v verdict
	userID := UserIDFromContext(ctx)
	zhAnswer := models.IsZhAnswerMode(q.mode)

	// With show_traditional on, the stored traditional forms of the word
	// count too ("為什麼 / 為甚麼" splits into its forms). The typed answer is
	// not converted for the check (issue #674).
	acceptedTexts := q.correctTexts
	if zhAnswer && q.traditional != "" {
		acceptedTexts = append(slices.Clone(q.correctTexts), q.traditional)
	}
	v.correct = sm2.CheckAnswer(answer, acceptedTexts)

	// A wrong traditional answer is converted to simplified, so that the
	// mix-up detection below finds the word it belongs to. The result still
	// shows what the user typed.
	if !v.correct && zhAnswer && q.settings != nil && q.settings.ShowTraditional {
		simplified, err := h.Store.ToSimplified(ctx, answer, q.word.ZhText)
		if err != nil {
			return v, err
		}
		answer = simplified
	}

	// A word that is also a component is trained as the word only, so it
	// accepts the component definitions too (issue #651).
	var err error
	v.componentDefs, err = h.componentDefinitionsForWord(ctx, q.word.ZhText, q.langs)
	if err != nil {
		return v, err
	}
	if !v.correct && !zhAnswer {
		for _, def := range v.componentDefs {
			if sm2.CheckComponentAnswer(answer, def) {
				v.correct = true
				break
			}
		}
	}
	if v.correct {
		return v, nil
	}

	if id, found, err := h.Store.DetectConfusion(ctx, userID, q.word.ID, answer, q.mode, q.langs); err == nil && found {
		v.mixedUpWith = id
	}
	cardPinyin := derefPinyin(q.word.Pinyin)
	switch q.mode {
	case models.ModeTranslToZh:
		if v.mixedUpWith != 0 {
			v.sharedMeaning, _ = h.Store.SharedTranslation(ctx, q.word.ID, v.mixedUpWith, q.langs)
		}
		v.typedPinyin, _ = h.Store.GetPinyinByZhText(ctx, userID, answer)
	case models.ModeVoiceToZh:
		v.homophone = h.isHomophone(ctx, answer, cardPinyin)
		// One other character with the same sound, e.g. 他 for 她 (issue #628).
		if typed, want, ok := sm2.OneCharDiff(answer, q.word.ZhText); ok && !v.homophone {
			v.homophone = h.isHomophone(ctx, typed, h.zhPinyin(ctx, want))
		}
	case models.ModeVoiceToTransl:
		// A meaning of a word with the same sound (issue #624).
		if v.mixedUpWith != 0 {
			if other, err := h.Store.GetWordByID(ctx, userID, v.mixedUpWith); err == nil && other != nil {
				v.homophone = sm2.SamePinyin(derefPinyin(other.Pinyin), cardPinyin)
			}
		}
		if !v.homophone {
			v.homophone = h.isOneWordHomophone(ctx, answer, q.correctTexts, cardPinyin)
		}
	}
	return v, nil
}

// saveMixUp stores the mix-up of a saved wrong answer and returns its details
// for the result, or nil when that fails: the answer is saved already.
func (h *QuizHandler) saveMixUp(ctx context.Context, q *question, mixedUpWith int64) *models.ConfusionDetail {
	userID := UserIDFromContext(ctx)
	_ = h.Store.UpsertConfusion(ctx, userID, q.word.ID, mixedUpWith, q.mode)
	c, err := h.Store.GetConfusionDetail(ctx, userID, q.word.ID, mixedUpWith, q.mode, q.langs)
	if err != nil || c == nil {
		return nil
	}
	// Cap the "belongs to" mismatch box's translations the same way as the
	// main result box (issue #431/#432/#433).
	if shown, extra, err := loadTranslationsForResult(ctx, h.Store, mixedUpWith, derefPinyin(c.ConfusedWithPinyin), c.ConfusedWithTranslations, q.settings); err == nil {
		c.ConfusedWithTranslations = shown
		c.ConfusedWithTranslationsExtra = extra
	}
	addConfusionTraditional(ctx, h.Store, q.settings, []*models.ConfusionDetail{c})
	return c
}

// componentDefinitionsForWord returns the component definitions (lang →
// definition) of a word's text when the user also has it as a component, or
// nil.
func (h *QuizHandler) componentDefinitionsForWord(ctx context.Context, zhText string, langs []string) (map[string]string, error) {
	userID := UserIDFromContext(ctx)
	isComponent, err := h.Store.IsComponentForUser(ctx, userID, zhText)
	if err != nil || !isComponent {
		return nil, err
	}
	return h.Store.GetComponentDefinitions(ctx, userID, zhText, langs)
}

// componentDefinitionsThatDiffer keeps the component definitions that have at
// least one meaning not in the word's translations of the same language.
func componentDefinitionsThatDiffer(defs map[string]string, translations map[string][]string) map[string]string {
	var out map[string]string
	for lang, def := range defs {
		for _, part := range strings.FieldsFunc(def, func(r rune) bool { return r == ';' || r == ',' }) {
			if strings.TrimSpace(part) != "" && !sm2.CheckAnswer(part, translations[lang]) {
				if out == nil {
					out = map[string]string{}
				}
				out[lang] = def
				break
			}
		}
	}
	return out
}

// isHomophone reports whether the typed hanzi has the same pinyin and tones
// as wordPinyin. The typed word's pinyin comes from the user's own words, else
// from the dictionary (issue #571).
func (h *QuizHandler) isHomophone(ctx context.Context, answer, wordPinyin string) bool {
	if answer == "" || wordPinyin == "" {
		return false
	}
	return sm2.SamePinyin(h.zhPinyin(ctx, answer), wordPinyin)
}

// zhPinyin returns the pinyin of the hanzi text from the user's own words, else
// from the dictionary, or "" when neither has it.
func (h *QuizHandler) zhPinyin(ctx context.Context, text string) string {
	if p, err := h.Store.GetPinyinByZhText(ctx, UserIDFromContext(ctx), text); err != nil {
		log.Printf("answer: GetPinyinByZhText %q: %v", text, err)
	} else if p != nil {
		return *p
	}
	p, err := h.Store.LookupPinyin(ctx, text)
	if err != nil {
		log.Printf("answer: LookupPinyin %q: %v", text, err)
	}
	return p
}

// isOneWordHomophone reports whether the typed meaning differs from one of the
// correct translations in exactly one word, and the typed and the correct word
// are translations of the user's words with the same pinyin and tones, e.g.
// "he has a child" for "she has a child" (他/她 tā, issue #628). That pinyin
// must be part of the card's pinyin, so a word that only shares a meaning with
// the card does not count (issue #655).
func (h *QuizHandler) isOneWordHomophone(ctx context.Context, answer string, translations []string, cardPinyin string) bool {
	pairs := sm2.OneWordDiffs(answer, translations)
	if len(pairs) == 0 {
		return false
	}
	var texts []string
	for _, p := range pairs {
		texts = append(texts, p[0], p[1])
	}
	pinyins, err := h.Store.TranslationPinyins(ctx, UserIDFromContext(ctx), texts)
	if err != nil {
		log.Printf("answer: TranslationPinyins: %v", err)
		return false
	}
	for _, p := range pairs {
		for _, typed := range pinyins[p[0]] {
			for _, want := range pinyins[p[1]] {
				if sm2.SamePinyin(typed, want) && sm2.PinyinInCard(want, cardPinyin) {
					return true
				}
			}
		}
	}
	return false
}
