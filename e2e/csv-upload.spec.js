// @ts-check
import { readFile } from 'node:fs/promises';
import { test, expect } from '@playwright/test';
import { captureForPR } from './helpers/screenshot.js';

const PASSWORD = 'E2eCsvUploadPass123!';

/**
 * Register a brand-new user, so the uploaded words do not leak into the
 * seeded user's vocabulary that the other specs (quiz, stats) rely on.
 * @param {import('@playwright/test').Page} page
 */
async function registerFreshUser(page) {
  await page.route('https://api.pwnedpasswords.com/**', route => {
    route.fulfill({ status: 200, body: '' });
  });
  const email = `e2e-csv-${Date.now()}-${Math.floor(Math.random() * 1e6)}@test.local`;
  await page.goto('/#register');
  await page.locator('#reg-email').fill(email);
  await page.locator('#reg-password').fill(PASSWORD);
  await page.locator('#reg-confirm').fill(PASSWORD);
  await page.locator('#register-btn').click();
  await expect(page).toHaveURL('/train', { timeout: 10_000 });
}

/**
 * Upload a CSV through the "Upload CSV" dialog.
 * @param {import('@playwright/test').Page} page
 * @param {string} csv
 * @param {string} tag
 * @param {string} defaultSource - value of the "translations are" select
 */
async function uploadCsv(page, csv, tag, defaultSource) {
  await registerFreshUser(page);
  await page.goto('/vocab');
  await page.locator('#vocab-menu-btn').click();
  await page.locator('#csv-upload-btn').click();
  await page.locator('#csv-upload-file').setInputFiles({
    name: 'words.csv',
    mimeType: 'text/csv',
    buffer: Buffer.from(csv),
  });
  await page.locator('#csv-upload-tag-input').fill(tag);
  await page.locator('#csv-upload-tag-input').press('Enter');
  await page.locator('#csv-upload-default-source').selectOption(defaultSource);
  return page.locator('#csv-upload-submit-btn');
}

/** @returns {Promise<Record<string, Record<string, string[]>>>} zh text → lang → sources */
async function sourcesByWord(page, tag) {
  const res = await page.evaluate(t => fetch(`/api/words/?per_page=50&tags=${t}`).then(r => r.json()), tag);
  return Object.fromEntries(res.words.map(w => [w.zh_text, w.translation_sources]));
}

test.describe('CSV upload: translation source', () => {
  test('the dialog default marks translations of a CSV without a source column', async ({ page }) => {
    const submit = await uploadCsv(page, 'chinese,pinyin,en\n茶,chá,tea\n酒,jiǔ,liquor; wine\n', 'csv-src-default', 'cedict');
    await expect(page.locator('#csv-upload-default-source')).toHaveValue('cedict');
    await captureForPR(page, 'vocab-csv-upload-default-source');
    await submit.click();
    await expect(page.locator('#csv-upload-status')).toContainText('imported: 2', { timeout: 10_000 });

    expect(await sourcesByWord(page, 'csv-src-default')).toEqual({
      '茶': { en: ['cedict'] },
      '酒': { en: ['cedict', 'cedict'] },
    });
  });

  test('a source column overrides the default per row; empty cells use the default; invalid rows are skipped', async ({ page }) => {
    const csv = [
      'chinese,pinyin,en,source',
      '汤,tāng,soup,cedict',
      '饭,fàn,rice,user',
      '面,miàn,noodles,',
      '肉,ròu,meat,bogus',
      '',
    ].join('\n');
    const submit = await uploadCsv(page, csv, 'csv-src-column', 'user');
    await submit.click();
    await expect(page.locator('#csv-upload-status')).toContainText('imported: 3', { timeout: 10_000 });
    await expect(page.locator('#csv-upload-status')).toContainText('skipped: 1');

    expect(await sourcesByWord(page, 'csv-src-column')).toEqual({
      '汤': { en: ['cedict'] },
      '饭': { en: ['user'] },
      '面': { en: ['user'] },
    });
  });
});

test.describe('CSV upload: traditional Chinese', () => {
  test('a traditional word becomes the simplified word with its traditional form', async ({ page }) => {
    const submit = await uploadCsv(page, 'chinese,pinyin,en\n門窗,mén chuāng,doors and windows\n说话,shuōhuà,to speak\n', 'csv-trad', 'user');
    await submit.click();
    await expect(page.locator('#csv-upload-status')).toContainText('imported: 2', { timeout: 10_000 });
    const res = await page.evaluate(() => fetch('/api/words/?per_page=50&tags=csv-trad').then(r => r.json()));
    const forms = Object.fromEntries(res.words.map(w => [w.zh_text, w.traditional]));
    expect(forms).toEqual({ '门窗': '門窗', '说话': '說話' });
  });
});

