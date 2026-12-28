package db

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"vocabulary_trainer/models"
)

// hashVerificationToken returns the SHA-256 hex digest of the plaintext
// token. We store the digest in the DB and hash incoming tokens on
// lookup, so a database leak does not expose live verification links.
func hashVerificationToken(plain string) string {
	sum := sha256.Sum256([]byte(plain))
	return hex.EncodeToString(sum[:])
}

// GetUserByEmail looks up a user by email address. Returns nil, nil if not found.
func (s *Store) GetUserByEmail(ctx context.Context, email string) (*models.User, error) {
	var u models.User
	var verified int
	err := s.db.QueryRowContext(ctx,
		`SELECT id, email, password_hash, COALESCE(email_verified,0), COALESCE(role,'free') FROM users WHERE email = ?`, email).
		Scan(&u.ID, &u.Email, &u.PasswordHash, &verified, &u.Role)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	u.EmailVerified = verified == 1
	return &u, nil
}

// GetUserByID returns a user by primary key. Returns nil, nil if not found.
func (s *Store) GetUserByID(ctx context.Context, id int64) (*models.User, error) {
	var u models.User
	var verified int
	err := s.db.QueryRowContext(ctx,
		`SELECT id, email, password_hash, COALESCE(email_verified,0), COALESCE(role,'free') FROM users WHERE id = ?`, id).
		Scan(&u.ID, &u.Email, &u.PasswordHash, &verified, &u.Role)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get user by id: %w", err)
	}
	u.EmailVerified = verified == 1
	return &u, nil
}

// GetUserRole returns the role of the given user ("admin", "plus", or "free").
// Returns "free" if the user is not found.
func (s *Store) GetUserRole(ctx context.Context, userID int64) (string, error) {
	var role string
	err := s.db.QueryRowContext(ctx,
		`SELECT COALESCE(role,'free') FROM users WHERE id = ?`, userID).
		Scan(&role)
	if errors.Is(err, sql.ErrNoRows) {
		return "free", nil
	}
	if err != nil {
		return "free", fmt.Errorf("get user role: %w", err)
	}
	return role, nil
}

// CreateUser inserts a new unverified user and returns its ID.
// verificationToken is the plaintext token shown to the user; only its
// SHA-256 digest is persisted.
func (s *Store) CreateUser(ctx context.Context, email, passwordHash, verificationToken string, expiresAt time.Time) (int64, error) {
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO users (email, password_hash, email_verified, verification_token, verification_expires_at)
		 VALUES (?, ?, 0, ?, ?)`,
		email, passwordHash, hashVerificationToken(verificationToken), expiresAt.UTC().Format("2006-01-02 15:04:05"))
	if err != nil {
		return 0, fmt.Errorf("create user: %w", err)
	}
	return res.LastInsertId()
}

// SetUserEmailVerified finds a user by verification token (not expired), marks
// email_verified = 1, clears the token, and returns the user. Returns nil, nil
// if the token is unknown or expired. The token argument is the plaintext
// value from the email link; it is hashed before comparing to the stored
// digest.
func (s *Store) SetUserEmailVerified(ctx context.Context, token string) (*models.User, error) {
	var u models.User
	var verified int
	err := s.db.QueryRowContext(ctx,
		`SELECT id, email, password_hash, COALESCE(email_verified,0), COALESCE(role,'free')
		 FROM users
		 WHERE verification_token = ?
		   AND verification_expires_at > datetime('now')`, hashVerificationToken(token)).
		Scan(&u.ID, &u.Email, &u.PasswordHash, &verified, &u.Role)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("find user by token: %w", err)
	}
	u.EmailVerified = verified == 1
	if _, err := s.db.ExecContext(ctx,
		`UPDATE users SET email_verified = 1, verification_token = NULL, verification_expires_at = NULL
		 WHERE id = ?`, u.ID); err != nil {
		return nil, fmt.Errorf("verify user: %w", err)
	}
	u.EmailVerified = true
	return &u, nil
}

// UpdateUserPassword replaces the password hash for the given user and
// deletes all of the user's sessions in the same transaction, so a session
// opened before the change (e.g. a stolen cookie) stops working at once.
func (s *Store) UpdateUserPassword(ctx context.Context, userID int64, passwordHash string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("update password: %w", err)
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `UPDATE users SET password_hash = ? WHERE id = ?`, passwordHash, userID)
	if err != nil {
		return fmt.Errorf("update password: %w", err)
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return sql.ErrNoRows
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM sessions WHERE user_id = ?`, userID); err != nil {
		return fmt.Errorf("revoke sessions: %w", err)
	}
	return tx.Commit()
}

