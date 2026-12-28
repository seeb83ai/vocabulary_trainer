// @ts-check
import { test, expect } from '@playwright/test';
import { captureForPR } from './helpers/screenshot.js';

// Redesigned Pinyin page (app redesign handoff): sticky bar with violet
// progress and group chips, big play button, 2×2 options, a result card
// with all tones, and the done / empty states. The e2e DB has no pinyin
// sounds, so the pinyin API is mocked per test.

test.use({ storageState: 'e2e/.auth/user.json' });

const CARD_MC = {
  sound_id: 11, audio_file: 'ma3.mp3', mode: 'multiple_choice',
  options: [
    { sound_id: 10, label: 'mā' }, { sound_id: 12, label: 'má' },
    { sound_id: 11, label: 'mǎ' }, { sound_id: 13, label: 'mà' },
  ],
};

const WRONG_ANSWER = {
  correct: false, correct_answer: 'mǎ', your_answer: '13', interval_days: 0,
  total_correct: 2, total_attempts: 5, learning: false, tier: 'Struggling',
  confused_with: { confused_with_label: 'mà', count: 3 },
  tone_variants: [
    { label: 'mā', filename: 'ma1.mp3', tone: 1, current: false },
    { label: 'má', filename: 'ma2.mp3', tone: 2, current: false },
    { label: 'mǎ', filename: 'ma3.mp3', tone: 3, current: true },
    { label: 'mà', filename: 'ma4.mp3', tone: 4, current: false },
  ],
};

async function mockPinyin(page, { next, stats = { due_today: 4, total: 1600 }, answer = WRONG_ANSWER, tags = ['tones', 'initials'] }) {
  await page.route('**/api/pinyin-quiz/audio/**', r => r.fulfill({ status: 204, body: '' }));
  await page.route('**/api/pinyin-quiz/tags', r => r.fulfill({ json: tags }));
  await page.route('**/api/pinyin-quiz/stats**', r => r.fulfill({ json: stats }));
  await page.route('**/api/pinyin-quiz/next**', r => next
    ? r.fulfill({ json: next })
    : r.fulfill({ status: 404, json: { error: 'no pinyin sounds available' } }));
  await page.route('**/api/pinyin-quiz/answer', r => r.fulfill({ json: answer }));
}

test.describe('Pinyin redesign', () => {
  test.use({ viewport: { width: 1280, height: 900 } });

  test('question card with the sticky bar, then a wrong answer shows all tones', async ({ page }) => {
    await mockPinyin(page, { next: CARD_MC });
    await page.goto('/pinyin');

    await expect(page.locator('#card-area')).toBeVisible({ timeout: 10_000 });
    await expect(page.locator('#pinyin-bar')).toBeVisible();
    await expect(page.locator('#pinyin-progress-label')).toHaveText('0 of 4 today');
    await expect(page.locator('#pinyin-total-label')).toHaveText('4 due · 1600 sounds');
    await expect(page.locator('#tag-chips .tag-btn')).toHaveCount(3);
    await expect(page.locator('#tag-chips .tag-btn').first()).toHaveAttribute('aria-pressed', 'true');
    await expect(page.locator('#mode-label')).toHaveText('Listen → pick');
    await expect(page.locator('#mc-options .mc-btn')).toHaveCount(4);
    await captureForPR(page, 'pinyin-question');

    await page.locator('#mc-options .mc-btn', { hasText: 'mà' }).click();
    await expect(page.locator('#result-area')).toBeVisible();
    await expect(page.locator('#result-icon')).toHaveText('Not quite');
    await expect(page.locator('#result-correct-answer')).toHaveText('mǎ');
    await expect(page.locator('#result-your-answer')).toContainText('mà');
    await expect(page.locator('#result-confusion')).toContainText('mà');
    const variants = page.locator('#tone-variants .py-variant');
    await expect(variants).toHaveCount(4);
    await expect(variants.nth(2)).toHaveAttribute('aria-current', 'true');
    await expect(variants.nth(0)).toContainText('1st');
    await expect(page.locator('#bucket-info')).toHaveClass(/tier-chip-struggling/);
    await expect(page.locator('#bucket-info')).toContainText('Struggling');
    await expect(page.locator('#pinyin-progress-label')).toHaveText('1 of 5 today');
    await captureForPR(page, 'pinyin-result-wrong');
  });

  test('done state links to word training', async ({ page }) => {
    await mockPinyin(page, { next: null, stats: { due_today: 0, total: 1600 } });
    await page.goto('/pinyin');
    await expect(page.locator('#success-state')).toBeVisible({ timeout: 10_000 });
    await expect(page.locator('#success-state a[href="/train"]')).toBeVisible();
    await captureForPR(page, 'pinyin-done');
  });

  test('empty state explains the import', async ({ page }) => {
    await mockPinyin(page, { next: null, stats: { due_today: 0, total: 0 }, tags: [] });
    await page.goto('/pinyin');
    await expect(page.locator('#empty-state')).toBeVisible({ timeout: 10_000 });
    await expect(page.locator('#empty-state code')).toHaveText('make import-pinyin');
  });
});

