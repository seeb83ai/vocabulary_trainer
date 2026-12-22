// anki-import.js — Anki deck (.apkg) import dialog: upload once, review the
// notes (field mapping, checkboxes, edits), then import the checked words.
// The dialog builds its own markup, so any page can open it.

function splitAnkiTranslations(text) {
  const out = [];
  for (const part of String(text || '').split(/[;\n]/)) {
    const s = part.trim();
    if (s && !out.includes(s)) out.push(s);
  }
  return out;
}

const ANKI_COLUMNS = ['chinese', 'traditional', 'pinyin', 'ignore'];

function ankiLangs(noteTypes) {
  const langs = new Set();
  for (const nt of noteTypes) {
    for (const col of nt.mapping || []) {
      if (!ANKI_COLUMNS.includes(col)) langs.add(col);
    }
  }
  const order = l => (l === 'en' ? 0 : l === 'de' ? 1 : 2);
  return [...langs].sort((a, b) => order(a) - order(b) || a.localeCompare(b));
}

function ankiRowsFromNotes(noteTypes, notes) {
  const byId = new Map(noteTypes.map(nt => [nt.id, nt]));
  return notes.map(note => {
    const mapping = (byId.get(note.note_type) || {}).mapping || [];
    const row = {
      chinese: '', traditional: '', pinyin: '', translations: {},
      tags: note.tags || [], existing: false, suspended: !!note.suspended, checked: false,
    };
    (note.fields || []).forEach((value, i) => {
      const col = mapping[i] || 'ignore';
      const firstLine = String(value || '').split('\n')[0].trim();
      if (col === 'ignore' || !value) return;
      if (col === 'chinese' || col === 'traditional') {
        if (!row[col]) row[col] = firstLine;
        if (col === 'chinese' && (note.existing_fields || []).includes(i)) row.existing = true;
      } else if (col === 'pinyin') {
        if (!row.pinyin) row.pinyin = String(value).split('\n').map(s => s.trim()).filter(Boolean).join(' ');
      } else {
        const list = row.translations[col] || (row.translations[col] = []);
        for (const tr of splitAnkiTranslations(value)) if (!list.includes(tr)) list.push(tr);
      }
    });
    const hasTranslation = Object.values(row.translations).some(list => list.length > 0);
    row.checked = !row.suspended && row.chinese !== '' && hasTranslation;
    return row;
  });
}

function ankiImportPayload(rows, opts) {
  const words = [];
  for (const row of rows) {
    const chinese = row.chinese.trim();
    const translations = {};
    for (const [lang, list] of Object.entries(row.translations)) {
      const clean = list.map(s => s.trim()).filter(Boolean);
      if (clean.length) translations[lang] = clean;
    }
    if (!row.checked || !chinese || Object.keys(translations).length === 0) continue;
    words.push({
      chinese,
      pinyin: row.pinyin.trim(),
      traditional: row.traditional.trim(),
      translations,
      tags: opts.keepTags ? row.tags : [],
    });
  }
  return { tags: [opts.tag.trim()], existing: opts.existing, words };
}

// ── Dialog ───────────────────────────────────────────────────────────────────

const ANKI_PAGE_SIZE = 50;
let ankiState = null;

function ankiColumnLabel(col) {
  const keys = { chinese: 'vocab.chinese', traditional: 'anki.traditional', pinyin: 'vocab.pinyin', ignore: 'anki.ignore', en: 'vocab.english', de: 'vocab.german' };
  return keys[col] ? t(keys[col]) : col;
}

