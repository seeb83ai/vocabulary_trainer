// ── Reading texts (/texts) ────────────────────────────────────────────────────
// The LLM writes short texts from the learner's known words in the background
// (state generating → audio → ready). The reader shows pinyin and the
// translation per sentence (on, off or tap to reveal), a word popup, and a
// player that plays the sentence clips in a row at normal or slow speed.

const TEXTS_POLL_MS = 3000;
const TEXTS_SLOW_RATE = 0.7;

const textsState = {
  texts: [],
  sort: 'newest',
  focus: '',
  pinyinMode: 'tap',
  translationMode: 'tap',
  llmAvailable: false,
  generating: false,
  current: null,      // the open text with sentences
  revealed: new Set(), // positions of tapped sentences
  pollTimer: null,
  readerPollTimer: null,
  gen: { format: 'story', length: 'short', tags: [] },
  allTags: [],
};

const textsPlayer = { audio: null, index: -1, playing: false, single: false, rate: 1 };
const nextTextsList = latestRequest();

// subtitleVisible reports whether a subtitle in mode ("on", "off", "tap") is
// shown for a sentence the learner did (revealed) or did not tap. Pure.
function subtitleVisible(mode, revealed) {
  if (mode === 'on') return true;
  if (mode === 'off') return false;
  return !!revealed;
}

// nextPlayable returns the first sentence index from start in direction step
// whose audio is ready, or -1. Pure.
function nextPlayable(sentences, start, step = 1) {
  for (let i = start; i >= 0 && i < sentences.length; i += step) {
    if (sentences[i].audio === 'ready') return i;
  }
  return -1;
}

// textStatusLabel returns the i18n key and params of a text's state. Pure.
function textStatusLabel(text) {
  switch (text.status) {
    case 'generating': return { key: 'texts.statusGenerating', params: {} };
    case 'audio': return { key: 'texts.statusSound', params: { done: text.audio_count, total: text.sentence_count } };
    case 'failed': return { key: 'texts.statusFailed', params: {} };
    default: return { key: 'texts.statusReady', params: {} };
  }
}

// generatePayload builds the POST /api/texts body from the form values. Pure.
function generatePayload(form) {
  return {
    topic: String(form.topic || '').trim(),
    format: form.format === 'dialogue' ? 'dialogue' : 'story',
    length: ['short', 'medium', 'long'].includes(form.length) ? form.length : 'short',
    focus: form.focus || 'all',
    tags: [...(form.tags || [])],
    even: form.even !== false,
  };
}

// ── List ─────────────────────────────────────────────────────────────────────

async function loadTexts() {
  const params = new URLSearchParams({ sort: textsState.sort });
  if (textsState.focus) params.set('focus', textsState.focus);
  let data;
  try {
    data = await apiFetch('/api/texts?' + params, { signal: nextTextsList() });
  } catch (err) {
    if (!isAbortError(err)) showToastError(t('texts.loadError'), err);
    return;
  }
  textsState.texts = data.texts || [];
  textsState.pinyinMode = data.pinyin_mode || 'tap';
  textsState.translationMode = data.translation_mode || 'tap';
  textsState.llmAvailable = !!data.llm_available;
  textsState.generating = !!data.generating;
  renderTextsList();
  scheduleListPoll();
}

function scheduleListPoll() {
  clearTimeout(textsState.pollTimer);
  const busy = textsState.texts.some(x => x.status === 'generating' || x.status === 'audio');
  if (busy && !$('texts-list').classList.contains('hidden')) {
    textsState.pollTimer = setTimeout(loadTexts, TEXTS_POLL_MS);
  }
}

function formatTextDate(iso) {
  if (!iso) return '';
  const d = new Date(iso);
  return isNaN(d) ? '' : d.toLocaleDateString(_uiLang || undefined, { day: 'numeric', month: 'short', year: 'numeric' });
}

