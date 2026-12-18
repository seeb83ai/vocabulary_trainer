// csv-upload.js — CSV upload dialog. It builds its own markup, so any page
// can open it with openCsvUploadModal({ onDone }).

let csvUploadTags = [];
let csvUploadWordCount = 0;
let csvUploadFile = null;
let csvKnownTags = [];
let csvUploadOnDone = null;
let csvUploadLangs = [];

// csvHeaderLangs returns the language columns of a CSV file's header row.
function csvHeaderLangs(text) {
  const header = String(text || '').split(/\r?\n/)[0];
  return header.split(',').slice(1)
    .map(c => c.trim().toLowerCase())
    .filter(c => c && c !== 'pinyin' && c !== 'source');
}

function ensureCsvUploadModal() {
  if ($('csv-upload-modal')) return;
  const el = document.createElement('div');
  el.id = 'csv-upload-modal';
  el.className = 'hidden fixed inset-0 bg-black/50 flex items-center justify-center z-50 p-4';
  el.innerHTML = `
    <div class="bg-white rounded-2xl shadow-xl max-w-lg w-full p-6 space-y-5 max-h-[90vh] overflow-y-auto">
      <h3 class="text-lg font-semibold text-gray-800">Upload CSV Vocabulary</h3>

      <!-- Format explanation -->
      <div class="bg-gray-50 rounded-lg p-4 text-sm text-gray-600 space-y-1">
        <p class="font-medium text-gray-700">CSV format</p>
        <p>Header row required. First two columns must be <code class="bg-gray-200 px-1 rounded">chinese</code> and <code class="bg-gray-200 px-1 rounded">pinyin</code>. Remaining columns are language codes (<code class="bg-gray-200 px-1 rounded">en</code>, <code class="bg-gray-200 px-1 rounded">de</code>, …).</p>
        <p>Multiple translations in one cell: separate with <code class="bg-gray-200 px-1 rounded">;</code></p>
        <p>Optional column <code class="bg-gray-200 px-1 rounded">source</code>: <code class="bg-gray-200 px-1 rounded">user</code> (your own translation, always shown) or <code class="bg-gray-200 px-1 rounded">cedict</code> (from a dictionary, rare ones can be hidden). It applies to the whole row. Rows with another value are skipped.</p>
        <p class="text-gray-500 font-mono text-xs break-all">chinese,pinyin,en,de<br>我要回家了,wǒ yào huí jiā le,I go home,Ich gehe nach Hause; Ich gehe heim</p>
      </div>

      <!-- File picker -->
      <div>
        <label class="vb-field-label">CSV File</label>
        <input id="csv-upload-file" type="file" accept=".csv,text/csv"
          class="block w-full text-sm text-gray-600 file:mr-3 file:py-1.5 file:px-3 file:rounded-lg file:border file:border-gray-300 file:text-sm file:bg-gray-50 hover:file:bg-gray-100 cursor-pointer">
        <p id="csv-upload-preview-info" class="hidden mt-1 text-xs text-gray-500"></p>
      </div>

      <!-- Tag input -->
      <div>
        <label class="vb-field-label">Tags <span class="text-red-500">*</span><span id="csv-upload-tags-help" class="tag-help"><button type="button" class="tag-help-btn" aria-expanded="false" aria-label="How tag groups work" data-i18n-aria-label="tags.helpLabel">i</button><span class="tag-help-pop hidden" role="note"><span data-i18n="tags.help">Tags with the same prefix (e.g. topic-food, topic-travel) form a group. Training and the word list show words that match any tag of a group and every selected group. All hsk… tags are one group. Tags without &quot;-&quot; are one group.</span><span class="tag-help-example" data-i18n="tags.helpExample">Example: hsk3-1 + hsk3-2 + topic-food → words from HSK level 1 or 2 that are also tagged topic-food.</span></span></span></label>
        <div id="csv-upload-tags" class="flex flex-wrap gap-1 mb-2"></div>
        <div class="relative">
          <input id="csv-upload-tag-input" type="text" placeholder="Add tag…"
            class="w-full border border-gray-300 rounded-lg px-3 py-2 text-sm focus:outline-none focus:ring-2 focus:ring-blue-500"
            autocomplete="off">
          <div id="csv-upload-tag-autocomplete"
            class="hidden absolute z-10 w-full bg-white border border-gray-300 rounded-lg shadow-lg mt-1 max-h-40 overflow-y-auto"></div>
        </div>
      </div>

      <!-- Default source for rows without a source column value -->
      <div>
        <label for="csv-upload-default-source" class="block text-sm font-medium text-gray-700 mb-1">Translations without a source value are</label>
        <select id="csv-upload-default-source"
          class="w-full border border-gray-300 rounded-lg px-3 py-2 text-sm bg-white focus:outline-none focus:ring-2 focus:ring-blue-500">
          <option value="user">My own translations (always shown)</option>
          <option value="cedict">From a dictionary (rare ones can be hidden)</option>
        </select>
      </div>

      <!-- Start training slider (hidden until file picked) -->
      <div id="csv-upload-slider-row" class="hidden">
        <label class="block text-sm font-medium text-gray-700 mb-2">
          Start training: <span id="csv-upload-slider-val">0</span> / <span id="csv-upload-slider-max">0</span> words
        </label>
        <input id="csv-upload-slider" type="range" min="0" max="0" value="0" class="w-full accent-blue-600">
      </div>

      <!-- Buttons -->
      <div class="flex gap-3 pt-1">
        <button id="csv-upload-submit-btn" disabled
          class="bg-blue-600 hover:bg-blue-700 text-white font-medium px-6 py-2 rounded-lg transition disabled:opacity-40 disabled:cursor-not-allowed">
          Import
        </button>
        <button id="csv-upload-cancel-btn"
          class="text-gray-600 hover:text-gray-800 font-medium px-4 py-2 rounded-lg border border-gray-300 hover:border-gray-400 transition">
          Cancel
        </button>
      </div>
      <div id="csv-upload-status" class="hidden text-sm"></div>
    </div>
`;
  document.body.appendChild(el);
  applyTranslations();

  $('csv-upload-cancel-btn').addEventListener('click', closeCsvUploadModal);
  $('csv-upload-modal').addEventListener('click', e => {
    if (e.target === $('csv-upload-modal')) closeCsvUploadModal();
  });
  $('csv-upload-file').addEventListener('change', e => {
    onCsvFileChange(e.target.files[0] || null);
  });
  $('csv-upload-slider').addEventListener('input', () => {
    $('csv-upload-slider-val').textContent = $('csv-upload-slider').value;
  });
  $('csv-upload-tag-input').addEventListener('input', e => {
    showCsvUploadTagAutocomplete(e.target.value.trim());
  });
  $('csv-upload-tag-input').addEventListener('keydown', e => {
    if (e.key === 'Enter') {
      e.preventDefault();
      const v = $('csv-upload-tag-input').value.trim();
      if (v) addCsvUploadTag(v);
    }
  });
  $('csv-upload-tag-input').addEventListener('blur', () => {
    setTimeout(() => $('csv-upload-tag-autocomplete').classList.add('hidden'), 150);
  });
  $('csv-upload-submit-btn').addEventListener('click', executeCsvUpload);
}

