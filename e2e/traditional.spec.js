// @ts-check
import { test, expect } from '@playwright/test';
import { captureForPR } from './helpers/screenshot.js';
import { syncNewWordMode } from './helpers/mode.js';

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

test.describe('Show Traditional Chinese', () => {
  test('the setting adds the hint to the new-word card, the Chinese prompt and the result', async ({ page }) => {
    await registerFreshUser(page, 'trad-hint');
    const res = await page.request.post('/api/words', {
      data: { zh_text: '说话', pinyin: '', translations: { en: ['to speak'] }, translation_sources: { en: ['user'] }, tags: [] },
    });
    expect(res.status()).toBe(201);
    await useMode(page, 'zh_to_transl');

    // Off by default: no hint.
    await page.goto('/train');
    await expect(page.locator('#new-word-zh')).toHaveText('说话', { timeout: 12_000 });
    await expect(page.locator('#new-word-traditional')).toBeHidden();

    await page.goto('/settings');
    const toggle = page.locator('#show-traditional');
    await expect(toggle).toBeEnabled();
    await expect(toggle).not.toBeChecked();
    await page.locator('.ui-toggle:has(#show-traditional)').click();
    await expect.poll(async () => (await (await page.request.get('/api/settings')).json()).show_traditional).toBe(true);
    await toggle.scrollIntoViewIfNeeded();
    await captureForPR(page, 'settings-show-traditional');

    await page.goto('/train');
    await expect(page.locator('#new-word-pinyin + #new-word-traditional')).toHaveText('(說話)', { timeout: 12_000 });
    await captureForPR(page, 'train-new-word-traditional');
    await page.locator('#new-word-zh-input').fill('说话');
    await page.locator('#new-word-zh-input').dispatchEvent('input');
    await page.locator('#new-word-trans-input').fill('to speak');
    await page.locator('#new-word-trans-input').dispatchEvent('input');
    await page.locator('#new-word-got-it-btn').click();

    await expect(page.locator('#prompt-word')).toHaveText('说话', { timeout: 8_000 });
    await expect(page.locator('#prompt-traditional')).toHaveText('(說話)');
    await captureForPR(page, 'train-card-traditional');
    await page.locator('#answer-input').fill('to speak');
    await page.locator('#answer-form button[type="submit"]').click();
    await expect(page.locator('#result-icon')).toBeVisible({ timeout: 8_000 });
    await expect(page.locator('#word-breakdown .tr-pinyin-lg + .tr-trad')).toHaveText('(說話)');
    await captureForPR(page, 'train-result-traditional');
  });

  test('with pinyin on the card, the hint is on the pinyin line', async ({ page }) => {
    await registerFreshUser(page, 'trad-pinyin-line');
    const res = await page.request.post('/api/words', {
      data: { zh_text: '说话', pinyin: 'shuōhuà', translations: { en: ['to speak'] }, translation_sources: { en: ['user'] }, tags: [], start_training: true },
    });
    expect(res.status()).toBe(201);
    const settings = await (await page.request.get('/api/settings')).json();
    await page.request.patch('/api/settings', { data: { ...settings, show_traditional: true, blur_pinyin: false } });
    await useMode(page, 'zh_pinyin_to_transl');

    await page.goto('/train');
    const pinyin = page.locator('#pinyin-hint');
    const hint = page.locator('#prompt-traditional');
    await expect(pinyin).toHaveText('shuōhuà', { timeout: 12_000 });
    await expect(hint).toHaveText('(說話)');
    const p = await pinyin.boundingBox();
    const h = await hint.boundingBox();
    expect(Math.abs((p.y + p.height / 2) - (h.y + h.height / 2))).toBeLessThan(6);
    expect(h.x).toBeGreaterThan(p.x + p.width - 1);
    await captureForPR(page, 'train-card-pinyin-traditional');
  });

  test('no hint before the answer when the prompt is not Chinese', async ({ page }) => {
    await registerFreshUser(page, 'trad-to-zh');
    const res = await page.request.post('/api/words', {
      data: { zh_text: '说话', pinyin: '', translations: { en: ['to speak'] }, translation_sources: { en: ['user'] }, tags: [], start_training: true },
    });
    expect(res.status()).toBe(201);
    const settings = await (await page.request.get('/api/settings')).json();
    await page.request.patch('/api/settings', { data: { ...settings, show_traditional: true } });
    await useMode(page, 'transl_to_zh');

    await page.goto('/train');
    await expect(page.locator('#prompt-word')).toHaveText('to speak', { timeout: 12_000 });
    await expect(page.locator('#prompt-traditional')).toBeHidden();
    await expect(page.locator('#card-area')).not.toContainText('說話');
  });

  // Issue #717: the "Skipped" screen never had the traditional form.
  test('the skip screen shows the hint', async ({ page }) => {
    await registerFreshUser(page, 'trad-skip');
    await addWord(page, '说话', 'to speak');
    const settings = await (await page.request.get('/api/settings')).json();
    await page.request.patch('/api/settings', { data: { ...settings, show_traditional: true, skip_reveal_answer: true } });
    await useMode(page, 'transl_to_zh');

    await page.goto('/train');
    await expect(page.locator('#prompt-word')).toHaveText('to speak', { timeout: 12_000 });
    await page.locator('#skip-today-btn').click();
    await expect(page.locator('#result-icon')).toHaveText('Skipped', { timeout: 8_000 });
    await expect(page.locator('#word-breakdown .tr-trad')).toHaveText('(說話)');
    await captureForPR(page, 'train-skip-traditional');
  });

  test('Mismatches show the traditional form of each side', async ({ page }) => {
    await registerFreshUser(page, 'trad-mismatch');
    await page.route('**/api/mismatches', r => r.fulfill({
      json: [{
        zh_kind: 'word', zh_word_id: 1, zh_text: '鞋', zh_pinyin: 'xié', zh_translations: { en: ['shoe'] },
        confused_with_kind: 'word', confused_with_id: 2, confused_with_text: '书', confused_with_traditional: '書',
        confused_with_pinyin: 'shū', confused_with_translations: { en: ['book'] },
        mode: 'zh_to_transl', count: 2, last_seen: new Date().toISOString(),
      }],
    }));
    await page.goto('/mismatches');
    const row = page.locator('#mismatches-list .mm-row');
    await expect(row.locator('.mm-py + .mm-trad')).toHaveText('(書)', { timeout: 8_000 });
    await expect(row.locator('.mm-trad')).toHaveCount(1);
    await captureForPR(page, 'mismatches-traditional');
  });

  test('the setting is disabled while the dictionary has no traditional forms', async ({ page }) => {
    await registerFreshUser(page, 'trad-unavailable');
    await page.route('**/api/settings', async route => {
      if (route.request().method() !== 'GET') return route.continue();
      const response = await route.fetch();
      route.fulfill({ response, json: { ...(await response.json()), traditional_available: false } });
    });
    await page.goto('/settings');
    await expect(page.locator('#show-traditional')).toBeDisabled({ timeout: 8_000 });
    await expect(page.locator('#show-traditional-unavailable')).toBeVisible();
    await page.locator('#show-traditional').scrollIntoViewIfNeeded();
    await captureForPR(page, 'settings-show-traditional-unavailable');
  });
});

