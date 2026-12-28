// Shared utilities used by both train.js and vocab.js

// Accuracy/attempt tier definitions — mirrors the progressive mode ladder.
const TIERS = [
  { key: 'new',    label: 'New',        i18nKey: 'tier.new',        desc: 'Learning phase',   color: '#8b5cf6', pill: 'bg-violet-100 text-violet-700', icon: '🌰', tile: '#f5f3ff', soft: '#ede9fe', fg: '#6d28d9' },
  { key: '0-49',   label: 'Struggling', i18nKey: 'tier.struggling', desc: 'EN → ZH',          color: '#ef4444', pill: 'bg-red-100 text-red-700',    icon: '🌱', tile: '#fef2f2', soft: '#fee2e2', fg: '#b91c1c' },
  { key: '50-69',  label: 'Learning',   i18nKey: 'tier.learning',   desc: 'ZH + Pinyin → EN', color: '#f59e0b', pill: 'bg-amber-100 text-amber-700', icon: '🌿', tile: '#fffbeb', soft: '#fef3c7', fg: '#b45309' },
  { key: '70-84',  label: 'Practicing', i18nKey: 'tier.practicing', desc: 'ZH → EN',          color: '#3b82f6', pill: 'bg-blue-100 text-blue-700',   icon: '🌳', tile: '#eff6ff', soft: '#dbeafe', fg: '#1d4ed8' },
  { key: '85-100', label: 'Mastered',   i18nKey: 'tier.mastered',   desc: 'All modes',        color: '#22c55e', pill: 'bg-green-100 text-green-700', icon: '🌸', tile: '#f0fdf4', soft: '#dcfce7', fg: '#15803d' },
];

// sessionProgress returns a session bar's (Train, Pinyin) "X of Y today" numbers: answers
// given today against answers plus the cards still due.
function sessionProgress(doneToday, dueLeft) {
  const done = Math.max(0, doneToday || 0);
  const total = done + Math.max(0, dueLeft || 0);
  return { done, total, pct: total > 0 ? Math.round((done / total) * 100) : 0 };
}

// Builds a single icon for the word's current tier — the compact inline
// indicator shown on every result screen (vocab word, HMM, component).
// Pure — testable in isolation. The celebration screen builds its own
// old/new icon pair directly (via TIERS) since it crossfades between them.
function tierIconHTML(tier, prevTier) {
  if (!tier) return '';
  const entry = TIERS.find(e => e.label === tier);
  if (!entry) return '';
  const changed = !!prevTier && prevTier !== tier;
  const cls = 'tier-icon' + (changed ? ' tier-icon-changed' : '');
  return `<span class="${cls}" title="${escHtml(tier)}">${entry.icon}</span>`;
}

// Whether the answer input may take focus on its own. Touch devices
// (pointer: coarse) follow the mobile setting, all others the desktop one,
// because focus opens the on-screen keyboard (issue #529).
function shouldAutofocus(st) {
  const touch = window.matchMedia('(pointer: coarse)').matches;
  return touch ? !!st?.autofocus_mobile : st?.autofocus_desktop !== false;
}

// Renders the single current-tier icon into a container element. Caller is
// responsible for show()/hide()'ing the element based on whether a tier is
// present. Shared by train.js's vocab/HMM/component result screens so the
// bucket indicator isn't reimplemented per card type.
function renderTierIcon(el, tier, prevTier) {
  if (!el) return;
  el.innerHTML = tierIconHTML(tier, prevTier);
}

// Returns the TIERS entry for a word, or null for brand-new words (0 attempts).
// Must stay in sync with tierFilter (db/db.go) and AccBuckets (GetWordStats).
//   New       : learning_new_word = true
//   Mastered  : ≥10 attempts AND acc ≥ 85 %
//   Practicing: ≥10 attempts AND 70 % ≤ acc < 85 %
//   Learning  : ≥3 attempts  AND acc ≥ 50 % (but not qualifying for Practicing/Mastered)
//   Struggling: everything else (< 3 attempts OR acc < 50 %)
function wordTier(totalCorrect, totalAttempts, learningNewWord, streakBonus) {
  if (totalAttempts === 0) return null;
  if (learningNewWord) return TIERS[0]; // "New"
  const acc = (totalCorrect + (streakBonus || 0)) / totalAttempts;
  if (totalAttempts >= 10 && acc >= 0.85) return TIERS[4];
  if (totalAttempts >= 10 && acc >= 0.70) return TIERS[3];
  if (totalAttempts >= 3  && acc >= 0.50) return TIERS[2];
  return TIERS[1];
}

