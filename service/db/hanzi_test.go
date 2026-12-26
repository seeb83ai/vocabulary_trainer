package db

import (
	"context"
	"fmt"
	"testing"
	"time"
	"vocabulary_trainer/models"
)

// TestGetHanziDecomposition_IsSemantic_Pictophonetic verifies that for a
// pictophonetic character the semantic component gets is_semantic=true and
// the phonetic-only component gets is_semantic=false.
func TestGetHanziDecomposition_IsSemantic_Pictophonetic(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()

	ety := `{"type":"pictophonetic","phonetic":"马","semantic":"女","hint":"mother"}`
	seedHanziFull(t, s, "妈", "mother", "⿰女马", ety, "女", "")
	seedHanziFull(t, s, "女", "woman; female", "", "", "", "")
	seedHanziFull(t, s, "马", "horse", "", "", "", "")

	results, err := s.GetHanziDecomposition(ctx, 2, []rune("妈"))
	if err != nil {
		t.Fatalf("GetHanziDecomposition: %v", err)
	}
	if len(results) != 1 {
		t.Fatalf("want 1 result, got %d", len(results))
	}

	parent := results[0]
	if parent.IsSemantic != nil {
		t.Errorf("top-level char should not have IsSemantic set, got %v", *parent.IsSemantic)
	}
	if len(parent.Components) != 2 {
		t.Fatalf("want 2 components, got %d", len(parent.Components))
	}

	byChar := map[string]bool{}
	for _, c := range parent.Components {
		if c.IsSemantic == nil {
			t.Errorf("component %q missing IsSemantic", c.Character)
			continue
		}
		byChar[c.Character] = *c.IsSemantic
	}

	if !byChar["女"] {
		t.Errorf("want 女 (semantic) to have is_semantic=true")
	}
	if byChar["马"] {
		t.Errorf("want 马 (phonetic-only) to have is_semantic=false")
	}
}

// TestGetHanziDecomposition_IsSemantic_Ideographic verifies that all
// components of an ideographic character get is_semantic=true.
func TestGetHanziDecomposition_IsSemantic_Ideographic(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()

	ety := `{"type":"ideographic","hint":"sun + moon = bright"}`
	seedHanziFull(t, s, "明", "bright", "⿰日月", ety, "日", "")
	seedHanziFull(t, s, "日", "sun; day", "", "", "", "")
	seedHanziFull(t, s, "月", "moon; month", "", "", "", "")

	results, err := s.GetHanziDecomposition(ctx, 2, []rune("明"))
	if err != nil {
		t.Fatalf("GetHanziDecomposition: %v", err)
	}
	if len(results) != 1 {
		t.Fatalf("want 1 result, got %d", len(results))
	}

	for _, c := range results[0].Components {
		if c.IsSemantic == nil {
			t.Errorf("component %q missing IsSemantic", c.Character)
			continue
		}
		if !*c.IsSemantic {
			t.Errorf("want component %q is_semantic=true for ideographic char, got false", c.Character)
		}
	}
}

// TestGetHanziDecomposition_IsSemantic_PinyinFallback verifies that without
// etymology, the pinyin similarity fallback marks the matching component
// as phonetic (is_semantic=false).
func TestGetHanziDecomposition_IsSemantic_PinyinFallback(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()

	// Parent 请 (qǐng) with no etymology. Component 青 (qīng) shares final →
	// phonetic. Component 讠 (yán) has different final → semantic.
	seedHanziFull(t, s, "请", "please; request", "⿰讠青", "", "讠", `["qǐng"]`)
	seedHanziFull(t, s, "青", "blue; green", "", "", "", `["qīng"]`)
	seedHanziFull(t, s, "讠", "speech radical", "", "", "", `["yán"]`)

	results, err := s.GetHanziDecomposition(ctx, 2, []rune("请"))
	if err != nil {
		t.Fatalf("GetHanziDecomposition: %v", err)
	}
	if len(results) != 1 {
		t.Fatalf("want 1 result, got %d", len(results))
	}

	byChar := map[string]bool{}
	for _, c := range results[0].Components {
		if c.IsSemantic == nil {
			t.Errorf("component %q missing IsSemantic", c.Character)
			continue
		}
		byChar[c.Character] = *c.IsSemantic
	}

	if byChar["青"] {
		t.Errorf("want 青 (pinyin-similar) to have is_semantic=false")
	}
	if !byChar["讠"] {
		t.Errorf("want 讠 (different pinyin) to have is_semantic=true")
	}
}

