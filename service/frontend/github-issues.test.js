import { describe, it, expect } from 'vitest';
import { loadFrontend } from '../../test-helpers/load-frontend.js';

const { buildIssueMetadata, validateIssueForm, screenshotOptions } = loadFrontend(['i18n.js', 'app.js'], [
  'buildIssueMetadata', 'validateIssueForm', 'screenshotOptions',
]);

describe('buildIssueMetadata', () => {
  it('extracts non-sensitive client context', () => {
    const win = {
      navigator: { userAgent: 'TestAgent/1.0', language: 'en-US' },
      innerWidth: 1024,
      innerHeight: 768,
    };
    const meta = buildIssueMetadata(win);
    expect(meta.user_agent).toBe('TestAgent/1.0');
    expect(meta.viewport).toBe('1024x768');
    expect(meta.locale).toBe('en-US');
    expect(typeof meta.timestamp).toBe('string');
    expect(meta.timestamp).toMatch(/^\d{4}-\d{2}-\d{2}T/);
  });

  it('tolerates a missing navigator', () => {
    const meta = buildIssueMetadata({ innerWidth: 0, innerHeight: 0 });
    expect(meta.user_agent).toBe('');
    expect(meta.locale).toBe('');
    expect(meta.viewport).toBe('0x0');
  });
});

describe('validateIssueForm', () => {
  it('accepts a valid form', () => {
    expect(validateIssueForm({ category: 'bug', title: 'x', description: 'y' })).toBe('');
  });

  it('rejects an unknown category', () => {
    expect(validateIssueForm({ category: 'spam', title: 'x', description: 'y' })).toBe('issue.errCategory');
  });

  it('rejects a blank title', () => {
    expect(validateIssueForm({ category: 'idea', title: '   ', description: 'y' })).toBe('issue.errTitle');
  });

  it('rejects a missing description', () => {
    expect(validateIssueForm({ category: 'question', title: 'x' })).toBe('issue.errDescription');
  });
});

describe('screenshotOptions', () => {
  it('returns base options only for full page', () => {
    const opts = screenshotOptions(true, { innerHeight: 768, scrollY: 100 });
    expect(opts).toEqual({ logging: false, useCORS: true, scale: 1 });
  });

  it('clips to viewport for visible page (default)', () => {
    const opts = screenshotOptions(false, { innerHeight: 768, scrollY: 200 });
    expect(opts.height).toBe(768);
    expect(opts.y).toBe(200);
    expect(opts.logging).toBe(false);
    expect(opts.useCORS).toBe(true);
  });

  it('visible page with zero scroll offset', () => {
    const opts = screenshotOptions(false, { innerHeight: 1080, scrollY: 0 });
    expect(opts.height).toBe(1080);
    expect(opts.y).toBe(0);
  });
});