async function setupToZh(page, prefix, showTraditional) {
  await registerFreshUser(page, prefix);
  const res = await page.request.post('/api/words', {
    data: { zh_text: '说话', pinyin: '', translations: { en: ['to speak'] }, translation_sources: { en: ['user'] }, tags: [], start_training: true },
  });
  expect(res.status()).toBe(201);
  const settings = await (await page.request.get('/api/settings')).json();
  await page.request.patch('/api/settings', { data: { ...settings, show_traditional: showTraditional } });
  await useMode(page, 'transl_to_zh');
  await page.goto('/train');
  await expect(page.locator('#prompt-word')).toHaveText('to speak', { timeout: 12_000 });
}

async function answer(page, text) {
  await page.locator('#answer-input').fill(text);
  await page.locator('#answer-form button[type="submit"]').click();
  await expect(page.locator('#result-icon')).toBeVisible({ timeout: 8_000 });
}

test.describe('Traditional input', () => {
  test('a traditional answer is correct when the setting is on', async ({ page }) => {
    await setupToZh(page, 'trad-input-on', true);
    await answer(page, '說話');
    await expect(page.locator('#result-icon')).toHaveText('Correct');
    await captureForPR(page, 'train-traditional-answer-correct');
  });

  test('an answer that mixes both scripts is wrong', async ({ page }) => {
    await setupToZh(page, 'trad-input-mixed', true);
    await answer(page, '說话');
    await expect(page.locator('#result-icon')).toHaveText('Not quite');
  });

  test('a traditional answer is wrong when the setting is off', async ({ page }) => {
    await setupToZh(page, 'trad-input-off', false);
    await answer(page, '說話');
    await expect(page.locator('#result-icon')).toHaveText('Not quite');
  });

  // Issue #734: the retype screen refused the traditional form of a word that
  // ends in punctuation, so the learner could not continue with it.
  test('the retype after a wrong answer accepts the traditional form of a word that ends in ？', async ({ page }) => {
    await registerFreshUser(page, 'trad-retype');
    const res = await page.request.post('/api/words', {
      data: { zh_text: '你好吗？', traditional: '你好嗎？', pinyin: '', translations: { en: ['how are you'] }, translation_sources: { en: ['user'] }, tags: [], start_training: true },
    });
    expect(res.status()).toBe(201);
    const settings = await (await page.request.get('/api/settings')).json();
    await page.request.patch('/api/settings', { data: { ...settings, show_traditional: true, wrong_answer_retry_mode: 'matched' } });
    await useMode(page, 'transl_to_zh');
    await page.goto('/train');
    await expect(page.locator('#prompt-word')).toHaveText('how are you', { timeout: 12_000 });
    await answer(page, '不知道');
    await expect(page.locator('#result-icon')).toHaveText('Not quite');

    const retype = page.locator('#wrong-retype-zh-input');
    const next = page.locator('#next-btn');
    await expect(next).toBeDisabled();
    await retype.fill('你們好嗎');
    await expect(next).toBeDisabled();
    for (const text of ['你好嗎', '你好嗎？', '你好吗']) {
      await retype.fill('');
      await expect(next).toBeDisabled();
      await retype.fill(text);
      await expect(page.locator('#wrong-retype-zh-check')).toHaveText('✓');
      await expect(next).toBeEnabled();
      if (text === '你好嗎') {
        // The color of the button has a transition.
        await expect(next).toHaveCSS('background-color', 'rgb(37, 99, 235)');
        await captureForPR(page, 'train-retype-traditional-punctuation');
      }
    }
  });

  test('the character breakdown shows the traditional characters that differ', async ({ page }) => {
    await page.route('**/api/hanzi/decompose*', route => {
      const chars = [...new URL(route.request().url()).searchParams.get('chars')];
      route.fulfill({ json: chars.map(c => ({ character: c, definition: `def ${c}`, components: [] })) });
    });
    await setupToZh(page, 'trad-breakdown', true);
    await answer(page, '说');
    await expect(page.locator('#result-icon')).toHaveText('Not quite');
    await page.locator('#result-decompose-toggle').click();
    const block = page.locator('#result-decompose-traditional');
    await expect(block).toBeVisible();
    await expect(block).toContainText('Traditional');
    await expect(block).toContainText('說');
    await expect(block).toContainText('話');
    await captureForPR(page, 'train-traditional-breakdown');
  });
});