// TestGetHanziDecomposition_IsSemantic_TopLevelUnset verifies that top-level
// queried characters never have IsSemantic populated (it is only set on
// entries that are components of some parent).
func TestGetHanziDecomposition_IsSemantic_TopLevelUnset(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()

	seedHanziFull(t, s, "女", "woman; female", "", "", "", "")

	results, err := s.GetHanziDecomposition(ctx, 2, []rune("女"))
	if err != nil {
		t.Fatalf("GetHanziDecomposition: %v", err)
	}
	if len(results) != 1 {
		t.Fatalf("want 1 result, got %d", len(results))
	}
	if results[0].IsSemantic != nil {
		t.Errorf("top-level char should not have IsSemantic set, got %v", *results[0].IsSemantic)
	}
}

func TestAnnotateComponentDefinitions_PopulatesENAndDE(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()

	s.SeedHanziDecompositionWithDecompForTest(ctx, "好", "good", "⿰女子")
	s.SeedHanziDecompositionForTest(ctx, "女", "woman")
	s.SeedHanziDecompositionForTest(ctx, "子", "child")
	if err := s.SeedHanziTranslationForTest(ctx, "女", "de", "Frau"); err != nil {
		t.Fatalf("seed DE translation: %v", err)
	}

	results, err := s.GetHanziDecomposition(ctx, 2, []rune("好"))
	if err != nil {
		t.Fatalf("GetHanziDecomposition: %v", err)
	}
	if len(results) == 0 || len(results[0].Components) == 0 {
		t.Skip("no components — decomposition not seeded correctly")
	}

	if err := s.AnnotateComponentDefinitions(ctx, 2, results, []string{"en", "de"}); err != nil {
		t.Fatalf("AnnotateComponentDefinitions: %v", err)
	}

	byChar := map[string]map[string]string{}
	for _, comp := range results[0].Components {
		byChar[comp.Character] = comp.Definitions
	}
	if defs := byChar["女"]; defs["en"] != "woman" {
		t.Errorf("女 EN: want %q, got %q", "woman", defs["en"])
	}
	if defs := byChar["女"]; defs["de"] != "Frau" {
		t.Errorf("女 DE: want %q, got %q", "Frau", defs["de"])
	}
	if defs := byChar["子"]; defs["en"] != "child" {
		t.Errorf("子 EN: want %q, got %q", "child", defs["en"])
	}
}

func TestAnnotateComponentDefinitions_NoLangsIsNoop(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()

	s.SeedHanziDecompositionWithDecompForTest(ctx, "好", "good", "⿰女子")
	s.SeedHanziDecompositionForTest(ctx, "女", "woman")
	s.SeedHanziDecompositionForTest(ctx, "子", "child")

	results, err := s.GetHanziDecomposition(ctx, 2, []rune("好"))
	if err != nil {
		t.Fatalf("GetHanziDecomposition: %v", err)
	}
	if err := s.AnnotateComponentDefinitions(ctx, 2, results, nil); err != nil {
		t.Fatalf("AnnotateComponentDefinitions: %v", err)
	}
	for _, comp := range results[0].Components {
		if comp.Definitions != nil {
			t.Errorf("component %q: expected nil Definitions with no langs, got %v", comp.Character, comp.Definitions)
		}
	}
}

