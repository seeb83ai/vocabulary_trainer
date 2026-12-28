// HIBP k-anonymity check
async function isPasswordPwned(password) {
  if (!crypto?.subtle) return false;
  try {
    const buf = await crypto.subtle.digest('SHA-1', new TextEncoder().encode(password));
    const hex = Array.from(new Uint8Array(buf))
      .map(b => b.toString(16).padStart(2, '0')).join('').toUpperCase();
    const prefix = hex.slice(0, 5), suffix = hex.slice(5);
    const controller = new AbortController();
    const timer = setTimeout(() => controller.abort(), 2000);
    let res;
    try {
      res = await fetch('https://api.pwnedpasswords.com/range/' + prefix,
        { headers: { 'Add-Padding': 'true' }, signal: controller.signal });
    } finally {
      clearTimeout(timer);
    }
    if (!res.ok) return false;
    const text = await res.text();
    return text.split('\r\n').some(l => l.split(':')[0] === suffix);
  } catch {
    return false;
  }
}

function modeOptions() {
  return [
    { value: 'transl_to_zh',       label: t('settingsMode.transl_to_zh') },
    { value: 'zh_to_transl',       label: t('settingsMode.zh_to_transl') },
    { value: 'zh_to_transl_no_sound', label: t('settingsMode.zh_to_transl_no_sound') },
    { value: 'zh_pinyin_to_transl', label: t('settingsMode.zh_pinyin_to_transl') },
    { value: 'voice_to_transl',    label: t('settingsMode.voice_to_transl') },
    { value: 'voice_to_zh',        label: t('settingsMode.voice_to_zh') },
    { value: 'mask_pinyin',        label: t('settingsMode.mask_pinyin') },
    { value: 'random',             label: t('mode.random') },
  ];
}

function cycleStepOptions() {
  return [
    { value: 'zh_pinyin_to_transl', label: t('settingsMode.zh_pinyin_to_transl') },
    { value: 'transl_to_zh',       label: t('settingsMode.transl_to_zh') },
    { value: 'zh_to_transl',       label: t('settingsMode.zh_to_transl') },
    { value: 'zh_to_transl_no_sound', label: t('settingsMode.zh_to_transl_no_sound') },
    { value: 'voice_to_transl',    label: t('settingsMode.voice_to_transl') },
    { value: 'voice_to_zh',        label: t('settingsMode.voice_to_zh') },
    { value: 'mask_pinyin',        label: t('settingsMode.mask_pinyin') },
  ];
}

function populateCycleSelect(el, value) {
  el.innerHTML = '';
  const empty = document.createElement('option');
  empty.value = '';
  empty.textContent = t('settings.disabledOption');
  if (value === '') empty.selected = true;
  el.appendChild(empty);
  for (const opt of cycleStepOptions()) {
    const o = document.createElement('option');
    o.value = opt.value;
    o.textContent = opt.label;
    if (opt.value === value) o.selected = true;
    el.appendChild(o);
  }
}

// Learning buckets, in increasing-difficulty order — mirrors TIERS in app.js
// and the sm2 package's bucketOrder.
function buckets() {
  return [
    { key: 'new',    label: t('tier.new') },
    { key: '0-49',   label: t('tier.struggling') },
    { key: '50-69',  label: t('tier.learning') },
    { key: '70-84',  label: t('tier.practicing') },
    { key: '85-100', label: t('tier.mastered') },
  ];
}

// The 6 candidate modes governed by the random/cycle per-bucket setting, with
// the field name UserSettings uses and the built-in default range (mirrors
// sm2.DefaultRandomModeConfig).
const RANDOM_MODES = [
  { key: 'transl_to_zh',          field: 'random_mode_range_transl_to_zh',          def: 'new,50-69' },
  { key: 'zh_pinyin_to_transl',   field: 'random_mode_range_zh_pinyin_to_transl',   def: 'new,70-84' },
  { key: 'zh_to_transl',          field: 'random_mode_range_zh_to_transl',          def: '0-49,85-100' },
  { key: 'zh_to_transl_no_sound', field: 'random_mode_range_zh_to_transl_no_sound', def: '50-69,85-100' },
  { key: 'voice_to_transl',       field: 'random_mode_range_voice_to_transl',       def: '70-84,85-100' },
  { key: 'voice_to_zh',           field: 'random_mode_range_voice_to_zh',           def: '70-84,85-100' },
];

// Parses a random-mode-range setting value ("" | "off" | "<from>,<to>") into
// UI state, falling back to defaultValue when value is "" (unset).
function parseModeRangeForUI(value, defaultValue) {
  if (value === 'off') return { off: true, from: '', to: '' };
  const [from, to] = (value || defaultValue).split(',');
  return { off: false, from, to };
}

// Builds the random-mode-range setting value ("off" | "<from>,<to>") from UI state.
function modeRangeValue(off, from, to) {
  return off ? 'off' : `${from},${to}`;
}

function populateBucketSelect(el, value) {
  el.innerHTML = '';
  for (const b of buckets()) {
    const o = document.createElement('option');
    o.value = b.key;
    o.textContent = b.label;
    if (b.key === value) o.selected = true;
    el.appendChild(o);
  }
}

function populateModeSelect(el, value) {
  el.innerHTML = '';
  for (const opt of modeOptions()) {
    const o = document.createElement('option');
    o.value = opt.value;
    o.textContent = opt.label;
    if (opt.value === value) o.selected = true;
    el.appendChild(o);
  }
}

// Load account info
fetch('/api/me').then(r => {
  if (r.status === 401) { window.location.replace('/'); return null; }
  return r.json();
}).then(data => {
  if (data) document.getElementById('account-email').textContent = data.email;
}).catch(() => {});

// ── Language preferences ───────────────────────────────────────────────────────

