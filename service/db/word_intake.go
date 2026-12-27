package db

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"
	"vocabulary_trainer/models"
)

// Limits of a word that a learner saves, from any source.
const (
	maxZhRunes          = 200
	maxPinyinRunes      = 200
	maxTraditionalRunes = 200
	maxGlossRunes       = 500
	maxGlossesPerLang   = 40
	MaxWordTags         = 20
	MaxTagRunes         = 50
)

// InvalidWordError tells why a word cannot be saved. The text is for the
// learner.
type InvalidWordError string

func (e InvalidWordError) Error() string { return string(e) }

// NormalizeWord trims the texts of a word, drops its empty translations
// together with their sources, and returns an InvalidWordError when the word
// is not complete or is over a limit.
func NormalizeWord(req *models.CreateWordRequest) error {
	req.ZhText = strings.TrimSpace(req.ZhText)
	req.Pinyin = strings.TrimSpace(req.Pinyin)
	req.Traditional = strings.TrimSpace(req.Traditional)
	if req.ZhText == "" {
		return InvalidWordError("zh_text is required")
	}
	if err := checkLen("zh_text", req.ZhText, maxZhRunes); err != nil {
		return err
	}
	if err := checkLen("pinyin", req.Pinyin, maxPinyinRunes); err != nil {
		return err
	}
	if err := checkLen("traditional", req.Traditional, maxTraditionalRunes); err != nil {
		return err
	}
	translations, sources := map[string][]string{}, map[string][]string{}
	for lang, texts := range req.Translations {
		for i, text := range texts {
			if text = strings.TrimSpace(text); text == "" {
				continue
			}
			if err := checkGloss(text); err != nil {
				return err
			}
			translations[lang] = append(translations[lang], text)
			sources[lang] = append(sources[lang], sourceAt(req.TranslationSources[lang], i))
		}
		if len(translations[lang]) > maxGlossesPerLang {
			return InvalidWordError(fmt.Sprintf("too many translations (max %d)", maxGlossesPerLang))
		}
	}
	if len(translations) == 0 {
		return InvalidWordError("at least one translation is required")
	}
	req.Translations, req.TranslationSources = translations, sources
	if len(req.Tags) > MaxWordTags {
		return InvalidWordError(fmt.Sprintf("too many tags (max %d)", MaxWordTags))
	}
	for _, tag := range req.Tags {
		if err := checkLen("tag", tag, MaxTagRunes); err != nil {
			return err
		}
	}
	return nil
}

func checkGloss(text string) error {
	return checkLen("translation", text, maxGlossRunes)
}

func checkLen(field, text string, limit int) error {
	if utf8.RuneCountInString(text) > limit {
		return InvalidWordError(fmt.Sprintf("%s too long (max %d characters)", field, limit))
	}
	return nil
}

// IntakeOptions are the differences between the sources of a word.
type IntakeOptions struct {
	// Replace sets how to save a word that the learner has. False adds: the
	// word keeps its pinyin and traditional form, and gets the translations it
	// lacks. True replaces the pinyin, the traditional form and, in each
	// language, the translations, but only with values that the source has.
	Replace bool
	// ClearReview removes the review flag of a word that the learner has.
	ClearReview bool
	// ToPinyin computes the pinyin of a new word that has none.
	ToPinyin func(zhText string) string
}

// WordIntake saves the words of one source (the Add word form, a CSV file, an
// Anki deck) for a learner. It is the only place with the rules for a word
// that the learner has.
type WordIntake struct {
	store  *Store
	userID int64
	opts   IntakeOptions
	texts  map[string]string // ZhMatchKey → text of the learner's words
}

// SavedWord is the result of WordIntake.Save.
type SavedWord struct {
	ID      int64
	ZhText  string // the learner's spelling
	Created bool   // false: the learner had the word
}

func (s *Store) NewWordIntake(ctx context.Context, userID int64, opts IntakeOptions) (*WordIntake, error) {
	texts, err := s.ZhWordTextsByMatchKey(ctx, userID)
	if err != nil {
		return nil, err
	}
	return &WordIntake{store: s, userID: userID, opts: opts, texts: texts}, nil
}

