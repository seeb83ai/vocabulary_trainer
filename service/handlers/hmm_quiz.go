package handlers

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"vocabulary_trainer/db"
	"vocabulary_trainer/models"
	"vocabulary_trainer/sm2"
)

type HMMQuizHandler struct {
	Store *db.Store
}

// hmmCorrectName looks up the library name a mnemonic card asks for. On
// failure it returns the HTTP status to answer with.
func (h *HMMQuizHandler) hmmCorrectName(r *http.Request, entityType, entityKey string) (string, int, error) {
	userID := UserIDFromContext(r.Context())
	switch entityType {
	case models.HMMEntityActor:
		actor, err := h.Store.GetHMMActorByInitial(r.Context(), userID, entityKey)
		if err != nil {
			return "", http.StatusInternalServerError, err
		}
		if actor == nil {
			return "", http.StatusNotFound, errors.New("actor not found")
		}
		return actor.ActorName, 0, nil
	case models.HMMEntityLocation:
		loc, err := h.Store.GetHMMLocationByFinal(r.Context(), userID, entityKey)
		if err != nil {
			return "", http.StatusInternalServerError, err
		}
		if loc == nil {
			return "", http.StatusNotFound, errors.New("location not found")
		}
		return loc.LocationName, 0, nil
	case models.HMMEntityToneRoom:
		tone, err := strconv.Atoi(entityKey)
		if err != nil {
			return "", http.StatusBadRequest, errors.New("entity_key must be a tone number for tone_room")
		}
		room, err := h.Store.GetHMMToneRoom(r.Context(), userID, tone)
		if err != nil {
			return "", http.StatusInternalServerError, err
		}
		if room == nil {
			return "", http.StatusNotFound, errors.New("tone room not found")
		}
		return room.RoomName, 0, nil
	case models.HMMEntityProp:
		props, err := h.Store.GetHMMPropsByRadicals(r.Context(), userID, []string{entityKey})
		if err != nil {
			return "", http.StatusInternalServerError, err
		}
		if len(props) == 0 {
			return "", http.StatusNotFound, errors.New("prop not found")
		}
		return props[0].PropName, 0, nil
	}
	return "", http.StatusBadRequest, errors.New("invalid entity_type")
}

func (h *HMMQuizHandler) Answer(w http.ResponseWriter, r *http.Request) {
	var req models.HMMAnswerRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	req.Answer = strings.TrimSpace(req.Answer)

	switch req.EntityType {
	case models.HMMEntityActor, models.HMMEntityLocation, models.HMMEntityToneRoom, models.HMMEntityProp:
	default:
		writeError(w, http.StatusBadRequest, "invalid entity_type")
		return
	}
	if req.EntityKey == "" {
		writeError(w, http.StatusBadRequest, "entity_key is required")
		return
	}

	correctName, status, err := h.hmmCorrectName(r, req.EntityType, req.EntityKey)
	if err != nil {
		writeError(w, status, err.Error())
		return
	}

	correct := sm2.CheckHMMAnswer(req.Answer, correctName)

	prev, updated, err := h.Store.RecordHMMAnswer(r.Context(), UserIDFromContext(r.Context()), req.EntityType, req.EntityKey, correct)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "progress not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	resp := models.HMMAnswerResponse{
		Correct:       correct,
		CorrectAnswer: correctName,
		NextDue:       updated.DueDate,
		IntervalDays:  updated.IntervalDays,
		TotalCorrect:  updated.TotalCorrect,
		TotalAttempts: updated.TotalAttempts,
		StreakBonus:   updated.StreakBonus,
		Repetitions:   updated.Repetitions,
		Learning:      updated.LearningNewWord,
		Graduated:     prev.LearningNewWord && !updated.LearningNewWord,
		Tier:          sm2.ClassifyTier(updated).String(),
	}
	if !correct {
		resp.YourAnswer = req.Answer
	}
	if prevTier := sm2.ClassifyTier(prev).String(); prevTier != "" && prevTier != resp.Tier {
		resp.PrevTier = prevTier
	}

	writeJSON(w, http.StatusOK, resp)
}

// Skip moves an HMM entity's due date forward by the requested number of days
// (default 7) without recording an attempt.
func (h *HMMQuizHandler) Skip(w http.ResponseWriter, r *http.Request) {
	var req struct {
		EntityType string `json:"entity_type"`
		EntityKey  string `json:"entity_key"`
		Days       int    `json:"days"`
		Reveal     bool   `json:"reveal"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	switch req.EntityType {
	case models.HMMEntityActor, models.HMMEntityLocation, models.HMMEntityToneRoom, models.HMMEntityProp:
	default:
		writeError(w, http.StatusBadRequest, "invalid entity_type")
		return
	}
	if req.EntityKey == "" {
		writeError(w, http.StatusBadRequest, "entity_key is required")
		return
	}
	if req.Days <= 0 {
		req.Days = 7
	}
	if err := h.Store.SkipHMM(r.Context(), UserIDFromContext(r.Context()), req.EntityType, req.EntityKey, req.Days); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "progress not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if !req.Reveal {
		w.WriteHeader(http.StatusNoContent)
		return
	}

	// Issue #536: return the skipped card's name.
	correctName, status, err := h.hmmCorrectName(r, req.EntityType, req.EntityKey)
	if err != nil {
		writeError(w, status, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, models.SkipRevealResponse{CorrectAnswer: correctName})
}
