import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';

// ── "Add as correct answer" language picker ───────────────────────────────────
// Mirrors the pure logic in train.js that decides which languages can be
// picked when attributing a wrong answer as a correct translation, and which
// one is pre-selected (issue #156: let the user choose the language, default
// to their primary language).

function buildAddTranslationLangOptions(selectedLangs, primaryLang) {
  const langs = selectedLangs.length > 0 ? selectedLangs : [primaryLang];
  const defaultLang = langs.includes(primaryLang) ? primaryLang : langs[0];
  return { langs, defaultLang };
}

describe('buildAddTranslationLangOptions', () => {
  it('offers both languages when two are selected', () => {
    const { langs } = buildAddTranslationLangOptions(['en', 'de'], 'en');
    expect(langs).toEqual(['en', 'de']);
  });

  it('defaults to the primary language when it is among the selected langs', () => {
    const { defaultLang } = buildAddTranslationLangOptions(['en', 'de'], 'en');
    expect(defaultLang).toBe('en');
  });

  it('defaults to the primary language regardless of selection order', () => {
    const { defaultLang } = buildAddTranslationLangOptions(['de', 'en'], 'en');
    expect(defaultLang).toBe('en');
  });

  it('falls back to the first selected lang when primary lang is not selected', () => {
    const { defaultLang } = buildAddTranslationLangOptions(['de'], 'en');
    expect(defaultLang).toBe('de');
  });

  it('falls back to the primary lang when no langs are selected', () => {
    const { langs, defaultLang } = buildAddTranslationLangOptions([], 'en');
    expect(langs).toEqual(['en']);
    expect(defaultLang).toBe('en');
  });
});

// ── New word input validation ──────────────────────────────────────────────────
// Mirrors the pure helpers added to train.js for the new-word input fields.

function isZhCorrect(inputVal, prompt, traditional = '') {
  if (!inputVal || !inputVal.trim()) return false;
  const norm = normalizeAnswer(inputVal);
  if (expandVariants(prompt).includes(norm)) return true;
  return (traditional || '').split('/').map(s => s.trim()).filter(Boolean).includes(norm);
}

function isTransCorrect(inputVal, translations) {
  if (!inputVal || !inputVal.trim()) return false;
  const norm = normalizeAnswer(inputVal);
  const allTrans = Object.values(translations || {}).flat();
  return allTrans.some(t => expandVariants(t).includes(norm));
}

describe('isZhCorrect', () => {
  it('accepts a traditional form when one is given', () => {
    expect(isZhCorrect('說話', '说话', '說話')).toBe(true);
    expect(isZhCorrect('幹', '干', '乾/幹/干')).toBe(true);
    expect(isZhCorrect('說話', '说话')).toBe(false);
    expect(isZhCorrect('說話', '说话', '')).toBe(false);
  });

  it('returns true for exact match', () => {
    expect(isZhCorrect('你好', '你好')).toBe(true);
  });

  it('trims whitespace from input', () => {
    expect(isZhCorrect('  你好  ', '你好')).toBe(true);
  });

  it('returns false for wrong characters', () => {
    expect(isZhCorrect('再见', '你好')).toBe(false);
  });

  it('returns false for empty input', () => {
    expect(isZhCorrect('', '你好')).toBe(false);
  });

  it('accepts input without a bracketed annotation present in the prompt', () => {
    expect(isZhCorrect('过', '过（动词）')).toBe(true);
  });

  it('still accepts the full form including the bracketed annotation', () => {
    expect(isZhCorrect('过（动词）', '过（动词）')).toBe(true);
  });

  // Issue #343: the new-word-confirmation input never round-trips through the
  // backend — it's checked entirely client-side via this function — so any
  // ellipsis form the backend's normalize() would accept must also be
  // accepted here. Regression: this file's normalizeAnswer only stripped a
  // TRAILING punctuation run, so a mid-string ellipsis like "虽然……但是……"
  // was left untouched and never matched an equivalent "..." or "。。。" typed
  // answer.
  it('accepts an ASCII-dots ellipsis in place of the ideographic ellipsis mid-string', () => {
    expect(isZhCorrect('虽然...但是...', '虽然……但是……')).toBe(true);
  });

  it('accepts a fullwidth-period ellipsis in place of the ideographic ellipsis mid-string', () => {
    expect(isZhCorrect('虽然。。。但是。。。', '虽然……但是……')).toBe(true);
  });

  it('accepts the ideographic ellipsis when the prompt uses ASCII dots', () => {
    expect(isZhCorrect('虽然……但是……', '虽然...但是...')).toBe(true);
  });
});

describe('isTransCorrect', () => {
  it('returns true for exact EN match', () => {
    expect(isTransCorrect('hello', { en: ['hello', 'hi'], de: ['hallo'] })).toBe(true);
  });

  it('returns true for case-insensitive match', () => {
    expect(isTransCorrect('Hello', { en: ['hello'] })).toBe(true);
  });

  it('returns true for match in any language', () => {
    expect(isTransCorrect('hallo', { en: ['hello'], de: ['hallo'] })).toBe(true);
  });

  it('returns false for wrong translation', () => {
    expect(isTransCorrect('goodbye', { en: ['hello', 'hi'] })).toBe(false);
  });

  it('returns false for empty input', () => {
    expect(isTransCorrect('', { en: ['hello'] })).toBe(false);
  });

  it('returns false for whitespace-only input', () => {
    expect(isTransCorrect('   ', { en: ['hello'] })).toBe(false);
  });

  it('matches after trimming whitespace', () => {
    expect(isTransCorrect('  hello  ', { en: ['hello'] })).toBe(true);
  });

  it('accepts input without a bracketed annotation present in the translation', () => {
    expect(isTransCorrect('pass', { en: ['(to) pass'] })).toBe(true);
  });

  it('handles empty translations object', () => {
    expect(isTransCorrect('hello', {})).toBe(false);
  });

  it('handles null/undefined translations', () => {
    expect(isTransCorrect('hello', null)).toBe(false);
    expect(isTransCorrect('hello', undefined)).toBe(false);
  });
});

// ── Merging capped/extra translations for client-side validation ──────────────
// Mirrors the pure helper added to train.js so answer validation (the
// new-word "Got it" gate, the retype-on-wrong gate) keeps accepting
// translations beyond the display cap even though they're shown collapsed
// (issue #431/#432/#433).

function mergeTranslationMaps(a, b) {
  const merged = {};
  for (const lang of new Set([...Object.keys(a || {}), ...Object.keys(b || {})])) {
    merged[lang] = [...(a?.[lang] || []), ...(b?.[lang] || [])];
  }
  return merged;
}

