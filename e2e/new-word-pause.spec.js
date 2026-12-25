// @ts-check
import { test, expect } from '@playwright/test';
import { captureForPR } from './helpers/screenshot.js';
import { syncNewWordMode } from './helpers/mode.js';
import { seedReviewWord, seedYesterdayAnswers, setWordDue } from './helpers/db.js';

// Baselines that pause new words, and the stats bar "!" that says why:
// - lapsed words: too many words failed their last review (on, limit 10)
// - accuracy: today counts once it has 20 answers, so a bad session pauses
//   new words on the same day.
// - the other baselines, for example too many Struggling words (issue #703).
// The all-done screen shows the reason too.

async function registerUser(page) {
  const email = `e2e-lapsed-${Date.now()}-${Math.random().toString(36).slice(2)}@test.local`;
  const regRes = await page.request.post('/api/register', { data: { email, password: 'LapsedTest123!' } });
  expect(regRes.ok()).toBeTruthy();
  return email;
}

async function seed(page, zh, en, startTraining) {
  const res = await page.request.post('/api/words', {
    data: { zh_text: zh, translations: { en: [en] }, tags: [], start_training: startTraining },
  });
  expect(res.ok()).toBeTruthy();
}

test.describe('Lapsed-words baseline', () => {
  test('stats bar says new words are paused because of lapsed words', async ({ page }) => {
    const email = await registerUser(page);
    await seed(page, '水', 'water', true);
    await seed(page, '山', 'mountain', true);
    await seed(page, '火', 'fire', false);
    seedReviewWord(email, '水', 1);
    seedReviewWord(email, '山', 1);
    const st = await (await page.request.get('/api/settings')).json();
    const patch = await page.request.patch('/api/settings', { data: { ...st, baseline_lapsed_value: 1 } });
    expect(patch.ok()).toBeTruthy();
    await page.request.patch('/api/training-filters', {
      data: { mode: 'zh_to_transl', langs: ['en'], bucket: '', mnemonics: false, components: false, tags: [] },
    });
    await syncNewWordMode(page, 'zh_to_transl');

    await page.goto('/train');
    await expect(page.locator('#card-area')).toBeVisible({ timeout: 12_000 });
    // The unseen word is not introduced; a lapsed review word comes instead.
    await expect(page.locator('#prompt-word')).not.toHaveText('火');
    const hint = page.locator('#stats-new-paused-btn');
    await expect(hint).toBeVisible();
    await hint.click();
    const notice = page.locator('#stats-new-paused');
    await expect(notice).toBeVisible();
    await expect(notice).toHaveText('New words paused: 2 words failed their last review (limit 1)');
    await captureForPR(page, 'train-lapsed-paused');
  });

  test('the baseline is on with limit 10 in the Daily Learning settings', async ({ page }) => {
    await registerUser(page);
    await page.goto('/settings');
    const toggle = page.locator('#baseline-lapsed-enabled');
    const value = page.locator('#baseline-lapsed-value');
    await expect(toggle).toBeChecked();
    await expect(value).toHaveValue('10');
    await value.scrollIntoViewIfNeeded();
    await captureForPR(page, 'settings-lapsed-baseline');
    await value.fill('7');
    await expect.poll(async () => (await (await page.request.get('/api/settings')).json()).baseline_lapsed_value).toBe(7);
  });

  test('a bad session today pauses new words at once (accuracy baseline)', async ({ page }) => {
    await registerUser(page);
    const res = await page.request.post('/api/words', {
      data: { zh_text: '水', translations: { en: ['water'] }, tags: [], start_training: true },
    });
    expect(res.ok()).toBeTruthy();
    const { id } = await res.json();
    await seed(page, '火', 'fire', false);
    const st = await (await page.request.get('/api/settings')).json();
    const patch = await page.request.patch('/api/settings', {
      data: { ...st, baseline_accuracy_enabled: true, baseline_accuracy_value: 70 },
    });
    expect(patch.ok()).toBeTruthy();
    for (let i = 0; i < 20; i++) {
      const a = await page.request.post('/api/quiz/answer', { data: { word_id: id, mode: 'zh_to_transl', answer: 'wrong', langs: ['en'] } });
      expect(a.ok()).toBeTruthy();
    }

    await page.goto('/train');
    const hint = page.locator('#stats-new-paused-btn');
    await expect(hint).toBeVisible({ timeout: 12_000 });
    await hint.click();
    await expect(page.locator('#stats-new-paused')).toHaveText('New words paused: accuracy 0% < 70%');
  });
});

