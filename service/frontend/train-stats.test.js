import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';

// ── due-today display count (#186) ─────────────────────────────────────────
// Mirrors dueDisplayCount in train.js: the backend may serve a not-yet-due
// "session extension" card to avoid immediately repeating a just-answered
// word; that card isn't counted in stats.due_today, so the displayed
// remaining count must add 1 back in when such a card is being shown.

function dueDisplayCount(stats, sessionExtension, newWordIntro = false) {
  return stats.due_today + (stats.hmm_due_today || 0) + (stats.components_due_today || 0)
    + (sessionExtension ? 1 : 0) + (newWordIntro ? 1 : 0);
}

describe('dueDisplayCount', () => {
  it('sums due_today, hmm_due_today, and components_due_today', () => {
    const stats = { due_today: 3, hmm_due_today: 2, components_due_today: 1 };
    expect(dueDisplayCount(stats, false)).toBe(6);
  });

  it('treats missing hmm/component counts as zero', () => {
    expect(dueDisplayCount({ due_today: 5 }, false)).toBe(5);
  });

  it('adds 1 when the current card is a session extension (non-due) card', () => {
    const stats = { due_today: 1, hmm_due_today: 0, components_due_today: 0 };
    expect(dueDisplayCount(stats, true)).toBe(2);
  });

  it('does not inflate the count when session extension is false', () => {
    const stats = { due_today: 0, hmm_due_today: 0, components_due_today: 0 };
    expect(dueDisplayCount(stats, false)).toBe(0);
  });

  it('adds 1 when the current card is a new-word introduction (issue #206)', () => {
    // The word being introduced has first_seen_at IS NULL so it is NOT counted
    // in stats.due_today.  The display must still show 1 so the user sees the
    // card they are actively working on reflected in the counter.
    const stats = { due_today: 0, hmm_due_today: 0, components_due_today: 0 };
    expect(dueDisplayCount(stats, false, true)).toBe(1);
  });

  it('combines session-extension and new-word-intro additions', () => {
    const stats = { due_today: 2, hmm_due_today: 0, components_due_today: 0 };
    expect(dueDisplayCount(stats, true, true)).toBe(4);
  });
});

// ── Success-screen advance/introduce-new-word button state ────────────────
// Mirrors successAdvanceState in train-stats.js. Both success-screen render
// paths in train-card.js (the up-front due_today===0 branch, and the
// "no words available" 404-fallback branch) must derive introduce-new-btn
// visibility from this single function so they can't drift apart — a
// mismatch here previously left users with no clickable button once their
// vocabulary was too small for the 10/20/30 advance buttons to ever enable.

function successAdvanceState(stats) {
  const allAdvanceDisabled = (stats?.available_to_advance || 0) === 0;
  const hasUnseen = (stats?.has_unseen || 0) > 0 || (stats?.new_available || 0) > 0;
  return {
    allAdvanceDisabled,
    showIntroduceNew: allAdvanceDisabled && hasUnseen && !stats?.new_pause,
    pause: hasUnseen ? newPauseMessage(stats) : null,
  };
}

describe('successAdvanceState', () => {
  it('enables advance buttons when seen words exist (even fewer than 10)', () => {
    const stats = { available_to_advance: 5, new_available: 0 };
    expect(successAdvanceState(stats)).toEqual({ allAdvanceDisabled: false, showIntroduceNew: false, pause: null });
  });

  it('enables advance buttons with many seen words available', () => {
    const stats = { available_to_advance: 12, new_available: 5 };
    expect(successAdvanceState(stats)).toEqual({ allAdvanceDisabled: false, showIntroduceNew: false, pause: null });
  });

  it('shows introduce-new when no seen words to advance but unseen words exist', () => {
    const stats = { available_to_advance: 0, new_available: 3 };
    expect(successAdvanceState(stats)).toEqual({ allAdvanceDisabled: true, showIntroduceNew: true, pause: null });
  });

  it('hides introduce-new when nothing at all is available', () => {
    const stats = { available_to_advance: 0, new_available: 0 };
    expect(successAdvanceState(stats)).toEqual({ allAdvanceDisabled: true, showIntroduceNew: false, pause: null });
  });

  it('treats missing fields as zero (small brand-new account)', () => {
    expect(successAdvanceState({})).toEqual({ allAdvanceDisabled: true, showIntroduceNew: false, pause: null });
  });

  it('shows introduce-new via has_unseen when cap is exhausted and no seen words remain', () => {
    const stats = { available_to_advance: 0, new_available: 0, has_unseen: 1 };
    expect(successAdvanceState(stats)).toEqual({ allAdvanceDisabled: true, showIntroduceNew: true, pause: null });
  });

  it('hides introduce-new and gives the reason while a baseline pauses new words (#703)', () => {
    const new_pause = { reason: 'struggling', value: 12, limit: 10 };
    expect(successAdvanceState({ available_to_advance: 0, has_unseen: 1, new_pause })).toEqual({
      allAdvanceDisabled: true,
      showIntroduceNew: false,
      pause: { key: 'statsBar.newPausedStruggling', params: { value: 12, limit: 10 } },
    });
    // Without unseen words there is nothing to pause.
    expect(successAdvanceState({ available_to_advance: 0, has_unseen: 0, new_pause }).pause).toBeNull();
  });
});

