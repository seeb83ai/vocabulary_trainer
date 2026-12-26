// @ts-check
import { test, expect } from '@playwright/test';
import { captureForPR } from './helpers/screenshot.js';
import { syncNewWordMode } from './helpers/mode.js';
import { seedReviewWord } from './helpers/db.js';

// Issue #571: "Voice → Chinese" plays the word and asks for the hanzi. A
// wrong word with the same pinyin (homophone) shows the meaning and lets the
// user type again. Skipping a voice card with "voice not available" asks the
// same word again in the fallback mode.
//
// Each test registers a fresh user, because answers and skips change the
// card order for the shared users.
function newEmail() {
  return `e2e-voicezh-${Date.now()}-${Math.random().toString(36).slice(2)}@test.local`;
}

async function setupUser(page, mode, words, email = newEmail()) {
  const regRes = await page.request.post('/api/register', { data: { email, password: 'VoiceZhTest123!' } });
  expect(regRes.ok()).toBeTruthy();
  const ids = {};
  for (const w of words) {
    const res = await page.request.post('/api/words', {
      data: { zh_text: w.zh, pinyin: w.pinyin, translations: { en: w.en }, tags: [], start_training: true },
    });
    expect(res.ok()).toBeTruthy();
    ids[(await res.json()).id] = w;
  }
  await page.request.patch('/api/training-filters', {
    data: { mode, langs: ['en'], bucket: '', mnemonics: true, components: true, tags: [] },
  });
  await syncNewWordMode(page, mode);
  await page.addInitScript((m) => {
    localStorage.setItem('quizMode', m);
    localStorage.setItem('quizLangs', JSON.stringify(['en']));
  }, mode);
  return ids;
}

// addKnownWords adds words that are never a quiz prompt, so the card under
// test stays the only one.
async function addKnownWords(page, words) {
  for (const w of words) {
    const res = await page.request.post('/api/words', {
      data: { zh_text: w.zh, pinyin: w.pinyin, translations: { en: w.en }, tags: [] },
    });
    expect(res.ok()).toBeTruthy();
    const known = await page.request.post(`/api/words/${(await res.json()).id}/known`, { data: { known: true } });
    expect(known.ok()).toBeTruthy();
  }
}

// addTrainedKnownWords adds words that were trained once (so they count as a
// mix-up) but are never a quiz prompt.
async function addTrainedKnownWords(page, words) {
  for (const w of words) {
    const res = await page.request.post('/api/words', {
      data: { zh_text: w.zh, pinyin: w.pinyin, translations: { en: w.en }, tags: [], start_training: true },
    });
    expect(res.ok()).toBeTruthy();
    const known = await page.request.post(`/api/words/${(await res.json()).id}/known`, { data: { known: true } });
    expect(known.ok()).toBeTruthy();
  }
}

async function nextCard(page, mode, ids) {
  const res = await page.request.get(`/api/quiz/next?mode=${mode}&langs=en`);
  expect(res.ok()).toBeTruthy();
  const card = await res.json();
  return ids[card.word_id];
}

async function submit(page, answer) {
  await page.locator('#answer-input').fill(answer);
  await page.locator('#answer-form button[type="submit"]').click();
  await expect(page.locator('#result-area')).toBeVisible({ timeout: 8_000 });
}

