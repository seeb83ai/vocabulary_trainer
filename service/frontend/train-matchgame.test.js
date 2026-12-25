import { describe, it, expect } from 'vitest';
import { loadFrontend } from '../../test-helpers/load-frontend.js';

const {
  matchGameOutcome, shortenMatchGameTranslation, pickMatchGameTranslationText,
  matchGameDoneNoteKey,
} = loadFrontend(['i18n.js', 'app.js', 'train-answer.js', 'train-matchgame.js'], [
  'matchGameOutcome', 'shortenMatchGameTranslation', 'pickMatchGameTranslationText',
  'matchGameDoneNoteKey',
]);

// ── Match-game translation shortening (issue #428) ─────────────────────────
// Bsp.:/CL:/ZEW: annotation segments aren't real meanings (see isNoise).

describe('shortenMatchGameTranslation', () => {
  it('leaves a single short meaning untouched', () => {
    expect(shortenMatchGameTranslation('cat')).toBe('cat');
  });

  it('joins two meanings when both are short', () => {
    expect(shortenMatchGameTranslation('near; close')).toBe('near; close');
  });

  it('keeps only the first meaning when the second is long', () => {
    expect(shortenMatchGameTranslation('near; in the immediate vicinity of something')).toBe('near');
  });

  it('drops Bsp./CL/ZEW annotation segments and keeps real meanings', () => {
    const raw = 'nah (Adj); in der Nähe (S); Bsp.: 附近 附近 -- in der Nähe befindlich; in der Nachbarschaft; Bsp.: 靠近些。 靠近些。 -- Komm etw. näher!';
    expect(shortenMatchGameTranslation(raw)).toBe('nah (Adj); in der Nähe (S)');
  });

  it('returns the trimmed text unchanged when there is nothing to split', () => {
    expect(shortenMatchGameTranslation('  benachbart  ')).toBe('benachbart');
  });
});

// ── Match-game noise-entry skipping (issue #429) ────────────────────────────

describe('pickMatchGameTranslationText', () => {
  it('prefers the language listed first in langOrder over key order (issue #507)', () => {
    expect(pickMatchGameTranslationText({ de: ['Turm'], en: ['tower'] }, '塔', ['en', 'de'])).toBe('tower');
  });

  it('still uses a language missing from langOrder when nothing else has a translation', () => {
    expect(pickMatchGameTranslationText({ de: ['Turm'] }, '塔', ['en'])).toBe('Turm');
  });

  it('skips a leading Bsp. example-sentence entry and returns the next real meaning', () => {
    expect(pickMatchGameTranslationText({ de: ['Bsp.: 附近 -- in der Nähe befindlich', 'nah (Adj)'] }, '近'))
      .toBe('nah (Adj)');
  });

  it('skips a leading CL: measure-word entry', () => {
    expect(pickMatchGameTranslationText({ en: ['CL:個|个[ge4]', 'book'] }, '书'))
      .toBe('book');
  });

  it('skips a leading ZEW: measure-word entry', () => {
    expect(pickMatchGameTranslationText({ de: ['ZEW: 個|个[ge4]', 'Buch'] }, '书'))
      .toBe('Buch');
  });

  it('falls back to the zh text when every translation in every language is noise', () => {
    expect(pickMatchGameTranslationText({ de: ['Bsp.: nur ein Beispiel'] }, '近')).toBe('近');
  });

  it('moves on to the next language when the first language has only noise', () => {
    expect(pickMatchGameTranslationText({ en: ['CL:個|个[ge4]'], de: ['nah (Adj)'] }, '近')).toBe('nah (Adj)');
  });

  it('still shortens a long multi-meaning translation after skipping noise entries', () => {
    expect(pickMatchGameTranslationText(
      { de: ['Bsp.: skip me', 'nah (Adj); in der Nähe (S); in der Nachbarschaft; kürzlich (Adj)'] }, '近',
    )).toBe('nah (Adj); in der Nähe (S)');
  });
});

// ── Match-game outcome (issue #215) ────────────────────────────────────────────
// The decision of the right-box click handler in showMatchGame.

describe('matchGameOutcome', () => {
  it('is correct when the right box is the word\'s own translation', () => {
    expect(matchGameOutcome(0, 0, 'können', 'in der Lage sein', ['in der Lage sein', 'können'], new Set())).toBe('correct');
  });

  it('is wrong when the right text is not among the word\'s translations', () => {
    expect(matchGameOutcome(1, 0, 'möglicherweise', 'in der Lage sein', ['in der Lage sein', 'können'], new Set())).toBe('wrong');
  });

  it('is blocked when a shared translation is claimed but its true owner still needs it (issue #215)', () => {
    // 能 (lIdx=0) picks "können", which is 可能's (rightIdx=1) own box — 可能 not yet matched.
    expect(matchGameOutcome(1, 0, 'können', 'in der Lage sein', ['in der Lage sein', 'können'], new Set())).toBe('blocked');
  });

  it('is correct via shared translation once the true owner is already matched', () => {
    // 可能 (rightIdx=1) already matched elsewhere, so 能 (lIdx=0) may safely reuse "können".
    expect(matchGameOutcome(1, 0, 'können', 'in der Lage sein', ['in der Lage sein', 'können'], new Set([1]))).toBe('correct');
  });

  it('swaps boxes when the right box shows exactly the text of the word\'s own box (issue #473)', () => {
    // 帮忙 (lIdx=0) and 帮助 (rightIdx=1) both show "Hilfe": either box is
    // fine for either word, even while 帮助 is not matched yet.
    expect(matchGameOutcome(1, 0, 'Hilfe', 'Hilfe', ['Hilfe'], new Set())).toBe('swap');
  });
});

// ── Match-game done note (progress setting) ────────────────────────────────

describe('matchGameDoneNoteKey', () => {
  it('has no note when matches never change progress', () => {
    expect(matchGameDoneNoteKey('never')).toBeNull();
  });
  it('uses the wrong-only note for "only wrong answers"', () => {
    expect(matchGameDoneNoteKey('wrong_only')).toBe('match.doneNoteWrongOnly');
  });
  it('uses the generic note for "always"', () => {
    expect(matchGameDoneNoteKey('always')).toBe('match.doneNote');
  });
});