test.describe('Simplified and traditional when adding a word', () => {
  test('leaving the Chinese field converts traditional input and fills the traditional form', async ({ page }) => {
    await registerFreshUser(page, 'trad-add');
    await page.goto('/vocab');
    await page.locator('#open-add-btn').click();
    const zh = page.locator('#form-zh');
    const trad = page.locator('#form-traditional');

    // Traditional input: the field gets the simplified form.
    await zh.fill('說話');
    await zh.press('Tab');
    await expect(zh).toHaveValue('说话');
    await expect(trad).toHaveValue('說話');

    // Simplified input: the traditional form from the dictionary, char by
    // char for a word the dictionary does not have.
    await zh.fill('门窗');
    await zh.press('Tab');
    await expect(trad).toHaveValue('門窗');
    await expect(zh).toHaveValue('门窗');

    // A traditional form the learner typed is kept.
    await trad.fill('门窓');
    await zh.fill('门');
    await zh.press('Tab');
    await expect(trad).toHaveValue('门窓');
  });

  test('the saved word of a traditional input is the simplified word', async ({ page }) => {
    await registerFreshUser(page, 'trad-save');
    await page.goto('/vocab');
    await page.locator('#open-add-btn').click();
    await page.locator('#form-zh').fill('門窗');
    await page.locator('#form-zh').press('Tab');
    await expect(page.locator('#form-zh')).toHaveValue('门窗');
    await expect(page.locator('#form-traditional')).toHaveValue('門窗');
    await page.locator('#form-title').scrollIntoViewIfNeeded();
    await captureForPR(page, 'vocab-add-traditional-input');
    await page.locator('.en-input').first().fill('doors and windows');
    await page.locator('#form-start-training').check();
    await page.locator('#word-form button[type="submit"]').click();
    const row = page.locator('#words-tbody .vb-row', { has: page.locator('.vb-row-zh', { hasText: /^门窗$/ }) });
    await expect(row.locator('.vb-row-trad')).toHaveText('(門窗)');
  });
});
