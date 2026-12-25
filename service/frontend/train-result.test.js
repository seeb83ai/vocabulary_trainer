import { describe, it, expect } from 'vitest';
import { loadFrontend } from '../../test-helpers/load-frontend.js';

const {
  renderCharDecomposition, sentenceHighlightHTML, traditionalBreakdownChars,
} = loadFrontend(['i18n.js', 'app.js', 'train-answer.js', 'train-result.js'], [
  'renderCharDecomposition', 'sentenceHighlightHTML', 'traditionalBreakdownChars',
]);

// ── renderCharDecomposition component pinyin ──────────────────────────────────

describe('renderCharDecomposition component pinyin', () => {
  it('shows pinyin below character when present', () => {
    const html = renderCharDecomposition({
      character: '好',
      components: [{ character: '女', pinyin: ['nǚ'], definition: 'woman' }],
    });
    expect(html).toContain('nǚ');
  });

  it('joins multiple readings with " / "', () => {
    const html = renderCharDecomposition({
      character: '行',
      components: [{ character: '行', pinyin: ['háng', 'xíng'], definition: 'walk' }],
    });
    expect(html).toContain('háng / xíng');
  });

  it('omits pinyin div when pinyin array is empty', () => {
    const html = renderCharDecomposition({
      character: '好',
      components: [{ character: '女', pinyin: [], definition: 'woman' }],
    });
    const pinyinDivCount = (html.match(/text-xs text-gray-400/g) || []).length;
    // definition div also has text-xs text-gray-400 — pinyin adds one more
    const htmlWithPinyin = renderCharDecomposition({
      character: '好',
      components: [{ character: '女', pinyin: ['nǚ'], definition: 'woman' }],
    });
    expect(html.length).toBeLessThan(htmlWithPinyin.length);
  });

  it('omits pinyin div when pinyin is absent', () => {
    const html = renderCharDecomposition({
      character: '好',
      components: [{ character: '女', definition: 'woman' }],
    });
    expect(html).not.toContain('háng');
    expect(html).toContain('woman');
  });
});

describe('renderCharDecomposition character pinyin (issue #693)', () => {
  it('shows the pinyin of the character below it', () => {
    const html = renderCharDecomposition({ character: '声', pinyin: ['shēng'], components: [] });
    expect(html).toContain('<span class="decompose-char-pinyin text-xs text-gray-500">shēng</span>');
  });

  it('joins more than one reading with " / "', () => {
    const html = renderCharDecomposition({ character: '行', pinyin: ['xíng', 'háng'] });
    expect(html).toContain('>xíng / háng</span>');
  });

  it('shows no pinyin element when the character has no pinyin', () => {
    expect(renderCharDecomposition({ character: '么' })).not.toContain('decompose-char-pinyin');
    expect(renderCharDecomposition({ character: '么', pinyin: [] })).not.toContain('decompose-char-pinyin');
  });

  it('escapes the pinyin', () => {
    const html = renderCharDecomposition({ character: '声', pinyin: ['<b>'] });
    expect(html).toContain('&lt;b&gt;');
  });
});

// ── Full sentence on the result screen (issue #557) ──────────────────────────

describe('sentenceHighlightHTML', () => {
  it('marks the answer word inside the sentence', () => {
    expect(sentenceHighlightHTML('我买牛奶', '买')).toBe('我<mark>买</mark>牛奶');
  });

  it('marks only the first occurrence, like the blank on the question screen', () => {
    expect(sentenceHighlightHTML('我买，你买', '买')).toBe('我<mark>买</mark>，你买');
  });

  it('returns the plain sentence when the word is not in it', () => {
    expect(sentenceHighlightHTML('我买牛奶', '茶')).toBe('我买牛奶');
  });

  it('returns the plain sentence when there is no word', () => {
    expect(sentenceHighlightHTML('我买牛奶', '')).toBe('我买牛奶');
  });

  it('escapes HTML in the sentence and the word', () => {
    expect(sentenceHighlightHTML('<b>我</b>', '我')).toBe('&lt;b&gt;<mark>我</mark>&lt;/b&gt;');
  });

  // issue #640: the question screen shows the missing word in bold.
  it('wraps the word in another tag when one is given', () => {
    expect(sentenceHighlightHTML('I buy milk', 'buy', 'strong')).toBe('I <strong>buy</strong> milk');
  });
});

// ── traditionalBreakdownChars ───────────────────────────────────────────────

describe('traditionalBreakdownChars', () => {
  it('lists only the chars that differ from the simplified text', () => {
    expect(traditionalBreakdownChars('这是', '這是')).toEqual(['這']);
    expect(traditionalBreakdownChars('说话', '說話')).toEqual(['說', '話']);
  });
  it('takes the chars of every form once', () => {
    expect(traditionalBreakdownChars('干', '乾/幹/干')).toEqual(['乾', '幹']);
    expect(traditionalBreakdownChars('说说', '說說')).toEqual(['說']);
  });
  it('is empty without a form', () => {
    expect(traditionalBreakdownChars('人', '')).toEqual([]);
    expect(traditionalBreakdownChars('人', undefined)).toEqual([]);
  });
});
