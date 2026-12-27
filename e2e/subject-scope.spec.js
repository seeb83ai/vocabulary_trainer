// @ts-check
import { test, expect } from '@playwright/test';
import { seedDueComponent } from './helpers/db.js';
import { syncNewWordMode } from './helpers/mode.js';

// Issue #733: a late response must not change another word, component or card.
// Every test registers its own user. LATE is the delay of the old request.

const LATE = 1_500;
const SETTLE = LATE + 700;
const sleep = ms => new Promise(r => setTimeout(r, ms));

test.use({ storageState: { cookies: [], origins: [] }, viewport: { width: 1280, height: 900 } });

async function registerUser(page) {
  const email = `e2e-scope-${Date.now()}-${Math.floor(Math.random() * 1e6)}@test.local`;
  const res = await page.request.post('/api/register', { data: { email, password: 'E2eSubjectScope123!' } });
  expect(res.ok()).toBe(true);
  return email;
}

async function seed(page, zh, pinyin, en, startTraining = true) {
  const res = await page.request.post('/api/words', {
    data: { zh_text: zh, pinyin, translations: { en }, tags: [], start_training: startTraining },
  });
  expect(res.ok()).toBe(true);
  return (await res.json()).id;
}

const wordRow = (page, zh) => page.locator('#words-tbody .vb-row', { hasText: zh });
const compRow = (page, char) => page.locator('#components-tbody .vb-row', { hasText: char });
const values = loc => loc.evaluateAll(els => els.map(el => el.value));

async function openWord(page, zh) {
  await wordRow(page, zh).click();
  await expect(page.locator('#form-zh')).toHaveValue(zh);
}

async function closeSheet(page) {
  await page.locator('#vocab-sheet-close').click();
  await expect(page.locator('#vocab-sheet')).toBeHidden();
}

// Collects the decoded path and body of each request with this method.
function recordRequests(page, method) {
  const seen = [];
  page.on('request', req => {
    if (req.method() === method) seen.push({ path: decodeURIComponent(new URL(req.url()).pathname), body: req.postDataJSON() });
  });
  return seen;
}

