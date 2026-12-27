package models

import "time"

// Mode constants for quiz card types
const (
	ModeTranslToZh        = "transl_to_zh"
	ModeZhToTransl        = "zh_to_transl"
	ModeZhPinyinToTransl  = "zh_pinyin_to_transl"
	ModeProgressive       = "progressive"
	ModeNewWord           = "new_word"
	ModeMaskPinyin        = "mask_pinyin" // transl_to_zh with pinyin hint forced on
	ModeCycle             = "cycle"
	ModeZhToTranslNoSound = "zh_to_transl_no_sound" // zh_to_transl with no play button / no auto-play
	ModeVoiceToTransl     = "voice_to_transl"       // audio-only prompt; user types translation
	ModeVoiceToZh         = "voice_to_zh"           // audio-only prompt; user types the hanzi
)

// IsAnswerMode reports whether the server accepts a word answer in this mode.
// A mask_pinyin card is sent to the client as transl_to_zh, so it is not one.
func IsAnswerMode(mode string) bool {
	switch mode {
	case ModeTranslToZh, ModeZhToTransl, ModeZhPinyinToTransl, ModeZhToTranslNoSound, ModeVoiceToTransl, ModeVoiceToZh:
		return true
	}
	return false
}

// IsZhAnswerMode reports whether the user types the hanzi in this answer mode.
// Mirrors isZhAnswerMode in frontend/train-answer.js.
func IsZhAnswerMode(mode string) bool {
	return mode == ModeTranslToZh || mode == ModeVoiceToZh
}

// UserSettings holds per-user configuration stored in user_settings.
type UserSettings struct {
	PrimaryLang                 string `json:"primary_lang"`
	SecondaryLang               string `json:"secondary_lang"`
	ProgNew                     string `json:"prog_new"`             // totalAttempts<3
	ProgTierStruggling          string `json:"prog_tier_struggling"` // totalAttempts>=3, accuracy<50%
	ProgTierLearning            string `json:"prog_tier_learning"`   // accuracy<70% or totalAttempts<10
	ProgTierPracticing          string `json:"prog_tier_practicing"` // accuracy<85%
	ProgTierMastered            string `json:"prog_tier_mastered"`   // accuracy>=85%
	NewWordMode0                string `json:"new_word_mode_0"`      // TotalCorrect==0
	NewWordMode1                string `json:"new_word_mode_1"`      // TotalCorrect==1
	NewWordMode2                string `json:"new_word_mode_2"`      // TotalCorrect>=2
	CycleSequence               string `json:"cycle_sequence"`
	CycleAdvanceOnSuccessOnly   bool   `json:"cycle_advance_on_success_only"`
	CycleAdvanceOnKnownOnly     bool   `json:"cycle_advance_on_known_only"`
	NewWordRequireZh            bool   `json:"new_word_require_zh"`
	NewWordRequireTrans         bool   `json:"new_word_require_trans"`
	MaxNewWordsPerDay           int    `json:"max_new_words_per_day"`
	NewWordCooldownMinutes      int    `json:"new_word_cooldown_minutes"`
	SkipNewWordsVisible         bool   `json:"skip_new_words_visible"`
	ExtendSessionWithExtraWords bool   `json:"extend_session_with_extra_words"`
	BaselineDueTodayEnabled     bool   `json:"baseline_due_today_enabled"`
	BaselineDueTodayValue       int    `json:"baseline_due_today_value"`
	BaselineStrugglingEnabled   bool   `json:"baseline_struggling_enabled"`
	BaselineStrugglingValue     int    `json:"baseline_struggling_value"`
	BaselineLearningEnabled     bool   `json:"baseline_learning_enabled"`
	BaselineLearningValue       int    `json:"baseline_learning_value"`
	BaselineNewBucketEnabled    bool   `json:"baseline_new_bucket_enabled"`
	BaselineNewBucketValue      int    `json:"baseline_new_bucket_value"`
	BaselineAccuracyEnabled     bool   `json:"baseline_accuracy_enabled"`
	BaselineAccuracyValue       int    `json:"baseline_accuracy_value"`
	LeechThreshold              int    `json:"leech_threshold"`
	BaselineLapsedEnabled       bool   `json:"baseline_lapsed_enabled"`
	BaselineLapsedValue         int    `json:"baseline_lapsed_value"`
	DeeplKeySet                 bool   `json:"deepl_key_set"`
	DeeplKeyMasked              string `json:"deepl_key_masked,omitempty"`
	LLMProvider                 string `json:"llm_provider"`
	LLMLocalURL                 string `json:"llm_local_url"`
	// LLMLocalAllowed is true when the server lets users select the "local"
	// LLM provider (LLM_USER_LOCAL_ENABLED). Not stored; set per response.
	LLMLocalAllowed                  bool     `json:"llm_local_allowed"`
	LLMKeySet                        bool     `json:"llm_key_set"`
	LLMKeyMasked                     string   `json:"llm_key_masked,omitempty"`
	AcceptCorrectMode                string   `json:"accept_correct_mode"`
	GamificationEnabled              bool     `json:"gamification_enabled"`
	GamificationFrequency            int      `json:"gamification_frequency"`
	GameModeMismatch                 bool     `json:"game_mode_mismatch"`
	GameModeNewest                   bool     `json:"game_mode_newest"`
	GameModeHardest                  bool     `json:"game_mode_hardest"`
	GameModeLastMistakes             bool     `json:"game_mode_last_mistakes"`
	GamificationHidePinyinFromBucket string   `json:"gamification_hide_pinyin_from_bucket"`
	MatchGamePinyinReveal            string   `json:"match_game_pinyin_reveal"`
	MatchGameSM2Update               string   `json:"match_game_sm2_update"`
	MatchGameShowSummary             bool     `json:"match_game_show_summary"`
	TrainMode                        string   `json:"train_mode"`
	TrainBucket                      string   `json:"train_bucket"`
	TrainLangs                       []string `json:"train_langs"`
	TrainMnemonics                   bool     `json:"train_mnemonics"`
	TrainComponents                  bool     `json:"train_components"`
	TrainTags                        []string `json:"train_tags"`
	BlurPinyin                       bool     `json:"blur_pinyin"`
	NoAutoVoiceOnBlur                bool     `json:"no_auto_voice_on_blur"`
	CelebrateBucketChange            bool     `json:"celebrate_bucket_change"`
	SkipRevealAnswer                 bool     `json:"skip_reveal_answer"`
	VoiceUnavailable                 bool     `json:"voice_unavailable"`
	RandomModeRangeTranslToZh        string   `json:"random_mode_range_transl_to_zh"`
	RandomModeRangeZhToTransl        string   `json:"random_mode_range_zh_to_transl"`
	RandomModeRangeZhPinyinToTransl  string   `json:"random_mode_range_zh_pinyin_to_transl"`
	RandomModeRangeZhToTranslNoSound string   `json:"random_mode_range_zh_to_transl_no_sound"`
	RandomModeRangeVoiceToTransl     string   `json:"random_mode_range_voice_to_transl"`
	RandomModeRangeVoiceToZh         string   `json:"random_mode_range_voice_to_zh"`
	WrongAnswerRetryMode             string   `json:"wrong_answer_retry_mode"` // "off", "matched" (retype only the field(s) the current card direction tested), or "both"
	ComponentCoverageThreshold       float64  `json:"component_coverage_threshold"`
	SentenceBlankEnabled             bool     `json:"sentence_blank_enabled"`
	SentenceBlankRatio               int      `json:"sentence_blank_ratio"`
	SentenceHighlightEnabled         bool     `json:"sentence_highlight_enabled"`
	ShowTraditional                  bool     `json:"show_traditional"`
	// TraditionalAvailable is true when the dictionaries have traditional
	// forms (import-cedict after the upgrade). Not stored; set per response.
	TraditionalAvailable      bool   `json:"traditional_available"`
	AutoSubwords              bool   `json:"auto_subwords"`
	TranslationRankingEnabled bool   `json:"translation_ranking_enabled"`
	AutoplayAlways            bool   `json:"autoplay_always"`
	AutofocusDesktop          bool   `json:"autofocus_desktop"`
	AutofocusMobile           bool   `json:"autofocus_mobile"`
	MaxTranslationsShown      int    `json:"max_translations_shown"`
	TranslationHideUnranked   bool   `json:"translation_hide_unranked"`
	TranslationUserOrder      string `json:"translation_user_order"` // "first" (default) or "last"
	UILang                    string `json:"ui_lang"`                // "en", "de", "zh" or "" (not chosen yet)
}

