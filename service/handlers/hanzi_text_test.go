package handlers

import (
	"encoding/json"
	"os"
	"testing"
)

// The cases are shared with the Vitest tests of stripHanziParts, isNoise and
// isSpeakableZh in frontend/train-answer.js.
func TestHanziTextRules(t *testing.T) {
	data, err := os.ReadFile("testdata/hanzi_text_cases.json")
	if err != nil {
		t.Fatal(err)
	}
	type boolCase struct {
		In   string
		Want bool
	}
	var cases struct {
		StripHanziParts []struct{ In, Want string } `json:"strip_hanzi_parts"`
		Noise           []boolCase                  `json:"noise"`
		SpeakableZh     []boolCase                  `json:"speakable_zh"`
	}
	if err := json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	if len(cases.StripHanziParts) == 0 || len(cases.Noise) == 0 || len(cases.SpeakableZh) == 0 {
		t.Fatal("hanzi_text_cases.json: a group has no cases")
	}
	for _, c := range cases.StripHanziParts {
		if got := stripHanziParts(c.In); got != c.Want {
			t.Errorf("stripHanziParts(%q) = %q, want %q", c.In, got, c.Want)
		}
	}
	for _, c := range cases.Noise {
		if got := isNoiseTranslation(c.In); got != c.Want {
			t.Errorf("isNoiseTranslation(%q) = %v, want %v", c.In, got, c.Want)
		}
	}
	for _, c := range cases.SpeakableZh {
		if got := isSpeakableZh(c.In); got != c.Want {
			t.Errorf("isSpeakableZh(%q) = %v, want %v", c.In, got, c.Want)
		}
	}
}
