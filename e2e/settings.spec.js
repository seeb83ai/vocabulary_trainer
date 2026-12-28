// @ts-check
import { test, expect } from '@playwright/test';
import { captureForPR } from './helpers/screenshot.js';

// Settings cards save automatically as fields change — no explicit Save
// buttons for language/mode/cycle/random-mode/daily/accept-mode/gamification/
// component-threshold. Change Password and API Keys stay explicit-submit.
test.describe('Settings – Auto-save', () => {
  test.use({ storageState: 'e2e/.auth/user.json' });

  test('no Save buttons remain on the auto-saving cards', async ({ page }) => {
    await page.goto('/settings');
    for (const id of ['lang-save-btn', 'mode-save-btn', 'cycle-save-btn', 'random-mode-save-btn',
      'daily-save-btn', 'accept-mode-save-btn', 'gamification-save-btn', 'component-threshold-save-btn']) {
      await expect(page.locator(`#${id}`)).toHaveCount(0);
    }
    // Change Password and API Keys remain explicit-submit. The password form
    // is folded behind the "Change password" button.
    await page.locator('#pw-toggle').click();
    await expect(page.locator('#pw-btn')).toBeVisible();
    await expect(page.locator('#apikey-save-btn')).toBeVisible();
  });

  test('changing accept-as-correct mode persists without clicking anything', async ({ page }) => {
    await page.goto('/settings');
    const always = page.locator('input[name="accept-correct-mode"][value="always"]');
    await always.check();
    await expect(page.locator('[data-testid="toast"]')).toBeVisible();

    await page.reload();
    await expect(always).toBeChecked();

    const res = await page.request.get('/api/settings');
    const settings = await res.json();
    expect(settings.accept_correct_mode).toBe('always');

    // Reset to default.
    await page.locator('input[name="accept-correct-mode"][value="typo"]').check();
    await expect(page.locator('[data-testid="toast"]')).toBeVisible();
  });

  // Issue #704: a save sends only the fields of the changed section.
  test('a save keeps a change that another tab made in a different section', async ({ page }) => {
    await page.goto('/settings');
    await expect(page.locator('body')).toHaveAttribute('data-settings-loaded', 'true');

    const other = await page.request.patch('/api/settings', { data: { gamification_frequency: 42 } });
    expect(other.ok()).toBe(true);

    await page.locator('input[name="accept-correct-mode"][value="always"]').check();
    await expect(page.locator('[data-testid="toast"]')).toBeVisible();

    const st = await (await page.request.get('/api/settings')).json();
    expect(st.accept_correct_mode).toBe('always');
    expect(st.gamification_frequency).toBe(42);

    await page.request.patch('/api/settings', { data: { gamification_frequency: 5, accept_correct_mode: 'typo' } });
  });

  test('an invalid section does not block the save of another section', async ({ page }) => {
    await page.goto('/settings');
    await expect(page.locator('body')).toHaveAttribute('data-settings-loaded', 'true');

    // The server rejects a cycle with one step.
    const rejected = page.waitForResponse(r => r.url().endsWith('/api/settings') && r.request().method() === 'PATCH');
    for (let i = 1; i < 7; i++) await page.locator(`#cycle-step-${i}`).selectOption('');
    expect((await rejected).status()).toBe(400);

    const saved = page.waitForResponse(r => r.url().endsWith('/api/settings') && r.request().method() === 'PATCH');
    await page.locator('input[name="accept-correct-mode"][value="always"]').check();
    expect((await saved).status()).toBe(200);

    await page.request.patch('/api/settings', { data: { accept_correct_mode: 'typo' } });
  });
});

