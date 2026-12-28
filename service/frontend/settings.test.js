import { describe, it, expect, beforeEach } from 'vitest';
import { loadFrontend, pendingFetch } from '../../test-helpers/load-frontend.js';
import coverageCases from '../db/testdata/coverage_cases.json';

const page = loadFrontend(['i18n.js', 'app.js', 'settings.js'], [
  'parseModeRangeForUI', 'modeRangeValue', 'computeCoverageSelection', 'localValidationError',
  'stepNumberValue', 't', 'updateComponentCoverageSummary', 'componentCoverageData',
  'componentCoverageWordCounts', 'componentCoverageTotalWords', 'componentCoverageTrainedCharacters',
  'settingsPayload',
], { html: 'settings.html', fetch: pendingFetch });
const {
  parseModeRangeForUI, modeRangeValue, computeCoverageSelection, localValidationError,
  stepNumberValue, t, settingsPayload,
} = page;

describe('parseModeRangeForUI', () => {
  it('falls back to the default range when value is empty (unset)', () => {
    expect(parseModeRangeForUI('', 'new,50-69')).toEqual({ off: false, from: 'new', to: '50-69' });
  });

  it('parses an explicit "from,to" range', () => {
    expect(parseModeRangeForUI('50-69,85-100', 'new,50-69')).toEqual({ off: false, from: '50-69', to: '85-100' });
  });

  it('reports off=true for the literal "off" value, ignoring the default', () => {
    expect(parseModeRangeForUI('off', 'new,50-69')).toEqual({ off: true, from: '', to: '' });
  });
});

describe('modeRangeValue', () => {
  it('returns "off" when the mode is disabled, ignoring bucket selects', () => {
    expect(modeRangeValue(true, 'new', '85-100')).toBe('off');
  });

  it('joins the from/to buckets with a comma when enabled', () => {
    expect(modeRangeValue(false, 'new', '50-69')).toBe('new,50-69');
  });

  it('round-trips through parseModeRangeForUI for an explicit range', () => {
    const value = modeRangeValue(false, '70-84', '85-100');
    expect(parseModeRangeForUI(value, 'new,50-69')).toEqual({ off: false, from: '70-84', to: '85-100' });
  });
});

// ── computeCoverageSelection ─────────────────────────────────────────────────
// The cases are shared with selectComponentsForCoverage in
// service/db/components.go.

describe('computeCoverageSelection', () => {
  it.each(coverageCases)('$name', c => {
    const r = computeCoverageSelection(c.components, c.word_component_counts, c.total_words, c.target_pct);
    expect([...r.selectedCharacters]).toEqual(c.want);
    expect(r.selectedCount).toBe(c.want.length);
    expect(r.totalComponents).toBe(c.components.length);
  });
});

describe('updateComponentCoverageSummary (issue #352)', () => {
  // 日 and 女 cover the words 1 and 2 alone. 月 is needed only for word 3.
  beforeEach(() => {
    page.componentCoverageData = [
      { character: '日', word_ids: [1] },
      { character: '女', word_ids: [2] },
      { character: '月', word_ids: [3] },
    ];
    page.componentCoverageWordCounts = { 1: 1, 2: 1, 3: 1 };
    page.componentCoverageTotalWords = 3;
    page.componentCoverageTrainedCharacters = [];
  });

  const summary = (target, trained) => {
    page.componentCoverageTrainedCharacters = trained;
    document.getElementById('component-coverage-threshold').value = target;
    page.updateComponentCoverageSummary();
    return document.getElementById('component-coverage-summary').textContent;
  };

  it('counts trained components that the target does not need', () => {
    expect(summary('60', ['日', '月', '女'])).toContain(t('settings.outOfScopeNote', { n: 1 }));
  });

  it('counts none when the target needs every trained component or none is trained', () => {
    expect(summary('100', ['日', '月'])).toContain(t('settings.outOfScopeNote', { n: 0 }));
    expect(summary('60', [])).toContain(t('settings.outOfScopeNote', { n: 0 }));
  });

  it('shows how many components the target needs', () => {
    expect(summary('60', [])).toContain(t('settings.coverageSummary', { selected: 2, total: 3, pct: 67, target: 60, words: 3 }));
  });

  it('says that every component is added without a target', () => {
    expect(summary('0', [])).toContain(t('settings.allComponentsAdded', { n: 3 }));
  });
});

