import { describe, it, expect } from 'vitest';
import { loadFrontend } from '../../test-helpers/load-frontend.js';

const { csvHeaderLangs } = loadFrontend(['i18n.js', 'app.js', 'csv-upload.js'], ['csvHeaderLangs']);

// ── csvHeaderLangs ───────────────────────────────────────────────────────────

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
