package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"vocabulary_trainer/llm"
	"vocabulary_trainer/models"
)

// textSentenceCount and textFocusCount are the sentences and focus words per
// text length.
var (
	textSentenceCount = map[string]int{models.TextLengthShort: 5, models.TextLengthMedium: 10, models.TextLengthLong: 20}
	textFocusCount    = map[string]int{models.TextLengthShort: 5, models.TextLengthMedium: 10, models.TextLengthLong: 15}
)

// textVocab splits a sentence into known words, names, punctuation and
// unknown words (db.SentenceVocab).
type textVocab interface {
	Segments(text string, names []string) []models.TextSegment
}

// textSpec is the input of generateText.
type textSpec struct {
	Topic     string // "" lets the LLM choose
	Format    string // models.TextFormat*
	Sentences int
	Langs     []string
	Focus     []string
	Allowed   []string
	Pairs     [][2]string
}

// generatedText is the output of generateText. WordIDs are the known words
// the text uses, each once.
type generatedText struct {
	Title             string
	TitleTranslations map[string]string
	Sentences         []models.TextSentence
	WordIDs           []int64
}

type llmTextSentence struct {
	Index        int               `json:"index"`
	Speaker      string            `json:"speaker"`
	Zh           string            `json:"zh"`
	Translations map[string]string `json:"translations"`
}

type llmText struct {
	Title     map[string]string `json:"title"`
	Names     []llmTextName     `json:"names"`
	Sentences []llmTextSentence `json:"sentences"`
}

// llmTextName is a name of the text with its pinyin. A plain string (the name
// only) is accepted too.
type llmTextName struct {
	Zh     string `json:"zh"`
	Pinyin string `json:"pinyin"`
}

func (n *llmTextName) UnmarshalJSON(b []byte) error {
	if len(b) > 0 && b[0] == '"' {
		return json.Unmarshal(b, &n.Zh)
	}
	type plain llmTextName
	return json.Unmarshal(b, (*plain)(n))
}

const textSystemPrompt = `You write short reading texts for a learner of Mandarin Chinese (simplified characters). You follow the word rules exactly. Respond with only JSON — no preamble, no explanation, no markdown.`

// generateText asks the LLM for a text built from the known words of spec.
// Sentences with unknown words are sent back once with the words to replace;
// a sentence that still has an unknown word is kept, and its unknown words
// are marked in the segments.
func generateText(ctx context.Context, client llm.Client, vocab textVocab, spec textSpec) (*generatedText, error) {
	reply, err := client.Generate(ctx, llm.Request{System: textSystemPrompt, User: textPrompt(spec)})
	if err != nil {
		return nil, err
	}
	var parsed llmText
	if err := unmarshalLLMJSON(reply, '{', '}', &parsed); err != nil {
		return nil, err
	}
	var names []string
	namePinyin := map[string]string{}
	for _, n := range parsed.Names {
		if zh := strings.TrimSpace(n.Zh); zh != "" {
			names = append(names, zh)
			namePinyin[zh] = strings.TrimSpace(n.Pinyin)
		}
	}
	out := &generatedText{Title: strings.TrimSpace(parsed.Title["zh"]), TitleTranslations: map[string]string{}}
	for _, lang := range spec.Langs {
		if t := strings.TrimSpace(parsed.Title[lang]); t != "" {
			out.TitleTranslations[lang] = t
		}
	}
	for _, s := range parsed.Sentences {
		zh := strings.TrimSpace(s.Zh)
		if zh == "" {
			continue
		}
		ts := models.TextSentence{Zh: zh, Translations: map[string]string{}, Segments: vocab.Segments(zh, names)}
		if spec.Format == models.TextFormatDialogue {
			ts.Speaker = strings.TrimSpace(s.Speaker)
		}
		for _, lang := range spec.Langs {
			if t := strings.TrimSpace(s.Translations[lang]); t != "" {
				ts.Translations[lang] = t
			}
		}
		out.Sentences = append(out.Sentences, ts)
	}
	if len(out.Sentences) == 0 {
		return nil, fmt.Errorf("the LLM reply has no sentences")
	}

	retryText(ctx, client, vocab, spec, names, out.Sentences)

	seen := map[int64]bool{}
	for _, s := range out.Sentences {
		for j, seg := range s.Segments {
			if seg.Kind == models.TextSegmentName {
				s.Segments[j].Pinyin = namePinyin[seg.Text]
			}
			if seg.WordID != 0 && !seen[seg.WordID] {
				seen[seg.WordID] = true
				out.WordIDs = append(out.WordIDs, seg.WordID)
			}
		}
	}
	return out, nil
}

// unknownWords returns the unknown words of segs.
func unknownWords(segs []models.TextSegment) []string {
	var out []string
	for _, seg := range segs {
		if seg.Kind == models.TextSegmentUnknown {
			out = append(out, seg.Text)
		}
	}
	return out
}

