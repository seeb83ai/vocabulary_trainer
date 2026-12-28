import { describe, it, expect, vi } from 'vitest';
import { loadFrontend } from '../../test-helpers/load-frontend.js';

const page = loadFrontend(['i18n.js', 'app.js', 'vocab-list.js'], [
  'renderPagination', 'dueLabel', 'crossRefBadge', 'loadWords', 'missingLangFilter',
  'apiFetch', 'updateFilterChips', 'renderTable', 'wordFilterParams', 'searchQuery', 'sortBy', 'sortDir',
  'selectedFilterTags', 'reviewFilterActive', 'hideUnseenActive', 'selectedTierFilter', 'dueFilter',
], { html: 'vocab.html' });
const { dueLabel, crossRefBadge } = page;

// ── renderPagination ──────────────────────────────────────────────────────────

describe('renderPagination', () => {
  const pages = (total, current, perPage) => {
    page.renderPagination(total, current, perPage);
    return [...document.getElementById('page-numbers').children].map(el => el.textContent);
  };
  const disabled = id => document.getElementById(id).disabled;

  it('shows one page for an empty list and for items that fit on one page', () => {
    expect(pages(0, 1, 20)).toEqual(['1']);
    expect(pages(20, 1, 20)).toEqual(['1']);
    expect(disabled('prev-btn')).toBe(true);
    expect(disabled('next-page-btn')).toBe(true);
  });

  it('rounds up for a partial last page', () => {
    expect(pages(21, 1, 20)).toEqual(['1', '2']);
    expect(pages(40, 1, 20)).toEqual(['1', '2']);
    expect(pages(41, 1, 20)).toEqual(['1', '2', '3']);
  });

  it('disables previous on the first page and next on the last page', () => {
    pages(60, 1, 20);
    expect([disabled('prev-btn'), disabled('next-page-btn')]).toEqual([true, false]);
    pages(60, 2, 20);
    expect([disabled('prev-btn'), disabled('next-page-btn')]).toEqual([false, false]);
    pages(60, 3, 20);
    expect([disabled('prev-btn'), disabled('next-page-btn')]).toEqual([false, true]);
  });

  it('shows the first and the last page around the current pages of a long list', () => {
    expect(pages(400, 10, 20)).toEqual(['1', '…', '7', '8', '9', '10', '11', '12', '13', '…', '20']);
  });
});

// ── dueLabel ──────────────────────────────────────────────────────────────────
// The row's due label as an i18n key + params.

describe('dueLabel', () => {
  const now = new Date('2026-09-30T12:00:00Z');
  const at = days => new Date(now.getTime() + 86400000 * days).toISOString();

  it('is null for unseen words and missing or invalid dates', () => {
    expect(dueLabel({ total_attempts: 0, due_date: at(1) }, now)).toBeNull();
    expect(dueLabel({ total_attempts: 1, due_date: null }, now)).toBeNull();
    expect(dueLabel({ total_attempts: 1, due_date: 'not-a-date' }, now)).toBeNull();
  });

  it('is "due today" when the due date is now or past', () => {
    expect(dueLabel({ total_attempts: 5, due_date: at(-2) }, now)).toEqual({ key: 'vocab.dueTodayLabel', today: true });
    expect(dueLabel({ total_attempts: 3, due_date: at(0) }, now)).toEqual({ key: 'vocab.dueTodayLabel', today: true });
  });

  it('is "tomorrow" one day out and "in N days" after that', () => {
    expect(dueLabel({ total_attempts: 5, due_date: at(1) }, now)).toEqual({ key: 'vocab.dueTomorrowLabel', today: false });
    expect(dueLabel({ total_attempts: 5, due_date: at(7) }, now)).toEqual({ key: 'vocab.inDays', n: 7, today: false });
  });
});

// ── wordFilterParams ─────────────────────────────────────────────────────────

describe('wordFilterParams', () => {
  const noFilter = {
    searchQuery: '', sortBy: '', sortDir: 'desc', selectedFilterTags: [], reviewFilterActive: false,
    hideUnseenActive: false, selectedTierFilter: '', dueFilter: '', missingLangFilter: '',
  };
  const params = state => {
    Object.assign(page, noFilter, state);
    const result = Object.fromEntries(page.wordFilterParams());
    Object.assign(page, noFilter);
    return result;
  };

  it('sends only the search text when no filter is set', () => {
    expect(params({})).toEqual({ q: '' });
  });

  it('sends every filter that is set', () => {
    expect(params({
      searchQuery: '你好', sortBy: 'pinyin', sortDir: 'asc', selectedFilterTags: ['hsk3-1', 'topic-food'],
      reviewFilterActive: true, hideUnseenActive: true, selectedTierFilter: '0-49', dueFilter: 'today',
      missingLangFilter: 'de',
    })).toEqual({
      q: '你好', sort: 'pinyin', order: 'asc', tags: 'hsk3-1,topic-food', review: '1', hide_unseen: '1',
      bucket: '0-49', due: 'today', missing_lang: 'de',
    });
  });
});

// ── missing translation filter ───────────────────────────────────────────────

describe('loadWords', () => {
  const requestedParams = async () => {
    page.apiFetch = vi.fn().mockResolvedValue({ words: [], total: 0, page: 1, per_page: 20 });
    page.updateFilterChips = vi.fn();
    page.renderTable = vi.fn();
    await page.loadWords();
    return new URLSearchParams(page.apiFetch.mock.calls[0][0].split('?')[1]);
  };

  it('sends the missing language only when the filter is set', async () => {
    page.missingLangFilter = '';
    expect((await requestedParams()).has('missing_lang')).toBe(false);
    page.missingLangFilter = 'de';
    expect((await requestedParams()).get('missing_lang')).toBe('de');
  });
});

// ── crossRefBadge ─────────────────────────────────────────────────────────────

describe('crossRefBadge', () => {
  it('renders the badge with the given label when show is true', () => {
    const html = crossRefBadge(true, 'also a component');
    expect(html).toContain('also a component');
  });

  it('renders nothing when show is false', () => {
    expect(crossRefBadge(false, 'also a component')).toBe('');
  });

  it('escapes the label', () => {
    const html = crossRefBadge(true, '<b>x</b>');
    expect(html).not.toContain('<b>');
    expect(html).toContain('&lt;b&gt;');
  });
});