function ensureAnkiModal() {
  if ($('anki-modal')) return;
  const el = document.createElement('div');
  el.id = 'anki-modal';
  el.className = 'hidden fixed inset-0 bg-black/50 flex items-center justify-center z-50 p-2 sm:p-4';
  el.innerHTML = `
    <div class="bg-white rounded-2xl shadow-xl max-w-3xl w-full p-4 sm:p-6 space-y-4 max-h-[95vh] overflow-y-auto">
      <h3 class="text-lg font-semibold text-gray-800">${escHtml(t('anki.title'))}</h3>
      <div class="bg-gray-50 rounded-lg p-3 text-sm text-gray-600">${escHtml(t('anki.help'))}</div>
      <div>
        <label for="anki-file" class="vb-field-label">${escHtml(t('anki.file'))}</label>
        <input id="anki-file" type="file" accept=".apkg"
          class="block w-full text-sm text-gray-600 file:mr-3 file:py-1.5 file:px-3 file:rounded-lg file:border file:border-gray-300 file:text-sm file:bg-gray-50 hover:file:bg-gray-100 cursor-pointer">
        <p id="anki-status" class="hidden mt-1 text-sm"></p>
      </div>
      <div id="anki-review" class="hidden space-y-4">
        <div class="grid gap-3 sm:grid-cols-2">
          <div>
            <label for="anki-tag" class="vb-field-label">${escHtml(t('anki.tag'))}</label>
            <input id="anki-tag" type="text" maxlength="50" class="w-full border border-gray-300 rounded-lg px-3 py-2 text-sm">
            <label class="flex items-center gap-2 mt-2 text-sm text-gray-600">
              <input id="anki-keep-tags" type="checkbox"> <span>${escHtml(t('anki.keepTags'))}</span>
            </label>
          </div>
          <div>
            <label for="anki-existing" class="vb-field-label">${escHtml(t('anki.existing'))}</label>
            <select id="anki-existing" class="w-full border border-gray-300 rounded-lg px-3 py-2 text-sm bg-white">
              <option value="add">${escHtml(t('anki.existingAdd'))}</option>
              <option value="replace">${escHtml(t('anki.existingReplace'))}</option>
            </select>
          </div>
        </div>
        <div>
          <div class="vb-field-label">${escHtml(t('anki.fields'))}</div>
          <div id="anki-mapping" class="space-y-3"></div>
        </div>
        <div>
          <div class="flex flex-wrap items-center gap-2 mb-2 text-sm">
            <span id="anki-count" class="font-medium text-gray-700"></span>
            <button id="anki-select-all" type="button" class="rounded-lg border border-gray-300 px-2 py-1 text-xs text-gray-600 hover:border-gray-400">${escHtml(t('anki.selectAll'))}</button>
            <button id="anki-select-none" type="button" class="rounded-lg border border-gray-300 px-2 py-1 text-xs text-gray-600 hover:border-gray-400">${escHtml(t('anki.selectNone'))}</button>
          </div>
          <div id="anki-rows" class="space-y-2"></div>
          <div class="flex items-center justify-center gap-3 mt-2 text-sm">
            <button id="anki-prev" type="button" class="rounded-lg border border-gray-300 px-3 py-1 text-sm text-gray-600 hover:border-gray-400 disabled:opacity-40">‹</button>
            <span id="anki-page-info" class="text-gray-500"></span>
            <button id="anki-next" type="button" class="rounded-lg border border-gray-300 px-3 py-1 text-sm text-gray-600 hover:border-gray-400 disabled:opacity-40">›</button>
          </div>
        </div>
      </div>
      <div class="flex gap-3 pt-1">
        <button id="anki-import-btn" type="button" disabled
          class="bg-blue-600 hover:bg-blue-700 text-white font-medium px-6 py-2 rounded-lg transition disabled:opacity-40 disabled:cursor-not-allowed aria-busy:opacity-100 aria-busy:cursor-wait">${escHtml(t('anki.import'))}</button>
        <button id="anki-cancel-btn" type="button"
          class="text-gray-600 hover:text-gray-800 font-medium px-4 py-2 rounded-lg border border-gray-300 hover:border-gray-400 transition">${escHtml(t('anki.close'))}</button>
      </div>
      <div id="anki-result" class="hidden text-sm"></div>
    </div>`;
  document.body.appendChild(el);

  $('anki-file').addEventListener('change', e => parseAnkiFile(e.target.files[0]));
  $('anki-cancel-btn').addEventListener('click', closeAnkiImport);
  $('anki-import-btn').addEventListener('click', () => withBusyButton($('anki-import-btn'), runAnkiImport));
  $('anki-select-all').addEventListener('click', () => setAllAnkiRows(true));
  $('anki-select-none').addEventListener('click', () => setAllAnkiRows(false));
  $('anki-prev').addEventListener('click', () => { ankiState.page--; renderAnkiRows(); });
  $('anki-next').addEventListener('click', () => { ankiState.page++; renderAnkiRows(); });
  $('anki-mapping').addEventListener('change', e => {
    const sel = e.target.closest('select[data-field]');
    if (!sel) return;
    const nt = ankiState.noteTypes.find(n => String(n.id) === sel.dataset.nt);
    nt.mapping[Number(sel.dataset.field)] = sel.value;
    ankiState.rows = ankiRowsFromNotes(ankiState.noteTypes, ankiState.notes);
    renderAnkiRows();
  });
  $('anki-rows').addEventListener('input', e => {
    const rowEl = e.target.closest('.anki-row');
    if (!rowEl) return;
    const row = ankiState.rows[Number(rowEl.dataset.index)];
    if (e.target.classList.contains('anki-check')) row.checked = e.target.checked;
    else if (e.target.classList.contains('anki-zh')) row.chinese = e.target.value;
    else if (e.target.classList.contains('anki-py')) row.pinyin = e.target.value;
    else if (e.target.classList.contains('anki-tr')) row.translations[e.target.dataset.lang] = splitAnkiTranslations(e.target.value);
    updateAnkiCount();
  });
}