function renderTextsList() {
  const genBtn = $('texts-generate-btn');
  genBtn.classList.toggle('hidden', !textsState.llmAvailable);
  genBtn.disabled = textsState.generating;
  $('texts-no-llm').classList.toggle('hidden', textsState.llmAvailable);
  $('texts-busy').classList.toggle('hidden', !(textsState.llmAvailable && textsState.generating));
  const hasAny = textsState.texts.length > 0 || textsState.focus !== '';
  $('texts-filters').classList.toggle('hidden', !hasAny);
  $('texts-empty').classList.toggle('hidden', textsState.texts.length > 0);

  const list = $('texts-items');
  list.innerHTML = '';
  for (const text of textsState.texts) list.appendChild(renderTextItem(text));
}

function renderTextItem(text) {
  const item = document.createElement('article');
  item.className = 'tx-item';
  item.dataset.id = text.id;
  item.dataset.status = text.status;

  const open = document.createElement('button');
  open.type = 'button';
  open.className = 'tx-open';
  open.disabled = text.status === 'generating' || text.status === 'failed';
  const title = document.createElement('span');
  title.className = 'tx-item-title hanzi';
  title.textContent = text.title || text.topic || t('texts.untitled');
  const sub = document.createElement('span');
  sub.className = 'tx-item-sub';
  const lang = (text.langs || [])[0];
  sub.textContent = (text.title_translations || {})[lang] || '';
  open.append(title, sub);
  open.addEventListener('click', () => openReader(text.id));

  const meta = document.createElement('div');
  meta.className = 'tx-item-meta';
  const parts = [
    t(text.format === 'dialogue' ? 'texts.formatDialogue' : 'texts.formatStory'),
    t('texts.length' + text.length.charAt(0).toUpperCase() + text.length.slice(1)),
    t(text.focus === 'recent' ? 'texts.focusRecent' : 'sent.focus' + text.focus.charAt(0).toUpperCase() + text.focus.slice(1)),
    formatTextDate(text.created_at),
  ];
  if (text.read_count > 0) parts.push(t('texts.readCount', { n: text.read_count }));
  meta.textContent = parts.filter(Boolean).join(' · ');

  const status = document.createElement('span');
  const label = textStatusLabel(text);
  status.className = 'tx-status is-' + text.status;
  if (text.status === 'generating') {
    const spin = document.createElement('span');
    spin.className = 'ui-spinner';
    status.appendChild(spin);
  }
  status.appendChild(document.createTextNode(t(label.key, label.params)));

  const actions = document.createElement('div');
  actions.className = 'tx-item-actions';
  if (text.status === 'failed') {
    const retry = document.createElement('button');
    retry.type = 'button';
    retry.className = 'ui-btn ui-btn-secondary tx-retry';
    retry.textContent = t('texts.retry');
    retry.disabled = textsState.generating || !textsState.llmAvailable;
    retry.addEventListener('click', () => withBusyButton(retry, () => retryText(text.id)));
    actions.appendChild(retry);
  }
  const del = document.createElement('button');
  del.type = 'button';
  del.className = 'tx-delete';
  del.setAttribute('aria-label', t('texts.delete'));
  del.innerHTML = '<svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M3 6h18M8 6V4h8v2M6 6l1 14h10l1-14"/></svg>';
  del.addEventListener('click', () => withBusyButton(del, () => deleteText(text.id)));
  actions.appendChild(del);

  const head = document.createElement('div');
  head.className = 'tx-item-head';
  head.append(open, status);
  item.appendChild(head);
  if (text.status === 'failed' && text.error) {
    const err = document.createElement('p');
    err.className = 'tx-item-error';
    err.textContent = text.error;
    item.appendChild(err);
  }
  const foot = document.createElement('div');
  foot.className = 'tx-item-foot';
  foot.append(meta, actions);
  item.appendChild(foot);
  return item;
}

