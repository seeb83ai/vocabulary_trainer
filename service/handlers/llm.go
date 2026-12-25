package handlers

import (
	"encoding/json"
	"fmt"
	"log"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"
	"vocabulary_trainer/db"
	"vocabulary_trainer/llm"
)

type LLMHandler struct {
	Client          llm.Client // server-configured client (may be nil)
	Store           *db.Store
	SettingsHandler *SettingsHandler // may be nil when auth is disabled
}

type llmGenerateRequest struct {
	Actor    string   `json:"actor"`
	Location string   `json:"location"`
	Room     string   `json:"room"`
	Props    []string `json:"props"`
}

type llmGenerateResponse struct {
	Text string `json:"text"`
}

const llmSystemPrompt = `You are a creative writing assistant for the Hanzi Movie Method, a mnemonic system for memorizing Chinese characters. Your task is to write exactly one short, vivid scene. Respond with only the scene text — no preamble, no numbering, no labels, no explanation.`

// GenerateScene writes a mnemonic scene for a word with the LLM.
func (h *LLMHandler) GenerateScene(w http.ResponseWriter, r *http.Request) {
	client, ok := h.clientFor(w, r)
	if !ok {
		return
	}
	if subj, ok := wordSubject(w, r, h.Store); ok {
		h.generateScene(w, r, client, subj)
	}
}

// GenerateCompScene writes a mnemonic scene for a component character with the LLM.
func (h *LLMHandler) GenerateCompScene(w http.ResponseWriter, r *http.Request) {
	client, ok := h.clientFor(w, r)
	if !ok {
		return
	}
	subj, ok := componentSubject(w, r, h.Store)
	if !ok {
		return
	}
	if len(subj.meanings) == 0 {
		writeError(w, http.StatusNotFound, "component not found")
		return
	}
	h.generateScene(w, r, client, subj)
}

func (h *LLMHandler) generateScene(w http.ResponseWriter, r *http.Request, client llm.Client, subj sceneSubject) {
	var req llmGenerateRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	prompt := scenePrompt(subj, req, primaryLang(r.Context(), h.Store, UserIDFromContext(r.Context())))
	writeLLMJSON(w, func() (any, error) {
		text, err := client.Generate(r.Context(), llm.Request{
			System: llmSystemPrompt,
			User:   prompt,
		})
		if err != nil {
			return nil, err
		}
		log.Printf("LLM response: %v\n", text)
		return llmGenerateResponse{Text: text}, nil
	})
}

// scenePrompt builds the user message for generateScene. The text, meanings
// and pinyin come from the DB, not from the request. All values are sanitized
// and sit inside XML tags so the LLM treats them as data. The LLM answers in
// lang, and the meanings in lang come first.
func scenePrompt(subj sceneSubject, req llmGenerateRequest, lang string) string {
	initial, final, tone := subj.syllable()
	if initial == "null" || initial == "" {
		initial = "Ø"
	}
	if final == "null" || final == "" {
		final = "Ø"
	}
	list := func(values []string, empty string) string {
		var out []string
		for _, v := range values {
			if v = sanitizeLLMField(v); v != "" {
				out = append(out, v)
			}
		}
		if len(out) == 0 {
			return empty
		}
		return strings.Join(out, ", ")
	}
	meanings := slices.Clone(subj.meanings[lang])
	for _, l := range slices.Sorted(maps.Keys(subj.meanings)) {
		if l != lang {
			meanings = append(meanings, subj.meanings[l]...)
		}
	}
	langName := sentenceLangNames[lang]
	if langName == "" {
		langName = lang
	}
	return fmt.Sprintf(
		"Chinese %[1]s: <word>%[2]s</word>\n"+
			"Meaning: <meaning>%[3]s</meaning>\n"+
			"Actor: <actor>%[4]s</actor> (initial consonant: <initial>%[5]s</initial>)\n"+
			"Location: <location>%[6]s</location> (final sound: <final>%[7]s</final>)\n"+
			"Room: <room>%[8]s</room> (tone: <tone>%[9]d</tone>)\n"+
			"Props: <props>%[10]s</props>\n\n"+
			"Answer in %[11]s\n"+
			"Write one vivid, memorable movie scene where the actor is in the location, "+
			"in the room, interacting with the props in a way that encodes the %[1]s's meaning. "+
			"Be concrete, visual, and strange enough to be memorable.",
		subj.kind, sanitizeLLMField(subj.text), list(meanings, "unknown"),
		sanitizeLLMField(req.Actor), initial,
		sanitizeLLMField(req.Location), final,
		sanitizeLLMField(req.Room), tone,
		list(req.Props, "(none)"),
		langName,
	)
}

// clientFor resolves the LLM client for the request's user — a personal key
// takes precedence over the server client — and checks that the user may use
// it (plus/admin, or a personal key). On failure it writes the error response
// and returns false.
func (h *LLMHandler) clientFor(w http.ResponseWriter, r *http.Request) (llm.Client, bool) {
	userID := UserIDFromContext(r.Context())
	client := h.Client
	hasUserKey := false
	if h.SettingsHandler != nil {
		if uc := h.SettingsHandler.UserLLMClient(r, userID); uc != nil {
			client = uc
			hasUserKey = true
		}
	}
	if client == nil {
		writeError(w, http.StatusServiceUnavailable, "LLM not configured")
		return nil, false
	}
	if !hasUserKey {
		role, err := h.Store.GetUserRole(r.Context(), userID)
		if err != nil || (role != "plus" && role != "admin") {
			writeError(w, http.StatusForbidden, "feature requires plus account or a personal LLM key")
			return nil, false
		}
	}
	return client, true
}

// writeLLMJSON runs the LLM work in run and writes its result as JSON. While
// run is busy it flushes a space byte every 5s so the WSL2→Windows TCP
// connection is not treated as idle and reset before the LLM finishes.
func writeLLMJSON(w http.ResponseWriter, run func() (any, error)) {
	type result struct {
		body any
		err  error
	}
	done := make(chan result, 1)
	go func() {
		body, err := run()
		done <- result{body, err}
	}()

	flusher, canFlush := w.(http.Flusher)
	w.Header().Set("Content-Type", "application/json")
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	started := false
	for {
		select {
		case res := <-done:
			if res.err != nil {
				log.Printf("Error: LLM request failed: %v\n", res.err)
				if !started {
					// No bytes written yet — can still set a proper 500 status.
					writeError(w, http.StatusInternalServerError, "LLM request failed")
				} else {
					// Status 200 already committed via keep-alive flush; signal
					// the error in the body so the client can detect it.
					w.Write([]byte(`{"error":"LLM request failed"}`)) //nolint:errcheck
				}
				return
			}
			json.NewEncoder(w).Encode(res.body) //nolint:errcheck
			return
		case <-ticker.C:
			if canFlush {
				started = true
				w.Write([]byte(" ")) //nolint:errcheck
				flusher.Flush()
			}
		}
	}
}

// sanitizeLLMField strips control characters (including newlines) and limits
// length to 100 runes to reduce prompt injection surface.
func sanitizeLLMField(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r < 32 {
			b.WriteRune(' ')
		} else {
			b.WriteRune(r)
		}
	}
	out := strings.TrimSpace(b.String())
	runes := []rune(out)
	if len(runes) > 100 {
		out = string(runes[:100])
	}
	return out
}
