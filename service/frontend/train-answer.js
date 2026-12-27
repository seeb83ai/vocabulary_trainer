// train-answer.js — pure answer-checking / normalization helpers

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

// fullwidthToHalfwidth mirrors service/sm2/sm2.go's fullwidthToHalfwidth
// Replacer so full-width punctuation is interchangeable with its ASCII form.
const FULLWIDTH_TO_HALFWIDTH = {
  '？': '?', '！': '!', '，': ',', '。': '.', '：': ':', '；': ';',
};

// apostropheToAscii mirrors service/sm2/sm2.go's apostropheVariants Replacer
// so curly/typographic apostrophes from mobile auto-correct compare equal to
// the straight apostrophe stored in most translations.
function apostropheToAscii(s) {
  return s.replace(/[\u2018\u2019´`]/g, "'");
}

function normalizeAnswer(s) {
  s = s.toLowerCase().trim();
  s = apostropheToAscii(s);
  s = s.replace(/[？！，。：；]/g, ch => FULLWIDTH_TO_HALFWIDTH[ch]);
  // Mirrors service/sm2/sm2.go's reDotsRun: collapse any run of halfwidth
  // periods and/or ideographic ellipsis characters (U+2026), anywhere in the
  // string, into a single space — so "……", "。。。" (after fullwidth
  // conversion above), and "..." are all treated as equivalent regardless of
  // position (issue #343).
  s = s.replace(/[.…]+/g, ' ');
  s = s.replace(/[\p{P}\p{S}\s]+$/u, '');
  s = s.trim().split(/\s+/).join(' ');
  return s;
}

// isNoise returns true for cedict annotation strings that aren't real translations:
// measure-word refs (CL:), German example sentences (Bsp.:), German measure words (ZEW:).
function isNoise(text) {
  return /^(CL:|Bsp\.:|ZEW:)/.test(text);
}

// stripPosTag removes a trailing short part-of-speech annotation like
// "(S)" or "(V)" from a HanDeDict/CEDICT gloss, for display only (issue #439).
function stripPosTag(text) {
  return text.replace(/\s*\([^()]{1,4}\)\s*$/, '').trim();
}

// dedupeTranslations collapses case-insensitive duplicate glosses within a
// single language's translation list, keeping the first occurrence and
// preserving order (issue #439).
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

// mergeTranslationMaps combines two {lang: [texts]} maps — e.g. a card's
// capped `translations` with its collapsed `translations_extra` — into one,
// concatenating per-language arrays. Client-side answer validation (the
// new-word "Got it" gate and the retype-on-wrong gate) must keep accepting
// translations beyond the display cap even though they're no longer shown
// (issue #431/#432/#433).
function mergeTranslationMaps(a, b) {
  const merged = {};
  for (const lang of new Set([...Object.keys(a || {}), ...Object.keys(b || {})])) {
    merged[lang] = [...(a?.[lang] || []), ...(b?.[lang] || [])];
  }
  return merged;
}

// orderLangsPrimaryFirst reorders a language list (e.g. selectedLangs, whose
// order can drift from primary-first after toggling languages off and back
// on — see toggleLang in train-settings.js) so the user's primary language
// always comes first, then secondary, then anything else, matching the
// primary-first order the language chips are always displayed in.
function orderLangsPrimaryFirst(langs, primaryLang, secondaryLang) {
  const priority = [primaryLang, secondaryLang].filter(Boolean);
  const ordered = priority.filter(l => langs.includes(l));
  const rest = langs.filter(l => !ordered.includes(l));
  return [...ordered, ...rest];
}

// stripHanziParts removes the parts of a gloss that contain Chinese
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

// groupTranslationsByLang flattens a {lang: [texts]} translations map (plus
// its capped-out counterpart, if any) into two arrays ordered by `langs`:
// every visible text for langs[0], then every visible text for langs[1],
// and so on — never interleaved — with the same grouping applied to the
// collapsed list. A noise annotation (isNoise) moves from "shown" to
// "collapsed" for its own language rather than staying inline or being
// dropped. `excludeText`, when given, is filtered out of both lists first
// (used to keep a transl_to_zh card's own prompt out of its hint).
// `dropNoise`, when true, drops noise annotations (e.g. CEDICT/HanDeDict
// example sentences) entirely instead of moving them into "collapsed" — used
// on the transl_to_zh question screen, where an example sentence could spoil
// the zh answer the user is about to type (overflow translations still show).
// It also removes the hanzi parts of each gloss (stripHanziParts).
// Within each language, short POS-tag brackets are stripped and duplicate
// glosses are collapsed for display (issue #439).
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

function stripParens(s) {
  let prev;
  do {
    prev = s;
    s = s.replace(/\s*[(（][^()（）]*[)）]\s*/g, ' ').trim();
  } while (s !== prev);
  return s;
}

// splitOutsideParens mirrors service/sm2/sm2.go: it splits at "/" and ","
// outside parentheses, so "(sb, sth)" stays in one part.
function splitOutsideParens(s) {
  const parts = [''];
  let depth = 0;
  for (const ch of s) {
    if ((ch === '/' || ch === ',') && depth === 0) {
      parts.push('');
      continue;
    }
    if (ch === '(' || ch === '（') depth++;
    if ((ch === ')' || ch === '）') && depth > 0) depth--;
    parts[parts.length - 1] += ch;
  }
  return parts;
}

function expandVariants(a) {
  const seen = new Set();
  const add = s => { const n = normalizeAnswer(s); if (n) seen.add(n); };
  add(a);
  const noParens = stripParens(a);
  add(noParens);
  for (const base of [a, noParens]) {
    for (const part of splitOutsideParens(base)) {
      add(part);
      add(stripParens(part));
    }
  }
  return [...seen];
}

// slashParts mirrors service/sm2/sm2.go: the normalized parts between "/",
// sorted, so that the order of the parts does not matter.
function slashParts(s) {
  return s.split('/').map(p => normalizeAnswer(stripParens(p))).filter(Boolean).sort();
}

// checkAnswer mirrors CheckAnswer in service/sm2/sm2.go. The cases in
// service/sm2/testdata/answer_cases.json keep both equal (issue #734).
function checkAnswer(answer, accepted) {
  const norm = normalizeAnswer(answer);
  const parts = slashParts(answer);
  return accepted.some(a =>
    (parts.length > 1 && parts.join('/') === slashParts(a).join('/')) || expandVariants(a).includes(norm));
}

// checkComponentAnswer mirrors CheckComponentAnswer in service/sm2/sm2.go: the
// answer is one meaning of a component definition. An empty answer never counts.
function checkComponentAnswer(answer, definition) {
  const norm = normalizeAnswer(answer);
  return norm !== '' && definition.split(/[;,]/)
    .some(part => normalizeAnswer(part) === norm || normalizeAnswer(stripParens(part)) === norm);
}

// isZhCorrect/isTransCorrect back the "must type it correctly to continue"
// gates — shared by the new-word introduction screen and the
// retype-on-wrong-answer gate (see wrongRetypeSatisfied below). They reuse
// checkAnswer, the backend's rule, so that both the punctuation/ellipsis
// handling (issue #343) and optional parenthesised annotations (e.g. "过（动词）")
// are stripped the same way here as in the checkmark UI — issue #348: the
// Next button used to stay disabled even after both fields showed a correct ✓
// checkmark because this file's gate used a different, stricter normalisation.
// traditional (forms separated by "/") is accepted too; the server sends it
// only when the user turned on "Show Traditional Chinese".
// componentDefs (lang → definition) are the meanings of the component with the
// same character, which count as an answer too (issues #651, #734).
function isZhCorrect(inputVal, prompt, traditional = '') {
  return checkAnswer(inputVal, [prompt, traditional]);
}
function isTransCorrect(inputVal, translations, componentDefs) {
  return checkAnswer(inputVal, Object.values(translations || {}).flat()) ||
    Object.values(componentDefs || {}).some(def => checkComponentAnswer(inputVal, def));
}

// wrongRetypeSatisfied decides whether the retype-on-wrong gate (shown after
// a wrong answer when the wrong_answer_retry_mode setting is not "off") is
// satisfied. requireZh/requireTrans (from wrongRetypeFieldsForCard below)
// say which of the two fields actually need to be retyped correctly.
function wrongRetypeSatisfied(zhVal, transVal, correctZh, translations, requireZh = true, requireTrans = true, traditional = '', componentDefs) {
  if (requireZh && !isZhCorrect(zhVal, correctZh, traditional)) return false;
  if (requireTrans && !isTransCorrect(transVal, translations, componentDefs)) return false;
  return true;
}

// wrongRetypeFieldsForCard decides which field(s) the retype-on-wrong gate
// requires for the card that was just answered incorrectly. "both" always
// requires both fields (the original all-or-nothing behaviour); "matched"
// requires only the field(s) the card's direction actually tested — the
// Chinese word for transl_to_zh cards, the translation for every other
// (zh_to_transl-family) card mode.
// isSpeakableZh returns true when text is Chinese that TTS can read aloud: only
// Han characters and sentence punctuation, at least one Han character, at most
// 40 characters. Mirrors isSpeakableZh in service/handlers/audio.go (issue #638).
function isSpeakableZh(text) {
  const s = String(text || '').trim();
  return [...s].length <= 40 && /\p{Script=Han}/u.test(s) && /^[\p{Script=Han}，。！？、；：,.!?]+$/u.test(s);
}

// isZhAnswerMode returns true for the modes where the user types the hanzi.
// Mirrors IsZhAnswerMode in models/models.go.
function isZhAnswerMode(mode) {
  return mode === 'transl_to_zh' || mode === 'voice_to_zh';
}

// isDisambigCorrect checks the answer typed again on the "Other word" and
// "Same sound, other word" screens: the hanzi, or on a voice_to_transl card
// a meaning of the word (issue #624).
function isDisambigCorrect(typed, mode, zhText, translations, traditional = '', componentDefs) {
  if (mode === 'voice_to_transl') return isTransCorrect(typed, translations, componentDefs);
  return isZhCorrect(typed, zhText, traditional);
}

function wrongRetypeFieldsForCard(retryMode, cardMode) {
  if (retryMode === 'both') return { requireZh: true, requireTrans: true };
  if (isZhAnswerMode(cardMode)) return { requireZh: true, requireTrans: false };
  return { requireZh: false, requireTrans: true };
}

// Returns true if a wrong answer should be offered as "accept as typo".
// Expands correct-answer variants (strip parens, split on / or ,) before
// comparing — mirrors the backend expandVariants / CheckAnswer logic.
// Only for cards with a translation answer: the caller excludes the others.
function shouldShowAcceptTypo(answer, result, mode) {
  if (!answer || answer.trim() === '') return false;
  if (mode === 'always') return true;
  if (mode !== 'typo') return false;
  const norm = normalizeAnswer(answer);
  const variants = (result.correct_answers || []).flatMap(expandVariants);
  return variants.some(c => levenshtein(norm, c) === 1);
}

// Reciprocal of the component card's "Component & Word" label: a word card
// whose character is also tracked as a component gets a suffix appended.
function wordModeLabel(baseLabel, isAlsoComponent, suffix) {
  return isAlsoComponent ? `${baseLabel} · ${suffix}` : baseLabel;
}

function shouldShowAcceptBtn(answer, normCorrects, mode) {
  if (!answer || answer.trim() === '') return false;
  if (mode === 'always') return true;
  if (mode === 'typo') return normCorrects.some(c => levenshtein(answer.toLowerCase().trim(), c.toLowerCase().trim()) === 1);
  return false;
}

function buildAddTranslationLangOptions(selectedLangs, primaryLang) {
  const langs = selectedLangs.length > 0 ? selectedLangs : [primaryLang];
  const defaultLang = langs.includes(primaryLang) ? primaryLang : langs[0];
  return { langs, defaultLang };
}

// Splits a component correct_answers object ({lang: "def1, def2"}) into
// individual normalised alternatives, mirroring CheckComponentAnswer's `,`/`;` split.
function splitComponentDefs(correctAnswersObj) {
  return Object.values(correctAnswersObj || {})
    .flatMap(def => def.split(/[,;]/))
    .map(s => s.toLowerCase().trim())
    .filter(s => s.length > 0);
}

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

// componentMeanings lists the component definitions of a word that is also
// a component (issue #651), in the order of langs, for the "More info" box.
function componentMeanings(defs, langs) {
  if (!defs) return [];
  return (langs || []).filter(lang => defs[lang]).map(lang => ({ lang, text: defs[lang] }));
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
