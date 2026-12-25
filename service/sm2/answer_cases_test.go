package sm2

import (
	"encoding/json"
	"os"
	"slices"
	"testing"
)

// The cases are shared with the Vitest tests of normalizeAnswer,
// expandVariants and isTransCorrect in frontend/train-answer.js.
func TestSharedAnswerCases(t *testing.T) {
	data, err := os.ReadFile("testdata/answer_cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases struct {
		Normalize []struct{ In, Want string } `json:"normalize"`
		Variants  []struct {
			In   string
			Want []string
		} `json:"variants"`
		Check []struct {
			Answer   string
			Accepted []string
			Want     bool
		} `json:"check"`
	}
	if err := json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	if len(cases.Normalize) == 0 || len(cases.Variants) == 0 || len(cases.Check) == 0 {
		t.Fatal("answer_cases.json: a group has no cases")
	}
	for _, c := range cases.Normalize {
		if got := NormalizeAnswer(c.In); got != c.Want {
			t.Errorf("NormalizeAnswer(%q) = %q, want %q", c.In, got, c.Want)
		}
	}
	for _, c := range cases.Variants {
		got := ExpandVariants(c.In)
		slices.Sort(got)
		if !slices.Equal(got, c.Want) {
			t.Errorf("ExpandVariants(%q) = %q, want %q", c.In, got, c.Want)
		}
	}
	for _, c := range cases.Check {
		if got := CheckAnswer(c.Answer, c.Accepted); got != c.Want {
			t.Errorf("CheckAnswer(%q, %q) = %v, want %v", c.Answer, c.Accepted, got, c.Want)
		}
	}
}
