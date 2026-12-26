package models

import (
	"encoding/json"
	"os"
	"testing"
)

// The cases are shared with the Vitest test of isZhAnswerMode in
// frontend/train-answer.js.
func TestIsZhAnswerMode(t *testing.T) {
	data, err := os.ReadFile("testdata/zh_answer_mode_cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases struct {
		ZhAnswerMode []struct {
			In   string
			Want bool
		} `json:"zh_answer_mode"`
	}
	if err := json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	if len(cases.ZhAnswerMode) == 0 {
		t.Fatal("zh_answer_mode_cases.json has no cases")
	}
	for _, c := range cases.ZhAnswerMode {
		if got := IsZhAnswerMode(c.In); got != c.Want {
			t.Errorf("IsZhAnswerMode(%q) = %v, want %v", c.In, got, c.Want)
		}
	}
}

func TestIsAnswerMode(t *testing.T) {
	for mode, want := range map[string]bool{
		ModeTranslToZh:        true,
		ModeVoiceToZh:         true,
		ModeZhToTransl:        true,
		ModeZhPinyinToTransl:  true,
		ModeZhToTranslNoSound: true,
		ModeVoiceToTransl:     true,
		ModeMaskPinyin:        false,
		ModeNewWord:           false,
		ModeProgressive:       false,
		ModeCycle:             false,
		"":                    false,
		"TRANSL_TO_ZH":        false,
	} {
		if got := IsAnswerMode(mode); got != want {
			t.Errorf("IsAnswerMode(%q) = %v, want %v", mode, got, want)
		}
	}
}
