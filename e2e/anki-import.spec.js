// @ts-check
import { test, expect } from '@playwright/test';
import path from 'node:path';
import { captureForPR } from './helpers/screenshot.js';

const PASSWORD = 'E2eAnkiImportPass123!';
const DECK = path.join(process.cwd(), 'service/db/testdata/anki-modern.apkg');

/**
 * Register a brand-new user, so the imported words do not leak into the
 * seeded user's vocabulary that the other specs rely on.
 * @param {import('@playwright/test').Page} page
 */
async function registerFreshUser(page) {
  await page.route('https://api.pwnedpasswords.com/**', route => {
    route.fulfill({ status: 200, body: '' });
  });
  const email = `e2e-anki-${Date.now()}-${Math.floor(Math.random() * 1e6)}@test.local`;
  await page.goto('/#register');
  await page.locator('#reg-email').fill(email);
  await page.locator('#reg-password').fill(PASSWORD);
  await page.locator('#reg-confirm').fill(PASSWORD);
  await page.locator('#register-btn').click();
  await expect(page).toHaveURL('/train', { timeout: 10_000 });
}

/** @param {import('@playwright/test').Page} page */
function row(page, chinese) {
  return page.locator('.anki-row').filter({ has: page.locator(`.anki-zh[value="${chinese}"]`) });
}

/** @returns {Promise<Record<string, Record<string, string[]>>>} zh text → lang → translations */
async function wordsWithTag(page, tag) {
  const res = await page.evaluate(t => fetch(`/api/words/?per_page=50&tags=${t}`).then(r => r.json()), tag);
  return Object.fromEntries(res.words.map(w => [w.zh_text, w.translations]));
}