describe('mergeTranslationMaps', () => {
  it('concatenates per-language arrays from both maps', () => {
    expect(mergeTranslationMaps({ en: ['hello'] }, { en: ['hi'] })).toEqual({ en: ['hello', 'hi'] });
  });

  it('includes languages present in only one map', () => {
    expect(mergeTranslationMaps({ en: ['hello'] }, { de: ['hallo'] })).toEqual({ en: ['hello'], de: ['hallo'] });
  });

  it('handles an empty extra map', () => {
    expect(mergeTranslationMaps({ en: ['hello'] }, {})).toEqual({ en: ['hello'] });
  });

  it('handles null/undefined maps', () => {
    expect(mergeTranslationMaps(null, undefined)).toEqual({});
    expect(mergeTranslationMaps({ en: ['hello'] }, null)).toEqual({ en: ['hello'] });
  });

  it('a translation only present in the extra map still validates', () => {
    const merged = mergeTranslationMaps({ en: ['hello'] }, { en: ['hi'] });
    expect(isTransCorrect('hi', merged)).toBe(true);
  });
});

// ── Ordering languages primary-first ───────────────────────────────────────────
// Mirrors the pure helper added to train.js: selectedLangs' own order can
// drift from primary-first after toggling a language off and back on (it
// gets appended at the end), so every translation box reorders it before
// grouping, keeping display order consistent with the primary-first
// language chips regardless of toggle history.

function orderLangsPrimaryFirst(langs, primaryLang, secondaryLang) {
  const priority = [primaryLang, secondaryLang].filter(Boolean);
  const ordered = priority.filter(l => langs.includes(l));
  const rest = langs.filter(l => !ordered.includes(l));
  return [...ordered, ...rest];
}

describe('orderLangsPrimaryFirst', () => {
  it('leaves an already primary-first list unchanged', () => {
    expect(orderLangsPrimaryFirst(['de', 'en'], 'de', 'en')).toEqual(['de', 'en']);
  });

  it('reorders a stale (toggle-drifted) selection to primary-first', () => {
    expect(orderLangsPrimaryFirst(['en', 'de'], 'de', 'en')).toEqual(['de', 'en']);
  });

  it('handles a single selected language', () => {
    expect(orderLangsPrimaryFirst(['en'], 'de', 'en')).toEqual(['en']);
  });

  it('appends languages beyond primary/secondary at the end', () => {
    expect(orderLangsPrimaryFirst(['fr', 'en', 'de'], 'de', 'en')).toEqual(['de', 'en', 'fr']);
  });

  it('handles no secondary language configured', () => {
    expect(orderLangsPrimaryFirst(['en', 'de'], 'de', '')).toEqual(['de', 'en']);
  });
});

// ── Grouping capped translations by language for display ──────────────────────
// Mirrors the pure helper added to train.js so every translation box (new-word
// introduction, question hint, correct/wrong result, mismatch "belongs to")
// shows the first selected language's translations, then the second's — never
// interleaved — with the same grouping applied to the collapsed "More info"
// list (issue #431/#432/#433 follow-up).

function isNoise(text) {
  return /^(CL:|Bsp\.:|ZEW:)/.test(text);
}

// Mirrors train-answer.js. stripHanziParts removes the parts of a gloss that contain Chinese
// characters: a part in parentheses, or a hanzi run with its traditional form
// and pinyin ("為什麼|为什么[wei4 shen2 me5]"). Mirrors stripHanziParts in
// service/handlers/quiz.go (issue #679).
function stripHanziParts(text) {
  return text
    .replace(/\s*[(（][^()（）]*\p{Script=Han}[^()（）]*[)）]/gu, '')
    .replace(/\p{Script=Han}+(?:\|\p{Script=Han}+)*(?:\[[^\]]*\])?/gu, '')
    .replace(/\s+/g, ' ')
    .replace(/^[ ,;:|，；：]+|[ ,;:|，；：]+$/g, '');
}

function groupTranslationsByLang(translations, extraTranslations, langs, excludeText, dropNoise = false) {
  const shown = [];
  const collapsed = [];
  // Hanzi in a gloss would show the zh answer too (issue #679).
  const hideHanzi = list => dropNoise
    ? list.map(stripHanziParts).filter(txt => txt && txt !== excludeText)
    : list;
  for (const lang of langs) {
    const texts = ((translations || {})[lang] || []).filter(txt => txt !== excludeText);
    const extra = ((extraTranslations || {})[lang] || []).filter(txt => txt !== excludeText);
    const clean = dedupeTranslations(hideHanzi(texts.filter(txt => !isNoise(txt))).map(stripPosTag));
    shown.push(...clean);
    if (dropNoise) {
      collapsed.push(...hideHanzi(extra.filter(txt => !isNoise(txt))));
    } else {
      collapsed.push(...texts.filter(isNoise), ...extra);
    }
  }
  return { shown, collapsed };
}

