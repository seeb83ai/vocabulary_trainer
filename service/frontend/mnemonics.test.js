import { describe, it, expect } from 'vitest';
import { loadFrontend, pendingFetch } from '../../test-helpers/load-frontend.js';

const { filledCount } = loadFrontend(['i18n.js', 'app.js', 'mnemonics.js'], ['filledCount'], {
  html: 'mnemonics.html', fetch: pendingFetch,
});

// ── filledCount (redesign: tab counts) ───────────────────────────────────────

describe('filledCount', () => {
  it('counts non-blank values', () => {
    expect(filledCount(['Anna', '', '  ', 'Bob', null, undefined])).toBe(2);
  });

  it('returns 0 for no values', () => {
    expect(filledCount([])).toBe(0);
    expect(filledCount(null)).toBe(0);
  });
});
