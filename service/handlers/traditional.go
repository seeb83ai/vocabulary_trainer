package handlers

import (
	"context"
	"log"
	"vocabulary_trainer/models"
)

type traditionalStore interface {
	TraditionalOf(ctx context.Context, ids []int64) (map[int64]string, error)
}

// traditionalForms returns the traditional forms of the given zh words when
// the user turned on show_traditional, else nil. A lookup error only costs
// the hint, so it is logged, not returned.
func traditionalForms(ctx context.Context, store traditionalStore, st *models.UserSettings, ids ...int64) map[int64]string {
	if st == nil || !st.ShowTraditional || len(ids) == 0 {
		return nil
	}
	forms, err := store.TraditionalOf(ctx, ids)
	if err != nil {
		log.Printf("traditional forms %v: %v", ids, err)
		return nil
	}
	return forms
}

// zhPromptModes are the card modes whose prompt is the Chinese text: only
// these show the traditional hint before the answer.
var zhPromptModes = map[string]bool{
	models.ModeNewWord:           true,
	models.ModeZhToTransl:        true,
	models.ModeZhToTranslNoSound: true,
	models.ModeZhPinyinToTransl:  true,
}

// addConfusionTraditional sets the traditional forms of the word sides of
// mix-ups.
func addConfusionTraditional(ctx context.Context, store traditionalStore, st *models.UserSettings, items []*models.ConfusionDetail) {
	var ids []int64
	for _, c := range items {
		if c.ZhKind == models.ConfusionKindWord {
			ids = append(ids, c.ZhWordID)
		}
		if c.ConfusedWithKind == models.ConfusionKindWord {
			ids = append(ids, c.ConfusedWithID)
		}
	}
	forms := traditionalForms(ctx, store, st, ids...)
	for _, c := range items {
		if c.ZhKind == models.ConfusionKindWord {
			c.ZhTraditional = forms[c.ZhWordID]
		}
		if c.ConfusedWithKind == models.ConfusionKindWord {
			c.ConfusedWithTraditional = forms[c.ConfusedWithID]
		}
	}
}