async function loadLanguages() {
  try {
    const res = await fetch('/api/quiz/langs', { signal: timeoutSignal() });
    if (!res.ok) return;
    const langs = await res.json(); // e.g. ["en", "de"]
    const primaryEl = document.getElementById('primary-lang');
    const secondaryEl = document.getElementById('secondary-lang');
    const names = { en: t('vocab.english'), de: t('vocab.german'), zh: t('settings.langChinese'), fr: t('settings.langFrench'), es: t('settings.langSpanish') };
    primaryEl.innerHTML = '';
    // Secondary starts with a "None" sentinel so the user can clear it
    secondaryEl.innerHTML = '';
    const noneOpt = document.createElement('option');
    noneOpt.value = '';
    noneOpt.textContent = t('settings.noneOption');
    secondaryEl.appendChild(noneOpt);
    for (const code of langs) {
      const label = names[code] || code;
      const o1 = document.createElement('option');
      o1.value = code; o1.textContent = label;
      primaryEl.appendChild(o1);
      const o2 = document.createElement('option');
      o2.value = code; o2.textContent = label;
      secondaryEl.appendChild(o2);
    }
  } catch { /* ignore */ }
}

async function loadSettings() {
  try {
    const res = await fetch('/api/settings', { signal: timeoutSignal() });
    if (!res.ok) return;
    const st = await res.json();

    // Language prefs
    const primaryEl = document.getElementById('primary-lang');
    const secondaryEl = document.getElementById('secondary-lang');
    if (primaryEl) primaryEl.value = st.primary_lang || 'en';
    if (secondaryEl) secondaryEl.value = st.secondary_lang ?? '';

    // Progressive tier selects
    populateModeSelect(document.getElementById('mode-prog-new'),        st.prog_new            || 'transl_to_zh');
    populateModeSelect(document.getElementById('mode-prog-struggling'), st.prog_tier_struggling || 'transl_to_zh');
    populateModeSelect(document.getElementById('mode-prog-learning'),   st.prog_tier_learning   || 'zh_pinyin_to_transl');
    populateModeSelect(document.getElementById('mode-prog-practicing'), st.prog_tier_practicing || 'zh_to_transl');
    populateModeSelect(document.getElementById('mode-prog-mastered'),   st.prog_tier_mastered   || 'random');

    // New-word step selects
    populateModeSelect(document.getElementById('mode-new-0'), st.new_word_mode_0 || 'transl_to_zh');
    populateModeSelect(document.getElementById('mode-new-1'), st.new_word_mode_1 || 'transl_to_zh');
    populateModeSelect(document.getElementById('mode-new-2'), st.new_word_mode_2 || 'zh_to_transl');

    // Cycle step selects
    const defaultSeq = 'zh_pinyin_to_transl,transl_to_zh,zh_to_transl';
    const cycleSteps = (st.cycle_sequence || defaultSeq).split(',');
    for (let i = 0; i < 7; i++) {
      const el = document.getElementById('cycle-step-' + i);
      if (el) populateCycleSelect(el, cycleSteps[i] || '');
    }
    const cycleAdvanceMode = st.cycle_advance_on_known_only ? 'known'
      : st.cycle_advance_on_success_only ? 'success'
      : 'every_attempt';
    document.querySelectorAll('input[name="cycle-advance-mode"]').forEach(el => {
      el.checked = el.value === cycleAdvanceMode;
    });

    // Random/cycle mode-by-bucket rows
    for (const m of RANDOM_MODES) {
      const fromEl = document.getElementById('random-mode-' + m.key + '-from');
      const toEl = document.getElementById('random-mode-' + m.key + '-to');
      const offEl = document.getElementById('random-mode-' + m.key + '-off');
      if (!fromEl || !toEl || !offEl) continue;
      const state = parseModeRangeForUI(st[m.field] || '', m.def);
      populateBucketSelect(fromEl, state.from || buckets()[0].key);
      populateBucketSelect(toEl, state.to || buckets()[buckets().length - 1].key);
      offEl.checked = state.off;
      fromEl.disabled = state.off;
      toEl.disabled = state.off;
    }

    // Accept-as-correct mode
    const acmValue = st.accept_correct_mode || 'typo';
    document.querySelectorAll('input[name="accept-correct-mode"]').forEach(el => {
      el.checked = el.value === acmValue;
    });

    // New word confirmation checkboxes (default true when field absent)
    const requireZhEl = document.getElementById('require-zh');
    if (requireZhEl) requireZhEl.checked = st.new_word_require_zh !== false;
    const requireTransEl = document.getElementById('require-trans');
    if (requireTransEl) requireTransEl.checked = st.new_word_require_trans !== false;
    const wrongAnswerRetryModeValue = st.wrong_answer_retry_mode || 'off';
    document.querySelectorAll('input[name="wrong-answer-retry-mode"]').forEach(el => {
      el.checked = el.value === wrongAnswerRetryModeValue;
    });
    const blurPinyinEl = document.getElementById('blur-pinyin');
    if (blurPinyinEl) blurPinyinEl.checked = !!st.blur_pinyin;
    const noAutoVoiceOnBlurEl = document.getElementById('no-auto-voice-on-blur');
    if (noAutoVoiceOnBlurEl) noAutoVoiceOnBlurEl.checked = !!st.no_auto_voice_on_blur;
    const celebrateBucketChangeEl = document.getElementById('celebrate-bucket-change');
    if (celebrateBucketChangeEl) celebrateBucketChangeEl.checked = !!st.celebrate_bucket_change;
    const skipRevealAnswerEl = document.getElementById('skip-reveal-answer');
    if (skipRevealAnswerEl) skipRevealAnswerEl.checked = !!st.skip_reveal_answer;
    const sentenceBlankEnabledEl = document.getElementById('sentence-blank-enabled');
    if (sentenceBlankEnabledEl) sentenceBlankEnabledEl.checked = !!st.sentence_blank_enabled;
    const sentenceBlankRatioEl = document.getElementById('sentence-blank-ratio');
    if (sentenceBlankRatioEl) sentenceBlankRatioEl.value = st.sentence_blank_ratio ?? 20;
    const sentenceHighlightEl = document.getElementById('sentence-highlight-enabled');
    if (sentenceHighlightEl) sentenceHighlightEl.checked = st.sentence_highlight_enabled !== false;
    const showTraditionalEl = document.getElementById('show-traditional');
    if (showTraditionalEl) {
      showTraditionalEl.checked = !!st.show_traditional;
      showTraditionalEl.disabled = st.traditional_available === false;
      document.getElementById('show-traditional-unavailable')?.classList.toggle('hidden', st.traditional_available !== false);
    }
    const autoSubwordsEl = document.getElementById('auto-subwords');
    if (autoSubwordsEl) autoSubwordsEl.checked = st.auto_subwords !== false;
    const autofocusDesktopEl = document.getElementById('autofocus-desktop');
    if (autofocusDesktopEl) autofocusDesktopEl.checked = st.autofocus_desktop !== false;
    const autofocusMobileEl = document.getElementById('autofocus-mobile');
    if (autofocusMobileEl) autofocusMobileEl.checked = !!st.autofocus_mobile;
    const autoplayAlwaysEl = document.getElementById('autoplay-always');
    if (autoplayAlwaysEl) autoplayAlwaysEl.checked = !!st.autoplay_always;
    const translationRankingEnabledEl = document.getElementById('translation-ranking-enabled');
    if (translationRankingEnabledEl) translationRankingEnabledEl.checked = !!st.translation_ranking_enabled;
    const maxTranslationsShownEl = document.getElementById('max-translations-shown');
    if (maxTranslationsShownEl) maxTranslationsShownEl.value = st.max_translations_shown ?? 3;
    const translationHideUnrankedEl = document.getElementById('translation-hide-unranked');
    if (translationHideUnrankedEl) translationHideUnrankedEl.checked = !!st.translation_hide_unranked;
    const translationUserOrderEl = document.getElementById('translation-user-order');
    if (translationUserOrderEl) translationUserOrderEl.value = st.translation_user_order === 'last' ? 'last' : 'first';
    syncTranslationUserOrderEnabled();

    // Daily learning
    const maxNewEl = document.getElementById('max-new-words');
    if (maxNewEl) maxNewEl.value = st.max_new_words_per_day ?? 5;
    const cooldownEl = document.getElementById('new-word-cooldown');
    if (cooldownEl) cooldownEl.value = st.new_word_cooldown_minutes ?? 1;
    const leechEl = document.getElementById('leech-threshold');
    if (leechEl) leechEl.value = st.leech_threshold ?? 5;
    const skipVisEl = document.getElementById('skip-new-visible');
    if (skipVisEl) skipVisEl.checked = st.skip_new_words_visible !== false;
    const extendSessionEl = document.getElementById('extend-session-extra-words');
    if (extendSessionEl) extendSessionEl.checked = st.extend_session_with_extra_words !== false;
    setBaselineRow('baseline-due-today', st.baseline_due_today_enabled, st.baseline_due_today_value ?? 20);
    setBaselineRow('baseline-struggling', st.baseline_struggling_enabled, st.baseline_struggling_value ?? 10);
    setBaselineRow('baseline-learning', st.baseline_learning_enabled, st.baseline_learning_value ?? 20);
    setBaselineRow('baseline-new-bucket', st.baseline_new_bucket_enabled, st.baseline_new_bucket_value ?? 10);
    setBaselineRow('baseline-accuracy', st.baseline_accuracy_enabled, st.baseline_accuracy_value ?? 70);
    setBaselineRow('baseline-lapsed', st.baseline_lapsed_enabled !== false, st.baseline_lapsed_value ?? 10);

    const gamEnabledEl = document.getElementById('gamification-enabled');
    if (gamEnabledEl) gamEnabledEl.checked = !!st.gamification_enabled;
    const gamFreqEl = document.getElementById('gamification-frequency');
    if (gamFreqEl) gamFreqEl.value = st.gamification_frequency ?? 5;
    const gameModeMismatchEl = document.getElementById('game-mode-mismatch');
    if (gameModeMismatchEl) gameModeMismatchEl.checked = st.game_mode_mismatch !== false;
    const gameModeNewestEl = document.getElementById('game-mode-newest');
    if (gameModeNewestEl) gameModeNewestEl.checked = st.game_mode_newest !== false;
    const gameModeHardestEl = document.getElementById('game-mode-hardest');
    if (gameModeHardestEl) gameModeHardestEl.checked = st.game_mode_hardest !== false;
    const gameModeLastMistakesEl = document.getElementById('game-mode-last-mistakes');
    if (gameModeLastMistakesEl) gameModeLastMistakesEl.checked = st.game_mode_last_mistakes !== false;
    const hidePinyinBucketEl = document.getElementById('gamification-hide-pinyin-bucket');
    if (hidePinyinBucketEl) hidePinyinBucketEl.value = st.gamification_hide_pinyin_from_bucket || '70-84';
    const matchGamePinyinRevealEl = document.getElementById('match-game-pinyin-reveal');
    if (matchGamePinyinRevealEl) matchGamePinyinRevealEl.value = st.match_game_pinyin_reveal || 'always';
    const matchGameSm2UpdateEl = document.getElementById('match-game-sm2-update');
    if (matchGameSm2UpdateEl) matchGameSm2UpdateEl.value = st.match_game_sm2_update || 'always';
    const matchGameShowSummaryEl = document.getElementById('match-game-show-summary');
    if (matchGameShowSummaryEl) matchGameShowSummaryEl.checked = st.match_game_show_summary !== false;

    const compThresholdEl = document.getElementById('component-coverage-threshold');
    if (compThresholdEl) compThresholdEl.value = st.component_coverage_threshold ?? 0;
    updateComponentCoverageSummary();

    // API key status
    if (st.deepl_key_masked) {
      const el = document.getElementById('deepl-key-status');
      if (el) { el.textContent = t('settings.currentKeyStatus', { masked: st.deepl_key_masked }); el.classList.remove('hidden'); }
    }
    if (st.llm_key_masked) {
      const el = document.getElementById('llm-key-status');
      if (el) { el.textContent = t('settings.currentKeyStatus', { masked: st.llm_key_masked }); el.classList.remove('hidden'); }
    }
    const providerEl = document.getElementById('llm-provider');
    // The server offers the "local" provider only when the operator allows
    // user-set LLM URLs (LLM_USER_LOCAL_ENABLED).
    if (providerEl && !st.llm_local_allowed) {
      providerEl.querySelector('option[value="local"]')?.remove();
    }
    if (providerEl && st.llm_provider && (st.llm_provider !== 'local' || st.llm_local_allowed)) {
      providerEl.value = st.llm_provider;
      toggleLocalURLRow(st.llm_provider);
    }
    const localURLEl = document.getElementById('llm-local-url');
    if (localURLEl && st.llm_local_url) localURLEl.value = st.llm_local_url;
    syncSettingsReveals();
    syncRadioDescriptions();
    document.body.dataset.settingsLoaded = 'true';
  } catch { /* ignore */ }
}

