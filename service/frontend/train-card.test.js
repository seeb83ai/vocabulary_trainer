import { describe, it, expect } from 'vitest';
import { loadFrontend, pendingFetch } from '../../test-helpers/load-frontend.js';

const {
  translPlaceholderKey, placeholderKeyForCard, scrollDeltaToReveal, enterActionButtonId,
  SKIP_AFTER_WRONG, cardStreakKey, recordWrongStreak,
} = loadFrontend(['i18n.js', 'app.js', 'train-answer.js', 'train-card.js'], [
  'translPlaceholderKey', 'placeholderKeyForCard', 'scrollDeltaToReveal',
  'enterActionButtonId', 'SKIP_AFTER_WRONG', 'cardStreakKey', 'recordWrongStreak',
], { fetch: pendingFetch });

// ── Answer input placeholder ───────────────────────────────────────────────
// The i18n key that showCard() uses: sentence fill-in-the-blank
// cards name the language of the blanked side, sent as answer_lang (issue
// #621), and fall back to "type the missing word" without one;
// transl_to_zh word cards ask for the Chinese; other word cards and component
// cards name the answer language (issue #542); hmm cards keep the generic
// answer placeholder.

// The retype-on-wrong meaning field uses the same text (issue #549).
describe('translPlaceholderKey', () => {
  it('names the answer language', () => {
    expect(translPlaceholderKey('de')).toBe('card.placeholderTransl.de');
    expect(translPlaceholderKey('en')).toBe('card.placeholderTransl.en');
  });

  it('falls back to the generic key for an unknown language', () => {
    expect(translPlaceholderKey('fr')).toBe('card.placeholder');
    expect(translPlaceholderKey(undefined)).toBe('card.placeholder');
  });
});

describe('placeholderKeyForCard', () => {
  it('asks for the Chinese on sentence cards with a Chinese blank (issue #621)', () => {
    expect(placeholderKeyForCard('sentence', 'transl_to_zh', 'zh')).toBe('card.placeholderZh');
  });

  it('names the language of the blanked translation on sentence cards (issue #621)', () => {
    expect(placeholderKeyForCard('sentence', 'zh_to_transl', 'de')).toBe('card.placeholderTransl.de');
    expect(placeholderKeyForCard('sentence', 'zh_to_transl', 'en')).toBe('card.placeholderTransl.en');
  });

  it('falls back to "type the missing word" on sentence cards without a known answer language', () => {
    expect(placeholderKeyForCard('sentence', 'zh_to_transl', undefined)).toBe('card.placeholderSentence');
    expect(placeholderKeyForCard('sentence', 'zh_to_transl', 'fr')).toBe('card.placeholderSentence');
  });

  it('asks for the Chinese on transl_to_zh word cards', () => {
    expect(placeholderKeyForCard(undefined, 'transl_to_zh', 'de')).toBe('card.placeholderZh');
  });

  it('asks for the Chinese on voice_to_zh word cards (issue #571)', () => {
    expect(placeholderKeyForCard(undefined, 'voice_to_zh', 'de')).toBe('card.placeholderZh');
  });

  it('names the answer language on word cards', () => {
    expect(placeholderKeyForCard(undefined, 'zh_pinyin_to_transl', 'de')).toBe('card.placeholderTransl.de');
    expect(placeholderKeyForCard(undefined, 'voice_to_transl', 'en')).toBe('card.placeholderTransl.en');
  });

  it('names the answer language on component cards', () => {
    expect(placeholderKeyForCard('component', undefined, 'de')).toBe('card.placeholderTransl.de');
  });

  it('uses the generic placeholder key for an unknown answer language', () => {
    expect(placeholderKeyForCard(undefined, 'zh_to_transl', 'fr')).toBe('card.placeholder');
    expect(placeholderKeyForCard('component', undefined, undefined)).toBe('card.placeholder');
  });

  it('uses the generic placeholder key for hmm cards', () => {
    expect(placeholderKeyForCard('hmm', undefined, 'de')).toBe('card.placeholder');
  });
});

// ── Keyboard reveal (issue #512) ───────────────────────────────────────────

