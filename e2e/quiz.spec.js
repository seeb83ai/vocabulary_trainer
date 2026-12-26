// @ts-check
import { test, expect } from '@playwright/test';
import { captureForPR } from './helpers/screenshot.js';
import { syncNewWordMode } from './helpers/mode.js';
import { seedReviewWord } from './helpers/db.js';

// ─────────────────────────────────────────────────────────────────────────────
// Group 1: Main user — 3 acknowledged words (total_attempts=1, learning_new_word=1)
//
// Seed (from global-setup.js, start_training: true):
//   你好 → hello, hi
//   谢谢 → thank you, thanks
//   再见 → goodbye, bye
//
// AcknowledgeWord() sets total_attempts=1, first_seen_date=today, due_date=now.
// Expected quiz state: #card-area is shown (NOT #new-word-area) because
// total_attempts > 0.
//
// We force mode=zh_to_transl via localStorage so the prompt is the Chinese
// word and the expected answer is the English translation.
//
// In zh_to_transl mode, the /api/quiz/next response does NOT include
// translations (only the zh prompt). We derive the correct answer from the
// known seed mapping below.
// ─────────────────────────────────────────────────────────────────────────────

/**
 * Splits a rendered box into its directly-visible text and the text folded
 * behind its single "▸ …" disclosure button ([data-more-toggle] or
 * [data-disclosure]); expands the disclosure on the way.
 * @param {import('@playwright/test').Locator} container
 */
async function foldedParts(container) {
  const toggle = container.locator('[data-more-toggle], [data-disclosure]');
  await expect(toggle).toHaveCount(1);
  const bodyId = await toggle.evaluate(b => b.dataset.moreToggle || b.dataset.disclosure);
  const body = container.page().locator(`#${bodyId}`);
  await expect(body).not.toBeVisible();
  const visibleText = await container.evaluate((el, id) => {
    const clone = el.cloneNode(true);
    clone.querySelectorAll(`[data-more-toggle], [data-disclosure], #${id}`).forEach(n => n.remove());
    return clone.textContent || '';
  }, bodyId);
  await toggle.click();
  await expect(body).toBeVisible();
  return { visibleText, hiddenText: (await body.textContent()) || '' };
}

/** Translations keyed by zh word — derived from the seed in global-setup.js. */
const SEED_TRANSLATIONS = {
  '你好': ['hello', 'hi'],
  '谢谢': ['thank you', 'thanks'],
  '再见': ['goodbye', 'bye'],
};

test.describe('Quiz – acknowledged words (main user)', () => {
  test.use({ storageState: 'e2e/.auth/user.json' });

  // Set zh_to_transl mode both server-side and in localStorage before the page
  // scripts run. Server-side is required because _settingsPromise now restores
  // server-persisted training filters on load (issue #161), overriding localStorage.
  async function useZhToTranslMode(page) {
    await page.request.patch('/api/training-filters', {
      data: { mode: 'zh_to_transl', langs: ['en'], bucket: '', mnemonics: true, components: true, tags: [] },
    });
    await syncNewWordMode(page, 'zh_to_transl');
    return page.addInitScript(() => {
      localStorage.setItem('quizMode', 'zh_to_transl');
      localStorage.setItem('quizLangs', JSON.stringify(['en']));
    });
  }

  test('card-area is shown (not new-word-area) for acknowledged words', async ({ page }) => {
    // Pre-fetch the card the server will return for zh_to_transl mode.
    // page.request shares session cookies with the browser context (storageState).
    // This call is read-only and does not modify any SM-2 state.
    const cardRes = await page.request.get('/api/quiz/next?mode=zh_to_transl&langs=en');
    expect(cardRes.ok()).toBe(true);
    const card = await cardRes.json();

    // The API must return one of the three seeded zh words
    expect(card.mode).toBe('zh_to_transl');
    expect(['你好', '谢谢', '再见']).toContain(card.prompt);

    await useZhToTranslMode(page);
    await page.goto('/train');

    // card-area appears; new-word-area must NOT be visible
    await expect(page.locator('#card-area')).toBeVisible({ timeout: 12_000 });
    await expect(page.locator('#new-word-area')).not.toBeVisible();

    // The page asks one of the seeded words. It can be another word than the
    // one the API returned above: a card can become due between the two requests.
    await expect(page.locator('#prompt-word')).toHaveText(/^(你好|谢谢|再见)$/);
  });

  test('correct answer (exact translation) shows ✓ Correct!', async ({ page }) => {
    // Fetch the card so we know which zh word will be shown as the prompt.
    // In zh_to_transl mode the card response does NOT include translations
    // (the user must supply the translation from memory), so we look up the
    // correct answer from the known seed mapping.
    const cardRes = await page.request.get('/api/quiz/next?mode=zh_to_transl&langs=en');
    expect(cardRes.ok()).toBe(true);
    const card = await cardRes.json();

    // card.prompt is one of the seeded zh words; derive the correct answer from seed data
    const correctAnswer = SEED_TRANSLATIONS[card.prompt]?.[0]; // e.g. 'hello' for 你好
    expect(correctAnswer).toBeTruthy(); // guard: prompt must be a known seeded word

    await useZhToTranslMode(page);
    await page.goto('/train');
    await expect(page.locator('#card-area')).toBeVisible({ timeout: 12_000 });

    // The prompt shown must be the zh word we fetched
    await expect(page.locator('#prompt-word')).toHaveText(card.prompt);

    // Submit the exact correct answer
    await page.locator('#answer-input').fill(correctAnswer);
    await page.locator('#answer-form button[type="submit"]').click();

    // Result must show ✓ Correct!
    await expect(page.locator('#result-icon')).toBeVisible({ timeout: 8_000 });
    await expect(page.locator('#result-icon')).toHaveText('Correct');
  });

  test('wrong answer shows ✗ Wrong and reveals the correct answer in the breakdown', async ({ page }) => {
    // Fetch the card so we can verify the breakdown shows the correct zh word
    const cardRes = await page.request.get('/api/quiz/next?mode=zh_to_transl&langs=en');
    expect(cardRes.ok()).toBe(true);
    const card = await cardRes.json();

    // Also derive the first correct EN translation from seed data, for completeness
    const correctAnswer = SEED_TRANSLATIONS[card.prompt]?.[0];
    expect(correctAnswer).toBeTruthy();

    await useZhToTranslMode(page);
    await page.goto('/train');
    await expect(page.locator('#card-area')).toBeVisible({ timeout: 12_000 });

    // Confirm the shown prompt matches the pre-fetched card
    await expect(page.locator('#prompt-word')).toHaveText(card.prompt);

    // Submit a clearly wrong answer (not any known translation)
    await page.locator('#answer-input').fill('xxxxxxxxxxx');
    await page.locator('#answer-form button[type="submit"]').click();

    // Result must show ✗ Wrong
    await expect(page.locator('#result-icon')).toBeVisible({ timeout: 8_000 });
    await expect(page.locator('#result-icon')).toHaveText('Not quite');

    // The breakdown must contain the correct zh word (card.prompt) so the
    // user can see what they should have answered.
    // The server returns zh_text=card.prompt in the AnswerResponse which is
    // rendered in the green "Correct" box within #word-breakdown.
    await expect(page.locator('#word-breakdown')).toBeVisible();
    await expect(page.locator('#word-breakdown')).toContainText(card.prompt);
    // And the correct EN translation must also appear
    await expect(page.locator('#word-breakdown')).toContainText(correctAnswer);
  });

  test('Next button after answer hides result-area and loads the next state', async ({ page }) => {
    await useZhToTranslMode(page);
    await page.goto('/train');
    await expect(page.locator('#card-area')).toBeVisible({ timeout: 12_000 });

    // Submit any answer to get to result-area
    await page.locator('#answer-input').fill('hello');
    await page.locator('#answer-form button[type="submit"]').click();
    await expect(page.locator('#result-area')).toBeVisible({ timeout: 8_000 });

    // Click Next — result-area must be hidden (we moved on to the next card / success state)
    await page.locator('#next-btn').click();
    await expect(page.locator('#result-area')).not.toBeVisible({ timeout: 8_000 });
  });

  test('"add as correct" button auto-advances to next card after adding translation', async ({ page }) => {
    // Clicking "add as correct" below permanently stores 'notananswer' as a
    // real translation for whichever word is served — restore that word's
    // translations afterward so this doesn't leak into later tests/specs
    // that reuse the same shared word pool (e.g. issue #372's retype test,
    // which types the literal string 'notananswer' expecting it to be wrong).
    const cardRes = await page.request.get('/api/quiz/next?mode=zh_to_transl&langs=en');
    expect(cardRes.ok()).toBe(true);
    const card = await cardRes.json();
    const wordRes = await page.request.get(`/api/words/${card.word_id}`);
    expect(wordRes.ok()).toBe(true);
    const originalWord = await wordRes.json();

    try {
      await useZhToTranslMode(page);
      await page.goto('/train');
      await expect(page.locator('#card-area')).toBeVisible({ timeout: 12_000 });

      // Submit a clearly wrong answer (far from any correct answer) so only the
      // add-translation-btn appears, not the accept-correct-btn (typo threshold).
      await page.locator('#answer-input').fill('notananswer');
      await page.locator('#answer-form button[type="submit"]').click();
      await expect(page.locator('#result-area')).toBeVisible({ timeout: 8_000 });
      await expect(page.locator('#result-icon')).toHaveText('Not quite');

      // The "add as correct" button must be visible
      await expect(page.locator('#add-translation-btn')).toBeVisible();

      // Clicking it should auto-advance (load next card), not stay on result-area
      await page.locator('#add-translation-btn').click();
      await expect(page.locator('#result-area')).not.toBeVisible({ timeout: 8_000 });
    } finally {
      await page.request.put(`/api/words/${card.word_id}`, {
        data: {
          zh_text: originalWord.zh_text,
          pinyin: originalWord.pinyin,
          translations: originalWord.translations,
        },
      });
    }
  });

  test('play button is visible in result area after answering (issue #158)', async ({ page }) => {
    await useZhToTranslMode(page);
    await page.goto('/train');
    await expect(page.locator('#card-area')).toBeVisible({ timeout: 12_000 });

    // Submit a wrong answer so the word stays due and doesn't disrupt later tests
    await page.locator('#answer-input').fill('xxxxxxxxxxx');
    await page.locator('#answer-form button[type="submit"]').click();
    await expect(page.locator('#result-area')).toBeVisible({ timeout: 8_000 });

    // Play button is now inline inside the correct-answer box in #word-breakdown
    await expect(page.locator('#word-breakdown .result-inline-play')).toBeVisible();
  });

  test('mix-up screen: asked and typed-word meanings share one font size (issue #199)', async ({ page }) => {
    await useZhToTranslMode(page);
    await page.goto('/train');
    await expect(page.locator('#card-area')).toBeVisible({ timeout: 12_000 });

    const prompt = await page.locator('#prompt-word').textContent();
    // Answer with a translation belonging to a DIFFERENT seeded word so the
    // server detects a confusion pair and renders the mix-up layout.
    const otherZh = Object.keys(SEED_TRANSLATIONS).find(zh => zh !== prompt);
    const confusingAnswer = SEED_TRANSLATIONS[otherZh][0];

    await page.locator('#answer-input').fill(confusingAnswer);
    await page.locator('#answer-form button[type="submit"]').click();
    await expect(page.locator('#result-icon')).toHaveText('That’s a different word', { timeout: 8_000 });

    const otherBox = page.locator('#word-breakdown .mixup-other');
    await expect(otherBox).toBeVisible();
    await expect(otherBox.locator('.mixup-typed')).toHaveText(confusingAnswer);
    await captureForPR(page, 'train-mismatch');

    const otherSize = await otherBox.locator('.tr-meanings').evaluate(el => getComputedStyle(el).fontSize);
    const askedSize = await page.locator('#word-breakdown .mixup-asked .tr-meanings')
      .evaluate(el => getComputedStyle(el).fontSize);
    expect(askedSize).toBe(otherSize);
  });

  test('issue-report dialog z-index is above gamification overlay (issue #152)', async ({ page }) => {
    await page.goto('/train');
    const cls = await page.locator('#issue-modal').getAttribute('style');
    expect(cls).toContain('z-index:60');
  });

  test('wrong answer is not repeated in the next two cards', async ({ page }) => {
    await useZhToTranslMode(page);
    await page.goto('/train');
    await expect(page.locator('#card-area')).toBeVisible({ timeout: 12_000 });

    // Record the first card shown, then answer it wrong
    const firstPrompt = await page.locator('#prompt-word').textContent();
    await page.locator('#answer-input').fill('xxxxxxxxxxx');
    await page.locator('#answer-form button[type="submit"]').click();
    await expect(page.locator('#result-area')).toBeVisible({ timeout: 8_000 });

    // Go to the second card — must NOT be the same word we just answered wrong
    await page.locator('#next-btn').click();
    await expect(page.locator('#card-area')).toBeVisible({ timeout: 8_000 });
    const secondPrompt = await page.locator('#prompt-word').textContent();
    expect(secondPrompt).not.toBe(firstPrompt);

    // Answer the second card (wrong to keep things simple)
    await page.locator('#answer-input').fill('xxxxxxxxxxx');
    await page.locator('#answer-form button[type="submit"]').click();
    await expect(page.locator('#result-area')).toBeVisible({ timeout: 8_000 });

    // Go to the third card — must still NOT be the originally wrong-answered word
    await page.locator('#next-btn').click();
    await expect(page.locator('#card-area')).toBeVisible({ timeout: 8_000 });
    const thirdPrompt = await page.locator('#prompt-word').textContent();
    expect(thirdPrompt).not.toBe(firstPrompt);
  });

  // Regression test for issue #156: when a user has two active learning
  // languages, "Add as correct answer" must let them pick which language the
  // new translation belongs to, defaulting to their primary language.
  test('choosing a language when adding a wrong answer as a correct translation', async ({ page }) => {
    const settingsRes = await page.request.get('/api/settings');
    expect(settingsRes.ok()).toBe(true);
    const originalSettings = await settingsRes.json();

    const patchRes = await page.request.patch('/api/settings', {
      data: { ...originalSettings, secondary_lang: 'de' },
    });
    expect(patchRes.ok()).toBe(true);

    try {
      // Pre-fetch the card so we know which word_id to verify afterwards.
      const cardRes = await page.request.get('/api/quiz/next?mode=zh_to_transl&langs=en,de');
      expect(cardRes.ok()).toBe(true);
      const card = await cardRes.json();

      // GET /api/quiz/langs (called on page load) only reports languages that
      // have at least one translation — give this word a DE translation so
      // 'de' shows up as an active language and the picker is not pruned away.
      const seedDeRes = await page.request.post(`/api/words/${card.word_id}/translations`, {
        data: { text: `seed-de-${card.word_id}`, lang: 'de' },
      });
      expect(seedDeRes.ok()).toBe(true);

      // Server-side is required because _settingsPromise now restores
      // server-persisted training filters on load (issue #161), overriding localStorage.
      await page.request.patch('/api/training-filters', {
        data: { mode: 'zh_to_transl', langs: ['en', 'de'], bucket: '', mnemonics: true, components: true, tags: [] },
      });
      await syncNewWordMode(page, 'zh_to_transl');
      await page.addInitScript(() => {
        localStorage.setItem('quizMode', 'zh_to_transl');
        localStorage.setItem('quizLangs', JSON.stringify(['en', 'de']));
      });

      await page.goto('/train');
      await expect(page.locator('#card-area')).toBeVisible({ timeout: 12_000 });
      await expect(page.locator('#prompt-word')).toHaveText(card.prompt);

      const wrongAnswer = 'definitely-not-a-translation';
      await page.locator('#answer-input').fill(wrongAnswer);
      await page.locator('#answer-form button[type="submit"]').click();
      await expect(page.locator('#result-icon')).toHaveText('Not quite', { timeout: 8_000 });

      // Two languages are active → the picker must appear, defaulting to
      // the user's primary language (en).
      const langSelect = page.locator('#add-translation-lang-select');
      await expect(langSelect).toBeVisible();
      await expect(langSelect).toHaveValue('en');

      // Switch to German and add the wrong answer as a correct DE translation.
      await langSelect.selectOption('de');
      await page.locator('#add-translation-btn').click();
      await expect(page.locator('#add-translation-btn')).toHaveText(/added/i, { timeout: 8_000 });

      // The backend must have stored it under DE, not EN.
      const wordRes = await page.request.get(`/api/words/${card.word_id}`);
      expect(wordRes.ok()).toBe(true);
      const word = await wordRes.json();
      expect(word.translations?.de || []).toContain(wrongAnswer);
      expect(word.translations?.en || []).not.toContain(wrongAnswer);
    } finally {
      await page.request.patch('/api/settings', { data: originalSettings });
    }
  });
});