describe('groupTranslationsByLang', () => {
  it('orders shown translations by language, first language first', () => {
    const { shown } = groupTranslationsByLang(
      { en: ['hello', 'hi'], de: ['hallo'] }, {}, ['en', 'de']
    );
    expect(shown).toEqual(['hello', 'hi', 'hallo']);
  });

  it('flips order when the language list is flipped (second language first)', () => {
    const { shown } = groupTranslationsByLang(
      { en: ['hello', 'hi'], de: ['hallo'] }, {}, ['de', 'en']
    );
    expect(shown).toEqual(['hallo', 'hello', 'hi']);
  });

  it('groups the collapsed list by language too, not interleaved', () => {
    const { collapsed } = groupTranslationsByLang(
      {}, { en: ['rare-en-1', 'rare-en-2'], de: ['rare-de-1'] }, ['en', 'de']
    );
    expect(collapsed).toEqual(['rare-en-1', 'rare-en-2', 'rare-de-1']);
  });

  it('moves a noise annotation from shown to collapsed, in its own language slot', () => {
    const { shown, collapsed } = groupTranslationsByLang(
      { en: ['hello', 'CL:个'], de: ['hallo'] }, {}, ['en', 'de']
    );
    expect(shown).toEqual(['hello', 'hallo']);
    expect(collapsed).toEqual(['CL:个']);
  });

  it('excludes a given text (e.g. the transl_to_zh prompt) from both lists', () => {
    const { shown, collapsed } = groupTranslationsByLang(
      { en: ['hello', 'hi'] }, { en: ['hi-extra'] }, ['en'], 'hi'
    );
    expect(shown).toEqual(['hello']);
    expect(collapsed).toEqual(['hi-extra']);
  });

  it('skips languages missing from either map without erroring', () => {
    const { shown, collapsed } = groupTranslationsByLang(
      { en: ['hello'] }, {}, ['en', 'de']
    );
    expect(shown).toEqual(['hello']);
    expect(collapsed).toEqual([]);
  });

  it('handles null/undefined maps', () => {
    expect(groupTranslationsByLang(null, undefined, ['en'])).toEqual({ shown: [], collapsed: [] });
  });

  it('drops noise annotations entirely when dropNoise is set, keeping overflow translations', () => {
    const { shown, collapsed } = groupTranslationsByLang(
      { en: ['hello', 'Bsp.: 你好吗？'] }, { en: ['hi-extra'] }, ['en'], undefined, true
    );
    expect(shown).toEqual(['hello']);
    expect(collapsed).toEqual(['hi-extra']);
  });

  it('drops a noise annotation found in the overflow list too when dropNoise is set', () => {
    const { collapsed } = groupTranslationsByLang(
      { en: ['hello'] }, { en: ['hi-extra', 'Bsp.: 你好吗？'] }, ['en'], undefined, true
    );
    expect(collapsed).toEqual(['hi-extra']);
  });

  // Issue #679: on a card that asks for the Chinese, a gloss with hanzi must
  // not show the answer.
  it('removes the hanzi parts when dropNoise is set and leaves out the prompt', () => {
    const { shown, collapsed } = groupTranslationsByLang(
      { de: ['warum (Adv)', 'warum (siehe 为什么)', 'wieso, 怎么'] }, { de: ['为什么'] }, ['de'], 'warum (Adv)', true
    );
    expect(shown).toEqual(['warum', 'wieso']);
    expect(collapsed).toEqual([]);
  });

  it('leaves out a gloss that is the prompt after the hanzi parts are removed', () => {
    const { shown } = groupTranslationsByLang(
      { en: ['why (see 为什么)', 'how come'] }, {}, ['en'], 'why', true
    );
    expect(shown).toEqual(['how come']);
  });

  it('keeps the hanzi when dropNoise is not set', () => {
    const { shown } = groupTranslationsByLang({ de: ['warum (siehe 为什么)'] }, {}, ['de']);
    expect(shown).toEqual(['warum (siehe 为什么)']);
  });
});

// ── stripHanziParts (issue #679) ──────────────────────────────────────────────
// Mirrors train-answer.js and stripHanziParts in service/handlers/quiz.go.
describe('stripHanziParts', () => {
  it('removes a part in parentheses with hanzi', () => {
    expect(stripHanziParts('warum (siehe 为什么)')).toBe('warum');
    expect(stripHanziParts('warum（siehe 为什么）')).toBe('warum');
  });
  it('removes hanzi with the traditional form and pinyin', () => {
    expect(stripHanziParts('see 為什麼|为什么[wei4 shen2 me5]')).toBe('see');
    expect(stripHanziParts('how come, 怎么')).toBe('how come');
  });
  it('keeps a gloss without hanzi and returns "" for only hanzi', () => {
    expect(stripHanziParts('why (adv)')).toBe('why (adv)');
    expect(stripHanziParts('为什么')).toBe('');
  });
});

// ── Retype-on-wrong gate ─────────────────────────────────────────────────────
// Mirrors the pure helper added to train.js that decides whether the retype
// gate shown after a wrong answer is satisfied (reuses isZhCorrect/isTransCorrect,
// the same helpers the new-word introduction screen uses).

function wrongRetypeSatisfied(zhVal, transVal, correctZh, translations, requireZh = true, requireTrans = true) {
  if (requireZh && !isZhCorrect(zhVal, correctZh)) return false;
  if (requireTrans && !isTransCorrect(transVal, translations)) return false;
  return true;
}

describe('wrongRetypeSatisfied', () => {
  it('returns true when both the Chinese word and translation are typed correctly', () => {
    expect(wrongRetypeSatisfied('你好', 'hello', '你好', { en: ['hello', 'hi'] })).toBe(true);
  });

  it('returns false when only the Chinese word is correct', () => {
    expect(wrongRetypeSatisfied('你好', 'nope', '你好', { en: ['hello'] })).toBe(false);
  });

  it('returns false when only the translation is correct', () => {
    expect(wrongRetypeSatisfied('错', 'hello', '你好', { en: ['hello'] })).toBe(false);
  });

  it('returns false when both are wrong', () => {
    expect(wrongRetypeSatisfied('错', 'nope', '你好', { en: ['hello'] })).toBe(false);
  });

  // Regression test for issue #348: a correct zh word with a parenthesised
  // part-of-speech annotation must satisfy the gate the same way its
  // checkmark indicates correctness — retyping just the bare word/translation
  // is enough, the annotation is optional (mirrors expandVariants/isZhCorrect).
  it('returns true for a word with a parenthesised annotation when the bare word is retyped', () => {
    expect(wrongRetypeSatisfied('花', 'ausgeben', '花（动词）', { en: ['spend'], de: ['ausgeben'] })).toBe(true);
  });

  it('ignores the Chinese field when requireZh is false', () => {
    expect(wrongRetypeSatisfied('anything', 'hello', '你好', { en: ['hello'] }, false, true)).toBe(true);
  });

  it('ignores the translation field when requireTrans is false', () => {
    expect(wrongRetypeSatisfied('你好', 'anything', '你好', { en: ['hello'] }, true, false)).toBe(true);
  });
});

// ── wrongRetypeFieldsForCard ─────────────────────────────────────────────────
// Mirrors the pure helper that decides which field(s) the retype gate should
// require, given the user's wrong_answer_retry_mode setting and the direction
// the current card actually tested (issue #346): "both" always requires both
// fields; "matched" (or any other/default value) requires only the field(s)
// that direction tested — the Chinese word for transl_to_zh cards, the
// translation for every other (zh_to_transl-family) card mode.

function wrongRetypeFieldsForCard(retryMode, cardMode) {
  if (retryMode === 'both') return { requireZh: true, requireTrans: true };
  if (cardMode === 'transl_to_zh' || cardMode === 'voice_to_zh') return { requireZh: true, requireTrans: false };
  return { requireZh: false, requireTrans: true };
}

