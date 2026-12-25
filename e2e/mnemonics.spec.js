// @ts-check
import { test, expect } from '@playwright/test';
import { seedBlankMnemonicLibrary, setWordDue } from './helpers/db.js';

test.use({ storageState: 'e2e/.auth/user.json' });

test.describe('Mnemonics (Hanzi Movie Method) page', () => {
  test('renders the actor/location/room library structure', async ({ page }) => {
    await page.goto('/mnemonics');
    // The library section containers are rendered (they may be empty until the
    // user configures their library, so assert presence rather than visibility).
    await expect(page.locator('#actors-container')).toBeAttached({ timeout: 10_000 });
    await expect(page.locator('#locations-container')).toBeAttached();
    await expect(page.locator('#tonerooms-container')).toBeAttached();
    await expect(page).toHaveURL(/\/mnemonics/);
  });
});

test.describe('Mnemonics – add prop after a language change', () => {
  test('one click on Add saves the prop once, also after language changes', async ({ page }) => {
    // The e2e DB has no HMM library, so the library reads are mocked and the
    // prop PUTs are counted instead of saved.
    for (const name of ['actors', 'locations', 'tone-rooms']) {
      await page.route(`**/api/hmm/${name}`, r => r.fulfill({ json: [] }));
    }
    const puts = [];
    await page.route('**/api/hmm/props', r => {
      if (r.request().method() === 'PUT') {
        puts.push(r.request().postDataJSON());
        return r.fulfill({ json: {} });
      }
      return r.fulfill({ json: [] });
    });

    await page.goto('/mnemonics');
    await expect(page.locator('#add-prop-btn')).toBeAttached({ timeout: 10_000 });
    await page.locator('#mn-tab-props').click();

    // app.js sends this event when the UI language changes.
    for (let i = 0; i < 2; i++) {
      await page.evaluate(() => document.dispatchEvent(new Event('langchange')));
    }
    // Let the re-renders finish before the click.
    await page.waitForLoadState('networkidle');

    await page.locator('#new-prop-radical').fill('木');
    await page.locator('#new-prop-name').fill('wooden spoon');
    await page.locator('#add-prop-btn').click();

    await expect.poll(() => puts.length).toBeGreaterThan(0);
    await page.waitForLoadState('networkidle');
    expect(puts).toEqual([{ radical: '木', prop_name: 'wooden spoon' }]);
  });
});

// Issue #715: names typed in the scene builder were saved in the library, but
// the training never asked for them.
test.describe('Mnemonics – names from the scene builder', () => {
  // A separate user: a due mnemonic card of the shared user would disturb
  // other specs.
  test.use({ storageState: { cookies: [], origins: [] } });

  test('a scene for a new word makes its actor an entry to train', async ({ page }) => {
    const email = `e2e-scene-${Date.now()}-${Math.floor(Math.random() * 1e6)}@test.local`;
    const regRes = await page.request.post('/api/register', { data: { email, password: 'E2eSceneNames123!' } });
    expect(regRes.ok()).toBeTruthy();
    seedBlankMnemonicLibrary(email, { initial: 'm', category: 'male', final: 'a', tone: 1 });
    const wordRes = await page.request.post('/api/words', {
      data: { zh_text: '妈', pinyin: 'mā', translations: { en: ['mom'] }, tags: [], start_training: true },
    });
    expect(wordRes.ok()).toBeTruthy();
    // The word is not due, so the Train page can only ask for a mnemonic.
    setWordDue(email, '妈', '+2 days');

    await page.goto('/vocab');
    await page.locator('#words-tbody .vb-row', { hasText: '妈' }).click();
    await page.locator('#hmm-builder-toggle').click();
    await page.locator('#hmm-actor').fill('Michael Jordan');
    await page.locator('#hmm-scene-text').fill('Michael Jordan calls his mom.');
    await page.locator('#hmm-save-btn').click();
    await expect(page.locator('#hmm-save-status')).toBeVisible({ timeout: 8_000 });

    await page.goto('/mnemonics');
    await expect(page.locator('#actors-container input')).toHaveValue('Michael Jordan', { timeout: 10_000 });

    await page.goto('/stats');
    await page.locator('#tab-mnemonics').click();
    await expect(page.locator('#hmm-tiles .sx-tile')).toHaveCount(1, { timeout: 10_000 });
    await expect(page.locator('#hmm-tiles .sx-tile')).toContainText('Actors');
    await expect(page.locator('#hmm-tiles .sx-tile')).toContainText('1 due today');

    await page.goto('/train');
    await expect(page.locator('#hmm-type-badge')).toBeVisible({ timeout: 12_000 });
    await expect(page.locator('#prompt-word')).toHaveText('m');
    await page.locator('#answer-input').fill('Michael Jordan');
    await page.locator('#answer-form button[type="submit"]').click();
    await expect(page.locator('#result-icon')).toHaveText('Correct', { timeout: 8_000 });
  });
});