// ─────────────────────────────────────────────────────────────────────────────
// Group 2: New-word user — one unseen word (total_attempts=0)
//
// Seed: 水/shuǐ/['water']  with start_training: false
//       total_attempts=0 → GetNextCard returns mode='new_word', prompt='水'
//
// Expected quiz state: #new-word-area shown (NOT #card-area).
// After "Got it!" → AcknowledgeWord() → total_attempts=1 → #card-area shown.
// ─────────────────────────────────────────────────────────────────────────────
// ─────────────────────────────────────────────────────────────────────────────
// Group: UI – Chinese character size and play button (issue #158)
// ─────────────────────────────────────────────────────────────────────────────
test.describe('Quiz – Chinese character size and play button (issue #158)', () => {
  test.use({ storageState: 'e2e/.auth/user.json' });

  async function useZhToTranslMode(page) {
    await page.request.patch('/api/training-filters', {
      data: { mode: 'zh_to_transl', langs: ['en'], bucket: '', mnemonics: true, components: true, tags: [] },
    });
    await syncNewWordMode(page, 'zh_to_transl');
    return page.addInitScript(() => {
      localStorage.setItem('quizMode', 'zh_to_transl');
      localStorage.setItem('quizLangs', JSON.stringify(['en']));
    });
  }

  async function useTranslToZhMode(page) {
    await page.request.patch('/api/training-filters', {
      data: { mode: 'transl_to_zh', langs: ['en'], bucket: '', mnemonics: true, components: true, tags: [] },
    });
    await syncNewWordMode(page, 'transl_to_zh');
    return page.addInitScript(() => {
      localStorage.setItem('quizMode', 'transl_to_zh');
      localStorage.setItem('quizLangs', JSON.stringify(['en']));
    });
  }

  test('prompt-word has large font size (text-5xl or bigger) when Chinese is shown', async ({ page }) => {
    await useZhToTranslMode(page);
    await page.goto('/train');
    await expect(page.locator('#card-area')).toBeVisible({ timeout: 12_000 });

    const fontSize = await page.locator('#prompt-word').evaluate(el =>
      parseInt(window.getComputedStyle(el).fontSize)
    );
    // text-5xl = 3rem = 48px at 16px base font size
    expect(fontSize).toBeGreaterThanOrEqual(48);
  });

  test('play button is visible when Chinese is the prompt (zh_to_transl mode)', async ({ page }) => {
    await useZhToTranslMode(page);
    await page.goto('/train');
    await expect(page.locator('#card-area')).toBeVisible({ timeout: 12_000 });
    await expect(page.locator('#play-btn')).toBeVisible();
  });

  test('play button is hidden in transl_to_zh mode to avoid revealing the answer (issue #168)', async ({ page }) => {
    await useTranslToZhMode(page);
    await page.goto('/train');
    await expect(page.locator('#card-area')).toBeVisible({ timeout: 12_000 });
    await expect(page.locator('#play-btn')).not.toBeVisible();
  });

  test('transl_to_zh card response includes zh_text field for audio', async ({ page }) => {
    const cardRes = await page.request.get('/api/quiz/next?mode=transl_to_zh&langs=en');
    expect(cardRes.ok()).toBe(true);
    const card = await cardRes.json();
    expect(card.mode).toBe('transl_to_zh');
    expect(card.zh_text).toBeTruthy();
    expect(['你好', '谢谢', '再见']).toContain(card.zh_text);
  });

  test('mnemonic toggle is hidden completely on wrong answer (issue #212)', async ({ page }) => {
    // Mock the answer endpoint to inject a scene_text into a wrong response,
    // so we can verify the mnemonic toggle is not shown regardless of scene presence.
    await page.route('**/api/quiz/answer', async (route) => {
      const response = await route.fetch();
      const json = await response.json();
      await route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ ...json, correct: false, scene_text: 'Test mnemonic scene' }),
      });
    });

    await useZhToTranslMode(page);
    await page.goto('/train');
    await expect(page.locator('#card-area')).toBeVisible({ timeout: 12_000 });

    await page.locator('#answer-input').fill('xxxxxxxxxxx');
    await page.locator('#answer-form button[type="submit"]').click();
    await expect(page.locator('#result-icon')).toHaveText('Not quite', { timeout: 8_000 });

    // The mnemonic toggle must NOT appear on a wrong answer
    await expect(page.locator('#hmm-toggle-btn')).not.toBeVisible();
    await expect(page.locator('#result-hmm')).not.toBeVisible();
  });
});

// ─────────────────────────────────────────────────────────────────────────────
// Group: Blur pinyin setting (issue #201)
// ─────────────────────────────────────────────────────────────────────────────
test.describe('Quiz – blur pinyin (issue #201)', () => {
  test.use({ storageState: 'e2e/.auth/user.json' });

  async function useZhPinyinToTranslMode(page) {
    await page.request.patch('/api/training-filters', {
      data: { mode: 'zh_pinyin_to_transl', langs: ['en'], bucket: '', mnemonics: true, components: true, tags: [] },
    });
    await syncNewWordMode(page, 'zh_pinyin_to_transl');
    return page.addInitScript(() => {
      localStorage.setItem('quizMode', 'zh_pinyin_to_transl');
      localStorage.setItem('quizLangs', JSON.stringify(['en']));
    });
  }

  test('pinyin hint is NOT blurred by default', async ({ page }) => {
    await useZhPinyinToTranslMode(page);
    await page.goto('/train');
    await expect(page.locator('#card-area')).toBeVisible({ timeout: 12_000 });
    await expect(page.locator('#pinyin-hint')).toBeVisible();
    await expect(page.locator('#pinyin-hint')).not.toHaveClass(/blur/);
  });

  test('pinyin hint is blurred on load and reveals on click when blur_pinyin is enabled', async ({ page }) => {
    const settingsRes = await page.request.get('/api/settings');
    const originalSettings = await settingsRes.json();
    await page.request.patch('/api/settings', { data: { ...originalSettings, blur_pinyin: true } });

    try {
      await useZhPinyinToTranslMode(page);
      await page.goto('/train');
      await expect(page.locator('#card-area')).toBeVisible({ timeout: 12_000 });
      await expect(page.locator('#pinyin-hint')).toBeVisible();
      await expect(page.locator('#pinyin-hint')).toHaveClass(/blur/);

      await page.locator('#pinyin-hint').click();
      await expect(page.locator('#pinyin-hint')).not.toHaveClass(/blur/);
    } finally {
      await page.request.patch('/api/settings', { data: originalSettings });
    }
  });
});

// ─────────────────────────────────────────────────────────────────────────────
test.describe('Quiz – new word introduction (new-word user)', () => {
  test.use({ storageState: 'e2e/.auth/new-word-user.json' });

  test('new-word-area shown with correct zh word and translation for unseen word', async ({ page }) => {
    // Confirm the API returns mode=new_word for the unseen word.
    // This is a read-only call; it does NOT change any state.
    const cardRes = await page.request.get('/api/quiz/next?langs=en');
    expect(cardRes.ok()).toBe(true);
    const card = await cardRes.json();
    expect(card.mode).toBe('new_word');
    expect(card.prompt).toBe('水');
    expect(card.translations?.en).toContain('water');

    await page.goto('/train');

    // new-word-area must appear; card-area must NOT appear
    await expect(page.locator('#new-word-area')).toBeVisible({ timeout: 12_000 });
    await expect(page.locator('#card-area')).not.toBeVisible();

    // The zh word and its translation must be shown
    await expect(page.locator('#new-word-zh')).toHaveText('水');
    await expect(page.locator('#new-word-area')).toContainText('water');
  });

  test('stats-due counter shows 1 while new word introduction is displayed (issue #206)', async ({ page }) => {
    await page.goto('/train');

    // The unseen word triggers new-word-area
    await expect(page.locator('#new-word-area')).toBeVisible({ timeout: 12_000 });

    // stats-due must show 1: the word being introduced counts toward today's work
    // even though it hasn't been acknowledged yet (first_seen_at IS NULL) and
    // therefore isn't included in stats.due_today from the backend.
    await expect(page.locator('#stats-due')).toHaveText('1', { timeout: 8_000 });
  });

  test('"Got it!" acknowledges the word and transitions to card-area', async ({ page }) => {
    // Use zh_to_transl mode so that after acknowledgement the card shows a
    // deterministic prompt (the zh word '水') rather than a randomly selected mode.
    // Patch server-side first because _settingsPromise restores server-persisted filters
    // on load, overriding localStorage values.
    await page.request.patch('/api/training-filters', {
      data: { mode: 'zh_to_transl', langs: ['en'], bucket: '', mnemonics: true, components: true, tags: [] },
    });
    await syncNewWordMode(page, 'zh_to_transl');
    await page.addInitScript(() => {
      localStorage.setItem('quizMode', 'zh_to_transl');
      localStorage.setItem('quizLangs', JSON.stringify(['en']));
    });

    await page.goto('/train');

    // The unseen word triggers new-word-area first (mode=new_word overrides
    // the requested mode when total_attempts=0)
    await expect(page.locator('#new-word-area')).toBeVisible({ timeout: 12_000 });
    await expect(page.locator('#new-word-zh')).toHaveText('水');

    // Fill the required input fields (require_zh and require_trans default to true)
    await page.locator('#new-word-zh-input').fill('水');
    await page.locator('#new-word-zh-input').dispatchEvent('input');
    await page.locator('#new-word-trans-input').fill('water');
    await page.locator('#new-word-trans-input').dispatchEvent('input');

    // Click "Got it!" to acknowledge the word
    // POST /api/quiz/acknowledge → AcknowledgeWord() → total_attempts=1, due_date=now
    await page.locator('#new-word-got-it-btn').click();

    // After acknowledgement: new-word-area hides, card-area appears in zh_to_transl mode
    // Prompt = '水' (zh word), expected answer = 'water'
    await expect(page.locator('#new-word-area')).not.toBeVisible({ timeout: 8_000 });
    await expect(page.locator('#card-area')).toBeVisible({ timeout: 8_000 });
    await expect(page.locator('#prompt-word')).toHaveText('水');
  });
});

// ─────────────────────────────────────────────────────────────────────────────
// Group 3: Ambiguous answer — two words sharing the same translation
//
// A fresh user is registered with only two words: 知道 and 认识, both with EN
// "know".  When the user types 认识 in transl_to_zh mode for the 知道 card the
// server returns ambiguous=true and the frontend shows the disambiguation input.
//
// Using a fresh user (registered inside the test) guarantees only these two
// words are in the quiz queue, making the card selection deterministic.
// ─────────────────────────────────────────────────────────────────────────────
test.describe('Quiz – ambiguous answer (shared translation)', () => {
  // Registers a fresh isolated user with exactly the two ambiguous words 知道/认识
  // (both mean "know"), submits the OTHER zh word for the quizzed card so the
  // server responds ambiguous=true, and leaves the disambiguation panel showing.
  // Returns the correct zh word (quizZh) so callers can resolve it if needed.
  // With `review`, the quizzed word is a review word with these answer counts.
  async function setupAmbiguousResult(page, translations = { '知道': ['know'], '认识': ['know', 'recognize'] }, review = null) {
    const email = `e2e-ambig-${Date.now()}-${Math.random().toString(36).slice(2)}@test.local`;
    const regRes = await page.request.post('/api/register', {
      data: { email, password: 'AmbigTest123!' },
    });
    expect(regRes.ok()).toBeTruthy();

    const seedRes1 = await page.request.post('/api/words', {
      data: { zh_text: '知道', pinyin: 'zhīdào', translations: { en: translations['知道'] }, tags: [], start_training: true },
    });
    expect(seedRes1.ok()).toBeTruthy();
    const seed1 = await seedRes1.json();
    const seedRes2 = await page.request.post('/api/words', {
      data: { zh_text: '认识', pinyin: 'rènshi', translations: { en: translations['认识'] }, tags: [], start_training: true },
    });
    expect(seedRes2.ok()).toBeTruthy();
    const seed2 = await seedRes2.json();

    const idToZh = { [seed1.id]: '知道', [seed2.id]: '认识' };
    const zhToOpposite = { '知道': '认识', '认识': '知道' };

    const cardRes = await page.request.get('/api/quiz/next?mode=transl_to_zh&langs=en');
    expect(cardRes.ok()).toBeTruthy();
    const card = await cardRes.json();
    const quizZh = idToZh[card.word_id];
    expect(quizZh).toBeTruthy();
    const wrongAnswer = zhToOpposite[quizZh];
    if (review) seedReviewWord(email, quizZh, 0, review.totalCorrect, review.totalAttempts);

    await page.request.patch('/api/training-filters', {
      data: { mode: 'transl_to_zh', langs: ['en'], bucket: '', mnemonics: true, components: true, tags: [] },
    });
    await syncNewWordMode(page, 'transl_to_zh');
    await page.addInitScript(() => {
      localStorage.setItem('quizMode', 'transl_to_zh');
      localStorage.setItem('quizLangs', JSON.stringify(['en']));
    });

    await page.goto('/train');
    await expect(page.locator('#card-area')).toBeVisible({ timeout: 12_000 });

    await page.locator('#answer-input').fill(wrongAnswer);
    await page.locator('#answer-form button[type="submit"]').click();
    await expect(page.locator('#result-icon')).toBeVisible({ timeout: 8_000 });
    await expect(page.locator('#result-icon')).toHaveText('Right meaning, other word');
    await expect(page.locator('#disambig-input')).toBeVisible();

    return { quizZh, wrongAnswer, idToZh };
  }

  // Issue #245: after the user resolves an ambiguous answer correctly, the inline
  // play button (🔊) in the green correct-answer box must trigger audio playback.
  test('inline play button fires audio request after disambiguation resolves to Correct (issue #245)', async ({ page }) => {
    const { quizZh } = await setupAmbiguousResult(page);

    // Intercept audio requests so we can detect if the button wires up playAudio.
    const audioRequests = [];
    await page.route('**/api/audio/**', (route) => {
      audioRequests.push(route.request().url());
      route.fulfill({ status: 200, contentType: 'audio/mpeg', body: Buffer.alloc(0) });
    });

    // Resolve the disambiguation correctly.
    await page.locator('#disambig-input').fill(quizZh);
    await page.locator('#disambig-form button[type="submit"]').click();
    await expect(page.locator('#result-icon')).toHaveText('Correct', { timeout: 5_000 });

    // The inline play button must exist in the green box.
    const playBtn = page.locator('#word-breakdown .result-inline-play');
    await expect(playBtn).toBeVisible();

    // Clicking it must fire an audio request — proving the event listener is attached.
    await playBtn.click();
    await page.waitForTimeout(300);
    expect(audioRequests.length).toBeGreaterThan(0);
  });

  test('ambiguous answer shows disambiguation input and accepts correct re-type', async ({ page }) => {
    const { quizZh, wrongAnswer } = await setupAmbiguousResult(page);

    // Type the wrong word again — should show "Not quite" feedback and let the user retry.
    await page.locator('#disambig-input').fill(wrongAnswer);
    await page.locator('#disambig-form button[type="submit"]').click();
    await expect(page.locator('#disambig-feedback')).toContainText('Not that one either');

    // Type the correct zh word — result must flip to Correct.
    await page.locator('#disambig-input').fill(quizZh);
    await page.locator('#disambig-form button[type="submit"]').click();
    await expect(page.locator('#result-icon')).toHaveText('Correct', { timeout: 5_000 });
    // Disambiguation input disappears after a successful answer.
    await expect(page.locator('#disambig-input')).not.toBeVisible();
  });

  // Issue #717: the row under the result kept the count and the due date of
  // the wrong answer after the right word was typed.
  test('the status row shows the accepted answer after disambiguation', async ({ page }) => {
    const { quizZh } = await setupAmbiguousResult(page, undefined, { totalCorrect: 8, totalAttempts: 9 });
    await expect(page.locator('#attempt-stats')).toHaveText('Correct: 8 / 10');

    await page.locator('#disambig-input').fill(quizZh);
    await page.locator('#disambig-form button[type="submit"]').click();
    await expect(page.locator('#result-icon')).toHaveText('Correct', { timeout: 5_000 });
    await expect(page.locator('#attempt-stats')).toHaveText('Correct: 9 / 10');
    await expect(page.locator('#next-due-info')).toHaveText(/^Next review in \d+ days$/);
    await expect(page.locator('#bucket-info')).toHaveClass(/tier-chip-mastered/);
  });

  // Issue #465: the gray question-recap box on the ambiguous screen must not
  // show example-sentence noise (Bsp.:) — not inline and not in "More info" —
  // just like the transl_to_zh question screen, since the user still has to
  // type the zh answer there.
  test('gray question-recap box hides example sentences on the ambiguous screen (issue #465)', async ({ page }) => {
    await setupAmbiguousResult(page, {
      '知道': ['know', 'Bsp.: 我知道。 -- I know.'],
      '认识': ['know', 'recognize', 'Bsp.: 我认识他。 -- I know him.'],
    });
    const recap = page.locator('#result-question');
    await expect(recap).toBeVisible();
    await captureForPR(page, 'train-ambiguous-no-example-sentence');
    const recapText = await recap.evaluate(el => el.textContent || '');
    expect(recapText).not.toContain('Bsp.:');
    expect(recapText).not.toContain('I know');
  });

  // Issue #244: gray question-recap box must be hidden after disambiguation resolves to Correct.
  test('gray question-recap box is hidden after disambiguation resolves to Correct (issue #244)', async ({ page }) => {
    const { quizZh } = await setupAmbiguousResult(page);

    // Type the correct zh word to resolve the disambiguation.
    await page.locator('#disambig-input').fill(quizZh);
    await page.locator('#disambig-form button[type="submit"]').click();
    await expect(page.locator('#result-icon')).toHaveText('Correct', { timeout: 5_000 });

    // The gray question-recap box must NOT remain visible on the success screen.
    await expect(page.locator('#result-question')).not.toBeVisible();
  });

  // Issue #194: a wrong word typed into the disambiguation form only shows
  // "Not quite" and lets the user retry. The normal Wrong screen is shown only
  // once the user gives up and clicks Next without having resolved it.
  test('wrong word in disambiguation form allows retry; Next shows Wrong screen (issue #194)', async ({ page }) => {
    const { wrongAnswer } = await setupAmbiguousResult(page);

    await page.locator('#disambig-input').fill(wrongAnswer);
    await page.locator('#disambig-form button[type="submit"]').click();

    // Still on the disambiguation form — no Wrong screen yet.
    await expect(page.locator('#disambig-feedback')).toContainText('Not that one either');
    await expect(page.locator('#disambig-input')).toBeVisible();
    await expect(page.locator('#result-icon')).toHaveText('Right meaning, other word');

    // Clicking Next without resolving reveals the normal wrong-answer screen
    // first — here the mix-up layout, since the typed word is another word.
    await page.locator('#next-btn').click();
    await expect(page.locator('#result-icon')).toHaveText('That’s a different word', { timeout: 5_000 });
    await expect(page.locator('#disambig-input')).not.toBeVisible();

    // A second Next click then actually advances.
    await page.locator('#next-btn').click();
    await expect(page.locator('#result-area')).not.toBeVisible({ timeout: 8_000 });
  });

  // Issue #581: leaving an unresolved ambiguous result without Next (here by
  // closing the session sheet) kept the question recap inside the result
  // breakdown. The next result screen then deleted it and failed with
  // "Cannot set properties of null", over the old result screen.
  test('a second ambiguous result after leaving the first one via the session sheet (issue #581)', async ({ page }) => {
    const { idToZh } = await setupAmbiguousResult(page);

    const nextCard = page.waitForResponse(r => r.url().includes('/api/quiz/next'));
    await page.locator('#open-filter-overlay').click();
    await page.locator('#filter-overlay-close').click();
    const card = await (await nextCard).json();
    await expect(page.locator('#card-area')).toBeVisible({ timeout: 8_000 });

    const opposite = { '知道': '认识', '认识': '知道' }[idToZh[card.word_id]];
    await page.locator('#answer-input').fill(opposite);
    await page.locator('#answer-form button[type="submit"]').click();

    await expect(page.locator('#disambig-input')).toBeVisible({ timeout: 8_000 });
    await expect(page.locator('#result-question')).toBeVisible();
    await expect(page.locator('#result-question-word')).toHaveText('know');
    await expect(page.getByTestId('toast')).not.toBeVisible();
  });

  // Issue #194: continuing past an unresolved ambiguous result must fall back
  // to the normal wrong-answer screen instead of silently advancing.
  test('clicking Next on an unresolved ambiguous result shows the normal Wrong screen first', async ({ page }) => {
    await setupAmbiguousResult(page);

    // Click Next WITHOUT resolving the disambiguation.
    await page.locator('#next-btn').click();

    // Still on the result screen — now showing the normal wrong-answer state
    // (the mix-up layout: the typed word is another word).
    await expect(page.locator('#result-area')).toBeVisible();
    await expect(page.locator('#result-icon')).toHaveText('That’s a different word');
    await expect(page.locator('#disambig-input')).not.toBeVisible();
    await expect(page.locator('#word-breakdown .mixup-asked')).toBeVisible();
    // The gray question-recap box is ambiguous-only; the fallback Wrong
    // screen must not show it (issue #231 follow-up).
    await expect(page.locator('#result-question')).not.toBeVisible();

    // A second click on Next now actually advances.
    await page.locator('#next-btn').click();
    await expect(page.locator('#result-area')).not.toBeVisible({ timeout: 8_000 });
  });

  // Issue #231: the "TO CHINESE / <prompt>" recap box must sit between the
  // amber "you typed" box and the orange disambiguation form, not above both.
  test('question recap box sits between the confused-with and disambiguation boxes (issue #231)', async ({ page }) => {
    await setupAmbiguousResult(page);

    const disambigArea = page.locator('#disambig-area');
    const boxes = await disambigArea.locator(':scope > div').all();
    const classes = await Promise.all(boxes.map((box) => box.getAttribute('class')));

    const yellowIndex = classes.findIndex((c) => c && c.includes('tr-box-amber'));
    const grayIndex = classes.findIndex((c) => c && c.includes('tr-question-recap'));
    const orangeIndex = classes.findIndex((c) => c && c.includes('tr-disambig'));

    expect(yellowIndex).toBeGreaterThanOrEqual(0);
    expect(grayIndex).toBeGreaterThanOrEqual(0);
    expect(orangeIndex).toBeGreaterThanOrEqual(0);
    expect(grayIndex).toBeGreaterThan(yellowIndex);
    expect(grayIndex).toBeLessThan(orangeIndex);
  });

  // Issue #231 (follow-up): the recap box must list every other translation
  // of the quizzed word, same as the original question does before answering.
  test('question recap box shows all translations like the original question (issue #231)', async ({ page }) => {
    const translations = { '知道': ['know', 'understand'], '认识': ['know', 'recognize'] };
    const { quizZh } = await setupAmbiguousResult(page, translations);

    const promptText = (await page.locator('#result-question-word').textContent()).trim();
    const others = translations[quizZh].filter((w) => w !== promptText);
    expect(others.length).toBeGreaterThan(0);

    const transEl = page.locator('#result-question-translations');
    await expect(transEl).toBeVisible();
    const transText = await transEl.textContent();
    for (const other of others) {
      expect(transText).toContain(other);
    }
  });

  // Issue #193: on a small viewport the disambiguation input must stay inside
  // its containing card, not overflow past the right edge.
  test('disambiguation input fits inside its card on a small viewport', async ({ page }) => {
    await page.setViewportSize({ width: 389, height: 694 });
    await setupAmbiguousResult(page);

    const cardBox = await page.locator('#result-area > div').boundingBox();
    const inputBox = await page.locator('#disambig-input').boundingBox();
    const btnBox = await page.locator('#disambig-form button[type="submit"]').boundingBox();
    expect(cardBox).toBeTruthy();
    expect(inputBox).toBeTruthy();
    expect(btnBox).toBeTruthy();
    // Neither the text input nor the "Check" submit button (the two children of
    // the disambiguation form) may extend past the right edge of the white
    // result card — that's the overflow reported in issue #193.
    expect(inputBox.x + inputBox.width).toBeLessThanOrEqual(cardBox.x + cardBox.width + 0.5);
    expect(btnBox.x + btnBox.width).toBeLessThanOrEqual(cardBox.x + cardBox.width + 0.5);
  });

  // Below the `sm` breakpoint (640px), the app already switches to a stacked
  // mobile layout elsewhere (nav menu collapses). The disambiguation input and
  // "Check" button must follow the same pattern: input full width on its own
  // line, button full width on the line below — not side by side.
  test('disambiguation input and Check button stack full-width below the sm breakpoint', async ({ page }) => {
    await page.setViewportSize({ width: 639, height: 800 });
    await setupAmbiguousResult(page);

    const formBox = await page.locator('#disambig-form').boundingBox();
    const inputBox = await page.locator('#disambig-input').boundingBox();
    const btnBox = await page.locator('#disambig-form button[type="submit"]').boundingBox();
    expect(formBox).toBeTruthy();
    expect(inputBox).toBeTruthy();
    expect(btnBox).toBeTruthy();

    // Button sits on the line below the input (stacked, not side by side).
    expect(btnBox.y).toBeGreaterThanOrEqual(inputBox.y + inputBox.height - 0.5);
    // Both the input and the button span the full width of the form.
    expect(inputBox.width).toBeGreaterThanOrEqual(formBox.width - 0.5);
    expect(btnBox.width).toBeGreaterThanOrEqual(formBox.width - 0.5);
  });

  // The character breakdown toggle would reveal the correct word's characters,
  // undermining the point of asking the user to disambiguate. Mock the decompose
  // API so it always has data to show, isolating this from whether the test DB
  // happens to have hanzi decomposition data seeded for these particular words.
  async function mockDecomposeResponse(page) {
    await page.route('**/api/hanzi/decompose*', route =>
      route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify([{ character: '知', radical: '矢', definition: 'know', components: [] }]),
      })
    );
  }

  test('character breakdown toggle is hidden while an ambiguous result is unresolved', async ({ page }) => {
    await mockDecomposeResponse(page);
    await setupAmbiguousResult(page);
    await expect(page.locator('#result-decompose')).not.toBeVisible();
  });

  test('character breakdown toggle appears once the ambiguous result resolves to Wrong', async ({ page }) => {
    await mockDecomposeResponse(page);
    await setupAmbiguousResult(page);
    await page.locator('#next-btn').click();
    await expect(page.locator('#result-icon')).toHaveText('That’s a different word');
    await expect(page.locator('#result-decompose')).toBeVisible();
  });

});

