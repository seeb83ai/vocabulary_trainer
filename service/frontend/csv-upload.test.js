import { describe, it, expect } from 'vitest';

// ── csvHeaderLangs ───────────────────────────────────────────────────────────
// Inlined from csv-upload.js.

function csvHeaderLangs(text) {
  const header = String(text || '').split(/\r?\n/)[0];
  return header.split(',').slice(1)
    .map(c => c.trim().toLowerCase())
    .filter(c => c && c !== 'pinyin' && c !== 'source');
}

describe('csvHeaderLangs', () => {
  it('returns the language columns of the header row', () => {
    expect(csvHeaderLangs('chinese,pinyin,en,de\n茶,chá,tea,Tee\n')).toEqual(['en', 'de']);
  });
  it('skips the source column, trims and lowercases names', () => {
    expect(csvHeaderLangs('Chinese, EN ,source\r\n茶,tea,user')).toEqual(['en']);
  });
  it('returns an empty list for an empty file', () => {
    expect(csvHeaderLangs('')).toEqual([]);
  });
});