// ensureUserSettings creates a user_settings row with defaults if one does not
// already exist for the given user.
func (s *Store) ensureUserSettings(ctx context.Context, userID int64) error {
	saltBytes := make([]byte, 16)
	if _, err := rand.Read(saltBytes); err != nil {
		return err
	}
	salt := hex.EncodeToString(saltBytes)
	maxNew := s.DefaultMaxNewWords
	if maxNew < 1 {
		maxNew = 5
	}
	_, err := s.db.ExecContext(ctx,
		`INSERT OR IGNORE INTO user_settings (user_id, api_key_salt, max_new_words_per_day, translation_ranking_enabled, max_translations_shown) VALUES (?, ?, ?, 1, 4)`,
		userID, salt, maxNew)
	return err
}

// GetUserSettings returns the settings for a user (creating defaults on first access).
func (s *Store) GetUserSettings(ctx context.Context, userID int64) (*models.UserSettings, error) {
	now := time.Now()
	s.settingsMu.Lock()
	if e, ok := s.settingsCache[userID]; ok && now.Before(e.expires) {
		s.settingsMu.Unlock()
		return e.settings, nil
	}
	s.settingsMu.Unlock()

	settings, _, _, _, err := s.GetUserSettingsRaw(ctx, userID)
	if err == nil {
		s.settingsMu.Lock()
		if s.settingsCache == nil {
			s.settingsCache = make(map[int64]settingsCacheEntry)
		}
		s.settingsCache[userID] = settingsCacheEntry{settings: settings, expires: now.Add(settingsCacheTTL)}
		s.settingsMu.Unlock()
	}
	return settings, err
}