func TestAnnotateNewComponents_MarksNewAndExisting(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	userID := int64(2)

	// Seed decomposition data: 好 = 女 + 子
	s.SeedHanziDecompositionWithDecompForTest(ctx, "好", "good", "⿰女子")
	s.SeedHanziDecompositionForTest(ctx, "女", "woman")
	s.SeedHanziDecompositionForTest(ctx, "子", "child")

	results, err := s.GetHanziDecomposition(ctx, 2, []rune("好"))
	if err != nil {
		t.Fatalf("GetHanziDecomposition: %v", err)
	}
	if len(results) == 0 || len(results[0].Components) == 0 {
		t.Skip("no components found — decomposition not seeded correctly")
	}

	// Before any component_progress row: both should be new.
	if err := s.AnnotateNewComponents(ctx, userID, results); err != nil {
		t.Fatalf("AnnotateNewComponents (before insert): %v", err)
	}
	for _, comp := range results[0].Components {
		if comp.IsNewComponent == nil || !*comp.IsNewComponent {
			t.Errorf("component %q: want is_new_component=true before progress row, got %v", comp.Character, comp.IsNewComponent)
		}
	}

	// Insert a progress row for 女 with total_attempts=0 (exists but never trained).
	s.InsertComponentProgressForTest(ctx, userID, "女", time.Now())

	results2, err := s.GetHanziDecomposition(ctx, 2, []rune("好"))
	if err != nil {
		t.Fatalf("GetHanziDecomposition (2nd): %v", err)
	}
	if err := s.AnnotateNewComponents(ctx, userID, results2); err != nil {
		t.Fatalf("AnnotateNewComponents (untrained row): %v", err)
	}
	for _, comp := range results2[0].Components {
		if comp.IsNewComponent == nil || !*comp.IsNewComponent {
			t.Errorf("component %q: want is_new_component=true when total_attempts=0, got %v", comp.Character, comp.IsNewComponent)
		}
	}

	// Mark 女 as trained (total_attempts > 0).
	if _, err := s.db.ExecContext(ctx,
		`UPDATE component_progress SET total_attempts = 1 WHERE user_id = ? AND character = '女'`, userID,
	); err != nil {
		t.Fatalf("update total_attempts: %v", err)
	}

	results3, err := s.GetHanziDecomposition(ctx, 2, []rune("好"))
	if err != nil {
		t.Fatalf("GetHanziDecomposition (3rd): %v", err)
	}
	if err := s.AnnotateNewComponents(ctx, userID, results3); err != nil {
		t.Fatalf("AnnotateNewComponents (trained row): %v", err)
	}
	byChar := map[string]*bool{}
	for _, comp := range results3[0].Components {
		byChar[comp.Character] = comp.IsNewComponent
	}
	if v := byChar["女"]; v == nil || *v {
		t.Errorf("component 女: want is_new_component=false after total_attempts=1, got %v", v)
	}
	if v := byChar["子"]; v == nil || !*v {
		t.Errorf("component 子: want is_new_component=true (no progress row), got %v", v)
	}
}

func TestStoreTranslationForZhChar_IsFoundByLaterLookups(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	if err := s.StoreTranslationForZhChar(ctx, "彳", "step", "en"); err != nil {
		t.Fatalf("StoreTranslationForZhChar: %v", err)
	}
	got, err := s.GetTranslationsByZhTexts(ctx, []string{"彳"}, "en")
	if err != nil {
		t.Fatal(err)
	}
	if got["彳"] != "step" {
		t.Errorf("lookup = %v, want 彳 → step", got)
	}
}

