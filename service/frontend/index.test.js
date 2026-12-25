import { describe, it, expect } from 'vitest';
import { loadFrontend } from '../../test-helpers/load-frontend.js';

const { activeTabClasses, initialTab, networkErrorText } = loadFrontend(['i18n.js', 'index.js'], [
  'activeTabClasses', 'initialTab', 'networkErrorText',
]);

// ── activeTabClasses / initialTab ───────────────────────────────────────────

describe('activeTabClasses', () => {
  it('gives the active tab a white background and dark text', () => {
    expect(activeTabClasses(true)).toContain('bg-white');
    expect(activeTabClasses(true)).toContain('text-gray-900');
  });

  it('gives the inactive tab muted, hoverable text and no background', () => {
    const classes = activeTabClasses(false);
    expect(classes).toContain('text-gray-500');
    expect(classes).not.toContain('bg-white');
  });
});

describe('initialTab', () => {
  it('opens the register tab when the URL hash is #register', () => {
    expect(initialTab('#register')).toBe('register');
  });

  it('defaults to the sign-in tab for any other hash', () => {
    expect(initialTab('')).toBe('signin');
    expect(initialTab('#something-else')).toBe('signin');
  });
});

// ── networkErrorText ────────────────────────────────────────────────────────

describe('networkErrorText', () => {
  it('shows a timeout with its own message', () => {
    const err = Object.assign(new Error('The server did not answer. Try again.'), { name: 'TimeoutError' });
    expect(networkErrorText(err)).toBe('The server did not answer. Try again.');
  });

  it('shows every other failure as a network error', () => {
    expect(networkErrorText(new TypeError('Failed to fetch'))).toBe('Network error. Please try again.');
    expect(networkErrorText(undefined)).toBe('Network error. Please try again.');
  });
});