describe('wrongRetypeFieldsForCard', () => {
  it('requires both fields in "both" mode regardless of card direction', () => {
    expect(wrongRetypeFieldsForCard('both', 'transl_to_zh')).toEqual({ requireZh: true, requireTrans: true });
    expect(wrongRetypeFieldsForCard('both', 'zh_to_transl')).toEqual({ requireZh: true, requireTrans: true });
  });

  it('requires only the Chinese word in "matched" mode for a transl_to_zh card', () => {
    expect(wrongRetypeFieldsForCard('matched', 'transl_to_zh')).toEqual({ requireZh: true, requireTrans: false });
  });

  it('requires only the Chinese word in "matched" mode for a voice_to_zh card (issue #571)', () => {
    expect(wrongRetypeFieldsForCard('matched', 'voice_to_zh')).toEqual({ requireZh: true, requireTrans: false });
  });

  it('requires only the translation in "matched" mode for a zh_to_transl-family card', () => {
    expect(wrongRetypeFieldsForCard('matched', 'zh_to_transl')).toEqual({ requireZh: false, requireTrans: true });
    expect(wrongRetypeFieldsForCard('matched', 'zh_pinyin_to_transl')).toEqual({ requireZh: false, requireTrans: true });
    expect(wrongRetypeFieldsForCard('matched', 'zh_to_transl_no_sound')).toEqual({ requireZh: false, requireTrans: true });
    expect(wrongRetypeFieldsForCard('matched', 'voice_to_transl')).toEqual({ requireZh: false, requireTrans: true });
  });
});

// ── wordModeLabel ────────────────────────────────────────────────────────────
// Mirrors the reciprocal of component.modeLabelAlsoWord: a word card whose
// character is also tracked as a component gets a suffix appended to its
// mode label (e.g. "To Chinese · Also a Component").

function wordModeLabel(baseLabel, isAlsoComponent, suffix) {
  return isAlsoComponent ? `${baseLabel} · ${suffix}` : baseLabel;
}

describe('wordModeLabel', () => {
  it('returns the base label unchanged when not also a component', () => {
    expect(wordModeLabel('To Chinese', false, 'Also a Component')).toBe('To Chinese');
  });

  it('appends the suffix when also a component', () => {
    expect(wordModeLabel('To Chinese', true, 'Also a Component')).toBe('To Chinese · Also a Component');
  });
});

// ── levenshtein distance ───────────────────────────────────────────────────────
// Standard DP edit-distance; inlined per project convention (tests are self-contained).

function levenshtein(a, b) {
  const m = a.length, n = b.length;
  const dp = Array.from({ length: m + 1 }, (_, i) =>
    Array.from({ length: n + 1 }, (_, j) => i === 0 ? j : j === 0 ? i : 0)
  );
  for (let i = 1; i <= m; i++) {
    for (let j = 1; j <= n; j++) {
      if (a[i - 1] === b[j - 1]) {
        dp[i][j] = dp[i - 1][j - 1];
      } else {
        dp[i][j] = 1 + Math.min(dp[i - 1][j - 1], dp[i - 1][j], dp[i][j - 1]);
      }
    }
  }
  return dp[m][n];
}

describe('levenshtein', () => {
  it('returns 1 for a single deletion', () => {
    expect(levenshtein('hello', 'helo')).toBe(1);
  });

  it('returns 4 for unrelated short words', () => {
    expect(levenshtein('hello', 'world')).toBe(4);
  });

  it('returns 1 for empty vs single char', () => {
    expect(levenshtein('', 'a')).toBe(1);
  });

  it('returns 0 for identical strings', () => {
    expect(levenshtein('abc', 'abc')).toBe(0);
  });

  it('returns 1 for a single substitution', () => {
    expect(levenshtein('cat', 'bat')).toBe(1);
  });

  it('returns 1 for a single insertion', () => {
    expect(levenshtein('helo', 'hello')).toBe(1);
  });
});

// ── shouldShowAcceptBtn ────────────────────────────────────────────────────────
// Shared typo-tolerance helper; inlined per project convention.

function levenshteinForAccept(a, b) {
  const m = a.length, n = b.length;
  const dp = Array.from({ length: m + 1 }, (_, i) =>
    Array.from({ length: n + 1 }, (_, j) => i === 0 ? j : j === 0 ? i : 0)
  );
  for (let i = 1; i <= m; i++) {
    for (let j = 1; j <= n; j++) {
      if (a[i - 1] === b[j - 1]) {
        dp[i][j] = dp[i - 1][j - 1];
      } else {
        dp[i][j] = 1 + Math.min(dp[i - 1][j - 1], dp[i - 1][j], dp[i][j - 1]);
      }
    }
  }
  return dp[m][n];
}

function shouldShowAcceptBtn(answer, normCorrects, mode) {
  if (!answer || answer.trim() === '') return false;
  if (mode === 'always') return true;
  if (mode === 'typo') return normCorrects.some(c => levenshteinForAccept(answer.toLowerCase().trim(), c.toLowerCase().trim()) === 1);
  return false;
}

describe('shouldShowAcceptBtn', () => {
  it('returns false when mode is never', () => {
    expect(shouldShowAcceptBtn('helo', ['hello'], 'never')).toBe(false);
  });

  it('returns true when mode is always and answer is non-empty', () => {
    expect(shouldShowAcceptBtn('anything', ['hello'], 'always')).toBe(true);
  });

  it('returns false when mode is always but answer is empty', () => {
    expect(shouldShowAcceptBtn('', ['hello'], 'always')).toBe(false);
  });

  it('returns true when mode is typo and distance is 1', () => {
    expect(shouldShowAcceptBtn('helo', ['hello'], 'typo')).toBe(true);
  });

  it('returns false when mode is typo and distance is 2', () => {
    expect(shouldShowAcceptBtn('helo', ['hellox'], 'typo')).toBe(false);
  });

  it('returns true when mode is typo and one of multiple corrects matches within 1', () => {
    expect(shouldShowAcceptBtn('wman', ['man', 'woman'], 'typo')).toBe(true);
  });

  it('returns false when mode is typo but answer is empty', () => {
    expect(shouldShowAcceptBtn('', ['hello'], 'typo')).toBe(false);
  });

  it('compares case-insensitively (pre-normalised input)', () => {
    expect(shouldShowAcceptBtn('helo', ['Hello'], 'typo')).toBe(true);
  });
});

// ── normalizeAnswer / stripParens / expandVariants / shouldShowAcceptTypo ──────
// New helpers and the quiz-mode-aware typo gate; inlined per project convention.

const FULLWIDTH_TO_HALFWIDTH = {
  '？': '?', '！': '!', '，': ',', '。': '.', '：': ':', '；': ';',
};

function normalizeAnswer(s) {
  s = s.toLowerCase().trim();
  s = s.replace(/[？！，。：；]/g, ch => FULLWIDTH_TO_HALFWIDTH[ch]);
  // Mirrors service/sm2/sm2.go's reDotsRun (issue #343): collapse any run of
  // halfwidth periods and/or ideographic ellipsis characters (U+2026),
  // anywhere in the string, into a single space.
  s = s.replace(/[.…]+/g, ' ');
  s = s.replace(/[\p{P}\p{S}\s]+$/u, '');
  return s.trim().split(/\s+/).join(' ');
}

