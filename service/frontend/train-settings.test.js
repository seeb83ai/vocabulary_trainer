import { describe, it, expect, vi, beforeEach } from 'vitest';
import { loadFrontend, pendingFetch } from '../../test-helpers/load-frontend.js';

const page = loadFrontend(['i18n.js', 'app.js', 'train-settings.js', 'train-card.js'], [
  'toggleLang', 'selectedLangs', 'scheduleFilterSave', 'applyLangChips', 'loadNextCard',
], { fetch: pendingFetch });

// ── toggleLang ────────────────────────────────────────────────────────────────

describe('toggleLang', () => {
  beforeEach(() => {
    page.scheduleFilterSave = vi.fn();
    page.applyLangChips = vi.fn();
    page.loadNextCard = vi.fn();
  });

  const toggle = (selected, lang) => {
    page.selectedLangs = selected;
    page.toggleLang(lang, ['en', 'de']);
    return page.selectedLangs;
  };

  it('adds a lang when not selected', () => {
    expect(toggle(['en'], 'de')).toEqual(['en', 'de']);
  });

  it('removes a lang when already selected', () => {
    expect(toggle(['en', 'de'], 'de')).toEqual(['en']);
    expect(toggle(['en', 'de'], 'en')).toEqual(['de']);
  });

  it('does not remove the last selected lang', () => {
    expect(toggle(['en'], 'en')).toEqual(['en']);
    expect(page.loadNextCard).not.toHaveBeenCalled();
  });

  it('stores the selection and loads the next card', () => {
    toggle(['en'], 'de');
    expect(JSON.parse(localStorage.getItem('quizLangs'))).toEqual(['en', 'de']);
    expect(page.scheduleFilterSave).toHaveBeenCalledTimes(1);
    expect(page.applyLangChips).toHaveBeenCalledWith(['en', 'de']);
    expect(page.loadNextCard).toHaveBeenCalledTimes(1);
  });
});