// ProgressiveModeConfig holds per-tier mode overrides for SelectProgressiveMode.
// A zero-value string in any field uses the built-in default for that tier.
// Defined here (not in sm2) so UserSettings can project to it without an import
// cycle; sm2 aliases this type.
type ProgressiveModeConfig struct {
	New        string // totalAttempts<3; default: ModeTranslToZh
	Struggling string // totalAttempts>=3 and accuracy<50%; default: ModeTranslToZh
	Learning   string // accuracy<70% or totalAttempts<10; default: ModeZhPinyinToTransl
	Practicing string // accuracy<85%; default: ModeZhToTransl
	Mastered   string // accuracy>=85%; default: random via SelectMode()
}

// NewWordModeConfig holds per-step mode choices for LearningNewWord words.
type NewWordModeConfig struct {
	Step0 string // TotalCorrect==0; default: ModeTranslToZh
	Step1 string // TotalCorrect==1; default: ModeTranslToZh
	Step2 string // TotalCorrect>=2; default: ModeZhToTransl
}

// RandomModeConfig holds, for each of the 6 candidate quiz modes that
// SelectMode/SelectCycleMode pick from, the inclusive learning-bucket range
// ("new", "0-49", "50-69", "70-84", "85-100") in which that mode is eligible.
// A zero-value string in any field uses the built-in default range for that
// mode (see sm2.DefaultRandomModeConfig); "off" disables the mode in every
// bucket; "<from>,<to>" is an explicit inclusive bucket range.
type RandomModeConfig struct {
	TranslToZh        string
	ZhToTransl        string
	ZhPinyinToTransl  string
	ZhToTranslNoSound string
	VoiceToTransl     string
	VoiceToZh         string
}

// QuizConfig projects the user's progressive-mode settings into a
// ProgressiveModeConfig. Empty fields fall back to per-tier defaults downstream.
func (s UserSettings) QuizConfig() ProgressiveModeConfig {
	return ProgressiveModeConfig{
		New:        s.ProgNew,
		Struggling: s.ProgTierStruggling,
		Learning:   s.ProgTierLearning,
		Practicing: s.ProgTierPracticing,
		Mastered:   s.ProgTierMastered,
	}
}

// NewWordConfig projects the user's new-word step settings into a
// NewWordModeConfig.
func (s UserSettings) NewWordConfig() NewWordModeConfig {
	return NewWordModeConfig{
		Step0: s.NewWordMode0,
		Step1: s.NewWordMode1,
		Step2: s.NewWordMode2,
	}
}

// RandomModeConfig projects the user's per-mode bucket-range settings into a
// RandomModeConfig. Empty fields fall back to per-mode defaults downstream.
func (s UserSettings) RandomModeConfig() RandomModeConfig {
	return RandomModeConfig{
		TranslToZh:        s.RandomModeRangeTranslToZh,
		ZhToTransl:        s.RandomModeRangeZhToTransl,
		ZhPinyinToTransl:  s.RandomModeRangeZhPinyinToTransl,
		ZhToTranslNoSound: s.RandomModeRangeZhToTranslNoSound,
		VoiceToTransl:     s.RandomModeRangeVoiceToTransl,
		VoiceToZh:         s.RandomModeRangeVoiceToZh,
	}
}

// DB-layer structs

type User struct {
	ID            int64  `json:"id"`
	Email         string `json:"email"`
	PasswordHash  string `json:"-"`
	EmailVerified bool   `json:"email_verified"`
	Role          string `json:"role"`
}

type Word struct {
	ID        int64
	Text      string
	Language  string // "en" or "zh"
	Pinyin    *string
	CreatedAt time.Time
}

// TranslationCandidate is one translation linked to a zh word, along with
// the importance data used to rank/hide it during training (see
// db.computeTranslationRank and the translations.source/rank columns).
type TranslationCandidate struct {
	Text   string
	Source string // "user" or "cedict"
	Rank   *int64 // nil when unranked (no frequency-list match)
}

