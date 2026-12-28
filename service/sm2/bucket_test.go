package sm2

import (
	"reflect"
	"testing"

	"vocabulary_trainer/models"
)

func TestAnswerBuckets(t *testing.T) {
	yes, no := true, false
	cases := []struct {
		name        string
		mode        string
		pinyinSeen  *bool
		audioPlayed *bool
		want        []string
	}{
		{"transl_to_zh ignores flags", models.ModeTranslToZh, &yes, &yes, []string{BucketToZh}},
		{"zh_to_transl without audio", models.ModeZhToTransl, &no, &no, []string{BucketZhOnly}},
		{"zh_to_transl with audio", models.ModeZhToTransl, &no, &yes, []string{BucketVoice}},
		{"zh_to_transl ignores pinyin", models.ModeZhToTransl, &yes, &no, []string{BucketZhOnly}},
		{"pinyin mode, blurred and not tapped", models.ModeZhPinyinToTransl, &no, &no, []string{BucketZhOnly}},
		{"pinyin mode, pinyin seen", models.ModeZhPinyinToTransl, &yes, &no, []string{BucketPinyin}},
		{"pinyin mode, pinyin seen and audio played", models.ModeZhPinyinToTransl, &yes, &yes, []string{BucketPinyin, BucketVoice}},
		{"voice_to_transl", models.ModeVoiceToTransl, &yes, &yes, []string{BucketVoiceOnly}},
		{"zh_to_transl, old client without flags", models.ModeZhToTransl, nil, nil, []string{BucketVoice}},
		{"pinyin mode, old client without flags", models.ModeZhPinyinToTransl, nil, nil, []string{BucketPinyin, BucketVoice}},
		{"no_sound, old client without flags", models.ModeZhToTranslNoSound, nil, nil, []string{BucketZhOnly}},
		{"unknown mode is not recorded", "new_word", &yes, &yes, nil},
		{"no_sound ignores impossible flags", models.ModeZhToTranslNoSound, &yes, &yes, []string{BucketZhOnly}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := AnswerBuckets(c.mode, c.pinyinSeen, c.audioPlayed)
			if !reflect.DeepEqual(got, c.want) {
				t.Errorf("AnswerBuckets(%q, %v, %v) = %v, want %v",
					c.mode, deref(c.pinyinSeen), deref(c.audioPlayed), got, c.want)
			}
		})
	}
}

func deref(b *bool) any {
	if b == nil {
		return nil
	}
	return *b
}

func TestHelpBuckets(t *testing.T) {
	yes, no := true, false
	cases := []struct {
		name        string
		mode        string
		pinyinSeen  *bool
		playPressed *bool
		hasPinyin   bool
		blurPinyin  bool
		want        []string
	}{
		{"blurred pinyin tapped", models.ModeZhPinyinToTransl, &yes, nil, true, true,
			[]string{BucketPinyinRevealOffered, BucketPinyinRevealed}},
		{"blurred pinyin not tapped", models.ModeZhPinyinToTransl, &no, nil, true, true,
			[]string{BucketPinyinRevealOffered}},
		{"pinyin not blurred: no reveal offered", models.ModeZhPinyinToTransl, &yes, nil, true, false, nil},
		{"word without pinyin: no reveal offered", models.ModeZhPinyinToTransl, &no, nil, false, true, nil},
		{"old client without pinyin flag", models.ModeZhPinyinToTransl, nil, nil, true, true, nil},
		{"zh_to_transl, play pressed", models.ModeZhToTransl, nil, &yes, true, true,
			[]string{BucketPlayOffered, BucketPlayPressed}},
		{"zh_to_transl, play not pressed", models.ModeZhToTransl, nil, &no, true, false,
			[]string{BucketPlayOffered}},
		{"pinyin mode, revealed and play pressed", models.ModeZhPinyinToTransl, &yes, &yes, true, true,
			[]string{BucketPinyinRevealOffered, BucketPinyinRevealed, BucketPlayOffered, BucketPlayPressed}},
		{"voice_to_transl: sound is the question", models.ModeVoiceToTransl, nil, &yes, true, false, nil},
		{"no_sound: no play button", models.ModeZhToTranslNoSound, nil, &yes, true, false, nil},
		{"transl_to_zh: no help", models.ModeTranslToZh, &yes, &yes, true, true, nil},
		{"old client without play flag", models.ModeZhToTransl, nil, nil, true, false, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := HelpBuckets(c.mode, c.pinyinSeen, c.playPressed, c.hasPinyin, c.blurPinyin)
			if !reflect.DeepEqual(got, c.want) {
				t.Errorf("HelpBuckets(%q, %v, %v, hasPinyin=%v, blur=%v) = %v, want %v",
					c.mode, deref(c.pinyinSeen), deref(c.playPressed), c.hasPinyin, c.blurPinyin, got, c.want)
			}
		})
	}
}

// TestAnswerBuckets_VoiceToZhNotRecorded covers issue #571: voice_to_zh has
// no answer bucket, and the play button is the question, not a help.
func TestAnswerBuckets_VoiceToZhNotRecorded(t *testing.T) {
	yes := true
	if got := AnswerBuckets(models.ModeVoiceToZh, &yes, &yes); got != nil {
		t.Errorf("AnswerBuckets(voice_to_zh) = %v, want nil", got)
	}
	if got := HelpBuckets(models.ModeVoiceToZh, &yes, &yes, true, true); got != nil {
		t.Errorf("HelpBuckets(voice_to_zh) = %v, want nil", got)
	}
}
