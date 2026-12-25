// @ts-check
import { test, expect } from '@playwright/test';
import { captureForPR } from './helpers/screenshot.js';
import { syncNewWordMode } from './helpers/mode.js';
import { seedReviewWord, getWordProgress } from './helpers/db.js';

// Leech warning: a word that fails its review 5 days in a row (the default
// leech threshold) gets a warning box on the wrong-answer screen. The user
// keeps training it or puts it back to the unseen words (history erased).

async function setupLeech(page) {
  const email = `e2e-leech-${Date.now()}-${Math.random().toString(36).slice(2)}@test.local`;
  const regRes = await page.request.post('/api/register', { data: { email, password: 'LeechTest123!' } });
  expect(regRes.ok()).toBeTruthy();
  const res = await page.request.post('/api/words', {
    data: { zh_text: '记住', pinyin: 'jì zhu', translations: { en: ['remember'] }, tags: [], start_training: true },
  });
  expect(res.ok()).toBeTruthy();
  seedReviewWord(email, '记住', 4);
  await page.request.patch('/api/training-filters', {
    data: { mode: 'zh_to_transl', langs: ['en'], bucket: '', mnemonics: false, components: false, tags: [] },
  });
  await syncNewWordMode(page, 'zh_to_transl');
  await page.addInitScript(() => {
    localStorage.setItem('quizMode', 'zh_to_transl');
    localStorage.setItem('quizLangs', JSON.stringify(['en']));
  });
  return email;
}

async function answerWrong(page) {
  await page.goto('/train');
  await expect(page.locator('#card-area')).toBeVisible({ timeout: 12_000 });
  await expect(page.locator('#prompt-word')).toHaveText('记住');
  await page.locator('#answer-input').fill('forget');
  await page.locator('#answer-form button[type="submit"]').click();
  await expect(page.locator('#result-area')).toBeVisible({ timeout: 8_000 });
}

// answerOtherWord gives a leech word a wrong answer that is another word with
// the same sound (voice_to_zh) or the same meaning (transl_to_zh), so the
// learner can type the right word again.
async function answerOtherWord(page, mode, word, other) {
  const email = `e2e-leech-${Date.now()}-${Math.random().toString(36).slice(2)}@test.local`;
  expect((await page.request.post('/api/register', { data: { email, password: 'LeechTest123!' } })).ok()).toBeTruthy();
  for (const w of [word, other]) {
    const res = await page.request.post('/api/words', {
      data: { zh_text: w.zh, pinyin: w.pinyin, translations: { en: [w.en] }, tags: [], start_training: true },
    });
    expect(res.ok()).toBeTruthy();
    // A known word is never a card, so the leech word is the only one.
    if (w === other) {
      const known = await page.request.post(`/api/words/${(await res.json()).id}/known`, { data: { known: true } });
      expect(known.ok()).toBeTruthy();
    }
  }
  seedReviewWord(email, word.zh, 4);
  await page.request.patch('/api/training-filters', {
    data: { mode, langs: ['en'], bucket: '', mnemonics: false, components: false, tags: [] },
  });
  await syncNewWordMode(page, mode);
  await page.addInitScript(m => {
    localStorage.setItem('quizMode', m);
    localStorage.setItem('quizLangs', JSON.stringify(['en']));
  }, mode);
  await page.route('**/api/audio/**', route => route.fulfill({ status: 200, contentType: 'audio/mpeg', body: Buffer.alloc(0) }));

  await page.goto('/train');
  await expect(page.locator('#card-area')).toBeVisible({ timeout: 12_000 });
  await page.locator('#answer-input').fill(other.zh);
  await page.locator('#answer-form button[type="submit"]').click();
  await expect(page.locator('#disambig-input')).toBeVisible({ timeout: 8_000 });
  await expect(page.locator('#leech-box')).toBeVisible();
  return email;
}