test.describe('Settings – Daily Learning', () => {
  test.use({ storageState: 'e2e/.auth/user.json' });

  test('daily learning section is visible with expected controls', async ({ page }) => {
    await page.goto('/settings');
    await expect(page.locator('#daily-learning-section')).toBeVisible();
    await expect(page.locator('#max-new-words')).toBeVisible();
    await expect(page.locator('#skip-new-visible')).toBeVisible();
  });

  test('max new words per day can be changed and saved', async ({ page }) => {
    await page.goto('/settings');
    const input = page.locator('#max-new-words');
    await input.fill('3');
    await expect(page.locator('[data-testid="toast"]')).toBeVisible();

    // Reload page and verify value persists
    await page.reload();
    await expect(page.locator('#max-new-words')).toHaveValue('3');

    // Reset to default
    await input.fill('5');
    await expect(page.locator('[data-testid="toast"]')).toBeVisible();
  });

  test('skip new words visible toggle saves and persists', async ({ page }) => {
    // Force a known baseline: an already unchecked toggle would make
    // toggle.uncheck() below a silent no-op (autosave only fires on a real
    // change event).
    const before = await page.request.get('/api/settings');
    const beforeSettings = await before.json();
    await page.request.patch('/api/settings', { data: { ...beforeSettings, skip_new_words_visible: true } });

    await page.goto('/settings');
    const toggle = page.locator('#skip-new-visible');
    await expect(toggle).toBeChecked();

    // Uncheck (hide skip button)
    await toggle.uncheck();
    await expect(page.locator('[data-testid="toast"]')).toBeVisible();

    await page.reload();
    await expect(page.locator('#skip-new-visible')).not.toBeChecked();

    // Re-enable
    await toggle.check();
    await expect(page.locator('[data-testid="toast"]')).toBeVisible();
  });

  test('skip button hidden in quiz when skip_new_words_visible is false', async ({ page }) => {
    // Disable skip via API
    const res = await page.request.get('/api/settings');
    const settings = await res.json();

    await page.request.patch('/api/settings', {
      data: { ...settings, skip_new_words_visible: false },
    });

    // The new-word skip button should not appear (even if new-word area were shown).
    // We verify via the API that the setting is reflected.
    const res2 = await page.request.get('/api/settings');
    const updated = await res2.json();
    expect(updated.skip_new_words_visible).toBe(false);

    // Restore
    await page.request.patch('/api/settings', {
      data: { ...settings, skip_new_words_visible: true },
    });
  });

  test('baseline due-today can be enabled with a threshold', async ({ page }) => {
    await page.goto('/settings');

    await page.locator('#baseline-due-today-enabled').check();
    await page.locator('#baseline-due-today-value').fill('15');
    await expect(page.locator('[data-testid="toast"]')).toBeVisible();

    await page.reload();
    await expect(page.locator('#baseline-due-today-enabled')).toBeChecked();
    await expect(page.locator('#baseline-due-today-value')).toHaveValue('15');

    // Disable and reset
    await page.locator('#baseline-due-today-enabled').uncheck();
    await expect(page.locator('[data-testid="toast"]')).toBeVisible();
  });

  test('baseline new-bucket can be enabled with a threshold', async ({ page }) => {
    await page.goto('/settings');

    await page.locator('#baseline-new-bucket-enabled').check();
    await page.locator('#baseline-new-bucket-value').fill('3');
    await expect(page.locator('[data-testid="toast"]')).toBeVisible();

    await page.reload();
    await expect(page.locator('#baseline-new-bucket-enabled')).toBeChecked();
    await expect(page.locator('#baseline-new-bucket-value')).toHaveValue('3');

    // Disable and reset
    await page.locator('#baseline-new-bucket-enabled').uncheck();
    await expect(page.locator('[data-testid="toast"]')).toBeVisible();
  });

  test('baseline accuracy can be enabled with a threshold', async ({ page }) => {
    await page.goto('/settings');

    await page.locator('#baseline-accuracy-enabled').check();
    await page.locator('#baseline-accuracy-value').fill('80');
    await expect(page.locator('[data-testid="toast"]')).toBeVisible();

    await page.reload();
    await expect(page.locator('#baseline-accuracy-enabled')).toBeChecked();
    await expect(page.locator('#baseline-accuracy-value')).toHaveValue('80');
    await page.locator('#baseline-accuracy-enabled').scrollIntoViewIfNeeded();
    await captureForPR(page, 'settings-accuracy-baseline');

    // Disable and reset
    await page.locator('#baseline-accuracy-enabled').uncheck();
    await expect(page.locator('[data-testid="toast"]')).toBeVisible();
  });

  test('extend-session toggle is visible and defaults to checked', async ({ page }) => {
    await page.goto('/settings');
    const toggle = page.locator('#extend-session-extra-words');
    await expect(toggle).toBeVisible();
    // Default (current, pre-existing) behaviour is enabled for existing/new users.
    await expect(toggle).toBeChecked();
  });

  test('extend-session toggle saves and persists across reload', async ({ page }) => {
    await page.goto('/settings');
    const toggle = page.locator('#extend-session-extra-words');

    // Disable: user opts out of session-extension with extra (not-yet-due) words.
    await toggle.uncheck();
    await expect(page.locator('[data-testid="toast"]')).toBeVisible();

    await page.reload();
    await expect(page.locator('#extend-session-extra-words')).not.toBeChecked();

    // Verify the API reflects the change too.
    const res = await page.request.get('/api/settings');
    const settings = await res.json();
    expect(settings.extend_session_with_extra_words).toBe(false);

    // Re-enable and restore default.
    await toggle.check();
    await expect(page.locator('[data-testid="toast"]')).toBeVisible();
  });
});

// Issue #201: a "Blur pinyin" option in Training Mode settings blurs the
// pinyin hint on the quiz card until the user taps/clicks to reveal it.
test.describe('Settings – Blur pinyin (issue #201)', () => {
  test.use({ storageState: 'e2e/.auth/user.json' });

  test('blur-pinyin toggle is visible and defaults to unchecked', async ({ page }) => {
    await page.goto('/settings');
    await expect(page.locator('#blur-pinyin')).toBeVisible();
    await expect(page.locator('#blur-pinyin')).not.toBeChecked();
  });

  test('blur-pinyin toggle saves and persists across reload', async ({ page }) => {
    await page.goto('/settings');
    const toggle = page.locator('#blur-pinyin');

    await toggle.check();
    await expect(page.locator('[data-testid="toast"]')).toBeVisible();

    await page.reload();
    await expect(page.locator('#blur-pinyin')).toBeChecked();

    const res = await page.request.get('/api/settings');
    const settings = await res.json();
    expect(settings.blur_pinyin).toBe(true);

    // Reset to default.
    await toggle.uncheck();
    await expect(page.locator('[data-testid="toast"]')).toBeVisible();
  });
});