// ─────────────────────────────────────────────────────────────────────────────
// Group: Show pinyin beside zh words in answer boxes (issue #205)
// ─────────────────────────────────────────────────────────────────────────────
test.describe('Quiz – pinyin in answer boxes (issue #205)', () => {
  test.use({ storageState: 'e2e/.auth/user.json' });

  const SEED_PINYINS = {
    '你好': 'nǐ hǎo',
    '谢谢': 'xiè xiè',
    '再见': 'zài jiàn',
  };

  test('transl_to_zh wrong answer box shows pinyin beside the typed zh word', async ({ page }) => {
    await page.request.patch('/api/training-filters', {
      data: { mode: 'transl_to_zh', langs: ['en'], bucket: '', mnemonics: true, components: true, tags: [] },
    });
    await syncNewWordMode(page, 'transl_to_zh');
    await page.addInitScript(() => {
      localStorage.setItem('quizMode', 'transl_to_zh');
      localStorage.setItem('quizLangs', JSON.stringify(['en']));
    });

    // Pre-fetch the card to know which zh word is the correct answer.
    const cardRes = await page.request.get('/api/quiz/next?mode=transl_to_zh&langs=en');
    expect(cardRes.ok()).toBe(true);
    const card = await cardRes.json();
    expect(card.mode).toBe('transl_to_zh');
    const correctZh = card.zh_text;

    // Pick a different seeded word as wrong answer (it's in the user's vocab so pinyin is known).
    const wrongZh = Object.keys(SEED_PINYINS).find(zh => zh !== correctZh);
    const expectedPinyin = SEED_PINYINS[wrongZh];

    await page.goto('/train');
    await expect(page.locator('#card-area')).toBeVisible({ timeout: 12_000 });

    await page.locator('#answer-input').fill(wrongZh);
    await page.locator('#answer-form button[type="submit"]').click();
    // The typed zh word is another word → mix-up layout.
    await expect(page.locator('#result-icon')).toHaveText('That’s a different word', { timeout: 8_000 });

    // The amber box for the typed word shows the zh word AND its pinyin.
    const typedBox = page.locator('#word-breakdown .mixup-other');
    await expect(typedBox).toBeVisible();
    await expect(typedBox).toContainText(wrongZh);
    await expect(typedBox).toContainText(expectedPinyin);
  });
});

// ─────────────────────────────────────────────────────────────────────────────
// Group: Green result box title shows what was learned (issue #246)
// ─────────────────────────────────────────────────────────────────────────────
test.describe('Quiz – green result box title (issue #246)', () => {
  test.use({ storageState: 'e2e/.auth/user.json' });

  const SEED_FIRST_ANSWERS = { '你好': 'hello', '谢谢': 'thank you', '再见': 'goodbye' };

  async function useZhToTranslMode(page) {
    await page.request.patch('/api/training-filters', {
      data: { mode: 'zh_to_transl', langs: ['en'], bucket: '', mnemonics: true, components: true, tags: [] },
    });
    await syncNewWordMode(page, 'zh_to_transl');
    return page.addInitScript(() => {
      localStorage.setItem('quizMode', 'zh_to_transl');
      localStorage.setItem('quizLangs', JSON.stringify(['en']));
    });
  }

  test('correct vocabulary answer shows "Word" label in green box, not "Correct"', async ({ page }) => {
    // Mode must be synced (including the new-word intro ladder) before the
    // pre-fetch below, or a still-in-intro word may return a stale mode
    // left over from a previous test's settings (issue #435).
    await useZhToTranslMode(page);
    const cardRes = await page.request.get('/api/quiz/next?mode=zh_to_transl&langs=en');
    expect(cardRes.ok()).toBe(true);
    const card = await cardRes.json();
    const correctAnswer = SEED_FIRST_ANSWERS[card.prompt];
    expect(correctAnswer).toBeTruthy();

    await page.goto('/train');
    await expect(page.locator('#card-area')).toBeVisible({ timeout: 12_000 });
    await expect(page.locator('#prompt-word')).toHaveText(card.prompt);

    await page.locator('#answer-input').fill(correctAnswer);
    await page.locator('#answer-form button[type="submit"]').click();
    await expect(page.locator('#result-icon')).toHaveText('Correct', { timeout: 8_000 });

    // The redesigned result shows the word block itself (Hanzi, pinyin,
    // meanings) under the status title, without a repeated label.
    const wordBlock = page.locator('#word-breakdown .result-word');
    await expect(wordBlock).toBeVisible();
    await expect(wordBlock).toContainText(card.prompt);
    await expect(wordBlock).not.toContainText('Correct', { ignoreCase: true });
  });

  test('wrong vocabulary answer shows "Word" label in green correct-answer box, not "Correct"', async ({ page }) => {
    await useZhToTranslMode(page);
    await page.goto('/train');
    await expect(page.locator('#card-area')).toBeVisible({ timeout: 12_000 });

    await page.locator('#answer-input').fill('xxxxxxxxxxx');
    await page.locator('#answer-form button[type="submit"]').click();
    await expect(page.locator('#result-icon')).toHaveText('Not quite', { timeout: 8_000 });

    const wordBlock = page.locator('#word-breakdown .result-word');
    await expect(wordBlock).toBeVisible();
    await expect(wordBlock).not.toContainText('Correct', { ignoreCase: true });
    await expect(page.locator('#word-breakdown .result-your-answer')).toContainText('xxxxxxxxxxx');
  });

  test('component answer shows "Component" label in green box, not "Character"', async ({ page }) => {
    await page.route('**/api/quiz/next*', async (route) => {
      await route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({
          card_type: 'component',
          prompt: '木',
          pinyin: 'mù',
          is_new: false,
          is_also_word: false,
          definitions: { en: 'wood, tree' },
        }),
      });
    });
    await page.route('**/api/component/answer', async (route) => {
      await route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({
          correct: true,
          correct_answers: { en: 'wood, tree' },
          interval_days: 1,
          total_correct: 1,
          total_attempts: 1,
        }),
      });
    });

    await useZhToTranslMode(page);
    await page.goto('/train');
    await expect(page.locator('#card-area')).toBeVisible({ timeout: 12_000 });
    await expect(page.locator('#prompt-word')).toHaveText('木');

    await page.locator('#answer-input').fill('wood');
    await page.locator('#answer-form button[type="submit"]').click();
    await expect(page.locator('#result-area')).toBeVisible({ timeout: 8_000 });

    const greenLabel = page.locator('#word-breakdown .result-word .tr-eyebrow-sm').first();
    await expect(greenLabel).toBeVisible();
    await expect(greenLabel).toContainText('Component', { ignoreCase: true });
    await expect(greenLabel).not.toContainText('Character', { ignoreCase: true });
  });

  test('component-also-word answer shows "Component & Word" label in green box', async ({ page }) => {
    await page.route('**/api/quiz/next*', async (route) => {
      await route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({
          card_type: 'component',
          prompt: '木',
          pinyin: 'mù',
          is_new: false,
          is_also_word: true,
          definitions: { en: 'wood, tree' },
        }),
      });
    });
    await page.route('**/api/component/answer', async (route) => {
      await route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({
          correct: true,
          correct_answers: { en: 'wood, tree' },
          interval_days: 1,
          total_correct: 1,
          total_attempts: 1,
        }),
      });
    });

    await useZhToTranslMode(page);
    await page.goto('/train');
    await expect(page.locator('#card-area')).toBeVisible({ timeout: 12_000 });

    await page.locator('#answer-input').fill('wood');
    await page.locator('#answer-form button[type="submit"]').click();
    await expect(page.locator('#result-area')).toBeVisible({ timeout: 8_000 });

    const greenLabel = page.locator('#word-breakdown .result-word .tr-eyebrow-sm').first();
    await expect(greenLabel).toBeVisible();
    await expect(greenLabel).toContainText('Component', { ignoreCase: true });
    await expect(greenLabel).not.toContainText('Character', { ignoreCase: true });
  });

  // Regression test for issue #388: a component card following a
  // voice_to_transl word card must show the Chinese character, not stay
  // hidden from the earlier voice-only word card's hide('prompt-word').
  test('component card shows the Chinese character after a voice_to_transl word card', async ({ page }) => {
    let nextCalls = 0;
    await page.route('**/api/quiz/next*', async (route) => {
      nextCalls += 1;
      if (nextCalls === 1) {
        await route.fulfill({
          status: 200,
          contentType: 'application/json',
          body: JSON.stringify({
            word_id: 1,
            mode: 'voice_to_transl',
            prompt: '你好',
            pinyin: 'nǐ hǎo',
          }),
        });
      } else {
        await route.fulfill({
          status: 200,
          contentType: 'application/json',
          body: JSON.stringify({
            card_type: 'component',
            prompt: '木',
            pinyin: 'mù',
            is_new: false,
            is_also_word: false,
            definitions: { en: 'wood, tree' },
          }),
        });
      }
    });
    await page.route('**/api/quiz/answer', async (route) => {
      await route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ correct: true, correct_answers: ['hello'], interval_days: 1 }),
      });
    });

    await useZhToTranslMode(page);
    await page.goto('/train');
    await expect(page.locator('#card-area')).toBeVisible({ timeout: 12_000 });
    await expect(page.locator('#prompt-word')).toBeHidden();

    await page.locator('#answer-input').fill('hello');
    await page.locator('#answer-form button[type="submit"]').click();
    await expect(page.locator('#result-area')).toBeVisible({ timeout: 8_000 });
    await page.locator('#next-btn').click();

    await expect(page.locator('#card-area')).toBeVisible({ timeout: 8_000 });
    await expect(page.locator('#prompt-word')).toBeVisible();
    await expect(page.locator('#prompt-word')).toHaveText('木');
  });
});

