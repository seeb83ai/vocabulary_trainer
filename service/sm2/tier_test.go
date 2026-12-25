package sm2

import (
	"encoding/json"
	"os"
	"testing"
	"vocabulary_trainer/models"
)

func prog(attempts, correct, streak int, learning bool) models.SM2Progress {
	return models.SM2Progress{
		TotalAttempts:   attempts,
		TotalCorrect:    correct,
		StreakBonus:     streak,
		LearningNewWord: learning,
	}
}

// TestClassifyTier reads its cases from testdata/tier_cases.json. The Vitest
// test of wordTier in service/frontend/app.js uses the same cases. The label ""
// stands for "no tier" (null in JS).
func TestClassifyTier(t *testing.T) {
	data, err := os.ReadFile("testdata/tier_cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Name            string `json:"name"`
		TotalCorrect    int    `json:"total_correct"`
		TotalAttempts   int    `json:"total_attempts"`
		StreakBonus     int    `json:"streak_bonus"`
		LearningNewWord bool   `json:"learning_new_word"`
		Label           string `json:"label"`
	}
	if err := json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	if len(cases) == 0 {
		t.Fatal("no cases in tier_cases.json")
	}
	for _, c := range cases {
		t.Run(c.Name, func(t *testing.T) {
			got := ClassifyTier(prog(c.TotalAttempts, c.TotalCorrect, c.StreakBonus, c.LearningNewWord))
			if got.String() != c.Label {
				t.Errorf("ClassifyTier = %q, want %q", got, c.Label)
			}
		})
	}
}

func TestTierString(t *testing.T) {
	cases := map[Tier]string{
		TierNone:       "",
		TierNew:        "New",
		TierStruggling: "Struggling",
		TierLearning:   "Learning",
		TierPracticing: "Practicing",
		TierMastered:   "Mastered",
	}
	for tr, want := range cases {
		if tr.String() != want {
			t.Errorf("Tier(%d).String() = %q, want %q", tr, tr.String(), want)
		}
	}
}

func TestTierFromBucketKey(t *testing.T) {
	cases := []struct {
		key  string
		want Tier
	}{
		{"new", TierNew},
		{"0-49", TierStruggling},
		{"50-69", TierLearning},
		{"70-84", TierPracticing},
		{"85-100", TierMastered},
		{"", TierNone},
		{"bogus", TierNone},
	}
	for _, c := range cases {
		if got := TierFromBucketKey(c.key); got != c.want {
			t.Errorf("TierFromBucketKey(%q) = %v, want %v", c.key, got, c.want)
		}
	}
}

func TestTierFromBucketKey_RoundTripsWithBucketKey(t *testing.T) {
	for _, tr := range []Tier{TierNew, TierStruggling, TierLearning, TierPracticing, TierMastered} {
		key := tr.BucketKey()
		if got := TierFromBucketKey(key); got != tr {
			t.Errorf("TierFromBucketKey(BucketKey(%v)=%q) = %v, want %v", tr, key, got, tr)
		}
	}
}
