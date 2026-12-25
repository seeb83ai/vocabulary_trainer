import { describe, it, expect } from 'vitest';
import { loadFrontend } from '../../test-helpers/load-frontend.js';

const {
  wordCell, MISMATCH_MODE_LABELS, formatDate, sortMismatches,
} = loadFrontend(['i18n.js', 'app.js', 'mismatches.js'], [
  'wordCell', 'MISMATCH_MODE_LABELS', 'formatDate', 'sortMismatches',
]);

// ── wordCell ──────────────────────────────────────────────────────────────────

describe('wordCell', () => {
  it('renders text and pinyin without audio button when no wordId given', () => {
    const html = wordCell('苹果', 'píngguǒ', { en: ['apple'] });
    expect(html).toContain('苹果');
    expect(html).toContain('píngguǒ');
    expect(html).not.toContain('btn-word-play');
    expect(html).not.toContain('🔊');
  });

  it('renders audio button with correct data-word-id when wordId provided', () => {
    const html = wordCell('手', 'shǒu', {}, 'word', 42);
    expect(html).toContain('btn-word-play');
    expect(html).toContain('data-word-id="42"');
  });

  it('renders audio button with correct data-zh-text when wordId provided', () => {
    const html = wordCell('手', 'shǒu', {}, 'word', 42);
    expect(html).toContain('data-zh-text="手"');
  });

  it('shows the traditional form after the hanzi', () => {
    const html = wordCell('书', 'shū', {}, 'word', 1, undefined, false, '書');
    expect(html).toContain('<span class="mm-py">shū</span><span class="mm-trad font-hanzi">(書)</span>');
    expect(wordCell('鞋', 'xié', {}, 'word', 1)).not.toContain('mm-trad');
  });

  it('escapes a single quote in a translation', () => {
    expect(wordCell('别', 'bié', { en: ["don't"] })).toContain('don&#39;t');
  });

  it('escapes special chars in data-zh-text attribute', () => {
    const html = wordCell('<test>', null, {}, 'word', 1);
    expect(html).toContain('data-zh-text="&lt;test&gt;"');
  });
});

// ── MISMATCH_MODE_LABELS ───────────────────────────────────────────────────────

describe('MISMATCH_MODE_LABELS', () => {
  it('has a label for transl_to_zh', () => {
    expect(MISMATCH_MODE_LABELS['transl_to_zh']).toBeTruthy();
  });

  it('has a label for zh_to_transl', () => {
    expect(MISMATCH_MODE_LABELS['zh_to_transl']).toBeTruthy();
  });

  it('has a label for zh_pinyin_to_transl', () => {
    expect(MISMATCH_MODE_LABELS['zh_pinyin_to_transl']).toBeTruthy();
  });

  it('returns undefined for unknown mode', () => {
    expect(MISMATCH_MODE_LABELS['unknown_mode']).toBeUndefined();
  });
});

// ── formatDate ────────────────────────────────────────────────────────────────

describe('formatDate', () => {
  it('returns "Today" for a very recent timestamp', () => {
    const now = new Date().toISOString();
    expect(formatDate(now)).toBe('Today');
  });

  it('returns "Yesterday" for ~24h ago', () => {
    const yesterday = new Date(Date.now() - 86400000 * 1.5).toISOString();
    expect(formatDate(yesterday)).toBe('Yesterday');
  });

  it('returns "Nd ago" for recent days', () => {
    const threeDaysAgo = new Date(Date.now() - 86400000 * 3).toISOString();
    expect(formatDate(threeDaysAgo)).toBe('3d ago');
  });

  it('returns a formatted date for older entries', () => {
    const old = '2020-01-15T00:00:00Z';
    const result = formatDate(old);
    expect(result).not.toMatch(/\d+d ago/);
    expect(result.length).toBeGreaterThan(3);
  });
});

// ── sortMismatches (redesign: client-side sort) ──────────────────────────────

describe('sortMismatches', () => {
  const a = { id: 'a', count: 2, last_seen: '2026-09-30T10:00:00Z' };
  const b = { id: 'b', count: 6, last_seen: '2026-09-27T10:00:00Z' };
  const c = { id: 'c', count: 2, last_seen: '2026-09-29T10:00:00Z' };

  it('sorts by count, most often first, ties by recency', () => {
    expect(sortMismatches([a, b, c], 'often').map(x => x.id)).toEqual(['b', 'a', 'c']);
  });

  it('sorts by last seen, most recent first', () => {
    expect(sortMismatches([b, c, a], 'recent').map(x => x.id)).toEqual(['a', 'c', 'b']);
  });

  it('does not change the input and handles empty input', () => {
    const input = [a, b];
    sortMismatches(input, 'often');
    expect(input.map(x => x.id)).toEqual(['a', 'b']);
    expect(sortMismatches(null, 'often')).toEqual([]);
  });
});