// Populate mode selects before loading settings (so options exist)
for (const id of ['mode-prog-new','mode-prog-struggling','mode-prog-learning','mode-prog-practicing','mode-prog-mastered',
                   'mode-new-0','mode-new-1','mode-new-2']) {
  const el = document.getElementById(id);
  if (el) populateModeSelect(el, '');
}
for (const id of ['cycle-step-0','cycle-step-1','cycle-step-2','cycle-step-3','cycle-step-4','cycle-step-5','cycle-step-6']) {
  const el = document.getElementById(id);
  if (el) populateCycleSelect(el, '');
}
for (const m of RANDOM_MODES) {
  const fromEl = document.getElementById('random-mode-' + m.key + '-from');
  const toEl = document.getElementById('random-mode-' + m.key + '-to');
  if (fromEl) populateBucketSelect(fromEl, '');
  if (toEl) populateBucketSelect(toEl, '');
}

// The user translation order only applies while translation ranking is on.
function syncTranslationUserOrderEnabled() {
  const orderEl = document.getElementById('translation-user-order');
  if (!orderEl) return;
  orderEl.disabled = !document.getElementById('translation-ranking-enabled')?.checked;
}
document.getElementById('translation-ranking-enabled')?.addEventListener('change', syncTranslationUserOrderEnabled);