function getModeLabel(mode) {
  return t('modeLabel.' + mode) || mode;
}

// Every request gives up after API_TIMEOUT_MS, so a request that does not
// answer can't keep a button disabled. Slow calls (LLM, DeepL, uploads,
// imports) pass timeoutMs: API_SLOW_TIMEOUT_MS, the server's WriteTimeout.
// A caller's signal cancels the request (see latestRequest).
const API_TIMEOUT_MS = 15000;
const API_SLOW_TIMEOUT_MS = 60000;

// ── Last client error for bug reports (issue #581) ──────────────────────────
// The last error shown to the user, with its failed API call, is kept in
// sessionStorage so the report dialog can offer to add it to an issue.

const CLIENT_ERROR_KEY = 'lastClientError';
const CLIENT_ERROR_MAX_AGE_MS = 30 * 60 * 1000;

// The last failed apiFetch call, matched to the toast by its message.
let lastApiError = null;

// clientErrorEntry builds the stored record. Pure for unit testing. An API
// error keeps its failed call; a script error keeps its first stack lines.
function clientErrorEntry(message, err, page, now) {
  const call = err?.call || null;
  return {
    message: String(message || err?.message || ''),
    time: now.toISOString(),
    page,
    call,
    stack: !call && err?.stack ? String(err.stack).split('\n').slice(0, 6).join('\n') : '',
  };
}

// formatClientError turns a stored record into the read-only report text.
function formatClientError(entry) {
  const lines = [`Error: ${entry.message}`];
  if (entry.call) lines.push(`Request: ${entry.call.method} ${entry.call.path} → ${entry.call.status}`);
  lines.push(`Page: ${entry.page}`, `Time: ${entry.time}`);
  if (entry.stack) lines.push('Stack:', entry.stack);
  return lines.join('\n');
}

// recentClientError returns the record if it is from the last 30 minutes.
function recentClientError(entry, nowMs) {
  if (!entry || !entry.time) return null;
  const age = nowMs - Date.parse(entry.time);
  return age >= 0 && age <= CLIENT_ERROR_MAX_AGE_MS ? entry : null;
}

function recordClientError(message, err) {
  if (!err && lastApiError && lastApiError.message === message) err = lastApiError;
  const entry = clientErrorEntry(message, err, location.pathname, new Date());
  try { sessionStorage.setItem(CLIENT_ERROR_KEY, JSON.stringify(entry)); } catch (_) {}
}

function readRecentClientError() {
  try {
    return recentClientError(JSON.parse(sessionStorage.getItem(CLIENT_ERROR_KEY)), Date.now());
  } catch (_) {
    return null;
  }
}

window.addEventListener('error', e => recordClientError(e.message, e.error));
window.addEventListener('unhandledrejection', e => {
  if (!isAbortError(e.reason)) recordClientError(e.reason?.message || String(e.reason), e.reason);
});

async function apiFetch(path, options = {}) {
  const { timeoutMs = API_TIMEOUT_MS, signal, ...rest } = options;
  // The query string is left out: it can hold search text.
  const call = { method: (rest.method || 'GET').toUpperCase(), path: path.split('?')[0] };
  const ctrl = new AbortController();
  let timedOut = false;
  const timer = setTimeout(() => { timedOut = true; ctrl.abort(); }, timeoutMs);
  const cancel = () => ctrl.abort();
  if (signal?.aborted) ctrl.abort();
  else signal?.addEventListener('abort', cancel);
  try {
    const res = await fetch(path, {
      headers: { 'Content-Type': 'application/json', ...(rest.headers || {}) },
      ...rest,
      signal: ctrl.signal,
    });
    if (res.status === 401) {
      // The page is leaving. Never settle, so the caller doesn't run on with
      // an empty reply (issue #621).
      window.location.href = '/login';
      return new Promise(() => {});
    }
    if (!res.ok) {
      let errMsg = res.statusText;
      try {
        const body = await res.json();
        if (body.error) errMsg = body.error;
      } catch (_) {}
      const httpErr = new Error(errMsg);
      httpErr.call = { ...call, status: res.status };
      throw httpErr;
    }
    if (res.status === 204) return null;
    return await res.json();
  } catch (err) {
    if (timedOut) {
      const timeoutErr = new Error(t('api.timeout'));
      timeoutErr.name = 'TimeoutError';
      timeoutErr.call = { ...call, status: 'timeout' };
      lastApiError = timeoutErr;
      throw timeoutErr;
    }
    if (!isAbortError(err)) {
      if (!err.call) err.call = { ...call, status: 'failed' };
      lastApiError = err;
    }
    throw err;
  } finally {
    clearTimeout(timer);
    signal?.removeEventListener('abort', cancel);
  }
}

