import { describe, it, expect } from 'vitest';
import { loadFrontend } from '../../test-helpers/load-frontend.js';

const { buildDownload } = loadFrontend(['i18n.js', 'app.js', 'vocab-download.js'], ['buildDownload']);

// ── buildDownload ────────────────────────────────────────────────────────────

const words = [
  { zh_text: '女人', pinyin: 'nǚrén', translations: { de: ['Frau', 'Dame'], en: ['woman, lady'] }, tags: ['a', 'b'] },
  { zh_text: '鞋', pinyin: 'xié', translations: { en: ['shoe'] }, tags: [] },
];
const cols = { zh: true, pinyin: true, en: true };

describe('buildDownload', () => {
  it('gives a CSV file one column per language, as the CSV upload reads it', () => {
    expect(buildDownload(words, cols, 'csv').content)
      .toBe('Chinese,Pinyin,en,de\n女人,nǚrén,"woman, lady",Frau; Dame\n鞋,xié,shoe,');
  });
  it('has only the languages of the words', () => {
    expect(buildDownload([words[1]], cols, 'csv').content).toBe('Chinese,Pinyin,en\n鞋,xié,shoe');
  });
  it('puts the other columns after the languages', () => {
    expect(buildDownload([words[0]], { ...cols, tags: true }, 'csv').content)
      .toBe('Chinese,Pinyin,en,de,Tags\n女人,nǚrén,"woman, lady",Frau; Dame,a; b');
  });
  it('escapes a semicolon in a translation', () => {
    const word = { zh_text: '是', pinyin: 'shì', translations: { en: ['to be; am', 'yes'] } };
    expect(buildDownload([word], cols, 'csv').content).toBe('Chinese,Pinyin,en\n是,shì,to be\\; am; yes');
  });
  it('keeps one Translations column in the other formats', () => {
    expect(buildDownload([words[0]], cols, 'tsv').content)
      .toBe('Chinese\tPinyin\tTranslations\n女人\tnǚrén\tFrau; Dame; woman, lady');
  });
});