// settingColumns lists the user_settings columns that PATCH /api/settings
// changes: the column, the SQL default for a NULL value and the field. A new
// setting needs one line here. The other columns have their own endpoints.
var settingColumns = []struct {
	name, def string
	field     func(st *models.UserSettings) any
}{
	{"primary_lang", "'en'", func(st *models.UserSettings) any { return &st.PrimaryLang }},
	{"secondary_lang", "'de'", func(st *models.UserSettings) any { return &st.SecondaryLang }},
	{"prog_new", "'transl_to_zh'", func(st *models.UserSettings) any { return &st.ProgNew }},
	{"prog_tier_struggling", "'transl_to_zh'", func(st *models.UserSettings) any { return &st.ProgTierStruggling }},
	{"prog_tier_learning", "'zh_pinyin_to_transl'", func(st *models.UserSettings) any { return &st.ProgTierLearning }},
	{"prog_tier_practicing", "'zh_to_transl'", func(st *models.UserSettings) any { return &st.ProgTierPracticing }},
	{"prog_tier_mastered", "'random'", func(st *models.UserSettings) any { return &st.ProgTierMastered }},
	{"new_word_mode_0", "'transl_to_zh'", func(st *models.UserSettings) any { return &st.NewWordMode0 }},
	{"new_word_mode_1", "'transl_to_zh'", func(st *models.UserSettings) any { return &st.NewWordMode1 }},
	{"new_word_mode_2", "'zh_to_transl'", func(st *models.UserSettings) any { return &st.NewWordMode2 }},
	{"new_word_require_zh", "1", func(st *models.UserSettings) any { return &st.NewWordRequireZh }},
	{"new_word_require_trans", "1", func(st *models.UserSettings) any { return &st.NewWordRequireTrans }},
	{"cycle_sequence", "'zh_pinyin_to_transl,transl_to_zh,zh_to_transl'", func(st *models.UserSettings) any { return &st.CycleSequence }},
	{"accept_correct_mode", "'typo'", func(st *models.UserSettings) any { return &st.AcceptCorrectMode }},
	{"max_new_words_per_day", "5", func(st *models.UserSettings) any { return &st.MaxNewWordsPerDay }},
	{"new_word_cooldown_minutes", "1", func(st *models.UserSettings) any { return &st.NewWordCooldownMinutes }},
	{"skip_new_words_visible", "1", func(st *models.UserSettings) any { return &st.SkipNewWordsVisible }},
	{"extend_session_with_extra_words", "1", func(st *models.UserSettings) any { return &st.ExtendSessionWithExtraWords }},
	{"baseline_due_today_enabled", "0", func(st *models.UserSettings) any { return &st.BaselineDueTodayEnabled }},
	{"baseline_due_today_value", "20", func(st *models.UserSettings) any { return &st.BaselineDueTodayValue }},
	{"baseline_struggling_enabled", "0", func(st *models.UserSettings) any { return &st.BaselineStrugglingEnabled }},
	{"baseline_struggling_value", "10", func(st *models.UserSettings) any { return &st.BaselineStrugglingValue }},
	{"baseline_learning_enabled", "0", func(st *models.UserSettings) any { return &st.BaselineLearningEnabled }},
	{"baseline_learning_value", "20", func(st *models.UserSettings) any { return &st.BaselineLearningValue }},
	{"baseline_new_bucket_enabled", "0", func(st *models.UserSettings) any { return &st.BaselineNewBucketEnabled }},
	{"baseline_new_bucket_value", "10", func(st *models.UserSettings) any { return &st.BaselineNewBucketValue }},
	{"baseline_accuracy_enabled", "0", func(st *models.UserSettings) any { return &st.BaselineAccuracyEnabled }},
	{"baseline_accuracy_value", "70", func(st *models.UserSettings) any { return &st.BaselineAccuracyValue }},
	{"leech_threshold", "5", func(st *models.UserSettings) any { return &st.LeechThreshold }},
	{"baseline_lapsed_enabled", "1", func(st *models.UserSettings) any { return &st.BaselineLapsedEnabled }},
	{"baseline_lapsed_value", "10", func(st *models.UserSettings) any { return &st.BaselineLapsedValue }},
	{"gamification_enabled", "0", func(st *models.UserSettings) any { return &st.GamificationEnabled }},
	{"gamification_frequency", "5", func(st *models.UserSettings) any { return &st.GamificationFrequency }},
	{"cycle_advance_on_success_only", "0", func(st *models.UserSettings) any { return &st.CycleAdvanceOnSuccessOnly }},
	{"cycle_advance_on_known_only", "0", func(st *models.UserSettings) any { return &st.CycleAdvanceOnKnownOnly }},
	{"blur_pinyin", "0", func(st *models.UserSettings) any { return &st.BlurPinyin }},
	{"no_auto_voice_on_blur", "0", func(st *models.UserSettings) any { return &st.NoAutoVoiceOnBlur }},
	{"celebrate_bucket_change", "0", func(st *models.UserSettings) any { return &st.CelebrateBucketChange }},
	{"skip_reveal_answer", "0", func(st *models.UserSettings) any { return &st.SkipRevealAnswer }},
	{"random_mode_range_transl_to_zh", "''", func(st *models.UserSettings) any { return &st.RandomModeRangeTranslToZh }},
	{"random_mode_range_zh_to_transl", "''", func(st *models.UserSettings) any { return &st.RandomModeRangeZhToTransl }},
	{"random_mode_range_zh_pinyin_to_transl", "''", func(st *models.UserSettings) any { return &st.RandomModeRangeZhPinyinToTransl }},
	{"random_mode_range_zh_to_transl_no_sound", "''", func(st *models.UserSettings) any { return &st.RandomModeRangeZhToTranslNoSound }},
	{"random_mode_range_voice_to_transl", "''", func(st *models.UserSettings) any { return &st.RandomModeRangeVoiceToTransl }},
	{"random_mode_range_voice_to_zh", "''", func(st *models.UserSettings) any { return &st.RandomModeRangeVoiceToZh }},
	{"game_mode_mismatch", "1", func(st *models.UserSettings) any { return &st.GameModeMismatch }},
	{"game_mode_newest", "1", func(st *models.UserSettings) any { return &st.GameModeNewest }},
	{"game_mode_hardest", "1", func(st *models.UserSettings) any { return &st.GameModeHardest }},
	{"game_mode_last_mistakes", "1", func(st *models.UserSettings) any { return &st.GameModeLastMistakes }},
	{"gamification_hide_pinyin_from_bucket", "'70-84'", func(st *models.UserSettings) any { return &st.GamificationHidePinyinFromBucket }},
	{"match_game_pinyin_reveal", "'always'", func(st *models.UserSettings) any { return &st.MatchGamePinyinReveal }},
	{"match_game_sm2_update", "'always'", func(st *models.UserSettings) any { return &st.MatchGameSM2Update }},
	{"match_game_show_summary", "1", func(st *models.UserSettings) any { return &st.MatchGameShowSummary }},
	{"wrong_answer_retry_mode", "'off'", func(st *models.UserSettings) any { return &st.WrongAnswerRetryMode }},
	{"component_coverage_threshold", "0", func(st *models.UserSettings) any { return &st.ComponentCoverageThreshold }},
	{"sentence_blank_enabled", "0", func(st *models.UserSettings) any { return &st.SentenceBlankEnabled }},
	{"sentence_blank_ratio", "20", func(st *models.UserSettings) any { return &st.SentenceBlankRatio }},
	{"sentence_highlight_enabled", "1", func(st *models.UserSettings) any { return &st.SentenceHighlightEnabled }},
	{"show_traditional", "0", func(st *models.UserSettings) any { return &st.ShowTraditional }},
	{"auto_subwords", "1", func(st *models.UserSettings) any { return &st.AutoSubwords }},
	{"translation_ranking_enabled", "0", func(st *models.UserSettings) any { return &st.TranslationRankingEnabled }},
	{"autoplay_always", "0", func(st *models.UserSettings) any { return &st.AutoplayAlways }},
	{"autofocus_desktop", "1", func(st *models.UserSettings) any { return &st.AutofocusDesktop }},
	{"autofocus_mobile", "0", func(st *models.UserSettings) any { return &st.AutofocusMobile }},
	{"max_translations_shown", "3", func(st *models.UserSettings) any { return &st.MaxTranslationsShown }},
	{"translation_hide_unranked", "0", func(st *models.UserSettings) any { return &st.TranslationHideUnranked }},
	{"translation_user_order", "'first'", func(st *models.UserSettings) any { return &st.TranslationUserOrder }},
}