// Wire each random-mode "Off" checkbox to enable/disable its bucket selects.
for (const m of RANDOM_MODES) {
  document.getElementById('random-mode-' + m.key + '-off')?.addEventListener('change', e => {
    const fromEl = document.getElementById('random-mode-' + m.key + '-from');
    const toEl = document.getElementById('random-mode-' + m.key + '-to');
    if (fromEl) fromEl.disabled = e.target.checked;
    if (toEl) toEl.disabled = e.target.checked;
  });
}

loadLanguages().then(() => loadSettings());
loadComponentCoverage();

// Re-render select options with translated labels when the UI language changes,
// preserving each select's current value.
document.addEventListener('langchange', () => {
  for (const id of ['mode-prog-new','mode-prog-struggling','mode-prog-learning','mode-prog-practicing','mode-prog-mastered',
                     'mode-new-0','mode-new-1','mode-new-2']) {
    const el = document.getElementById(id);
    if (el) populateModeSelect(el, el.value);
  }
  for (const id of ['cycle-step-0','cycle-step-1','cycle-step-2','cycle-step-3','cycle-step-4','cycle-step-5','cycle-step-6']) {
    const el = document.getElementById(id);
    if (el) populateCycleSelect(el, el.value);
  }
  for (const m of RANDOM_MODES) {
    const fromEl = document.getElementById('random-mode-' + m.key + '-from');
    const toEl = document.getElementById('random-mode-' + m.key + '-to');
    if (fromEl) populateBucketSelect(fromEl, fromEl.value);
    if (toEl) populateBucketSelect(toEl, toEl.value);
  }
  const primaryEl = document.getElementById('primary-lang');
  const secondaryEl = document.getElementById('secondary-lang');
  const primaryVal = primaryEl?.value;
  const secondaryVal = secondaryEl?.value;
  loadLanguages().then(() => {
    if (primaryEl && primaryVal) primaryEl.value = primaryVal;
    if (secondaryEl && secondaryVal !== undefined) secondaryEl.value = secondaryVal;
  });
  updateComponentCoverageSummary();
});

// ── Training mode ──────────────────────────────────────────────────────────────

function buildCycleSequence() {
  const steps = [];
  for (let i = 0; i < 7; i++) {
    const v = document.getElementById('cycle-step-' + i)?.value;
    if (v) steps.push(v);
  }
  return steps.join(',');
}

function buildRandomModePayload() {
  const payload = {};
  for (const m of RANDOM_MODES) {
    const fromEl = document.getElementById('random-mode-' + m.key + '-from');
    const toEl = document.getElementById('random-mode-' + m.key + '-to');
    const offEl = document.getElementById('random-mode-' + m.key + '-off');
    if (!fromEl || !toEl || !offEl) continue;
    payload[m.field] = modeRangeValue(offEl.checked, fromEl.value, toEl.value);
  }
  return payload;
}

function buildModePayload() {
  return {
    prog_new:               document.getElementById('mode-prog-new')?.value        || 'transl_to_zh',
    prog_tier_struggling:   document.getElementById('mode-prog-struggling')?.value || 'transl_to_zh',
    prog_tier_learning:     document.getElementById('mode-prog-learning')?.value   || 'zh_pinyin_to_transl',
    prog_tier_practicing:   document.getElementById('mode-prog-practicing')?.value || 'zh_to_transl',
    prog_tier_mastered:     document.getElementById('mode-prog-mastered')?.value   || 'random',
    new_word_mode_0:        document.getElementById('mode-new-0')?.value           || 'transl_to_zh',
    new_word_mode_1:        document.getElementById('mode-new-1')?.value           || 'transl_to_zh',
    new_word_mode_2:        document.getElementById('mode-new-2')?.value           || 'zh_to_transl',
    new_word_require_zh:            !!(document.getElementById('require-zh')?.checked),
    new_word_require_trans: !!(document.getElementById('require-trans')?.checked),
    wrong_answer_retry_mode: (document.querySelector('input[name="wrong-answer-retry-mode"]:checked') || {}).value || 'off',
    blur_pinyin:            !!(document.getElementById('blur-pinyin')?.checked),
    no_auto_voice_on_blur:  !!(document.getElementById('no-auto-voice-on-blur')?.checked),
    celebrate_bucket_change: !!(document.getElementById('celebrate-bucket-change')?.checked),
    skip_reveal_answer: !!(document.getElementById('skip-reveal-answer')?.checked),
    sentence_blank_enabled: !!(document.getElementById('sentence-blank-enabled')?.checked),
    sentence_blank_ratio:   parseInt(document.getElementById('sentence-blank-ratio')?.value || '20', 10),
    sentence_highlight_enabled: !!(document.getElementById('sentence-highlight-enabled')?.checked),
    translation_ranking_enabled: !!(document.getElementById('translation-ranking-enabled')?.checked),
    max_translations_shown:      parseInt(document.getElementById('max-translations-shown')?.value || '3', 10),
    translation_hide_unranked:   !!(document.getElementById('translation-hide-unranked')?.checked),
    translation_user_order:      document.getElementById('translation-user-order')?.value || 'first',
  };
}