// The signal for a direct fetch call that can't use apiFetch (form uploads,
// pages that handle 401 themselves). Uses setTimeout, not AbortSignal.timeout,
// so tests can fake the clock.
function timeoutSignal(ms = API_TIMEOUT_MS) {
  const ctrl = new AbortController();
  setTimeout(() => {
    const err = new Error(t('api.timeout'));
    err.name = 'TimeoutError';
    ctrl.abort(err);
  }, ms);
  return ctrl.signal;
}

// A request cancelled by a newer one (latestRequest) — not an error to show.
function isAbortError(err) {
  return err?.name === 'AbortError';
}

function isTimeoutError(err) {
  return err?.name === 'TimeoutError';
}

// Returns a function that hands out a fresh AbortSignal and cancels the one
// it handed out before. For reloads (filters, search) the newest request
// wins, so an older response can't render over a newer one.
// It is also the scope of a word, component or card on the screen: take a
// signal when it opens and give it to each of its loaders. The next one ends
// the scope. A loader must not write after an await when its signal is aborted.
// scope: the signal also ends with this one (a lookup inside a word form).
function latestRequest() {
  let ctrl = null;
  return (scope) => {
    ctrl?.abort();
    const current = ctrl = new AbortController();
    if (scope?.aborted) current.abort();
    else scope?.addEventListener('abort', () => current.abort());
    return current.signal;
  };
}

// Runs an action with its button disabled, so a second tap during a slow
// request can't start it again (issue #563).
async function withBusyButton(btn, fn) {
  if (btn.disabled) return;
  btn.disabled = true;
  try {
    return await fn();
  } finally {
    btn.disabled = false;
  }
}

async function logout() {
  await fetch('/api/logout', { method: 'POST', signal: timeoutSignal() });
  window.location.href = '/login';
}

// changeUILang switches the UI language, re-renders translated text and stores
// the choice on the server (Settings → Languages → App language).
function changeUILang(lang) {
  if (!UI_LANGS.includes(lang)) return Promise.resolve();
  setUILang(lang);
  applyTranslations();
  document.dispatchEvent(new Event('langchange'));
  return apiFetch('/api/settings/ui-lang', { method: 'PUT', body: JSON.stringify({ ui_lang: lang }) });
}

// syncUILang applies the server-stored UI language (it wins over the
// localStorage cache) and seeds the server from the cache for users who
// picked a language before it was stored server-side.
async function syncUILang() {
  let st;
  try {
    const res = await fetch('/api/settings', { signal: timeoutSignal() });
    if (!res.ok) return;
    st = await res.json();
  } catch (_) { return; }
  const { lang, seed } = resolveUILang(st.ui_lang, localStorage.getItem('uiLang'));
  if (lang !== getUILang()) {
    setUILang(lang);
    applyTranslations();
    document.dispatchEvent(new Event('langchange'));
  }
  if (seed) {
    fetch('/api/settings/ui-lang', {
      method: 'PUT',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ ui_lang: lang }),
      signal: timeoutSignal(),
    }).catch(() => {});
  }
}

function openMoreSheet() {
  show('more-sheet');
  document.body.style.overflow = 'hidden';
}

function closeMoreSheet() {
  hide('more-sheet');
  document.body.style.overflow = '';
}

document.addEventListener('DOMContentLoaded', async () => {
  applyTranslations();

  const moreBtn = $('tab-more');
  if (moreBtn) moreBtn.addEventListener('click', openMoreSheet);
  const moreBackdrop = $('more-sheet-backdrop');
  if (moreBackdrop) moreBackdrop.addEventListener('click', closeMoreSheet);
  document.addEventListener('keydown', e => {
    if (e.key === 'Escape' && $('more-sheet') && !$('more-sheet').classList.contains('hidden')) closeMoreSheet();
  });

  if ($('app-sidebar')) syncUILang();

  try {
    const res = await fetch('/api/auth/status', { signal: timeoutSignal() });
    if (res.ok) {
      for (const id of ['logout-btn', 'more-logout-btn']) {
        const btn = $(id);
        if (!btn) continue;
        btn.classList.remove('hidden');
        btn.addEventListener('click', logout);
      }
    }
  } catch (_) {}

  initFullscreenToggle();
});