// ── CSV Upload ────────────────────────────────────────────────────────────────

function openCsvUploadModal(opts = {}) {
  ensureCsvUploadModal();
  csvUploadOnDone = opts.onDone || null;
  csvKnownTags = [];
  apiFetch('/api/tags').then(tags => { csvKnownTags = tags || []; }).catch(() => {});
  csvUploadTags = [];
  csvUploadWordCount = 0;
  csvUploadFile = null;
  $('csv-upload-file').value = '';
  $('csv-upload-tag-input').value = '';
  $('csv-upload-default-source').value = 'user';
  $('csv-upload-preview-info').classList.add('hidden');
  $('csv-upload-slider-row').classList.add('hidden');
  $('csv-upload-slider').max = 0;
  $('csv-upload-slider').value = 0;
  $('csv-upload-slider-val').textContent = '0';
  $('csv-upload-slider-max').textContent = '0';
  $('csv-upload-status').classList.add('hidden');
  $('csv-upload-status').textContent = '';
  renderCsvUploadTags();
  updateCsvUploadSubmitState();
  show('csv-upload-modal');
}

function closeCsvUploadModal() {
  hide('csv-upload-modal');
}

function renderCsvUploadTags() {
  const container = $('csv-upload-tags');
  container.innerHTML = '';
  for (const tag of csvUploadTags) {
    const pill = document.createElement('span');
    pill.className = 'inline-flex items-center bg-gray-200 text-gray-700 text-sm px-2 py-0.5 rounded-full';
    pill.innerHTML = `${escHtml(tag)} <button type="button" class="ml-1 text-gray-400 hover:text-red-500 leading-none">&times;</button>`;
    pill.querySelector('button').addEventListener('click', () => {
      csvUploadTags = csvUploadTags.filter(t => t !== tag);
      renderCsvUploadTags();
      updateCsvUploadSubmitState();
    });
    container.appendChild(pill);
  }
}

