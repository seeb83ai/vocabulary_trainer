// @ts-check
import { test, expect } from '@playwright/test';
import { seedReviewWord, setWordDue } from './helpers/db.js';

// Issue #714: the cards and the counters on the training page use the same
// words. Each test registers its own user.

/**
 * Register a user with zh words and open no page yet.
 * @param {import('@playwright/test').Page} page
 * @param {string[]} words
 * @param {string} bucket tier filter of the training page
 */
async function setup(page, words, bucket) {
  const email = `e2e-pool-${Date.now()}-${Math.random().toString(36).slice(2)}@test.local`;
  const req = page.request;
  expect((await req.post('/api/register', { data: { email, password: 'E2ePoolPassword123!' } })).ok()).toBeTruthy();
  /** @type {Record<string, number>} */
  const ids = {};
  for (const zh of words) {
    const res = await req.post('/api/words', {
      data: { zh_text: zh, pinyin: '', translations: { en: [`${zh}-en`] }, tags: [], start_training: false },
    });
    expect(res.ok()).toBeTruthy();
    ids[zh] = (await res.json()).id;
  }
  await req.patch('/api/training-filters', {
    data: { mode: 'zh_to_transl', langs: ['en'], bucket, mnemonics: false, components: false, tags: [] },
  });
  await page.addInitScript(() => {
    localStorage.setItem('quizMode', 'zh_to_transl');
    localStorage.setItem('quizLangs', JSON.stringify(['en']));
  });
  return { email, ids };
}

test.describe('Training pool', () => {
  test('a word marked as known leaves the difficult-words drill and its counter', async ({ page }) => {
    const { email, ids } = await setup(page, ['山', '河'], '');
    for (const zh of Object.keys(ids)) {
      seedReviewWord(email, zh, 0);
      setWordDue(email, zh, '+3 days');
    }
    const flagged = await (await page.request.post('/api/quiz/difficult', { data: { count: 5 } })).json();
    expect(flagged.flagged).toBe(2);
    await page.goto('/train');
    await expect(page.locator('#success-state')).toBeVisible({ timeout: 12_000 });
    await page.evaluate(() => localStorage.setItem('quizDifficultDrill', 'true'));
    await page.reload();
    await expect(page.locator('#card-area')).toBeVisible({ timeout: 12_000 });
    await expect(page.locator('#difficult-drill-count')).toHaveText('(2)');

    // Mark the word of the card as known on the Vocabulary page.
    const known = ((await page.locator('#prompt-word').textContent()) || '').trim();
    const other = known === '山' ? '河' : '山';
    await page.goto('/vocab');
    await page.locator('#words-tbody .vb-row', { hasText: known }).first().click();
    await page.locator('#form-known-btn').click();
    await expect(page.locator('#form-known-btn')).toContainText(/Back to training/, { timeout: 8_000 });

    await page.goto('/train');
    await expect(page.locator('#prompt-word')).toHaveText(other, { timeout: 12_000 });
    await expect(page.locator('#difficult-drill-count')).toHaveText('(1)');

    // The drill ends when no other word is left.
    expect((await page.request.post(`/api/words/${ids[other]}/known`, { data: { known: true } })).ok()).toBeTruthy();
    await page.reload();
    await expect(page.locator('#success-state')).toBeVisible({ timeout: 12_000 });
    await expect(page.locator('#difficult-drill-bar')).toBeHidden();
  });

  test('a level filter introduces no new word', async ({ page }) => {
    const { email } = await setup(page, ['山', '河', '新'], '0-49');
    seedReviewWord(email, '山', 0);
    seedReviewWord(email, '河', 0);
    setWordDue(email, '河', '+3 days');

    await page.goto('/train');
    await expect(page.locator('#card-area')).toBeVisible({ timeout: 12_000 });
    await expect(page.locator('#prompt-word')).toHaveText('山');
    await page.locator('#answer-input').fill('山-en');
    await page.locator('#answer-form button[type="submit"]').click();
    await expect(page.locator('#result-icon')).toHaveText('Correct', { timeout: 8_000 });
    await page.locator('#next-btn').click();

    // Nothing else of this level is due: the page is done, 新 stays unseen.
    await expect(page.locator('#success-state')).toBeVisible({ timeout: 8_000 });
    await expect(page.locator('#new-word-area')).toBeHidden();
    await expect(page.locator('#introduce-new-btn')).toBeHidden();
  });
});