func TestStoreTranslationForZhChar_LeavesLearnerWordsAlone(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	id, err := s.CreateWord(ctx, 2, models.CreateWordRequest{ZhText: "木", Translations: map[string][]string{"en": {"wood"}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.StoreTranslationForZhChar(ctx, "木", "tree", "en"); err != nil {
		t.Fatalf("StoreTranslationForZhChar: %v", err)
	}
	wd, _ := s.GetWordByID(ctx, 2, id)
	if fmt.Sprint(wd.Translations["en"]) != "[wood]" {
		t.Errorf("learner glosses = %v, want [wood] unchanged", wd.Translations["en"])
	}
}

func TestGetTranslationsByZhTexts_DoesNotShowOtherLearnersGlosses(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	if _, err := s.CreateWord(ctx, 2, models.CreateWordRequest{ZhText: "木", Translations: map[string][]string{"en": {"my private note"}}}); err != nil {
		t.Fatal(err)
	}
	seedLibraryWord(t, s, "木", "mù", map[string][]string{"en": {"wood"}})
	got, err := s.GetTranslationsByZhTexts(ctx, []string{"木"}, "en")
	if err != nil {
		t.Fatal(err)
	}
	if got["木"] != "wood" {
		t.Errorf("lookup = %v, want the library gloss wood", got)
	}
}

// saveUserDecomposition stores an edit of the user and fails the test on error.
func saveUserDecomposition(t *testing.T, s *Store, userID int64, char, decomp string) {
	t.Helper()
	if err := s.SaveUserHanziDecomposition(context.Background(), userID, char, decomp); err != nil {
		t.Fatalf("SaveUserHanziDecomposition %q: %v", char, err)
	}
}

// userDecomposition returns what the character breakdown of the user shows:
// the decomposition and the characters of its components.
func userDecomposition(t *testing.T, s *Store, userID int64, char string) string {
	t.Helper()
	res, err := s.GetHanziDecomposition(context.Background(), userID, []rune(char))
	if err != nil {
		t.Fatalf("GetHanziDecomposition: %v", err)
	}
	out := ""
	for _, d := range res {
		out += d.Decomposition + " " + d.Definition + ":"
		for _, c := range d.Components {
			out += c.Character
		}
	}
	return out
}

func TestGetHanziDecomposition_EditOfUser(t *testing.T) {
	s := openTestDB(t)
	seedHanziFull(t, s, "明", "bright", "⿰日月", `{"type":"ideographic"}`, "日", `["míng"]`)
	for _, ch := range []string{"日", "月", "目"} {
		seedHanziDef(t, s, ch, "def "+ch)
	}
	saveUserDecomposition(t, s, 2, "明", "⿰目月")
	// 朙 is not in the dataset.
	saveUserDecomposition(t, s, 2, "朙", "⿰日目")

	for _, tc := range []struct {
		userID int64
		char   string
		want   string
	}{
		{2, "明", "⿰目月 bright:目月"},
		{1, "明", "⿰日月 bright:日月"},
		{0, "明", "⿰日月 bright:日月"},
		{2, "朙", "⿰日目 :日目"},
		{1, "朙", ""},
	} {
		if got := userDecomposition(t, s, tc.userID, tc.char); got != tc.want {
			t.Errorf("user %d, %s: got %q, want %q", tc.userID, tc.char, got, tc.want)
		}
	}
	res, err := s.GetHanziDecomposition(context.Background(), 2, []rune("明"))
	if err != nil || len(res) != 1 {
		t.Fatalf("GetHanziDecomposition: %v, %v", res, err)
	}
	if res[0].Radical != "日" || len(res[0].Pinyin) != 1 || res[0].Etymology == nil {
		t.Errorf("the other data of the character must stay: %+v", res[0])
	}
}

func TestSaveUserHanziDecomposition_StoresOnlyDifferences(t *testing.T) {
	s := openTestDB(t)
	seedHanziDecomp(t, s, "明", "⿰日月")
	edits := func() (n int) {
		t.Helper()
		if err := s.db.QueryRow(`SELECT COUNT(*) FROM user_hanzi_decomposition WHERE user_id = 2`).Scan(&n); err != nil {
			t.Fatalf("count edits: %v", err)
		}
		return n
	}
	for _, step := range []struct {
		decomp string
		want   int
	}{
		{"⿰日月", 0}, {"⿰目月", 1}, {"⿰口月", 1}, {"⿰日月", 0},
	} {
		saveUserDecomposition(t, s, 2, "明", step.decomp)
		if got := edits(); got != step.want {
			t.Errorf("after %s: want %d edits, got %d", step.decomp, step.want, got)
		}
		if got, want := userDecomposition(t, s, 2, "明"), step.decomp+" :"; got != want {
			t.Errorf("after %s: got %q", step.decomp, got)
		}
	}
	if got := userDecomposition(t, s, 1, "明"); got != "⿰日月 :" {
		t.Errorf("the dataset changed: %q", got)
	}
}

// import-hanzi replaces the rows of the dataset. The edits must survive that.
// They go away with the account.
func TestUserHanziDecomposition_Lifetime(t *testing.T) {
	s := openTestDB(t)
	userID, err := s.CreateUser(context.Background(), "leaves@example.com", "x", "tok", time.Now().Add(time.Hour))
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	seedHanziDecomp(t, s, "明", "⿰日月")
	saveUserDecomposition(t, s, 2, "明", "⿰口月")
	saveUserDecomposition(t, s, userID, "明", "⿰目月")

	if _, err := s.db.Exec(`INSERT OR REPLACE INTO hanzi_decomposition (character, decomposition) VALUES ('明', '⿰日月')`); err != nil {
		t.Fatalf("replace dataset row: %v", err)
	}
	if got := userDecomposition(t, s, userID, "明"); got != "⿰目月 :" {
		t.Errorf("after an import: got %q, want the edit", got)
	}

	if _, err := s.db.Exec(`DELETE FROM users WHERE id = ?`, userID); err != nil {
		t.Fatalf("delete user: %v", err)
	}
	var users string
	if err := s.db.QueryRow(`SELECT GROUP_CONCAT(user_id) FROM user_hanzi_decomposition`).Scan(&users); err != nil {
		t.Fatalf("read edits: %v", err)
	}
	if users != "2" {
		t.Errorf("edits of users %s, want only user 2", users)
	}
}
