// @ts-check
import { test, expect } from '@playwright/test';
import { createHash } from 'node:crypto';
import { mkdirSync, rmSync, utimesSync, writeFileSync } from 'node:fs';
import { dirname, join } from 'node:path';

// Issue #736: the audio of a word belongs to its text. After the learner
// changes the text, the browser must not play the audio of the old text from
// its cache, also when the file of the new text is the older one.
//
// The test puts the MP3 files into the AUDIO_DIR of the server, so the server
// does not call the speech service.

const PASSWORD = 'E2eWordAudio123!';
const OLD_TEXT = '旧的发音文字';
const NEW_TEXT = '新的发音文字';

const audioFile = (zh) =>
  join(dirname(process.env.E2E_DB_PATH), 'audio', `t_${createHash('sha256').update(zh).digest('hex')}.mp3`);

function seedAudio(zh, ageDays) {
  const path = audioFile(zh);
  mkdirSync(dirname(path), { recursive: true });
  writeFileSync(path, `audio of ${zh}`);
  const time = new Date(Date.now() - ageDays * 24 * 3600 * 1000);
  utimesSync(path, time, time);
}

test.describe('Audio of a word (issue #736)', () => {
  test.beforeEach(() => {
    seedAudio(OLD_TEXT, 1);
    seedAudio(NEW_TEXT, 30);
  });
  test.afterEach(() => {
    rmSync(audioFile(OLD_TEXT), { force: true });
    rmSync(audioFile(NEW_TEXT), { force: true });
  });

  test('a word with a changed text plays the audio of the new text', async ({ page }) => {
    // No page.route after the registration: it turns off the browser cache.
    await page.route('https://api.pwnedpasswords.com/**', route => route.fulfill({ status: 200, body: '' }));
    await page.goto('/#register');
    await page.locator('#reg-email').fill(`e2e-audio-${Date.now()}@test.local`);
    await page.locator('#reg-password').fill(PASSWORD);
    await page.locator('#reg-confirm').fill(PASSWORD);
    await page.locator('#register-btn').click();
    await expect(page).toHaveURL('/train', { timeout: 10_000 });
    await page.unrouteAll();

    const created = await page.request.post('/api/words', {
      data: { zh_text: OLD_TEXT, pinyin: 'x', translations: { en: ['old text'] }, tags: [], start_training: true },
    });
    expect(created.ok()).toBe(true);
    const { id } = await created.json();
    // The same request as the play button, with the cache of the browser.
    const audioOf = () => page.evaluate(async (wordId) => (await fetch(`/api/audio/${wordId}`)).text(), id);

    await page.goto('/vocab');
    const rows = page.locator('#words-tbody .vb-row');
    await expect(rows).toHaveCount(1, { timeout: 10_000 });
    expect(await audioOf()).toBe(`audio of ${OLD_TEXT}`);

    await rows.first().click();
    await page.locator('#form-zh').fill(NEW_TEXT);
    await page.locator('#word-form button[type="submit"]').click();
    await expect(rows.first()).toContainText(NEW_TEXT, { timeout: 10_000 });
    expect(await audioOf()).toBe(`audio of ${NEW_TEXT}`);
  });
});