async function retryText(id) {
  try {
    await apiFetch(`/api/texts/${id}/retry`, { method: 'POST' });
  } catch (err) {
    showToastError(err.message, err);
    return;
  }
  await loadTexts();
}

async function deleteText(id) {
  if (!confirm(t('texts.deleteConfirm'))) return;
  try {
    await apiFetch(`/api/texts/${id}`, { method: 'DELETE' });
  } catch (err) {
    showToastError(err.message, err);
    return;
  }
  textsState.texts = textsState.texts.filter(x => x.id !== id);
  renderTextsList();
}

// ── Generate sheet ───────────────────────────────────────────────────────────

async function openGenerateSheet() {
  $('tx-gen-error').classList.add('hidden');
  $('tx-gen-sheet').classList.remove('hidden');
  if (!textsState.allTags.length) {
    try {
      textsState.allTags = (await apiFetch('/api/tags')) || [];
    } catch (_) { textsState.allTags = []; }
  }
  renderGenerateTags();
  $('tx-topic').focus();
}

function closeGenerateSheet() {
  $('tx-gen-sheet').classList.add('hidden');
}

function renderGenerateTags() {
  const box = $('tx-tag-groups');
  box.innerHTML = '';
  const tags = textsState.allTags.filter(tag => !tag.endsWith('_s'));
  textsState.gen.tags = textsState.gen.tags.filter(tag => tags.includes(tag));
  renderTagGroups(box, tags, (tag) => {
    const chip = document.createElement('button');
    chip.type = 'button';
    chip.className = 'ui-chip vb-chip';
    chip.textContent = tag;
    chip.setAttribute('aria-pressed', textsState.gen.tags.includes(tag) ? 'true' : 'false');
    chip.addEventListener('click', () => {
      const sel = textsState.gen.tags;
      textsState.gen.tags = sel.includes(tag) ? sel.filter(x => x !== tag) : [...sel, tag];
      renderGenerateTags();
    });
    return chip;
  });
}

function bindSegButtons(groupId, key) {
  const group = $(groupId);
  group.querySelectorAll('button').forEach(btn => {
    btn.addEventListener('click', () => {
      textsState.gen[key] = btn.dataset.value;
      group.querySelectorAll('button').forEach(b => b.setAttribute('aria-pressed', b === btn ? 'true' : 'false'));
    });
  });
}

async function submitGenerate() {
  const body = generatePayload({
    topic: $('tx-topic').value,
    format: textsState.gen.format,
    length: textsState.gen.length,
    focus: $('tx-focus').value,
    tags: textsState.gen.tags,
    even: $('tx-even').checked,
  });
  const errBox = $('tx-gen-error');
  errBox.classList.add('hidden');
  try {
    await apiFetch('/api/texts', { method: 'POST', body: JSON.stringify(body) });
  } catch (err) {
    if (isAbortError(err)) return;
    errBox.textContent = err.message;
    errBox.classList.remove('hidden');
    return;
  }
  $('tx-topic').value = '';
  closeGenerateSheet();
  await loadTexts();
}

// ── Reader ───────────────────────────────────────────────────────────────────

async function openReader(id, push = true) {
  let text;
  try {
    text = await apiFetch(`/api/texts/${id}`);
  } catch (err) {
    showToastError(err.message, err);
    return;
  }
  clearTimeout(textsState.pollTimer);
  textsState.current = text;
  textsState.revealed = new Set();
  if (push) history.pushState({ textId: id }, '', `/texts?id=${id}`);
  $('texts-list').classList.add('hidden');
  $('tx-reader').classList.remove('hidden');
  renderReader();
  window.scrollTo(0, 0);
  apiFetch(`/api/texts/${id}/read`, { method: 'POST' }).catch(() => {});
  scheduleReaderPoll();
}

function closeReader(push = true) {
  stopPlayer();
  hidePopup();
  clearTimeout(textsState.readerPollTimer);
  textsState.current = null;
  if (push) history.pushState({}, '', '/texts');
  $('tx-reader').classList.add('hidden');
  $('texts-list').classList.remove('hidden');
  loadTexts();
}

