package handlers

import (
	"net/http"
	"time"
	"vocabulary_trainer/db"
	"vocabulary_trainer/models"
)

type MismatchesHandler struct {
	Store *db.Store
}

// mismatchDays is the age limit of the pairs that List returns by default.
const mismatchDays = 30

// List returns the confusion pairs of the last mismatchDays days, or all pairs with ?all=1.
func (h *MismatchesHandler) List(w http.ResponseWriter, r *http.Request) {
	userID := UserIDFromContext(r.Context())
	var since time.Time
	if r.URL.Query().Get("all") != "1" {
		since = time.Now().AddDate(0, 0, -mismatchDays)
	}
	items, err := h.Store.GetConfusions(r.Context(), userID, since)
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