test.describe('Anki import', () => {
  test('the Import tab has no Anki entry, the ⋯ menu has the only one', async ({ page }) => {
    await registerFreshUser(page);
    await page.goto('/vocab');
    await page.locator('#vocab-menu-btn').click();
    await page.locator('#open-import-btn').click();
    await expect(page.locator('#import-step1')).toBeVisible();
    await expect(page.locator('#import-step1')).not.toContainText('Anki');
    await captureForPR(page, 'vocab-import-tab');
  });

  test('import a deck from the ⋯ menu: review, edit, uncheck, import', async ({ page }) => {
    await registerFreshUser(page);
    await page.goto('/vocab');
    await page.locator('#vocab-menu-btn').click();
    await page.locator('#anki-upload-btn').click();
    await expect(page.locator('#anki-modal')).toBeVisible();
    await captureForPR(page, 'vocab-anki-pick-file');

    await page.locator('#anki-file').setInputFiles(DECK);
    await expect(page.locator('#anki-review')).toBeVisible({ timeout: 10_000 });

    // Tag from the deck name, guessed field mapping per note type.
    await expect(page.locator('#anki-tag')).toHaveValue('anki-chinese-hsk1');
    await expect(page.locator('select[data-nt-name="Vokabeln"][data-field="1"]')).toHaveValue('de');
    await expect(page.locator('select[data-nt-name="Chinese (basic)"][data-field="3"]')).toHaveValue('ignore');

    // Clean text, suspended notes and notes without a meaning are unchecked.
    await expect(row(page, '谢谢').locator('.anki-tr[data-lang="en"]')).toHaveValue('thank you; thanks');
    await expect(row(page, '再见').locator('.anki-check')).not.toBeChecked();
    await expect(row(page, '学习').locator('.anki-check')).not.toBeChecked();
    await expect(row(page, '你好').locator('.anki-check')).toBeChecked();
    await captureForPR(page, 'vocab-anki-fields');
    await page.locator('#anki-count').scrollIntoViewIfNeeded();
    await captureForPR(page, 'vocab-anki-review');

    await row(page, '喝').locator('.anki-check').uncheck();
    await row(page, '你好').locator('.anki-tr[data-lang="en"]').fill('hello; hi; good day');
    await page.locator('#anki-import-btn').click();
    await expect(page.locator('#anki-result')).toContainText('imported', { timeout: 10_000 });
    await page.locator('#anki-result').scrollIntoViewIfNeeded();
    await captureForPR(page, 'vocab-anki-done');

    const words = await wordsWithTag(page, 'anki-chinese-hsk1');
    expect([...words['你好'].en].sort()).toEqual(['good day', 'hello', 'hi']);
    expect([...words['吃'].de].sort()).toEqual(['die Mahlzeit', 'essen']);
    expect(words['喝']).toBeUndefined();
    expect(words['再见']).toBeUndefined();
  });

  test('a field mapping change updates the list; existing words: replace', async ({ page }) => {
    await registerFreshUser(page);
    await page.evaluate(() => fetch('/api/words/', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ zh_text: '你好', pinyin: 'nǐ hǎo', translations: { en: ['hey'] }, tags: ['mine'] }),
    }));
    await page.goto('/vocab');
    await page.locator('#vocab-menu-btn').click();
    await page.locator('#anki-upload-btn').click();
    await page.locator('#anki-file').setInputFiles(DECK);
    await expect(page.locator('#anki-review')).toBeVisible({ timeout: 10_000 });

    await expect(row(page, '你好').locator('.anki-existing-badge')).toBeVisible();
    await expect(row(page, '谢谢').locator('.anki-existing-badge')).toHaveCount(0);

    // Meaning in German instead of English.
    await page.locator('select[data-nt-name="Chinese (basic)"][data-field="2"]').selectOption('de');
    await expect(row(page, '谢谢').locator('.anki-tr[data-lang="de"]')).toHaveValue('thank you; thanks');

    await page.locator('select[data-nt-name="Chinese (basic)"][data-field="2"]').selectOption('en');
    await page.locator('#anki-existing').selectOption('replace');
    await page.locator('#anki-select-none').click();
    await row(page, '你好').locator('.anki-check').check();
    await expect(page.locator('#anki-count')).toContainText('1');
    await page.locator('#anki-import-btn').click();
    await expect(page.locator('#anki-result')).toContainText('updated: 1', { timeout: 10_000 });

    const words = await wordsWithTag(page, 'mine');
    expect([...words['你好'].en].sort()).toEqual(['hello', 'hi']);
  });

  test('the Import button shows that the import runs', async ({ page }) => {
    await registerFreshUser(page);
    await page.goto('/vocab');
    await page.locator('#vocab-menu-btn').click();
    await page.locator('#anki-upload-btn').click();
    await page.locator('#anki-file').setInputFiles(DECK);
    await expect(page.locator('#anki-review')).toBeVisible({ timeout: 10_000 });

    /** @type {() => void} */
    let release = () => {};
    const held = new Promise(resolve => { release = resolve; });
    await page.route('**/api/words/anki/import', async route => {
      await held;
      await route.continue();
    });
    const btn = page.locator('#anki-import-btn');
    await btn.click();
    await expect(btn).toBeDisabled();
    await expect(btn).toContainText('Importing');
    await expect(btn.locator('.anki-spinner')).toBeVisible();
    await captureForPR(page, 'vocab-anki-importing');
    release();
    await expect(page.locator('#anki-result')).toContainText('imported', { timeout: 10_000 });
    await expect(btn).toHaveText('Import');
  });

  test('phone layout: the review list fits the screen', async ({ page }) => {
    await page.setViewportSize({ width: 390, height: 844 });
    await registerFreshUser(page);
    await page.goto('/vocab');
    await page.locator('#vocab-menu-btn').click();
    await page.locator('#anki-upload-btn').click();
    await page.locator('#anki-file').setInputFiles(DECK);
    await expect(page.locator('#anki-review')).toBeVisible({ timeout: 10_000 });
    const width = await page.evaluate(() => document.documentElement.scrollWidth);
    expect(width).toBeLessThanOrEqual(390);
    await page.locator('#anki-count').scrollIntoViewIfNeeded();
    await captureForPR(page, 'vocab-anki-review-phone');
  });
});