// While the sound is made, the reader reloads the audio states.
function scheduleReaderPoll() {
  clearTimeout(textsState.readerPollTimer);
  const text = textsState.current;
  if (!text || text.status !== 'audio') return;
  textsState.readerPollTimer = setTimeout(async () => {
    const id = textsState.current?.id;
    if (!id) return;
    try {
      const fresh = await apiFetch(`/api/texts/${id}`);
      if (textsState.current?.id !== id) return;
      textsState.current.status = fresh.status;
      textsState.current.audio_count = fresh.audio_count;
      fresh.sentences.forEach((s, i) => { if (textsState.current.sentences[i]) textsState.current.sentences[i].audio = s.audio; });
      renderAudioState();
    } catch (_) { /* try again on the next poll */ }
    scheduleReaderPoll();
  }, TEXTS_POLL_MS);
}

function renderReader() {
  const text = textsState.current;
  $('tx-title').textContent = text.title || text.topic || t('texts.untitled');
  $('tx-title-tr').textContent = Object.values(text.title_translations || {}).join(' · ');
  renderModeButtons();
  const box = $('tx-sentences');
  box.innerHTML = '';
  text.sentences.forEach((s) => box.appendChild(renderSentence(s)));
  applySubtitles();
  renderAudioState();
  renderPlayerButtons();
}

function renderSentence(s) {
  const el = document.createElement('div');
  el.className = 'tx-sent';
  el.dataset.pos = s.pos;

  const head = document.createElement('div');
  head.className = 'tx-sent-head';
  const speaker = document.createElement('span');
  speaker.className = 'tx-speaker hanzi';
  speaker.textContent = s.speaker || '';
  const play = document.createElement('button');
  play.type = 'button';
  play.className = 'tx-sent-play';
  play.setAttribute('aria-label', t('texts.playSentence'));
  play.innerHTML = '<svg width="16" height="16" viewBox="0 0 24 24" fill="currentColor" aria-hidden="true"><path d="M7 4v16l13-8z"/></svg>';
  play.addEventListener('click', (e) => {
    e.stopPropagation();
    playFrom(s.pos, true);
  });
  head.append(speaker, play);

  const zh = document.createElement('p');
  zh.className = 'tx-zh hanzi';
  let trad = '';
  let hasTrad = false;
  s.segments.forEach((seg, j) => {
    trad += seg.traditional || seg.text;
    hasTrad = hasTrad || !!seg.traditional;
    if (seg.kind === 'punct' || seg.kind === 'other') {
      const span = document.createElement('span');
      span.className = 'tx-punct';
      span.textContent = seg.text;
      zh.appendChild(span);
      return;
    }
    const word = document.createElement('span');
    word.className = 'tx-word' + (seg.kind === 'unknown' ? ' is-unknown' : '') + (seg.kind === 'name' ? ' is-name' : '');
    word.dataset.seg = j;
    word.tabIndex = 0;
    word.setAttribute('role', 'button');
    const ruby = document.createElement('ruby');
    ruby.appendChild(document.createTextNode(seg.text));
    const rt = document.createElement('rt');
    rt.textContent = seg.pinyin || '';
    ruby.appendChild(rt);
    word.appendChild(ruby);
    const showPopup = (e) => {
      e.stopPropagation();
      openPopup(word, s, seg);
    };
    word.addEventListener('click', showPopup);
    word.addEventListener('keydown', (e) => { if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); showPopup(e); } });
    zh.appendChild(word);
  });

  el.append(head, zh);
  if (hasTrad) {
    const tr = document.createElement('p');
    tr.className = 'tx-zh-trad hanzi';
    tr.textContent = trad;
    el.appendChild(tr);
  }
  const trans = document.createElement('p');
  trans.className = 'tx-trans';
  trans.textContent = (textsState.current.langs || Object.keys(s.translations || {}))
    .map(l => (s.translations || {})[l]).filter(Boolean).join(' · ');
  el.appendChild(trans);

  el.addEventListener('click', () => {
    if (textsState.pinyinMode !== 'tap' && textsState.translationMode !== 'tap') return;
    if (textsState.revealed.has(s.pos)) textsState.revealed.delete(s.pos);
    else textsState.revealed.add(s.pos);
    applySubtitles();
  });
  return el;
}