type SM2Progress struct {
	WordID          int64
	Repetitions     int
	Easiness        float64
	IntervalDays    int
	DueDate         time.Time
	TotalCorrect    int
	TotalAttempts   int
	StreakBonus     int
	LearningNewWord bool
	// KnownCorrectCount counts answers that were correct on the first try of
	// their encounter (no wrong attempt preceded them before the correct one).
	// Used as the cycle-position counter when CycleAdvanceOnKnownOnly is set.
	KnownCorrectCount int
	// Lapses counts failed reviews: a wrong first answer of the day on a due
	// word that has left the New bucket. ConsecutiveLapses counts those in a
	// row and drives the leech warning.
	Lapses            int
	ConsecutiveLapses int
	// LastAttemptAt is read-only here (written by RecordAnswer).
	LastAttemptAt time.Time
}

// API request/response structs

type QuizCard struct {
	WordID       int64               `json:"word_id"`
	Mode         string              `json:"mode"`
	Prompt       string              `json:"prompt"`
	Pinyin       *string             `json:"pinyin"`
	Translations map[string][]string `json:"translations,omitempty"`
	// TranslationsExtra holds translations that exceeded the user's
	// max-translations-shown cap (translation-ranking settings). The frontend
	// renders these collapsed, expandable on demand, instead of dropping them.
	TranslationsExtra map[string][]string `json:"translations_extra,omitempty"`
	DueDate           time.Time           `json:"due_date"`
	IntervalDays      int                 `json:"interval_days"`
	LearningNewWord   bool                `json:"learning_new_word"`
	// SessionExtension is true when this card was not actually due today but was
	// pulled in from a future due date solely to avoid immediately repeating a
	// just-answered word (see GetNextCard's exclude-widening fallback). The
	// frontend uses this to keep the displayed due-today count accurate.
	SessionExtension bool `json:"session_extension,omitempty"`
	// ZhText is the Chinese word text, populated for transl_to_zh mode so the
	// frontend can offer an audio play button even when the prompt is a translation.
	ZhText string `json:"zh_text,omitempty"`
	// Traditional is the traditional form of a Chinese prompt when the user
	// turned on show_traditional and it differs from the prompt.
	Traditional string `json:"traditional,omitempty"`
	// HMM mnemonic card fields (card_type="hmm"); zero-value for word cards.
	CardType   string `json:"card_type,omitempty"`
	EntityType string `json:"entity_type,omitempty"`
	EntityKey  string `json:"entity_key,omitempty"`
	Category   string `json:"category,omitempty"`
	Hint       string `json:"hint,omitempty"`
	// Component card fields (card_type="component"); zero-value for other cards.
	IsNew       bool              `json:"is_new,omitempty"`
	Definitions map[string]string `json:"definitions,omitempty"`
	IsAlsoWord  bool              `json:"is_also_word,omitempty"`
	// Sentence-blank card fields (card_type="sentence"); zero-value for other
	// cards. WordID/Mode/DueDate/IntervalDays above are reused for the blanked
	// word itself — Mode carries the resolved direction (transl_to_zh means the
	// zh sentence is blanked; other modes mean the translation is blanked).
	// SentenceContext is the fully-shown side (translation text for a zh blank,
	// full zh sentence for a translation blank); SentenceBlank is the side with
	// the target word/substring replaced by "___".
	SentenceContext string `json:"sentence_context,omitempty"`
	SentenceBlank   string `json:"sentence_blank,omitempty"`
	// SentenceContextHighlight is the part of SentenceContext that matches
	// the blank (the zh word, or its translation), shown in bold; empty when
	// no match is found or the user turned the highlight off (issue #640).
	SentenceContextHighlight string `json:"sentence_context_highlight,omitempty"`
	// AnswerLang is the language of the blanked side ("zh", or the language
	// of the translation with the blank) for the input placeholder (#621).
	AnswerLang string `json:"answer_lang,omitempty"`
	// SentenceID, SentenceText, SentencePinyin and SentenceTranslation
	// describe the full sentence (zh word ID, zh text, stored pinyin, joined
	// translations) for the result screen, whichever side was blanked
	// (issues #557, #615).
	SentenceID          int64  `json:"sentence_id,omitempty"`
	SentenceText        string `json:"sentence_text,omitempty"`
	SentencePinyin      string `json:"sentence_pinyin,omitempty"`
	SentenceTranslation string `json:"sentence_translation,omitempty"`
	// IsAlsoComponent is set on word cards whose zh text is also tracked as a
	// hanzi component — the reciprocal of IsAlsoWord.
	IsAlsoComponent bool `json:"is_also_component,omitempty"`
	// ComponentDefinitions (lang → definition) are set on a new_word card with
	// IsAlsoComponent: typing one of these meanings counts too (issue #734).
	ComponentDefinitions map[string]string `json:"component_definitions,omitempty"`
	// Tier is the word's current proficiency tier label ("New", "Struggling",
	// …) for the tier chip on the question card; empty for never-attempted
	// words and non-word cards.
	Tier string `json:"tier,omitempty"`
}

type AnswerRequest struct {
	WordID int64    `json:"word_id"`
	Mode   string   `json:"mode"`
	Answer string   `json:"answer"`
	Langs  []string `json:"langs,omitempty"`
	// Drill is true for answers in the difficult-words drill; they never
	// count as reviews (no lapse tracking).
	Drill bool `json:"drill,omitempty"`
	// PinyinSeen and AudioPlayed report the help the user had before
	// answering; they pick the answer buckets (see sm2.AnswerBuckets).
	// PlayPressed is true when the user pressed play themselves (not
	// autoplay); it picks the help buckets (see sm2.HelpBuckets).
	PinyinSeen  *bool `json:"pinyin_seen,omitempty"`
	AudioPlayed *bool `json:"audio_played,omitempty"`
	PlayPressed *bool `json:"play_pressed,omitempty"`
}

type AcceptCorrectRequest struct {
	WordID int64    `json:"word_id"`
	Mode   string   `json:"mode"`
	Langs  []string `json:"langs,omitempty"`
	// Drill, PinyinSeen, AudioPlayed and PlayPressed repeat the values of
	// the wrong answer, so the error is removed from the same buckets.
	Drill       bool  `json:"drill,omitempty"`
	PinyinSeen  *bool `json:"pinyin_seen,omitempty"`
	AudioPlayed *bool `json:"audio_played,omitempty"`
	PlayPressed *bool `json:"play_pressed,omitempty"`
}

type ComponentAcceptCorrectRequest struct {
	Character string `json:"character"`
}