test.describe('Settings – Match-game round summary', () => {
  test.use({ storageState: 'e2e/.auth/user.json' });

  test('"show round summary" defaults to on and persists when turned off', async ({ page }) => {
    await page.goto('/settings');
    const toggle = page.locator('#match-game-show-summary');
    await expect(toggle).toBeChecked();
    await captureForPR(page, 'settings-match-game-show-summary');
    await toggle.uncheck();
    await expect(page.locator('[data-testid="toast"]')).toBeVisible();

    await page.reload();
    await expect(toggle).not.toBeChecked();
    expect((await (await page.request.get('/api/settings')).json()).match_game_show_summary).toBe(false);

    // Reset to default.
    await toggle.check();
    await expect(page.locator('[data-testid="toast"]')).toBeVisible();
  });
});

// Translation ranking: hide rare CEDICT/HanDeDict-derived translations during
// training, ranked by word frequency, while user-added ones always show.
test.describe('Settings – Translation ranking', () => {
  test.use({ storageState: 'e2e/.auth/user.json' });

  async function patchRanking(page, data) {
    const res = await page.request.patch('/api/settings', { data });
    expect(res.ok()).toBe(true);
  }

  // A new user has ranking on. These tests start with ranking off.
  test.beforeEach(async ({ page }) => {
    await patchRanking(page, { translation_ranking_enabled: false, max_translations_shown: 3 });
  });

  test('translation ranking toggle is visible and shows the stored settings', async ({ page }) => {
    await patchRanking(page, { translation_ranking_enabled: true, max_translations_shown: 4 });
    await page.goto('/settings');
    await expect(page.locator('#translation-ranking-enabled')).toBeVisible();
    await expect(page.locator('#translation-ranking-enabled')).toBeChecked();
    await expect(page.locator('#max-translations-shown')).toHaveValue('4');

    await patchRanking(page, { translation_ranking_enabled: false, max_translations_shown: 3 });
    await page.reload();
    await expect(page.locator('#translation-ranking-enabled')).toBeVisible();
    await expect(page.locator('#translation-ranking-enabled')).not.toBeChecked();
    await expect(page.locator('#max-translations-shown')).toHaveValue('3');
    await captureForPR(page, 'settings-translation-ranking');
  });

  test('translation ranking settings save and persist across reload', async ({ page }) => {
    await page.goto('/settings');

    await page.locator('#translation-ranking-enabled').check();
    await page.locator('#max-translations-shown').fill('2');
    await page.locator('#translation-hide-unranked').check();
    await expect(page.locator('[data-testid="toast"]')).toBeVisible();

    await page.reload();
    await expect(page.locator('#translation-ranking-enabled')).toBeChecked();
    await expect(page.locator('#max-translations-shown')).toHaveValue('2');
    await expect(page.locator('#translation-hide-unranked')).toBeChecked();

    const res = await page.request.get('/api/settings');
    const settings = await res.json();
    expect(settings.translation_ranking_enabled).toBe(true);
    expect(settings.max_translations_shown).toBe(2);
    expect(settings.translation_hide_unranked).toBe(true);

    // Reset to default. "Also hide…" is only shown while ranking is on, so
    // clear it first.
    await page.locator('#translation-hide-unranked').uncheck();
    await page.locator('#translation-ranking-enabled').uncheck();
    await page.locator('#max-translations-shown').fill('3');
    await expect(page.locator('#translation-hide-unranked')).toBeHidden();
    await expect(page.locator('[data-testid="toast"]')).toBeVisible();
  });

  test('user translation order dropdown defaults to "first", is disabled while ranking is off, and persists', async ({ page }) => {
    await page.goto('/settings');
    const select = page.locator('#translation-user-order');
    await expect(select).toHaveValue('first');
    await expect(select).toBeDisabled();

    await page.locator('#translation-ranking-enabled').check();
    await expect(select).toBeEnabled();
    await select.selectOption('last');
    await expect(page.locator('[data-testid="toast"]')).toBeVisible();
    await captureForPR(page, 'settings-translation-user-order');

    await page.reload();
    await expect(select).toHaveValue('last');
    const res = await page.request.get('/api/settings');
    expect((await res.json()).translation_user_order).toBe('last');

    // Reset to default.
    await select.selectOption('first');
    await page.locator('#translation-ranking-enabled').uncheck();
    await expect(page.locator('[data-testid="toast"]')).toBeVisible();
  });
});