test.describe('Reason on the all-done screen (issue #703)', () => {
  async function patchSettings(page, changes) {
    const st = await (await page.request.get('/api/settings')).json();
    const patch = await page.request.patch('/api/settings', { data: { ...st, ...changes } });
    expect(patch.ok()).toBeTruthy();
    await page.request.patch('/api/training-filters', {
      data: { mode: 'zh_to_transl', langs: ['en'], bucket: '', mnemonics: false, components: false, tags: [] },
    });
  }

  test('a learner paused by the Struggling baseline sees "all done" and why, not an extra card', async ({ page }) => {
    const email = await registerUser(page);
    await seed(page, '水', 'water', true);
    await seed(page, '山', 'mountain', true);
    await seed(page, '火', 'fire', false);
    seedReviewWord(email, '水', 0);
    seedReviewWord(email, '山', 0);
    setWordDue(email, '山', '+2 days');
    await patchSettings(page, { baseline_struggling_enabled: true, baseline_struggling_value: 0 });

    await page.goto('/train');
    await expect(page.locator('#prompt-word')).toHaveText('水', { timeout: 12_000 });
    await page.locator('#answer-input').fill('water');
    await page.locator('#answer-form button[type="submit"]').click();
    await expect(page.locator('#result-icon')).toHaveText('Correct', { timeout: 8_000 });
    await page.locator('#next-btn').click();

    // 山 is not due. It must not come as an extra card in place of 火.
    await expect(page.locator('#success-state')).toBeVisible({ timeout: 12_000 });
    await expect(page.locator('#card-area')).toBeHidden();
    // The correct answer moved 水 out of Struggling, so 山 is the only one left.
    const reason = 'New words paused: too many Struggling words (1, limit 0)';
    await expect(page.locator('#success-new-paused')).toHaveText(reason);
    const hint = page.locator('#stats-new-paused-btn');
    await hint.click();
    await expect(page.locator('#stats-new-paused')).toHaveText(reason);
    await captureForPR(page, 'train-struggling-paused');
  });

  test('"Introduce new words" is hidden while a baseline pauses new words', async ({ page }) => {
    const email = await registerUser(page);
    await seed(page, '火', 'fire', false);
    seedYesterdayAnswers(email, 50, 19);
    await patchSettings(page, { baseline_accuracy_enabled: true, baseline_accuracy_value: 70 });

    await page.goto('/train');
    await expect(page.locator('#success-state')).toBeVisible({ timeout: 12_000 });
    await expect(page.locator('#success-new-paused')).toHaveText('New words paused: accuracy 62% < 70%');
    await expect(page.locator('#introduce-new-btn')).toBeHidden();
    await page.setViewportSize({ width: 360, height: 800 });
    await captureForPR(page, 'train-all-done-new-paused');
  });

  test('"Introduce new words" stays when only the daily cap is reached', async ({ page }) => {
    const email = await registerUser(page);
    await seed(page, '水', 'water', false);
    await seed(page, '火', 'fire', false);
    await patchSettings(page, { max_new_words_per_day: 1, new_word_cooldown_minutes: 0 });
    // Use the cap of 1, then take the word out of the reviews.
    const first = await (await page.request.get('/api/quiz/next?langs=en')).json();
    await page.request.post('/api/quiz/acknowledge', { data: { word_id: first.word_id } });
    const known = await page.request.post(`/api/words/${first.word_id}/known`, { data: { known: true } });
    expect(known.ok()).toBeTruthy();

    await page.goto('/train');
    await expect(page.locator('#success-state')).toBeVisible({ timeout: 12_000 });
    await expect(page.locator('#success-new-paused')).toBeHidden();
    await page.locator('#introduce-new-btn').click();
    await expect(page.locator('#new-word-area')).toBeVisible({ timeout: 8_000 });
  });
});