test.describe('Late responses – word sheet', () => {
  test('Translate does not write into the next word', async ({ page }) => {
    await registerUser(page);
    const id = await seed(page, '再见', 'zài jiàn', ['bye']);
    await page.route('**/api/translate', async route => {
      await sleep(LATE);
      const text = route.request().postDataJSON().target_lang === 'de' ? 'Apfel' : 'apple';
      await route.fulfill({ json: { zh_text: '苹果', pinyin: 'píng guǒ', source_text: text, translations: [text] } });
    });
    await page.goto('/vocab');
    await expect(wordRow(page, '再见')).toBeVisible({ timeout: 10_000 });

    await page.locator('#open-add-btn').click();
    await page.locator('#form-zh').fill('苹果');
    await page.locator('#translate-btn').click();
    await expect(page.locator('#translate-btn')).toBeDisabled();
    await closeSheet(page);
    await openWord(page, '再见');
    // The cancelled call frees the button and is not an error.
    await expect(page.locator('#translate-btn')).toBeEnabled({ timeout: 500 });
    await expect(page.locator('#translate-btn')).toHaveText('Auto-translate');
    await page.waitForTimeout(SETTLE);
    expect(await values(page.locator('.en-input'))).toEqual(['bye']);
    await expect(page.locator('#form-pinyin')).toHaveValue('zài jiàn');
    await expect(page.locator('[data-testid="toast"]')).toHaveCount(0);

    await page.locator('#word-form button[type="submit"]').click();
    await expect(page.locator('#vocab-sheet')).toBeHidden({ timeout: 8_000 });
    const word = await (await page.request.get(`/api/words/${id}`)).json();
    expect(word.translations).toEqual({ en: ['bye'] });
  });

  test('details of the last word do not show in the next word', async ({ page }) => {
    await registerUser(page);
    const oldId = await seed(page, '苹果', 'píng guǒ', ['apple']);
    await seed(page, '再见', '', ['bye']);
    const late = json => async route => {
      await sleep(LATE);
      await route.fulfill({ json });
    };
    await page.route('**/api/hanzi/decompose**', route => {
      const chars = new URL(route.request().url()).searchParams.get('chars');
      if (chars !== '苹果') return route.fulfill({ json: [] });
      return late([{ character: '苹', components: [{ character: '艹', definitions: { en: 'grass' } }] }])(route);
    });
    await page.route(`**/api/words/${oldId}/hmm/context`, late({ scene: { scene_text: 'old scene' }, radicals: ['艹'] }));
    await page.route(`**/api/words/${oldId}/library-diff`, late({ remove: { en: ['old gloss'] } }));
    await page.goto('/vocab');

    await openWord(page, '苹果');
    await closeSheet(page);
    await openWord(page, '再见');
    await page.locator('#hmm-builder-toggle').click();
    await expect(page.locator('#hmm-scene-text')).toBeVisible();
    await page.waitForTimeout(SETTLE);
    await expect(page.locator('#hmm-scene-text')).toHaveValue('');
    await expect(page.locator('#components-edit-toggle')).toBeHidden();
    await expect(page.locator('.comp-def-input')).toHaveCount(0);
    await expect(page.locator('#form-library-reset-btn')).toBeHidden();
  });

  test('a lookup for the typed text does not write into the next word', async ({ page }) => {
    await registerUser(page);
    // The word must have no pinyin: a lookup writes only into an empty field.
    // An edit removes it, also when the app fills the pinyin of a new word.
    const id = await seed(page, '再见', '', ['bye']);
    const edit = await page.request.put(`/api/words/${id}`, {
      data: { zh_text: '再见', pinyin: '', translations: { en: ['bye'] }, tags: [] },
    });
    expect(edit.ok()).toBe(true);
    let lookups = 0;
    await page.route('**/api/pinyin', async route => {
      lookups++;
      await sleep(LATE);
      await route.fulfill({ json: { pinyin: 'píng guǒ' } });
    });
    await page.route('**/api/chinese-forms', async route => {
      await sleep(LATE);
      await route.fulfill({ json: { simplified: '', traditional: '蘋果' } });
    });
    await page.goto('/vocab');
    await expect(wordRow(page, '再见')).toBeVisible({ timeout: 10_000 });

    const typeAndOpen = async wait => {
      await page.locator('#open-add-btn').click();
      await page.locator('#form-zh').fill('苹果');
      await page.waitForTimeout(wait);
      await page.keyboard.press('Escape');
      await openWord(page, '再见');
      // The focus stays in the field, so only the old lookups can write.
      await page.waitForTimeout(SETTLE);
      await expect(page.locator('#form-pinyin')).toHaveValue('');
      await expect(page.locator('#form-traditional')).toHaveValue('');
      await page.keyboard.press('Escape');
    };
    // The request already runs, then only its timer.
    await typeAndOpen(700);
    expect(lookups).toBe(1);
    await typeAndOpen(0);
  });

  test('the answer of a save does not close the next word', async ({ page }) => {
    await registerUser(page);
    const id = await seed(page, '苹果', 'píng guǒ', ['apple']);
    await seed(page, '再见', 'zài jiàn', ['bye']);
    await page.route(`**/api/words/${id}`, async route => {
      if (route.request().method() === 'PUT') await sleep(LATE);
      await route.continue();
    });
    await page.goto('/vocab');

    await openWord(page, '苹果');
    await page.locator('.en-input').first().fill('red apple');
    await page.locator('#word-form button[type="submit"]').click();
    await closeSheet(page);
    await openWord(page, '再见');
    await page.locator('.en-input').first().fill('goodbye');
    // The save is not cancelled, and the list shows it.
    await expect(wordRow(page, '苹果')).toContainText('red apple', { timeout: 8_000 });
    await expect(page.locator('#vocab-sheet')).toBeVisible();
    await expect(page.locator('#form-zh')).toHaveValue('再见');
    expect(await values(page.locator('.en-input'))).toEqual(['goodbye']);
  });

  test('Mark as known does not change the form of the next word', async ({ page }) => {
    await registerUser(page);
    const id = await seed(page, '苹果', 'píng guǒ', ['apple']);
    await seed(page, '再见', 'zài jiàn', ['bye']);
    await page.route(`**/api/words/${id}/known`, async route => {
      await sleep(LATE);
      await route.continue();
    });
    await page.goto('/vocab');

    await openWord(page, '苹果');
    await page.locator('#form-known-btn').click();
    await closeSheet(page);
    await openWord(page, '再见');
    await page.locator('.en-input').first().fill('goodbye');
    await expect(wordRow(page, '苹果').locator('.vb-badge-known')).toBeVisible({ timeout: 8_000 });
    await expect(page.locator('#form-zh')).toHaveValue('再见');
    await page.waitForTimeout(500);
    expect(await values(page.locator('.en-input'))).toEqual(['goodbye']);
  });

  test('a new word that was not saved is still in the form after a component', async ({ page }) => {
    const email = await registerUser(page);
    seedDueComponent(email, '木', 'tree');
    await page.goto('/vocab');
    await page.locator('#open-add-btn').click();
    await page.locator('#form-zh').fill('苹果');
    await closeSheet(page);
    await page.locator('#view-components-btn').click();
    await compRow(page, '木').click();
    await expect(page.locator('.comp-trans-input').first()).toHaveValue('tree');
    await page.locator('#tab-add').click();
    await expect(page.locator('#form-zh')).toHaveValue('苹果');
  });

  test('Escape in a component definition saves it', async ({ page }) => {
    await registerUser(page);
    await seed(page, '苹果', 'píng guǒ', ['apple']);
    await page.route('**/api/hanzi/decompose**', route => route.fulfill({
      json: [{ character: '苹', components: [{ character: '平', definitions: { en: 'flat' } }] }],
    }));
    await page.route('**/api/components/*/translation', route => route.fulfill({ status: 204, body: '' }));
    const puts = recordRequests(page, 'PUT');
    await page.goto('/vocab');
    await openWord(page, '苹果');
    await page.locator('#components-edit-toggle').click();
    await page.locator('.comp-def-input[data-lang="en"]').fill('level');
    await page.keyboard.press('Escape');
    await expect(page.locator('#vocab-sheet')).toBeHidden();
    await expect.poll(() => puts).toEqual([{ path: '/api/components/平/translation', body: { lang: 'en', definition: 'level' } }]);
  });
});