function fullscreenAvailable() {
  return !!document.documentElement.requestFullscreen && !window.matchMedia('(display-mode: standalone)').matches;
}

function toggleFullscreen() {
  if (document.fullscreenElement) {
    document.exitFullscreen();
  } else {
    document.documentElement.requestFullscreen().catch(() => {});
  }
}

// Fullscreen can't be forced on page load — browsers only grant it from a
// user gesture — so the Train page shows a toggle button and every page gets
// a "Fullscreen" row in the phone More sheet. Both stay hidden when the
// Fullscreen API isn't available (e.g. already running installed/standalone,
// where there's no browser chrome left to hide).
function initFullscreenToggle() {
  if (!fullscreenAvailable()) return;
  const btn = $('fullscreen-toggle-btn');
  const row = $('more-fullscreen-btn');
  if (btn) btn.classList.remove('hidden');
  if (row) row.classList.remove('hidden');
  const updateLabel = () => {
    const active = !!document.fullscreenElement;
    const key = active ? 'fullscreen.exitTitle' : 'fullscreen.enterTitle';
    for (const el of [btn, row]) {
      if (!el) continue;
      el.setAttribute('aria-pressed', String(active));
      el.title = t(key);
      el.setAttribute('data-i18n-title', key);
    }
  };
  if (btn) btn.addEventListener('click', toggleFullscreen);
  if (row) row.addEventListener('click', () => { closeMoreSheet(); toggleFullscreen(); });
  document.addEventListener('fullscreenchange', updateLabel);
  updateLabel();
}

function $(id) {
  return document.getElementById(id);
}

function show(id) {
  const el = $(id);
  if (el) el.classList.remove('hidden');
}

function hide(id) {
  const el = $(id);
  if (el) el.classList.add('hidden');
}

function setText(id, text) {
  const el = $(id);
  if (el) el.textContent = text;
}

// Only one clip plays at a time (issue #620). currentClip is the clip that
// plays or still loads: { audio, url, loading, stopped }.
let currentClip = null;

// isClipLoading is true while the clip for url has not started to play yet.
function isClipLoading(clip, url) {
  return !!clip && clip.loading && !clip.stopped && clip.url === url;
}

// stopAudio stops the current clip and any speech fallback. A stopped clip
// that still loads never plays and never falls back to speech. Call it when
// the screen changes.
function stopAudio() {
  if (currentClip) {
    currentClip.stopped = true;
    currentClip.audio.pause();
    currentClip = null;
  }
  if ('speechSynthesis' in window) speechSynthesis.cancel();
}

// playClip plays the MP3 at url and stops the previous clip. A tap while the
// same clip still loads does nothing. Falls back silently to the Web Speech
// API (speaking text) if the MP3 is unavailable.
function playClip(url, text) {
  if (isClipLoading(currentClip, url)) return;
  stopAudio();
  const clip = { audio: new Audio(url), url, loading: true, stopped: false };
  currentClip = clip;
  clip.audio.play().then(() => { clip.loading = false; }, () => {
    clip.loading = false;
    if (clip.stopped) return;
    if ('speechSynthesis' in window) {
      const u = new SpeechSynthesisUtterance(text);
      u.lang = 'zh-CN';
      speechSynthesis.speak(u);
    }
  });
}

// playAudio plays the server-cached MP3 for wordId.
function playAudio(wordId, zhText) {
  playClip(`/api/audio/${wordId}`, zhText);
}

// playComponentAudio plays TTS audio for a single component character.
// Uses a dedicated endpoint (/api/audio/component/{char}) whose cached files
// are named c_{hex}.mp3, distinct from word audio files ({word_id}.mp3).
function playComponentAudio(char) {
  playClip(`/api/audio/component/${encodeURIComponent(char)}`, char);
}

// playTextAudio plays TTS audio for Chinese text that is not a word, e.g. a
// wrong typed answer (issue #638).
function playTextAudio(zhText) {
  playClip(`/api/audio/text?zh=${encodeURIComponent(zhText.trim())}`, zhText);
}