function showCsvUploadTagAutocomplete(query) {
  const dropdown = $('csv-upload-tag-autocomplete');
  const q = query.toLowerCase();
  const matches = csvKnownTags.filter(t => t.toLowerCase().includes(q) && !csvUploadTags.includes(t));
  if (q && !csvKnownTags.includes(query) && !csvUploadTags.includes(query)) {
    matches.unshift(query);
  }
  if (matches.length === 0) {
    dropdown.classList.add('hidden');
    return;
  }
  dropdown.innerHTML = '';
  for (const m of matches.slice(0, 10)) {
    const item = document.createElement('div');
    item.className = 'px-3 py-1.5 text-sm hover:bg-blue-50 cursor-pointer';
    item.textContent = m;
    item.addEventListener('mousedown', (e) => {
      e.preventDefault();
      addCsvUploadTag(m);
    });
    dropdown.appendChild(item);
  }
  dropdown.classList.remove('hidden');
}

function addCsvUploadTag(tag) {
  tag = tag.trim();
  if (!tag || csvUploadTags.includes(tag)) return;
  csvUploadTags.push(tag);
  renderCsvUploadTags();
  $('csv-upload-tag-input').value = '';
  $('csv-upload-tag-autocomplete').classList.add('hidden');
  updateCsvUploadSubmitState();
}

function onCsvFileChange(file) {
  csvUploadFile = file || null;
  if (!file) {
    $('csv-upload-preview-info').classList.add('hidden');
    $('csv-upload-slider-row').classList.add('hidden');
    updateCsvUploadSubmitState();
    return;
  }
  const reader = new FileReader();
  reader.onload = (e) => {
    const text = e.target.result;
    // Count non-empty lines after the header (rough count for slider max only)
    const lines = text.split('\n').filter((l, i) => i > 0 && l.trim() !== '');
    csvUploadWordCount = lines.length;
    csvUploadLangs = csvHeaderLangs(text);
    $('csv-upload-slider').max = csvUploadWordCount;
    $('csv-upload-slider').value = 0;
    $('csv-upload-slider-val').textContent = '0';
    $('csv-upload-slider-max').textContent = String(csvUploadWordCount);
    $('csv-upload-preview-info').textContent = `${csvUploadWordCount} word row${csvUploadWordCount !== 1 ? 's' : ''} detected`;
    $('csv-upload-preview-info').classList.remove('hidden');
    $('csv-upload-slider-row').classList.remove('hidden');
    updateCsvUploadSubmitState();
  };
  reader.readAsText(file);
}

function updateCsvUploadSubmitState() {
  const ready = csvUploadFile !== null && csvUploadTags.length > 0;
  $('csv-upload-submit-btn').disabled = !ready;
}

async function executeCsvUpload() {
  const btn = $('csv-upload-submit-btn');
  btn.disabled = true;
  const status = $('csv-upload-status');
  status.classList.remove('hidden');
  status.textContent = 'Uploading…';

  const formData = new FormData();
  formData.append('file', csvUploadFile);
  formData.append('tags', csvUploadTags.join(','));
  formData.append('start_training_count', $('csv-upload-slider').value);
  formData.append('default_source', $('csv-upload-default-source').value);

  try {
    const resp = await fetch('/api/words/upload-csv', { method: 'POST', body: formData, signal: timeoutSignal(API_SLOW_TIMEOUT_MS) });
    if (resp.status === 401) { window.location.href = '/login'; return; }
    const data = await resp.json();
    if (!resp.ok) {
      status.textContent = `Error: ${data.error || resp.statusText}`;
      status.className = 'text-sm text-red-600';
      btn.disabled = false;
      return;
    }
    status.textContent = `Done — imported: ${data.imported}, updated: ${data.updated}, skipped: ${data.skipped}`;
    status.className = 'text-sm text-green-600';
    if (csvUploadOnDone) csvUploadOnDone(data, { tags: [...csvUploadTags], langs: csvUploadLangs });
  } catch (err) {
    status.textContent = `Network error: ${err.message}`;
    status.className = 'text-sm text-red-600';
    btn.disabled = false;
  }
}