function stripParens(s) {
  let prev;
  do {
    prev = s;
    s = s.replace(/\s*[(（][^()（）]*[)）]\s*/g, ' ').trim();
  } while (s !== prev);
  return s;
}

function expandVariants(a) {
  const seen = new Set();
  const add = s => { const n = normalizeAnswer(s); if (n) seen.add(n); };
  add(a);
  const noParens = stripParens(a);
  add(noParens);
  for (const base of [a, noParens]) {
    for (const part of base.split(/[/,]/)) {
      add(part);
      add(stripParens(part));
    }
  }
  return [...seen];
}

function shouldShowAcceptTypo(answer, result, mode, cardMode) {
  if (!answer || answer.trim() === '') return false;
  if (mode === 'always') return true;
  if (mode !== 'typo') return false;
  if (cardMode === 'transl_to_zh' || cardMode === 'voice_to_zh') {
    if (result.user_answer_pinyin && result.pinyin) {
      return levenshtein(result.user_answer_pinyin.toLowerCase().trim(),
                         result.pinyin.toLowerCase().trim()) <= 1;
    }
    // Pinyin unavailable (typed word not in vocab): fall back to character comparison.
    const norm = normalizeAnswer(answer);
    const variants = (result.correct_answers || []).flatMap(expandVariants);
    return variants.some(c => levenshtein(norm, c) === 1);
  }
  const norm = normalizeAnswer(answer);
  const variants = (result.correct_answers || []).flatMap(expandVariants);
  return variants.some(c => levenshtein(norm, c) === 1);
}

describe('normalizeAnswer', () => {
  it('lowercases and trims whitespace', () => {
    expect(normalizeAnswer('  Hello  ')).toBe('hello');
  });
  it('strips trailing period', () => {
    expect(normalizeAnswer('hello.')).toBe('hello');
  });
  it('strips trailing closing paren', () => {
    // Only the trailing ) is stripped; inner content stays
    expect(normalizeAnswer('morning (5am to 9 am)')).toBe('morning (5am to 9 am');
  });
  it('leaves internal content intact', () => {
    expect(normalizeAnswer('good morning')).toBe('good morning');
  });
});

describe('stripParens', () => {
  it('removes a parenthesised segment', () => {
    expect(stripParens('Morgen (5 Uhr bis 9 Uhr)')).toBe('Morgen');
  });
  it('removes multiple parenthesised segments', () => {
    expect(stripParens('a (b) and (c)')).toBe('a and');
  });
  it('is a no-op when no parens present', () => {
    expect(stripParens('hello')).toBe('hello');
  });
  it('handles nested parens iteratively', () => {
    expect(stripParens('a (b (c))')).toBe('a');
  });
  it('removes a fullwidth-parenthesised segment', () => {
    expect(stripParens('过（动词）')).toBe('过');
  });
});

describe('expandVariants', () => {
  it('returns the normalized plain form', () => {
    expect(expandVariants('Hello')).toContain('hello');
  });
  it('includes the paren-stripped form', () => {
    expect(expandVariants('Morgen (5 Uhr bis 9 Uhr)')).toContain('morgen');
  });
  it('includes the fullwidth-paren-stripped form', () => {
    expect(expandVariants('过（动词）')).toContain('过');
  });
  it('splits on slash', () => {
    const vs = expandVariants('hi/hello');
    expect(vs).toContain('hi');
    expect(vs).toContain('hello');
  });
  it('combines paren stripping and slash splitting', () => {
    const vs = expandVariants('good morning (greeting)/morning');
    expect(vs).toContain('good morning');
    expect(vs).toContain('morning');
  });
  it('splits on comma', () => {
    // Regression for #189: "topic, item" stored as one translation must
    // accept "item" on its own, mirroring the backend expandVariants fix.
    const vs = expandVariants('topic, item');
    expect(vs).toContain('topic');
    expect(vs).toContain('item');
  });
});

describe('shouldShowAcceptTypo', () => {
  // ── mode gate ──────────────────────────────────────────────────────────────
  it('returns false for empty answer regardless of mode', () => {
    expect(shouldShowAcceptTypo('', { correct_answers: ['hello'] }, 'typo', 'zh_to_transl')).toBe(false);
    expect(shouldShowAcceptTypo('  ', { pinyin: 'nǐ hǎo', user_answer_pinyin: 'nǐ hǎo' }, 'typo', 'transl_to_zh')).toBe(false);
  });
  it('returns true for any non-empty answer when mode is always', () => {
    expect(shouldShowAcceptTypo('anything', { correct_answers: ['hello'] }, 'always', 'zh_to_transl')).toBe(true);
  });
  it('returns false when mode is never', () => {
    expect(shouldShowAcceptTypo('helo', { correct_answers: ['hello'] }, 'never', 'zh_to_transl')).toBe(false);
  });

  // ── zh_to_transl: string comparison with variant expansion ─────────────────
  it('zh_to_transl: true when answer is 1 char off from a correct variant', () => {
    expect(shouldShowAcceptTypo('helo', { correct_answers: ['hello'] }, 'typo', 'zh_to_transl')).toBe(true);
  });
  it('zh_to_transl: true when correct answer has parenthetical suffix — Mirgen / Morgen case', () => {
    expect(shouldShowAcceptTypo('Mirgen', {
      correct_answers: ['morning', 'Morgen (5 Uhr bis 9 Uhr)', 'morning (5am to 9 am)'],
    }, 'typo', 'zh_to_transl')).toBe(true);
  });
  it('zh_to_transl: true when correct answer has slash alternatives', () => {
    expect(shouldShowAcceptTypo('helo', { correct_answers: ['hi/hello'] }, 'typo', 'zh_to_transl')).toBe(true);
  });
  it('zh_to_transl: false when stripped variants are all more than 1 away', () => {
    expect(shouldShowAcceptTypo('xyz', {
      correct_answers: ['morning (5am to 9 am)', 'Morgen (5 Uhr bis 9 Uhr)'],
    }, 'typo', 'zh_to_transl')).toBe(false);
  });

  // ── transl_to_zh: pinyin comparison ────────────────────────────────────────
  it('transl_to_zh: true when pinyin differs by 1 char — tone slip (书 shū vs 数 shù)', () => {
    // 看书 kàn shū vs 看数 kàn shù — only the tone mark on the last vowel differs
    expect(shouldShowAcceptTypo('看数', {
      pinyin: 'kàn shū',
      user_answer_pinyin: 'kàn shù',
    }, 'typo', 'transl_to_zh')).toBe(true);
  });
  it('transl_to_zh: true when pinyins are identical (homophones)', () => {
    expect(shouldShowAcceptTypo('你好', {
      pinyin: 'nǐ hǎo',
      user_answer_pinyin: 'nǐ hǎo',
    }, 'typo', 'transl_to_zh')).toBe(true);
  });
  it('transl_to_zh: false when pinyins differ by more than 1 char', () => {
    expect(shouldShowAcceptTypo('大', {
      pinyin: 'rén',
      user_answer_pinyin: 'dà',
    }, 'typo', 'transl_to_zh')).toBe(false);
  });
  it('transl_to_zh: true via character fallback when pinyin absent — 看数 vs 看书 (1 char diff)', () => {
    // 看数 is not in vocab so user_answer_pinyin is null; fall back to raw character levenshtein
    expect(shouldShowAcceptTypo('看数', {
      correct_answers: ['看书'],
      pinyin: 'kàn shū',
      user_answer_pinyin: null,
    }, 'typo', 'transl_to_zh')).toBe(true);
  });
  it('transl_to_zh: false via character fallback when characters are far apart and pinyin absent', () => {
    expect(shouldShowAcceptTypo('完全不同', {
      correct_answers: ['看书'],
      pinyin: 'kàn shū',
      user_answer_pinyin: null,
    }, 'typo', 'transl_to_zh')).toBe(false);
  });
  it('transl_to_zh: false when correct pinyin is absent', () => {
    expect(shouldShowAcceptTypo('看数', {
      pinyin: null,
      user_answer_pinyin: 'kàn shù',
    }, 'typo', 'transl_to_zh')).toBe(false);
  });
});

