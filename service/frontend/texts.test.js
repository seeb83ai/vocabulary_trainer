import { describe, it, expect } from 'vitest';
import { loadFrontend, pendingFetch } from '../../test-helpers/load-frontend.js';

const {
  subtitleVisible, nextPlayable, textStatusLabel, generatePayload,
} = loadFrontend(['i18n.js', 'app.js', 'texts.js'], [
  'subtitleVisible', 'nextPlayable', 'textStatusLabel', 'generatePayload',
], { html: 'texts.html', fetch: pendingFetch });

// ── Reading texts helpers ─────────────────────────────────────────────────────

describe('subtitleVisible', () => {
  it('shows a subtitle in on mode and hides it in off mode', () => {
    expect(subtitleVisible('on', false)).toBe(true);
    expect(subtitleVisible('off', true)).toBe(false);
  });
  it('shows a subtitle in tap mode only for a revealed sentence', () => {
    expect(subtitleVisible('tap', false)).toBe(false);
    expect(subtitleVisible('tap', true)).toBe(true);
  });
});

describe('nextPlayable', () => {
  const s = [{ audio: 'ready' }, { audio: 'pending' }, { audio: 'failed' }, { audio: 'ready' }];
  it('returns the first sentence with audio from start', () => {
    expect(nextPlayable(s, 0)).toBe(0);
    expect(nextPlayable(s, 1)).toBe(3);
  });
  it('goes backwards with step -1', () => {
    expect(nextPlayable(s, 2, -1)).toBe(0);
  });
  it('returns -1 at the end or when no sentence has audio', () => {
    expect(nextPlayable(s, 4)).toBe(-1);
    expect(nextPlayable(s, -1, -1)).toBe(-1);
    expect(nextPlayable([{ audio: 'pending' }], 0)).toBe(-1);
  });
});

describe('textStatusLabel', () => {
  it('shows the sound progress while audio is made', () => {
    expect(textStatusLabel({ status: 'audio', audio_count: 2, sentence_count: 5 }))
      .toEqual({ key: 'texts.statusSound', params: { done: 2, total: 5 } });
  });
  it('maps the other states', () => {
    expect(textStatusLabel({ status: 'generating' }).key).toBe('texts.statusGenerating');
    expect(textStatusLabel({ status: 'failed' }).key).toBe('texts.statusFailed');
    expect(textStatusLabel({ status: 'ready' }).key).toBe('texts.statusReady');
  });
});

describe('generatePayload', () => {
  it('trims the topic and keeps the options', () => {
    expect(generatePayload({ topic: '  at the station ', format: 'dialogue', length: 'long', focus: 'recent', tags: ['hsk1'], even: false }))
      .toEqual({ topic: 'at the station', format: 'dialogue', length: 'long', focus: 'recent', tags: ['hsk1'], even: false });
  });
  it('falls back to a short story with all words and even coverage', () => {
    expect(generatePayload({ format: 'poem', length: 'huge' }))
      .toEqual({ topic: '', format: 'story', length: 'short', focus: 'all', tags: [], even: true });
  });
});