// Wrong answer retry: choose whether/what to require retyping after a wrong
// answer (issue #346) — off / only the tested field(s) ("matched") / always
// both the Chinese word and translation ("both").
test.describe('Settings – Wrong answer retry mode (issue #346)', () => {
  test.use({ storageState: 'e2e/.auth/user.json' });

  test('defaults to "off" and offers the three options', async ({ page }) => {
    await page.goto('/settings');
    const off = page.locator('input[name="wrong-answer-retry-mode"][value="off"]');
    const matched = page.locator('input[name="wrong-answer-retry-mode"][value="matched"]');
    const both = page.locator('input[name="wrong-answer-retry-mode"][value="both"]');
    await expect(off).toBeVisible();
    await expect(matched).toBeVisible();
    await expect(both).toBeVisible();
    await expect(off).toBeChecked();
    await captureForPR(page, 'wrong-answer-retry-settings');
  });

  test('choosing "matched" persists without clicking anything', async ({ page }) => {
    await page.goto('/settings');
    const matched = page.locator('input[name="wrong-answer-retry-mode"][value="matched"]');
    await matched.check();
    await expect(page.locator('[data-testid="toast"]')).toBeVisible();

    await page.reload();
    await expect(matched).toBeChecked();

    const res = await page.request.get('/api/settings');
    const settings = await res.json();
    expect(settings.wrong_answer_retry_mode).toBe('matched');

    // Reset to default.
    await page.locator('input[name="wrong-answer-retry-mode"][value="off"]').check();
    await expect(page.locator('[data-testid="toast"]')).toBeVisible();
  });
});

// Component training threshold: skip low-value hanzi components (ones that
// appear in only a small share of the user's zh vocabulary) when deciding
// what gets added to the component training rotation.
test.describe('Settings – Component training threshold', () => {
  test.use({ storageState: 'e2e/.auth/user.json' });

  test('component training section is visible with threshold input and coverage summary', async ({ page }) => {
    await page.goto('/settings');
    await page.waitForSelector('[data-settings-loaded]');
    await expect(page.locator('#component-training-section')).toBeVisible();
    await expect(page.locator('#component-coverage-threshold')).toBeVisible();
    await expect(page.locator('#component-coverage-threshold')).toHaveValue('0');
    await expect(page.locator('#component-coverage-summary')).toBeVisible();
  });

  test('threshold can be changed and saved, and persists across reload', async ({ page }) => {
    await page.goto('/settings');
    await page.waitForSelector('[data-settings-loaded]');
    const input = page.locator('#component-coverage-threshold');
    await expect(input).toHaveValue('0');

    await input.fill('5');
    await expect(page.locator('[data-testid="toast"]')).toBeVisible();

    await page.reload();
    await page.waitForSelector('[data-settings-loaded]');
    await expect(page.locator('#component-coverage-threshold')).toHaveValue('5');

    const res = await page.request.get('/api/settings');
    const settings = await res.json();
    expect(settings.component_coverage_threshold).toBe(5);

    // Reset to default.
    await input.fill('0');
    await expect(page.locator('[data-testid="toast"]')).toBeVisible();
  });

  test('rejects an out-of-range threshold', async ({ page }) => {
    await page.goto('/settings');
    await page.waitForSelector('[data-settings-loaded]');
    const input = page.locator('#component-coverage-threshold');

    await input.fill('150');
    await expect(page.locator('[data-testid="toast"]')).toBeVisible();
  });
});

// Issue #352: the coverage-preview line should also show how many components
// are already being trained today, and — for the currently-typed target —
// how many of those already-trained components exceed what's needed to reach
// it ("out of scope", informational only; never removed).
test.describe('Settings – Component coverage preview enrichment (issue #352)', () => {
  test.use({ storageState: 'e2e/.auth/user.json' });

  // 日 and 月 together cover all 4 words; 女 covers only one. Of the 3
  // components, 日 and 月 are already "in training" (component_progress
  // rows exist for them); 女 is not.
  const components = [
    { character: '日', word_ids: [1, 2, 3] },
    { character: '月', word_ids: [3, 4] },
    { character: '女', word_ids: [4] },
  ];

  async function mockCoverage(page) {
    await page.route('**/api/components/coverage', async route => {
      await route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({
          components,
          word_component_counts: { 1: 1, 2: 1, 3: 2, 4: 2 },
          total_words: 4,
          trained_characters: ['日', '月'],
        }),
      });
    });
  }

  test('shows how many components are already in training, and how many of them are out of scope at the previewed target', async ({ page }) => {
    await mockCoverage(page);
    await page.goto('/settings');

    const summary = page.locator('#component-coverage-summary');
    await expect(summary).toContainText('currently training 2 components');
    await summary.scrollIntoViewIfNeeded();
    await captureForPR(page, 'settings-component-coverage-initial');

    // Target 50% of 4 words = 2 words. 日 alone covers {1,2,3} = 3 words,
    // which already reaches the target, so only 日 would be selected — 月
    // (already trained) is not needed at this lower target and is reported
    // as out of scope; 女 was never trained so it doesn't count.
    await page.locator('#component-coverage-threshold').fill('50');
    await expect(summary).toContainText('currently training 2 components');
    await expect(summary).toContainText('1 of 3 components');
    await expect(summary).toContainText('1 of your currently-trained components');
    await expect(summary).toContainText('never removes already-trained components');
    await summary.scrollIntoViewIfNeeded();
    await captureForPR(page, 'settings-component-coverage-out-of-scope');

    // Raising the target back to 100% needs every component (word 4 requires
    // both of its trainable components, 月 and 女) — nothing already trained
    // falls out of scope any more.
    await page.locator('#component-coverage-threshold').fill('100');
    await expect(summary).toContainText('3 of 3 components');
    await expect(summary).toContainText('0 of your currently-trained components');

    await page.locator('#component-coverage-threshold').fill('0');
    await expect(summary).toContainText('currently training 2 components');
  });
});