// ── End-of-session comeback info ──────────────────────────────────────────────
// Mirror computeDayStreak and dueTomorrowCount in train.js.

function computeDayStreak(days, today) {
  const trained = new Set((days || []).filter(d => d.attempts > 0).map(d => d.date));
  let streak = 0;
  const cur = new Date(today + 'T00:00:00Z');
  while (trained.has(cur.toISOString().slice(0, 10))) {
    streak++;
    cur.setUTCDate(cur.getUTCDate() - 1);
  }
  return streak;
}

function dueTomorrowCount(dates, tomorrow) {
  const hit = (dates || []).find(d => d.date === tomorrow);
  return hit ? hit.count : 0;
}

describe('computeDayStreak', () => {
  it('counts consecutive days ending today', () => {
    const days = [
      { date: '2026-08-13', attempts: 5 },
      { date: '2026-08-14', attempts: 2 },
      { date: '2026-08-15', attempts: 9 },
    ];
    expect(computeDayStreak(days, '2026-08-15')).toBe(3);
  });

  it('breaks the streak at a gap', () => {
    const days = [
      { date: '2026-08-12', attempts: 5 },
      { date: '2026-08-14', attempts: 2 },
      { date: '2026-08-15', attempts: 1 },
    ];
    expect(computeDayStreak(days, '2026-08-15')).toBe(2);
  });

  it('ignores zero-attempt days', () => {
    const days = [
      { date: '2026-08-14', attempts: 0 },
      { date: '2026-08-15', attempts: 1 },
    ];
    expect(computeDayStreak(days, '2026-08-15')).toBe(1);
  });

  it('returns 0 when today has no training', () => {
    expect(computeDayStreak([{ date: '2026-08-14', attempts: 3 }], '2026-08-15')).toBe(0);
  });

  it('handles unordered input and month boundaries', () => {
    const days = [
      { date: '2026-09-01', attempts: 1 },
      { date: '2026-08-31', attempts: 4 },
    ];
    expect(computeDayStreak(days, '2026-09-01')).toBe(2);
  });

  it('handles empty and missing input', () => {
    expect(computeDayStreak([], '2026-08-15')).toBe(0);
    expect(computeDayStreak(null, '2026-08-15')).toBe(0);
  });
});

describe('dueTomorrowCount', () => {
  const dates = [
    { date: '2026-08-15', count: 4 },
    { date: '2026-08-16', count: 7 },
  ];

  it('finds the count for tomorrow', () => {
    expect(dueTomorrowCount(dates, '2026-08-16')).toBe(7);
  });

  it('returns 0 when tomorrow has no due words', () => {
    expect(dueTomorrowCount(dates, '2026-08-17')).toBe(0);
  });

  it('handles empty and missing input', () => {
    expect(dueTomorrowCount([], '2026-08-16')).toBe(0);
    expect(dueTomorrowCount(null, '2026-08-16')).toBe(0);
  });
});

// ── new-words pause notice (#484, #703) ─────────────────────────────────────
// Mirrors NEW_PAUSE_KEYS and newPauseMessage in train-stats.js.

