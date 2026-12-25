import { describe, it, expect } from 'vitest';
import { loadFrontend } from '../../test-helpers/load-frontend.js';

const {
  wizardLevelLabel, wizardLevels, wizardBands, wizardPlan, wizardEstimate, wizardToggleLang,
  wizardSettingsPatch, wizardLangSettings, wizardTopics, wizardTopicMatches, wizardSteps,
  wizardImportGroups, wizardTagLabel, wizardFileLangs,
} = loadFrontend(['i18n.js', 'app.js', 'import-lists.js', 'onboarding-wizard.js'], [
  'wizardLevelLabel', 'wizardLevels', 'wizardBands', 'wizardPlan', 'wizardEstimate',
  'wizardToggleLang', 'wizardSettingsPatch', 'wizardLangSettings', 'wizardTopics',
  'wizardTopicMatches', 'wizardSteps', 'wizardImportGroups', 'wizardTagLabel',
  'wizardFileLangs',
]);

const lib = [
  ...[500, 772, 973, 1000, 1071, 1140].map((n, i) => ({ name: `hsk3-${i + 1}`, word_count: n })),
  { name: 'hsk3-7', word_count: 5636 },
  ...[150, 150, 300, 600, 1300, 2500].map((n, i) => ({ name: `hsk2-${i + 1}`, word_count: n })),
  { name: 'food', word_count: 20 },
];

describe('wizardLevels', () => {
  it('returns the levels of one HSK version, lowest first, with live word counts', () => {
    const levels = wizardLevels([...lib].reverse(), 3);
    expect(levels.map(l => l.level)).toEqual([1, 2, 3, 4, 5, 6, 7]);
    expect(levels[0]).toEqual({ level: 1, tag: 'hsk3-1', words: 500 });
    expect(levels[6].words).toBe(5636);
  });

  it('ignores other versions and unrelated tags', () => {
    expect(wizardLevels(lib, 2).map(l => l.tag)).toEqual(['hsk2-1', 'hsk2-2', 'hsk2-3', 'hsk2-4', 'hsk2-5', 'hsk2-6']);
    expect(wizardLevels([{ name: 'hsk3' }, { name: 'xhsk3-1' }], 3)).toEqual([]);
  });
});

describe('wizardLevelLabel', () => {
  it('shows HSK 3.0 level 7 as the combined 7–9 list', () => {
    expect(wizardLevelLabel(3, 7)).toBe('7–9');
    expect(wizardLevelLabel(3, 2)).toBe('2');
    expect(wizardLevelLabel(2, 6)).toBe('6');
  });
});

describe('wizardBands', () => {
  it('splits HSK 3.0 into beginner 1–3, intermediate 4–6 and advanced 7–9', () => {
    const bands = wizardBands(3, wizardLevels(lib, 3));
    expect(bands.map(b => [b.id, b.levels.map(l => l.level)])).toEqual([['beg', [1, 2, 3]], ['int', [4, 5, 6]], ['adv', [7]]]);
  });

  it('splits HSK 2.0 into pairs of levels', () => {
    const bands = wizardBands(2, wizardLevels(lib, 2));
    expect(bands.map(b => b.levels.map(l => l.level))).toEqual([[1, 2], [3, 4], [5, 6]]);
  });

  it('drops bands that have no list in the library', () => {
    const bands = wizardBands(3, wizardLevels([{ name: 'hsk3-1', word_count: 5 }], 3));
    expect(bands.map(b => b.id)).toEqual(['beg']);
  });
});

describe('wizardPlan', () => {
  const levels = wizardLevels(lib, 3);
  const beg = wizardBands(3, levels)[0].levels;
  const int = wizardBands(3, levels)[1].levels;

  it('starting at the lowest level imports the whole band and nothing below', () => {
    const plan = wizardPlan(levels, beg, 1, 'known');
    expect(plan.learn.map(l => l.level)).toEqual([1, 2, 3]);
    expect(plan.lower).toEqual([]);
    expect(plan.words).toBe(2245);
  });

  it('starting higher learns from the start level to the end of the band', () => {
    const plan = wizardPlan(levels, beg, 2, 'known');
    expect(plan.learn.map(l => l.level)).toEqual([2, 3]);
    expect(plan.lower.map(l => l.level)).toEqual([1]);
    expect(plan.words).toBe(772 + 973);
  });

  it('counts the lower levels only when they are learned too', () => {
    expect(wizardPlan(levels, int, 5, 'known').words).toBe(1071 + 1140);
    expect(wizardPlan(levels, int, 5, 'review').words).toBe(1071 + 1140);
    const all = wizardPlan(levels, int, 5, 'include');
    expect(all.lowerWords).toBe(500 + 772 + 973 + 1000);
    expect(all.words).toBe(1071 + 1140 + all.lowerWords);
  });
});

describe('wizardEstimate', () => {
  it('estimates minutes per day and days to finish', () => {
    expect(wizardEstimate(10, 500)).toEqual({ minutes: 15, days: 50 });
    expect(wizardEstimate(5, 8)).toEqual({ minutes: 8, days: 2 });
    expect(wizardEstimate(30, 2245)).toEqual({ minutes: 45, days: 75 });
  });
});

describe('wizardToggleLang', () => {
  it('adds and removes a language', () => {
    expect(wizardToggleLang(['en'], 'de')).toEqual(['en', 'de']);
    expect(wizardToggleLang(['en', 'de'], 'en')).toEqual(['de']);
  });

  it('never removes the last language', () => {
    expect(wizardToggleLang(['en'], 'en')).toEqual(['en']);
  });
});