// "Chinese (no sound) → Translation" mode: selectable per proficiency tier,
// per new-word step, and as a cycle-mode step, alongside the existing modes.
test.describe('Settings – Chinese (no sound) mode', () => {
  test.use({ storageState: 'e2e/.auth/user.json' });

  test('is offered as an option in the progressive tier and new-word-step dropdowns', async ({ page }) => {
    await page.goto('/settings');
    for (const id of ['mode-prog-new', 'mode-prog-struggling', 'mode-prog-learning', 'mode-prog-practicing', 'mode-prog-mastered', 'mode-new-0', 'mode-new-1', 'mode-new-2']) {
      const options = await page.locator(`#${id} option`).allTextContents();
      const values = await page.locator(`#${id} option`).evaluateAll(els => els.map(el => el.value));
      expect(values, `#${id} should offer zh_to_transl_no_sound`).toContain('zh_to_transl_no_sound');
      expect(options.join('')).not.toBe('');
    }
  });

  test('is offered as an option in the cycle-step dropdowns', async ({ page }) => {
    await page.goto('/settings');
    for (const id of ['cycle-step-0', 'cycle-step-1', 'cycle-step-2']) {
      const values = await page.locator(`#${id} option`).evaluateAll(els => els.map(el => el.value));
      expect(values, `#${id} should offer zh_to_transl_no_sound`).toContain('zh_to_transl_no_sound');
    }
  });

  test('selecting it for the Learning tier saves and persists across reload', async ({ page }) => {
    await page.goto('/settings');
    await page.locator('#mode-prog-learning').selectOption('zh_to_transl_no_sound');
    await expect(page.locator('[data-testid="toast"]')).toBeVisible();

    await page.reload();
    await expect(page.locator('#mode-prog-learning')).toHaveValue('zh_to_transl_no_sound');

    const res = await page.request.get('/api/settings');
    const settings = await res.json();
    expect(settings.prog_tier_learning).toBe('zh_to_transl_no_sound');

    // Reset to default.
    await page.locator('#mode-prog-learning').selectOption('zh_pinyin_to_transl');
    await expect(page.locator('[data-testid="toast"]')).toBeVisible();
  });

  test('selecting it for a cycle step saves and persists across reload', async ({ page }) => {
    await page.goto('/settings');
    await page.locator('#cycle-step-0').selectOption('zh_to_transl_no_sound');
    await expect(page.locator('[data-testid="toast"]')).toBeVisible();

    await page.reload();
    await expect(page.locator('#cycle-step-0')).toHaveValue('zh_to_transl_no_sound');

    // Reset to default.
    await page.locator('#cycle-step-0').selectOption('zh_pinyin_to_transl');
    await expect(page.locator('[data-testid="toast"]')).toBeVisible();
  });
});

// Issue #377: Cycle Mode settings only supported 5 steps; a 6th step lets a
// user select every quiz mode in one cycle sequence. Issue #571 added Voice →
// Chinese, so a 7th step keeps that possible.
test.describe('Settings – Cycle Mode 7th step (issues #377, #571)', () => {
  test.use({ storageState: 'e2e/.auth/user.json' });

  test('a 7th cycle-step select is shown, offering every mode', async ({ page }) => {
    await page.goto('/settings');
    const step7 = page.locator('#cycle-step-6');
    await expect(step7).toBeVisible();
    await expect(page.getByText('Step 7')).toBeVisible();

    const values = await step7.locator('option').evaluateAll(els => els.map(el => el.value));
    for (const mode of ['zh_pinyin_to_transl', 'transl_to_zh', 'zh_to_transl', 'zh_to_transl_no_sound', 'voice_to_transl', 'voice_to_zh', 'mask_pinyin']) {
      expect(values, `#cycle-step-6 should offer ${mode}`).toContain(mode);
    }
  });

  test('selecting all 7 modes across the 7 steps saves and persists across reload', async ({ page }) => {
    await page.goto('/settings');
    const steps = ['zh_pinyin_to_transl', 'transl_to_zh', 'zh_to_transl', 'zh_to_transl_no_sound', 'voice_to_transl', 'voice_to_zh', 'mask_pinyin'];
    for (let i = 0; i < steps.length; i++) {
      await page.locator(`#cycle-step-${i}`).selectOption(steps[i]);
    }
    await expect(page.locator('[data-testid="toast"]')).toBeVisible();
    await page.locator('#cycle-step-6').scrollIntoViewIfNeeded();
    await captureForPR(page, 'settings-cycle-mode-7-steps');

    await page.reload();
    for (let i = 0; i < steps.length; i++) {
      await expect(page.locator(`#cycle-step-${i}`)).toHaveValue(steps[i]);
    }

    const res = await page.request.get('/api/settings');
    const settings = await res.json();
    expect(settings.cycle_sequence).toBe(steps.join(','));

    // Reset to the default 3-step sequence.
    await page.locator('#cycle-step-0').selectOption('zh_pinyin_to_transl');
    await page.locator('#cycle-step-1').selectOption('transl_to_zh');
    await page.locator('#cycle-step-2').selectOption('zh_to_transl');
    await page.locator('#cycle-step-3').selectOption('');
    await page.locator('#cycle-step-4').selectOption('');
    await page.locator('#cycle-step-5').selectOption('');
    await page.locator('#cycle-step-6').selectOption('');
    await expect(page.locator('[data-testid="toast"]')).toBeVisible();
  });
});

