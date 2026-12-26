// @ts-check
import { test, expect } from '@playwright/test';
import { seedBlankMnemonicLibrary, seedDueComponent, seedHanzi, setWordDue } from './helpers/db.js';
import { captureForPR } from './helpers/screenshot.js';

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

// Issue #715: words and components use the same scene builder.
test.describe('Mnemonics – scene builder of a word and of a component', () => {
  test.use({ storageState: { cookies: [], origins: [] } });

  test('radical hints in the primary language, generate and save', async ({ page }) => {
    const email = `e2e-builder-${Date.now()}-${Math.floor(Math.random() * 1e6)}@test.local`;
    const regRes = await page.request.post('/api/register', { data: { email, password: 'E2eSceneBuilder123!' } });
    expect(regRes.ok()).toBeTruthy();
    const settings = await (await page.request.get('/api/settings')).json();
    const patchRes = await page.request.patch('/api/settings', {
      data: { ...settings, primary_lang: 'de', secondary_lang: 'en' },
    });
    expect(patchRes.ok()).toBeTruthy();
    // 雨 has no German gloss, so its hint is in English.
    seedHanzi('雨', { en: 'rain' });
    seedHanzi('林', { en: 'forest', de: 'Wald' });
    seedHanzi('霖', { en: 'long rain', de: 'Dauerregen', pinyin: 'lín', decomposition: '⿱雨林' });
    const wordRes = await page.request.post('/api/words', {
      data: { zh_text: '霖', pinyin: 'lín', translations: { de: ['Dauerregen'] }, tags: [], start_training: true },
    });
    expect(wordRes.ok()).toBeTruthy();
    seedDueComponent(email, '霖', 'long rain');

    // The LLM is not configured in the E2E server.
    await page.route('**/api/config', r => r.fulfill({ json: { llm_configured: true, llm_available: true } }));
    const generated = [];
    await page.route('**/hmm/generate-scene', r => {
      generated.push({ path: decodeURIComponent(new URL(r.request().url()).pathname), body: r.request().postDataJSON() });
      return r.fulfill({ json: { text: `Szene ${generated.length}` } });
    });

    const openWord = async () => {
      await page.goto('/vocab');
      await page.locator('#words-tbody .vb-row', { hasText: '霖' }).click();
      await page.locator('#hmm-builder-toggle').click();
    };
    const openComponent = async () => {
      await page.goto('/vocab');
      await page.locator('#view-components-btn').click();
      await page.locator('#components-tbody .vb-row', { hasText: '霖' }).click();
    };
    const propInput = rad => page.locator(`.hmm-prop-row[data-radical="${rad}"] .hmm-prop-input`);

    for (const [name, open] of [['word', openWord], ['component', openComponent]]) {
      await open();
      await expect(propInput('林')).toHaveAttribute('placeholder', 'Wald', { timeout: 10_000 });
      await expect(propInput('雨')).toHaveAttribute('placeholder', 'rain');
      await page.locator('#hmm-scene-text').scrollIntoViewIfNeeded();
      await captureForPR(page, `scene-builder-${name}-de`);

      await page.locator('#hmm-actor').fill(`Actor of the ${name}`);
      await page.locator('#hmm-llm-generate-btn').click();
      await expect(page.locator('#hmm-scene-text')).toHaveValue(/^Szene/);
      await page.locator('#hmm-scene-text').fill(`Scene of the ${name}`);
      await page.locator('#hmm-save-btn').click();
      await expect(page.locator('#hmm-save-status')).toBeVisible({ timeout: 8_000 });
    }

    expect(generated.map(g => g.path)).toEqual([
      expect.stringMatching(/^\/api\/words\/\d+\/hmm\/generate-scene$/),
      '/api/components/霖/hmm/generate-scene',
    ]);
    expect(generated.map(g => g.body.actor)).toEqual(['Actor of the word', 'Actor of the component']);

    // Each of the two has its own scene.
    await openWord();
    await expect(page.locator('#hmm-scene-text')).toHaveValue('Scene of the word', { timeout: 10_000 });
    await openComponent();
    await expect(page.locator('#hmm-scene-text')).toHaveValue('Scene of the component', { timeout: 10_000 });
  });
});