function applySubtitles() {
  document.querySelectorAll('#tx-sentences .tx-sent').forEach(el => {
    const revealed = textsState.revealed.has(Number(el.dataset.pos));
    el.classList.toggle('show-pinyin', subtitleVisible(textsState.pinyinMode, revealed));
    el.classList.toggle('show-trans', subtitleVisible(textsState.translationMode, revealed));
    el.classList.toggle('is-tappable', textsState.pinyinMode === 'tap' || textsState.translationMode === 'tap');
  });
}

function renderModeButtons() {
  document.querySelectorAll('.tx-modes .ui-seg').forEach(group => {
    const mode = group.dataset.mode === 'pinyin' ? textsState.pinyinMode : textsState.translationMode;
    group.querySelectorAll('button').forEach(b => b.setAttribute('aria-pressed', b.dataset.value === mode ? 'true' : 'false'));
  });
}

let subtitleSave = Promise.resolve();

function setSubtitleMode(kind, value) {
  if (kind === 'pinyin') textsState.pinyinMode = value;
  else textsState.translationMode = value;
  renderModeButtons();
  applySubtitles();
  const body = JSON.stringify({ pinyin_mode: textsState.pinyinMode, translation_mode: textsState.translationMode });
  // Saves run one after the other, so the last choice is the stored one.
  subtitleSave = subtitleSave.then(() => apiFetch('/api/texts/subtitles', { method: 'PUT', body })
    .catch(err => showToastError(t('texts.saveError'), err)));
}

function renderAudioState() {
  const text = textsState.current;
  if (!text) return;
  const progress = $('tx-audio-progress');
  const missing = text.audio_count < text.sentence_count;
  progress.classList.toggle('hidden', !missing);
  if (missing) progress.textContent = t('texts.statusSound', { done: text.audio_count, total: text.sentence_count });
  document.querySelectorAll('#tx-sentences .tx-sent').forEach(el => {
    const s = text.sentences[Number(el.dataset.pos)];
    el.querySelector('.tx-sent-play').disabled = !s || s.audio !== 'ready';
  });
  $('tx-play').disabled = nextPlayable(text.sentences, 0) < 0;
}

// ── Word popup ───────────────────────────────────────────────────────────────

function openPopup(anchor, sentence, seg) {
  const popup = $('tx-popup');
  popup.querySelector('.tx-popup-zh').textContent = seg.text + (seg.traditional ? ` (${seg.traditional})` : '');
  popup.querySelector('.tx-popup-pinyin').textContent = seg.pinyin || '';
  // Sorted, capped translations like on the training result screen; the
  // rest (more meanings, measure words, examples) in a folded box.
  const langs = textsState.current.langs || ['en'];
  const { shown, collapsed } = groupTranslationsByLang(seg.glosses, seg.glosses_extra, langs);
  popup.querySelector('.tx-popup-gloss').textContent = shown.join(', ');
  const more = popup.querySelector('.tx-popup-more');
  more.innerHTML = moreInfoBoxHTML(collapsed, 'tx-popup-more');
  wireDisclosures(more);
  const note = popup.querySelector('.tx-popup-note');
  note.textContent = seg.kind === 'unknown' ? t('texts.unknownWord') : seg.kind === 'name' ? t('texts.nameWord') : '';
  // An unknown word can be added in Vocabulary (new tab, translated there).
  const add = $('tx-popup-add');
  add.href = '/vocab?add=' + encodeURIComponent(seg.text) + (seg.traditional ? '&traditional=' + encodeURIComponent(seg.traditional) : '');
  add.classList.toggle('hidden', seg.kind !== 'unknown');
  popup.classList.remove('hidden');
  positionPopup(anchor);
}