describe('scrollDeltaToReveal', () => {
  it('does not scroll when the element already fits in the visible area', () => {
    expect(scrollDeltaToReveal(100, 250, 330)).toBe(0);
  });

  it('scrolls down just far enough to reveal the bottom edge plus margin', () => {
    expect(scrollDeltaToReveal(300, 413, 330)).toBe(95);
  });

  it('never scrolls the top edge out of view when the element is taller than the area', () => {
    expect(scrollDeltaToReveal(120, 700, 330)).toBe(108);
  });

  it('never scrolls upward', () => {
    expect(scrollDeltaToReveal(-50, 700, 330)).toBe(0);
  });
});

// ── Enter key continues (issue #535) ─────────────────────────────────────────

describe('enterActionButtonId', () => {
  it('continues from the result screen', () => {
    expect(enterActionButtonId({ result: true }, 'BODY')).toBe('next-btn');
  });

  it('continues from the result screen when another button has focus', () => {
    expect(enterActionButtonId({ result: true }, 'BUTTON')).toBe('next-btn');
  });

  it('leaves Enter to a focused text field', () => {
    expect(enterActionButtonId({ result: true }, 'INPUT')).toBeNull();
    expect(enterActionButtonId({ result: true }, 'TEXTAREA')).toBeNull();
    expect(enterActionButtonId({ result: true }, 'SELECT')).toBeNull();
  });

  it('prefers the celebration screen over the result screen', () => {
    expect(enterActionButtonId({ celebration: true, result: true }, 'BODY')).toBe('celebration-continue-btn');
  });

  it('acknowledges a new word or a new component', () => {
    expect(enterActionButtonId({ newWord: true }, 'BODY')).toBe('new-word-got-it-btn');
    expect(enterActionButtonId({ newComponent: true }, 'BODY')).toBe('new-component-got-it-btn');
  });

  it('retries from the error card', () => {
    expect(enterActionButtonId({ error: true }, 'BODY')).toBe('error-retry-btn');
  });

  it('does nothing on the question card or the all-done screen', () => {
    expect(enterActionButtonId({}, 'BODY')).toBeNull();
  });
});

// ── Skip for today after repeated wrong answers (issue #554) ──────────────

describe('cardStreakKey', () => {
  it('keys word cards by word id, whatever the mode', () => {
    expect(cardStreakKey({ word_id: 7, mode: 'zh_to_transl' })).toBe('word:7');
    expect(cardStreakKey({ word_id: 7, mode: 'transl_to_zh' })).toBe('word:7');
  });

  it('keys component cards by character', () => {
    expect(cardStreakKey({ card_type: 'component', prompt: '口' })).toBe('component:口');
  });

  it('keys hmm cards by entity type and key', () => {
    expect(cardStreakKey({ card_type: 'hmm', entity_type: 'actor', entity_key: 'b' })).toBe('hmm:actor:b');
  });
});

describe('recordWrongStreak', () => {
  it('counts wrong answers in a row and reaches the skip threshold on the 3rd', () => {
    const s = new Map();
    expect(recordWrongStreak(s, 'word:1', false)).toBe(1);
    expect(recordWrongStreak(s, 'word:1', false)).toBe(2);
    expect(recordWrongStreak(s, 'word:1', false)).toBe(SKIP_AFTER_WRONG);
    expect(recordWrongStreak(s, 'word:1', false)).toBe(4);
  });

  it('a correct answer resets the count', () => {
    const s = new Map();
    recordWrongStreak(s, 'word:1', false);
    recordWrongStreak(s, 'word:1', false);
    expect(recordWrongStreak(s, 'word:1', true)).toBe(0);
    expect(recordWrongStreak(s, 'word:1', false)).toBe(1);
    expect(s.size).toBe(1);
  });

  it('counts each card on its own', () => {
    const s = new Map();
    recordWrongStreak(s, 'word:1', false);
    recordWrongStreak(s, 'word:1', false);
    expect(recordWrongStreak(s, 'word:2', false)).toBe(1);
    expect(recordWrongStreak(s, 'word:1', false)).toBe(3);
  });
});