describe('wizardLangSettings', () => {
  it('uses one chosen language as primary with no secondary', () => {
    expect(wizardLangSettings({ primary_lang: 'en', secondary_lang: 'de' }, ['de']))
      .toEqual({ primary_lang: 'de', secondary_lang: '' });
  });

  it('keeps the current primary language when both are chosen', () => {
    expect(wizardLangSettings({ primary_lang: 'de', secondary_lang: '' }, ['en', 'de']))
      .toEqual({ primary_lang: 'de', secondary_lang: 'en' });
  });

  it('changes nothing without a choice', () => {
    expect(wizardLangSettings({ primary_lang: 'en' }, undefined)).toEqual({});
  });
});

describe('wizardSettingsPatch', () => {
  it('sets the meaning languages as primary/secondary language', () => {
    const patch = wizardSettingsPatch({ primary_lang: 'en', secondary_lang: 'de' }, { pace: 5, game: true, audio: true, langs: ['en'] });
    expect(patch.primary_lang).toBe('en');
    expect(patch.secondary_lang).toBe('');
  });

  it('keeps every other setting and applies pace, gamification and audio', () => {
    const current = { max_new_words_per_day: 5, gamification_enabled: true, autoplay_always: false, blur_pinyin: true };
    expect(wizardSettingsPatch(current, { pace: 20, game: false, audio: true })).toEqual({
      max_new_words_per_day: 20, gamification_enabled: false, autoplay_always: true, blur_pinyin: true,
    });
  });
});

const topicLib = [
  ...lib,
  { name: 'topic-travel', word_count: 40 },
  { name: 'topic-food', word_count: 60 },
  { name: 'topic-e2eother', word_count: 5 },
];

describe('wizardTopics', () => {
  it('lists only topic-* tags, sorted by label, with Chinese names', () => {
    const topics = wizardTopics(topicLib);
    expect(topics.map(tp => tp.id)).toEqual(['e2eother', 'food', 'travel']);
    expect(topics[1]).toEqual({ id: 'food', tag: 'topic-food', label: 'Food', zh: '食物', words: 60 });
  });

  it('falls back to the capitalised id for a topic without a Chinese name', () => {
    const [topic] = wizardTopics([{ name: 'topic-e2eother' }]);
    expect(topic).toMatchObject({ label: 'E2eother', zh: '', words: 0 });
  });

  it('is empty when the library has no topics', () => {
    expect(wizardTopics(lib)).toEqual([]);
  });
});

describe('wizardTopicMatches', () => {
  const food = { id: 'food', label: 'Food', zh: '食物' };
  it('matches everything for an empty query', () => {
    expect(wizardTopicMatches(food, '  ')).toBe(true);
  });

  it('matches the English name case-insensitively and the Chinese name', () => {
    expect(wizardTopicMatches(food, 'FOO')).toBe(true);
    expect(wizardTopicMatches(food, '食')).toBe(true);
    expect(wizardTopicMatches(food, 'travel')).toBe(false);
  });
});

describe('wizardSteps', () => {
  it('has a topics step only when the library has topics', () => {
    expect(wizardSteps(true)).toEqual(['version', 'level', 'topics', 'pace']);
    expect(wizardSteps(false)).toEqual(['version', 'level', 'pace']);
  });
});

describe('wizardImportGroups', () => {
  const levels = wizardLevels(lib, 3);
  const beg = wizardBands(3, levels)[0].levels;

  it('imports learn levels first, then lower levels in their mode, then topics', () => {
    const plan = wizardPlan(levels, beg, 2, 'known');
    expect(wizardImportGroups(plan, 'known', ['topic-food'])).toEqual([
      { tags: ['hsk3-2', 'hsk3-3'], mode: 'include' },
      { tags: ['hsk3-1'], mode: 'known' },
      { tags: ['topic-food'], mode: 'include' },
    ]);
  });

  it('leaves out groups that have no lists', () => {
    const plan = wizardPlan(levels, beg, 1, 'known');
    expect(wizardImportGroups(plan, 'known', [])).toEqual([{ tags: ['hsk3-1', 'hsk3-2', 'hsk3-3'], mode: 'include' }]);
  });
});

describe('wizardTagLabel', () => {
  it('names HSK lists and topics for the done screen', () => {
    expect(wizardTagLabel('hsk3-1')).toBe('HSK 3.0 · 1');
    expect(wizardTagLabel('hsk3-7')).toBe('HSK 3.0 · 7–9');
    expect(wizardTagLabel('hsk2-6')).toBe('HSK 2.0 · 6');
    expect(wizardTagLabel('topic-food')).toBe('Food');
  });
});

// ── wizardFileLangs ──────────────────────────────────────────────────────────
// A CSV or Anki import trains the
// languages of its file (only en and de are meaning languages), else the
// languages picked on the library screen.

describe('wizardFileLangs', () => {
  it('uses English and German from the file, English first', () => {
    expect(wizardFileLangs(['de', 'fr', 'en'], ['en'])).toEqual(['en', 'de']);
    expect(wizardFileLangs(['de'], ['en'])).toEqual(['de']);
  });
  it('falls back to the picked languages when the file has neither', () => {
    expect(wizardFileLangs(['fr'], ['en'])).toEqual(['en']);
    expect(wizardFileLangs([], ['de'])).toEqual(['de']);
  });
});