type AnswerResponse struct {
	Correct        bool                `json:"correct"`
	YourAnswer     string              `json:"your_answer"`
	CorrectAnswers []string            `json:"correct_answers"`
	ZhText         string              `json:"zh_text"`
	Pinyin         *string             `json:"pinyin"`
	Traditional    string              `json:"traditional,omitempty"` // see QuizCard.Traditional
	Translations   map[string][]string `json:"translations"`
	// TranslationsExtra mirrors QuizCard.TranslationsExtra: translations
	// beyond the user's max-translations-shown cap, for the frontend to
	// render collapsed on the result screen.
	TranslationsExtra map[string][]string `json:"translations_extra,omitempty"`
	NextDue           time.Time           `json:"next_due"`
	IntervalDays      int                 `json:"interval_days"`
	TotalCorrect      int                 `json:"total_correct"`
	TotalAttempts     int                 `json:"total_attempts"`
	StreakBonus       int                 `json:"streak_bonus"`
	Repetitions       int                 `json:"repetitions"`
	GraduateReps      int                 `json:"graduate_reps,omitempty"`
	LearningNewWord   bool                `json:"learning_new_word"`
	Graduated         bool                `json:"graduated,omitempty"`
	ConfusedWith      *ConfusionDetail    `json:"confused_with,omitempty"`
	SessionStreak     int                 `json:"session_streak,omitempty"`
	Tier              string              `json:"tier,omitempty"`
	PrevTier          string              `json:"prev_tier,omitempty"`
	SceneText         string              `json:"scene_text,omitempty"`
	Ambiguous         bool                `json:"ambiguous,omitempty"`
	// AmbiguousMeaning is the translation the word shares with the typed
	// word, set with Ambiguous. Sentence cards have no prompt, so the result
	// screen shows this meaning instead (issue #617).
	AmbiguousMeaning string `json:"ambiguous_meaning,omitempty"`
	// Homophone is set on a wrong voice_to_zh answer with the same pinyin
	// and tones as the word (issue #571).
	Homophone        bool    `json:"homophone,omitempty"`
	UserAnswerPinyin *string `json:"user_answer_pinyin,omitempty"`
	// LeechLapses is set when this answer was a lapse that reached the
	// user's leech threshold (or a multiple of it): the number of lapses in a row.
	LeechLapses int `json:"leech_lapses,omitempty"`
	// NeedsReview tells the result screen that the word is flagged for review.
	NeedsReview bool `json:"needs_review,omitempty"`
	// ComponentDefinitions (lang → definition) are set when the word is also
	// a component and its definition adds a meaning (issue #651).
	ComponentDefinitions map[string]string `json:"component_definitions,omitempty"`
}

// TranslationSources, when present, parallels Translations[lang] index-for-index:
// "cedict" for a translation that came verbatim from a dictionary lookup
// (and so gets ranked/hidden per translation-ranking settings), "user" (or
// missing) for one the user typed or edited themselves (always shown).
type CreateWordRequest struct {
	ZhText             string              `json:"zh_text"`
	Pinyin             string              `json:"pinyin"`
	Traditional        string              `json:"traditional"` // empty: from the dictionary
	Translations       map[string][]string `json:"translations"`
	TranslationSources map[string][]string `json:"translation_sources"`
	Tags               []string            `json:"tags"`
	StartTraining      bool                `json:"start_training"`
}

type UpdateWordRequest struct {
	ZhText             string              `json:"zh_text"`
	Pinyin             string              `json:"pinyin"`
	Traditional        *string             `json:"traditional"` // nil: keep the current form
	Translations       map[string][]string `json:"translations"`
	TranslationSources map[string][]string `json:"translation_sources"`
	Tags               []string            `json:"tags"`
	StartTraining      bool                `json:"start_training"`
}

type WordDetail struct {
	ID                 int64               `json:"id"`
	ZhText             string              `json:"zh_text"`
	Pinyin             *string             `json:"pinyin"`
	Traditional        string              `json:"traditional"`
	Translations       map[string][]string `json:"translations"`
	TranslationSources map[string][]string `json:"translation_sources"`
	CreatedAt          time.Time           `json:"created_at"`
	Repetitions        int                 `json:"repetitions"`
	Easiness           float64             `json:"easiness"`
	IntervalDays       int                 `json:"interval_days"`
	TotalCorrect       int                 `json:"total_correct"`
	TotalAttempts      int                 `json:"total_attempts"`
	StreakBonus        int                 `json:"streak_bonus"`
	DueDate            time.Time           `json:"due_date"`
	Tags               []string            `json:"tags"`
	NeedsReview        bool                `json:"needs_review"`
	LearningNewWord    bool                `json:"learning_new_word"`
	Known              bool                `json:"known"`
	SceneText          string              `json:"scene_text,omitempty"`
	IsAlsoComponent    bool                `json:"is_also_component,omitempty"`
}

// ConfusionKindWord / ConfusionKindComponent identify which side of a
// ConfusionDetail a given entity is — a vocabulary word or a hanzi component.
const (
	ConfusionKindWord      = "word"
	ConfusionKindComponent = "component"
)

// MatchGameSM2Update* are the values of the match_game_sm2_update setting
// (issue #472): which match-game answers change word/component progress.
const (
	MatchGameSM2UpdateNever     = "never"
	MatchGameSM2UpdateWrongOnly = "wrong_only"
	MatchGameSM2UpdateAlways    = "always"
)

type ConfusionDetail struct {
	ZhKind                   string              `json:"zh_kind"`
	ZhWordID                 int64               `json:"zh_word_id,omitempty"`
	ZhComponent              string              `json:"zh_component,omitempty"`
	ZhText                   string              `json:"zh_text"`
	ZhTraditional            string              `json:"zh_traditional,omitempty"`
	ZhPinyin                 *string             `json:"zh_pinyin"`
	ZhTranslations           map[string][]string `json:"zh_translations"`
	ConfusedWithKind         string              `json:"confused_with_kind"`
	ConfusedWithID           int64               `json:"confused_with_id,omitempty"`
	ConfusedWithComponent    string              `json:"confused_with_component,omitempty"`
	ConfusedWithText         string              `json:"confused_with_text"`
	ConfusedWithTraditional  string              `json:"confused_with_traditional,omitempty"`
	ConfusedWithPinyin       *string             `json:"confused_with_pinyin"`
	ConfusedWithTranslations map[string][]string `json:"confused_with_translations"`
	// ConfusedWithTranslationsExtra mirrors QuizCard.TranslationsExtra: the
	// confused-with word's translations beyond the user's max-translations-shown
	// cap, for the frontend to render collapsed on the "belongs to" mismatch box.
	ConfusedWithTranslationsExtra map[string][]string `json:"confused_with_translations_extra,omitempty"`
	Mode                          string              `json:"mode"`
	Count                         int                 `json:"count"`
	LastSeen                      time.Time           `json:"last_seen"`
}