function buildCyclePayload() {
  const advance = (document.querySelector('input[name="cycle-advance-mode"]:checked') || {}).value;
  return {
    cycle_sequence:                buildCycleSequence(),
    cycle_advance_on_success_only: advance === 'success',
    cycle_advance_on_known_only:   advance === 'known',
  };
}

function buildDailyPayload() {
  return {
    max_new_words_per_day:         parseInt(document.getElementById('max-new-words')?.value || '5', 10),
    new_word_cooldown_minutes:     parseInt(document.getElementById('new-word-cooldown')?.value || '1', 10),
    leech_threshold:               parseInt(document.getElementById('leech-threshold')?.value || '0', 10),
    skip_new_words_visible:        !!(document.getElementById('skip-new-visible')?.checked),
    extend_session_with_extra_words: !!(document.getElementById('extend-session-extra-words')?.checked),
    baseline_due_today_enabled:    !!(document.getElementById('baseline-due-today-enabled')?.checked),
    baseline_due_today_value:      parseInt(document.getElementById('baseline-due-today-value')?.value || '20', 10),
    baseline_struggling_enabled:   !!(document.getElementById('baseline-struggling-enabled')?.checked),
    baseline_struggling_value:     parseInt(document.getElementById('baseline-struggling-value')?.value || '10', 10),
    baseline_learning_enabled:     !!(document.getElementById('baseline-learning-enabled')?.checked),
    baseline_learning_value:       parseInt(document.getElementById('baseline-learning-value')?.value || '20', 10),
    baseline_new_bucket_enabled:   !!(document.getElementById('baseline-new-bucket-enabled')?.checked),
    baseline_new_bucket_value:     parseInt(document.getElementById('baseline-new-bucket-value')?.value || '10', 10),
    baseline_accuracy_enabled:     !!(document.getElementById('baseline-accuracy-enabled')?.checked),
    baseline_accuracy_value:       parseInt(document.getElementById('baseline-accuracy-value')?.value || '70', 10),
    baseline_lapsed_enabled:       !!(document.getElementById('baseline-lapsed-enabled')?.checked),
    baseline_lapsed_value:         parseInt(document.getElementById('baseline-lapsed-value')?.value || '10', 10),
  };
}

function setBaselineRow(prefix, enabled, value) {
  const cbEl = document.getElementById(prefix + '-enabled');
  const valEl = document.getElementById(prefix + '-value');
  if (cbEl) cbEl.checked = !!enabled;
  if (valEl) {
    valEl.value = value;
    valEl.disabled = !enabled;
  }
}

// Wire each baseline checkbox to enable/disable its threshold input.
for (const prefix of ['baseline-due-today', 'baseline-struggling', 'baseline-learning', 'baseline-new-bucket', 'baseline-accuracy', 'baseline-lapsed']) {
  document.getElementById(prefix + '-enabled')?.addEventListener('change', e => {
    const valEl = document.getElementById(prefix + '-value');
    if (valEl) valEl.disabled = !e.target.checked;
  });
}

// ── API keys ───────────────────────────────────────────────────────────────────

function toggleLocalURLRow(provider) {
  const row = document.getElementById('llm-local-url-row');
  if (row) row.classList.toggle('hidden', provider !== 'local');
}

document.getElementById('llm-provider')?.addEventListener('change', e => {
  toggleLocalURLRow(e.target.value);
});

async function saveAPIKeys(clearAll) {
  const payload = clearAll ? {
    deepl_key: '', llm_provider: '', llm_key: '', llm_local_url: '',
  } : {
    deepl_key:    document.getElementById('deepl-key')?.value     || '',
    llm_provider: document.getElementById('llm-provider')?.value  || '',
    llm_key:      document.getElementById('llm-key')?.value       || '',
    llm_local_url: document.getElementById('llm-local-url')?.value || '',
  };
  try {
    const res = await fetch('/api/settings/api-keys', {
      method: 'PUT',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(payload),
      signal: timeoutSignal(),
    });
    if (!res.ok) {
      const d = await res.json().catch(() => ({}));
      showToastError(d.error || t('settings.apiKeysSaveFailed'));
      return;
    }
    const st = await res.json();
    showSaved(clearAll ? t('settings.apiKeysCleared') : t('settings.apiKeysSaved'));

    // Update masked status
    const deeplStatusEl = document.getElementById('deepl-key-status');
    if (deeplStatusEl) {
      if (st.deepl_key_masked) {
        deeplStatusEl.textContent = t('settings.currentKeyStatus', { masked: st.deepl_key_masked });
        deeplStatusEl.classList.remove('hidden');
      } else {
        deeplStatusEl.classList.add('hidden');
      }
    }
    const llmStatusEl = document.getElementById('llm-key-status');
    if (llmStatusEl) {
      if (st.llm_key_masked) {
        llmStatusEl.textContent = t('settings.currentKeyStatus', { masked: st.llm_key_masked });
        llmStatusEl.classList.remove('hidden');
      } else {
        llmStatusEl.classList.add('hidden');
      }
    }
    // Clear inputs
    ['deepl-key', 'llm-key'].forEach(id => {
      const el = document.getElementById(id);
      if (el) el.value = '';
    });
    if (clearAll) {
      const providerEl = document.getElementById('llm-provider');
      if (providerEl) { providerEl.value = ''; toggleLocalURLRow(''); }
      const localEl = document.getElementById('llm-local-url');
      if (localEl) localEl.value = '';
    }
  } catch (e) {
    showToastError(isTimeoutError(e) ? e.message : t('settings.networkError'));
  }
}