// A changed decomposition belongs to the user who typed it.
test.describe('Mnemonics – decomposition in the scene builder', () => {
  test.use({ storageState: { cookies: [], origins: [] } });

  test('a changed decomposition stays after a reload, another user does not see it', async ({ page, browser }) => {
    // Rare characters, so that no word of another spec gets them as components.
    seedHanzi('隹', { en: 'short-tailed bird' });
    seedHanzi('髟', { en: 'long hair' });
    seedHanzi('隼', { en: 'falcon', pinyin: 'sǔn', decomposition: '⿱隹十' });

    const otherContext = await browser.newContext();
    const other = await otherContext.newPage();
    for (const p of [page, other]) {
      const email = `e2e-decomp-${Date.now()}-${Math.floor(Math.random() * 1e6)}@test.local`;
      const regRes = await p.request.post('/api/register', { data: { email, password: 'E2eDecomposition123!' } });
      expect(regRes.ok()).toBeTruthy();
      const wordRes = await p.request.post('/api/words', {
        data: { zh_text: '隼', pinyin: 'sǔn', translations: { en: ['falcon'] }, tags: [], start_training: true },
      });
      expect(wordRes.ok()).toBeTruthy();
    }
    const openBuilder = async p => {
      await p.goto('/vocab');
      await p.locator('#words-tbody .vb-row', { hasText: '隼' }).click();
      await p.locator('#hmm-builder-toggle').click();
    };
    const radicals = p => p.locator('.hmm-prop-row').evaluateAll(rows => rows.map(r => r.dataset.radical));

    await openBuilder(page);
    await expect(page.locator('#hmm-decomp')).toHaveValue('⿱隹十', { timeout: 10_000 });
    await page.locator('#hmm-decomp').fill('⿱隹髟');
    await page.locator('#hmm-save-btn').click();
    await expect(page.locator('#hmm-save-status')).toBeVisible({ timeout: 8_000 });

    await openBuilder(page);
    await expect(page.locator('#hmm-decomp')).toHaveValue('⿱隹髟', { timeout: 10_000 });
    expect(await radicals(page)).toEqual(['隹', '髟']);

    await openBuilder(other);
    await expect(other.locator('#hmm-decomp')).toHaveValue('⿱隹十', { timeout: 10_000 });
    expect(await radicals(other)).toEqual(['隹']);
    await otherContext.close();
  });
});

test.describe('Mnemonics – scene generation button', () => {
  // An own user: the quiz specs check the cards of the shared user.
  test.use({ storageState: { cookies: [], origins: [] } });
  const button = '#hmm-llm-generate-btn';
  for (const { name, config, state } of [
    { name: 'own key, no LLM on the server', config: { llm_configured: false, llm_available: true }, state: 'enabled' },
    { name: 'no plus account and no own key', config: { llm_configured: true, llm_available: false }, state: 'disabled' },
    { name: 'no LLM', config: { llm_configured: false, llm_available: false }, state: 'hidden' },
  ]) {
    test(`${name}: ${state}`, async ({ page }) => {
      const email = `e2e-generate-${Date.now()}-${Math.floor(Math.random() * 1e6)}@test.local`;
      const regRes = await page.request.post('/api/register', { data: { email, password: 'E2eGenerate123!' } });
      expect(regRes.ok()).toBeTruthy();
      const wordRes = await page.request.post('/api/words', {
        data: { zh_text: '雷', pinyin: 'léi', translations: { en: ['thunder'] }, tags: [], start_training: true },
      });
      expect(wordRes.ok()).toBeTruthy();
      await page.route('**/api/config', r => r.fulfill({ json: config }));

      await page.goto('/vocab');
      await page.locator('#words-tbody .vb-row', { hasText: '雷' }).click();
      const configRead = page.waitForResponse('**/api/config');
      await page.locator('#hmm-builder-toggle').click();
      await expect(page.locator('#hmm-llm-prompt-btn')).toBeVisible({ timeout: 10_000 });
      await configRead;
      await expect(page.locator(button)).toBeVisible({ visible: state !== 'hidden' });
      if (state === 'enabled') await expect(page.locator(button)).toBeEnabled();
      if (state === 'disabled') await expect(page.locator(button)).toBeDisabled();
    });
  }
});