type WordListResponse struct {
	Words   []WordDetail `json:"words"`
	Total   int          `json:"total"`
	Page    int          `json:"page"`
	PerPage int          `json:"per_page"`
}

type DailyStat struct {
	Date             string
	Attempts         int
	Mistakes         int
	WordsSeen        int
	CorrectStreak    int
	BucketNew        int
	BucketStruggling int
	BucketLearning   int
	BucketPracticing int
	BucketMastered   int
	TrainingSeconds  int
}

type DailyStatsResponse struct {
	Days []DailyStatEntry `json:"days"`
}

type WordStatsResponse struct {
	TotalSeen  int              `json:"total_seen"`
	AccBuckets map[string]int   `json:"accuracy_buckets"`
	Hardest    []WordStatDetail `json:"hardest"`
	MostPract  []WordStatDetail `json:"most_practiced"`
}

type WordStatDetail struct {
	WordID       int64               `json:"word_id"`
	ZhText       string              `json:"zh_text"`
	Traditional  string              `json:"traditional,omitempty"`
	Pinyin       *string             `json:"pinyin"`
	Translations map[string][]string `json:"translations"`
	Correct      int                 `json:"total_correct"`
	Attempts     int                 `json:"total_attempts"`
	StreakBonus  int                 `json:"streak_bonus"`
	Accuracy     float64             `json:"accuracy"`
	Easiness     float64             `json:"easiness"`
}

type PinyinDailyStat struct {
	Date         string
	Attempts     int
	Mistakes     int
	SoundsSeen   int
	Tone1Correct int
	Tone1Wrong   int
	Tone2Correct int
	Tone2Wrong   int
	Tone3Correct int
	Tone3Wrong   int
	Tone4Correct int
	Tone4Wrong   int
	Tone5Correct int
	Tone5Wrong   int
}

type PinyinDailyStatEntry struct {
	Date         string `json:"date"`
	Attempts     int    `json:"attempts"`
	Mistakes     int    `json:"mistakes"`
	SoundsSeen   int    `json:"sounds_seen"`
	Tone1Correct int    `json:"tone1_correct"`
	Tone1Wrong   int    `json:"tone1_wrong"`
	Tone2Correct int    `json:"tone2_correct"`
	Tone2Wrong   int    `json:"tone2_wrong"`
	Tone3Correct int    `json:"tone3_correct"`
	Tone3Wrong   int    `json:"tone3_wrong"`
	Tone4Correct int    `json:"tone4_correct"`
	Tone4Wrong   int    `json:"tone4_wrong"`
	Tone5Correct int    `json:"tone5_correct"`
	Tone5Wrong   int    `json:"tone5_wrong"`
}

type PinyinDailyStatsResponse struct {
	Days []PinyinDailyStatEntry `json:"days"`
}

type TagDetail struct {
	Name           string   `json:"name"`
	Description    string   `json:"description"`
	Importable     bool     `json:"importable"`
	Library        bool     `json:"library,omitempty"` // a tag of the library user, who can change Importable
	AvailableLangs []string `json:"available_langs,omitempty"`
	WordCount      int      `json:"word_count,omitempty"`
}

// TopicCandidate is a word to classify into topic lists: the zh text and its
// first CC-CEDICT English gloss (empty when CEDICT has none).
type TopicCandidate struct {
	Zh string
	En string
}

type UpsertTagMetaRequest struct {
	Description string `json:"description"`
	Importable  bool   `json:"importable"`
}

type DueDateCount struct {
	Date  string `json:"date"`
	Count int    `json:"count"`
}

type DueDateDistributionResponse struct {
	Dates []DueDateCount `json:"dates"`
}

type DailyStatEntry struct {
	Date             string `json:"date"`
	Attempts         int    `json:"attempts"`
	Mistakes         int    `json:"mistakes"`
	WordsSeen        int    `json:"words_seen"`
	CorrectStreak    int    `json:"correct_streak"`
	BucketNew        int    `json:"bucket_new"`
	BucketStruggling int    `json:"bucket_struggling"`
	BucketLearning   int    `json:"bucket_learning"`
	BucketPracticing int    `json:"bucket_practicing"`
	BucketMastered   int    `json:"bucket_mastered"`
	TrainingSeconds  int    `json:"training_seconds"`
}

// ComponentProgress tracks SM-2 state for a single hanzi component per user.
type ComponentProgress struct {
	UserID        int64   `json:"user_id"`
	Character     string  `json:"character"`
	Repetitions   int     `json:"repetitions"`
	Easiness      float64 `json:"easiness"`
	IntervalDays  int     `json:"interval_days"`
	DueDate       string  `json:"due_date"`
	TotalCorrect  int     `json:"total_correct"`
	TotalAttempts int     `json:"total_attempts"`
	FirstSeenDate *string `json:"first_seen_date,omitempty"`
	NeedsReview   bool    `json:"needs_review,omitempty"`
}

type ComponentDailyStat struct {
	Date            string `json:"date"`
	Correct         int    `json:"correct"`
	Wrong           int    `json:"wrong"`
	ComponentsTotal int    `json:"components_total"`
}

type ComponentAnswerRequest struct {
	Character string   `json:"character"`
	Answer    string   `json:"answer"`
	Langs     []string `json:"langs"`
}

// SkipRevealResponse is the answer of a card skipped with reveal=true
// (issue #536). Word skips fill ZhText/Pinyin/Translations, component skips
// fill CorrectAnswers, mnemonic (HMM) skips fill CorrectAnswer.
type SkipRevealResponse struct {
	ZhText            string              `json:"zh_text,omitempty"`
	Pinyin            *string             `json:"pinyin,omitempty"`
	Traditional       string              `json:"traditional,omitempty"` // see QuizCard.Traditional
	Translations      map[string][]string `json:"translations,omitempty"`
	TranslationsExtra map[string][]string `json:"translations_extra,omitempty"`
	CorrectAnswers    map[string]string   `json:"correct_answers,omitempty"`
	CorrectAnswer     string              `json:"correct_answer,omitempty"`
}

