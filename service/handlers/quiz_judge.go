package handlers

import (
	"context"

	"vocabulary_trainer/models"
)

// question is a word card, with everything that the check and the result of an
// answer need.
type question struct {
	word         *models.WordDetail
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
	q := &question{word: word, langs: langs}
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