// ── settingsPayload ─────────────────────────────────────────────────────────
// Issue #704: a save sends only the fields of the changed section.
describe('settingsPayload', () => {
  const sections = [...document.querySelectorAll('[data-settings-autosave]')];

  it('sends only the fields of the section', () => {
    expect(Object.keys(settingsPayload('lang')).sort()).toEqual(['primary_lang', 'secondary_lang', 'show_traditional']);
    expect(Object.keys(settingsPayload('accept-mode'))).toEqual(['accept_correct_mode']);
    expect(Object.keys(settingsPayload('cycle')).sort())
      .toEqual(['cycle_advance_on_known_only', 'cycle_advance_on_success_only', 'cycle_sequence']);
    expect(Object.keys(settingsPayload('audio'))).toEqual(['autoplay_always']);
    expect(Object.keys(settingsPayload('keyboard')).sort()).toEqual(['autofocus_desktop', 'autofocus_mobile']);
    expect(Object.keys(settingsPayload('subwords'))).toEqual(['auto_subwords']);
    expect(Object.keys(settingsPayload('component-threshold'))).toEqual(['component_coverage_threshold']);
  });

  it('has no field in two groups', () => {
    const groups = [...new Set(sections.map(el => el.dataset.settingsAutosave))];
    const fields = groups.flatMap(g => Object.keys(settingsPayload(g)));
    expect(fields.length).toBeGreaterThan(60);
    expect(fields.filter((f, i) => fields.indexOf(f) !== i)).toEqual([]);
  });

  it('changes its payload when any control of the section changes', () => {
    for (const section of sections) {
      const group = section.dataset.settingsAutosave;
      for (const el of section.querySelectorAll('input[type="checkbox"], input[type="number"]')) {
        const before = JSON.stringify(settingsPayload(group));
        const old = [el.checked, el.value];
        if (el.type === 'checkbox') el.checked = !el.checked;
        else el.value = '7';
        expect(JSON.stringify(settingsPayload(group)), `${group}: #${el.id}`).not.toBe(before);
        [el.checked, el.value] = old;
      }
    }
  });
});

// ── localValidationError ────────────────────────────────────────────────────
// Auto-save runs this per-group check before submitting so a card only blocks on the concern it owns.

describe('localValidationError', () => {
  it('rejects equal primary/secondary languages for the lang group', () => {
    expect(localValidationError('lang', { primary_lang: 'en', secondary_lang: 'en' }))
      .toBe('Primary and secondary languages must differ.');
  });

  it('allows an empty secondary language for the lang group', () => {
    expect(localValidationError('lang', { primary_lang: 'en', secondary_lang: '' })).toBeNull();
  });

  it('rejects max_new_words_per_day below 1 for the daily group', () => {
    expect(localValidationError('daily', { max_new_words_per_day: 0 }))
      .toBe('New words per day must be at least 1.');
  });

  it('rejects an out-of-range gamification_frequency for the gamification group', () => {
    expect(localValidationError('gamification', { gamification_frequency: 1500 }))
      .toBe('Frequency must be between 1 and 1440 minutes.');
  });

  it('rejects an out-of-range component_coverage_threshold for the component-threshold group', () => {
    expect(localValidationError('component-threshold', { component_coverage_threshold: 150 }))
      .toBe('Threshold must be between 0 and 100.');
  });

  it('does not cross-validate a different group\'s concern', () => {
    // A stale-invalid gamification_frequency must not block a daily-group save.
    expect(localValidationError('daily', { max_new_words_per_day: 5, gamification_frequency: 9999 })).toBeNull();
  });

  it('returns null for an unrecognised group', () => {
    expect(localValidationError('mode', { primary_lang: 'en', secondary_lang: 'en' })).toBeNull();
  });
});

// ── stepNumberValue (redesign − value + stepper) ─────────────────────────────

describe('stepNumberValue', () => {
  it('adds and subtracts one step', () => {
    expect(stepNumberValue('5', 1, 1, 50, 1)).toBe('6');
    expect(stepNumberValue('5', -1, 1, 50, 1)).toBe('4');
  });

  it('clamps to min and max', () => {
    expect(stepNumberValue('1', -1, 1, 50, 1)).toBe('1');
    expect(stepNumberValue('50', 1, 1, 50, 1)).toBe('50');
  });

  it('supports decimal and larger steps without float noise', () => {
    expect(stepNumberValue('0.5', 1, 0, 100, 0.5)).toBe('1');
    expect(stepNumberValue('1.5', 1, 0, 100, 0.5)).toBe('2');
    expect(stepNumberValue('20', 1, 0, 100, 5)).toBe('25');
  });

  it('starts from min when the field is empty or invalid', () => {
    expect(stepNumberValue('', 1, 0, 100, 5)).toBe('5');
    expect(stepNumberValue('abc', -1, 1, 50, 1)).toBe('1');
  });
});