test.describe('Late responses – component sheet', () => {
  test('a component does not get the meaning of the last component', async ({ page }) => {
    const email = await registerUser(page);
    seedDueComponent(email, '木', 'tree');
    seedDueComponent(email, '水', 'water');
    await page.route(`**/api/components/${encodeURIComponent('木')}/translations`, async route => {
      await sleep(LATE);
      await route.continue();
    });
    const puts = recordRequests(page, 'PUT');
    await page.goto('/vocab');
    await page.locator('#view-components-btn').click();

    await compRow(page, '木').click();
    await closeSheet(page);
    await compRow(page, '水').click();
    await expect(page.locator('.comp-trans-input').first()).toHaveValue('water');
    await page.waitForTimeout(SETTLE);
    await expect(page.locator('.comp-trans-input').first()).toHaveValue('water');
    await page.locator('#comp-edit-save-btn').click();
    await expect.poll(() => puts.map(p => p.path)).toContain('/api/components/水/translation');
    expect(puts.find(p => p.body.lang === 'en').body.definition).toBe('water');
  });

  test('a save goes on with its own component after another one opens', async ({ page }) => {
    const email = await registerUser(page);
    const settings = await (await page.request.get('/api/settings')).json();
    await page.request.patch('/api/settings', { data: { ...settings, primary_lang: 'en', secondary_lang: 'de' } });
    seedDueComponent(email, '木', 'tree');
    seedDueComponent(email, '水', 'water');
    await page.route('**/api/components/*/translation', async route => {
      if (route.request().postDataJSON().lang === 'en') await sleep(LATE);
      await route.continue();
    });
    const puts = recordRequests(page, 'PUT');
    await page.goto('/vocab');
    await page.locator('#view-components-btn').click();

    await compRow(page, '木').click();
    await page.locator('.comp-trans-input[data-lang="en"]').fill('wood');
    await page.locator('.comp-trans-input[data-lang="de"]').fill('Holz');
    await page.locator('#comp-edit-save-btn').click();
    await closeSheet(page);
    await compRow(page, '水').click();
    await expect.poll(() => puts, { timeout: 8_000 }).toEqual([
      { path: '/api/components/木/translation', body: { lang: 'en', definition: 'wood' } },
      { path: '/api/components/木/translation', body: { lang: 'de', definition: 'Holz' } },
    ]);
  });
});