type ComponentAnswerResponse struct {
	Correct        bool              `json:"correct"`
	YourAnswer     string            `json:"your_answer"`
	CorrectAnswers map[string]string `json:"correct_answers"`
	NextDue        time.Time         `json:"next_due"`
	IntervalDays   int               `json:"interval_days"`
	TotalCorrect   int               `json:"total_correct"`
	TotalAttempts  int               `json:"total_attempts"`
	Repetitions    int               `json:"repetitions"`
	SceneText      string            `json:"scene_text,omitempty"`
	Tier           string            `json:"tier,omitempty"`
	PrevTier       string            `json:"prev_tier,omitempty"`
	ConfusedWith   *ConfusionDetail  `json:"confused_with,omitempty"`
	NeedsReview    bool              `json:"needs_review,omitempty"`
}

type HanziDecomposition struct {
	Character     string               `json:"character"`
	Definition    string               `json:"definition,omitempty"`
	Radical       string               `json:"radical,omitempty"`
	Decomposition string               `json:"decomposition,omitempty"`
	Pinyin        []string             `json:"pinyin,omitempty"`
	Etymology     *HanziEtymology      `json:"etymology,omitempty"`
	Components    []HanziDecomposition `json:"components,omitempty"`
	// IsSemantic is only populated on entries returned as components of a
	// parent character. True means the component contributes meaning to the
	// parent (semantic radical, ideographic part, or distinct pinyin); false
	// means it is purely phonetic and can be faded in the UI.
	IsSemantic *bool `json:"is_semantic,omitempty"`
	// IsNewComponent is only populated when the decompose endpoint is called
	// with mark_new=true. True means the component has no component_progress
	// row for the requesting user yet (i.e. it would be added to training).
	IsNewComponent *bool `json:"is_new_component,omitempty"`
	// Definitions is populated on component entries when the decompose endpoint
	// is called with a langs parameter. Keys are lowercase lang codes (e.g. "en", "de").
	Definitions map[string]string `json:"definitions,omitempty"`
}

type HanziEtymology struct {
	Type     string `json:"type,omitempty"`
	Hint     string `json:"hint,omitempty"`
	Phonetic string `json:"phonetic,omitempty"`
	Semantic string `json:"semantic,omitempty"`
}

// Hanzi Movie Method (HMM) structs

type HMMActor struct {
	Initial   string `json:"initial"`
	Category  string `json:"category"`
	ActorName string `json:"actor_name"`
	Hint      string `json:"hint"`
}

type HMMLocation struct {
	FinalKey     string `json:"final_key"`
	LocationName string `json:"location_name"`
}

type HMMToneRoom struct {
	Tone     int    `json:"tone"`
	RoomName string `json:"room_name"`
}

type HMMProp struct {
	Radical  string `json:"radical"`
	PropName string `json:"prop_name"`
}

type HMMScene struct {
	WordID    int64  `json:"word_id"`
	SceneText string `json:"scene_text"`
}

type HMMSceneContext struct {
	Initial       string            `json:"initial"`
	Final         string            `json:"final"`
	Tone          int               `json:"tone"`
	Pinyin        string            `json:"pinyin,omitempty"`
	Decomposition string            `json:"decomposition,omitempty"`
	Radicals      []string          `json:"radicals"`
	RadicalDefs   map[string]string `json:"radical_defs"`
	Actor         *HMMActor         `json:"actor"`
	Location      *HMMLocation      `json:"location"`
	ToneRoom      *HMMToneRoom      `json:"tone_room"`
	Props         []HMMProp         `json:"props"`
	Scene         *HMMScene         `json:"scene,omitempty"`
	MultiChar     bool              `json:"multi_char,omitempty"`
}

type HMMSaveSceneRequest struct {
	SceneText     string    `json:"scene_text"`
	ActorName     string    `json:"actor_name"`
	LocationName  string    `json:"location_name"`
	RoomName      string    `json:"room_name"`
	Props         []HMMProp `json:"props"`
	Decomposition string    `json:"decomposition,omitempty"`
}

// HMM quiz models

const (
	HMMEntityActor    = "actor"
	HMMEntityLocation = "location"
	HMMEntityToneRoom = "tone_room"
	HMMEntityProp     = "prop"
)

type HMMProgress struct {
	UserID        int64
	EntityType    string
	EntityKey     string
	Repetitions   int
	Easiness      float64
	IntervalDays  int
	DueDate       time.Time
	TotalCorrect  int
	TotalAttempts int
	Learning      bool
	StreakBonus   int
	FirstSeenDate string // raw date string, "" if NULL
}

type HMMQuizCard struct {
	EntityType   string    `json:"entity_type"`
	EntityKey    string    `json:"entity_key"`
	Prompt       string    `json:"prompt"`
	Category     string    `json:"category,omitempty"`
	Hint         string    `json:"hint,omitempty"`
	DueDate      time.Time `json:"due_date"`
	IntervalDays int       `json:"interval_days"`
	Learning     bool      `json:"learning"`
}

type HMMAnswerRequest struct {
	EntityType string `json:"entity_type"`
	EntityKey  string `json:"entity_key"`
	Answer     string `json:"answer"`
}

type HMMAnswerResponse struct {
	Correct       bool      `json:"correct"`
	CorrectAnswer string    `json:"correct_answer"`
	YourAnswer    string    `json:"your_answer,omitempty"`
	NextDue       time.Time `json:"next_due"`
	IntervalDays  int       `json:"interval_days"`
	TotalCorrect  int       `json:"total_correct"`
	TotalAttempts int       `json:"total_attempts"`
	StreakBonus   int       `json:"streak_bonus"`
	Repetitions   int       `json:"repetitions"`
	Learning      bool      `json:"learning"`
	Graduated     bool      `json:"graduated,omitempty"`
	Tier          string    `json:"tier,omitempty"`
	PrevTier      string    `json:"prev_tier,omitempty"`
}

type HMMQuizStats struct {
	DueToday int `json:"due_today"`
	Total    int `json:"total"`
}

// Pinyin listening training models

const (
	PinyinModeMultipleChoice = "multiple_choice"
	PinyinModeTypeAnswer     = "type_answer"
)

type PinyinSound struct {
	ID       int64
	Initial  string // "b", "zh", "" (pure vowels)
	Final    string // "a", "an", "iao"
	Tone     int    // 1-4
	Syllable string // "ba" (without tone number)
	Filename string // "ba1.mp3"
	Tag      string // group tag: "b_p_m_f", "zh_ch_sh_r", "vowels"
}

type PinyinCard struct {
	SoundID      int64          `json:"sound_id"`
	Mode         string         `json:"mode"`
	AudioFile    string         `json:"audio_file"`
	Options      []PinyinOption `json:"options,omitempty"`
	DueDate      time.Time      `json:"due_date"`
	IntervalDays int            `json:"interval_days"`
	Learning     bool           `json:"learning"`
}

