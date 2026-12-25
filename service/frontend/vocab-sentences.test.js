import { describe, it, expect } from 'vitest';
import { loadFrontend } from '../../test-helpers/load-frontend.js';

const { normalizeSentenceTag, sentenceWordPayload } = loadFrontend(['i18n.js', 'app.js', 'vocab-list.js', 'vocab-sentences.js'], [
  'normalizeSentenceTag', 'sentenceWordPayload',
]);

// ── normalizeSentenceTag / sentenceWordPayload ───────────────────────────────
// A sentence tag must end in "_s" so fill-in-the-blank finds the sentence.

describe('normalizeSentenceTag', () => {
  it('adds _s to a tag without it', () => {
    expect(normalizeSentenceTag('daily')).toBe('daily_s');
    expect(normalizeSentenceTag('hsk3-1')).toBe('hsk3-1_s');
  });

  it('keeps a tag that already ends in _s', () => {
    expect(normalizeSentenceTag('food_s')).toBe('food_s');
  });

  it('trims and joins words with "-"', () => {
    expect(normalizeSentenceTag('  small talk ')).toBe('small-talk_s');
  });

  it('returns "" for an empty name', () => {
    expect(normalizeSentenceTag('   ')).toBe('');
    expect(normalizeSentenceTag(undefined)).toBe('');
  });
});

describe('sentenceWordPayload', () => {
  it('builds a word request with the sentence tag', () => {
    const p = sentenceWordPayload(
      { zh_text: ' 我吃米饭。 ', pinyin: 'wǒ chī mǐ fàn.', translations: { en: ['I eat rice.'], de: ['Ich esse Reis.'] } },
      'daily_s',
    );
    expect(p).toEqual({
      zh_text: '我吃米饭。',
      pinyin: 'wǒ chī mǐ fàn.',
      translations: { en: ['I eat rice.'], de: ['Ich esse Reis.'] },
      tags: ['daily_s'],
      start_training: false,
    });
  });

  it('asks to start training when the box is checked', () => {
    const p = sentenceWordPayload({ zh_text: '我吃米饭。', pinyin: '', translations: { en: ['I eat rice.'] } }, 'x_s', true);
    expect(p.start_training).toBe(true);
  });

  it('drops empty translations the user cleared', () => {
    const p = sentenceWordPayload({ zh_text: '我吃米饭。', pinyin: '', translations: { en: ['I eat rice.'], de: ['  '] } }, 'x_s');
    expect(p.translations).toEqual({ en: ['I eat rice.'] });
  });
});