// ─────────────────────────────────────────────────────────────────────────────
// Group: Auto-play sound toggle (issue: auto-play-sound)
// ─────────────────────────────────────────────────────────────────────────────
test.describe('Quiz – auto-play sound toggle', () => {
  test.use({ storageState: 'e2e/.auth/user.json' });

  async function useZhToTranslMode(page) {
    await page.request.patch('/api/training-filters', {
      data: { mode: 'zh_to_transl', langs: ['en'], bucket: '', mnemonics: true, components: true, tags: [] },
    });
    await syncNewWordMode(page, 'zh_to_transl');
    return page.addInitScript(() => {
      localStorage.setItem('quizMode', 'zh_to_transl');
      localStorage.setItem('quizLangs', JSON.stringify(['en']));
    });
  }

  async function useTranslToZhMode(page) {
    await page.request.patch('/api/training-filters', {
      data: { mode: 'transl_to_zh', langs: ['en'], bucket: '', mnemonics: true, components: true, tags: [] },
    });
    await syncNewWordMode(page, 'transl_to_zh');
    return page.addInitScript(() => {
      localStorage.setItem('quizMode', 'transl_to_zh');
      localStorage.setItem('quizLangs', JSON.stringify(['en']));
    });
  }

  test('auto-play toggle is visible and off by default', async ({ page }) => {
    await page.goto('/train');
    await expect(page.locator('#autoplay-toggle-btn')).toBeVisible();
    await expect(page.locator('#autoplay-toggle-btn')).toHaveAttribute('aria-pressed', 'false');
  });

  test('clicking the toggle arms auto-play and updates aria-pressed', async ({ page }) => {
    await page.goto('/train');
    const btn = page.locator('#autoplay-toggle-btn');
    await btn.click();
    await expect(btn).toHaveAttribute('aria-pressed', 'true');
  });

  test('enabling auto-play triggers an audio request when the next zh_to_transl card loads', async ({ page }) => {
    const audioRequests = [];
    await page.route('**/api/audio/**', (route) => {
      audioRequests.push(route.request().url());
      route.fulfill({ status: 200, contentType: 'audio/mpeg', body: Buffer.alloc(0) });
    });

    await useZhToTranslMode(page);
    await page.goto('/train');
    await expect(page.locator('#card-area')).toBeVisible({ timeout: 12_000 });

    await page.locator('#autoplay-toggle-btn').click();
    await expect(page.locator('#autoplay-toggle-btn')).toHaveAttribute('aria-pressed', 'true');

    // No audio yet — enabling the toggle must not play the already-shown card.
    expect(audioRequests.length).toBe(0);

    // Answer to advance to the next card, which should auto-play.
    await page.locator('#answer-input').fill('xxxxxxxxxxx');
    await page.locator('#answer-form button[type="submit"]').click();
    await expect(page.locator('#result-area')).toBeVisible({ timeout: 8_000 });
    await page.locator('#next-btn').click();
    await expect(page.locator('#card-area')).toBeVisible({ timeout: 8_000 });

    await expect.poll(() => audioRequests.length, { timeout: 5_000 }).toBeGreaterThan(0);
  });

  test('auto-play never fires for the transl_to_zh prompt, even when enabled (would reveal the answer)', async ({ page }) => {
    const audioRequests = [];
    await page.route('**/api/audio/**', (route) => {
      audioRequests.push(route.request().url());
      route.fulfill({ status: 200, contentType: 'audio/mpeg', body: Buffer.alloc(0) });
    });

    await useTranslToZhMode(page);
    await page.goto('/train');
    await expect(page.locator('#card-area')).toBeVisible({ timeout: 12_000 });

    await page.locator('#autoplay-toggle-btn').click();
    await expect(page.locator('#autoplay-toggle-btn')).toHaveAttribute('aria-pressed', 'true');

    // Give any (incorrect) auto-play a moment to fire before asserting silence.
    await page.waitForTimeout(500);
    expect(audioRequests.length).toBe(0);
  });

  // issue #259: transl_to_zh never auto-plays the prompt (would reveal the
  // answer), but once the card is solved the result screen shows the Chinese
  // answer anyway — so with auto-play on, it should be read out there.
  test('auto-play reads out the Chinese answer on the transl_to_zh result screen after answering (issue #259)', async ({ page }) => {
    const audioRequests = [];
    await page.route('**/api/audio/**', (route) => {
      audioRequests.push(route.request().url());
      route.fulfill({ status: 200, contentType: 'audio/mpeg', body: Buffer.alloc(0) });
    });

    await useTranslToZhMode(page);
    await page.goto('/train');
    await expect(page.locator('#card-area')).toBeVisible({ timeout: 12_000 });

    await page.locator('#autoplay-toggle-btn').click();
    await expect(page.locator('#autoplay-toggle-btn')).toHaveAttribute('aria-pressed', 'true');

    await page.locator('#answer-input').fill('xxxxxxxxxxx');
    await page.locator('#answer-form button[type="submit"]').click();
    await expect(page.locator('#result-area')).toBeVisible({ timeout: 8_000 });

    await expect.poll(() => audioRequests.length, { timeout: 5_000 }).toBeGreaterThan(0);
  });

  test('auto-play does not reveal the answer while a transl_to_zh result is still ambiguous', async ({ page }) => {
    const audioRequests = [];
    await page.route('**/api/audio/**', (route) => {
      audioRequests.push(route.request().url());
      route.fulfill({ status: 200, contentType: 'audio/mpeg', body: Buffer.alloc(0) });
    });

    await useTranslToZhMode(page);
    await page.goto('/train');
    await expect(page.locator('#card-area')).toBeVisible({ timeout: 12_000 });

    await page.locator('#autoplay-toggle-btn').click();
    await expect(page.locator('#autoplay-toggle-btn')).toHaveAttribute('aria-pressed', 'true');

    await page.locator('#answer-input').fill('xxxxxxxxxxx');
    await page.locator('#answer-form button[type="submit"]').click();
    await expect(page.locator('#result-area')).toBeVisible({ timeout: 8_000 });

    if (await page.locator('#disambig-form').isVisible().catch(() => false)) {
      await page.waitForTimeout(500);
      expect(audioRequests.length).toBe(0);
    }
  });

  // issue #272: when question-screen autoplay is suppressed (blur guard fires
  // for a component card with no pinyin + no_auto_voice_on_blur setting), the
  // result screen must pick up the audio instead.
  test('auto-play fires on the component result screen when question-screen audio was suppressed (issue #272)', async ({ page }) => {
    const audioRequests = [];
    await page.route('**/api/audio/**', (route) => {
      audioRequests.push(route.request().url());
      route.fulfill({ status: 200, contentType: 'audio/mpeg', body: Buffer.alloc(0) });
    });

    // Component card with no pinyin → blur guard suppresses question-screen autoplay
    // when no_auto_voice_on_blur is enabled.
    await page.route('**/api/quiz/next*', async (route) => {
      await route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({
          card_type: 'component',
          prompt: '木',
          pinyin: null,
          is_new: false,
          is_also_word: false,
          definitions: { en: 'wood, tree' },
        }),
      });
    });
    await page.route('**/api/component/answer', async (route) => {
      await route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({
          correct: false,
          correct_answers: { en: 'wood, tree' },
          interval_days: 1,
          total_correct: 0,
          total_attempts: 1,
        }),
      });
    });

    // Enable blur suppression so autoPlayCard returns early without setting questionAutoPlayed.
    await page.request.patch('/api/settings', { data: { no_auto_voice_on_blur: true } });

    await useZhToTranslMode(page);
    await page.goto('/train');
    await expect(page.locator('#card-area')).toBeVisible({ timeout: 12_000 });

    await page.locator('#autoplay-toggle-btn').click();
    await expect(page.locator('#autoplay-toggle-btn')).toHaveAttribute('aria-pressed', 'true');

    // Question screen: no audio should fire (blur guard suppressed it).
    await page.waitForTimeout(400);
    expect(audioRequests.length).toBe(0);

    // Submit a wrong answer to get to the result screen.
    await page.locator('#answer-input').fill('xxxx');
    await page.locator('#answer-form button[type="submit"]').click();
    await expect(page.locator('#result-area')).toBeVisible({ timeout: 8_000 });

    // Result screen should now fire the audio that was skipped on the question screen.
    await expect.poll(() => audioRequests.length, { timeout: 5_000 }).toBeGreaterThan(0);
    expect(audioRequests[0]).toContain('/api/audio/component/');

    // Restore default setting.
    await page.request.patch('/api/settings', { data: { no_auto_voice_on_blur: false } });
  });

  test('auto-play toggle resets to off after a page reload', async ({ page }) => {
    await page.goto('/train');
    await page.locator('#autoplay-toggle-btn').click();
    await expect(page.locator('#autoplay-toggle-btn')).toHaveAttribute('aria-pressed', 'true');

    await page.reload();
    await expect(page.locator('#autoplay-toggle-btn')).toHaveAttribute('aria-pressed', 'false');
  });
});

test.describe('Quiz – fullscreen toggle', () => {
  test.use({ storageState: 'e2e/.auth/user.json' });

  test('fullscreen toggle button is visible and off by default', async ({ page }) => {
    await page.goto('/train');
    await expect(page.locator('#fullscreen-toggle-btn')).toBeVisible();
    await expect(page.locator('#fullscreen-toggle-btn')).toHaveAttribute('aria-pressed', 'false');
  });
});

// ─────────────────────────────────────────────────────────────────────────────
// Group: Chinese (no sound) → Translation mode
// ─────────────────────────────────────────────────────────────────────────────
test.describe('Quiz – Chinese (no sound) mode', () => {
  test.use({ storageState: 'e2e/.auth/user.json' });

  async function useNoSoundMode(page) {
    await page.request.patch('/api/training-filters', {
      data: { mode: 'zh_to_transl_no_sound', langs: ['en'], bucket: '', mnemonics: true, components: true, tags: [] },
    });
    await syncNewWordMode(page, 'zh_to_transl_no_sound');
    return page.addInitScript(() => {
      localStorage.setItem('quizMode', 'zh_to_transl_no_sound');
      localStorage.setItem('quizLangs', JSON.stringify(['en']));
    });
  }

  test('shows the Chinese prompt with the play button hidden', async ({ page }) => {
    // Mode must be synced (including the new-word intro ladder) before the
    // pre-fetch below, or a still-in-intro word may return a stale mode
    // left over from a previous test's settings (issue #435).
    await useNoSoundMode(page);
    const cardRes = await page.request.get('/api/quiz/next?mode=zh_to_transl_no_sound&langs=en');
    expect(cardRes.ok()).toBe(true);
    const card = await cardRes.json();
    expect(card.mode).toBe('zh_to_transl_no_sound');
    expect(['你好', '谢谢', '再见']).toContain(card.prompt);

    await page.goto('/train');
    await expect(page.locator('#card-area')).toBeVisible({ timeout: 12_000 });
    await expect(page.locator('#prompt-word')).toHaveText(card.prompt);
    await expect(page.locator('#play-btn')).not.toBeVisible();
  });

  test('auto-play never fires on the question screen in this mode, even when the toggle is enabled', async ({ page }) => {
    const audioRequests = [];
    await page.route('**/api/audio/**', (route) => {
      audioRequests.push(route.request().url());
      route.fulfill({ status: 200, contentType: 'audio/mpeg', body: Buffer.alloc(0) });
    });

    await useNoSoundMode(page);
    await page.goto('/train');
    await expect(page.locator('#card-area')).toBeVisible({ timeout: 12_000 });

    await page.locator('#autoplay-toggle-btn').click();
    await expect(page.locator('#autoplay-toggle-btn')).toHaveAttribute('aria-pressed', 'true');

    // Question screen must stay silent — no audio before the answer is submitted.
    await page.waitForTimeout(400);
    expect(audioRequests.length).toBe(0);
  });

  // issue #272: the "no sound" applies only to the question screen (hiding the
  // prompt audio). Once the answer is revealed on the result screen, autoplay
  // should fire just like any other mode.
  test('auto-play fires on the result screen for zh_to_transl_no_sound (issue #272)', async ({ page }) => {
    const audioRequests = [];
    await page.route('**/api/audio/**', (route) => {
      audioRequests.push(route.request().url());
      route.fulfill({ status: 200, contentType: 'audio/mpeg', body: Buffer.alloc(0) });
    });

    await useNoSoundMode(page);
    await page.goto('/train');
    await expect(page.locator('#card-area')).toBeVisible({ timeout: 12_000 });

    await page.locator('#autoplay-toggle-btn').click();
    await expect(page.locator('#autoplay-toggle-btn')).toHaveAttribute('aria-pressed', 'true');

    await page.locator('#answer-input').fill('xxxxxxxxxxx');
    await page.locator('#answer-form button[type="submit"]').click();
    await expect(page.locator('#result-area')).toBeVisible({ timeout: 8_000 });

    await expect.poll(() => audioRequests.length, { timeout: 5_000 }).toBeGreaterThan(0);
  });

  test('result screen play button still works after answering (no-sound only applies to the prompt phase)', async ({ page }) => {
    const audioRequests = [];
    await page.route('**/api/audio/**', (route) => {
      audioRequests.push(route.request().url());
      route.fulfill({ status: 200, contentType: 'audio/mpeg', body: Buffer.alloc(0) });
    });

    await useNoSoundMode(page);
    await page.goto('/train');
    await expect(page.locator('#card-area')).toBeVisible({ timeout: 12_000 });

    await page.locator('#answer-input').fill('xxxxxxxxxxx');
    await page.locator('#answer-form button[type="submit"]').click();
    await expect(page.locator('#result-area')).toBeVisible({ timeout: 8_000 });

    const playBtn = page.locator('#word-breakdown .result-inline-play');
    await expect(playBtn).toBeVisible();
    await playBtn.click();
    await page.waitForTimeout(300);
    expect(audioRequests.length).toBeGreaterThan(0);
  });

  test('the session sheet mode chip selects the mode and persists it', async ({ page }) => {
    await page.goto('/train');
    await page.locator('#open-filter-overlay').click();
    await page.locator('.overlay-mode-btn[data-mode="zh_to_transl_no_sound"]').click();
    await page.locator('#filter-overlay-close').click();

    await expect.poll(() =>
      page.evaluate(() => localStorage.getItem('quizMode'))
    ).toBe('zh_to_transl_no_sound');

    await page.reload();
    await expect(page.locator('.overlay-mode-btn[data-mode="zh_to_transl_no_sound"]')).toHaveAttribute('aria-pressed', 'true');
    await expect(page.locator('#session-chip-label')).toContainText('Chinese (no sound)');
  });

  test('answering correctly grades the same as zh_to_transl', async ({ page }) => {
    const cardRes = await page.request.get('/api/quiz/next?mode=zh_to_transl_no_sound&langs=en');
    const card = await cardRes.json();
    const correctAnswer = SEED_TRANSLATIONS[card.prompt]?.[0];
    expect(correctAnswer).toBeTruthy();

    await useNoSoundMode(page);
    await page.goto('/train');
    await expect(page.locator('#card-area')).toBeVisible({ timeout: 12_000 });
    await expect(page.locator('#prompt-word')).toHaveText(card.prompt);

    await page.locator('#answer-input').fill(correctAnswer);
    await page.locator('#answer-form button[type="submit"]').click();
    await expect(page.locator('#result-icon')).toHaveText('Correct', { timeout: 8_000 });
  });
});

