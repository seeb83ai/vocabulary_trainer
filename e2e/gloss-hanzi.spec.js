// @ts-check
import { test, expect } from '@playwright/test';
import { captureForPR } from './helpers/screenshot.js';
import { syncNewWordMode } from './helpers/mode.js';

// Issue #679: a dictionary gloss such as "warum (siehe 为什么)" must not show
// the answer on a card that asks for the Chinese. The prompt is a gloss
// without hanzi, and the "Also:" line shows the glosses without the hanzi
// parts.
async function setupUser(page, mode, word) {
  const email = `e2e-glosshanzi-${Date.now()}-${Math.random().toString(36).slice(2)}@test.local`;
  const regRes = await page.request.post('/api/register', { data: { email, password: 'GlossHanziTest123!' } });
  expect(regRes.ok()).toBeTruthy();
  const res = await page.request.post('/api/words', {
    data: { zh_text: word.zh, pinyin: word.pinyin, translations: { en: word.en }, tags: [], start_training: true },
  });
  expect(res.ok()).toBeTruthy();
  await page.request.patch('/api/training-filters', {
    data: { mode, langs: ['en'], bucket: '', mnemonics: true, components: true, tags: [] },
  });
  await syncNewWordMode(page, mode);
  await page.addInitScript((m) => {
    localStorage.setItem('quizMode', m);
    localStorage.setItem('quizLangs', JSON.stringify(['en']));
  }, mode);
}

const hanzi = /\p{Script=Han}/u;

test.describe('Glosses with hanzi (issue #679)', () => {
  test('Translation → Chinese: the prompt and the "Also:" line show no hanzi', async ({ page }) => {
    await setupUser(page, 'transl_to_zh', {
      zh: '为什么', pinyin: 'wèishénme', en: ['why (see 为什么)', 'how come (cf. 怎么)', 'why'],
    });

    await page.goto('/train');
    await expect(page.locator('#card-area')).toBeVisible({ timeout: 12_000 });
    await expect(page.locator('#mode-label')).toHaveText('To Chinese');
    await expect(page.locator('#prompt-word')).toHaveText('why');
    await expect(page.locator('#translations-hint')).toContainText('how come');
    await expect(page.locator('#translations-hint')).not.toContainText(hanzi);
    await captureForPR(page, 'train-gloss-without-hanzi');
  });
});