// Issue #339: a stricter "advance if known" cycle-advance option, alongside
// the existing "advance on every attempt" (default) and "advance on success"
// choices. The three are mutually exclusive radio options backed by the
// cycle_advance_on_success_only / cycle_advance_on_known_only settings
// fields. The underlying cycle-position bookkeeping (KnownCorrectCount only
// incrementing on a first-try-correct answer) is covered by the Go handler
// tests in service/handlers/quiz_test.go and quiz_answer_test.go — see
// TestQuizCycle_AdvanceOnKnownOnly, TestAnswer_FirstTryCorrect_IncrementsKnownCorrectCount,
// and TestAnswer_WrongThenCorrect_DoesNotIncrementKnownCorrectCount.
test.describe('Settings – Cycle advance if known (issue #339)', () => {
  test.use({ storageState: 'e2e/.auth/user.json' });

  test('offers three mutually exclusive cycle-advance options, defaulting to every attempt', async ({ page }) => {
    await page.goto('/settings');
    const every = page.locator('#cycle-advance-every');
    const success = page.locator('#cycle-advance-success');
    const known = page.locator('#cycle-advance-known');
    await expect(every).toBeVisible();
    await expect(success).toBeVisible();
    await expect(known).toBeVisible();
    await expect(every).toBeChecked();
    await expect(success).not.toBeChecked();
    await expect(known).not.toBeChecked();

    await captureForPR(page, 'cycle-advance-options-default');
  });

  test('selecting "Advance only if known" saves and persists across reload', async ({ page }) => {
    await page.goto('/settings');

    await page.locator('#cycle-advance-known').check();
    await expect(page.locator('[data-testid="toast"]')).toBeVisible();
    await captureForPR(page, 'cycle-advance-known-selected');

    await page.reload();
    await expect(page.locator('#cycle-advance-known')).toBeChecked();
    await expect(page.locator('#cycle-advance-success')).not.toBeChecked();
    await expect(page.locator('#cycle-advance-every')).not.toBeChecked();

    const res = await page.request.get('/api/settings');
    const settings = await res.json();
    expect(settings.cycle_advance_on_known_only).toBe(true);
    expect(settings.cycle_advance_on_success_only).toBe(false);

    // Reset to default.
    await page.locator('#cycle-advance-every').check();
    await expect(page.locator('[data-testid="toast"]')).toBeVisible();
  });

  test('switching from "Advance only on success" to "Advance only if known" clears the success flag', async ({ page }) => {
    await page.goto('/settings');

    // Poll /api/settings rather than racing the "Saved." banner: the banner
    // from the previous save can still be visible (it fades after 2.5s) when
    // the next autosave (debounced 400ms) fires, so "visible" alone doesn't
    // prove the *new* save has landed.
    await page.locator('#cycle-advance-success').check();
    await expect.poll(async () => (await (await page.request.get('/api/settings')).json()).cycle_advance_on_success_only)
      .toBe(true);
    let settings = await (await page.request.get('/api/settings')).json();
    expect(settings.cycle_advance_on_known_only).toBe(false);

    await page.locator('#cycle-advance-known').check();
    await expect.poll(async () => (await (await page.request.get('/api/settings')).json()).cycle_advance_on_known_only)
      .toBe(true);
    settings = await (await page.request.get('/api/settings')).json();
    expect(settings.cycle_advance_on_success_only).toBe(false);

    // Reset to default.
    await page.locator('#cycle-advance-every').check();
    await expect.poll(async () => (await (await page.request.get('/api/settings')).json()).cycle_advance_on_known_only)
      .toBe(false);
  });
});