document.getElementById('apikey-save-btn')?.addEventListener('click', e => withBusyButton(e.currentTarget, () => saveAPIKeys(false)));
document.getElementById('apikey-clear-btn')?.addEventListener('click', e => withBusyButton(e.currentTarget, () => saveAPIKeys(true)));

// ── Change password ────────────────────────────────────────────────────────────

document.getElementById('pw-form').addEventListener('submit', async e => {
  e.preventDefault();

  const btn = document.getElementById('pw-btn');
  const currentPw = document.getElementById('pw-current').value;
  const newPw = document.getElementById('pw-new').value;
  const confirmPw = document.getElementById('pw-confirm').value;

  if (newPw !== confirmPw) {
    showToastError(t('settings.pwMismatch'));
    return;
  }
  if (newPw.length < 8) {
    showToastError(t('settings.pwTooShort'));
    return;
  }

  btn.disabled = true;
  btn.textContent = t('settings.checkingPassword');

  const pwned = await isPasswordPwned(newPw);
  if (pwned) {
    showToastError(t('settings.pwPwned'));
    btn.disabled = false;
    btn.textContent = t('settings.updatePassword');
    return;
  }

  btn.textContent = t('settings.updatingPassword');

  try {
    const res = await fetch('/api/change-password', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ current_password: currentPw, new_password: newPw }),
      signal: timeoutSignal(),
    });
    const data = await res.json();

    if (!res.ok) {
      showToastError(data.error || t('settings.pwUpdateFailed'));
    } else {
      showSaved(t('settings.pwChanged'));
      document.getElementById('pw-form').reset();
    }
  } catch (e) {
    showToastError(isTimeoutError(e) ? e.message : t('settings.networkErrorRetry'));
  }

  btn.disabled = false;
  btn.textContent = t('settings.updatePassword');
});

// Backfill subwords
document.getElementById('backfill-subwords-btn')?.addEventListener('click', async () => {
  const btn = document.getElementById('backfill-subwords-btn');
  if (btn) { btn.disabled = true; btn.textContent = t('settings.backfillRunning'); }
  try {
    const res = await fetch('/api/settings/backfill-subwords', { method: 'POST', signal: timeoutSignal(API_SLOW_TIMEOUT_MS) });
    if (!res.ok) {
      const d = await res.json().catch(() => ({}));
      showToastError(d.error || t('settings.backfillFailed'));
    } else {
      const d = await res.json();
      showSaved(t('settings.backfillDone', { n: d.processed }));
    }
  } catch (e) {
    showToastError(isTimeoutError(e) ? e.message : t('settings.networkError'));
  } finally {
    if (btn) { btn.disabled = false; btn.textContent = t('settings.backfillButton'); }
  }
});

// ── Component training threshold ────────────────────────────────────────────

let componentCoverageData = [];
let componentCoverageTotalWords = 0;
let componentCoverageWordCounts = {}; // word_id (string) -> number of trainable components
let componentCoverageTrainedCharacters = []; // characters already in training (component_progress rows)

// computeCoverageSelection is pure: given the fetched per-component word-ID
// sets, the per-word trainable-component counts, and a candidate coverage-target
// percentage, greedily picks components — always the one that immediately fully
// covers the most additional words next (a word is fully covered when all its
// trainable components are selected; words with 0 components are auto-covered).
// Mirrors selectComponentsForCoverage in service/db/components.go. Returns the
// selected character set too, so callers can check which already-trained
// components (#352) fall outside it at the previewed target.
function computeCoverageSelection(components, wordComponentCounts, totalWords, targetPct) {
  const totalComponents = components.length;
  if (totalWords <= 0 || targetPct <= 0) {
    return { selectedCount: 0, totalComponents, selectedCharacters: new Set() };
  }
  const target = Math.ceil((targetPct / 100) * totalWords);

  // remaining[wid] = unselected component count still needed for that word.
  const remaining = {};
  let coveredCount = 0;
  for (const [wid, cnt] of Object.entries(wordComponentCounts)) {
    if (cnt === 0) {
      coveredCount++;
    } else {
      remaining[wid] = cnt;
    }
  }
  if (coveredCount >= target) return { selectedCount: 0, totalComponents, selectedCharacters: new Set() };

  const candidates = components
    .map(c => ({ character: c.character, wordIds: c.word_ids || [] }))
    .sort((a, b) => (a.character < b.character ? -1 : a.character > b.character ? 1 : 0));

  const selectedCharacters = new Set();
  while (coveredCount < target && candidates.length > 0) {
    let bestIdx = -1, bestGain = 0;
    for (let i = 0; i < candidates.length; i++) {
      let gain = 0;
      for (const wid of candidates[i].wordIds) {
        if (remaining[wid] === 1) gain++;
      }
      if (gain > bestGain) { bestGain = gain; bestIdx = i; }
    }
    if (bestIdx === -1) break;
    for (const wid of candidates[bestIdx].wordIds) {
      if (remaining[wid] !== undefined) {
        if (remaining[wid] === 1) {
          delete remaining[wid];
          coveredCount++;
        } else {
          remaining[wid]--;
        }
      }
    }
    selectedCharacters.add(candidates[bestIdx].character);
    candidates.splice(bestIdx, 1);
  }
  return { selectedCount: selectedCharacters.size, totalComponents, selectedCharacters };
}

