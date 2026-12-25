import { describe, it, expect, vi, afterEach } from 'vitest';
import { loadFrontend, pendingFetch } from './load-frontend.js';

const settingsFiles = ['i18n.js', 'app.js', 'toast.js', 'settings.js'];

describe('loadFrontend', () => {
  afterEach(() => vi.unstubAllGlobals());

  it('returns functions and constants of the page scripts', () => {
    const { escHtml, TIERS } = loadFrontend(['i18n.js', 'app.js'], ['escHtml', 'TIERS']);
    expect(escHtml("it's")).toBe('it&#39;s');
    expect(TIERS).toHaveLength(5);
  });

  it('gives a script access to the scripts before it', () => {
    const { tierIconHTML, setUILang, t } = loadFrontend(['i18n.js', 'app.js'], ['tierIconHTML', 'setUILang', 't']);
    setUILang('de');
    expect(t('api.timeout')).not.toBe('api.timeout');
    expect(tierIconHTML('Mastered', '')).toContain('🌸');
  });

  it('reads and sets the page state', () => {
    const page = loadFrontend(['i18n.js', 'app.js'], ['lastApiError', 'recordClientError', 'readRecentClientError']);
    expect(page.lastApiError).toBeNull();
    page.lastApiError = Object.assign(new Error('boom'), { call: { method: 'GET', path: '/api/x', status: 500 } });
    page.recordClientError('boom');
    expect(page.readRecentClientError().call.path).toBe('/api/x');
  });

  it('replaces a function for the scripts that call it', () => {
    const page = loadFrontend(['i18n.js', 'app.js'], ['escHtml', 'tierIconHTML']);
    page.escHtml = () => 'replaced';
    expect(page.tierIconHTML('Mastered', '')).toContain('title="replaced"');
  });

  it('keeps the state of two loads apart', () => {
    const a = loadFrontend(['i18n.js', 'app.js'], ['lastApiError']);
    const b = loadFrontend(['i18n.js', 'app.js'], ['lastApiError']);
    a.lastApiError = new Error('x');
    expect(b.lastApiError).toBeNull();
  });

  it('puts the HTML of the page into the document and uses the given fetch', () => {
    const fetch = vi.fn(pendingFetch);
    loadFrontend(settingsFiles, [], { html: 'settings.html', fetch });
    expect(document.getElementById('component-coverage-threshold')).not.toBeNull();
    expect(fetch).toHaveBeenCalledWith('/api/me');
  });

  it('uses the global fetch when no fetch is given, also when it is stubbed later', async () => {
    const { apiFetch } = loadFrontend(['i18n.js', 'app.js'], ['apiFetch']);
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue({ ok: true, status: 200, json: async () => ({ a: 1 }) }));
    expect(await apiFetch('/api/x')).toEqual({ a: 1 });
  });

  it('fails for a name that the scripts do not define', () => {
    const page = loadFrontend(['i18n.js', 'app.js'], ['noSuchFunction']);
    expect(() => page.noSuchFunction).toThrow('noSuchFunction is not defined');
  });
});