test.describe('Leech warning', () => {
  test('warns after 5 failed reviews in a row and puts the word back to unseen', async ({ page }) => {
    const email = await setupLeech(page);
    await answerWrong(page);

    const box = page.locator('#leech-box');
    await expect(box).toBeVisible();
    await expect(box).toContainText('You failed this word 5 reviews in a row');
    await expect(page.locator('#leech-keep-btn')).toBeVisible();
    await expect(page.locator('#leech-reset-btn')).toBeVisible();
    await captureForPR(page, 'train-leech-warning');

    await page.locator('#leech-reset-btn').click();
    await expect(page.locator('#result-area')).not.toBeVisible({ timeout: 8_000 });

    const p = getWordProgress(email, '记住');
    expect(p.first_seen_at).toBeNull();
    expect(p.lapses).toBe(0);
    expect(p.consecutive_lapses).toBe(0);
    const wrong = await (await page.request.get('/api/quiz/wrong-today?langs=en')).json();
    expect(JSON.stringify(wrong)).not.toContain('记住');
  });

  test('Keep training hides the warning and keeps the word', async ({ page }) => {
    const email = await setupLeech(page);
    await answerWrong(page);

    await expect(page.locator('#leech-box')).toBeVisible();
    await page.locator('#leech-keep-btn').click();
    await expect(page.locator('#leech-box')).not.toBeVisible();
    await expect(page.locator('#next-btn')).toBeVisible();

    const p = getWordProgress(email, '记住');
    expect(p.first_seen_at).not.toBeNull();
    expect(p.consecutive_lapses).toBe(5);
  });

  // Issue #717: the accepted answer removes the failed review, so the warning
  // must go too.
  for (const { name, title, mode, word, other } of [
    {
      name: 'same sound', title: 'Same sound, other word', mode: 'voice_to_zh',
      word: { zh: '她', pinyin: 'tā', en: 'she' }, other: { zh: '他', pinyin: 'tā', en: 'he' },
    },
    {
      name: 'same meaning', title: 'Right meaning, other word', mode: 'transl_to_zh',
      word: { zh: '知道', pinyin: 'zhīdào', en: 'know' }, other: { zh: '认识', pinyin: 'rènshi', en: 'know' },
    },
  ]) {
    test(`the right word after a word with the ${name} hides the warning`, async ({ page }) => {
      const email = await answerOtherWord(page, mode, word, other);
      await expect(page.locator('#result-icon')).toHaveText(title);

      await page.locator('#disambig-input').fill(word.zh);
      await page.locator('#disambig-form button[type="submit"]').click();
      await expect(page.locator('#result-icon')).toHaveText('Correct', { timeout: 5_000 });
      await expect(page.locator('#leech-box')).toBeHidden();
      expect(getWordProgress(email, word.zh).consecutive_lapses).toBe(0);
    });

    test(`Show answer after a word with the ${name} keeps the warning`, async ({ page }) => {
      const email = await answerOtherWord(page, mode, word, other);

      await page.locator('#disambig-give-up').click();
      await expect(page.locator('#disambig-input')).toHaveCount(0);
      await expect(page.locator('#leech-box')).toBeVisible();
      expect(getWordProgress(email, word.zh).consecutive_lapses).toBe(5);
    });
  }

  test('no warning below the threshold', async ({ page }) => {
    const email = await setupLeech(page);
    seedReviewWord(email, '记住', 2);
    await answerWrong(page);
    await expect(page.locator('#result-icon')).toHaveText('Not quite');
    await expect(page.locator('#leech-box')).not.toBeVisible();
  });

  test('the threshold is a Daily Learning setting', async ({ page }) => {
    await setupLeech(page);
    await page.goto('/settings');
    const input = page.locator('#leech-threshold');
    await expect(input).toHaveValue('5');
    await input.scrollIntoViewIfNeeded();
    await captureForPR(page, 'settings-leech-threshold');
    await input.fill('3');
    await input.dispatchEvent('change');
    await expect.poll(async () => (await (await page.request.get('/api/settings')).json()).leech_threshold).toBe(3);
  });
});
