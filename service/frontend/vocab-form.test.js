import { describe, it, expect, beforeEach } from 'vitest';
import { loadFrontend } from '../../test-helpers/load-frontend.js';

const page = loadFrontend(['i18n.js', 'app.js', 'vocab-list.js', 'vocab-form.js'], [
  'buildFormPayload', 'addEnInput', 'addDeInput', 'primaryLang', 'secondaryLang', 'formTags',
  'libraryDiffLines', 'chineseFormsUpdate',
], { html: 'vocab.html' });
const { buildFormPayload, addEnInput, addDeInput, libraryDiffLines, chineseFormsUpdate } = page;

// ── buildFormPayload ──────────────────────────────────────────────────────────

describe('buildFormPayload', () => {
  const field = id => document.getElementById(id);

  beforeEach(() => {
    page.primaryLang = 'en';
    page.secondaryLang = 'de';
    page.formTags = [];
    field('form-zh').value = '你好';
    field('form-pinyin').value = '';
    field('form-traditional').value = '';
    field('form-traditional').dataset.edited = '';
    field('form-start-training').checked = false;
    field('en-inputs-container').innerHTML = '';
    field('de-inputs-container').innerHTML = '';
  });

  it('reads the form and trims every text', () => {
    field('form-zh').value = '  你好  ';
    field('form-pinyin').value = '  nǐ hǎo  ';
    addEnInput(' hello ');
    addDeInput(' hallo ');
    expect(buildFormPayload()).toEqual({
      zh_text: '你好',
      pinyin: 'nǐ hǎo',
      translations: { en: ['hello'], de: ['hallo'] },
      translation_sources: { en: ['user'], de: ['user'] },
      tags: [],
      start_training: false,
    });
  });

  it('keeps the source of each translation and leaves out blank inputs with their source', () => {
    addEnInput('hello', 'cedict');
    addEnInput('  ', 'cedict');
    addEnInput('hi');
    const p = buildFormPayload();
    expect(p.translations.en).toEqual(['hello', 'hi']);
    expect(p.translation_sources.en).toEqual(['cedict', 'user']);
  });

  it('uses the languages of the settings', () => {
    page.primaryLang = 'de';
    page.secondaryLang = 'en';
    addEnInput('hallo');
    addDeInput('hello');
    expect(buildFormPayload().translations).toEqual({ de: ['hallo'], en: ['hello'] });
  });

  it('sends only the primary language without a secondary one', () => {
    page.secondaryLang = '';
    addEnInput('hello');
    addDeInput('hallo');
    const p = buildFormPayload();
    expect(p.translations).toEqual({ en: ['hello'] });
    expect(p.translation_sources).toEqual({ en: ['user'] });
  });

  it('sends the traditional form only after an edit', () => {
    field('form-traditional').value = ' 你好 ';
    expect(buildFormPayload()).not.toHaveProperty('traditional');
    field('form-traditional').dataset.edited = '1';
    expect(buildFormPayload().traditional).toBe('你好');
  });

  it('sends a copy of the tags', () => {
    page.formTags = ['HSK1', 'greetings'];
    const p = buildFormPayload();
    expect(p.tags).toEqual(['HSK1', 'greetings']);
    expect(p.tags).not.toBe(page.formTags);
  });

  it('sends start_training when the box is checked', () => {
    field('form-start-training').checked = true;
    expect(buildFormPayload().start_training).toBe(true);
  });
});

// ── libraryDiffLines ─────────────────────────────────────────────────────────

describe('libraryDiffLines', () => {
  it('lists the traditional form change after the pinyin', () => {
    const diff = { pinyin: { mine: 'a', library: 'b' }, traditional: { mine: '説話', library: '說話' } };
    expect(libraryDiffLines(diff)).toEqual([
      { kind: 'pinyin', mine: 'a', library: 'b' },
      { kind: 'traditional', mine: '説話', library: '說話' },
    ]);
  });

  it('lists removed glosses, then glosses that come back, then the pinyin', () => {
    const diff = {
      remove: { en: ['human'], de: ['Mensch!'] },
      restore: { en: ['people'] },
      pinyin: { mine: 'ren2', library: 'rén' },
    };
    expect(libraryDiffLines(diff)).toEqual([
      { kind: 'remove', lang: 'de', texts: ['Mensch!'] },
      { kind: 'remove', lang: 'en', texts: ['human'] },
      { kind: 'restore', lang: 'en', texts: ['people'] },
      { kind: 'pinyin', mine: 'ren2', library: 'rén' },
    ]);
  });

  it('is empty when a reset would change nothing', () => {
    expect(libraryDiffLines({ remove: {}, restore: { en: [] } })).toEqual([]);
    expect(libraryDiffLines(null)).toEqual([]);
  });
});

// ── chineseFormsUpdate ────────────────────────────────────────────────────────

describe('chineseFormsUpdate', () => {
  const empty = { value: '', auto: false, edited: false };
  it('replaces a traditional input with the simplified form and keeps the typed form', () => {
    expect(chineseFormsUpdate('說話', { simplified: '说话', traditional: '說話' }, empty))
      .toEqual({ zh: '说话', trad: { value: '說話', auto: true, edited: true } });
  });
  it('fills the dictionary form for a simplified input without marking it edited', () => {
    expect(chineseFormsUpdate('门窗', { simplified: '门窗', traditional: '門窗' }, empty))
      .toEqual({ zh: '门窗', trad: { value: '門窗', auto: true, edited: false } });
  });
  it('replaces a form it filled itself', () => {
    const auto = { value: '說話', auto: true, edited: true };
    expect(chineseFormsUpdate('人', { simplified: '人', traditional: '' }, auto).trad)
      .toEqual({ value: '', auto: true, edited: false });
  });
  it('keeps a form the learner typed or that the word already had', () => {
    const own = { value: '门窓', auto: false, edited: true };
    expect(chineseFormsUpdate('门', { simplified: '门', traditional: '門' }, own)).toEqual({ zh: '门', trad: own });
  });
});
