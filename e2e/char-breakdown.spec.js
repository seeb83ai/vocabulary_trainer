// @ts-check
import { test, expect } from '@playwright/test';
import { captureForPR } from './helpers/screenshot.js';
import { syncNewWordMode } from './helpers/mode.js';

// Issue #693: the character breakdown on the result screen shows the pinyin
// of each character, not only the pinyin of its components.

const PASSWORD = 'E2eBreakdownPass123!';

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

async function useMode(page, mode) {
  await page.request.patch('/api/training-filters', {
    data: { mode, langs: ['en'], bucket: '', mnemonics: true, components: true, tags: [] },
  });
  await syncNewWordMode(page, mode);
  await page.addInitScript(m => {
    localStorage.setItem('quizMode', m);
    localStorage.setItem('quizLangs', JSON.stringify(['en']));
  }, mode);
}

const DECOMPOSE = [
  {
    character: '声', radical: '士', definition: 'sound, noise', pinyin: ['shēng'],
    components: [{ character: '士', definition: 'scholar', pinyin: ['shì'], is_semantic: true }],
  },
  {
    character: '音', radical: '音', definition: 'sound, tone', pinyin: ['yīn'],
    components: [{ character: '立', definition: 'to stand', pinyin: ['lì'], is_semantic: true }],
  },
  { character: '么', definition: 'tiny', components: [] },
];

test('the character breakdown shows the pinyin of each character', async ({ page }) => {
  await page.route('**/api/hanzi/decompose*', route => route.fulfill({ json: DECOMPOSE }));
  await registerFreshUser(page, 'breakdown-pinyin');
  const res = await page.request.post('/api/words', {
    data: { zh_text: '声音', pinyin: '', translations: { en: ['voice'] }, translation_sources: { en: ['user'] }, tags: [], start_training: true },
  });
  expect(res.status()).toBe(201);
  await useMode(page, 'transl_to_zh');
  await page.goto('/train');
  await expect(page.locator('#prompt-word')).toHaveText('voice', { timeout: 12_000 });

  await page.locator('#answer-input').fill('声');
  await page.locator('#answer-form button[type="submit"]').click();
  await expect(page.locator('#result-icon')).toHaveText('Not quite', { timeout: 8_000 });
  await page.locator('#result-decompose-toggle').click();

  const charPinyin = page.locator('#result-decompose-content .decompose-char-pinyin');
  await expect(charPinyin).toHaveText(['shēng', 'yīn']);
  await captureForPR(page, 'train-breakdown-pinyin');
});
