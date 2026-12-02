package handlers

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"vocabulary_trainer/llm"
	"vocabulary_trainer/models"
)

// scriptLLMClient returns its replies in order and records every request.
type scriptLLMClient struct {
	replies []string
	errs    []error
	reqs    []llm.Request
}

func (c *scriptLLMClient) Generate(_ context.Context, req llm.Request) (string, error) {
	i := len(c.reqs)
	c.reqs = append(c.reqs, req)
	var err error
	if i < len(c.errs) {
		err = c.errs[i]
	}
	if i < len(c.replies) {
		return c.replies[i], err
	}
	return "", errors.New("no more replies")
}
func (c *scriptLLMClient) Name() string { return "script" }

// fakeTextVocab knows 我, 吃, 米饭 and 喝; every other character is unknown.
type fakeTextVocab struct{}

func (fakeTextVocab) Segments(text string, names []string) []models.TextSegment {
	known := map[string]int64{"我": 1, "吃": 2, "米饭": 3, "喝": 4}
	var out []models.TextSegment
	runes := []rune(text)
	for i := 0; i < len(runes); {
		if i+2 <= len(runes) && known[string(runes[i:i+2])] != 0 {
			out = append(out, models.TextSegment{Text: string(runes[i : i+2]), WordID: known[string(runes[i:i+2])], Kind: models.TextSegmentWord})
			i += 2
			continue
		}
		r := string(runes[i])
		switch {
		case known[r] != 0:
			out = append(out, models.TextSegment{Text: r, WordID: known[r], Kind: models.TextSegmentWord})
		case strings.Contains("。，！？", r):
			out = append(out, models.TextSegment{Text: r, Kind: models.TextSegmentPunct})
		case len(names) > 0 && strings.HasPrefix(string(runes[i:]), names[0]):
			out = append(out, models.TextSegment{Text: names[0], Kind: models.TextSegmentName})
			i += len([]rune(names[0]))
			continue
		default:
			out = append(out, models.TextSegment{Text: r, Kind: models.TextSegmentUnknown})
		}
		i++
	}
	return out
}

func testTextSpec() textSpec {
	return textSpec{
		Topic: "dinner", Format: models.TextFormatStory, Sentences: 5, Langs: []string{"en"},
		Focus: []string{"米饭"}, Allowed: []string{"我", "吃", "米饭", "喝"},
	}
}

func TestGenerateText_ParsesTitleSentencesAndWords(t *testing.T) {
	client := &scriptLLMClient{replies: []string{"```json\n" + `{"title":{"zh":"晚饭","en":"Dinner","fr":"x"},"names":["小明"],
		"sentences":[{"zh":"我吃米饭。","translations":{"en":"I eat rice.","de":"x"}},
		             {"zh":"小明吃米饭！","speaker":"A","translations":{"en":"Xiaoming eats rice!"}},
		             {"zh":"  ","translations":{"en":"empty"}}]}` + "\n```"}}

	got, err := generateText(context.Background(), client, fakeTextVocab{}, testTextSpec())
	if err != nil {
		t.Fatal(err)
	}
	if got.Title != "晚饭" || got.TitleTranslations["en"] != "Dinner" || got.TitleTranslations["fr"] != "" {
		t.Errorf("title = %q %v", got.Title, got.TitleTranslations)
	}
	if len(got.Sentences) != 2 {
		t.Fatalf("sentences = %+v, want 2 (empty one dropped)", got.Sentences)
	}
	s1, s2 := got.Sentences[0], got.Sentences[1]
	if s1.Zh != "我吃米饭。" || s1.Translations["en"] != "I eat rice." || s1.Translations["de"] != "" || len(s1.Segments) != 4 {
		t.Errorf("sentence 1 = %+v", s1)
	}
	if s2.Speaker != "" || s2.Segments[0].Kind != models.TextSegmentName {
		t.Errorf("story sentence 2 = %+v; want no speaker and the name", s2)
	}
	if !slices.Equal(got.WordIDs, []int64{1, 2, 3}) {
		t.Errorf("word ids = %v, want each used known word once", got.WordIDs)
	}
	if len(client.reqs) != 1 {
		t.Errorf("LLM calls = %d, want 1 (no retry needed)", len(client.reqs))
	}
}