test.describe('Voice → Chinese (issue #571)', () => {
  test('the card hides the word and the meaning, plays the sound, and accepts the hanzi', async ({ page }) => {
    await setupUser(page, 'voice_to_zh', [{ zh: '水', pinyin: 'shuǐ', en: ['water'] }]);
    await page.route('**/api/audio/**', route => route.fulfill({ status: 200, contentType: 'audio/mpeg', body: Buffer.alloc(0) }));

    await page.goto('/train');
    await expect(page.locator('#card-area')).toBeVisible({ timeout: 12_000 });
    await expect(page.locator('#mode-label')).toHaveText('Voice → Chinese');
    await expect(page.locator('#prompt-word')).not.toBeVisible();
    await expect(page.locator('#translations-hint')).not.toBeVisible();
    await expect(page.locator('#play-btn')).toBeVisible();
    await captureForPR(page, 'train-voice-to-zh-card');

    await submit(page, '水');
    await expect(page.locator('#result-icon')).toHaveText('Correct');
  });

  // Issue #645: the homophone screen also has a replay button for the word.
  test('a homophone shows the meaning and a replay button and lets the user type again', async ({ page }) => {
    const ids = await setupUser(page, 'voice_to_zh', [
      { zh: '他', pinyin: 'tā', en: ['he'] },
      { zh: '她', pinyin: 'tā', en: ['she'] },
    ]);
    const word = await nextCard(page, 'voice_to_zh', ids);
    const other = word.zh === '他' ? '她' : '他';
    await page.route('**/api/audio/**', route => route.fulfill({ status: 200, contentType: 'audio/mpeg', body: Buffer.alloc(0) }));

    await page.goto('/train');
    await expect(page.locator('#card-area')).toBeVisible({ timeout: 12_000 });
    await submit(page, other);

    await expect(page.locator('#result-icon')).toHaveText('Same sound, other word');
    await expect(page.locator('#result-question')).toContainText(word.en[0]);
    await expect(page.locator('#result-question')).not.toContainText(word.zh);
    await expect(page.locator('#result-question .result-question-play')).toBeVisible();
    await expect(page.locator('#disambig-input')).toBeVisible();
    await captureForPR(page, 'train-voice-to-zh-homophone');

    const audio = page.waitForRequest(req => req.url().includes('/api/audio/'));
    await page.locator('#result-question .result-question-play').click();
    await audio;

    await page.locator('#disambig-input').fill(word.zh);
    await page.locator('#disambig-form button[type="submit"]').click();
    await expect(page.locator('#result-icon')).toHaveText('Correct', { timeout: 5_000 });
  });

  // Issue #717: the row under the result showed the tier, the count and the
  // due date of the wrong answer after the word was typed correctly.
  test('the status row shows the accepted answer after the homophone screen', async ({ page }) => {
    const email = newEmail();
    await setupUser(page, 'voice_to_zh', [{ zh: '她', pinyin: 'tā', en: ['she'] }], email);
    await addKnownWords(page, [{ zh: '他', pinyin: 'tā', en: ['he'] }]);
    seedReviewWord(email, '她', 0, 8, 9);
    await page.route('**/api/audio/**', route => route.fulfill({ status: 200, contentType: 'audio/mpeg', body: Buffer.alloc(0) }));

    await page.goto('/train');
    await expect(page.locator('#card-area')).toBeVisible({ timeout: 12_000 });
    await submit(page, '他');
    await expect(page.locator('#result-icon')).toHaveText('Same sound, other word');
    await expect(page.locator('#attempt-stats')).toHaveText('Correct: 8 / 10');
    await expect(page.locator('#next-due-info')).toHaveText('Comes back later today');

    await page.locator('#disambig-input').fill('她');
    await page.locator('#disambig-form button[type="submit"]').click();
    await expect(page.locator('#result-icon')).toHaveText('Correct', { timeout: 5_000 });
    await expect(page.locator('#attempt-stats')).toHaveText('Correct: 9 / 10');
    await expect(page.locator('#next-due-info')).toHaveText(/^Next review in \d+ days$/);
    // Learning (8 of 9) before the answer, Mastered (9 of 10) after it.
    await expect(page.locator('#bucket-info')).toHaveClass(/tier-chip-mastered/);
    await expect(page.locator('#bucket-info')).toHaveClass(/is-changed/);
    await captureForPR(page, 'train-homophone-resolved-status-row');
  });

  // Issue #628: a typed word that differs from the word in one character with
  // the same pinyin (他 for 她) is a homophone, also when the typed text is
  // not a word of the user.
  test('one character with the same sound shows the meaning and lets the user type again', async ({ page }) => {
    const ids = await setupUser(page, 'voice_to_zh', [{ zh: '她有孩子', pinyin: 'tā yǒu háizi', en: ['she has a child'] }]);
    await addKnownWords(page, [{ zh: '他', pinyin: 'tā', en: ['he'] }, { zh: '她', pinyin: 'tā', en: ['she'] }]);
    expect(await nextCard(page, 'voice_to_zh', ids)).toBeTruthy();

    await page.goto('/train');
    await expect(page.locator('#card-area')).toBeVisible({ timeout: 12_000 });
    await submit(page, '他有孩子');

    await expect(page.locator('#result-icon')).toHaveText('Same sound, other word');
    await expect(page.locator('#result-question')).toContainText('she has a child');

    await page.locator('#disambig-input').fill('她有孩子');
    await page.locator('#disambig-form button[type="submit"]').click();
    await expect(page.locator('#result-icon')).toHaveText('Correct', { timeout: 5_000 });
  });

  // Issues #677, #678: the answer typed again is checked like the first
  // answer, so the word's trailing "?" is not needed.
  test('the answer typed again on the homophone screen does not need the punctuation', async ({ page }) => {
    const ids = await setupUser(page, 'voice_to_zh', [{ zh: '他在哪儿?', pinyin: 'tā zài nǎr?', en: ['Where is he?'] }]);
    await addKnownWords(page, [{ zh: '他', pinyin: 'tā', en: ['he'] }, { zh: '她', pinyin: 'tā', en: ['she'] }]);
    expect(await nextCard(page, 'voice_to_zh', ids)).toBeTruthy();

    await page.goto('/train');
    await expect(page.locator('#card-area')).toBeVisible({ timeout: 12_000 });
    await submit(page, '她在哪儿');

    await expect(page.locator('#result-icon')).toHaveText('Same sound, other word');
    await page.locator('#disambig-input').fill('他在哪儿');
    await captureForPR(page, 'train-homophone-retype-without-punctuation');
    await page.locator('#disambig-form button[type="submit"]').click();
    await expect(page.locator('#result-icon')).toHaveText('Correct', { timeout: 5_000 });
    await captureForPR(page, 'train-homophone-retype-accepted');
  });

  // Issue #628: on a Voice → Translation card, a meaning with one other word
  // of the same sound ("he" for "she") shows the homophone screen with the
  // hanzi and a replay button.
  test('Voice → Translation: one other word with the same sound shows the hanzi and lets the user type again', async ({ page }) => {
    const ids = await setupUser(page, 'voice_to_transl', [{ zh: '她有孩子', pinyin: 'tā yǒu háizi', en: ['she has a child'] }]);
    await addKnownWords(page, [{ zh: '他', pinyin: 'tā', en: ['he'] }, { zh: '她', pinyin: 'tā', en: ['she'] }]);
    expect(await nextCard(page, 'voice_to_transl', ids)).toBeTruthy();
    await page.route('**/api/audio/**', route => route.fulfill({ status: 200, contentType: 'audio/mpeg', body: Buffer.alloc(0) }));

    await page.goto('/train');
    await expect(page.locator('#card-area')).toBeVisible({ timeout: 12_000 });
    await submit(page, 'He has a child');

    await expect(page.locator('#result-icon')).toHaveText('Same sound, other word');
    await expect(page.locator('#result-subtitle')).toHaveText('Your word sounds the same. Look at the Chinese and type the meaning again.');
    await expect(page.locator('#result-question')).toContainText('她有孩子');
    await expect(page.locator('#result-question')).not.toContainText('she has a child');
    await expect(page.locator('#result-question .result-question-play')).toBeVisible();
    await captureForPR(page, 'train-voice-to-transl-homophone-one-word');

    await page.locator('#disambig-input').fill('she has a child');
    await page.locator('#disambig-form button[type="submit"]').click();
    await expect(page.locator('#result-icon')).toHaveText('Correct', { timeout: 5_000 });
  });

  // Issue #624: on a Voice → Translation card, the meaning of another word
  // with the same sound shows the homophone screen with the hanzi (issue
  // #628) and a replay button.
  test('Voice → Translation: a homophone\'s meaning shows the hanzi and a replay button and lets the user type again', async ({ page }) => {
    const ids = await setupUser(page, 'voice_to_transl', [
      { zh: '角', pinyin: 'jiǎo', en: ['corner'] },
      { zh: '脚', pinyin: 'jiǎo', en: ['foot'] },
    ]);
    const word = await nextCard(page, 'voice_to_transl', ids);
    const other = word.zh === '角' ? 'foot' : 'corner';
    await page.route('**/api/audio/**', route => route.fulfill({ status: 200, contentType: 'audio/mpeg', body: Buffer.alloc(0) }));

    await page.goto('/train');
    await expect(page.locator('#card-area')).toBeVisible({ timeout: 12_000 });
    await submit(page, other);

    await expect(page.locator('#result-icon')).toHaveText('Same sound, other word');
    await expect(page.locator('#result-subtitle')).not.toContainText(word.en[0]);
    await expect(page.locator('#result-question')).not.toContainText(word.en[0]);
    await expect(page.locator('#result-question')).toContainText(word.zh);
    await expect(page.locator('#result-question .result-question-play')).toBeVisible();
    await expect(page.locator('#disambig-input')).toHaveAttribute('placeholder', 'Type English');
    await captureForPR(page, 'train-voice-to-transl-homophone');

    const audio = page.waitForRequest(req => req.url().includes('/api/audio/'));
    await page.locator('#result-question .result-question-play').click();
    await audio;

    await page.locator('#disambig-input').fill(other);
    await page.locator('#disambig-form button[type="submit"]').click();
    await expect(page.locator('#disambig-feedback')).toBeVisible();

    await page.locator('#disambig-input').fill(word.en[0]);
    await page.locator('#disambig-form button[type="submit"]').click();
    await expect(page.locator('#result-icon')).toHaveText('Correct', { timeout: 5_000 });
  });

  // Issue #655: on a Voice → Translation card for 段 duàn, "fast" (快 kuài) is
  // not the "Same sound" screen, although 快 sounds like 块 kuài, which also
  // means "piece". On a 块 card, the box shows 快, the word with the same sound.
  // Issue #686: it is still a mix-up with 快, like on the other card modes.
  test('Voice → Translation: a meaning of a word with other pinyin is a mix-up, not the same sound', async ({ page }) => {
    await setupUser(page, 'voice_to_transl', [{ zh: '段', pinyin: 'duàn', en: ['section', 'piece'] }]);
    await addTrainedKnownWords(page, [
      { zh: '块', pinyin: 'kuài', en: ['piece'] },
      { zh: '快', pinyin: 'kuài', en: ['fast'] },
    ]);
    await page.route('**/api/audio/**', route => route.fulfill({ status: 200, contentType: 'audio/mpeg', body: Buffer.alloc(0) }));

    await page.goto('/train');
    await expect(page.locator('#card-area')).toBeVisible({ timeout: 12_000 });
    await submit(page, 'fast');

    await expect(page.locator('#result-icon')).toHaveText('That’s a different word');
    await expect(page.locator('#disambig-input')).toHaveCount(0);
    await expect(page.locator('#result-mixup')).toContainText('快');
    await captureForPR(page, 'train-voice-mixup-other-sound');

    const mismatches = await page.request.get('/api/mismatches');
    expect(mismatches.ok()).toBeTruthy();
    expect(JSON.stringify(await mismatches.json())).toContain('快');
  });

  test('Voice → Translation: the box shows the word with the same sound', async ({ page }) => {
    await setupUser(page, 'voice_to_transl', [{ zh: '块', pinyin: 'kuài', en: ['piece'] }]);
    await addTrainedKnownWords(page, [
      { zh: '爱', pinyin: 'ài', en: ['love', 'fast'] },
      { zh: '快', pinyin: 'kuài', en: ['fast'] },
    ]);
    await page.route('**/api/audio/**', route => route.fulfill({ status: 200, contentType: 'audio/mpeg', body: Buffer.alloc(0) }));

    await page.goto('/train');
    await expect(page.locator('#card-area')).toBeVisible({ timeout: 12_000 });
    await submit(page, 'fast');

    await expect(page.locator('#result-icon')).toHaveText('Same sound, other word');
    await expect(page.locator('#result-area')).toContainText('快');
    await expect(page.locator('#result-area')).not.toContainText('爱');
  });

  test('a wrong word with other pinyin is a normal wrong answer', async ({ page }) => {
    await setupUser(page, 'voice_to_zh', [{ zh: '水', pinyin: 'shuǐ', en: ['water'] }]);
    await page.goto('/train');
    await expect(page.locator('#card-area')).toBeVisible({ timeout: 12_000 });
    await submit(page, '火');
    await expect(page.locator('#result-icon')).toHaveText('Not quite');
    await expect(page.locator('#disambig-input')).toHaveCount(0);
  });

  test('skip with "voice not available" asks the same word as Translation → Chinese', async ({ page }) => {
    await setupUser(page, 'voice_to_zh', [{ zh: '水', pinyin: 'shuǐ', en: ['water'] }]);
    let skipCalls = 0;
    page.on('request', req => { if (req.url().includes('/api/quiz/skip')) skipCalls += 1; });
    page.on('dialog', dialog => dialog.accept());

    await page.goto('/train');
    await expect(page.locator('#card-area')).toBeVisible({ timeout: 12_000 });
    await page.locator('#skip-today-btn').click();

    await expect(page.locator('#mode-label')).toHaveText('To Chinese');
    await expect(page.locator('#prompt-word')).toHaveText('water');
    await expect(page.locator('#play-btn')).not.toBeVisible();
    await captureForPR(page, 'train-voice-to-zh-skip-fallback');
    await submit(page, '水');
    await expect(page.locator('#result-icon')).toHaveText('Correct');
    expect(skipCalls).toBe(0);
  });

  test('skip with "voice not available" asks a Voice → Translation word as Chinese → Translation', async ({ page }) => {
    await setupUser(page, 'voice_to_transl', [{ zh: '水', pinyin: 'shuǐ', en: ['water'] }]);
    let skipCalls = 0;
    page.on('request', req => { if (req.url().includes('/api/quiz/skip')) skipCalls += 1; });
    page.on('dialog', dialog => dialog.accept());

    await page.goto('/train');
    await expect(page.locator('#card-area')).toBeVisible({ timeout: 12_000 });
    await expect(page.locator('#prompt-word')).not.toBeVisible();
    await page.locator('#skip-today-btn').click();

    await expect(page.locator('#mode-label')).toHaveText('Chinese');
    await expect(page.locator('#prompt-word')).toHaveText('水');
    await submit(page, 'water');
    await expect(page.locator('#result-icon')).toHaveText('Correct');
    expect(skipCalls).toBe(0);
  });

  test('Settings offers Voice → Chinese, by default for Practicing to Mastered', async ({ page }) => {
    await setupUser(page, 'random', [{ zh: '水', pinyin: 'shuǐ', en: ['water'] }]);
    await page.goto('/settings');
    const row = page.locator('[data-random-mode-row="voice_to_zh"]');
    await expect(row).toContainText('Voice → Chinese');
    await expect(page.locator('#random-mode-voice_to_zh-from')).toHaveValue('70-84');
    await expect(page.locator('#random-mode-voice_to_zh-to')).toHaveValue('85-100');
    await expect(page.locator('#random-mode-voice_to_zh-off')).not.toBeChecked();
    await expect(page.locator('#cycle-step-1 option[value="voice_to_zh"]')).toHaveCount(1);
    await row.scrollIntoViewIfNeeded();
    await captureForPR(page, 'settings-voice-to-zh-range');
  });
});
