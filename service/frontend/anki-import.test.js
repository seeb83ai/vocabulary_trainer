import { describe, it, expect } from 'vitest';

// ── Anki import helpers ──────────────────────────────────────────────────────
// Inlined from anki-import.js.

function splitAnkiTranslations(text) {
  const out = [];
  for (const part of String(text || '').split(/[;\n]/)) {
    const s = part.trim();
    if (s && !out.includes(s)) out.push(s);
  }
  return out;
}

const ANKI_COLUMNS = ['chinese', 'traditional', 'pinyin', 'ignore'];

function ankiLangs(noteTypes) {
  const langs = new Set();
  for (const nt of noteTypes) {
    for (const col of nt.mapping || []) {
      if (!ANKI_COLUMNS.includes(col)) langs.add(col);
    }
  }
  const order = l => (l === 'en' ? 0 : l === 'de' ? 1 : 2);
  return [...langs].sort((a, b) => order(a) - order(b) || a.localeCompare(b));
}

function ankiRowsFromNotes(noteTypes, notes) {
  const byId = new Map(noteTypes.map(nt => [nt.id, nt]));
  return notes.map(note => {
    const mapping = (byId.get(note.note_type) || {}).mapping || [];
    const row = {
      chinese: '', traditional: '', pinyin: '', translations: {},
      tags: note.tags || [], existing: false, suspended: !!note.suspended, checked: false,
    };
    (note.fields || []).forEach((value, i) => {
      const col = mapping[i] || 'ignore';
      const firstLine = String(value || '').split('\n')[0].trim();
      if (col === 'ignore' || !value) return;
      if (col === 'chinese' || col === 'traditional') {
        if (!row[col]) row[col] = firstLine;
        if (col === 'chinese' && (note.existing_fields || []).includes(i)) row.existing = true;
      } else if (col === 'pinyin') {
        if (!row.pinyin) row.pinyin = String(value).split('\n').map(s => s.trim()).filter(Boolean).join(' ');
      } else {
        const list = row.translations[col] || (row.translations[col] = []);
        for (const tr of splitAnkiTranslations(value)) if (!list.includes(tr)) list.push(tr);
      }
    });
    const hasTranslation = Object.values(row.translations).some(list => list.length > 0);
    row.checked = !row.suspended && row.chinese !== '' && hasTranslation;
    return row;
  });
}

function ankiImportPayload(rows, opts) {
  const words = [];
  for (const row of rows) {
    const chinese = row.chinese.trim();
    const translations = {};
    for (const [lang, list] of Object.entries(row.translations)) {
      const clean = list.map(s => s.trim()).filter(Boolean);
      if (clean.length) translations[lang] = clean;
    }
    if (!row.checked || !chinese || Object.keys(translations).length === 0) continue;
    words.push({
      chinese,
      pinyin: row.pinyin.trim(),
      traditional: row.traditional.trim(),
      translations,
      tags: opts.keepTags ? row.tags : [],
    });
  }
  return { tags: [opts.tag.trim()], existing: opts.existing, words };
}

const noteTypes = [
  { id: 1, name: 'Chinese', fields: ['Hanzi', 'Pinyin', 'Meaning', 'Example'], mapping: ['chinese', 'pinyin', 'en', 'ignore'] },
  { id: 2, name: 'Vokabeln', fields: ['Front', 'Back'], mapping: ['chinese', 'de'] },
  { id: 3, name: 'Notes', fields: ['Text'], mapping: ['ignore'] },
];

describe('splitAnkiTranslations', () => {
  it('splits on ; and new lines, trims and drops empty and duplicate parts', () => {
    expect(splitAnkiTranslations('hello; hi\nthanks;; hi ')).toEqual(['hello', 'hi', 'thanks']);
  });
  it('returns an empty list for empty text', () => {
    expect(splitAnkiTranslations('')).toEqual([]);
    expect(splitAnkiTranslations(undefined)).toEqual([]);
  });
});

describe('ankiLangs', () => {
  it('lists the mapped languages, English and German first', () => {
    expect(ankiLangs([
      { mapping: ['chinese', 'fr', 'de'] },
      { mapping: ['chinese', 'en', 'pinyin'] },
    ])).toEqual(['en', 'de', 'fr']);
  });
});

describe('ankiRowsFromNotes', () => {
  it('builds one row per note from the field mapping', () => {
    const rows = ankiRowsFromNotes(noteTypes, [
      { note_type: 1, fields: ['你好\nnǐ hǎo', 'nǐ\nhǎo', 'hello; hi', '你好，老师！'], tags: ['anki-l1'], suspended: false, existing_fields: [0] },
    ]);
    expect(rows).toEqual([{
      chinese: '你好', traditional: '', pinyin: 'nǐ hǎo',
      translations: { en: ['hello', 'hi'] }, tags: ['anki-l1'],
      existing: true, suspended: false, checked: true,
    }]);
  });
  it('a field mapped to traditional fills the traditional form', () => {
    const types = [{ id: 1, mapping: ['chinese', 'traditional', 'en'] }];
    const [row] = ankiRowsFromNotes(types, [{ note_type: 1, fields: ['说话', '說話', 'to speak'], tags: [], existing_fields: [1] }]);
    expect(row.traditional).toBe('說話');
    expect(row.existing).toBe(false); // only the Chinese field counts
  });
  it('unchecks suspended notes and notes without a word or a translation', () => {
    const rows = ankiRowsFromNotes(noteTypes, [
      { note_type: 2, fields: ['再见', 'tschüss'], tags: [], suspended: true, existing_fields: [] },
      { note_type: 2, fields: ['学习', ''], tags: [], suspended: false, existing_fields: [] },
      { note_type: 3, fields: ['text'], tags: [], suspended: false, existing_fields: [] },
    ]);
    expect(rows.map(r => r.checked)).toEqual([false, false, false]);
    expect(rows[2].chinese).toBe('');
  });
});

describe('ankiImportPayload', () => {
  const rows = [
    { chinese: '你好', traditional: '', pinyin: 'nǐ hǎo', translations: { en: ['hello'], de: [] }, tags: ['anki-l1'], checked: true },
    { chinese: '喝', traditional: '', pinyin: '', translations: { de: ['trinken'] }, tags: [], checked: false },
    { chinese: ' ', traditional: '', pinyin: '', translations: { en: ['x'] }, tags: [], checked: true },
    { chinese: '书', traditional: '書', pinyin: '', translations: { en: [] }, tags: [], checked: true },
  ];
  it('sends the checked rows with a word and a translation', () => {
    expect(ankiImportPayload(rows, { tag: ' anki-hsk1 ', keepTags: false, existing: 'add' })).toEqual({
      tags: ['anki-hsk1'],
      existing: 'add',
      words: [{ chinese: '你好', pinyin: 'nǐ hǎo', traditional: '', translations: { en: ['hello'] }, tags: [] }],
    });
  });
  it('keeps the Anki tags only when asked', () => {
    const payload = ankiImportPayload(rows, { tag: 'anki-hsk1', keepTags: true, existing: 'replace' });
    expect(payload.existing).toBe('replace');
    expect(payload.words[0].tags).toEqual(['anki-l1']);
  });
});