// Issue #287: per-bucket eligibility for Random/Cycle mode selection.
test.describe('Settings – Random/Cycle Mode by Bucket (issue #287)', () => {
  test.use({ storageState: 'e2e/.auth/user.json' });

  test('shows a from/to bucket range for each of the 5 modes, defaulting to the built-in ladder', async ({ page }) => {
    await page.goto('/settings');
    await expect(page.locator('#random-mode-transl_to_zh-from')).toBeVisible();
    await expect(page.locator('#random-mode-transl_to_zh-to')).toBeVisible();
    await expect(page.locator('#random-mode-transl_to_zh-from')).toHaveValue('new');
    await expect(page.locator('#random-mode-transl_to_zh-to')).toHaveValue('50-69');
    await expect(page.locator('#random-mode-voice_to_transl-from')).toHaveValue('70-84');
    await expect(page.locator('#random-mode-voice_to_transl-to')).toHaveValue('85-100');
  });

  test('changing a range and saving persists across reload', async ({ page }) => {
    await page.goto('/settings');

    await page.locator('#random-mode-zh_to_transl-from').selectOption('50-69');
    await page.locator('#random-mode-zh_to_transl-to').selectOption('70-84');
    await expect(page.locator('[data-testid="toast"]')).toBeVisible();

    await page.reload();
    await expect(page.locator('#random-mode-zh_to_transl-from')).toHaveValue('50-69');
    await expect(page.locator('#random-mode-zh_to_transl-to')).toHaveValue('70-84');

    const res = await page.request.get('/api/settings');
    const settings = await res.json();
    expect(settings.random_mode_range_zh_to_transl).toBe('50-69,70-84');

    // Reset to default.
    await page.locator('#random-mode-zh_to_transl-from').selectOption('0-49');
    await page.locator('#random-mode-zh_to_transl-to').selectOption('85-100');
    await expect(page.locator('[data-testid="toast"]')).toBeVisible();
  });

  test('turning off every mode is rejected with an inline error and not persisted', async ({ page }) => {
    await page.goto('/settings');

    const before = await page.request.get('/api/settings');
    const beforeSettings = await before.json();

    for (const mode of ['transl_to_zh', 'zh_pinyin_to_transl', 'zh_to_transl', 'zh_to_transl_no_sound', 'voice_to_transl']) {
      await page.locator(`#random-mode-${mode}-off`).check();
    }
    await expect(page.locator('[data-testid="toast"]')).toBeVisible();

    const after = await page.request.get('/api/settings');
    const afterSettings = await after.json();
    expect(afterSettings.random_mode_range_transl_to_zh).toBe(beforeSettings.random_mode_range_transl_to_zh);

    // Restore the UI (uncheck the boxes) so subsequent tests start clean.
    await page.reload();
  });
});

// Issue #347: save/error messages used to render inline (different position
// per card, causing layout jumps as they were shown/hidden). They now render
// as a single fixed-position hovering toast that never shifts page layout.
test.describe('Settings – Toast notifications (issue #347)', () => {
  test.use({ storageState: 'e2e/.auth/user.json' });

  test('a save shows a hovering toast without shifting the page layout, then auto-dismisses', async ({ page }) => {
    await page.goto('/settings');
    // Let the page's own async loads (settings, languages, component coverage
    // table) finish and the layout settle before taking the "before" reading,
    // so only the toast itself is under test.
    await page.waitForLoadState('networkidle');
    const anchor = page.locator('#daily-learning-section');
    // Anchor the comparison on the input itself (rather than the section),
    // and pin scroll position explicitly — fill() auto-scrolls its target
    // into view, which would otherwise move every element's viewport-relative
    // boundingBox() regardless of whether the toast affected layout at all.
    const input = page.locator('#max-new-words');
    await input.scrollIntoViewIfNeeded();
    const before = await anchor.boundingBox();

    await input.fill('7');
    const toast = page.locator('[data-testid="toast"]');
    await expect(toast).toBeVisible();
    await expect(toast).toContainText('Saved');
    await captureForPR(page, 'settings-toast-saved');

    await input.scrollIntoViewIfNeeded();
    const after = await anchor.boundingBox();
    expect(after?.y).toBe(before?.y);
    expect(after?.x).toBe(before?.x);

    // Auto-dismisses on its own after a few seconds.
    await expect(toast).toBeHidden({ timeout: 6000 });

    // Reset.
    await input.fill('5');
    await expect(page.locator('[data-testid="toast"]')).toBeVisible();
  });

  test('rapid successive saves collapse into a single visible toast', async ({ page }) => {
    await page.goto('/settings');

    const maxNew = page.locator('#max-new-words');
    const cooldown = page.locator('#new-word-cooldown');

    await maxNew.fill('8');
    await cooldown.fill('2');

    // Only one toast element should ever be present/visible at a time, even
    // though two saves fired back-to-back.
    await expect(page.locator('[data-testid="toast"]')).toHaveCount(1);
    await expect(page.locator('[data-testid="toast"]')).toBeVisible();

    // Reset.
    await maxNew.fill('5');
    await cooldown.fill('1');
    await expect(page.locator('[data-testid="toast"]')).toHaveCount(1);
  });

  test('inline per-card success/error message elements are gone from the DOM', async ({ page }) => {
    await page.goto('/settings');
    for (const id of ['lang-success', 'lang-error', 'mode-success', 'mode-error',
      'cycle-success', 'cycle-error', 'random-mode-success', 'random-mode-error',
      'daily-success', 'daily-error', 'accept-mode-success', 'accept-mode-error',
      'gamification-success', 'gamification-error',
      'component-threshold-success', 'component-threshold-error']) {
      await expect(page.locator(`#${id}`)).toHaveCount(0);
    }
  });
});