// ── splitComponentDefs ─────────────────────────────────────────────────────────
// Mirrors the `,`/`;` splitting that CheckComponentAnswer does on the backend.

function splitComponentDefs(correctAnswersObj) {
  return Object.values(correctAnswersObj || {})
    .flatMap(def => def.split(/[,;]/))
    .map(s => s.toLowerCase().trim())
    .filter(s => s.length > 0);
}

describe('splitComponentDefs', () => {
  it('splits a single-lang definition on commas', () => {
    expect(splitComponentDefs({ en: 'son, child' })).toEqual(expect.arrayContaining(['son', 'child']));
  });

  it('splits on semicolons', () => {
    expect(splitComponentDefs({ en: 'son; child' })).toEqual(expect.arrayContaining(['son', 'child']));
  });

  it('combines alternatives from multiple languages', () => {
    const result = splitComponentDefs({ en: 'son, child', de: 'Sohn, Kind' });
    expect(result).toEqual(expect.arrayContaining(['son', 'child', 'sohn', 'kind']));
  });

  it('trims whitespace and lowercases', () => {
    const result = splitComponentDefs({ en: ' Kind ' });
    expect(result).toContain('kind');
  });

  it('filters out empty strings', () => {
    const result = splitComponentDefs({ en: ',,' });
    expect(result.every(s => s.length > 0)).toBe(true);
  });

  it('returns empty array for empty input', () => {
    expect(splitComponentDefs({})).toEqual([]);
  });

  // Issue #550: the retype gate on component results checks the retyped
  // meaning against { meanings: splitComponentDefs(correct_answers) }.
  it('lets the retype gate accept any one meaning of a component', () => {
    const translations = { meanings: splitComponentDefs({ de: 'Baum; Holz, Schnittholz', en: 'tree' }) };
    expect(wrongRetypeSatisfied('', 'Holz', '木', translations, false, true)).toBe(true);
    expect(wrongRetypeSatisfied('', 'Tree', '木', translations, false, true)).toBe(true);
    expect(wrongRetypeSatisfied('', 'Baum; Holz', '木', translations, false, true)).toBe(false);
    expect(wrongRetypeSatisfied('', 'Wurzel', '木', translations, false, true)).toBe(false);
  });
});

// ── stripPosTag / dedupeTranslations ────────────────────────────────────────
// Mirrors the display-cleanup helpers in train-answer.js (issue #439): hide
// short HanDeDict/CEDICT part-of-speech tags like "(S)"/"(V)" and collapse
// duplicate glosses within a single language's translation list.

function stripPosTag(text) {
  return text.replace(/\s*\([^()]{1,4}\)\s*$/, '').trim();
}

function dedupeTranslations(texts) {
  const seen = new Set();
  const result = [];
  for (const text of texts) {
    const key = text.toLowerCase();
    if (seen.has(key)) continue;
    seen.add(key);
    result.push(text);
  }
  return result;
}

describe('stripPosTag', () => {
  it('strips a trailing 1-character POS tag', () => {
    expect(stripPosTag('führen, verwalten (V)')).toBe('führen, verwalten');
  });

  it('strips a trailing short POS tag', () => {
    expect(stripPosTag('Manager (S)')).toBe('Manager');
  });

  it('leaves a longer trailing parenthetical untouched', () => {
    expect(stripPosTag('Manager (business context)')).toBe('Manager (business context)');
  });

  it('leaves text without a trailing bracket untouched', () => {
    expect(stripPosTag('Manager')).toBe('Manager');
  });

  it('only strips a bracket at the end, not one in the middle', () => {
    expect(stripPosTag('to (re)start')).toBe('to (re)start');
  });
});

describe('dedupeTranslations', () => {
  it('removes an exact duplicate', () => {
    expect(dedupeTranslations(['Manager', 'Manager'])).toEqual(['Manager']);
  });

  it('removes a case-insensitive duplicate, keeping the first occurrence', () => {
    expect(dedupeTranslations(['Manager', 'manager'])).toEqual(['Manager']);
  });

  it('keeps distinct entries and their order', () => {
    expect(dedupeTranslations(['Manager', 'Director'])).toEqual(['Manager', 'Director']);
  });

  it('handles duplicates that only match after POS-tag stripping', () => {
    const stripped = ['Manager (S)', 'Manager', 'führen, verwalten (V)'].map(stripPosTag);
    expect(dedupeTranslations(stripped)).toEqual(['Manager', 'führen, verwalten']);
  });
});