// openAnkiImport shows the dialog; onDone runs after a successful import.
function openAnkiImport(opts = {}) {
  ensureAnkiModal();
  ankiState = { noteTypes: [], notes: [], rows: [], page: 0, onDone: opts.onDone };
  $('anki-file').value = '';
  hide('anki-review');
  hide('anki-status');
  hide('anki-result');
  $('anki-import-btn').disabled = true;
  show('anki-modal');
}

function closeAnkiImport() {
  hide('anki-modal');
}

function setAnkiStatus(text, isError) {
  const el = $('anki-status');
  el.textContent = text;
  el.className = `mt-1 text-sm ${isError ? 'text-red-600' : 'text-gray-500'}`;
}

async function parseAnkiFile(file) {
  if (!file) return;
  hide('anki-review');
  hide('anki-result');
  $('anki-import-btn').disabled = true;
  setAnkiStatus(t('anki.reading'), false);
  const formData = new FormData();
  formData.append('file', file);
  try {
    const resp = await fetch('/api/words/anki/parse', { method: 'POST', body: formData, signal: timeoutSignal(API_SLOW_TIMEOUT_MS) });
    if (resp.status === 401) { window.location.href = '/login'; return; }
    const data = await resp.json();
    if (!resp.ok) {
      setAnkiStatus(data.error || resp.statusText, true);
      return;
    }
    ankiState.noteTypes = data.note_types;
    ankiState.notes = data.notes;
    ankiState.rows = ankiRowsFromNotes(data.note_types, data.notes);
    ankiState.page = 0;
    $('anki-tag').value = data.tag;
    setAnkiStatus(t('anki.notesFound', { n: data.notes.length }), false);
    renderAnkiMapping();
    renderAnkiRows();
    show('anki-review');
  } catch (err) {
    setAnkiStatus(`${t('anki.networkError')}: ${err.message}`, true);
  }
}

function renderAnkiMapping() {
  const langs = new Set(['en', 'de', ...ankiLangs(ankiState.noteTypes)]);
  const columns = ['chinese', 'traditional', 'pinyin', ...langs, 'ignore'];
  $('anki-mapping').innerHTML = ankiState.noteTypes.map(nt => {
    const sample = ankiState.notes.find(n => n.note_type === nt.id) || { fields: [] };
    const fields = nt.fields.map((name, i) => `
      <label class="flex flex-wrap items-center gap-2 text-sm">
        <span class="w-28 shrink-0 font-medium text-gray-700 truncate">${escHtml(name)}</span>
        <select data-nt="${nt.id}" data-nt-name="${escHtml(nt.name)}" data-field="${i}"
          class="border border-gray-300 rounded-lg px-2 py-1 text-sm bg-white">
          ${columns.map(c => `<option value="${escHtml(c)}"${nt.mapping[i] === c ? ' selected' : ''}>${escHtml(ankiColumnLabel(c))}</option>`).join('')}
        </select>
        <span class="min-w-0 flex-1 truncate text-gray-400">${escHtml((sample.fields[i] || '').split('\n')[0])}</span>
      </label>`).join('');
    return `<div class="rounded-lg border border-gray-200 p-3 space-y-2">
      <div class="text-sm font-semibold text-gray-800">${escHtml(nt.name)}</div>${fields}</div>`;
  }).join('');
}

