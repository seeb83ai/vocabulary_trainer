// @ts-check
import { test, expect } from '@playwright/test';
import { captureForPR } from './helpers/screenshot.js';

const PASSWORD = 'E2eWordIntakePass123!';

/** @param {import('@playwright/test').Page} page */
async function registerFreshUser(page) {
  await page.route('https://api.pwnedpasswords.com/**', route => {
    route.fulfill({ status: 200, body: '' });
  });
  const email = `e2e-intake-${Date.now()}-${Math.floor(Math.random() * 1e6)}@test.local`;
  await page.goto('/#register');
  await page.locator('#reg-email').fill(email);
  await page.locator('#reg-password').fill(PASSWORD);
  await page.locator('#reg-confirm').fill(PASSWORD);
  await page.locator('#register-btn').click();
  await expect(page).toHaveURL('/train', { timeout: 10_000 });
}

/** Save a word through the API and open the vocabulary page. */
async function seedAndOpenVocab(page, word) {
  const status = await page.evaluate(w => fetch('/api/words', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ ...w, start_training: true }),
  }).then(r => r.status), word);
  expect(status).toBe(201);
  await page.goto('/vocab');
}

const row = (page, zh) => page.locator('#words-tbody .vb-row', { has: page.locator('.vb-row-zh', { hasText: new RegExp(`^${zh}$`) }) });

test.describe('A word that is in the vocabulary already', () => {
  test('Add word adds the translation and the tag, and keeps the rest', async ({ page }) => {
    await registerFreshUser(page);
    // 足球 is in the fixture dictionary: it is a library reference.
    await seedAndOpenVocab(page, {
      zh_text: '足球', pinyin: 'zúqiú', tags: ['HSK1'],
      translations: { en: ['football', 'soccer'] }, translation_sources: { en: ['cedict', 'cedict'] },
    });
    await expect(row(page, '足球')).toContainText('HSK1', { timeout: 10_000 });

    await page.locator('#open-add-btn').click();
    await page.locator('#en-inputs-container .en-input').first().waitFor({ state: 'visible', timeout: 8_000 });
    await page.locator('#form-zh').fill('足球');
    await page.locator('#en-inputs-container .en-input').first().fill('footy');
    await page.locator('#form-tag-input').fill('mine');
    await page.locator('#form-tag-input').press('Enter');
    await page.locator('#word-form button[type="submit"]').click();

    await expect(row(page, '足球')).toContainText('footy', { timeout: 8_000 });
    await expect(row(page, '足球')).toContainText('football');
    await expect(row(page, '足球')).toContainText('soccer');
    await expect(row(page, '足球').locator('.vb-badge-tag')).toHaveText(['HSK1', 'mine']);
    await captureForPR(page, 'vocab-add-existing-word');
  });

  test('a CSV upload replaces the translations of its languages and keeps the rest', async ({ page }) => {
    await registerFreshUser(page);
    await seedAndOpenVocab(page, {
      zh_text: '喝茶', pinyin: 'hē chá', tags: ['HSK1', 'food'],
      translations: { en: ['to drink tea'], de: ['Tee trinken'] },
    });
    await expect(row(page, '喝茶')).toContainText('Tee trinken', { timeout: 10_000 });

    await page.locator('#vocab-menu-btn').click();
    await page.locator('#csv-upload-btn').click();
    await page.locator('#csv-upload-file').setInputFiles({
      name: 'words.csv',
      mimeType: 'text/csv',
      buffer: Buffer.from(`chinese,pinyin,en\n喝茶,,to have tea\n喝水,hē shuǐ,${'x'.repeat(501)}\n`),
    });
    await page.locator('#csv-upload-tag-input').fill('week1');
    await page.locator('#csv-upload-tag-input').press('Enter');
    await page.locator('#csv-upload-submit-btn').click();
    // A translation longer than the limit of the Add word form skips the row.
    await expect(page.locator('#csv-upload-status')).toContainText('imported: 0, updated: 1, skipped: 1', { timeout: 10_000 });

    await page.goto('/vocab');
    await expect(row(page, '喝茶')).toContainText('to have tea', { timeout: 10_000 });
    await expect(row(page, '喝茶')).not.toContainText('to drink tea');
    await expect(row(page, '喝茶')).toContainText('Tee trinken');
    await expect(row(page, '喝茶').locator('.vb-row-py')).toHaveText('hē chá');
    await expect(row(page, '喝茶').locator('.vb-badge-tag')).toHaveText(['HSK1', 'food', 'week1']);
    await captureForPR(page, 'vocab-csv-existing-word');
  });
});