function positionPopup(anchor) {
  const popup = $('tx-popup');
  const r = anchor.getBoundingClientRect();
  const w = popup.offsetWidth;
  const h = popup.offsetHeight;
  const vw = document.documentElement.clientWidth;
  const left = Math.max(12, Math.min(r.left + r.width / 2 - w / 2, vw - w - 12));
  // Below the word, or above it when there is no room below.
  const top = r.bottom + 8 + h > window.innerHeight - 12 ? r.top - h - 8 : r.bottom + 8;
  popup.style.left = left + 'px';
  popup.style.top = Math.max(12, top) + 'px';
}

function hidePopup() {
  $('tx-popup').classList.add('hidden');
}

// ── Player ───────────────────────────────────────────────────────────────────

function sentenceAudioURL(pos) {
  return `/api/texts/${textsState.current.id}/sentences/${pos}/audio`;
}

function markCurrent(pos) {
  document.querySelectorAll('#tx-sentences .tx-sent').forEach(el => {
    el.classList.toggle('is-current', Number(el.dataset.pos) === pos);
  });
  const el = document.querySelector(`#tx-sentences .tx-sent[data-pos="${pos}"]`);
  if (el && el.scrollIntoView) el.scrollIntoView({ block: 'nearest', behavior: 'smooth' });
}

// playFrom plays the first sentence with audio from pos; with single it
// stops after that sentence, else it goes on with the next ones.
function playFrom(pos, single = false) {
  const text = textsState.current;
  if (!text) return;
  const idx = nextPlayable(text.sentences, Math.max(pos, 0));
  if (textsPlayer.audio) {
    textsPlayer.audio.onended = null;
    textsPlayer.audio.pause();
  }
  if (idx < 0) {
    stopPlayer();
    return;
  }
  stopAudio();
  const audio = new Audio(sentenceAudioURL(idx));
  audio.preservesPitch = true;
  audio.playbackRate = textsPlayer.rate;
  Object.assign(textsPlayer, { audio, index: idx, playing: true, single });
  markCurrent(idx);
  renderPlayerButtons();
  const next = () => {
    if (textsPlayer.audio !== audio) return;
    if (single) stopPlayer();
    else playFrom(idx + 1);
  };
  audio.onended = next;
  audio.play().then(() => { audio.playbackRate = textsPlayer.rate; }, next);
}

function stopPlayer() {
  if (textsPlayer.audio) {
    textsPlayer.audio.onended = null;
    textsPlayer.audio.pause();
  }
  Object.assign(textsPlayer, { audio: null, index: -1, playing: false, single: false });
  markCurrent(-1);
  renderPlayerButtons();
}

function togglePlay() {
  if (textsPlayer.playing) {
    textsPlayer.audio?.pause();
    textsPlayer.playing = false;
    renderPlayerButtons();
    return;
  }
  if (textsPlayer.audio && textsPlayer.index >= 0) {
    textsPlayer.playing = true;
    textsPlayer.single = false;
    textsPlayer.audio.play().catch(() => playFrom(textsPlayer.index + 1));
    renderPlayerButtons();
    return;
  }
  playFrom(0);
}

function renderPlayerButtons() {
  const playing = textsPlayer.playing;
  $('tx-play').querySelector('.tx-icon-play').classList.toggle('hidden', playing);
  $('tx-play').querySelector('.tx-icon-pause').classList.toggle('hidden', !playing);
  $('tx-play').setAttribute('aria-label', t(playing ? 'texts.pause' : 'texts.playAll'));
  $('tx-speed-normal').setAttribute('aria-pressed', textsPlayer.rate === 1 ? 'true' : 'false');
  $('tx-speed-slow').setAttribute('aria-pressed', textsPlayer.rate !== 1 ? 'true' : 'false');
}

