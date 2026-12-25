package handlers

import (
	"net/http"
	"vocabulary_trainer/db"
	"vocabulary_trainer/models"
)

type MismatchesHandler struct {
	Store *db.Store
}

func (h *MismatchesHandler) List(w http.ResponseWriter, r *http.Request) {
	userID := UserIDFromContext(r.Context())
	items, err := h.Store.GetConfusions(r.Context(), userID)
	if err != nil {
		internalError(w, err)
		return
	}
	st, _ := h.Store.GetUserSettings(r.Context(), userID)
	ptrs := make([]*models.ConfusionDetail, len(items))
	for i := range items {
		ptrs[i] = &items[i]
	}
	addConfusionTraditional(r.Context(), h.Store, st, ptrs)
	writeJSON(w, http.StatusOK, items)
}