// ── Redesign "More info" helpers ─────────────────────────────────────────────
// Inlined from train-answer.js (numberedPinyinToMarks, splitMoreInfo,
// markTypedMeaning).
// numberedPinyinToMarks turns CEDICT-style numbered pinyin ("ge4",
// "zhi1 dao5", "lu:4") into tone-mark pinyin for display. Syllables without
// a tone digit pass through unchanged.
const PINYIN_TONE_MARKS = {
  a: 'āáǎà', e: 'ēéěè', i: 'īíǐì', o: 'ōóǒò', u: 'ūúǔù', ü: 'ǖǘǚǜ',
};
function numberedPinyinToMarks(s) {
  return String(s || '').replace(/([a-zü:]+)([1-5])/gi, (_, syl, tone) => {
    let base = syl.replace(/u:|v/gi, 'ü');
    const n = parseInt(tone, 10);
    if (n === 5) return base;
    const lower = base.toLowerCase();
    // Tone-mark rule: a/e take the mark; in "ou" the o does; otherwise the
    // last vowel does.
    let idx = lower.search(/[ae]/);
    if (idx < 0) idx = lower.indexOf('ou');
    if (idx < 0) {
      for (let i = lower.length - 1; i >= 0; i--) {
        if ('iouü'.includes(lower[i])) { idx = i; break; }
      }
    }
    if (idx < 0) return base;
    const v = lower[idx];
    const marked = PINYIN_TONE_MARKS[v][n - 1];
    return base.slice(0, idx) + marked + base.slice(idx + 1);
  });
}

// parseMeasureWord reads one "個|个[ge4]" / "位[wei4]" / "個 个 [ge4]" entry.
function parseMeasureWord(part) {
  const m = String(part).trim().match(/^(.*?)\s*(?:\[([^\]]*)\])?$/);
  if (!m || !m[1]) return null;
  const forms = m[1].split(/[|\s]+/).filter(Boolean);
  if (!forms.length) return null;
  return { zh: forms[forms.length - 1], py: numberedPinyinToMarks(m[2] || '') };
}

// splitMoreInfo sorts the collapsed "More info" texts of a word (see
// groupTranslationsByLang) into labelled blocks: extra meanings, measure
// words (CEDICT "CL:", HanDeDict "ZEW:") and example sentences ("Bsp.:").
function splitMoreInfo(texts) {
  const meanings = [];
  const measureWords = [];
  const examples = [];
  for (const raw of texts || []) {
    const text = String(raw).trim();
    if (/^CL:/.test(text)) {
      for (const part of text.replace(/^CL:\s*/, '').split(',')) {
        const mw = parseMeasureWord(part);
        if (mw) measureWords.push(mw);
      }
    } else if (/^ZEW:/.test(text)) {
      for (const part of text.replace(/^ZEW:\s*/, '').split(/[,;]/)) {
        const mw = parseMeasureWord(part);
        if (mw) measureWords.push(mw);
      }
    } else if (/^Bsp\.:/.test(text)) {
      const [zhPart, ...rest] = text.replace(/^Bsp\.:\s*/, '').split(/\s+--\s+/);
      const tokens = zhPart.trim().split(/\s+/);
      // HanDeDict repeats the sentence as "traditional simplified".
      const zh = tokens.length === 2 ? tokens[1] : zhPart.trim();
      examples.push({ zh, tr: rest.join(' -- ').trim() });
    } else if (text) {
      meanings.push(text);
    }
  }
  return { meanings, measureWords, examples };
}

// markTypedMeaning flags which of a word's meanings the user typed — the
// mix-up screen highlights it in the other word's meaning list.
function markTypedMeaning(meanings, typed) {
  const want = new Set(expandVariants(typed || ''));
  return (meanings || []).map(text => ({
    text,
    typed: want.size > 0 && expandVariants(text).some(v => want.has(v)),
  }));
}


describe('numberedPinyinToMarks', () => {
  it('converts tone numbers to marks on the right vowel', () => {
    expect(numberedPinyinToMarks('ge4')).toBe('gè');
    expect(numberedPinyinToMarks('wei4')).toBe('wèi');
    expect(numberedPinyinToMarks('hao3')).toBe('hǎo');
    expect(numberedPinyinToMarks('liu2')).toBe('liú');
    expect(numberedPinyinToMarks('lu:4')).toBe('lǜ');
    expect(numberedPinyinToMarks('zhi1 dao5')).toBe('zhī dao');
  });

  it('leaves text without tone numbers unchanged', () => {
    expect(numberedPinyinToMarks('nǐ hǎo')).toBe('nǐ hǎo');
    expect(numberedPinyinToMarks('')).toBe('');
  });
});

describe('splitMoreInfo', () => {
  it('sorts collapsed texts into meanings, measure words and examples', () => {
    const r = splitMoreInfo([
      'companion',
      'CL:個|个[ge4],位[wei4]',
      'Bsp.: 新来的客人 -- newly arrived guest',
    ]);
    expect(r.meanings).toEqual(['companion']);
    expect(r.measureWords).toEqual([{ zh: '个', py: 'gè' }, { zh: '位', py: 'wèi' }]);
    expect(r.examples).toEqual([{ zh: '新来的客人', tr: 'newly arrived guest' }]);
  });

  it('keeps the simplified form of a traditional/simplified example pair', () => {
    const r = splitMoreInfo(['Bsp.: 附近 附近 -- in der Nähe']);
    expect(r.examples).toEqual([{ zh: '附近', tr: 'in der Nähe' }]);
  });

  it('parses German ZEW: measure words', () => {
    const r = splitMoreInfo(['ZEW: 個 个 [ge4]']);
    expect(r.measureWords).toEqual([{ zh: '个', py: 'gè' }]);
  });

  it('keeps an example without translation', () => {
    const r = splitMoreInfo(['Bsp.: 我认识他。']);
    expect(r.examples).toEqual([{ zh: '我认识他。', tr: '' }]);
  });

  it('returns empty lists for no input', () => {
    expect(splitMoreInfo(undefined)).toEqual({ meanings: [], measureWords: [], examples: [] });
  });
});

describe('markTypedMeaning', () => {
  it('flags the meaning that matches the typed answer', () => {
    expect(markTypedMeaning(['hello', 'hi'], ' Hello ')).toEqual([
      { text: 'hello', typed: true },
      { text: 'hi', typed: false },
    ]);
  });

  it('matches parenthesised and slash variants', () => {
    expect(markTypedMeaning(['to know (sb)', 'to recognize'], 'to know').map(m => m.typed)).toEqual([true, false]);
  });

  it('flags nothing when no meaning matches', () => {
    expect(markTypedMeaning(['bye'], 'hello').some(m => m.typed)).toBe(false);
  });
});

// ── numberedMeaningRows (new-word card) ──────────────────────────────────────
// numberedMeaningRows builds the new-word card's numbered meaning list: row i
// pairs the i-th meaning of each language ("year · Jahr"). Rows beyond `cap`,
// noise annotations and capped-out extras go to `rest` for the folded line.
function numberedMeaningRows(translations, extra, langs, cap) {
  const clean = {};
  const rest = [];
  for (const lang of langs) {
    const texts = (translations || {})[lang] || [];
    clean[lang] = dedupeTranslations(texts.filter(x => !isNoise(x)).map(stripPosTag));
  }
  const maxLen = Math.max(0, ...langs.map(l => clean[l].length));
  const rows = [];
  for (let i = 0; i < maxLen; i++) {
    const parts = langs.map(l => clean[l][i]).filter(Boolean);
    if (i < cap) rows.push(parts.join(' · '));
    else rest.push(...parts);
  }
  for (const lang of langs) {
    rest.push(...((translations || {})[lang] || []).filter(isNoise));
    rest.push(...((extra || {})[lang] || []));
  }
  return { rows, rest };
}