test.describe('Late responses – scene builder', () => {
  test('Save works in a component that opens after a word', async ({ page }) => {
    const email = await registerUser(page);
    await seed(page, '再见', 'zài jiàn', ['bye']);
    seedDueComponent(email, '木', 'tree');
    const puts = recordRequests(page, 'PUT');
    await page.goto('/vocab');

    await openWord(page, '再见');
    await page.locator('#hmm-builder-toggle').click();
    await expect(page.locator('#hmm-scene-text')).toBeVisible();
    await closeSheet(page);
    await page.locator('#view-components-btn').click();
    await compRow(page, '木').click();
    const builder = page.locator('#comp-hmm-builder');
    await builder.locator('#hmm-scene-text').fill('A tree in the kitchen.');
    await builder.locator('#hmm-save-btn').click();
    await expect(builder.locator('#hmm-save-status')).toBeVisible({ timeout: 8_000 });
    expect(puts).toHaveLength(1);
    expect(puts[0].path).toBe('/api/components/木/hmm');
    expect(puts[0].body.scene_text).toBe('A tree in the kitchen.');
    // One builder, so its element IDs are unique.
    await expect(page.locator('#hmm-save-btn')).toHaveCount(1);
  });

  test('a generated scene does not go into the next word', async ({ page }) => {
    await registerUser(page);
    await seed(page, '苹果', 'píng guǒ', ['apple']);
    await seed(page, '再见', 'zài jiàn', ['bye']);
    await page.route('**/api/config', r => r.fulfill({ json: { llm_configured: true, llm_available: true } }));
    await page.route('**/hmm/generate-scene', async route => {
      await sleep(LATE);
      await route.fulfill({ json: { text: 'old scene' } });
    });
    await page.goto('/vocab');

    await openWord(page, '苹果');
    await page.locator('#hmm-builder-toggle').click();
    await page.locator('#hmm-llm-generate-btn').click();
    await closeSheet(page);
    await openWord(page, '再见');
    await page.locator('#hmm-builder-toggle').click();
    await expect(page.locator('#hmm-llm-generate-btn')).toBeEnabled();
    await page.waitForTimeout(SETTLE);
    await expect(page.locator('#hmm-scene-text')).toHaveValue('');
    await expect(page.locator('[data-testid="toast"]')).toHaveCount(0);
  });

  test('a scene save keeps its own values after another word opens', async ({ page }) => {
    await registerUser(page);
    const id = await seed(page, '苹果', 'píng guǒ', ['apple']);
    await seed(page, '再见', 'zài jiàn', ['bye']);
    await page.route(`**/api/words/${id}/hmm/context`, r => r.fulfill({
      json: { radicals: ['艹', '平'], props: [{ radical: '艹', prop_name: 'grass' }, { radical: '平', prop_name: 'scales' }] },
    }));
    // The save removes a prop first. This request is slow.
    await page.route('**/api/hmm/props/*', async route => {
      await sleep(LATE);
      await route.fulfill({ status: 204, body: '' });
    });
    const puts = recordRequests(page, 'PUT');
    await page.goto('/vocab');

    await openWord(page, '苹果');
    await page.locator('#hmm-builder-toggle').click();
    await page.locator('#hmm-scene-text').fill('Scene of the apple');
    await page.locator('.hmm-prop-row[data-radical="艹"] .hmm-remove-prop').click();
    await page.locator('#hmm-save-btn').click();
    await closeSheet(page);
    await openWord(page, '再见');
    await expect.poll(() => puts.length, { timeout: 8_000 }).toBe(1);
    expect(puts[0].path).toBe(`/api/words/${id}/hmm`);
    expect(puts[0].body.scene_text).toBe('Scene of the apple');
    expect(puts[0].body.props).toEqual([{ radical: '平', prop_name: 'scales' }]);
  });
});