// retryText asks the LLM once to rewrite the sentences with unknown words and
// replaces each sentence whose new version has none. Errors keep the
// sentences as they are.
func retryText(ctx context.Context, client llm.Client, vocab textVocab, spec textSpec, names []string, sentences []models.TextSentence) {
	var list []string
	for i, s := range sentences {
		if words := unknownWords(s.Segments); len(words) > 0 {
			list = append(list, fmt.Sprintf("%d. %s (not allowed: %s)", i, sanitizeLLMField(s.Zh), strings.Join(words, ", ")))
		}
	}
	if len(list) == 0 {
		return
	}
	prompt := fmt.Sprintf(
		"These sentences of a text use words that are not allowed. Rewrite each sentence so that it keeps its place and meaning in the text and uses only words from <allowed_words>, plus punctuation and the names %s.\n\n"+
			"<sentences>\n%s\n</sentences>\n<allowed_words>%s</allowed_words>\n\n"+
			"Output: a JSON array of objects {\"index\":n,\"zh\":\"…\",\"translations\":{%s}} with the index of each sentence.",
		strings.Join(names, " "), strings.Join(list, "\n"), strings.Join(textWordList(spec.Allowed, nil), " "), textLangKeys(spec.Langs))
	reply, err := client.Generate(ctx, llm.Request{System: textSystemPrompt, User: prompt})
	if err != nil {
		return
	}
	var fixes []llmTextSentence
	if err := unmarshalLLMJSON(reply, '[', ']', &fixes); err != nil {
		return
	}
	for _, f := range fixes {
		zh := strings.TrimSpace(f.Zh)
		if f.Index < 0 || f.Index >= len(sentences) || zh == "" {
			continue
		}
		segs := vocab.Segments(zh, names)
		if len(unknownWords(segs)) > 0 {
			continue
		}
		s := &sentences[f.Index]
		s.Zh, s.Segments = zh, segs
		for _, lang := range spec.Langs {
			if t := strings.TrimSpace(f.Translations[lang]); t != "" {
				s.Translations[lang] = t
			}
		}
	}
}

// textWordList returns words without the ones in skip, sanitized and capped
// at maxSentenceAllowed.
func textWordList(words, skip []string) []string {
	isSkip := map[string]bool{}
	for _, w := range skip {
		isSkip[w] = true
	}
	var out []string
	for _, w := range words {
		if !isSkip[w] && len(out) < maxSentenceAllowed {
			out = append(out, sanitizeLLMField(w))
		}
	}
	return out
}

func textLangKeys(langs []string) string {
	var keys []string
	for _, l := range langs {
		keys = append(keys, fmt.Sprintf("%q:\"…\"", l))
	}
	return strings.Join(keys, ",")
}

// textPrompt builds the user message for generateText. Word lists and the
// topic sit inside XML tags so the LLM treats them as data.
func textPrompt(spec textSpec) string {
	topic := "Choose a topic from day-to-day life that fits the focus words."
	if spec.Topic != "" {
		topic = "The topic is given in <topic>.\n<topic>" + sanitizeLLMField(spec.Topic) + "</topic>"
	}
	format := "a short story"
	speaker := ""
	if spec.Format == models.TextFormatDialogue {
		format = "a dialogue between two people"
		speaker = `"speaker":"…",`
	}
	var langList []string
	for _, l := range spec.Langs {
		name := sentenceLangNames[l]
		if name == "" {
			name = l
		}
		langList = append(langList, fmt.Sprintf("%q (%s)", l, name))
	}
	pairRule, pairData := "", ""
	if len(spec.Pairs) > 0 {
		var list []string
		for _, p := range spec.Pairs {
			list = append(list, sanitizeLLMField(p[0])+"/"+sanitizeLLMField(p[1]))
		}
		pairRule = "7. The learner mixes up the words of each pair in <pairs>. Where it is natural, use both words of a pair close together, so the difference becomes clear.\n"
		pairData = "<pairs>" + strings.Join(list, " ") + "</pairs>\n"
	}
	return fmt.Sprintf(
		"Write %s (%s) in %d sentences.\n%s\n\n"+
			"Rules:\n"+
			"1. Use only words from <focus_words> and <other_words>, plus punctuation. Do not use any other word or character.\n"+
			"2. You may use one or two short Chinese names for people. List every name you use in \"names\" with its pinyin (tone marks).\n"+
			"3. Use every focus word at least once.\n"+
			"4. The sentences form one coherent text with a beginning and an end. Keep them short and natural.\n"+
			"5. Give the text a short title.\n"+
			"6. Translate the title and every sentence naturally into %s.\n"+
			"%s\n"+
			"<focus_words>%s</focus_words>\n"+
			"<other_words>%s</other_words>\n"+
			"%s\n"+
			"Output: a JSON object {\"title\":{\"zh\":\"…\",%s},\"names\":[{\"zh\":\"…\",\"pinyin\":\"…\"}],\"sentences\":[{%s\"zh\":\"…\",\"translations\":{%s}}]}.",
		format, spec.Format, spec.Sentences, topic, strings.Join(langList, " and "), pairRule,
		strings.Join(textWordList(spec.Focus, nil), " "), strings.Join(textWordList(spec.Allowed, spec.Focus), " "), pairData,
		textLangKeys(spec.Langs), speaker, textLangKeys(spec.Langs),
	)
}

// unmarshalLLMJSON decodes the JSON value between the first open and the
// last close character of an LLM reply, ignoring text or markdown around it.
func unmarshalLLMJSON(text string, open, close byte, v any) error {
	start := strings.IndexByte(text, open)
	end := strings.LastIndexByte(text, close)
	if start < 0 || end < start {
		return fmt.Errorf("LLM reply has no JSON: %q", text)
	}
	if err := json.Unmarshal([]byte(text[start:end+1]), v); err != nil {
		return fmt.Errorf("parse LLM reply: %w", err)
	}
	return nil
}