function setSpeed(rate) {
  textsPlayer.rate = rate;
  if (textsPlayer.audio) textsPlayer.audio.playbackRate = rate;
  try { localStorage.setItem('textsSpeed', String(rate)); } catch (_) { /* private mode */ }
  renderPlayerButtons();
}

// ── Init ─────────────────────────────────────────────────────────────────────

function initTextsPage() {
  try {
    if (localStorage.getItem('textsSpeed') === String(TEXTS_SLOW_RATE)) textsPlayer.rate = TEXTS_SLOW_RATE;
  } catch (_) { /* private mode */ }

  $('texts-generate-btn').addEventListener('click', openGenerateSheet);
  $('tx-gen-cancel').addEventListener('click', closeGenerateSheet);
  $('tx-gen-backdrop').addEventListener('click', closeGenerateSheet);
  $('tx-gen-submit').addEventListener('click', () => withBusyButton($('tx-gen-submit'), submitGenerate));
  bindSegButtons('tx-format', 'format');
  bindSegButtons('tx-length', 'length');

  $('texts-sort-newest').addEventListener('click', () => setListSort('newest'));
  $('texts-sort-least').addEventListener('click', () => setListSort('least_read'));
  $('texts-filter-focus').addEventListener('change', (e) => { textsState.focus = e.target.value; loadTexts(); });

  $('tx-back').addEventListener('click', () => closeReader());
  document.querySelectorAll('.tx-modes .ui-seg').forEach(group => {
    group.querySelectorAll('button').forEach(b => b.addEventListener('click', () => setSubtitleMode(group.dataset.mode, b.dataset.value)));
  });
  $('tx-play').addEventListener('click', togglePlay);
  $('tx-prev').addEventListener('click', () => {
    const text = textsState.current;
    if (!text) return;
    const idx = nextPlayable(text.sentences, (textsPlayer.index < 0 ? 0 : textsPlayer.index) - 1, -1);
    playFrom(idx < 0 ? 0 : idx);
  });
  $('tx-next').addEventListener('click', () => {
    if (textsPlayer.index >= 0) playFrom(textsPlayer.index + 1);
  });
  $('tx-repeat').addEventListener('click', () => {
    if (textsPlayer.index >= 0) playFrom(textsPlayer.index, textsPlayer.single);
  });
  $('tx-speed-normal').addEventListener('click', () => setSpeed(1));
  $('tx-speed-slow').addEventListener('click', () => setSpeed(TEXTS_SLOW_RATE));

  document.addEventListener('click', (e) => {
    if (!e.target.closest('#tx-popup') && !e.target.closest('.tx-word')) hidePopup();
  });
  // The popup is fixed to the viewport: close it when the page scrolls, but
  // not when the popup itself scrolls (long "More info").
  document.addEventListener('scroll', (e) => {
    if (e.target instanceof Element && e.target.closest('#tx-popup')) return;
    hidePopup();
  }, true);
  document.addEventListener('keydown', (e) => {
    if (e.key !== 'Escape') return;
    hidePopup();
    closeGenerateSheet();
  });
  window.addEventListener('popstate', () => {
    const id = new URLSearchParams(location.search).get('id');
    if (id) openReader(Number(id), false);
    else if (textsState.current) closeReader(false);
  });

  renderPlayerButtons();
  const id = new URLSearchParams(location.search).get('id');
  loadTexts().then(() => { if (id) openReader(Number(id), false); });
}

function setListSort(sort) {
  textsState.sort = sort;
  $('texts-sort-newest').setAttribute('aria-pressed', sort === 'newest' ? 'true' : 'false');
  $('texts-sort-least').setAttribute('aria-pressed', sort === 'least_read' ? 'true' : 'false');
  loadTexts();
}

initTextsPage();