type PinyinOption struct {
	SoundID  int64  `json:"sound_id"`
	Label    string `json:"label"`
	Syllable string `json:"syllable"`
	Tone     int    `json:"tone"`
}

type PinyinAnswerRequest struct {
	SoundID int64  `json:"sound_id"`
	Answer  string `json:"answer"`
	Mode    string `json:"mode"`
}

type PinyinAnswerResponse struct {
	Correct       bool                   `json:"correct"`
	CorrectAnswer string                 `json:"correct_answer"`
	YourAnswer    string                 `json:"your_answer,omitempty"`
	NextDue       time.Time              `json:"next_due"`
	IntervalDays  int                    `json:"interval_days"`
	TotalCorrect  int                    `json:"total_correct"`
	TotalAttempts int                    `json:"total_attempts"`
	StreakBonus   int                    `json:"streak_bonus"`
	Repetitions   int                    `json:"repetitions"`
	GraduateReps  int                    `json:"graduate_reps,omitempty"`
	Learning      bool                   `json:"learning"`
	Graduated     bool                   `json:"graduated,omitempty"`
	ConfusedWith  *PinyinConfusionDetail `json:"confused_with,omitempty"`
	ToneVariants  []PinyinToneVariant    `json:"tone_variants,omitempty"`
	Tier          string                 `json:"tier,omitempty"`
	PrevTier      string                 `json:"prev_tier,omitempty"`
}

type PinyinToneVariant struct {
	Label    string `json:"label"`
	Filename string `json:"filename"`
	Tone     int    `json:"tone"`
	Current  bool   `json:"current"`
}

type MatchGameWord struct {
	Kind         string              `json:"kind"` // ConfusionKindWord | ConfusionKindComponent
	ZhWordID     int64               `json:"zh_word_id,omitempty"`
	Character    string              `json:"character,omitempty"`
	ZhText       string              `json:"zh_text"`
	Pinyin       string              `json:"pinyin"`
	HidePinyin   bool                `json:"hide_pinyin,omitempty"` // true once the word's tier reaches gamification_hide_pinyin_from_bucket (issue #349); pinyin is still sent so the client can reveal it per match_game_pinyin_reveal (issue #375)
	Translations map[string][]string `json:"translations"`
}

// WrongTodayWord is a zh word answered wrong today (issue #537).
type WrongTodayWord struct {
	WordID       int64               `json:"word_id"`
	ZhText       string              `json:"zh_text"`
	Pinyin       string              `json:"pinyin"`
	Translations map[string][]string `json:"translations"`
}

type MatchGameResponse struct {
	Words []MatchGameWord `json:"words"`
}

type MatchAnswerRequest struct {
	Kind      string `json:"kind"` // ConfusionKindWord | ConfusionKindComponent; empty defaults to word
	ZhWordID  int64  `json:"zh_word_id"`
	Character string `json:"character"`
	Correct   bool   `json:"correct"`
}

type PinyinConfusionDetail struct {
	SoundID           int64  `json:"sound_id"`
	SoundLabel        string `json:"sound_label"`
	ConfusedWithID    int64  `json:"confused_with_id"`
	ConfusedWithLabel string `json:"confused_with_label"`
	Count             int    `json:"count"`
}

// FunnelReport aggregates the signup → activation → retention funnel.
// All counts exclude the shared library user (id=1).
type FunnelReport struct {
	Registered   int `json:"registered"`     // accounts created
	Verified     int `json:"verified"`       // accounts with a verified email
	Activated    int `json:"activated"`      // users with at least one training day
	Engaged      int `json:"engaged"`        // users whose total attempts reached the threshold
	Returned     int `json:"returned"`       // users with at least two distinct training days
	ReturnedDay1 int `json:"returned_day_1"` // users who trained again the day after their first session
}

type AdminUserStats struct {
	Total      int `json:"total"`
	Admins     int `json:"admins"`
	Plus       int `json:"plus"`
	Free       int `json:"free"`
	Verified   int `json:"verified"`
	Unverified int `json:"unverified"`
}

type AdminActivityStats struct {
	ActiveLast7Days  int `json:"active_last_7_days"`
	ActiveLast30Days int `json:"active_last_30_days"`
	Dormant          int `json:"dormant"`
}

type AdminQuizDay struct {
	Date     string `json:"date"`
	Attempts int    `json:"attempts"`
	Mistakes int    `json:"mistakes"`
}

type AdminFeatureUsage struct {
	Name        string `json:"name"`
	TotalCount  int    `json:"total_count"`
	UniqueUsers int    `json:"unique_users"`
	LastSeen    string `json:"last_seen"`
}

type AdminAPIUsage struct {
	TotalCalls  int `json:"total_calls"`
	UniqueUsers int `json:"unique_users"`
}

// AdminOverview is the aggregate, cross-user payload served by
// GET /api/admin/overview. It never contains per-user identifying data
// beyond counts.
type AdminOverview struct {
	Users         AdminUserStats      `json:"users"`
	Signups       []DueDateCount      `json:"signups"`
	Activity      AdminActivityStats  `json:"activity"`
	QuizVolume    []AdminQuizDay      `json:"quiz_volume"`
	GuestActivity []DueDateCount      `json:"guest_activity"`
	PageViews     []AdminFeatureUsage `json:"page_views"`
	FeatureUsage  []AdminFeatureUsage `json:"feature_usage"`
	DeepLUsage    AdminAPIUsage       `json:"deepl_usage"`
	LLMUsage      AdminAPIUsage       `json:"llm_usage"`
}

