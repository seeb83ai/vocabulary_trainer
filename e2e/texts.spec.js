// @ts-check
import { test, expect } from '@playwright/test';
import { captureForPR } from './helpers/screenshot.js';

// Reading page (/texts): generate a Chinese text from known words, read it
// with pinyin / translation subtitles (on, off, tap to reveal), tap a word,
// and listen to all sentences in a row. The /api/texts endpoints and the
// sentence audio are mocked: the LLM and TTS run in a background worker on
// the server and are covered by the Go handler and worker tests.

const seg = (text, pinyin, kind = 'word', extra = {}) => ({ text, pinyin, kind, ...extra });

function readyText(overrides = {}) {
  return {
    id: 7, title: '在车站', title_translations: { en: 'At the station' }, topic: 'at the station',
    format: 'dialogue', length: 'short', focus: 'recent', tags: [], even: true, langs: ['en'],
    status: 'ready', sentence_count: 3, audio_count: 2, read_count: 0, last_read_at: null,
    created_at: '2026-12-01T10:00:00Z',
    sentences: [
      { pos: 0, speaker: '小明', zh: '我去车站。', translations: { en: 'I go to the station.' }, audio: 'ready', segments: [
        seg('我', 'wǒ', 'word', { word_id: 101, glosses: { en: ['I', 'me'] }, glosses_extra: { en: ['Bsp.: 我去。 -- I go.'] } }),
        seg('去', 'qù', 'word', { word_id: 102 }),
        seg('车站', 'chē zhàn', 'word', { word_id: 103 }), seg('。', '', 'punct')] },
      { pos: 1, speaker: '小红', zh: '你坐火车吗？', translations: { en: 'Do you take the train?' }, audio: 'pending', segments: [
        seg('你', 'nǐ', 'word', { word_id: 104 }), seg('坐', 'zuò', 'word', { word_id: 105 }),
        seg('火车', 'huǒ chē', 'unknown', { glosses: { en: ['train'] }, glosses_extra: { en: ['CL:列[lie4]'] }, traditional: '火車' }), seg('吗', 'ma', 'word', { word_id: 106 }), seg('？', '', 'punct')] },
      { pos: 2, speaker: '小明', zh: '小李去。', translations: { en: 'Xiao Li goes.' }, audio: 'ready', segments: [
        seg('小李', 'Xiǎo Lǐ', 'name'), seg('去', 'qù', 'word', { word_id: 102 }), seg('。', '', 'punct')] },
    ],
    ...overrides,
  };
}

function listItem(text) {
  const { sentences, ...rest } = text;
  return rest;
}

// mockTexts serves /api/texts from state and records the requests.
async function mockTexts(page, state) {
  state.requests = [];
  await page.route('**/api/texts**', async (route) => {
    const req = route.request();
    const url = new URL(req.url());
    const path = url.pathname;
    state.requests.push({ method: req.method(), path, body: req.postDataJSON?.() ?? null, query: url.search });
    if (path === '/api/texts' && req.method() === 'GET') {
      return route.fulfill({ json: {
        texts: state.texts.map(listItem), pinyin_mode: state.pinyinMode || 'tap', translation_mode: state.translationMode || 'tap',
        generating: state.texts.some(t => t.status === 'generating'), llm_available: state.llm !== false, daily_limit: 20,
      } });
    }
    if (path === '/api/texts' && req.method() === 'POST') {
      if (state.createError) return route.fulfill({ status: state.createError.status, json: { error: state.createError.error } });
      state.texts.unshift({ ...readyText({ id: 8, title: '', status: 'generating', sentence_count: 0, audio_count: 0, sentences: [] }), ...req.postDataJSON() });
      return route.fulfill({ status: 202, json: { id: 8, status: 'generating' } });
    }
    if (path === '/api/texts/subtitles') return route.fulfill({ status: 204, body: '' });
    const m = path.match(/^\/api\/texts\/(\d+)(\/.*)?$/);
    const text = m && state.texts.find(t => t.id === Number(m[1]));
    if (!text) return route.fulfill({ status: 404, json: { error: 'text not found' } });
    const sub = m[2] || '';
    if (sub === '' && req.method() === 'GET') return route.fulfill({ json: text });
    if (sub === '' && req.method() === 'DELETE') {
      state.texts = state.texts.filter(t => t !== text);
      return route.fulfill({ status: 204, body: '' });
    }
    if (sub === '/read') return route.fulfill({ status: 204, body: '' });
    if (sub === '/retry') {
      text.status = 'generating';
      return route.fulfill({ status: 202, json: { id: text.id, status: 'generating' } });
    }
    if (sub.endsWith('/audio')) return route.fulfill({ status: 200, contentType: 'audio/mpeg', body: Buffer.alloc(0) });
    return route.fulfill({ status: 404, json: { error: 'not found' } });
  });
}