// Tag groups: tags with the same prefix (text before the first "-") form a
// group; all hsk… tags are one group, tags without a prefix are the "" group.
// Training and the word list match any tag of a group and every selected group.
// tagGroupKey mirrors tagGroupKey in service/db/words.go.
function tagGroupKey(name) {
  const s = String(name).toLowerCase();
  const i = s.indexOf('-');
  if (i < 0) return '';
  const prefix = s.slice(0, i);
  return prefix.startsWith('hsk') ? 'hsk' : prefix;
}

// groupTags returns [{key, tags}] sorted by key with the "" group last.
function groupTags(tags) {
  const groups = new Map();
  for (const tag of tags) {
    const key = tagGroupKey(tag);
    if (!groups.has(key)) groups.set(key, []);
    groups.get(key).push(tag);
  }
  return [...groups.entries()]
    .sort(([a], [b]) => (a === '') - (b === '') || a.localeCompare(b))
    .map(([key, list]) => ({ key, tags: list }));
}

// renderTagGroups appends one labelled row per tag group to container;
// makeChip(tag) returns the chip element for one tag.
function renderTagGroups(container, tags, makeChip) {
  for (const group of groupTags(tags)) {
    const row = document.createElement('div');
    row.className = 'tag-group';
    row.dataset.group = group.key;
    const label = document.createElement('span');
    label.className = 'tag-group-label';
    label.textContent = group.key === 'hsk' ? 'HSK' : group.key || t('tags.groupOther');
    const chips = document.createElement('div');
    chips.className = 'tag-group-chips';
    for (const tag of group.tags) chips.appendChild(makeChip(tag));
    row.append(label, chips);
    container.appendChild(row);
  }
}

// The ⓘ button next to every tag field toggles its .tag-help-pop; a click
// anywhere else closes all open pops.
document.addEventListener('click', (e) => {
  const btn = e.target.closest && e.target.closest('.tag-help-btn');
  document.querySelectorAll('.tag-help-btn[aria-expanded="true"]').forEach(other => {
    if (other === btn) return;
    other.setAttribute('aria-expanded', 'false');
    other.parentElement.querySelector('.tag-help-pop').classList.add('hidden');
  });
  if (!btn) return;
  e.preventDefault();
  const open = btn.getAttribute('aria-expanded') !== 'true';
  btn.setAttribute('aria-expanded', String(open));
  btn.parentElement.querySelector('.tag-help-pop').classList.toggle('hidden', !open);
});

// traditionalHint returns the traditional form of a zh word for display in
// brackets (shown after the pinyin),
// with more than one form separated by " / " and without a form that is the
// same as the simplified text, or '' when no other form is left.
function traditionalHint(zhText, traditional) {
  if (!traditional || traditional === zhText) return '';
  const forms = traditional.split('/').map(s => s.trim()).filter(s => s && s !== zhText);
  return forms.length ? `(${forms.join(' / ')})` : '';
}

// traditionalHintHTML is traditionalHint as a span with class cls, or ''.
function traditionalHintHTML(zhText, traditional, cls = 'tr-trad') {
  const hint = traditionalHint(zhText, traditional);
  return hint ? `<span class="${cls} font-hanzi">${escHtml(hint)}</span>` : '';
}