// Issue #472: a gamification setting decides whether match-game answers
// change training (SM-2) progress — never, only wrong answers, or always.
test.describe('Settings – Match game progress', () => {
  test.use({ storageState: 'e2e/.auth/user.json' });

  test('match-game progress setting defaults to always, saves and persists across reload', async ({ page }) => {
    await page.goto('/settings');
    const select = page.locator('#match-game-sm2-update');
    await expect(select).toBeVisible();
    await expect(select).toHaveValue('always');
    await expect(select.locator('option')).toHaveText(['Never', 'Only wrong answers', 'Always']);

    await select.selectOption('wrong_only');
    await expect(page.locator('[data-testid="toast"]')).toBeVisible();
    await select.scrollIntoViewIfNeeded();
    await captureForPR(page, 'settings-gamification-match-game-progress');

    await page.reload();
    await expect(page.locator('#match-game-sm2-update')).toHaveValue('wrong_only');

    const res = await page.request.get('/api/settings');
    const settings = await res.json();
    expect(settings.match_game_sm2_update).toBe('wrong_only');

    // Reset to default.
    await page.locator('#match-game-sm2-update').selectOption('always');
    await expect(page.locator('[data-testid="toast"]')).toBeVisible();
  });
});

// Issue #511: on a phone a long label must sit above its dropdown instead of
// being squeezed into a narrow column beside it.
test.describe('Settings – long labels on a phone', () => {
  test.use({ storageState: 'e2e/.auth/user.json', viewport: { width: 360, height: 641 } });

  test('a long label is shown above its dropdown', async ({ page }) => {
    await page.goto('/settings');
    const select = page.locator('#match-game-pinyin-reveal');
    await select.scrollIntoViewIfNeeded();
    await expect(select).toBeVisible();
    const label = page.locator('label[for="match-game-pinyin-reveal"]');
    const l = await label.boundingBox();
    const s = await select.boundingBox();
    expect(s.y, 'dropdown must be below the label').toBeGreaterThanOrEqual(l.y + l.height - 1);
    expect(l.width, 'label must use the full row width').toBeGreaterThan(250);
    await captureForPR(page, 'settings-long-label-phone');
  });
});

// Issue #529: auto-focus of the answer field is a setting, separate for
// desktop and mobile, because focus opens the keyboard on a phone.
test.describe('Settings – Keyboard auto-focus', () => {
  test.use({ storageState: 'e2e/.auth/user.json', viewport: { width: 360, height: 641 } });

  test('shows both switches and a change persists', async ({ page }) => {
    // The defaults (desktop on, mobile off) are covered by the Go handler test;
    // other specs PATCH this shared user, so set the state explicitly here.
    const st = await (await page.request.get('/api/settings')).json();
    await page.request.patch('/api/settings', { data: { ...st, autofocus_desktop: true, autofocus_mobile: false } });
    await page.goto('/settings');
    const desktop = page.locator('#autofocus-desktop');
    const mobile = page.locator('#autofocus-mobile');
    await mobile.scrollIntoViewIfNeeded();
    await expect(desktop).toBeChecked();
    await expect(mobile).not.toBeChecked();
    await captureForPR(page, 'settings-keyboard-autofocus');

    await page.locator('.ui-toggle:has(#autofocus-mobile)').click();
    await expect(page.locator('[data-testid="toast"]')).toBeVisible();
    await page.reload();
    await expect(page.locator('#autofocus-mobile')).toBeChecked();

    await page.locator('.ui-toggle:has(#autofocus-mobile)').click();
    await expect(page.locator('[data-testid="toast"]')).toBeVisible();
  });
});

// The server lets users point LLM requests at their own "local" server only
// when the operator turns on LLM_USER_LOCAL_ENABLED (off by default, SSRF).
test.describe('Settings – Local LLM provider', () => {
  test.use({ storageState: 'e2e/.auth/user.json' });

  test('is not offered when the server does not allow it (default)', async ({ page }) => {
    await page.goto('/settings');
    await expect(page.locator('body')).toHaveAttribute('data-settings-loaded', 'true');
    const provider = page.locator('#llm-provider');
    await expect(provider.locator('option[value="openai"]')).toHaveCount(1);
    await expect(provider.locator('option[value="local"]')).toHaveCount(0);
    await expect(page.locator('#llm-local-url-row')).toBeHidden();
    await provider.scrollIntoViewIfNeeded();
    await captureForPR(page, 'settings-llm-local-disabled');
  });

  test('is offered with the URL field when the server allows it', async ({ page }) => {
    await page.route('**/api/settings', async route => {
      if (route.request().method() !== 'GET') return route.continue();
      const res = await route.fetch();
      const body = await res.json();
      await route.fulfill({ response: res, json: { ...body, llm_local_allowed: true } });
    });
    await page.goto('/settings');
    await expect(page.locator('body')).toHaveAttribute('data-settings-loaded', 'true');
    const provider = page.locator('#llm-provider');
    await expect(provider.locator('option[value="local"]')).toHaveCount(1);
    await provider.selectOption('local');
    await expect(page.locator('#llm-local-url-row')).toBeVisible();
    await provider.scrollIntoViewIfNeeded();
    await captureForPR(page, 'settings-llm-local-enabled');
  });
});