const NEW_PAUSE_KEYS = {
  accuracy: 'statsBar.newPaused',
  lapsed: 'statsBar.newPausedLapsed',
  due_today: 'statsBar.newPausedDueToday',
  struggling: 'statsBar.newPausedStruggling',
  learning: 'statsBar.newPausedLearning',
  new_bucket: 'statsBar.newPausedNewBucket',
};

function newPauseMessage(stats) {
  const pause = stats?.new_pause;
  if (!pause || !NEW_PAUSE_KEYS[pause.reason]) return null;
  return { key: NEW_PAUSE_KEYS[pause.reason], params: { value: pause.value, limit: pause.limit } };
}

describe('newPauseMessage', () => {
  it('returns null when new words are not paused', () => {
    expect(newPauseMessage({ new_today: 1 })).toBeNull();
    expect(newPauseMessage(null)).toBeNull();
  });

  it('returns the message of each reason with value and limit, also for 0', () => {
    for (const [reason, key] of [
      ['accuracy', 'statsBar.newPaused'],
      ['lapsed', 'statsBar.newPausedLapsed'],
      ['due_today', 'statsBar.newPausedDueToday'],
      ['struggling', 'statsBar.newPausedStruggling'],
      ['learning', 'statsBar.newPausedLearning'],
      ['new_bucket', 'statsBar.newPausedNewBucket'],
    ]) {
      expect(newPauseMessage({ new_pause: { reason, value: 12, limit: 0 } }))
        .toEqual({ key, params: { value: 12, limit: 0 } });
    }
  });

  it('returns null for a reason that this page does not know', () => {
    expect(newPauseMessage({ new_pause: { reason: 'other', value: 1, limit: 0 } })).toBeNull();
  });
});

// ── Redesign session bar / all-done helpers ──────────────────────────────────
// Inlined from train-stats.js (sessionProgress lives in app.js).
// sessionProgress returns the session bar's "X of Y today" numbers: answers
// given today against answers plus the cards still due.
function sessionProgress(doneToday, dueLeft) {
  const done = Math.max(0, doneToday || 0);
  const total = done + Math.max(0, dueLeft || 0);
  return { done, total, pct: total > 0 ? Math.round((done / total) * 100) : 0 };
}

// weekGrid returns the 7 days ending at `today` (YYYY-MM-DD) for the all-done
// streak card. weekday is 0 = Monday … 6 = Sunday.
function weekGrid(days, today) {
  const trained = new Set((days || []).filter(d => d.attempts > 0).map(d => d.date));
  const out = [];
  const cur = new Date(today + 'T00:00:00Z');
  cur.setUTCDate(cur.getUTCDate() - 6);
  for (let i = 0; i < 7; i++) {
    const date = cur.toISOString().slice(0, 10);
    out.push({ date, weekday: (cur.getUTCDay() + 6) % 7, trained: trained.has(date), today: date === today });
    cur.setUTCDate(cur.getUTCDate() + 1);
  }
  return out;
}

describe('sessionProgress', () => {
  it('counts answers today against answers plus what is still due', () => {
    expect(sessionProgress(3, 7)).toEqual({ done: 3, total: 10, pct: 30 });
  });

  it('is complete when nothing is due', () => {
    expect(sessionProgress(12, 0)).toEqual({ done: 12, total: 12, pct: 100 });
  });

  it('is empty before the first answer', () => {
    expect(sessionProgress(0, 0)).toEqual({ done: 0, total: 0, pct: 0 });
    expect(sessionProgress(undefined, 5)).toEqual({ done: 0, total: 5, pct: 0 });
  });
});

describe('weekGrid', () => {
  it('returns the 7 days ending today with their weekday and trained flag', () => {
    const days = [
      { date: '2026-09-30', attempts: 4 },
      { date: '2026-09-28', attempts: 2 },
      { date: '2026-09-27', attempts: 0 },
    ];
    const grid = weekGrid(days, '2026-09-30');
    expect(grid).toHaveLength(7);
    expect(grid[0].date).toBe('2026-09-24');
    expect(grid[6]).toEqual({ date: '2026-09-30', weekday: 2, trained: true, today: true });
    expect(grid[4]).toEqual({ date: '2026-09-28', weekday: 0, trained: true, today: false });
    expect(grid[3].trained).toBe(false);
    expect(grid[5].trained).toBe(false);
  });
});