function escHtml(s) {
  return String(s)
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;')
    .replace(/'/g, '&#39;');
}

// ── In-app GitHub issue reporting ───────────────────────────────────────────

// buildIssueMetadata collects non-sensitive client context for an issue report.
// Pure function (takes the window object) so it is unit-testable.
function buildIssueMetadata(win) {
  return {
    user_agent: (win.navigator && win.navigator.userAgent) || '',
    viewport: `${win.innerWidth}x${win.innerHeight}`,
    locale: (win.navigator && win.navigator.language) || '',
    timestamp: new Date().toISOString(),
  };
}

// validateIssueForm returns an i18n error key for the first problem found, or
// '' when the form is valid. Pure function for unit testing.
function validateIssueForm(form) {
  const valid = ['idea', 'bug', 'question', 'misc'];
  if (!valid.includes(form.category)) return 'issue.errCategory';
  if (!form.title || !form.title.trim()) return 'issue.errTitle';
  if (!form.description || !form.description.trim()) return 'issue.errDescription';
  return '';
}

// Lazy-load the vendored html2canvas only when a screenshot is needed.
let _html2canvasPromise = null;
function loadHtml2Canvas() {
  if (window.html2canvas) return Promise.resolve(window.html2canvas);
  if (_html2canvasPromise) return _html2canvasPromise;
  _html2canvasPromise = new Promise((resolve, reject) => {
    const s = document.createElement('script');
    s.src = '/html2canvas.min.js';
    s.onload = () => resolve(window.html2canvas);
    s.onerror = () => reject(new Error('failed to load html2canvas'));
    document.head.appendChild(s);
  });
  return _html2canvasPromise;
}

// screenshotOptions returns html2canvas options for full-page or visible-only capture.
function screenshotOptions(fullPage, win) {
  const base = { logging: false, useCORS: true, scale: 1 };
  if (fullPage) return base;
  return { ...base, height: win.innerHeight, y: win.scrollY };
}

// captureScreenshot renders the page to a PNG data URL, hiding the report UI so
// it does not appear in the capture. Returns '' on failure (best-effort).
async function captureScreenshot(fullPage) {
  const h2c = await loadHtml2Canvas();
  if (!h2c) return '';
  const modal = $('issue-modal');
  const modalWasHidden = modal && modal.classList.contains('hidden');
  if (modal) modal.classList.add('hidden');
  try {
    const canvas = await h2c(document.body, screenshotOptions(fullPage, window));
    return canvas.toDataURL('image/png');
  } finally {
    if (modal && !modalWasHidden) modal.classList.remove('hidden');
  }
}

async function initIssueReporter() {
  const modal = $('issue-modal');
  if (!modal) return;

  // Only enable when the server reports the feature is configured.
  let enabled = false;
  try {
    const res = await fetch('/api/github/config', { signal: timeoutSignal() });
    if (res.ok) enabled = (await res.json()).enabled === true;
  } catch (_) { /* feature unavailable */ }
  if (!enabled) return;
  show('nav-report');
  show('tab-report');

  let screenshotDataUrl = '';
  let submitting = false;

  const titleEl = $('issue-title');
  const descEl = $('issue-description');
  const includeEl = $('issue-include-screenshot');
  const fullPageEl = $('issue-fullpage-screenshot');
  const includeErrorEl = $('issue-include-error');
  let clientErrorText = '';

  function setCategory(cat) {
    $('issue-category').value = cat;
    modal.querySelectorAll('[data-issue-cat]').forEach(b => {
      b.setAttribute('aria-pressed', String(b.dataset.issueCat === cat));
    });
    descEl.placeholder = t('issue.descPh.' + cat);
  }

  function updateCounters() {
    setText('issue-title-count', `${titleEl.value.length}/120`);
    setText('issue-description-count', `${descEl.value.length}/4000`);
  }

  function setFieldError(field, on) {
    const input = $('issue-' + field);
    const err = $('issue-' + field + '-err');
    if (input) input.classList.toggle('rp-invalid', on);
    if (err) err.classList.toggle('hidden', !on);
  }

  function clearErrors() {
    setFieldError('title', false);
    setFieldError('description', false);
    hide('issue-status');
  }

  function setSubmitState(state) {
    const btn = $('issue-submit');
    const busy = state === 'busy';
    btn.disabled = busy;
    btn.classList.toggle('is-busy', busy);
    $('issue-submit-spinner').classList.toggle('hidden', !busy);
    const key = busy ? 'issue.submitting' : state === 'retry' ? 'issue.retry' : 'issue.submit';
    const label = $('issue-submit-label');
    label.setAttribute('data-i18n', key);
    label.textContent = t(key);
  }

  function syncShotControls() {
    const on = includeEl.checked;
    $('issue-shot-body').classList.toggle('hidden', !on);
    $('issue-shot-visible').setAttribute('aria-pressed', String(!fullPageEl.checked));
    $('issue-shot-full').setAttribute('aria-pressed', String(fullPageEl.checked));
    $('issue-preview-wrap').classList.toggle('rp-full', fullPageEl.checked);
  }

  async function refreshScreenshot() {
    const preview = $('issue-screenshot-preview');
    screenshotDataUrl = '';
    preview.classList.add('hidden');
    syncShotControls();
    if (!includeEl.checked) return;
    show('issue-preview-wrap');
    show('issue-capturing');
    try {
      screenshotDataUrl = await captureScreenshot(fullPageEl.checked);
      if (screenshotDataUrl) {
        preview.src = screenshotDataUrl;
        preview.classList.remove('hidden');
      } else {
        hide('issue-preview-wrap');
      }
    } catch (_) {
      hide('issue-preview-wrap'); /* screenshot is best-effort */
    } finally {
      hide('issue-capturing');
    }
  }

  function closeReport() {
    if (submitting) return;
    hide('issue-modal');
  }

  // "Add the last error": only offered after an error in the last 30 min.
  function syncClientError() {
    const entry = readRecentClientError();
    clientErrorText = entry ? formatClientError(entry) : '';
    includeErrorEl.checked = !!entry;
    setText('issue-error-text', clientErrorText);
    $('issue-error-wrap').classList.toggle('hidden', !entry);
    $('issue-error-text').classList.toggle('hidden', !entry);
  }

  async function openReport() {
    closeMoreSheet();
    clearErrors();
    syncClientError();
    setSubmitState('idle');
    show('issue-form-view');
    hide('issue-success');
    setCategory($('issue-category').value || 'bug');
    updateCounters();
    await refreshScreenshot();
    show('issue-modal');
  }

  for (const id of ['nav-report', 'tab-report']) {
    const el = $(id);
    if (el) el.addEventListener('click', openReport);
  }
  modal.querySelectorAll('[data-issue-cat]').forEach(b => {
    b.addEventListener('click', () => setCategory(b.dataset.issueCat));
  });
  titleEl.addEventListener('input', () => { updateCounters(); setFieldError('title', false); });
  descEl.addEventListener('input', () => { updateCounters(); setFieldError('description', false); });
  $('issue-close').addEventListener('click', closeReport);
  $('issue-cancel').addEventListener('click', closeReport);
  $('issue-done').addEventListener('click', closeReport);
  modal.addEventListener('click', e => { if (e.target === modal) closeReport(); });
  document.addEventListener('keydown', e => {
    if (e.key === 'Escape' && !modal.classList.contains('hidden')) closeReport();
  });
  includeEl.addEventListener('change', refreshScreenshot);
  includeErrorEl.addEventListener('change', () => {
    $('issue-error-text').classList.toggle('hidden', !includeErrorEl.checked);
  });
  $('issue-shot-visible').addEventListener('click', () => {
    if (!fullPageEl.checked) return;
    fullPageEl.checked = false;
    refreshScreenshot();
  });
  $('issue-shot-full').addEventListener('click', () => {
    if (fullPageEl.checked) return;
    fullPageEl.checked = true;
    refreshScreenshot();
  });
  document.addEventListener('langchange', () => setCategory($('issue-category').value || 'bug'));

  $('issue-submit').addEventListener('click', async () => {
    const form = {
      category: $('issue-category').value,
      title: titleEl.value,
      description: descEl.value,
    };
    clearErrors();
    const errKey = validateIssueForm(form);
    if (errKey === 'issue.errTitle') { setFieldError('title', true); return; }
    if (errKey === 'issue.errDescription') { setFieldError('description', true); return; }
    if (errKey) { setText('issue-status', t(errKey)); show('issue-status'); return; }

    const payload = {
      ...form,
      page_url: location.pathname,
      meta: buildIssueMetadata(window),
    };
    if (includeEl.checked && screenshotDataUrl) {
      payload.screenshot_png_b64 = screenshotDataUrl;
    }
    if (includeErrorEl.checked && clientErrorText) {
      payload.client_error = clientErrorText;
    }
    submitting = true;
    setSubmitState('busy');
    try {
      const res = await apiFetch('/api/github/issues', { method: 'POST', body: JSON.stringify(payload), timeoutMs: API_SLOW_TIMEOUT_MS });
      setText('issue-success-num', res && res.number ? `#${res.number}` : '');
      setText('issue-success-title', form.title.trim());
      const link = $('issue-success-link');
      if (res && res.issue_url) {
        link.href = res.issue_url;
        link.classList.remove('hidden');
      } else {
        link.classList.add('hidden');
      }
      titleEl.value = '';
      descEl.value = '';
      updateCounters();
      hide('issue-form-view');
      show('issue-success');
      setSubmitState('idle');
    } catch (err) {
      setText('issue-status', t('issue.error') + ' ' + err.message);
      show('issue-status');
      setSubmitState('retry');
    } finally {
      submitting = false;
    }
  });
}

document.addEventListener('DOMContentLoaded', initIssueReporter);