// The download and the upload must fit together: a downloaded vocabulary comes
// back unchanged, for words that are in the vocabulary and for deleted words.
test.describe('CSV upload: file of the download', () => {
  const words = [
    { zh_text: '女婿送儿子手机。', pinyin: 'nǚ xù sòng érzi shǒujī.', tags: ['family', 'week1'],
      translations: { de: ['Der Schwiegersohn schenkt dem Sohn ein Handy.'], en: ['The son-in-law gives the son a phone.'] } },
    { zh_text: '女人要吃饺子。', pinyin: 'nǚrén yào chī jiǎozi.', tags: ['food'],
      translations: { de: ['Die Frau will "Dumplings", Teigtaschen, essen.'], en: ['The woman wants to eat dumplings.', 'She wants dumplings; now'] } },
    { zh_text: '鞋', pinyin: 'xié', tags: ['clothes'], translations: { en: ['shoe', 'boot (any)'] } },
    { zh_text: '花（动词）', pinyin: 'huā', tags: ['week1'], translations: { de: ['ausgeben'] } },
  ];

  /** The words with the given tag, as the user sees them, without that tag. */
  async function vocabulary(page, tag) {
    const { words: list } = await (await page.request.get(`/api/words?per_page=50&tags=${tag}`)).json();
    return list
      .map(({ zh_text, pinyin, translations, tags }) => ({ zh_text, pinyin, translations, tags: tags.filter(t => t !== tag).sort() }))
      .sort((a, b) => a.zh_text.localeCompare(b.zh_text));
  }

  async function download(page) {
    await page.goto('/vocab');
    await page.locator('#vocab-menu-btn').click();
    await page.locator('#download-btn').click();
    for (const box of await page.locator('#download-modal input[type="checkbox"]').all()) await box.check();
    const [file] = await Promise.all([page.waitForEvent('download'), page.locator('#dl-confirm-btn').click()]);
    return readFile(await file.path());
  }

  async function upload(page, buffer, tag) {
    await page.goto('/vocab');
    await page.locator('#vocab-menu-btn').click();
    await page.locator('#csv-upload-btn').click();
    await page.locator('#csv-upload-file').setInputFiles({ name: 'vocabulary.csv', mimeType: 'text/csv', buffer });
    await page.locator('#csv-upload-tag-input').fill(tag);
    await page.locator('#csv-upload-tag-input').press('Enter');
    await page.locator('#csv-upload-submit-btn').click();
    return page.locator('#csv-upload-status');
  }

  test('a downloaded vocabulary comes back unchanged', async ({ page }) => {
    await registerFreshUser(page);
    const ids = [];
    for (const word of words) {
      const res = await page.request.post('/api/words', { data: { ...word, tags: [...word.tags, 'all'], start_training: true } });
      expect(res.ok()).toBe(true);
      ids.push((await res.json()).id);
    }
    const before = await vocabulary(page, 'all');
    expect(before).toHaveLength(words.length);
    const file = await download(page);

    // All words are in the vocabulary.
    await expect(await upload(page, file, 'all')).toContainText('imported: 0, updated: 4, skipped: 0', { timeout: 10_000 });
    await captureForPR(page, 'vocab-csv-upload-downloaded-file');
    expect(await vocabulary(page, 'all')).toEqual(before);

    // No word is in the vocabulary.
    for (const id of ids) expect((await page.request.delete(`/api/words/${id}`)).ok()).toBe(true);
    expect(await vocabulary(page, 'all')).toEqual([]);
    await expect(await upload(page, file, 'all')).toContainText('imported: 4, updated: 0, skipped: 0', { timeout: 10_000 });
    expect(await vocabulary(page, 'all')).toEqual(before);
  });

  test('a file of an older download shows what to do', async ({ page }) => {
    await registerFreshUser(page);
    const old = Buffer.from('\uFEFFChinese,Pinyin,Translations\n鞋,xié,Schuh; shoe');
    await expect(await upload(page, old, 'old')).toContainText('download the vocabulary again', { timeout: 10_000 });
  });
});

test.describe('CSV upload: file size', () => {
  test('a CSV file larger than 1 MB is imported', async ({ page }) => {
    const rows = ['chinese,pinyin,en'];
    for (let i = 0; i < 200; i++) {
      // Many translations per cell: one translation has at most 500 characters.
      const cell = Array.from({ length: 16 }, (_, j) => `${'long meaning '.repeat(36)}${i}-${j}`).join(';');
      rows.push(`${String.fromCharCode(0x4E00 + i)}词,cí,${cell}`);
    }
    const csv = rows.join('\n') + '\n';
    expect(Buffer.byteLength(csv)).toBeGreaterThan(1.4 * (1 << 20));
    const submit = await uploadCsv(page, csv, 'csv-big', 'user');
    await submit.click();
    await expect(page.locator('#csv-upload-status')).toContainText('imported: 200', { timeout: 30_000 });
  });
});