// ─────────────────────────────────────────────────────────────────────────────
// Group: Bucket-change growth indicator + celebration interstitial
//
// Mocks the /api/quiz/answer response to inject a tier change (Learning →
// Practicing) so the test doesn't depend on the real graduation/accuracy
// timing needed to organically cross a tier boundary. This isolates the
// frontend behaviour under test: the growth-icon indicator on the result
// screen, and the celebration interstitial gated by celebrate_bucket_change.
// ─────────────────────────────────────────────────────────────────────────────
test.describe('Quiz – celebrate bucket change setting', () => {
  test.use({ storageState: 'e2e/.auth/user.json' });

  async function useZhToTranslMode(page) {
    await page.request.patch('/api/training-filters', {
      data: { mode: 'zh_to_transl', langs: ['en'], bucket: '', mnemonics: true, components: true, tags: [] },
    });
    await syncNewWordMode(page, 'zh_to_transl');
    return page.addInitScript(() => {
      localStorage.setItem('quizMode', 'zh_to_transl');
      localStorage.setItem('quizLangs', JSON.stringify(['en']));
    });
  }

  async function mockTierChangeAnswer(page, correct = true) {
    await page.route('**/api/quiz/answer', async (route) => {
      const response = await route.fetch();
      const json = await response.json();
      await route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ ...json, correct, tier: 'Practicing', prev_tier: 'Learning' }),
      });
    });
  }

  // /api/quiz/next picks among several due cards, so a card peeked via the API
  // can differ from the one the page loads. Read the prompt from the page instead.
  async function submitAnswerAndWait(page, answerFor) {
    await useZhToTranslMode(page);
    await page.goto('/train');
    await expect(page.locator('#card-area')).toBeVisible({ timeout: 12_000 });
    await expect(page.locator('#prompt-word')).not.toBeEmpty();
    const prompt = (await page.locator('#prompt-word').textContent()).trim();
    const answer = typeof answerFor === 'function' ? answerFor(prompt) : answerFor;
    expect(answer).toBeTruthy();

    await page.locator('#answer-input').fill(answer);
    await page.locator('#answer-form button[type="submit"]').click();
  }

  async function submitCorrectAnswer(page) {
    await submitAnswerAndWait(page, (prompt) => SEED_TRANSLATIONS[prompt]?.[0]);
  }

  test('celebration screen appears before the result screen, then reveals it after Continue', async ({ page }) => {
    const settingsRes = await page.request.get('/api/settings');
    const originalSettings = await settingsRes.json();
    await page.request.patch('/api/settings', { data: { ...originalSettings, celebrate_bucket_change: true } });

    try {
      await mockTierChangeAnswer(page);
      await submitCorrectAnswer(page);

      // Celebration appears immediately, BEFORE the correct/wrong result screen.
      await expect(page.locator('#celebration-screen')).toBeVisible({ timeout: 8_000 });
      await expect(page.locator('#result-area')).not.toBeVisible();
      await expect(page.locator('#celebration-transition')).toContainText('Learning');
      await expect(page.locator('#celebration-transition')).toContainText('Practicing');

      // Continuing reveals the result screen, with a single tier icon (not the full ladder).
      await page.locator('#celebration-continue-btn').click();
      await expect(page.locator('#celebration-screen')).not.toBeVisible();
      await expect(page.locator('#result-area')).toBeVisible();
      await expect(page.locator('#result-icon')).toHaveText('Correct');
      await expect(page.locator('#bucket-info .tier-icon')).toHaveCount(1);
      await expect(page.locator('#bucket-info .tier-icon')).toHaveAttribute('title', 'Practicing');

      // Next now behaves normally — straight to the next card, no second celebration.
      await page.locator('#next-btn').click();
      await expect(page.locator('#result-area')).not.toBeVisible();
      await expect(page.locator('#celebration-screen')).not.toBeVisible();
    } finally {
      await page.request.patch('/api/settings', { data: originalSettings });
    }
  });

  test('celebration screen never appears when the setting is disabled (default)', async ({ page }) => {
    await mockTierChangeAnswer(page);
    await submitCorrectAnswer(page);

    await expect(page.locator('#result-icon')).toHaveText('Correct', { timeout: 8_000 });
    await expect(page.locator('#celebration-screen')).not.toBeVisible();
  });

  test('the tier icon also shows on a wrong answer, and celebration never fires for a tier drop', async ({ page }) => {
    const settingsRes = await page.request.get('/api/settings');
    const originalSettings = await settingsRes.json();
    await page.request.patch('/api/settings', { data: { ...originalSettings, celebrate_bucket_change: true } });

    try {
      await mockTierChangeAnswer(page, false);
      await submitAnswerAndWait(page, 'xxxxxxxxxxx');

      // Result appears directly — no celebration screen in between, even
      // though the mocked response carries a (downward) tier change.
      await expect(page.locator('#result-icon')).toHaveText('Not quite', { timeout: 8_000 });
      await expect(page.locator('#celebration-screen')).not.toBeVisible();

      // The icon still appears on a wrong-answer result screen.
      await expect(page.locator('#bucket-info')).toBeVisible();
      await expect(page.locator('#bucket-info .tier-icon')).toHaveCount(1);
    } finally {
      await page.request.patch('/api/settings', { data: originalSettings });
    }
  });
});

// ─────────────────────────────────────────────────────────────────────────────
// Group: Retype required after a wrong answer (wrong_answer_retry_mode setting,
// issue #346 — "off" / "matched" [only the field(s) the card direction tested]
// / "both" [always retype Chinese and translation])
// ─────────────────────────────────────────────────────────────────────────────
test.describe('Quiz – retype on wrong answer', () => {
  test.use({ storageState: 'e2e/.auth/user.json' });

  async function useZhToTranslMode(page) {
    await page.request.patch('/api/training-filters', {
      data: { mode: 'zh_to_transl', langs: ['en'], bucket: '', mnemonics: true, components: true, tags: [] },
    });
    await syncNewWordMode(page, 'zh_to_transl');
    return page.addInitScript(() => {
      localStorage.setItem('quizMode', 'zh_to_transl');
      localStorage.setItem('quizLangs', JSON.stringify(['en']));
    });
  }

  async function useTranslToZhMode(page) {
    await page.request.patch('/api/training-filters', {
      data: { mode: 'transl_to_zh', langs: ['en'], bucket: '', mnemonics: true, components: true, tags: [] },
    });
    await syncNewWordMode(page, 'transl_to_zh');
    return page.addInitScript(() => {
      localStorage.setItem('quizMode', 'transl_to_zh');
      localStorage.setItem('quizLangs', JSON.stringify(['en']));
    });
  }

  test('retype gate is not shown when the setting is off (default)', async ({ page }) => {
    await useZhToTranslMode(page);
    await page.goto('/train');
    await expect(page.locator('#card-area')).toBeVisible({ timeout: 12_000 });

    await page.locator('#answer-input').fill('xxxxxxxxxxx');
    await page.locator('#answer-form button[type="submit"]').click();
    await expect(page.locator('#result-icon')).toHaveText('Not quite', { timeout: 8_000 });

    await expect(page.locator('#wrong-retype-area')).not.toBeVisible();
    await expect(page.locator('#next-btn')).toBeEnabled();
  });

  test('"both" mode requires retyping the Chinese word and translation before Next is enabled', async ({ page }) => {
    const settingsRes = await page.request.get('/api/settings');
    const originalSettings = await settingsRes.json();
    await page.request.patch('/api/settings', { data: { ...originalSettings, wrong_answer_retry_mode: 'both' } });

    try {
      await useZhToTranslMode(page);

      const cardRes = await page.request.get('/api/quiz/next?mode=zh_to_transl&langs=en');
      expect(cardRes.ok()).toBe(true);
      const card = await cardRes.json();
      const correctAnswer = SEED_TRANSLATIONS[card.prompt]?.[0];
      expect(correctAnswer).toBeTruthy();

      await page.goto('/train');
      await expect(page.locator('#card-area')).toBeVisible({ timeout: 12_000 });
      await expect(page.locator('#prompt-word')).toHaveText(card.prompt);

      await page.locator('#answer-input').fill('xxxxxxxxxxx');
      await page.locator('#answer-form button[type="submit"]').click();
      await expect(page.locator('#result-icon')).toHaveText('Not quite', { timeout: 8_000 });

      // The retype gate must appear, showing BOTH fields, and block Next until resolved.
      await expect(page.locator('#wrong-retype-area')).toBeVisible();
      await expect(page.locator('#wrong-retype-zh-group')).toBeVisible();
      await expect(page.locator('#wrong-retype-trans-group')).toBeVisible();
      await expect(page.locator('#next-btn')).toBeDisabled();
      // Issue #549: the field hints sit inside the inputs as placeholders,
      // not as labels above them. The meaning field names the answer language.
      await expect(page.locator('#wrong-retype-zh-input')).toHaveAttribute('placeholder', 'Type Chinese');
      await expect(page.locator('#wrong-retype-trans-input')).toHaveAttribute('placeholder', 'Type English');
      await expect(page.locator('#wrong-retype-zh-group')).not.toContainText('Type the Chinese');
      await expect(page.locator('#wrong-retype-trans-group')).not.toContainText('Type the meaning');
      await captureForPR(page, 'wrong-answer-retry-both-fields');

      // Typing a wrong word/translation must not unlock it.
      await page.locator('#wrong-retype-zh-input').fill('xxx');
      await page.locator('#wrong-retype-trans-input').fill('xxx');
      await expect(page.locator('#next-btn')).toBeDisabled();

      // Typing the correct Chinese word and translation unlocks Next.
      // The explicit dispatchEvent('input') after fill() guards against fill()
      // racing the page's own setTimeout(..., 50)-based auto-focus of this
      // input (see train-result.js) — the same CI flake pattern fixed for the
      // issue #348 regression test below.
      await page.locator('#wrong-retype-zh-input').fill(card.prompt);
      await page.locator('#wrong-retype-zh-input').dispatchEvent('input');
      await page.locator('#wrong-retype-trans-input').fill(correctAnswer);
      await page.locator('#wrong-retype-trans-input').dispatchEvent('input');
      await expect(page.locator('#next-btn')).toBeEnabled({ timeout: 8_000 });

      await page.locator('#next-btn').click();
      await expect(page.locator('#result-area')).not.toBeVisible({ timeout: 8_000 });
    } finally {
      await page.request.patch('/api/settings', { data: originalSettings });
    }
  });

  // Issue #550: component cards get the same retype gate as word cards, also
  // on the "That's a different word" mix-up screen.
  async function mockWrongComponentAnswer(page, confusedWith) {
    await page.route('**/api/quiz/next*', route => route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({
        card_type: 'component', prompt: '木', pinyin: 'mù', is_new: false, is_also_word: false,
        definitions: { en: 'tree; wood, timber' },
      }),
    }));
    await page.route('**/api/component/answer', route => route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({
        correct: false,
        correct_answers: { en: 'tree; wood, timber' },
        interval_days: 1, total_correct: 3, total_attempts: 5,
        confused_with: confusedWith,
      }),
    }));
  }

  for (const [name, confusedWith, title] of [
    ['mix-up', {
      zh_kind: 'component', zh_component: '木', zh_text: '木', zh_pinyin: 'mù',
      confused_with_kind: 'component', confused_with_component: '本', confused_with_id: 0,
      confused_with_text: '本', confused_with_pinyin: 'běn',
      confused_with_translations: { en: ['root', 'origin'] },
      mode: 'zh_pinyin_to_transl', count: 1, last_seen: new Date().toISOString(),
    }, 'That’s a different word'],
    ['wrong', null, 'Not quite'],
  ]) {
    test(`component ${name} answer requires retyping the meaning before Next is enabled`, async ({ page }) => {
      const settingsRes = await page.request.get('/api/settings');
      const originalSettings = await settingsRes.json();
      await page.request.patch('/api/settings', { data: { ...originalSettings, wrong_answer_retry_mode: 'matched' } });

      try {
        await mockWrongComponentAnswer(page, confusedWith);
        await useZhToTranslMode(page);
        await page.goto('/train');
        await expect(page.locator('#card-area')).toBeVisible({ timeout: 12_000 });
        await expect(page.locator('#prompt-word')).toHaveText('木');

        await page.locator('#answer-input').fill('root');
        await page.locator('#answer-form button[type="submit"]').click();
        await expect(page.locator('#result-icon')).toHaveText(title, { timeout: 8_000 });

        await expect(page.locator('#wrong-retype-area')).toBeVisible();
        await expect(page.locator('#wrong-retype-zh-group')).not.toBeVisible();
        await expect(page.locator('#wrong-retype-trans-group')).toBeVisible();
        await expect(page.locator('#wrong-retype-trans-input')).toHaveAttribute('placeholder', 'Type English');
        await expect(page.locator('#wrong-retype-trans-group')).not.toContainText('Type the meaning');
        await expect(page.locator('#next-btn')).toBeDisabled();
        await captureForPR(page, `train-component-${name}-retype`);

        await page.locator('#wrong-retype-trans-input').fill('root');
        await page.locator('#wrong-retype-trans-input').dispatchEvent('input');
        await expect(page.locator('#next-btn')).toBeDisabled();

        // Any single meaning of the component unlocks Next; ";" separates meanings.
        await page.locator('#wrong-retype-trans-input').fill('wood');
        await page.locator('#wrong-retype-trans-input').dispatchEvent('input');
        await expect(page.locator('#next-btn')).toBeEnabled({ timeout: 8_000 });
      } finally {
        await page.request.patch('/api/settings', { data: originalSettings });
      }
    });
  }

  // Issue #527: Enter in a retype field must continue once the gate is satisfied.
  test('Enter in the retype field continues once the correct answer is typed', async ({ page }) => {
    const settingsRes = await page.request.get('/api/settings');
    const originalSettings = await settingsRes.json();
    await page.request.patch('/api/settings', { data: { ...originalSettings, wrong_answer_retry_mode: 'both' } });

    try {
      await useZhToTranslMode(page);
      const cardRes = await page.request.get('/api/quiz/next?mode=zh_to_transl&langs=en');
      const card = await cardRes.json();
      const correctAnswer = SEED_TRANSLATIONS[card.prompt]?.[0];
      expect(correctAnswer).toBeTruthy();

      await page.goto('/train');
      await expect(page.locator('#card-area')).toBeVisible({ timeout: 12_000 });
      await page.locator('#answer-input').fill('xxxxxxxxxxx');
      await page.locator('#answer-form button[type="submit"]').click();
      await expect(page.locator('#wrong-retype-area')).toBeVisible({ timeout: 8_000 });

      // Gate not satisfied yet: Enter must not continue.
      await page.locator('#wrong-retype-zh-input').fill('xxx');
      await page.locator('#wrong-retype-zh-input').press('Enter');
      await expect(page.locator('#result-area')).toBeVisible();

      await page.locator('#wrong-retype-zh-input').fill(card.prompt);
      await page.locator('#wrong-retype-zh-input').dispatchEvent('input');
      await page.locator('#wrong-retype-trans-input').fill(correctAnswer);
      await page.locator('#wrong-retype-trans-input').dispatchEvent('input');
      await expect(page.locator('#next-btn')).toBeEnabled({ timeout: 8_000 });
      await page.locator('#wrong-retype-trans-input').press('Enter');
      await expect(page.locator('#result-area')).not.toBeVisible({ timeout: 8_000 });
    } finally {
      await page.request.patch('/api/settings', { data: originalSettings });
    }
  });

  // Regression test for issue #389: the "Accept as correct (typo)" button was
  // unconditionally hidden whenever the retype gate is active, even for a
  // 1-character-off typo that accept_correct_mode: 'typo' should still offer.
  // Clicking it must still advance straight to the next card (bypassing the
  // retype requirement), same as when the retype gate is off.
  //
  // A fresh isolated user + word is required (mirrors the adjacent issue
  // #372 test): the shared main user's rotating 3-word pool made this test
  // flaky under CI timing — a card pre-fetched via a read-only GET could
  // land on a different word than the one the page itself requests a moment
  // later once due-dates for the shared pool have drifted from many earlier
  // tests. An isolated user with exactly one word removes that ambiguity.
  test('"Accept as correct (typo)" button still shows and advances when the retype gate is active (issue #389)', async ({ page }) => {
    const email = `e2e-389-${Date.now()}-${Math.random().toString(36).slice(2)}@test.local`;
    const regRes = await page.request.post('/api/register', {
      data: { email, password: 'Issue389Test123!' },
    });
    expect(regRes.ok()).toBeTruthy();

    const seedRes = await page.request.post('/api/words', {
      data: {
        zh_text: '橙子',
        pinyin: 'chéngzi',
        translations: { en: ['orange'] },
        tags: [],
        start_training: true,
      },
    });
    expect(seedRes.ok()).toBeTruthy();

    const settingsRes = await page.request.get('/api/settings');
    const originalSettings = await settingsRes.json();
    await page.request.patch('/api/settings', { data: { ...originalSettings, wrong_answer_retry_mode: 'both', accept_correct_mode: 'typo' } });

    await page.request.patch('/api/training-filters', {
      data: { mode: 'zh_to_transl', langs: ['en'], bucket: '', mnemonics: true, components: true, tags: [] },
    });
    // The freshly seeded word stays in the new-word intro ladder for its
    // first few reviews regardless of start_training, and that ladder always
    // follows new_word_mode_0/1/2 rather than the training-filters mode
    // above (issue #435) — sync it too, or the prompt direction is wrong.
    await syncNewWordMode(page, 'zh_to_transl');
    await page.addInitScript(() => {
      localStorage.setItem('quizMode', 'zh_to_transl');
      localStorage.setItem('quizLangs', JSON.stringify(['en']));
    });

    await page.goto('/train');
    await expect(page.locator('#card-area')).toBeVisible({ timeout: 12_000 });
    await expect(page.locator('#prompt-word')).toHaveText('橙子');

    const typoAnswer = 'orang'; // one character short — levenshtein distance 1 from 'orange'
    await page.locator('#answer-input').fill(typoAnswer);
    await page.locator('#answer-form button[type="submit"]').click();
    await expect(page.locator('#result-icon')).toHaveText('Not quite', { timeout: 8_000 });

    // Retype gate is showing (proves the suppression path is exercised)...
    await expect(page.locator('#wrong-retype-area')).toBeVisible();
    // ...but the typo-accept button must still be offered.
    await expect(page.locator('#accept-correct-btn')).toBeVisible();
    await page.locator('#accept-correct-btn').scrollIntoViewIfNeeded();
    await captureForPR(page, 'accept-typo-with-retype-gate');

    // Clicking it advances straight to the next card without retyping.
    await page.locator('#accept-correct-btn').click();
    await expect(page.locator('#result-area')).not.toBeVisible({ timeout: 8_000 });
  });

  // The server used to reject accept-correct for voice_to_transl with 400,
  // so the button was shown on voice-only cards but did nothing.
  test('"Accept as correct" works on a voice-only card', async ({ page }) => {
    const email = `e2e-voice-accept-${Date.now()}-${Math.random().toString(36).slice(2)}@test.local`;
    const regRes = await page.request.post('/api/register', {
      data: { email, password: 'VoiceAcceptTest123!' },
    });
    expect(regRes.ok()).toBeTruthy();

    const seedRes = await page.request.post('/api/words', {
      data: {
        zh_text: '橙子',
        pinyin: 'chéngzi',
        translations: { en: ['orange'] },
        tags: [],
        start_training: true,
      },
    });
    expect(seedRes.ok()).toBeTruthy();

    const settingsRes = await page.request.get('/api/settings');
    const originalSettings = await settingsRes.json();
    await page.request.patch('/api/settings', { data: { ...originalSettings, accept_correct_mode: 'typo' } });
    await page.request.patch('/api/training-filters', {
      data: { mode: 'voice_to_transl', langs: ['en'], bucket: '', mnemonics: true, components: true, tags: [] },
    });
    await syncNewWordMode(page, 'voice_to_transl');
    await page.addInitScript(() => {
      localStorage.setItem('quizMode', 'voice_to_transl');
      localStorage.setItem('quizLangs', JSON.stringify(['en']));
    });

    await page.goto('/train');
    await expect(page.locator('#card-area')).toBeVisible({ timeout: 12_000 });
    await expect(page.locator('#prompt-word')).not.toBeVisible();

    await page.locator('#answer-input').fill('orang');
    await page.locator('#answer-form button[type="submit"]').click();
    await expect(page.locator('#result-icon')).toHaveText('Not quite', { timeout: 8_000 });

    const acceptRes = page.waitForResponse(r => r.url().includes('/api/quiz/accept-correct'));
    await page.locator('#accept-correct-btn').scrollIntoViewIfNeeded();
    await page.locator('#accept-correct-btn').click();
    expect((await acceptRes).status()).toBe(200);
    await expect(page.locator('#result-area')).not.toBeVisible({ timeout: 8_000 });
  });

  // Regression test for issue #372: the same #346 refactor that regressed
  // #389 also silently re-hid "Add as translation" under the retype gate.
  // It must stay offered, and clicking it must still advance straight to
  // the next card without requiring a retype.
  //
  // A fresh isolated user + word is required (mirrors the issue #348 test
  // below): the shared main user only rotates through 3 seed words, and an
  // earlier test in this file ('"add as correct" button auto-advances...')
  // submits this exact same literal wrong answer against that shared pool
  // and clicks "Add as translation" too — which permanently records it as
  // an accepted translation for whichever word it drew. If this test then
  // drew the same word, its "wrong answer" would now grade as correct.
  test('"Add as translation" button still shows and advances when the retype gate is active (issue #372)', async ({ page }) => {
    const email = `e2e-add-translation-${Date.now()}-${Math.random().toString(36).slice(2)}@test.local`;
    const regRes = await page.request.post('/api/register', {
      data: { email, password: 'AddTranslationTest123!' },
    });
    expect(regRes.ok()).toBeTruthy();

    const seedRes = await page.request.post('/api/words', {
      data: {
        zh_text: '苹果',
        pinyin: 'píngguǒ',
        translations: { en: ['apple'] },
        tags: [],
        start_training: true,
      },
    });
    expect(seedRes.ok()).toBeTruthy();

    const settingsRes = await page.request.get('/api/settings');
    const originalSettings = await settingsRes.json();
    await page.request.patch('/api/settings', { data: { ...originalSettings, wrong_answer_retry_mode: 'both' } });

    await page.request.patch('/api/training-filters', {
      data: { mode: 'zh_to_transl', langs: ['en'], bucket: '', mnemonics: true, components: true, tags: [] },
    });
    await syncNewWordMode(page, 'zh_to_transl');
    await page.addInitScript(() => {
      localStorage.setItem('quizMode', 'zh_to_transl');
      localStorage.setItem('quizLangs', JSON.stringify(['en']));
    });

    await page.goto('/train');
    await expect(page.locator('#card-area')).toBeVisible({ timeout: 12_000 });
    await expect(page.locator('#prompt-word')).toHaveText('苹果');

    // Clearly wrong answer (not a typo) so only "Add as translation" is offered.
    await page.locator('#answer-input').fill('notananswer');
    await page.locator('#answer-form button[type="submit"]').click();
    await expect(page.locator('#result-icon')).toHaveText('Not quite', { timeout: 8_000 });

    // Retype gate is showing (proves the suppression path is exercised)...
    await expect(page.locator('#wrong-retype-area')).toBeVisible();
    // ...but "Add as translation" must still be offered.
    await expect(page.locator('#add-translation-row')).toBeVisible();
    await expect(page.locator('#add-translation-btn')).toBeVisible();

    // Clicking it advances straight to the next card without retyping.
    await page.locator('#add-translation-btn').click();
    await expect(page.locator('#result-area')).not.toBeVisible({ timeout: 8_000 });
  });

  // Regression test for issue #348: words whose canonical zh text carries a
  // parenthetical part-of-speech annotation (e.g. "花（动词）") show both
  // retype fields as correct (✓) once the user retypes the bare word/
  // translation, but the Next button stayed disabled — the checkmarks and
  // the button-enable check used two different normalisation functions, and
  // only the checkmark logic stripped the parenthesised annotation.
  // A fresh isolated user guarantees this is the only due word in the queue.
  test('Next button enables after correctly retyping a word with a parenthetical annotation (issue #348)', async ({ page }) => {
    const email = `e2e-retype-annot-${Date.now()}-${Math.random().toString(36).slice(2)}@test.local`;
    const regRes = await page.request.post('/api/register', {
      data: { email, password: 'RetypeAnnotTest123!' },
    });
    expect(regRes.ok()).toBeTruthy();

    const seedRes = await page.request.post('/api/words', {
      data: {
        zh_text: '花（动词）',
        pinyin: 'huā',
        translations: { en: ['spend'], de: ['ausgeben'] },
        tags: [],
        start_training: true,
      },
    });
    expect(seedRes.ok()).toBeTruthy();

    const settingsRes = await page.request.get('/api/settings');
    const originalSettings = await settingsRes.json();
    await page.request.patch('/api/settings', { data: { ...originalSettings, wrong_answer_retry_mode: 'both' } });

    await page.request.patch('/api/training-filters', {
      data: { mode: 'zh_to_transl', langs: ['en', 'de'], bucket: '', mnemonics: true, components: true, tags: [] },
    });
    await syncNewWordMode(page, 'zh_to_transl');
    await page.addInitScript(() => {
      localStorage.setItem('quizMode', 'zh_to_transl');
      localStorage.setItem('quizLangs', JSON.stringify(['en', 'de']));
    });

    await page.goto('/train');
    await expect(page.locator('#card-area')).toBeVisible({ timeout: 12_000 });
    await expect(page.locator('#prompt-word')).toHaveText('花（动词）');

    await page.locator('#answer-input').fill('xxxxxxxxxxx');
    await page.locator('#answer-form button[type="submit"]').click();
    await expect(page.locator('#result-icon')).toHaveText('Not quite', { timeout: 8_000 });

    await expect(page.locator('#wrong-retype-area')).toBeVisible();
    await expect(page.locator('#next-btn')).toBeDisabled();

    // The page auto-focuses #wrong-retype-zh-input ~50ms after this area
    // appears (train-result.js). Waiting for that focus to land before
    // typing means our fill() below can never race that timer.
    await expect(page.locator('#wrong-retype-zh-input')).toBeFocused({ timeout: 2_000 });

    // Retype the bare word (no parenthetical annotation) and a correct
    // translation — both checkmarks must turn green. The explicit
    // dispatchEvent('input') after fill() mirrors the same defensive pattern
    // used for the analogous new-word-confirmation gate above (see
    // '"Got it!" acknowledges the word...' test): fill() alone can race
    // against the page's own setTimeout(..., 50)-based auto-focus of this
    // input (see train-result.js), which was the suspected cause of an
    // observed CI flake on this exact assertion.
    await page.locator('#wrong-retype-zh-input').fill('花');
    await page.locator('#wrong-retype-zh-input').dispatchEvent('input');
    await page.locator('#wrong-retype-trans-input').fill('ausgeben');
    await page.locator('#wrong-retype-trans-input').dispatchEvent('input');
    await expect(page.locator('#wrong-retype-zh-check')).toHaveText('✓');
    await expect(page.locator('#wrong-retype-trans-check')).toHaveText('✓');

    // ... and Next must become enabled (this is the part that regressed).
    await expect(page.locator('#next-btn')).toBeEnabled({ timeout: 8_000 });
    await captureForPR(page, 'train-retype-annotation-next-enabled');

    await page.locator('#next-btn').click();
    await expect(page.locator('#result-area')).not.toBeVisible({ timeout: 8_000 });
  });

  test('"matched" mode only requires the translation for a zh_to_transl card (issue #346)', async ({ page }) => {
    const settingsRes = await page.request.get('/api/settings');
    const originalSettings = await settingsRes.json();
    await page.request.patch('/api/settings', { data: { ...originalSettings, wrong_answer_retry_mode: 'matched' } });

    try {
      await useZhToTranslMode(page);

      const cardRes = await page.request.get('/api/quiz/next?mode=zh_to_transl&langs=en');
      expect(cardRes.ok()).toBe(true);
      const card = await cardRes.json();
      const correctAnswer = SEED_TRANSLATIONS[card.prompt]?.[0];
      expect(correctAnswer).toBeTruthy();

      await page.goto('/train');
      await expect(page.locator('#card-area')).toBeVisible({ timeout: 12_000 });
      await expect(page.locator('#prompt-word')).toHaveText(card.prompt);

      await page.locator('#answer-input').fill('xxxxxxxxxxx');
      await page.locator('#answer-form button[type="submit"]').click();
      await expect(page.locator('#result-icon')).toHaveText('Not quite', { timeout: 8_000 });

      // Only the translation field is shown/required — this card only tested the translation.
      await expect(page.locator('#wrong-retype-area')).toBeVisible();
      await expect(page.locator('#wrong-retype-zh-group')).not.toBeVisible();
      await expect(page.locator('#wrong-retype-trans-group')).toBeVisible();
      await expect(page.locator('#next-btn')).toBeDisabled();
      await captureForPR(page, 'wrong-answer-retry-matched-translation-only');

      await page.locator('#wrong-retype-trans-input').fill(correctAnswer);
      await expect(page.locator('#next-btn')).toBeEnabled({ timeout: 8_000 });

      await page.locator('#next-btn').click();
      await expect(page.locator('#result-area')).not.toBeVisible({ timeout: 8_000 });
    } finally {
      await page.request.patch('/api/settings', { data: originalSettings });
    }
  });

  test('"matched" mode only requires the Chinese word for a transl_to_zh card (issue #346)', async ({ page }) => {
    const settingsRes = await page.request.get('/api/settings');
    const originalSettings = await settingsRes.json();
    await page.request.patch('/api/settings', { data: { ...originalSettings, wrong_answer_retry_mode: 'matched' } });

    try {
      await useTranslToZhMode(page);

      const cardRes = await page.request.get('/api/quiz/next?mode=transl_to_zh&langs=en');
      expect(cardRes.ok()).toBe(true);
      const card = await cardRes.json();
      expect(card.mode).toBe('transl_to_zh');
      const correctZh = card.zh_text;
      expect(correctZh).toBeTruthy();

      await page.goto('/train');
      await expect(page.locator('#card-area')).toBeVisible({ timeout: 12_000 });

      await page.locator('#answer-input').fill('xxxxxxxxxxx');
      await page.locator('#answer-form button[type="submit"]').click();
      await expect(page.locator('#result-icon')).toHaveText('Not quite', { timeout: 8_000 });

      // Only the Chinese-word field is shown/required — this card only tested the Chinese word.
      await expect(page.locator('#wrong-retype-area')).toBeVisible();
      await expect(page.locator('#wrong-retype-zh-group')).toBeVisible();
      await expect(page.locator('#wrong-retype-trans-group')).not.toBeVisible();
      await expect(page.locator('#next-btn')).toBeDisabled();

      await page.locator('#wrong-retype-zh-input').fill(correctZh);
      await expect(page.locator('#next-btn')).toBeEnabled({ timeout: 8_000 });

      await page.locator('#next-btn').click();
      await expect(page.locator('#result-area')).not.toBeVisible({ timeout: 8_000 });
    } finally {
      await page.request.patch('/api/settings', { data: originalSettings });
    }
  });
});