// GetUserSettingsRaw returns settings plus the raw encrypted blobs needed by handlers.
func (s *Store) GetUserSettingsRaw(ctx context.Context, userID int64) (
	settings *models.UserSettings,
	salt, deeplEnc, llmEnc string,
	err error,
) {
	if err = s.ensureUserSettings(ctx, userID); err != nil {
		return nil, "", "", "", err
	}
	return readUserSettings(ctx, s.db, userID)
}

func readUserSettings(ctx context.Context, q querier, userID int64) (
	settings *models.UserSettings,
	salt, deeplEnc, llmEnc string,
	err error,
) {
	var st models.UserSettings
	var trainLangsJSON, trainTagsJSON string
	cols := []string{
		"api_key_salt", "deepl_key_enc", "llm_provider", "llm_key_enc", "llm_local_url",
		"COALESCE(train_mode, 'random')",
		"COALESCE(train_bucket, '')",
		`COALESCE(train_langs, '["en"]')`,
		"COALESCE(train_mnemonics, 1)",
		"COALESCE(train_components, 1)",
		"COALESCE(train_tags, '[]')",
		"COALESCE(ui_lang, '')",
	}
	dest := []any{
		&salt, &deeplEnc, &st.LLMProvider, &llmEnc, &st.LLMLocalURL,
		&st.TrainMode,
		&st.TrainBucket,
		&trainLangsJSON,
		&st.TrainMnemonics,
		&st.TrainComponents,
		&trainTagsJSON,
		&st.UILang,
	}
	for _, c := range settingColumns {
		cols = append(cols, "COALESCE("+c.name+", "+c.def+")")
		dest = append(dest, c.field(&st))
	}
	err = q.QueryRowContext(ctx,
		`SELECT `+strings.Join(cols, ", ")+` FROM user_settings WHERE user_id = ?`, userID).Scan(dest...)
	if err != nil {
		return nil, "", "", "", fmt.Errorf("get user settings: %w", err)
	}
	if err2 := json.Unmarshal([]byte(trainLangsJSON), &st.TrainLangs); err2 != nil {
		st.TrainLangs = []string{"en"}
	}
	if err2 := json.Unmarshal([]byte(trainTagsJSON), &st.TrainTags); err2 != nil {
		st.TrainTags = []string{}
	}
	return &st, salt, deeplEnc, llmEnc, nil
}