// Save creates the word or updates the learner's word. A variant of a word
// that the learner has (花（动词） for 花 (动词)) updates that word and keeps its
// spelling (issue #631). It returns an InvalidWordError for a word that
// NormalizeWord rejects.
func (in *WordIntake) Save(ctx context.Context, req models.CreateWordRequest) (SavedWord, error) {
	if err := NormalizeWord(&req); err != nil {
		return SavedWord{}, err
	}
	key := ZhMatchKey(req.ZhText)
	text, exists := in.texts[key]
	if exists {
		req.ZhText = text
	}
	id, err := in.store.saveWord(ctx, in.userID, req, in.opts)
	if err != nil {
		return SavedWord{}, err
	}
	in.texts[key] = req.ZhText
	return SavedWord{ID: id, ZhText: req.ZhText, Created: !exists}, nil
}

// writeWord writes the zh word of saveWord with its glosses, traditional form
// and tags, and returns its id. libraryID is the library word with the same
// text, or 0.
func (s *Store) writeWord(ctx context.Context, tx *sql.Tx, userID, libraryID int64, req models.CreateWordRequest, opts IntakeOptions) (int64, error) {
	var exists bool
	if err := tx.QueryRowContext(ctx,
		`SELECT EXISTS (SELECT 1 FROM words WHERE user_id = ? AND text = ? AND language = 'zh')`,
		userID, strings.TrimSpace(req.ZhText)).Scan(&exists); err != nil {
		return 0, fmt.Errorf("find word: %w", err)
	}
	zhID, err := upsertWord(ctx, tx, req.ZhText, "zh", &req.Pinyin, userID)
	if err != nil {
		return 0, err
	}
	// Library words are never quizzed, so they get no progress rows.
	library := userID == LibraryUserID
	if !library {
		if err := initSM2(ctx, tx, zhID); err != nil {
			return 0, err
		}
	}
	refLibraryID, err := s.linkReference(ctx, tx, userID, zhID, libraryID)
	if err != nil {
		return 0, err
	}
	// The rules for an existing word are for learners. Only the CLI tools
	// write library words.
	if exists && !library {
		return zhID, updateLearnerWord(ctx, tx, userID, zhID, refLibraryID, req, opts)
	}

	if opts.ToPinyin != nil {
		if err := fillPinyin(ctx, tx, zhID, opts.ToPinyin(req.ZhText)); err != nil {
			return 0, err
		}
	}
	if refLibraryID != 0 {
		err = setReferenceGlosses(ctx, tx, userID, zhID, refLibraryID, req.Translations, req.TranslationSources)
	} else {
		err = linkOwnGlosses(ctx, tx, userID, zhID, req.Translations, req.TranslationSources)
	}
	if err != nil {
		return 0, err
	}
	if req.Traditional != "" {
		if err := setTraditional(ctx, tx, zhID, refLibraryID, req.Traditional); err != nil {
			return 0, err
		}
	} else if refLibraryID == 0 && !library {
		if err := fillOwnTraditional(ctx, tx, []int64{zhID}); err != nil {
			return 0, err
		}
	}
	return zhID, setWordTags(ctx, tx, zhID, req.Tags)
}

// updateLearnerWord applies the rules for a word that the learner has: it
// deletes nothing that the source does not have.
func updateLearnerWord(ctx context.Context, tx *sql.Tx, userID, zhID, libraryID int64, req models.CreateWordRequest, opts IntakeOptions) error {
	var traditional string
	if err := tx.QueryRowContext(ctx,
		`SELECT `+traditionalExpr+` FROM words w WHERE w.id = ?`, zhID).Scan(&traditional); err != nil {
		return fmt.Errorf("load traditional: %w", err)
	}
	if req.Traditional != "" && (opts.Replace || traditional == "") {
		if err := setTraditional(ctx, tx, zhID, libraryID, req.Traditional); err != nil {
			return err
		}
	} else if libraryID == 0 {
		if err := fillOwnTraditional(ctx, tx, []int64{zhID}); err != nil {
			return err
		}
	}

	var err error
	if opts.Replace {
		if req.Pinyin != "" {
			if _, err := tx.ExecContext(ctx, `UPDATE words SET pinyin = ? WHERE id = ?`, req.Pinyin, zhID); err != nil {
				return fmt.Errorf("set pinyin: %w", err)
			}
		}
		err = replaceGlosses(ctx, tx, userID, zhID, libraryID, req.Translations, req.TranslationSources)
	} else {
		if err := fillPinyin(ctx, tx, zhID, req.Pinyin); err != nil {
			return err
		}
		err = addGlosses(ctx, tx, userID, zhID, libraryID, req.Translations, req.TranslationSources)
	}
	if err != nil {
		return err
	}
	if opts.ClearReview {
		if _, err := tx.ExecContext(ctx, `UPDATE words SET needs_review = 0 WHERE id = ?`, zhID); err != nil {
			return fmt.Errorf("clear review flag: %w", err)
		}
	}
	return addWordTags(ctx, tx, zhID, req.Tags)
}