function renderAnkiRows() {
  const { rows } = ankiState;
  const langs = ankiLangs(ankiState.noteTypes);
  const pages = Math.max(1, Math.ceil(rows.length / ANKI_PAGE_SIZE));
  ankiState.page = Math.min(Math.max(ankiState.page, 0), pages - 1);
  const start = ankiState.page * ANKI_PAGE_SIZE;
  $('anki-rows').innerHTML = rows.slice(start, start + ANKI_PAGE_SIZE).map((row, k) => {
    const i = start + k;
    const badges = [
      row.existing ? `<span class="anki-existing-badge text-xs rounded-full bg-amber-100 text-amber-800 px-2 py-0.5">${escHtml(t('anki.existingBadge'))}</span>` : '',
      row.suspended ? `<span class="text-xs rounded-full bg-gray-100 text-gray-600 px-2 py-0.5">${escHtml(t('anki.suspended'))}</span>` : '',
    ].join('');
    const trs = langs.map(lang => `
      <label class="flex items-center gap-2 text-sm">
        <span class="w-8 shrink-0 text-xs uppercase text-gray-400">${escHtml(lang)}</span>
        <input class="anki-tr min-w-0 flex-1 border border-gray-200 rounded px-2 py-1" data-lang="${escHtml(lang)}"
          value="${escHtml((row.translations[lang] || []).join('; '))}">
      </label>`).join('');
    return `<div class="anki-row rounded-lg border border-gray-200 p-2 space-y-1" data-index="${i}">
      <div class="flex flex-wrap items-center gap-2">
        <input type="checkbox" class="anki-check" aria-label="${escHtml(t('anki.include'))}"${row.checked ? ' checked' : ''}>
        <input class="anki-zh w-28 border border-gray-200 rounded px-2 py-1 text-base" value="${escHtml(row.chinese)}">
        <input class="anki-py min-w-0 flex-1 border border-gray-200 rounded px-2 py-1 text-sm" value="${escHtml(row.pinyin)}"
          placeholder="${escHtml(t('vocab.pinyin'))}">
        ${badges}
      </div>${trs}</div>`;
  }).join('');
  $('anki-page-info').textContent = `${ankiState.page + 1} / ${pages}`;
  $('anki-prev').disabled = ankiState.page === 0;
  $('anki-next').disabled = ankiState.page >= pages - 1;
  updateAnkiCount();
}

function updateAnkiCount() {
  const n = ankiState.rows.filter(r => r.checked).length;
  $('anki-count').textContent = t('anki.count', { n, total: ankiState.rows.length });
  $('anki-import-btn').disabled = n === 0;
}

function setAllAnkiRows(checked) {
  for (const row of ankiState.rows) row.checked = checked;
  renderAnkiRows();
}

async function runAnkiImport() {
  const result = $('anki-result');
  const payload = ankiImportPayload(ankiState.rows, {
    tag: $('anki-tag').value,
    keepTags: $('anki-keep-tags').checked,
    existing: $('anki-existing').value,
  });
  if (!payload.tags[0]) {
    result.textContent = t('anki.tagRequired');
    result.className = 'text-sm text-red-600';
    return;
  }
  const btn = $('anki-import-btn');
  btn.setAttribute('aria-busy', 'true');
  btn.innerHTML = `<span class="inline-flex items-center gap-2"><span class="anki-spinner inline-block w-4 h-4 rounded-full border-2 border-white/60 border-t-transparent animate-spin" aria-hidden="true"></span>${escHtml(t('anki.importing'))}</span>`;
  hide('anki-result');
  try {
    const data = await apiFetch('/api/words/anki/import', {
      method: 'POST', body: JSON.stringify(payload), timeoutMs: API_SLOW_TIMEOUT_MS,
    });
    result.textContent = t('anki.done', { imported: data.imported, updated: data.updated, skipped: data.skipped });
    result.className = 'text-sm text-green-600';
    if (ankiState.onDone) ankiState.onDone(data, { tags: payload.tags, langs: ankiLangs(ankiState.noteTypes) });
  } catch (err) {
    result.textContent = err.message;
    result.className = 'text-sm text-red-600';
  } finally {
    btn.textContent = t('anki.import');
    btn.removeAttribute('aria-busy');
    result.scrollIntoView({ block: 'nearest' });
  }
}