function updateComponentCoverageSummary() {
  const raw = parseFloat(document.getElementById('component-coverage-threshold')?.value || '0');
  const targetPct = isNaN(raw) ? 0 : raw;
  const { selectedCount, totalComponents, selectedCharacters } = computeCoverageSelection(componentCoverageData, componentCoverageWordCounts, componentCoverageTotalWords, targetPct);
  const summaryEl = document.getElementById('component-coverage-summary');
  if (!summaryEl) return;
  const trainedTotal = componentCoverageTrainedCharacters.length;
  if (totalComponents === 0) {
    summaryEl.textContent = t('settings.noComponentsYet');
    return;
  }
  const noun = trainedTotal === 1 ? t('settings.componentSingular') : t('settings.componentPlural');
  const trainedLine = t('settings.currentlyTraining', { n: trainedTotal, noun });
  if (targetPct <= 0) {
    summaryEl.textContent = trainedLine + ' ' + t('settings.allComponentsAdded', { n: totalComponents });
    return;
  }
  const pct = Math.round((selectedCount / totalComponents) * 100);
  const outOfScope = componentCoverageTrainedCharacters.filter(c => !selectedCharacters.has(c)).length;
  summaryEl.textContent = trainedLine + ' ' +
    t('settings.coverageSummary', { selected: selectedCount, total: totalComponents, pct, target: targetPct, words: componentCoverageTotalWords }) + ' ' +
    t('settings.outOfScopeNote', { n: outOfScope });
}

async function loadComponentCoverage() {
  try {
    const res = await fetch('/api/components/coverage', { signal: timeoutSignal() });
    if (!res.ok) return;
    const data = await res.json();
    componentCoverageData = data.components || [];
    componentCoverageWordCounts = data.word_component_counts || {};
    componentCoverageTotalWords = data.total_words || 0;
    componentCoverageTrainedCharacters = data.trained_characters || [];
    updateComponentCoverageSummary();
  } catch { /* ignore */ }
}

document.getElementById('component-coverage-threshold')?.addEventListener('input', updateComponentCoverageSummary);

// ── Auto-save ────────────────────────────────────────────────────────────────
// Every settings card except Change Password and API Keys (both security-
// sensitive, explicit-submit flows) saves automatically as the user edits it.
// A save sends only the fields of the changed section, so it cannot undo a
// change that another tab made in a different one.

// settingsPayload returns the fields of one data-settings-autosave group.
function settingsPayload(group) {
  switch (group) {
    case 'lang':
      return {
        primary_lang:     document.getElementById('primary-lang')?.value   || 'en',
        secondary_lang:   document.getElementById('secondary-lang')?.value || '',
        show_traditional: !!(document.getElementById('show-traditional')?.checked),
      };
    case 'mode':        return buildModePayload();
    case 'cycle':       return buildCyclePayload();
    case 'random-mode': return buildRandomModePayload();
    case 'daily':       return buildDailyPayload();
    case 'accept-mode':
      return {
        accept_correct_mode: (document.querySelector('input[name="accept-correct-mode"]:checked') || {}).value || 'typo',
      };
    case 'gamification':
      return {
        gamification_enabled:   !!(document.getElementById('gamification-enabled')?.checked),
        gamification_frequency: parseInt(document.getElementById('gamification-frequency')?.value || '5', 10),
        game_mode_mismatch:      !!(document.getElementById('game-mode-mismatch')?.checked),
        game_mode_newest:        !!(document.getElementById('game-mode-newest')?.checked),
        game_mode_hardest:       !!(document.getElementById('game-mode-hardest')?.checked),
        game_mode_last_mistakes: !!(document.getElementById('game-mode-last-mistakes')?.checked),
        gamification_hide_pinyin_from_bucket: document.getElementById('gamification-hide-pinyin-bucket')?.value || '70-84',
        match_game_pinyin_reveal: document.getElementById('match-game-pinyin-reveal')?.value || 'always',
        match_game_sm2_update: document.getElementById('match-game-sm2-update')?.value || 'always',
        match_game_show_summary: document.getElementById('match-game-show-summary')?.checked !== false,
      };
    case 'component-threshold':
      return { component_coverage_threshold: parseFloat(document.getElementById('component-coverage-threshold')?.value || '0') };
    case 'audio':
      return { autoplay_always: !!(document.getElementById('autoplay-always')?.checked) };
    case 'keyboard':
      return {
        autofocus_desktop: !!(document.getElementById('autofocus-desktop')?.checked),
        autofocus_mobile:  !!(document.getElementById('autofocus-mobile')?.checked),
      };
    case 'subwords':
      return { auto_subwords: !!(document.getElementById('auto-subwords')?.checked) };
  }
}

// Pure: checks the payload of `group` before the save.
function localValidationError(group, payload) {
  if (group === 'lang' && payload.secondary_lang !== '' && payload.primary_lang === payload.secondary_lang) {
    return t('settings.primarySecondaryDiffer');
  }
  if (group === 'daily' && (!payload.max_new_words_per_day || payload.max_new_words_per_day < 1)) {
    return t('settings.newWordsPerDayMin');
  }
  if (group === 'gamification' && (!payload.gamification_frequency || payload.gamification_frequency < 1 || payload.gamification_frequency > 1440)) {
    return t('settings.frequencyRange');
  }
  if (group === 'component-threshold' && (isNaN(payload.component_coverage_threshold) || payload.component_coverage_threshold < 0 || payload.component_coverage_threshold > 100)) {
    return t('settings.thresholdRange');
  }
  return null;
}

const autoSaveTimers = {};
// An older save that reaches the server last would undo a newer save of the
// same section. Saves run one after the other, and each one reads the form
// when it starts.
let autoSaveChain = Promise.resolve();

function scheduleAutoSave(group) {
  clearTimeout(autoSaveTimers[group]);
  autoSaveTimers[group] = setTimeout(() => {
    autoSaveChain = autoSaveChain.then(() => autoSaveSettings(group));
  }, 400);
}

async function autoSaveSettings(group) {
  const payload = settingsPayload(group);

  const localErr = localValidationError(group, payload);
  if (localErr) {
    showToastError(localErr);
    return;
  }

  try {
    const res = await fetch('/api/settings', {
      method: 'PATCH',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(payload),
      signal: timeoutSignal(),
    });
    if (!res.ok) {
      const d = await res.json().catch(() => ({}));
      showToastError(d.error || t('settings.saveFailed'));
      return;
    }
    showSaved(t('settings.saved'));
  } catch (e) {
    showToastError(isTimeoutError(e) ? e.message : t('settings.networkError'));
  }
}