describe('numberedMeaningRows', () => {
  it('pairs the meanings of each language by index', () => {
    const r = numberedMeaningRows({ en: ['year', 'age'], de: ['Jahr'] }, {}, ['en', 'de'], 3);
    expect(r.rows).toEqual(['year · Jahr', 'age']);
    expect(r.rest).toEqual([]);
  });

  it('folds rows beyond the cap and all noise / extra entries into rest', () => {
    const r = numberedMeaningRows(
      { en: ['a', 'b', 'c', 'd', 'CL:个[ge4]'] },
      { en: ['e'] },
      ['en'], 3);
    expect(r.rows).toEqual(['a', 'b', 'c']);
    expect(r.rest).toEqual(['d', 'CL:个[ge4]', 'e']);
  });

  it('strips short POS tags and duplicates', () => {
    const r = numberedMeaningRows({ de: ['Jahr (S)', 'jahr'] }, {}, ['de'], 3);
    expect(r.rows).toEqual(['Jahr']);
  });
});

// ── isZhAnswerMode (issue #571) ─────────────────────────────────────────────
// Mirrors train-answer.js: the modes where the user types the hanzi.
function isZhAnswerMode(mode) {
  return mode === 'transl_to_zh' || mode === 'voice_to_zh';
}

describe('isZhAnswerMode', () => {
  it('is true for transl_to_zh and voice_to_zh', () => {
    expect(isZhAnswerMode('transl_to_zh')).toBe(true);
    expect(isZhAnswerMode('voice_to_zh')).toBe(true);
  });
  it('is false for modes that ask for a translation', () => {
    expect(isZhAnswerMode('zh_to_transl')).toBe(false);
    expect(isZhAnswerMode('voice_to_transl')).toBe(false);
  });
});

// ── isDisambigCorrect (issue #624) ──────────────────────────────────────────
// Mirrors train-answer.js: the answer typed again on the "Other word" and
// "Same sound, other word" screens.
function isDisambigCorrect(typed, mode, zhText, translations, traditional = '') {
  if (mode === 'voice_to_transl') return isTransCorrect(typed, translations);
  return isZhCorrect(typed, zhText, traditional);
}

describe('isDisambigCorrect', () => {
  it('compares the hanzi on transl_to_zh and voice_to_zh cards', () => {
    expect(isDisambigCorrect('角', 'voice_to_zh', '角', { en: ['corner'] })).toBe(true);
    expect(isDisambigCorrect('脚', 'voice_to_zh', '角', { en: ['corner'] })).toBe(false);
    expect(isDisambigCorrect('corner', 'transl_to_zh', '角', { en: ['corner'] })).toBe(false);
  });
  it('checks the hanzi like the retype gate: punctuation and traditional (issues #677, #678)', () => {
    expect(isDisambigCorrect('他在哪儿', 'voice_to_zh', '他在哪儿?', { en: ['Where is he?'] })).toBe(true);
    expect(isDisambigCorrect('他在哪儿？', 'transl_to_zh', '他在哪儿?', { en: ['Where is he?'] })).toBe(true);
    expect(isDisambigCorrect('她在哪儿', 'voice_to_zh', '他在哪儿?', { en: ['Where is he?'] })).toBe(false);
    expect(isDisambigCorrect('說話', 'voice_to_zh', '说话', {}, '說話')).toBe(true);
  });
  it('checks the meaning on voice_to_transl cards (issue #624)', () => {
    const tr = { en: ['corner', 'angle'], de: ['Ecke'] };
    expect(isDisambigCorrect('Corner ', 'voice_to_transl', '角', tr)).toBe(true);
    expect(isDisambigCorrect('ecke', 'voice_to_transl', '角', tr)).toBe(true);
    expect(isDisambigCorrect('foot', 'voice_to_transl', '角', tr)).toBe(false);
    expect(isDisambigCorrect('角', 'voice_to_transl', '角', tr)).toBe(false);
  });
});

// ── Play button for a wrong Chinese answer (issue #638) ───────────────────────
// Mirrors isSpeakableZh in train-answer.js (and isSpeakableZh in
// service/handlers/audio.go): only Han characters and sentence punctuation,
// at least one Han character, at most 40 characters.

function isSpeakableZh(text) {
  const s = String(text || '').trim();
  return [...s].length <= 40 && /\p{Script=Han}/u.test(s) && /^[\p{Script=Han}，。！？、；：,.!?]+$/u.test(s);
}

describe('isSpeakableZh', () => {
  it('accepts Chinese characters', () => {
    expect(isSpeakableZh('这')).toBe(true);
    expect(isSpeakableZh(' 这个 ')).toBe(true);
  });

  it('accepts a sentence with punctuation', () => {
    expect(isSpeakableZh('你好，我是学生。')).toBe(true);
  });

  it('rejects empty text, Latin letters, pinyin and punctuation only', () => {
    expect(isSpeakableZh('')).toBe(false);
    expect(isSpeakableZh('abc')).toBe(false);
    expect(isSpeakableZh('这a')).toBe(false);
    expect(isSpeakableZh('zhè')).toBe(false);
    expect(isSpeakableZh('。')).toBe(false);
  });

  it('rejects text longer than 40 characters', () => {
    expect(isSpeakableZh('这'.repeat(40))).toBe(true);
    expect(isSpeakableZh('这'.repeat(41))).toBe(false);
  });
});

// ── Component meanings in "More info" (issue #651) ──────────────────────────
// Inlined from train-answer.js.
function componentMeanings(defs, langs) {
  if (!defs) return [];
  return (langs || []).filter(lang => defs[lang]).map(lang => ({ lang, text: defs[lang] }));
}

describe('componentMeanings', () => {
  it('lists the definitions in the order of the languages', () => {
    expect(componentMeanings({ en: 'more; to experience', de: 'mehr' }, ['de', 'en'])).toEqual([
      { lang: 'de', text: 'mehr' },
      { lang: 'en', text: 'more; to experience' },
    ]);
  });

  it('skips languages without a definition', () => {
    expect(componentMeanings({ en: 'more' }, ['de', 'en'])).toEqual([{ lang: 'en', text: 'more' }]);
  });

  it('returns nothing without definitions', () => {
    expect(componentMeanings(undefined, ['en'])).toEqual([]);
  });
});
