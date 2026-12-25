package db

import (
	"context"
	"testing"
	"vocabulary_trainer/models"
)

// tierBoundaryCases has a word on each side of every tier boundary: 2/3 and
// 9/10 attempts, 50, 70 and 85 % effective accuracy. daily is the daily_stats
// bucket, stats is the AccBuckets key ("" = the word is in no bucket).
var tierBoundaryCases = []struct {
	name                     string
	correct, attempts, bonus int
	learning                 bool
	daily, stats             string
}{
	// A word in the learning phase is New with every result, also before the first answer.
	{"learning, no attempts", 0, 0, 0, true, "new", "new"},
	{"learning, wrong answers", 0, 5, 0, true, "new", "new"},
	{"learning, mastered numbers", 10, 10, 0, true, "new", "new"},
	// A graduated word without attempts: Struggling in SQL, in no word-stat bucket.
	{"graduated, no attempts", 0, 0, 0, false, "0-49", ""},
	{"2 attempts, 100 %", 2, 2, 0, false, "0-49", "0-49"},
	{"2 attempts, bonus above 100 %", 2, 2, 3, false, "0-49", "0-49"},
	{"3 attempts, 33 %", 1, 3, 0, false, "0-49", "0-49"},
	{"3 attempts, 67 %", 2, 3, 0, false, "50-69", "50-69"},
	{"3 attempts, 100 %", 3, 3, 0, false, "50-69", "50-69"},
	{"4 attempts, 50 %", 2, 4, 0, false, "50-69", "50-69"},
	{"9 attempts, 44 %", 4, 9, 0, false, "0-49", "0-49"},
	{"9 attempts, 78 %", 7, 9, 0, false, "50-69", "50-69"},
	{"9 attempts, 100 %", 9, 9, 0, false, "50-69", "50-69"},
	{"10 attempts, 40 %", 4, 10, 0, false, "0-49", "0-49"},
	{"10 attempts, 50 %", 5, 10, 0, false, "50-69", "50-69"},
	{"10 attempts, 60 %", 6, 10, 0, false, "50-69", "50-69"},
	{"10 attempts, 70 %", 7, 10, 0, false, "70-84", "70-84"},
	{"10 attempts, 80 %", 8, 10, 0, false, "70-84", "70-84"},
	{"10 attempts, 90 %", 9, 10, 0, false, "85-100", "85-100"},
	{"20 attempts, 85 %", 17, 20, 0, false, "85-100", "85-100"},
	{"49 %", 49, 100, 0, false, "0-49", "0-49"},
	{"50 %", 50, 100, 0, false, "50-69", "50-69"},
	{"69 %", 69, 100, 0, false, "50-69", "50-69"},
	{"70 %", 70, 100, 0, false, "70-84", "70-84"},
	{"84 %", 84, 100, 0, false, "70-84", "70-84"},
	{"85 %", 85, 100, 0, false, "85-100", "85-100"},
	{"bonus to 49 %", 40, 100, 9, false, "0-49", "0-49"},
	{"bonus to 50 %", 40, 100, 10, false, "50-69", "50-69"},
	{"bonus to 70 %", 4, 10, 3, false, "70-84", "70-84"},
	{"bonus to 84 %", 40, 100, 44, false, "70-84", "70-84"},
	{"bonus to 85 %", 16, 20, 1, false, "85-100", "85-100"},
}

// setTierProgress gives the introduced word the result of a boundary case. The
// word is due tomorrow, so that GetNextCard does not serve it.
func setTierProgress(t *testing.T, s *Store, wordID int64, correct, attempts, bonus int, learning bool) {
	t.Helper()
	if _, err := s.db.Exec(`UPDATE sm2_progress
		SET first_seen_at = datetime('now', '-5 days'), due_date = datetime('now', '+1 day'),
		    total_correct = ?, total_attempts = ?, streak_bonus = ?, learning_new_word = ?
		WHERE word_id = ?`, correct, attempts, bonus, learning, wordID); err != nil {
		t.Fatal(err)
	}
}

func TestTierBoundaries_DailyStatBuckets(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	id := seedWord(t, s, "水", "", []string{"water"})

	for _, c := range tierBoundaryCases {
		t.Run(c.name, func(t *testing.T) {
			setTierProgress(t, s, id, c.correct, c.attempts, c.bonus, c.learning)
			if _, err := recordDailyStat(ctx, s.db, 2, true); err != nil {
				t.Fatal(err)
			}
			hist, err := s.GetDailyStatsHistory(ctx, 2)
			if err != nil {
				t.Fatal(err)
			}
			if len(hist) != 1 {
				t.Fatalf("want 1 daily_stats row, got %d", len(hist))
			}
			got := map[string]int{
				"new": hist[0].BucketNew, "0-49": hist[0].BucketStruggling, "50-69": hist[0].BucketLearning,
				"70-84": hist[0].BucketPracticing, "85-100": hist[0].BucketMastered,
			}
			for key, n := range got {
				want := 0
				if key == c.daily {
					want = 1
				}
				if n != want {
					t.Errorf("bucket %s: want %d, got %d", key, want, n)
				}
			}
		})
	}
}

func TestTierBoundaries_WordStatBuckets(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	id, err := s.CreateWord(ctx, 2, models.CreateWordRequest{
		ZhText: "水", Translations: map[string][]string{"en": {"water"}}, Tags: []string{"vip"},
	})
	if err != nil {
		t.Fatal(err)
	}

	for _, c := range tierBoundaryCases {
		t.Run(c.name, func(t *testing.T) {
			setTierProgress(t, s, id, c.correct, c.attempts, c.bonus, c.learning)
			// The breakdown with and without a tag filter comes from different code.
			for _, tags := range [][]string{nil, {"vip"}} {
				resp, err := s.GetWordStats(ctx, 2, tags)
				if err != nil {
					t.Fatal(err)
				}
				for key, n := range resp.AccBuckets {
					want := 0
					if key == c.stats {
						want = 1
					}
					if n != want {
						t.Errorf("tags %v, bucket %s: want %d, got %d", tags, key, want, n)
					}
				}
			}
		})
	}
}

// The Max Struggling and Max Learning gates count the same words as the
// daily-stat buckets. With a limit of 0, one word in the tier blocks new words.
func TestTierBoundaries_NewWordGates(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	id := seedWord(t, s, "水", "", []string{"water"})
	seedWord(t, s, "火", "", []string{"fire"}) // unseen

	gates := []struct {
		name, bucket string
		gate         func(*models.UserSettings)
	}{
		{"struggling", "0-49", func(st *models.UserSettings) { st.BaselineStrugglingEnabled, st.BaselineStrugglingValue = true, 0 }},
		{"learning", "50-69", func(st *models.UserSettings) { st.BaselineLearningEnabled, st.BaselineLearningValue = true, 0 }},
	}
	for _, c := range tierBoundaryCases {
		t.Run(c.name, func(t *testing.T) {
			setTierProgress(t, s, id, c.correct, c.attempts, c.bonus, c.learning)
			for _, g := range gates {
				w, err := nextPacedCard(ctx, s, 2, nil, nil, g.gate)
				if err != nil {
					t.Fatal(err)
				}
				if blocked := w == nil; blocked != (c.daily == g.bucket) {
					t.Errorf("%s gate: blocked = %v, want %v", g.name, blocked, c.daily == g.bucket)
				}
			}
		})
	}
}