func TestGenerateText_PromptContainsTopicFormatAndWords(t *testing.T) {
	reply := `{"title":{"zh":"饭"},"sentences":[{"zh":"我吃米饭。","translations":{"en":"I eat rice."}}]}`
	client := &scriptLLMClient{replies: []string{reply, reply}}
	spec := testTextSpec()
	if _, err := generateText(context.Background(), client, fakeTextVocab{}, spec); err != nil {
		t.Fatal(err)
	}
	p := client.reqs[0].User
	for _, want := range []string{"dinner", "story", "5 sentences", "<focus_words>米饭</focus_words>", "我 吃 喝"} {
		if !strings.Contains(p, want) {
			t.Errorf("prompt misses %q:\n%s", want, p)
		}
	}

	spec.Topic, spec.Format = "", models.TextFormatDialogue
	if _, err := generateText(context.Background(), client, fakeTextVocab{}, spec); err != nil {
		t.Fatal(err)
	}
	p = client.reqs[1].User
	if !strings.Contains(p, "Choose a topic") || !strings.Contains(p, "dialogue") || !strings.Contains(p, "speaker") {
		t.Errorf("dialogue prompt without topic:\n%s", p)
	}
}

func TestGenerateText_RetryReplacesSentencesWithUnknownWords(t *testing.T) {
	client := &scriptLLMClient{replies: []string{
		`{"title":{"zh":"饭"},"sentences":[
			{"zh":"我吃米饭。","translations":{"en":"I eat rice."}},
			{"zh":"我吃面。","translations":{"en":"I eat noodles."}},
			{"zh":"我喝汤。","translations":{"en":"I drink soup."}}]}`,
		`[{"index":1,"zh":"我吃米饭！","translations":{"en":"I eat rice!"}},
		  {"index":2,"zh":"我喝茶。","translations":{"en":"I drink tea."}}]`,
	}}
	got, err := generateText(context.Background(), client, fakeTextVocab{}, testTextSpec())
	if err != nil {
		t.Fatal(err)
	}
	if len(client.reqs) != 2 {
		t.Fatalf("LLM calls = %d, want 2", len(client.reqs))
	}
	retry := client.reqs[1].User
	if !strings.Contains(retry, "我吃面。") || !strings.Contains(retry, "面") || !strings.Contains(retry, "汤") {
		t.Errorf("retry prompt misses the bad sentences or words:\n%s", retry)
	}
	if got.Sentences[1].Zh != "我吃米饭！" || got.Sentences[1].Translations["en"] != "I eat rice!" {
		t.Errorf("fixed sentence = %+v", got.Sentences[1])
	}
	// The retry of sentence 3 still has an unknown word: the first version stays, marked.
	s3 := got.Sentences[2]
	if s3.Zh != "我喝汤。" || s3.Segments[2].Kind != models.TextSegmentUnknown {
		t.Errorf("kept sentence = %+v", s3)
	}
}

func TestGenerateText_RetryErrorKeepsSentences(t *testing.T) {
	client := &scriptLLMClient{
		replies: []string{`{"title":{"zh":"饭"},"sentences":[{"zh":"我吃面。","translations":{"en":"I eat noodles."}}]}`, ""},
		errs:    []error{nil, errors.New("LLM down")},
	}
	got, err := generateText(context.Background(), client, fakeTextVocab{}, testTextSpec())
	if err != nil || len(got.Sentences) != 1 || got.Sentences[0].Zh != "我吃面。" {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func TestGenerateText_Errors(t *testing.T) {
	for name, client := range map[string]*scriptLLMClient{
		"llm error":    {replies: []string{""}, errs: []error{errors.New("down")}},
		"no json":      {replies: []string{"sorry"}},
		"no sentences": {replies: []string{`{"title":{"zh":"饭"},"sentences":[]}`}},
	} {
		if _, err := generateText(context.Background(), client, fakeTextVocab{}, testTextSpec()); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
}

func TestGenerateText_DialogueKeepsSpeakers(t *testing.T) {
	client := &scriptLLMClient{replies: []string{`{"title":{"zh":"饭"},"sentences":[{"speaker":"小明","zh":"我吃米饭。","translations":{"en":"I eat rice."}}]}`}}
	spec := testTextSpec()
	spec.Format = models.TextFormatDialogue
	got, err := generateText(context.Background(), client, fakeTextVocab{}, spec)
	if err != nil || got.Sentences[0].Speaker != "小明" {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func TestGenerateText_NamePinyinFromTheLLM(t *testing.T) {
	client := &scriptLLMClient{replies: []string{`{"title":{"zh":"晚饭","en":"Dinner"},"names":[{"zh":"小明","pinyin":"Xiǎo Míng"}],
		"sentences":[{"zh":"小明吃米饭。","translations":{"en":"Xiaoming eats rice."}}]}`}}

	got, err := generateText(context.Background(), client, fakeTextVocab{}, testTextSpec())
	if err != nil {
		t.Fatal(err)
	}
	seg := got.Sentences[0].Segments[0]
	if seg.Kind != models.TextSegmentName || seg.Pinyin != "Xiǎo Míng" {
		t.Errorf("name segment = %+v, want 小明 with the LLM pinyin", seg)
	}
	if !strings.Contains(client.reqs[0].User, `"names":[{"zh":"…","pinyin":"…"}]`) {
		t.Errorf("prompt does not ask for name pinyin:\n%s", client.reqs[0].User)
	}
}