test.describe('Pinyin redesign – phone', () => {
  test.use({ viewport: { width: 390, height: 844 } });

  test('the play button and 2×2 options fit a phone', async ({ page }) => {
    await mockPinyin(page, { next: CARD_MC });
    await page.goto('/pinyin');
    await expect(page.locator('#card-area')).toBeVisible({ timeout: 10_000 });
    const play = await page.locator('#play-btn').boundingBox();
    expect(play?.width).toBe(112);
    const first = await page.locator('#mc-options .mc-btn').nth(0).boundingBox();
    const second = await page.locator('#mc-options .mc-btn').nth(1).boundingBox();
    expect(Math.abs((first?.y ?? 0) - (second?.y ?? 1))).toBeLessThan(1);
    const scrollW = await page.evaluate(() => document.documentElement.scrollWidth);
    expect(scrollW).toBeLessThanOrEqual(390);
    await captureForPR(page, 'pinyin-question-phone');
  });
});

// Issue #738: a failed answer request must not block the training.
test.describe('Pinyin – retry, dialogs and sound (issue #738)', () => {
  test.use({ viewport: { width: 1280, height: 900 } });

  const RIGHT_ANSWER = { ...WRONG_ANSWER, correct: true, your_answer: '11', confused_with: null };
  const CARD_TYPE = { sound_id: 21, audio_file: 'ba4.mp3', mode: 'type' };

  // failFirstAnswer lets the first answer request fail and records all bodies.
  async function failFirstAnswer(page) {
    const bodies = [];
    await page.route('**/api/pinyin-quiz/answer', (r) => {
      bodies.push(r.request().postDataJSON());
      return bodies.length === 1
        ? r.fulfill({ status: 500, json: { error: 'database is locked' } })
        : r.fulfill({ json: RIGHT_ANSWER });
    });
    return bodies;
  }

  async function countNextRequests(page) {
    const urls = [];
    page.on('request', (r) => { if (r.url().includes('/api/pinyin-quiz/next')) urls.push(r.url()); });
    return urls;
  }

  test('a failed answer shows the error and the learner can pick again', async ({ page }) => {
    await mockPinyin(page, { next: CARD_MC });
    const bodies = await failFirstAnswer(page);
    await page.goto('/pinyin');
    const options = page.locator('#mc-options .mc-btn');
    await expect(options).toHaveCount(4, { timeout: 10_000 });
    const before = await page.locator('#mc-options').innerHTML();

    await options.filter({ hasText: 'mǎ' }).click();
    await expect(page.locator('#error-msg')).toHaveText('database is locked');
    expect(await page.locator('#mc-options').innerHTML()).toBe(before);

    await options.filter({ hasText: 'mǎ' }).click();
    await expect(page.locator('#result-area')).toBeVisible();
    await expect(page.locator('#result-icon')).toHaveText('Correct');
    await expect(page.locator('#error-state')).toBeHidden();
    await expect(page.locator('#pinyin-progress-label')).toHaveText('1 of 5 today');
    const sent = { sound_id: 11, answer: '11', mode: 'multiple_choice' };
    expect(bodies).toEqual([sent, sent]);
  });

  test('a failed typed answer stays in the field and can be sent again', async ({ page }) => {
    await mockPinyin(page, { next: CARD_TYPE });
    const bodies = await failFirstAnswer(page);
    await page.goto('/pinyin');
    const input = page.locator('#answer-input');
    await expect(input).toBeVisible({ timeout: 10_000 });

    await input.fill('ba4');
    await input.press('Enter');
    await expect(page.locator('#error-msg')).toHaveText('database is locked');
    await expect(input).toHaveValue('ba4');

    await input.press('Enter');
    await expect(page.locator('#result-area')).toBeVisible();
    await expect(page.locator('#error-state')).toBeHidden();
    expect(bodies.map(b => b.answer)).toEqual(['ba4', 'ba4']);
  });

  test('a late failure of an old card does not unlock the next card', async ({ page }) => {
    await mockPinyin(page, { next: CARD_MC });
    const held = [];
    await page.route('**/api/pinyin-quiz/answer', (r) => { held.push(r); });
    await page.goto('/pinyin');
    const option = page.locator('#mc-options .mc-btn', { hasText: 'mǎ' });
    await option.click({ timeout: 10_000 });
    await expect.poll(() => held.length).toBe(1);

    // A group chip loads a new card while the first answer is on its way.
    const next = page.waitForResponse('**/api/pinyin-quiz/next**');
    await page.locator('#tag-chips .tag-btn', { hasText: 'tones' }).click();
    await next;
    await option.click();
    await expect.poll(() => held.length).toBe(2);

    await held[0].fulfill({ status: 500, json: { error: 'database is locked' } });
    await expect(page.locator('#error-msg')).toHaveText('database is locked');
    await option.click();
    await page.waitForTimeout(300);
    expect(held.length).toBe(2);
  });

  test('Enter in the report dialog does not load the next card', async ({ page }) => {
    await mockPinyin(page, { next: CARD_MC });
    const nextRequests = await countNextRequests(page);
    await page.goto('/pinyin');
    await page.locator('#mc-options .mc-btn', { hasText: 'mà' }).click({ timeout: 10_000 });
    await expect(page.locator('#result-area')).toBeVisible();

    await page.locator('#nav-report').click({ timeout: 10_000 });
    await expect(page.locator('#issue-modal')).toBeVisible({ timeout: 10_000 });
    await page.locator('#issue-title').press('Enter');
    await page.locator('#issue-description').fill('one');
    await page.locator('#issue-description').press('Enter');
    await expect(page.locator('#issue-description')).toHaveValue('one\n');
    await page.locator('#issue-cancel').press('Enter');
    await expect(page.locator('#issue-modal')).toBeHidden();
    await expect(page.locator('#result-area')).toBeVisible();
    expect(nextRequests).toHaveLength(1);

    // Without the dialog, Enter still continues.
    await page.keyboard.press('Enter');
    await expect(page.locator('#card-area')).toBeVisible();
    expect(nextRequests).toHaveLength(2);
  });

  test('Enter in the More sheet does not load the next card', async ({ page }) => {
    await page.setViewportSize({ width: 390, height: 844 });
    await mockPinyin(page, { next: CARD_MC });
    const nextRequests = await countNextRequests(page);
    await page.goto('/pinyin');
    await page.locator('#mc-options .mc-btn', { hasText: 'mà' }).click({ timeout: 10_000 });
    await expect(page.locator('#result-area')).toBeVisible();

    await page.locator('#tab-more').click();
    await page.locator('#more-sheet a[href="/settings"]').press('Enter');
    await expect(page).toHaveURL(/\/settings$/);
    expect(nextRequests).toHaveLength(1);
  });

  test('the sound of the last card stops when the learner continues', async ({ page }) => {
    // 30 s of silence, so a clip that nobody stops still plays at the end.
    const samples = 30 * 8000;
    const wav = Buffer.alloc(44 + samples, 128);
    wav.write('RIFF', 0); wav.writeUInt32LE(36 + samples, 4); wav.write('WAVEfmt ', 8);
    wav.writeUInt32LE(16, 16); wav.writeUInt16LE(1, 20); wav.writeUInt16LE(1, 22);
    wav.writeUInt32LE(8000, 24); wav.writeUInt32LE(8000, 28);
    wav.writeUInt16LE(1, 32); wav.writeUInt16LE(8, 34);
    wav.write('data', 36); wav.writeUInt32LE(samples, 40);

    await page.addInitScript(() => {
      window.__clips = [];
      const play = HTMLMediaElement.prototype.play;
      HTMLMediaElement.prototype.play = function () {
        window.__clips.push(this);
        return play.call(this);
      };
    });
    const playing = () => page.evaluate(() =>
      window.__clips.filter(c => !c.paused && c.currentTime > 0).map(c => c.src.split('/').pop()));

    await mockPinyin(page, { next: CARD_MC });
    await page.route('**/api/pinyin-quiz/audio/**', r => r.fulfill({ contentType: 'audio/wav', body: wav }));
    await page.goto('/pinyin');
    await page.locator('#mc-options .mc-btn', { hasText: 'mà' }).click({ timeout: 10_000 });
    await page.locator('#tone-variants .py-variant').first().click();
    await expect.poll(playing).toEqual(['ma1.mp3']);

    // No card is due any more: the done screen is silent.
    await page.route('**/api/pinyin-quiz/next**', r => r.fulfill({ status: 404, json: { error: 'no pinyin sounds available' } }));
    await page.locator('#next-btn').click();
    await expect(page.locator('#success-state')).toBeVisible();
    expect(await playing()).toEqual([]);
  });
});