// SetUILang stores the user's app (UI) language. It has its own endpoint, so
// it is not in settingColumns.
func (s *Store) SetUILang(ctx context.Context, userID int64, lang string) error {
	if err := s.ensureUserSettings(ctx, userID); err != nil {
		return err
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE user_settings SET ui_lang = ? WHERE user_id = ?`, lang, userID); err != nil {
		return fmt.Errorf("set ui lang: %w", err)
	}
	s.invalidateSettingsCache(userID)
	return nil
}

// UpdateTrainingFilters saves the training page filter settings for a user.
func (s *Store) UpdateTrainingFilters(ctx context.Context, userID int64, mode, bucket string, langs []string, mnemonics, components bool, tags []string) error {
	if err := s.ensureUserSettings(ctx, userID); err != nil {
		return err
	}
	if len(langs) == 0 {
		langs = []string{"en"}
	}
	if tags == nil {
		tags = []string{}
	}
	langsJSON, err := json.Marshal(langs)
	if err != nil {
		return fmt.Errorf("marshal langs: %w", err)
	}
	tagsJSON, err := json.Marshal(tags)
	if err != nil {
		return fmt.Errorf("marshal tags: %w", err)
	}
	mnemonicsInt := 0
	if mnemonics {
		mnemonicsInt = 1
	}
	componentsInt := 0
	if components {
		componentsInt = 1
	}
	_, err = s.db.ExecContext(ctx, `
		UPDATE user_settings SET
			train_mode       = ?,
			train_bucket     = ?,
			train_langs      = ?,
			train_mnemonics  = ?,
			train_components = ?,
			train_tags       = ?
		WHERE user_id = ?`,
		mode, bucket, string(langsJSON),
		mnemonicsInt, componentsInt, string(tagsJSON),
		userID,
	)
	if err == nil {
		s.invalidateSettingsCache(userID)
	}
	return err
}

// PatchUserSettings reads the settings of a user, calls change and saves the
// result, in one transaction. An error of change is returned and nothing is
// saved. change must not use the store: the transaction has the only connection.
func (s *Store) PatchUserSettings(ctx context.Context, userID int64, change func(st *models.UserSettings) error) error {
	if err := s.ensureUserSettings(ctx, userID); err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("patch user settings: %w", err)
	}
	defer tx.Rollback()

	st, _, _, _, err := readUserSettings(ctx, tx, userID)
	if err != nil {
		return err
	}
	if err := change(st); err != nil {
		return err
	}
	var sets []string
	var args []any
	for _, c := range settingColumns {
		sets = append(sets, c.name+" = ?")
		args = append(args, c.field(st))
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE user_settings SET `+strings.Join(sets, ", ")+` WHERE user_id = ?`, append(args, userID)...); err != nil {
		return fmt.Errorf("patch user settings: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("patch user settings: %w", err)
	}
	s.invalidateSettingsCache(userID)
	return nil
}

// UpdateUserSettings saves all settings of settingColumns.
func (s *Store) UpdateUserSettings(ctx context.Context, userID int64, st models.UserSettings) error {
	return s.PatchUserSettings(ctx, userID, func(stored *models.UserSettings) error {
		*stored = st
		return nil
	})
}

// UpdateUserAPIKeys stores encrypted API keys and the LLM provider / local URL.
func (s *Store) UpdateUserAPIKeys(ctx context.Context, userID int64, deeplEnc, llmProvider, llmEnc, llmLocalURL string) error {
	if err := s.ensureUserSettings(ctx, userID); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `
		UPDATE user_settings SET
			deepl_key_enc = ?,
			llm_provider  = ?,
			llm_key_enc   = ?,
			llm_local_url = ?
		WHERE user_id = ?`,
		deeplEnc, llmProvider, llmEnc, llmLocalURL, userID,
	)
	if err == nil {
		s.invalidateSettingsCache(userID)
	}
	return err
}

// CreateUserWithSettings inserts a new user and immediately creates a default
// user_settings row so the settings key can be derived on first login.
func (s *Store) CreateUserWithSettings(ctx context.Context, email, passwordHash, verificationToken string, expiresAt time.Time) (int64, error) {
	userID, err := s.CreateUser(ctx, email, passwordHash, verificationToken, expiresAt)
	if err != nil {
		return 0, err
	}
	if err := s.ensureUserSettings(ctx, userID); err != nil {
		return userID, fmt.Errorf("init user settings: %w", err)
	}
	return userID, nil
}
