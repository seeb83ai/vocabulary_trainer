// @ts-check
import { test, expect } from '@playwright/test';
import { captureForPR } from './helpers/screenshot.js';

const PASSWORD = 'E2eTraditionalPass123!';

async function registerFreshUser(page, prefix) {
  await page.route('https://api.pwnedpasswords.com/**', route => {
    route.fulfill({ status: 200, body: '' });
  });
  const email = `e2e-${prefix}-${Date.now()}-${Math.floor(Math.random() * 1e6)}@test.local`;
  await page.goto('/#register');
  await page.locator('#reg-email').fill(email);
  await page.locator('#reg-password').fill(PASSWORD);
  await page.locator('#reg-confirm').fill(PASSWORD);
  await page.locator('#register-btn').click();
  await expect(page).toHaveURL('/train', { timeout: 10_000 });
}

async function addWord(page, zh, meaning) {
  const res = await page.request.post('/api/words', {
    data: { zh_text: zh, pinyin: '', translations: { en: [meaning] }, translation_sources: { en: ['user'] }, tags: [], start_training: true },
  });
  expect(res.status()).toBe(201);
}

test.describe('Traditional form of a word', () => {
  test('Vocabulary shows the traditional form, the Edit sheet changes it and reset brings it back', async ({ page }) => {
    await registerFreshUser(page, 'traditional');
    // 说话 is in the dictionary (a library reference), 门窗 is not (an own
    // word, converted char by char), 干 has three traditional forms and 人
    // has the same form in both scripts.
    await addWord(page, '说话', 'to speak');
    await addWord(page, '门窗', 'doors and windows');
    await addWord(page, '干', 'dry');
    await addWord(page, '人', 'person');

    await page.goto('/vocab');
    const row = zh => page.locator('#words-tbody .vb-row', { has: page.locator('.vb-row-zh', { hasText: new RegExp(`^${zh}$`) }) });
    // In brackets after the pinyin.
    await expect(row('说话').locator('.vb-row-py + .vb-row-trad')).toHaveText('(說話)');
    await expect(row('门窗').locator('.vb-row-trad')).toHaveText('(門窗)');
    await expect(row('干').locator('.vb-row-trad')).toHaveText('(乾 / 幹)');
    await expect(row('人').locator('.vb-row-trad')).toHaveCount(0);
    await captureForPR(page, 'vocab-list-traditional');

    await row('说话').click();
    await expect(page.locator('#form-traditional')).toHaveValue('說話');
    await page.locator('#form-traditional').fill('説話');
    await captureForPR(page, 'vocab-edit-traditional');
    await page.locator('#word-form button[type="submit"]').click();
    await expect(row('说话').locator('.vb-row-trad')).toHaveText('(説話)');

    await row('说话').click();
    await page.locator('#form-library-reset-btn').click();
    const box = page.locator('#library-reset-confirm');
    await expect(box).toContainText('Traditional: 説話 → 說話');
    await page.locator('#library-reset-apply').click();
    await expect(box).toBeHidden();
    await expect(page.locator('#form-traditional')).toHaveValue('說話');
    await expect(row('说话').locator('.vb-row-trad')).toHaveText('(說話)');
  });
});