// ─────────────────────────────────────────────────────────────────────────────
// Group: Scroll to top on new card (issue #374)
//
// The page used to rely on incidental scroll (e.g. input auto-focus) to bring
// a freshly loaded card into view, so it only scrolled up sometimes. Loading
// a new card must now always scroll #card-area to the top of the viewport.
// ─────────────────────────────────────────────────────────────────────────────
test.describe('Quiz – scroll to top on new card', () => {
  test.use({ storageState: 'e2e/.auth/user.json' });

  test('loading a new card scrolls #card-area to the top of the viewport (issue #374)', async ({ page }) => {
    await page.request.patch('/api/training-filters', {
      data: { mode: 'zh_to_transl', langs: ['en'], bucket: '', mnemonics: true, components: true, tags: [] },
    });
    await syncNewWordMode(page, 'zh_to_transl');
    await page.addInitScript(() => {
      localStorage.setItem('quizMode', 'zh_to_transl');
      localStorage.setItem('quizLangs', JSON.stringify(['en']));
    });

    await page.setViewportSize({ width: 375, height: 400 });
    await page.goto('/train');
    await expect(page.locator('#card-area')).toBeVisible({ timeout: 12_000 });

    await page.locator('#answer-input').fill('xxxxxxxxxxx');
    await page.locator('#answer-form button[type="submit"]').click();
    await expect(page.locator('#result-icon')).toHaveText('Not quite', { timeout: 8_000 });

    // Append a tall spacer so the page has real scroll room below the next
    // card regardless of exact content height on this viewport, then scroll
    // all the way down — simulating a user who scrolled to read the result.
    await page.evaluate(() => {
      const spacer = document.createElement('div');
      spacer.id = 'e2e-scroll-spacer';
      spacer.style.height = '2000px';
      document.body.appendChild(spacer);
      window.scrollTo(0, document.body.scrollHeight);
    });
    expect(await page.evaluate(() => window.scrollY)).toBeGreaterThan(100);

    await page.locator('#next-btn').click();
    await expect(page.locator('#card-area')).toBeVisible({ timeout: 8_000 });

    // #card-area's top must now be aligned with the viewport's top edge.
    const box = await page.locator('#card-area').boundingBox();
    expect(box.y).toBeGreaterThanOrEqual(-1);
    expect(box.y).toBeLessThanOrEqual(20);
    await captureForPR(page, 'train-new-card-scrolled-to-top');
  });
});

// ─────────────────────────────────────────────────────────────────────────────
// Group: Equivalent ellipsis forms accepted in training answers (issue #343)
//
// A zh word stored with ideographic ellipses ("……") must be accepted when the
// user answers a transl_to_zh card by typing an equivalent ellipsis form
// ("..." ASCII dots or "。。。" fullwidth periods) instead. A fresh, isolated
// user with a single seeded word keeps the served card deterministic.
// ─────────────────────────────────────────────────────────────────────────────
test.describe('Quiz – equivalent ellipsis forms accepted (issue #343)', () => {
  async function registerAndSeedEllipsisWord(page) {
    const email = `e2e-ellipsis-${Date.now()}-${Math.random().toString(36).slice(2)}@test.local`;
    const regRes = await page.request.post('/api/register', {
      data: { email, password: 'EllipsisTest123!' },
    });
    expect(regRes.ok()).toBeTruthy();

    const seedRes = await page.request.post('/api/words', {
      data: {
        zh_text: '虽然……但是……',
        pinyin: 'suīrán... dànshì...',
        translations: { en: ['although... but...'] },
        tags: [],
        start_training: true,
      },
    });
    expect(seedRes.ok()).toBeTruthy();

    await page.request.patch('/api/training-filters', {
      data: { mode: 'transl_to_zh', langs: ['en'], bucket: '', mnemonics: true, components: true, tags: [] },
    });
    await syncNewWordMode(page, 'transl_to_zh');
    await page.addInitScript(() => {
      localStorage.setItem('quizMode', 'transl_to_zh');
      localStorage.setItem('quizLangs', JSON.stringify(['en']));
    });
  }

  test('typing "..." for a word stored with "……" is accepted as correct', async ({ page }) => {
    await registerAndSeedEllipsisWord(page);

    await page.goto('/train');
    await expect(page.locator('#card-area')).toBeVisible({ timeout: 12_000 });

    await page.locator('#answer-input').fill('虽然...但是...');
    await page.locator('#answer-form button[type="submit"]').click();

    await expect(page.locator('#result-icon')).toBeVisible({ timeout: 8_000 });
    await expect(page.locator('#result-icon')).toHaveText('Correct');
  });

  test('typing "。。。" (fullwidth periods) for a word stored with "……" is accepted as correct', async ({ page }) => {
    await registerAndSeedEllipsisWord(page);

    await page.goto('/train');
    await expect(page.locator('#card-area')).toBeVisible({ timeout: 12_000 });

    await page.locator('#answer-input').fill('虽然。。。但是。。。');
    await page.locator('#answer-form button[type="submit"]').click();

    await expect(page.locator('#result-icon')).toBeVisible({ timeout: 8_000 });
    await expect(page.locator('#result-icon')).toHaveText('Correct');
  });

  // The "new word confirmation" typing gate (require typing the Chinese word
  // before "Got it!" is enabled) is checked entirely client-side in
  // train-answer.js's isZhCorrect and never round-trips through the backend
  // CheckAnswer this describe block's other two tests exercise — so it needs
  // its own regression coverage. This reproduces the exact report: a word
  // stored with "……" rejected an "..." retype on the new-word screen.
  test('typing "..." for an unseen word stored with "……" satisfies the new-word-confirmation gate', async ({ page }) => {
    const email = `e2e-ellipsis-new-${Date.now()}-${Math.random().toString(36).slice(2)}@test.local`;
    const regRes = await page.request.post('/api/register', {
      data: { email, password: 'EllipsisTest123!' },
    });
    expect(regRes.ok()).toBeTruthy();

    const seedRes = await page.request.post('/api/words', {
      data: {
        zh_text: '虽然……但是……',
        pinyin: 'suīrán... dànshì...',
        translations: { en: ['although... but...'] },
        tags: [],
      },
    });
    expect(seedRes.ok()).toBeTruthy();

    await page.goto('/train');
    await expect(page.locator('#new-word-area')).toBeVisible({ timeout: 12_000 });
    await expect(page.locator('#new-word-zh')).toHaveText('虽然……但是……');

    await page.locator('#new-word-zh-input').fill('虽然...但是...');
    await page.locator('#new-word-zh-input').dispatchEvent('input');
    await expect(page.locator('#new-word-zh-check')).toHaveText('✓');

    await page.locator('#new-word-trans-input').fill('although... but...');
    await page.locator('#new-word-trans-input').dispatchEvent('input');

    await expect(page.locator('#new-word-got-it-btn')).toBeEnabled();
  });
});