test.describe('Late responses – Train', () => {
  async function useMode(page, mode) {
    await page.request.patch('/api/training-filters', {
      data: { mode, langs: ['en'], bucket: '', mnemonics: true, components: false, tags: [] },
    });
    if (mode !== 'progressive') await syncNewWordMode(page, mode);
  }

  // Closing the session sheet loads the next card.
  async function reloadCard(page) {
    await page.locator('#open-filter-overlay').click();
    await page.locator('#filter-overlay-close').click();
  }

  // The first card is a real one. Every later one is `second`.
  async function secondCard(page, second) {
    let n = 0;
    await page.route('**/api/quiz/next**', async route => {
      if (++n === 1) return route.continue();
      const res = await route.fetch();
      const card = await res.json();
      await route.fulfill({ response: res, json: { ...card, ...second } });
    });
  }

  const OLD = [{ character: '旧', definition: 'old', components: [{ character: '日', definition: 'sun', definitions: { en: 'sun' }, is_semantic: true }] }];

  test('a new word does not show the components of the last one', async ({ page }) => {
    await registerUser(page);
    await seed(page, '苹果', 'píng guǒ', ['apple'], false);
    await useMode(page, 'progressive');
    await secondCard(page, { prompt: '再见' });
    await page.route('**/api/hanzi/decompose**', async route => {
      const chars = new URL(route.request().url()).searchParams.get('chars');
      if (chars !== '苹果') return route.fulfill({ json: [] });
      await sleep(LATE);
      await route.fulfill({ json: OLD });
    });
    await page.goto('/train');
    await expect(page.locator('#new-word-zh')).toHaveText('苹果', { timeout: 12_000 });
    await reloadCard(page);
    await expect(page.locator('#new-word-zh')).toHaveText('再见', { timeout: 8_000 });
    await page.waitForTimeout(SETTLE);
    await expect(page.locator('#new-word-breakdown')).toBeHidden();
  });

  test('the character breakdown of the last card does not show', async ({ page }) => {
    await registerUser(page);
    await seed(page, '苹果', 'píng guǒ', ['apple']);
    await useMode(page, 'zh_to_transl');
    await page.route('**/api/hanzi/decompose**', async route => {
      await sleep(LATE);
      await route.fulfill({ json: OLD });
    });
    await page.goto('/train');
    await expect(page.locator('#prompt-word')).toHaveText('苹果', { timeout: 12_000 });
    await page.locator('#answer-input').fill('apple');
    await page.locator('#answer-form button[type="submit"]').click();
    await expect(page.locator('#result-icon')).toHaveText('Correct', { timeout: 8_000 });
    await reloadCard(page);
    await page.waitForTimeout(SETTLE);
    await expect(page.locator('#result-decompose')).toHaveClass(/hidden/);
    await expect(page.locator('#result-decompose-content')).not.toContainText('旧');
  });

  test('a late answer does not show its result on the next card', async ({ page }) => {
    await registerUser(page);
    await seed(page, '苹果', 'píng guǒ', ['apple']);
    await useMode(page, 'zh_to_transl');
    await secondCard(page, { prompt: '再见' });
    await page.route('**/api/quiz/answer', async route => {
      await sleep(LATE);
      await route.continue();
    });
    await page.goto('/train');
    await expect(page.locator('#prompt-word')).toHaveText('苹果', { timeout: 12_000 });
    await page.locator('#answer-input').fill('apple');
    await page.locator('#answer-form button[type="submit"]').click();
    await reloadCard(page);
    await expect(page.locator('#prompt-word')).toHaveText('再见', { timeout: 8_000 });
    await page.waitForTimeout(SETTLE);
    await expect(page.locator('#card-area')).toBeVisible();
    await expect(page.locator('#result-area')).toBeHidden();
  });

  test('a late added translation does not accept the next card', async ({ page }) => {
    await registerUser(page);
    const first = await seed(page, '苹果', 'píng guǒ', ['apple']);
    const second = await seed(page, '再见', 'zài jiàn', ['bye']);
    await useMode(page, 'zh_to_transl');
    let n = 0;
    await page.route('**/api/quiz/next**', async route => {
      const res = await route.fetch();
      const card = await res.json();
      const now = ++n === 1 ? { word_id: first, prompt: '苹果' } : { word_id: second, prompt: '再见' };
      await route.fulfill({ response: res, json: { ...card, ...now } });
    });
    await page.route('**/api/words/*/translations', async route => {
      await sleep(LATE);
      await route.continue();
    });
    const posts = recordRequests(page, 'POST');
    await page.goto('/train');
    await expect(page.locator('#prompt-word')).toHaveText('苹果', { timeout: 12_000 });
    await page.locator('#answer-input').fill('red fruit');
    await page.locator('#answer-form button[type="submit"]').click();
    await page.locator('#add-translation-btn').click();
    await reloadCard(page);
    await expect(page.locator('#prompt-word')).toHaveText('再见', { timeout: 8_000 });
    const accepts = () => posts.filter(p => p.path === '/api/quiz/accept-correct').map(p => p.body.word_id);
    await expect.poll(accepts, { timeout: 8_000 }).toEqual([first]);
  });
});