document.querySelectorAll('[data-settings-autosave] input, [data-settings-autosave] select').forEach(el => {
  const group = el.closest('[data-settings-autosave]')?.dataset.settingsAutosave;
  if (!group) return;
  const evt = (el.tagName === 'SELECT' || el.type === 'checkbox' || el.type === 'radio') ? 'change' : 'input';
  el.addEventListener(evt, () => scheduleAutoSave(group));
});

// ── Redesign controls: steppers, reveals, radio descriptions, app language ───

// stepNumberValue returns the next value of a − value + stepper, clamped to
// [min, max] and rounded to the step's precision. Pure for unit testing.
function stepNumberValue(value, dir, min, max, step) {
  const s = step > 0 ? step : 1;
  const n = parseFloat(value);
  let next = isNaN(n) ? min + (dir > 0 ? s : 0) : n + dir * s;
  if (isNaN(n) && dir < 0) next = min;
  next = Math.min(max, Math.max(min, next));
  // Round to the step's precision so 0.1 + 0.2 style float noise never shows.
  const decimals = (String(s).split('.')[1] || '').length;
  return String(Number(next.toFixed(decimals)));
}

document.querySelectorAll('.st-step').forEach(btn => {
  btn.addEventListener('click', () => {
    const input = document.getElementById(btn.dataset.stepFor);
    if (!input || input.disabled) return;
    const min = input.min === '' ? -Infinity : parseFloat(input.min);
    const max = input.max === '' ? Infinity : parseFloat(input.max);
    const step = input.step === '' ? 1 : parseFloat(input.step);
    input.value = stepNumberValue(input.value, parseInt(btn.dataset.step, 10), min, max, step);
    input.dispatchEvent(new Event('input', { bubbles: true }));
    input.dispatchEvent(new Event('change', { bubbles: true }));
  });
});

// Rows that only matter while their parent toggle is on are revealed by it.
const SETTINGS_REVEALS = [
  ['sentence-blank-enabled', 'sentence-blank-ratio-row'],
  ['sentence-blank-enabled', 'sentence-highlight-row'],
  ['translation-ranking-enabled', 'translation-hide-unranked-row'],
];
function syncSettingsReveals() {
  for (const [toggleId, rowId] of SETTINGS_REVEALS) {
    const toggle = document.getElementById(toggleId);
    const row = document.getElementById(rowId);
    if (toggle && row) row.classList.toggle('hidden', !toggle.checked);
  }
}
for (const [toggleId] of SETTINGS_REVEALS) {
  document.getElementById(toggleId)?.addEventListener('change', syncSettingsReveals);
}

// Segmented radio groups show the description of the selected option below.
function syncRadioDescriptions() {
  document.querySelectorAll('[data-radio-desc]').forEach(el => {
    const checked = document.querySelector(`input[name="${el.dataset.radioDesc}"]:checked`);
    const key = checked && checked.dataset.descKey;
    el.textContent = key ? t(key).replace(/^\s*[—-]\s*/, '') : '';
  });
}
document.querySelectorAll('input[type="radio"][data-desc-key]').forEach(el => {
  el.addEventListener('change', syncRadioDescriptions);
});

// Change password is folded behind a button.
document.getElementById('pw-toggle')?.addEventListener('click', e => {
  const form = document.getElementById('pw-form');
  const open = form.classList.contains('hidden');
  form.classList.toggle('hidden', !open);
  e.currentTarget.setAttribute('aria-expanded', String(open));
  if (open) document.getElementById('pw-current')?.focus();
});

// /settings#change-password (from the leaked-password warning at login)
// opens the password form.
if (location.hash === '#change-password') document.getElementById('pw-toggle')?.click();

// App language (Settings → Languages): stored on the server via changeUILang.
function syncUILangButtons() {
  document.querySelectorAll('[data-ui-lang]').forEach(b => {
    b.setAttribute('aria-pressed', String(b.dataset.uiLang === getUILang()));
  });
}
document.querySelectorAll('[data-ui-lang]').forEach(b => {
  b.addEventListener('click', async () => {
    if (b.dataset.uiLang === getUILang()) return;
    try {
      await changeUILang(b.dataset.uiLang);
      showSaved(t('settings.saved'));
    } catch {
      showToastError(t('settings.saveFailed'));
    }
    syncUILangButtons();
  });
});

// The section index highlights the section currently in view.
(function initSettingsIndex() {
  const links = document.querySelectorAll('.st-index-link');
  if (!links.length || !('IntersectionObserver' in window)) return;
  const byId = {};
  links.forEach(a => { byId[a.getAttribute('href').slice(1)] = a; });
  const obs = new IntersectionObserver(entries => {
    for (const e of entries) {
      if (!e.isIntersecting) continue;
      links.forEach(a => a.classList.remove('is-active'));
      const a = byId[e.target.id];
      if (a) a.classList.add('is-active');
    }
  }, { rootMargin: '-10% 0px -80% 0px' });
  Object.keys(byId).forEach(id => { const el = document.getElementById(id); if (el) obs.observe(el); });
})();

// Mobile section-jump dropdown: populated from the chips nav so i18n stays in one place.
(function initJumpSelect() {
  const sel = document.getElementById('settings-jump');
  if (!sel) return;
  function build() {
    const prev = sel.value;
    sel.innerHTML = '';
    const placeholder = document.createElement('option');
    placeholder.value = '';
    placeholder.textContent = '— Jump to section —';
    sel.appendChild(placeholder);
    document.querySelectorAll('#settings-chips .st-chip').forEach(a => {
      const o = document.createElement('option');
      o.value = a.getAttribute('href').slice(1);
      o.textContent = a.textContent.trim();
      sel.appendChild(o);
    });
    if (prev) sel.value = prev;
  }
  build();
  sel.addEventListener('change', () => {
    const el = document.getElementById(sel.value);
    if (el) el.scrollIntoView({ behavior: 'smooth' });
    sel.value = '';
  });
  document.addEventListener('langchange', build);
})();

document.addEventListener('langchange', () => { syncUILangButtons(); syncRadioDescriptions(); });
syncUILangButtons();