// ─────────────────────────────────────────────────────────────────────────────
// Group: Capped translations are collapsed, not dropped (issue #431/#432/#433)
//
// A word with more translations than the user's configured
// max_translations_shown used to either show them all unconditionally (when
// user-added) or silently drop the excess. Both the question screen's yellow
// "translations-hint" box (transl_to_zh mode) and the answer-result screen
// must now cap the directly-visible list and collapse the rest into an
// expandable "More info" details block instead.
// ─────────────────────────────────────────────────────────────────────────────
test.describe('Quiz – capped translations are collapsed (issue #431/#432/#433)', () => {
  const ALL_TRANSLATIONS = ['to hit', 'to play', 'to make', 'to fight', 'to call', 'dozen'];
  const MAX_SHOWN = 4;

  async function setupCappedTranslationsUser(page) {
    const email = `e2e-translation-cap-${Date.now()}-${Math.random().toString(36).slice(2)}@test.local`;
    const regRes = await page.request.post('/api/register', {
      data: { email, password: 'TranslationCap123!' },
    });
    expect(regRes.ok()).toBeTruthy();

    const seedRes = await page.request.post('/api/words', {
      data: {
        zh_text: '打', pinyin: 'dǎ',
        translations: { en: ALL_TRANSLATIONS },
        tags: [], start_training: true,
      },
    });
    expect(seedRes.ok()).toBeTruthy();

    const settingsRes = await page.request.get('/api/settings');
    expect(settingsRes.ok()).toBe(true);
    const originalSettings = await settingsRes.json();
    const patchRes = await page.request.patch('/api/settings', {
      data: { ...originalSettings, translation_ranking_enabled: true, max_translations_shown: MAX_SHOWN, translation_hide_unranked: false },
    });
    expect(patchRes.ok()).toBe(true);
  }

  // Splits a rendered translations box into the directly-visible entries and
  // the entries folded behind its "▸ More info" / "▸ N more" disclosure,
  // and asserts the counts match the configured cap (accounting for one
  // entry consumed as the transl_to_zh prompt, when present).
  // expectedHiddenCount differs by screen: the transl_to_zh question screen
  // reserves one extra backend slot for its own prompt (see loadTranslationsForCard's
  // extraSlots), so only 1 of the 6 seeded translations ends up collapsed there,
  // versus 2 on the answer-result screen (no such reservation).
  async function assertCappedAndCollapsible(container, expectedHiddenCount) {
    const { visibleText, hiddenText } = await foldedParts(container);
    const visibleCount = visibleText.split('·').map(s => s.trim()).filter(Boolean).length;
    expect(visibleCount).toBe(MAX_SHOWN);
    expect(hiddenText.length).toBeGreaterThan(0);
    const hiddenCount = hiddenText.split('·').map(s => s.trim()).filter(Boolean).length;
    expect(hiddenCount).toBe(expectedHiddenCount);
  }

  test('question screen (yellow box) shows only the configured max, collapses the rest', async ({ page }) => {
    await setupCappedTranslationsUser(page);
    await page.request.patch('/api/training-filters', {
      data: { mode: 'transl_to_zh', langs: ['en'], bucket: '', mnemonics: true, components: true, tags: [] },
    });
    await page.addInitScript(() => {
      localStorage.setItem('quizMode', 'transl_to_zh');
      localStorage.setItem('quizLangs', JSON.stringify(['en']));
    });

    await page.goto('/train');
    await expect(page.locator('#card-area')).toBeVisible({ timeout: 12_000 });
    await expect(page.locator('#translations-hint')).toBeVisible();
    await captureForPR(page, 'train-translations-capped-question');

    await assertCappedAndCollapsible(page.locator('#translations-hint'), ALL_TRANSLATIONS.length - MAX_SHOWN - 1);
    await captureForPR(page, 'train-translations-capped-question-expanded');
  });

  test('answer result screen shows only the configured max, collapses the rest', async ({ page }) => {
    await setupCappedTranslationsUser(page);
    await page.request.patch('/api/training-filters', {
      data: { mode: 'zh_to_transl', langs: ['en'], bucket: '', mnemonics: true, components: true, tags: [] },
    });
    await page.addInitScript(() => {
      localStorage.setItem('quizMode', 'zh_to_transl');
      localStorage.setItem('quizLangs', JSON.stringify(['en']));
    });

    await page.goto('/train');
    await expect(page.locator('#card-area')).toBeVisible({ timeout: 12_000 });

    // A wrong answer still renders the full translation breakdown in the
    // green "correct answer" box — that's the box this fix caps.
    await page.locator('#answer-input').fill('xxxxxxxxxxx');
    await page.locator('#answer-form button[type="submit"]').click();
    await expect(page.locator('#result-icon')).toHaveText('Not quite', { timeout: 8_000 });

    const wordBox = page.locator('#word-breakdown');
    await expect(wordBox.locator('.result-word')).toBeVisible();
    await captureForPR(page, 'train-translations-capped-result');

    await assertCappedAndCollapsible(wordBox, ALL_TRANSLATIONS.length - MAX_SHOWN);
    await captureForPR(page, 'train-translations-capped-result-expanded');
  });

  // Regression guard: even though the 6th translation is collapsed out of
  // the visible list, it must still be accepted as a correct answer — the
  // display cap must never narrow what counts as correct.
  test('a collapsed (capped-out) translation is still accepted as a correct answer', async ({ page }) => {
    await setupCappedTranslationsUser(page);

    const cardRes = await page.request.get('/api/quiz/next?mode=zh_to_transl&langs=en');
    expect(cardRes.ok()).toBe(true);
    const card = await cardRes.json();

    // zh_to_transl's /api/quiz/next intentionally withholds translations
    // (the user must supply them from memory), so ask which one(s) the
    // result screen collapses out via a throwaway wrong answer first,
    // rather than assuming an ordering.
    const wrongRes = await page.request.post('/api/quiz/answer', {
      data: { word_id: card.word_id, mode: 'zh_to_transl', answer: 'xxxxxxxxxxx' },
    });
    expect(wrongRes.ok()).toBe(true);
    const wrongResult = await wrongRes.json();
    const extraAnswer = wrongResult.translations_extra?.en?.[0];
    expect(extraAnswer).toBeTruthy();

    await page.request.patch('/api/training-filters', {
      data: { mode: 'zh_to_transl', langs: ['en'], bucket: '', mnemonics: true, components: true, tags: [] },
    });
    // The seeded word is still in the new-word intro phase, which always
    // follows new_word_mode_0/1/2 regardless of the configured mode above
    // (issue #435) — sync it too, or the UI may prompt for the Chinese word
    // instead of its translation.
    await syncNewWordMode(page, 'zh_to_transl');
    await page.addInitScript(() => {
      localStorage.setItem('quizMode', 'zh_to_transl');
      localStorage.setItem('quizLangs', JSON.stringify(['en']));
    });

    await page.goto('/train');
    await expect(page.locator('#card-area')).toBeVisible({ timeout: 12_000 });

    await page.locator('#answer-input').fill(extraAnswer);
    await page.locator('#answer-form button[type="submit"]').click();
    await expect(page.locator('#result-icon')).toHaveText('Correct', { timeout: 8_000 });
  });

  // Regression test: the yellow "belongs to" mismatch box (shown when a
  // wrong answer turns out to be a valid translation of a different, known
  // word) rendered that other word's full, unfiltered translation list,
  // ignoring max_translations_shown entirely.
  test('"belongs to" mismatch box shows only the configured max, collapses the rest', async ({ page }) => {
    const email = `e2e-mismatch-cap-${Date.now()}-${Math.random().toString(36).slice(2)}@test.local`;
    const regRes = await page.request.post('/api/register', {
      data: { email, password: 'MismatchCap123!' },
    });
    expect(regRes.ok()).toBeTruthy();

    const targetRes = await page.request.post('/api/words', {
      data: { zh_text: '鞋', pinyin: 'xié', translations: { en: ['shoe'] }, tags: [], start_training: true },
    });
    expect(targetRes.ok()).toBeTruthy();
    const target = await targetRes.json();

    const confusedRes = await page.request.post('/api/words', {
      data: { zh_text: '打', pinyin: 'dǎ', translations: { en: ALL_TRANSLATIONS }, tags: [], start_training: true },
    });
    expect(confusedRes.ok()).toBeTruthy();

    const settingsRes = await page.request.get('/api/settings');
    expect(settingsRes.ok()).toBe(true);
    const originalSettings = await settingsRes.json();
    const patchRes = await page.request.patch('/api/settings', {
      data: { ...originalSettings, translation_ranking_enabled: true, max_translations_shown: MAX_SHOWN, translation_hide_unranked: false },
    });
    expect(patchRes.ok()).toBe(true);

    // Two words are now due — force the deterministic one (鞋) to be served
    // as the card so answering with 打's translation reliably triggers
    // DetectConfusion, rather than depending on GetNextCard's tie-break order.
    await page.route('**/api/quiz/next*', async (route) => {
      await route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ word_id: target.id, mode: 'zh_to_transl', prompt: '鞋', pinyin: 'xié' }),
      });
    });

    await page.goto('/train');
    await expect(page.locator('#card-area')).toBeVisible({ timeout: 12_000 });
    await expect(page.locator('#prompt-word')).toHaveText('鞋');

    await page.locator('#answer-input').fill(ALL_TRANSLATIONS[0]);
    await page.locator('#answer-form button[type="submit"]').click();
    await expect(page.locator('#result-icon')).toHaveText('That’s a different word', { timeout: 8_000 });

    const yellowBox = page.locator('#word-breakdown .mixup-other');
    await expect(yellowBox).toBeVisible();
    await captureForPR(page, 'train-mismatch-translations-capped');

    await assertCappedAndCollapsible(yellowBox, ALL_TRANSLATIONS.length - MAX_SHOWN);
    await captureForPR(page, 'train-mismatch-translations-capped-expanded');
  });

  // Regression test: noise annotations (CL:/Bsp.:/ZEW: measure-word and
  // example-sentence glosses, never real translations) must always collapse
  // into "More info" — in both the green "WORD" box and the yellow "belongs
  // to" box — rather than showing inline or, worse, being silently dropped
  // when a capped-out item happened to be noise.
  test('noise annotations always collapse into "More info", never shown inline or dropped', async ({ page }) => {
    const email = `e2e-noise-collapse-${Date.now()}-${Math.random().toString(36).slice(2)}@test.local`;
    const regRes = await page.request.post('/api/register', {
      data: { email, password: 'NoiseCollapse123!' },
    });
    expect(regRes.ok()).toBeTruthy();

    const targetRes = await page.request.post('/api/words', {
      data: { zh_text: '鞋', pinyin: 'xié', translations: { en: ['shoe', 'CL:雙[shuāng]'] }, tags: [], start_training: true },
    });
    expect(targetRes.ok()).toBeTruthy();
    const target = await targetRes.json();

    const confusedRes = await page.request.post('/api/words', {
      data: { zh_text: '打', pinyin: 'dǎ', translations: { en: ['to hit', 'CL:下[xià]'] }, tags: [], start_training: true },
    });
    expect(confusedRes.ok()).toBeTruthy();

    await page.route('**/api/quiz/next*', async (route) => {
      await route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ word_id: target.id, mode: 'zh_to_transl', prompt: '鞋', pinyin: 'xié' }),
      });
    });

    await page.goto('/train');
    await expect(page.locator('#card-area')).toBeVisible({ timeout: 12_000 });

    // "to hit" is a valid translation of the OTHER seeded word (打), so
    // this triggers DetectConfusion and renders the mix-up layout.
    await page.locator('#answer-input').fill('to hit');
    await page.locator('#answer-form button[type="submit"]').click();
    await expect(page.locator('#result-icon')).toHaveText('That’s a different word', { timeout: 8_000 });

    // The noise annotation (CL:) is parsed into a "Measure word" block
    // inside the folded "More info", never shown inline or dropped.
    const askedBox = page.locator('#word-breakdown .mixup-asked');
    await expect(askedBox).toBeVisible();
    const asked = await foldedParts(askedBox);
    expect(asked.visibleText).toContain('shoe');
    expect(asked.visibleText).not.toContain('CL:');
    expect(asked.hiddenText).toContain('Measure word');
    expect(asked.hiddenText).toContain('雙');

    const otherBox = page.locator('#word-breakdown .mixup-other');
    await expect(otherBox).toBeVisible();
    const other = await foldedParts(otherBox);
    expect(other.visibleText).toContain('to hit');
    expect(other.visibleText).not.toContain('CL:');
    expect(other.hiddenText).toContain('下');
  });

  // Regression test: the transl_to_zh question screen's yellow hint box
  // must never reveal a CEDICT/HanDeDict example-sentence annotation — even
  // inside its collapsed "More info" — because the example text can contain
  // the zh answer the user is about to type. A capped-out real translation
  // (not noise) must still show up in "More info" on this screen, though —
  // only noise annotations are dropped.
  test('question screen never reveals example-sentence noise, even in "More info"', async ({ page }) => {
    const email = `e2e-noise-question-${Date.now()}-${Math.random().toString(36).slice(2)}@test.local`;
    const regRes = await page.request.post('/api/register', {
      data: { email, password: 'NoiseQuestion123!' },
    });
    expect(regRes.ok()).toBeTruthy();

    // New users default to max_translations_shown=4, +1 reserved for this
    // card's own prompt (see loadTranslationsForCard's extraSlots) = 5 shown.
    // Of these 7 translations, the first 5 ("to hit".."to call") are shown
    // (minus "to hit" itself, drawn as the prompt); "dozen" and the noise
    // annotation land in the overflow "More info" list.
    const seedRes = await page.request.post('/api/words', {
      data: {
        zh_text: '打', pinyin: 'dǎ',
        translations: { en: [...ALL_TRANSLATIONS, 'Bsp.: 他打篮球。 -- He plays basketball.'] },
        tags: [], start_training: true,
      },
    });
    expect(seedRes.ok()).toBeTruthy();

    await page.request.patch('/api/training-filters', {
      data: { mode: 'transl_to_zh', langs: ['en'], bucket: '', mnemonics: true, components: true, tags: [] },
    });
    await page.addInitScript(() => {
      localStorage.setItem('quizMode', 'transl_to_zh');
      localStorage.setItem('quizLangs', JSON.stringify(['en']));
    });

    await page.goto('/train');
    await expect(page.locator('#card-area')).toBeVisible({ timeout: 12_000 });
    await expect(page.locator('#translations-hint')).toBeVisible();
    await captureForPR(page, 'train-question-screen-no-example-sentence');

    const hintBox = page.locator('#translations-hint');
    const { visibleText, hiddenText } = await foldedParts(hintBox);
    expect(visibleText).not.toContain('Bsp.:');
    await captureForPR(page, 'train-question-screen-no-example-sentence-expanded');
    expect(hiddenText).not.toContain('Bsp.:');
    expect(hiddenText).toContain('dozen');
  });

  // Regression test: with two active languages, translations must be
  // grouped by language — every translation of the first selected language,
  // then every translation of the second — never interleaved, in both the
  // visible line and the collapsed "More info" list.
  test('translations are grouped by language, first language first, in both the visible and collapsed lists', async ({ page }) => {
    const email = `e2e-lang-order-${Date.now()}-${Math.random().toString(36).slice(2)}@test.local`;
    const regRes = await page.request.post('/api/register', {
      data: { email, password: 'LangOrder123!' },
    });
    expect(regRes.ok()).toBeTruthy();

    const seedRes = await page.request.post('/api/words', {
      data: {
        zh_text: '打', pinyin: 'dǎ',
        translations: {
          de: ['d1', 'd2', 'd3', 'd4'],
          en: ['e1', 'e2', 'e3', 'e4'],
        },
        tags: [], start_training: true,
      },
    });
    expect(seedRes.ok()).toBeTruthy();

    const settingsRes = await page.request.get('/api/settings');
    expect(settingsRes.ok()).toBe(true);
    const originalSettings = await settingsRes.json();
    // Display order follows primary_lang/secondary_lang, not the raw
    // training-filters/localStorage language selection order — see the
    // "stale ... order" regression test below.
    const patchRes = await page.request.patch('/api/settings', {
      data: { ...originalSettings, primary_lang: 'de', secondary_lang: 'en', translation_ranking_enabled: true, max_translations_shown: 2, translation_hide_unranked: false },
    });
    expect(patchRes.ok()).toBe(true);

    // 'de' listed before 'en' — the first selected language.
    await page.request.patch('/api/training-filters', {
      data: { mode: 'zh_to_transl', langs: ['de', 'en'], bucket: '', mnemonics: true, components: true, tags: [] },
    });
    await page.addInitScript(() => {
      localStorage.setItem('quizMode', 'zh_to_transl');
      localStorage.setItem('quizLangs', JSON.stringify(['de', 'en']));
    });

    await page.goto('/train');
    await expect(page.locator('#card-area')).toBeVisible({ timeout: 12_000 });

    await page.locator('#answer-input').fill('xxxxxxxxxxx');
    await page.locator('#answer-form button[type="submit"]').click();
    await expect(page.locator('#result-icon')).toHaveText('Not quite', { timeout: 8_000 });

    const greenBox = page.locator('#word-breakdown');
    await expect(greenBox.locator('.result-word')).toBeVisible();

    // Visible line: de's 2 shown translations, then en's 2 shown translations.
    const { visibleText: visible, hiddenText } = await foldedParts(greenBox);
    expect(visible.indexOf('d1')).toBeGreaterThanOrEqual(0);
    expect(visible.indexOf('d1')).toBeLessThan(visible.indexOf('d2'));
    expect(visible.indexOf('d2')).toBeLessThan(visible.indexOf('e1'));
    expect(visible.indexOf('e1')).toBeLessThan(visible.indexOf('e2'));
    expect(visible).not.toContain('d3');
    expect(visible).not.toContain('e3');

    // Collapsed list: de's capped-out translations, then en's.
    expect(hiddenText.indexOf('d3')).toBeGreaterThanOrEqual(0);
    expect(hiddenText.indexOf('d3')).toBeLessThan(hiddenText.indexOf('d4'));
    expect(hiddenText.indexOf('d4')).toBeLessThan(hiddenText.indexOf('e3'));
    expect(hiddenText.indexOf('e3')).toBeLessThan(hiddenText.indexOf('e4'));
  });

  // Regression test: selectedLangs' own order can drift from primary-first
  // after a language is toggled off and back on (it gets appended at the
  // end — see toggleLang in train-settings.js), so the stored/localStorage
  // order alone is not reliable. Display order must always follow the
  // user's primary_lang/secondary_lang setting, regardless of that history.
  test('translations follow primary_lang order even when the stored language selection order is stale', async ({ page }) => {
    const email = `e2e-lang-order-stale-${Date.now()}-${Math.random().toString(36).slice(2)}@test.local`;
    const regRes = await page.request.post('/api/register', {
      data: { email, password: 'LangOrderStale123!' },
    });
    expect(regRes.ok()).toBeTruthy();

    const seedRes = await page.request.post('/api/words', {
      data: {
        zh_text: '打', pinyin: 'dǎ',
        translations: { de: ['d1'], en: ['e1'] },
        tags: [], start_training: true,
      },
    });
    expect(seedRes.ok()).toBeTruthy();

    // primary_lang=de, secondary_lang=en — DE must render first.
    const settingsRes = await page.request.get('/api/settings');
    expect(settingsRes.ok()).toBe(true);
    const originalSettings = await settingsRes.json();
    const patchRes = await page.request.patch('/api/settings', {
      data: { ...originalSettings, primary_lang: 'de', secondary_lang: 'en' },
    });
    expect(patchRes.ok()).toBe(true);

    // Stale selection order: EN before DE (as if the user had toggled DE
    // off and back on at some point, appending it to the end).
    await page.request.patch('/api/training-filters', {
      data: { mode: 'zh_to_transl', langs: ['en', 'de'], bucket: '', mnemonics: true, components: true, tags: [] },
    });
    await page.addInitScript(() => {
      localStorage.setItem('quizMode', 'zh_to_transl');
      localStorage.setItem('quizLangs', JSON.stringify(['en', 'de']));
    });

    await page.goto('/train');
    await expect(page.locator('#card-area')).toBeVisible({ timeout: 12_000 });

    await page.locator('#answer-input').fill('xxxxxxxxxxx');
    await page.locator('#answer-form button[type="submit"]').click();
    await expect(page.locator('#result-icon')).toHaveText('Not quite', { timeout: 8_000 });

    const wordBlock = page.locator('#word-breakdown .result-word');
    await expect(wordBlock).toBeVisible();
    const visible = (await wordBlock.textContent()) || '';
    expect(visible.indexOf('d1')).toBeGreaterThanOrEqual(0);
    expect(visible.indexOf('d1')).toBeLessThan(visible.indexOf('e1'));
  });
});

