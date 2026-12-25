import { describe, it, expect } from 'vitest';
import { loadFrontend } from '../../test-helpers/load-frontend.js';

const { formatDuration } = loadFrontend(['i18n.js', 'app.js', 'pinyin.js'], ['formatDuration']);

describe('formatDuration', () => {
  it('formats sub-hour durations in minutes', () => {
    expect(formatDuration(60000)).toBe('1 min');
    expect(formatDuration(25 * 60000)).toBe('25 min');
    expect(formatDuration(0)).toBe('0 min');
  });

  it('formats hours with pluralisation', () => {
    expect(formatDuration(60 * 60000)).toBe('1 hour');
    expect(formatDuration(3 * 60 * 60000)).toBe('3 hours');
  });

  it('formats days with pluralisation', () => {
    expect(formatDuration(24 * 60 * 60000)).toBe('1 day');
    expect(formatDuration(3 * 24 * 60 * 60000)).toBe('3 days');
  });
});