// fakeAudio makes every audio element "play" for a short time and records
// the source and playback rate of each clip.
async function fakeAudio(page) {
  await page.addInitScript(() => {
    window.__played = [];
    HTMLMediaElement.prototype.play = function () {
      window.__played.push({ src: this.src, rate: this.playbackRate });
      setTimeout(() => this.dispatchEvent(new Event('ended')), 120);
      return Promise.resolve();
    };
    HTMLMediaElement.prototype.pause = function () {};
  });
}

// expectLastSentenceFree scrolls to the end and checks that the player does
// not cover the last sentence.
async function expectLastSentenceFree(page) {
  await page.evaluate(() => document.querySelectorAll('*').forEach(el => { if (el.scrollHeight > el.clientHeight) el.scrollTop = el.scrollHeight; }));
  await page.evaluate(() => window.scrollTo(0, document.documentElement.scrollHeight));
  const sentBox = await page.locator('.tx-sent').last().boundingBox();
  const playerBox = await page.locator('#tx-player').boundingBox();
  expect(sentBox.y + sentBox.height).toBeLessThanOrEqual(playerBox.y);
}

test.describe('Reading texts', () => {
  test.use({ storageState: 'e2e/.auth/user.json', viewport: { width: 1280, height: 900 } });

  test('generates a text and shows its state in the list', async ({ page }) => {
    const state = { texts: [] };
    await mockTexts(page, state);
    await page.goto('/texts');

    await expect(page.locator('#texts-empty')).toBeVisible();
    await expect(page.locator('#texts-empty')).toContainText('It uses only words you know.');
    await captureForPR(page, 'texts-empty');
    await page.locator('#texts-generate-btn').click();
    const sheet = page.locator('#tx-gen-sheet');
    await expect(sheet).toBeVisible();
    await page.locator('#tx-topic').fill('at the station');
    await page.locator('#tx-format-dialogue').click();
    await page.locator('#tx-length-medium').click();
    await page.locator('#tx-focus').selectOption('recent');
    await captureForPR(page, 'texts-generate-sheet');
    await page.locator('#tx-gen-submit').click();

    await expect(sheet).toBeHidden();
    const post = state.requests.find(r => r.method === 'POST' && r.path === '/api/texts');
    expect(post.body).toMatchObject({ topic: 'at the station', format: 'dialogue', length: 'medium', focus: 'recent', even: true });

    const item = page.locator('.tx-item[data-id="8"]');
    await expect(item.locator('.tx-status')).toHaveText(/Generating/);
    await expect(page.locator('#texts-generate-btn')).toBeDisabled();

    // The list polls: the worker made the text and two of three sentence clips.
    Object.assign(state.texts[0], { status: 'audio', title: '在车站', sentence_count: 3, audio_count: 2 });
    await expect(item.locator('.tx-status')).toHaveText(/Sound 2 \/ 3/, { timeout: 10_000 });
    await expect(item).toContainText('在车站');
    await captureForPR(page, 'texts-list');
  });

  test('a failed text shows the error and can be generated again or deleted', async ({ page }) => {
    const state = { texts: [readyText({ id: 9, status: 'failed', error: 'LLM down', title: '' })] };
    await mockTexts(page, state);
    await page.goto('/texts');

    const item = page.locator('.tx-item[data-id="9"]');
    await expect(item.locator('.tx-status')).toHaveText(/Failed/);
    await expect(item).toContainText('LLM down');
    await item.locator('.tx-retry').click();
    await expect(item.locator('.tx-status')).toHaveText(/Generating/);

    page.once('dialog', d => d.accept());
    await item.locator('.tx-delete').click();
    await expect(item).toHaveCount(0);
    expect(state.requests.some(r => r.method === 'DELETE' && r.path === '/api/texts/9')).toBe(true);
  });

  test('shows a hint instead of Generate without an LLM and the daily limit message', async ({ page }) => {
    const state = { texts: [], llm: false };
    await mockTexts(page, state);
    await page.goto('/texts');
    await expect(page.locator('#texts-no-llm')).toBeVisible();
    await expect(page.locator('#texts-generate-btn')).toBeHidden();

    state.llm = true;
    state.createError = { status: 429, error: 'daily limit of 20 texts reached, try again tomorrow' };
    await page.reload();
    await page.locator('#texts-generate-btn').click();
    await page.locator('#tx-gen-submit').click();
    await expect(page.locator('#tx-gen-error')).toHaveText(/daily limit of 20 texts/);
  });

  test('reader: subtitles on, off and tap to reveal, word popup, unknown words', async ({ page }) => {
    const state = { texts: [readyText()] };
    await mockTexts(page, state);
    await page.goto('/texts');
    await page.locator('.tx-item[data-id="7"] .tx-open').click();

    await expect(page.locator('#tx-reader')).toBeVisible();
    await expect(page.locator('#tx-title')).toHaveText('在车站');
    await expect(page.locator('#tx-title-tr')).toHaveText('At the station');
    expect(state.requests.some(r => r.method === 'POST' && r.path === '/api/texts/7/read')).toBe(true);

    const s0 = page.locator('.tx-sent[data-pos="0"]');
    await expect(s0.locator('.tx-speaker')).toHaveText('小明');
    // Tap mode: pinyin and translation are hidden until the sentence is tapped.
    await expect(s0.locator('rt').first()).toBeHidden();
    await expect(s0.locator('.tx-trans')).toBeHidden();
    await s0.locator('.tx-speaker').click();
    await expect(s0.locator('rt').first()).toBeVisible();
    await expect(s0.locator('.tx-trans')).toHaveText('I go to the station.');
    await expect(page.locator('.tx-sent[data-pos="2"] .tx-trans')).toBeHidden();

    // Pinyin on for all sentences, translation off.
    await page.locator('#tx-pinyin-on').click();
    await page.locator('#tx-trans-off').click();
    await expect(page.locator('.tx-sent[data-pos="2"] rt').first()).toBeVisible();
    await expect(s0.locator('.tx-trans')).toBeHidden();
    const puts = state.requests.filter(r => r.path === '/api/texts/subtitles');
    expect(puts.at(-1).body).toEqual({ pinyin_mode: 'on', translation_mode: 'off' });

    // The unknown word is marked and its popup shows the dictionary gloss.
    const unknown = page.locator('.tx-sent[data-pos="1"] .tx-word.is-unknown');
    await expect(unknown).toContainText('火车');
    await unknown.click();
    await expect(page.locator('#tx-popup')).toBeVisible();
    await expect(page.locator('#tx-popup')).toContainText('huǒ chē');
    await expect(page.locator('#tx-popup')).toContainText('train');
    await expect(page.locator('#tx-popup')).toContainText('not in your vocabulary');

    // The measure word of the unknown word is folded away like in training.
    await expect(page.locator('#tx-popup .tr-more-body')).toBeHidden();
    await expect(page.locator('#tx-popup .tr-more-toggle')).toContainText('Measure word');

    // A known word shows the learner's translations; the example sentence is
    // in the folded "More info" box.
    await s0.locator('.tx-word').first().click();
    await expect(page.locator('#tx-popup .tx-popup-gloss')).toHaveText('I, me');
    await expect(page.locator('#tx-popup .tx-popup-gloss')).not.toContainText('I go.');
    await expect(page.locator('#tx-popup .tr-more-body')).toBeHidden();
    await page.locator('#tx-popup .tr-more-toggle').click();
    await expect(page.locator('#tx-popup .tr-more-body')).toContainText('我去。');
    await expect(page.locator('#tx-popup .tr-more-body')).toContainText('I go.');
    await captureForPR(page, 'texts-reader-popup');

    // A name shows its pinyin.
    await page.keyboard.press('Escape');
    await page.locator('.tx-sent[data-pos="2"] .tx-word', { hasText: '小李' }).click();
    await expect(page.locator('#tx-popup .tx-popup-pinyin')).toHaveText('Xiǎo Lǐ');
    await expect(page.locator('#tx-popup')).toContainText('A name');

    await page.keyboard.press('Escape');
    await expect(page.locator('#tx-popup')).toBeHidden();
    await page.locator('#tx-back').click();
    await expect(page.locator('#texts-list')).toBeVisible();
  });

  test('Add word in the popup of an unknown word opens Vocabulary with the word translated', async ({ page, context }) => {
    const state = { texts: [readyText()] };
    await mockTexts(page, state);
    await context.route('**/api/translate', r => r.fulfill({ json: {
      zh_text: '火车', source_text: 'train', translations: ['train'], pinyin: 'huǒ chē',
    } }));
    await page.goto('/texts?id=7');
    await page.locator('.tx-sent[data-pos="1"] .tx-word.is-unknown').click();
    const add = page.locator('#tx-popup-add');
    await expect(add).toBeVisible();
    await captureForPR(page, 'texts-reader-add-word');

    const [vocab] = await Promise.all([context.waitForEvent('page'), add.click()]);
    await vocab.waitForLoadState();
    await expect(vocab).toHaveURL(/\/vocab\?add=/);
    await expect(vocab.locator('#vocab-sheet')).toBeVisible();
    await expect(vocab.locator('#form-zh')).toHaveValue('火车');
    await expect(vocab.locator('#form-pinyin')).toHaveValue('huǒ chē');
    await expect(vocab.locator('.en-input').first()).toHaveValue('train');
    // The traditional form comes along from the reader.
    await expect(vocab.locator('#form-traditional')).toHaveValue('火車');

    // Known words and names have no Add word button.
    await page.keyboard.press('Escape');
    await page.locator('.tx-sent[data-pos="0"] .tx-word').first().click();
    await expect(page.locator('#tx-popup')).toBeVisible();
    await expect(add).toBeHidden();
  });

  test('the popup with many translations scrolls without closing', async ({ page }) => {
    const examples = Array.from({ length: 12 }, (_, i) => `Bsp.: 我去${i}。 -- I go ${i}.`);
    const text = readyText();
    text.sentences[0].segments[0].glosses_extra = { en: examples };
    const state = { texts: [text] };
    await mockTexts(page, state);
    await page.goto('/texts?id=7');
    await page.locator('.tx-sent[data-pos="0"] .tx-word').first().click();
    await page.locator('#tx-popup .tr-more-toggle').click();
    const popup = page.locator('#tx-popup');
    const box = await popup.boundingBox();

    // Mouse wheel over the popup scrolls the popup, not the page.
    await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2);
    await page.mouse.wheel(0, 2000);
    await expect(popup).toBeVisible();
    await expect.poll(() => popup.evaluate(el => el.scrollTop)).toBeGreaterThan(0);
    // At the end of the popup, more wheel does not close it either.
    await page.mouse.wheel(0, 2000);
    await page.waitForTimeout(200);
    await expect(popup).toBeVisible();

    // Scrolling the page still closes it.
    await page.mouse.move(5, 5);
    await page.evaluate(() => document.querySelectorAll('*').forEach(el => { el.dispatchEvent(new Event('scroll')); }));
    await expect(popup).toBeHidden();
  });

  test('player: plays all sentences with audio in a row, slow speed, one sentence', async ({ page }) => {
    await fakeAudio(page);
    const state = { texts: [readyText()], pinyinMode: 'on', translationMode: 'on' };
    await mockTexts(page, state);
    await page.goto('/texts?id=7');

    await expect(page.locator('#tx-audio-progress')).toHaveText(/Sound 2 \/ 3/);
    await page.locator('#tx-play').click();
    await expect(page.locator('.tx-sent[data-pos="0"]')).toHaveClass(/is-current/);
    // Sentence 1 has no audio yet: the player skips it.
    await expect(page.locator('.tx-sent[data-pos="2"]')).toHaveClass(/is-current/, { timeout: 5_000 });
    await expect(page.locator('.tx-sent.is-current')).toHaveCount(0, { timeout: 5_000 });
    let played = await page.evaluate(() => window.__played.map(p => p.src.replace(location.origin, '')));
    expect(played).toEqual(['/api/texts/7/sentences/0/audio', '/api/texts/7/sentences/2/audio']);
    await captureForPR(page, 'texts-reader-player');

    await page.locator('#tx-speed-slow').click();
    await page.locator('.tx-sent[data-pos="2"] .tx-sent-play').click();
    await expect(page.locator('.tx-sent[data-pos="2"]')).toHaveClass(/is-current/);
    await expect(page.locator('.tx-sent.is-current')).toHaveCount(0, { timeout: 5_000 });
    played = await page.evaluate(() => window.__played);
    expect(played).toHaveLength(3);
    expect(played[2].rate).toBeCloseTo(0.7);
    await expect(page.locator('.tx-sent[data-pos="1"] .tx-sent-play')).toBeDisabled();
  });

  test.describe('short window', () => {
    test.use({ viewport: { width: 1280, height: 500 } });

    test('the player does not cover the last sentence', async ({ page }) => {
      const state = { texts: [readyText()] };
      await mockTexts(page, state);
      await page.goto('/texts?id=7');
      await expect(page.locator('.tx-sent')).toHaveCount(3);
      await expectLastSentenceFree(page);
    });
  });

  test.describe('phone', () => {
    test.use({ viewport: { width: 390, height: 844 } });

    test('Reading is in the More sheet and the reader fits the screen', async ({ page }) => {
      const state = { texts: [readyText()] };
      await mockTexts(page, state);
      await page.goto('/train');
      await page.locator('#tab-more').click();
      await page.locator('#more-sheet a[href="/texts"]').click();
      await expect(page).toHaveURL(/\/texts/);
      await page.locator('.tx-item[data-id="7"] .tx-open').click();
      await expect(page.locator('#tx-player')).toBeVisible();
      const overflow = await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth);
      expect(overflow).toBeLessThanOrEqual(0);
      await expectLastSentenceFree(page);
      await captureForPR(page, 'texts-phone-reader');
    });
  });

  // Issue #673: while the player reads the text, the current sentence must
  // scroll above the floating player and the tab bar, not behind them.
  test.describe('small phone', () => {
    test.use({ viewport: { width: 360, height: 641 } });

    test('the sentence that plays is not behind the player', async ({ page }) => {
      await page.addInitScript(() => {
        HTMLMediaElement.prototype.play = function () { return Promise.resolve(); };
        HTMLMediaElement.prototype.pause = function () {};
      });
      const base = readyText().sentences[0];
      const sentences = Array.from({ length: 12 }, (_, i) => ({ ...base, pos: i, audio: 'ready' }));
      const state = { texts: [readyText({ sentences, sentence_count: 12, audio_count: 12 })], pinyinMode: 'on', translationMode: 'on' };
      await mockTexts(page, state);
      await page.goto('/texts?id=7');
      await expect(page.locator('.tx-sent')).toHaveCount(12);

      await page.locator('#tx-play').click();
      const playerTop = (await page.locator('#tx-player').boundingBox()).y;
      for (let pos = 0; pos < 12; pos++) {
        const current = page.locator(`.tx-sent[data-pos="${pos}"]`);
        await expect(current).toHaveClass(/is-current/);
        await expect.poll(async () => {
          const box = await current.boundingBox();
          return box.y + box.height <= playerTop && box.y >= 0;
        }, { message: `sentence ${pos} is above the player` }).toBe(true);
        if (pos === 6) await captureForPR(page, 'texts-phone-current-above-player');
        if (pos < 11) await page.locator('#tx-next').click();
      }
    });
  });
});