// ─────────────────────────────────────────────────────────────────────────────
// Group: Translation display cleanup — hide short POS-tag brackets and
// collapse same-language duplicates (issue #439)
// ─────────────────────────────────────────────────────────────────────────────
test.describe('Quiz – translation display cleanup (issue #439)', () => {
  test('new-word translation line hides short POS brackets and collapses duplicates within a language', async ({ page }) => {
    const email = `e2e-439-${Date.now()}-${Math.random().toString(36).slice(2)}@test.local`;
    const regRes = await page.request.post('/api/register', {
      data: { email, password: 'Issue439Test!' },
    });
    expect(regRes.ok()).toBeTruthy();

    // 'Manager (S)' and 'Manager' are the same DE gloss once the short
    // '(S)' part-of-speech tag is stripped for display — only one should
    // remain visible. 'führen, verwalten (V)' keeps its text but loses '(V)'.
    const seedRes = await page.request.post('/api/words', {
      data: {
        zh_text: '经理', pinyin: 'jīng lǐ',
        translations: { de: ['Manager (S)', 'Manager', 'führen, verwalten (V)'] },
        tags: [], start_training: false,
      },
    });
    expect(seedRes.ok()).toBeTruthy();

    await page.request.patch('/api/training-filters', {
      data: { mode: 'zh_to_transl', langs: ['de'], bucket: '', mnemonics: true, components: true, tags: [] },
    });
    await page.addInitScript(() => {
      localStorage.setItem('quizMode', 'zh_to_transl');
      localStorage.setItem('quizLangs', JSON.stringify(['de']));
    });

    await page.goto('/train');
    await expect(page.locator('#new-word-area')).toBeVisible({ timeout: 12_000 });
    await expect(page.locator('#new-word-zh')).toHaveText('经理');
    await captureForPR(page, 'train-translation-cleanup');

    const html = await page.locator('#new-word-en').innerHTML();
    expect(html).not.toContain('(S)');
    expect(html).not.toContain('(V)');
    expect((html.match(/Manager/g) || []).length).toBe(1);
    expect(html).toContain('führen, verwalten');
  });
});

// ─────────────────────────────────────────────────────────────────────────────
// Group: User translation order setting
//
// With translation ranking on, the user picks in Settings whether their own
// translations come first (user → unranked → ranked) or last
// (ranked → unranked → user) on quiz cards.
// ─────────────────────────────────────────────────────────────────────────────
test.describe('Quiz – user translation order setting', () => {
  async function setupUserOrderWord(page) {
    const email = `e2e-user-order-${Date.now()}-${Math.random().toString(36).slice(2)}@test.local`;
    const regRes = await page.request.post('/api/register', {
      data: { email, password: 'UserOrder123!' },
    });
    expect(regRes.ok()).toBeTruthy();

    // Seed the dictionary glosses before the user's own translation so the
    // input order alone cannot put the user translation first.
    const seedRes = await page.request.post('/api/words', {
      data: {
        zh_text: '月', pinyin: 'yuè',
        translations: { en: ['moon', 'month', 'my own moon'] },
        translation_sources: { en: ['cedict', 'cedict', 'user'] },
        tags: [], start_training: true,
      },
    });
    expect(seedRes.ok()).toBeTruthy();

    const settingsRes = await page.request.get('/api/settings');
    expect(settingsRes.ok()).toBe(true);
    const originalSettings = await settingsRes.json();
    const patchRes = await page.request.patch('/api/settings', {
      data: { ...originalSettings, translation_ranking_enabled: true, max_translations_shown: 3, translation_hide_unranked: false },
    });
    expect(patchRes.ok()).toBe(true);

    await page.request.patch('/api/training-filters', {
      data: { mode: 'zh_to_transl', langs: ['en'], bucket: '', mnemonics: true, components: true, tags: [] },
    });
    await syncNewWordMode(page, 'zh_to_transl');
    await page.addInitScript(() => {
      localStorage.setItem('quizMode', 'zh_to_transl');
      localStorage.setItem('quizLangs', JSON.stringify(['en']));
    });
  }

  async function resultTranslations(page) {
    await page.goto('/train');
    await expect(page.locator('#card-area')).toBeVisible({ timeout: 12_000 });
    await page.locator('#answer-input').fill('xxxxxxxxxxx');
    await page.locator('#answer-form button[type="submit"]').click();
    await expect(page.locator('#result-icon')).toHaveText('Not quite', { timeout: 8_000 });
    const wordBlock = page.locator('#word-breakdown .result-word');
    await expect(wordBlock).toBeVisible();
    return (await wordBlock.textContent()) || '';
  }

  test('user translations appear first by default', async ({ page }) => {
    await setupUserOrderWord(page);

    const text = await resultTranslations(page);
    expect(text.indexOf('my own moon')).toBeGreaterThanOrEqual(0);
    expect(text.indexOf('my own moon')).toBeLessThan(text.indexOf('month'));
    await captureForPR(page, 'train-user-translations-first');
  });

  test('user translations appear last after choosing "last" in settings', async ({ page }) => {
    await setupUserOrderWord(page);

    await page.goto('/settings');
    await expect(page.locator('#translation-user-order')).toBeEnabled();
    await page.locator('#translation-user-order').selectOption('last');
    await expect(page.locator('[data-testid="toast"]')).toBeVisible();
    // Confirm the save persisted before navigating away (guards against a CI
    // timing flake where the toast appeared but the setting wasn't yet committed).
    await expect.poll(async () => {
      const s = await (await page.request.get('/api/settings')).json();
      return s.translation_user_order;
    }, { timeout: 3000 }).toBe('last');

    const text = await resultTranslations(page);
    expect(text.indexOf('month')).toBeGreaterThanOrEqual(0);
    expect(text.indexOf('month')).toBeLessThan(text.indexOf('my own moon'));
    await captureForPR(page, 'train-user-translations-last');
  });
});

// ─────────────────────────────────────────────────────────────────────────────
// Issue #475: the transl_to_zh question screen must never use a dictionary
// example sentence ("Bsp.: …") — or any other CL:/ZEW: annotation — as its
// prompt word, even when it is the first translation of the word.
// ─────────────────────────────────────────────────────────────────────────────
test.describe('Quiz – example sentence is never the prompt (issue #475)', () => {
  test('transl_to_zh prompt skips a leading example-sentence translation', async ({ page }) => {
    const email = `e2e-example-prompt-${Date.now()}-${Math.random().toString(36).slice(2)}@test.local`;
    const regRes = await page.request.post('/api/register', {
      data: { email, password: 'ExamplePrompt123!' },
    });
    expect(regRes.ok()).toBeTruthy();

    const seedRes = await page.request.post('/api/words', {
      data: {
        zh_text: '客人', pinyin: 'kèrén',
        translations: { en: ['Bsp.: 新来的客人 -- newly arrived guest', 'guest'] },
        tags: [], start_training: true,
      },
    });
    expect(seedRes.ok()).toBeTruthy();

    // Ranking off: translations keep their stored order, so the example
    // sentence really is the first one.
    const settingsRes = await page.request.get('/api/settings');
    const originalSettings = await settingsRes.json();
    const patchRes = await page.request.patch('/api/settings', {
      data: { ...originalSettings, translation_ranking_enabled: false },
    });
    expect(patchRes.ok()).toBe(true);
    await page.request.patch('/api/training-filters', {
      data: { mode: 'transl_to_zh', langs: ['en'], bucket: '', mnemonics: true, components: true, tags: [] },
    });
    await page.addInitScript(() => {
      localStorage.setItem('quizMode', 'transl_to_zh');
      localStorage.setItem('quizLangs', JSON.stringify(['en']));
    });

    await page.goto('/train');
    await expect(page.locator('#card-area')).toBeVisible({ timeout: 12_000 });
    await expect(page.locator('#prompt-word')).toHaveText('guest');
    await expect(page.locator('#card-area')).not.toContainText('Bsp.:');
    await captureForPR(page, 'train-transl-to-zh-no-example-prompt');
  });
});

// Issue #484: when the accuracy baseline pauses new words, the stats bar says
// so. Past-day accuracy can't be seeded through the API, so the stats
// response is patched with the new_pause object the server sends in that case.
test.describe('Quiz – accuracy baseline notice', () => {
  test.use({ storageState: 'e2e/.auth/user.json' });

  test('stats bar shows that new words are paused for low accuracy', async ({ page }) => {
    await page.route('**/api/quiz/stats**', async (route) => {
      const response = await route.fetch();
      const json = await response.json();
      await route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ ...json, new_pause: { reason: 'accuracy', value: 62, limit: 70 } }),
      });
    });
    await page.goto('/train');

    // Issue #522: the sentence is hidden to save space; a "!" next to the
    // progress bar opens it in a small layover on tap.
    const notice = page.locator('#stats-new-paused');
    const hint = page.locator('#stats-new-paused-btn');
    await expect(hint).toBeVisible();
    await expect(notice).toBeHidden();
    await captureForPR(page, 'train-accuracy-paused');
    await page.setViewportSize({ width: 360, height: 640 });
    await hint.click();
    await expect(notice).toBeVisible();
    await expect(notice).toContainText('62%');
    await expect(notice).toContainText('70%');
    await captureForPR(page, 'train-accuracy-paused-mobile');
    await page.locator('#train-container').click({ position: { x: 5, y: 5 } });
    await expect(notice).toBeHidden();
    // A stats request can still be in the handler when the test ends; its
    // route.fetch() response is then disposed and response.json() throws.
    await page.unrouteAll({ behavior: 'ignoreErrors' });
  });

  test('stats bar has no pause notice without new_pause', async ({ page }) => {
    await page.goto('/train');
    await expect(page.locator('#stats-new')).not.toHaveText('—');
    await expect(page.locator('#stats-new-paused')).toBeHidden();
    await expect(page.locator('#stats-new-paused-btn')).toBeHidden();
  });
});

// Issue #535: Enter continues on every train screen with a "continue" action,
// even when the focus is not on that button any more.
test.describe('Quiz – Enter continues (issue #535)', () => {
  test.use({ storageState: 'e2e/.auth/user.json' });

  async function answerCard(page, answer = 'xxxxxxxxxxx') {
    await page.request.patch('/api/training-filters', {
      data: { mode: 'zh_to_transl', langs: ['en'], bucket: '', mnemonics: true, components: true, tags: [] },
    });
    await syncNewWordMode(page, 'zh_to_transl');
    await page.addInitScript(() => {
      localStorage.setItem('quizMode', 'zh_to_transl');
      localStorage.setItem('quizLangs', JSON.stringify(['en']));
    });
    await page.goto('/train');
    await expect(page.locator('#card-area')).toBeVisible({ timeout: 12_000 });
    await page.locator('#answer-input').fill(answer);
    await page.locator('#answer-input').press('Enter');
    await expect(page.locator('#result-area')).toBeVisible({ timeout: 8_000 });
  }

  test('Enter on the result screen continues when nothing has focus', async ({ page }) => {
    await answerCard(page);
    await captureForPR(page, 'train-enter-result');
    await page.evaluate(() => document.activeElement && document.activeElement.blur());
    await page.keyboard.press('Enter');
    await expect(page.locator('#result-area')).not.toBeVisible({ timeout: 8_000 });
  });

  test('Enter on the result screen continues when another button has focus', async ({ page }) => {
    await answerCard(page);
    const autoplay = page.locator('#autoplay-toggle-btn');
    await autoplay.focus();
    await expect(autoplay).toBeFocused();
    await page.keyboard.press('Enter');
    await expect(page.locator('#result-area')).not.toBeVisible({ timeout: 8_000 });
    // Enter continued instead of pressing the focused button.
    await expect(autoplay).toHaveAttribute('aria-pressed', 'false');
  });

  test('Enter on the celebration screen continues', async ({ page }) => {
    const settingsRes = await page.request.get('/api/settings');
    const originalSettings = await settingsRes.json();
    await page.request.patch('/api/settings', { data: { ...originalSettings, celebrate_bucket_change: true } });
    try {
      await page.route('**/api/quiz/answer', async (route) => {
        const response = await route.fetch();
        const json = await response.json();
        await route.fulfill({
          status: 200,
          contentType: 'application/json',
          body: JSON.stringify({ ...json, correct: true, tier: 'Practicing', prev_tier: 'Learning' }),
        });
      });
      await page.request.patch('/api/training-filters', {
        data: { mode: 'zh_to_transl', langs: ['en'], bucket: '', mnemonics: true, components: true, tags: [] },
      });
      await syncNewWordMode(page, 'zh_to_transl');
      await page.goto('/train');
      await expect(page.locator('#card-area')).toBeVisible({ timeout: 12_000 });
      await page.locator('#answer-input').fill('xxxxxxxxxxx');
      await page.locator('#answer-input').press('Enter');
      await expect(page.locator('#celebration-screen')).toBeVisible({ timeout: 8_000 });

      await page.evaluate(() => document.activeElement && document.activeElement.blur());
      await page.keyboard.press('Enter');
      await expect(page.locator('#celebration-screen')).not.toBeVisible();
      await expect(page.locator('#result-area')).toBeVisible();
    } finally {
      await page.request.patch('/api/settings', { data: originalSettings });
    }
  });

  test('Enter on the error card retries', async ({ page }) => {
    let fail = true;
    await page.route('**/api/quiz/next*', route => fail
      ? route.fulfill({ status: 500, contentType: 'application/json', body: '{"error":"boom"}' })
      : route.continue());
    await page.goto('/train');
    await expect(page.locator('#error-state')).toBeVisible({ timeout: 12_000 });
    fail = false;
    await page.evaluate(() => document.activeElement && document.activeElement.blur());
    await page.keyboard.press('Enter');
    await expect(page.locator('#error-state')).not.toBeVisible({ timeout: 8_000 });
  });
});