// fillPinyin sets the pinyin of a word that has none.
func fillPinyin(ctx context.Context, tx *sql.Tx, zhID int64, pinyin string) error {
	if _, err := tx.ExecContext(ctx,
		`UPDATE words SET pinyin = ? WHERE id = ? AND COALESCE(pinyin, '') = ''`, pinyin, zhID); err != nil {
		return fmt.Errorf("fill pinyin: %w", err)
	}
	return nil
}

// addGlosses adds the glosses that the learner does not see on the word yet
// (the case of the letters does not matter). libraryID is 0 for an own entry.
func addGlosses(ctx context.Context, tx *sql.Tx, userID, zhID, libraryID int64, translations, sources map[string][]string) error {
	texts, textSources, err := referenceGlosses(ctx, tx, zhID)
	if err != nil {
		return err
	}
	library, err := visibleLibraryGlosses(ctx, tx, userID, libraryID)
	if err != nil {
		return err
	}
	added, addedSources := map[string][]string{}, map[string][]string{}
	for lang, list := range translations {
		for i, text := range list {
			text = strings.TrimSpace(text)
			if text == "" || slices.ContainsFunc(texts[lang], func(t string) bool { return strings.EqualFold(t, text) }) {
				continue
			}
			source := sourceAt(sources[lang], i)
			// A library gloss that the learner deleted comes back.
			if _, ok := library[wordKey{text, lang}]; ok {
				source = "cedict"
			}
			texts[lang], textSources[lang] = append(texts[lang], text), append(textSources[lang], source)
			added[lang], addedSources[lang] = append(added[lang], text), append(addedSources[lang], source)
		}
	}
	if len(added) == 0 {
		return nil
	}
	if libraryID != 0 {
		return setReferenceGlosses(ctx, tx, userID, zhID, libraryID, texts, textSources)
	}
	return linkOwnGlosses(ctx, tx, userID, zhID, added, addedSources)
}

// replaceGlosses replaces the glosses of the languages in translations. The
// other languages keep theirs. libraryID is 0 for an own entry.
func replaceGlosses(ctx context.Context, tx *sql.Tx, userID, zhID, libraryID int64, translations, sources map[string][]string) error {
	if libraryID != 0 {
		texts, textSources, err := referenceGlosses(ctx, tx, zhID)
		if err != nil {
			return err
		}
		for lang, list := range translations {
			texts[lang], textSources[lang] = list, sources[lang]
		}
		return setReferenceGlosses(ctx, tx, userID, zhID, libraryID, texts, textSources)
	}
	for lang := range translations {
		if _, err := tx.ExecContext(ctx,
			`DELETE FROM translations WHERE zh_word_id = ?
			   AND (SELECT language FROM words WHERE id = translation_word_id) = ?`, zhID, lang); err != nil {
			return fmt.Errorf("delete %s translations: %w", lang, err)
		}
	}
	return linkOwnGlosses(ctx, tx, userID, zhID, translations, sources)
}

// linkOwnGlosses links glosses to an own entry.
func linkOwnGlosses(ctx context.Context, tx *sql.Tx, userID, zhID int64, translations, sources map[string][]string) error {
	for lang, texts := range translations {
		for i, text := range texts {
			text = strings.TrimSpace(text)
			if text == "" {
				continue
			}
			transID, err := upsertWord(ctx, tx, text, lang, nil, userID)
			if err != nil {
				return err
			}
			if userID != LibraryUserID {
				if err := initSM2(ctx, tx, transID); err != nil {
					return err
				}
			}
			if err := linkTranslation(ctx, tx, transID, zhID, lang, text, sourceAt(sources[lang], i)); err != nil {
				return fmt.Errorf("link %s translation: %w", lang, err)
			}
		}
	}
	return nil
}