// ImportJob is one background import of a library list (tag) for a user.
// Total and Done count source words; Imported, Tagged and Skipped are the
// per-outcome counters. Status is queued, running, done or failed.
type ImportJob struct {
	ID          int64    `json:"id"`
	UserID      int64    `json:"-"`
	Tag         string   `json:"tag"`
	ImportLangs []string `json:"-"`
	ApplyTags   []string `json:"-"`
	AndTags     []string `json:"-"`
	ImportMode  string   `json:"import_mode"`
	// IncludeRemoved adds library words the learner deleted earlier
	// (tombstones); by default the import skips them.
	IncludeRemoved bool      `json:"include_removed"`
	Status         string    `json:"status"`
	Total          int       `json:"total"`
	Done           int       `json:"done"`
	Imported       int       `json:"imported"`
	Tagged         int       `json:"tagged"`
	Skipped        int       `json:"skipped"`
	Error          string    `json:"error,omitempty"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
}

// LibraryRefreshReport summarises one RefreshLibrary run. Words is the number
// of library zh words checked; Changed counts words whose existing gloss set
// changed (they get library_updated_at); Added and Dropped count gloss links;
// Missing counts words with no dictionary entry any more (flagged
// library_removed, glosses kept).
type LibraryRefreshReport struct {
	Words   int `json:"words"`
	Changed int `json:"changed"`
	Added   int `json:"added"`
	Dropped int `json:"dropped"`
	Missing int `json:"missing"`
}

// ImportedList is a library list (tag, optionally narrowed by AndTags) the
// learner imported. ApplyTags are the tags of the last import. New counts
// library words of the list the learner does not have yet (and did not
// delete); Removed counts words of the list the learner deleted.
type ImportedList struct {
	Tag       string   `json:"tag"`
	AndTags   []string `json:"and_tags"`
	ApplyTags []string `json:"apply_tags"`
	New       int      `json:"new"`
	Removed   int      `json:"removed"`
}

// LibraryDiff is what "reset to library" changes on a library reference:
// Remove holds the glosses only the learner has, Restore the library glosses
// the learner does not see (both by language), Pinyin the pinyin change when
// the learner's pinyin differs from the library's, Traditional the change
// when the learner has an own traditional form.
type LibraryDiff struct {
	Remove      map[string][]string `json:"remove"`
	Restore     map[string][]string `json:"restore"`
	Pinyin      *PinyinChange       `json:"pinyin,omitempty"`
	Traditional *PinyinChange       `json:"traditional,omitempty"`
}

// PinyinChange is the learner's value next to the library's (pinyin or
// traditional form).
type PinyinChange struct {
	Mine    string `json:"mine"`
	Library string `json:"library"`
}

// LibraryConversionReport summarises the one-time conversion of copied
// words to library references: Users and Words converted, of them
// FaithfulUsers (active in the last 7 days, glosses kept exactly), and
// GlossWordsDeleted copied gloss words removed.
type LibraryConversionReport struct {
	Users             int `json:"users"`
	FaithfulUsers     int `json:"faithful_users"`
	Words             int `json:"words"`
	GlossWordsDeleted int `json:"gloss_words_deleted"`
}

// DictionaryEntry is one parsed CC-CEDICT/HanDeDict line: simplified text,
// tone-mark pinyin and the definitions joined with "; ".
type DictionaryEntry struct {
	Traditional string
	Simplified  string
	Pinyin      string
	Definition  string
}

// DictionaryImportReport counts what ImportDictionaryEntries did: Inserted
// new entries, Removed entries of the previous dictionary version.
type DictionaryImportReport struct {
	Inserted int
	Removed  int
}

// Text formats, lengths, states and segment kinds of a generated reading text.
const (
	TextFormatStory    = "story"
	TextFormatDialogue = "dialogue"

	TextLengthShort  = "short"
	TextLengthMedium = "medium"
	TextLengthLong   = "long"

	TextStatusGenerating = "generating" // the LLM job is queued or runs
	TextStatusAudio      = "audio"      // text ready, sentence audio is made
	TextStatusReady      = "ready"
	TextStatusFailed     = "failed"

	TextAudioPending = "pending"
	TextAudioReady   = "ready"
	TextAudioFailed  = "failed"

	TextSegmentWord    = "word"    // a known word of the learner
	TextSegmentUnknown = "unknown" // a word the learner does not know (yet)
	TextSegmentName    = "name"    // a name the LLM declared
	TextSegmentPunct   = "punct"
	TextSegmentOther   = "other" // digits, Latin letters
)

// Text is a generated Chinese reading text of a learner (see PRD
// reading-texts). Sentences is only filled by GetText.
type Text struct {
	ID                int64             `json:"id"`
	UserID            int64             `json:"-"`
	Title             string            `json:"title"`
	TitleTranslations map[string]string `json:"title_translations"`
	Topic             string            `json:"topic"`
	Format            string            `json:"format"`
	Length            string            `json:"length"`
	Focus             string            `json:"focus"`
	Tags              []string          `json:"tags"`
	Even              bool              `json:"even"`
	Langs             []string          `json:"langs"`
	Status            string            `json:"status"`
	Error             string            `json:"error,omitempty"`
	SentenceCount     int               `json:"sentence_count"`
	AudioCount        int               `json:"audio_count"`
	ReadCount         int               `json:"read_count"`
	LastReadAt        *time.Time        `json:"last_read_at"`
	CreatedAt         time.Time         `json:"created_at"`
	Sentences         []TextSentence    `json:"sentences,omitempty"`
}

// TextSentence is one sentence of a Text. Audio is TextAudio*.
type TextSentence struct {
	Pos          int               `json:"pos"`
	Speaker      string            `json:"speaker,omitempty"`
	Zh           string            `json:"zh"`
	Translations map[string]string `json:"translations"`
	Segments     []TextSegment     `json:"segments"`
	Audio        string            `json:"audio"`
}

// TextSegment is one word or punctuation mark of a TextSentence. Glosses
// (the translations to show) and GlossesExtra (the rest, folded) are filled
// on read: the learner's translations of a known word, dictionary glosses of
// an unknown word. Traditional is filled on read when the learner turned on
// show_traditional.
type TextSegment struct {
	Text         string              `json:"text"`
	Pinyin       string              `json:"pinyin,omitempty"`
	WordID       int64               `json:"word_id,omitempty"`
	Kind         string              `json:"kind"`
	Glosses      map[string][]string `json:"glosses,omitempty"`
	GlossesExtra map[string][]string `json:"glosses_extra,omitempty"`
	Traditional  string              `json:"traditional,omitempty"`
}

// AnkiPackage is the content of an Anki deck export (.apkg) that the Anki
// import uses. Field values are raw Anki field text (HTML included).
type AnkiPackage struct {
	NoteTypes []AnkiNoteType
	Notes     []AnkiNote
}

type AnkiNoteType struct {
	ID     int64
	Name   string
	Fields []string
}

type AnkiNote struct {
	ID         int64
	NoteTypeID int64
	Fields     []string
	Tags       []string
	// Decks are the full deck names ("Chinese::HSK1") of the note's cards.
	Decks []string
	// Suspended is true when all cards of the note are suspended.
	Suspended bool
}
