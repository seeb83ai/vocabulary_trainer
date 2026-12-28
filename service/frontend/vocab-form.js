// vocab-form.js — add/edit word form

function applySecondaryLangVisibility() {
  const hasSecondary = secondaryLang !== '';

  // Word table: show/hide the secondary column header
  const colHeader = document.getElementById('col-secondary-lang');
  if (colHeader) colHeader.classList.toggle('hidden', !hasSecondary);

  // Edit form: show/hide the secondary-lang inputs block
  const deSection = document.getElementById('de-form-section');
  if (deSection) deSection.classList.toggle('hidden', !hasSecondary);

  // Missing-lang filter: show/hide the secondary option
  const deOption = document.getElementById('missing-lang-de-option');
  if (deOption) deOption.classList.toggle('hidden', !hasSecondary);
  // If the secondary is now hidden but was selected, reset the filter
  if (!hasSecondary && missingLangFilter === secondaryLang) {
    missingLangFilter = '';
    const sel = document.getElementById('missing-lang-select');
    if (sel) sel.value = '';
  }
}

async function loadLangSettings() {
  try {
    const res = await fetch('/api/settings', { signal: timeoutSignal() });
    if (!res.ok) return;
    const st = await res.json();
    primaryLang = st.primary_lang || 'en';
    secondaryLang = st.secondary_lang ?? '';

    // Update the primary column header
    const primaryHeader = document.querySelector('[data-sort="en"], [data-sort="de"]');
    if (primaryHeader) {
      primaryHeader.querySelector('span[data-i18n]').textContent = LANG_NAMES[primaryLang] || primaryLang;
      primaryHeader.dataset.sort = primaryLang;
    }
    // Update the secondary column header (may be hidden below)
    const colHeader = document.getElementById('col-secondary-lang');
    if (colHeader && secondaryLang) {
      colHeader.querySelector('span[data-i18n]').textContent = LANG_NAMES[secondaryLang] || secondaryLang;
      colHeader.dataset.sort = secondaryLang;
    }

    // Update form labels to reflect actual primary/secondary language names
    const primaryLabel = document.getElementById('primary-lang-label');
    if (primaryLabel) {
      primaryLabel.textContent = `${LANG_NAMES[primaryLang] || primaryLang} Translation(s)`;
    }
    const secondaryLabel = document.getElementById('secondary-lang-label');
    if (secondaryLabel && secondaryLang) {
      secondaryLabel.textContent = `${LANG_NAMES[secondaryLang] || secondaryLang} Translation(s)`;
    }

    applySecondaryLangVisibility();
  } catch { /* ignore — use defaults */ }
}

function openEditForm(word) {
  endSubject();
  const signal = subjectSignal;
  editingWordId = word.id;
  setText('form-title', t('vocab.editWord'));
  $('form-zh').value = word.zh_text;
  $('form-pinyin').value = word.pinyin || '';
  $('form-traditional').value = word.traditional || '';
  $('form-traditional').dataset.edited = '';
  $('form-traditional').dataset.auto = '';
  const hanziwayLink = $('hanziway-link');
  hanziwayLink.href = 'https://hanziway.com/en/char?q=' + encodeURIComponent(word.zh_text);
  show('hanziway-link');
  show('form-delete-btn');

  let notice = $('review-notice');
  if (word.needs_review) {
    if (!notice) {
      notice = document.createElement('p');
      notice.id = 'review-notice';
      notice.className = 'text-sm text-orange-600 bg-orange-50 border border-orange-200 rounded-lg px-3 py-2';
      notice.textContent = t('vocab.reviewNotice');
      $('word-form').prepend(notice);
    }
  } else if (notice) {
    notice.remove();
  }

  const enTexts = (word.translations || {})[primaryLang] || [];
  const enSources = (word.translation_sources || {})[primaryLang] || [];
  const container = $('en-inputs-container');
  container.innerHTML = '';
  for (const [i, t] of (enTexts.length ? enTexts : ['']).entries()) {
    addEnInput(t, enSources[i] || 'user');
  }

  const deContainer = $('de-inputs-container');
  deContainer.innerHTML = '';
  if (secondaryLang) {
    const deTexts = (word.translations || {})[secondaryLang] || [];
    const deSources = (word.translation_sources || {})[secondaryLang] || [];
    for (const [i, t] of (deTexts.length ? deTexts : ['']).entries()) {
      addDeInput(t, deSources[i] || 'user');
    }
  }
  applySecondaryLangVisibility();

  formTags = [...(word.tags || [])];
  renderFormTags();

  if (word.total_attempts === 0) {
    show('start-training-row');
    $('form-start-training').checked = false;
    hide('form-reset-btn');
  } else {
    hide('start-training-row');
    show('form-reset-btn');
  }
  if (word.id) {
    show('form-known-btn');
    setText('form-known-btn', t(word.known ? 'vocab.unmarkKnown' : 'vocab.markKnown'));
    $('form-known-btn').dataset.known = word.known ? '1' : '';
  } else {
    hide('form-known-btn');
  }
  loadLibraryDiff(word.id, signal);

  // HMM scene builder and component definitions, folded under the form.
  const hmmContainer = $('hmm-builder-container');
  setEditExtraOpen('hmm-builder-toggle', false);
  setEditExtraOpen('components-edit-toggle', false);
  hide('components-edit-toggle');
  if (word.id) {
    show('edit-extras');
    loadHMMBuilder('hmm-builder-container', `/api/words/${word.id}`, { zh: word.zh_text, en: (word.translations || {})['en'] || [], signal });
  } else {
    hide('edit-extras');
    hmmContainer.innerHTML = '';
  }

  loadComponentsForEdit(word.zh_text, signal);

  openVocabSheet('add');
  $('form-zh').focus();
}

// setEditExtraOpen folds or unfolds one of the edit sheet's extra sections
// ("▸ Mnemonic", "▸ Components").
function setEditExtraOpen(toggleId, open) {
  const btn = $(toggleId);
  if (!btn) return;
  $(btn.getAttribute('aria-controls')).classList.toggle('hidden', !open);
  btn.setAttribute('aria-expanded', String(open));
  btn.textContent = `${open ? '▾' : '▸'} ${t(btn.dataset.labelKey)}`;
}

async function loadComponentsForEdit(zhText, signal) {
  const section = $('components-edit-section');
  section.innerHTML = '';
  section.classList.add('hidden');
  if (!zhText) return;

  const langs = [primaryLang];
  if (secondaryLang) langs.push(secondaryLang);
  const langParam = langs.join(',');

  let data;
  try {
    data = await apiFetch(`/api/hanzi/decompose?chars=${encodeURIComponent(zhText)}&langs=${encodeURIComponent(langParam)}`, { signal });
  } catch (_) {
    return;
  }
  if (signal.aborted) return;

  const compSet = new Map();
  for (const entry of (data || [])) {
    for (const comp of (entry.components || [])) {
      if (!compSet.has(comp.character)) compSet.set(comp.character, comp.definitions || {});
    }
  }
  if (compSet.size === 0) return;

  const langName = l => ({ en: 'EN', de: 'DE', fr: 'FR', es: 'ES', zh: 'ZH' }[l] || l.toUpperCase());
  let html = `<div class="border border-gray-200 rounded-xl p-4">
    <div class="text-xs font-semibold text-gray-500 uppercase tracking-wide mb-3">${escHtml(t('vocab.components') || 'Components')}</div>
    <div class="space-y-2">`;
  for (const [char, defs] of compSet) {
    html += `<div class="flex items-start gap-3">
      <span class="text-xl font-bold text-gray-800 w-8 shrink-0 pt-1">${escHtml(char)}</span>
      <div class="flex flex-wrap gap-2 flex-1">`;
    for (const lang of langs) {
      const val = (defs[lang] || defs[lang.toUpperCase()] || '');
      html += `<div class="flex items-center gap-1">
        <span class="text-xs font-semibold text-gray-400 w-6">${escHtml(langName(lang))}</span>
        <input type="text" class="comp-def-input border border-gray-300 rounded-lg px-2 py-1 text-sm focus:outline-none focus:ring-2 focus:ring-blue-500 w-48"
               data-char="${escHtml(char)}" data-lang="${escHtml(lang)}" value="${escHtml(val)}" placeholder="${escHtml(langName(lang))} definition">
      </div>`;
    }
    html += `</div></div>`;
  }
  html += `</div></div>`;
  section.innerHTML = html;
  section.classList.remove('hidden');
  show('components-edit-toggle');

  section.querySelectorAll('.comp-def-input').forEach(input => {
    input.addEventListener('blur', async () => {
      const char = input.dataset.char;
      const lang = input.dataset.lang;
      const definition = input.value.trim();
      try {
        await apiFetch(`/api/components/${encodeURIComponent(char)}/translation`, {
          method: 'PUT',
          body: JSON.stringify({ lang, definition }),
        });
      } catch (err) {
        console.error('Failed to save component translation:', err);
      }
    });
  });
}

function resetForm() {
  editingWordId = null;
  setText('form-title', t('vocab.addWord'));
  $('form-zh').value = '';
  $('form-pinyin').value = '';
  $('form-traditional').value = '';
  $('form-traditional').dataset.edited = '';
  $('form-traditional').dataset.auto = '';
  hide('form-delete-btn');
  hide('form-reset-btn');
  hide('form-known-btn');
  hide('form-library-reset-btn');
  hide('library-reset-confirm');
  hide('hanziway-link');
  const compSection = $('components-edit-section');
  if (compSection) { compSection.innerHTML = ''; compSection.classList.add('hidden'); }
  hide('components-edit-toggle');
  $('en-inputs-container').innerHTML = '';
  addEnInput('');
  $('de-inputs-container').innerHTML = '';
  if (secondaryLang) addDeInput('');
  applySecondaryLangVisibility();
  formTags = [];
  renderFormTags();
  $('form-tag-input').value = '';
  const notice = $('review-notice');
  if (notice) notice.remove();
  show('start-training-row');
  $('form-start-training').checked = false;
  $('hmm-builder-container').innerHTML = '';
  hide('edit-extras');
}

// A translation input's `data-source` tracks whether its current value came
// verbatim from a dictionary lookup ("cedict", set by handleTranslate/
// openEditForm) or was typed/edited by hand ("user", the default and what
// any edit permanently downgrades it to) — see translation-ranking settings.
function markInputEdited(input) {
  input.dataset.source = 'user';
}

function addEnInput(value = '', source = 'user') {
  const container = $('en-inputs-container');
  const wrapper = document.createElement('div');
  wrapper.className = 'flex items-center gap-2 mb-2';
  const placeholder = escHtml(LANG_NAMES[primaryLang] || primaryLang);
  wrapper.innerHTML = `
    <input type="text" class="en-input flex-1 border border-gray-300 rounded-lg px-3 py-2 focus:outline-none focus:ring-2 focus:ring-blue-500"
           placeholder="${placeholder}" value="${escHtml(value)}">
    <button type="button" class="btn-remove-en text-gray-400 hover:text-red-500 text-xl leading-none" title="Remove">×</button>`;
  const input = wrapper.querySelector('.en-input');
  input.dataset.source = source;
  input.addEventListener('input', () => markInputEdited(input));
  wrapper.querySelector('.btn-remove-en').addEventListener('click', () => {
    if (container.children.length > 1) wrapper.remove();
  });
  container.appendChild(wrapper);
}

function addDeInput(value = '', source = 'user') {
  const container = $('de-inputs-container');
  const wrapper = document.createElement('div');
  wrapper.className = 'flex items-center gap-2 mb-2';
  const placeholder = escHtml(LANG_NAMES[secondaryLang] || secondaryLang);
  wrapper.innerHTML = `
    <input type="text" class="de-input flex-1 border border-gray-300 rounded-lg px-3 py-2 focus:outline-none focus:ring-2 focus:ring-blue-500"
           placeholder="${placeholder}" value="${escHtml(value)}">
    <button type="button" class="btn-remove-de text-gray-400 hover:text-red-500 text-xl leading-none" title="Remove">×</button>`;
  const input = wrapper.querySelector('.de-input');
  input.dataset.source = source;
  input.addEventListener('input', () => markInputEdited(input));
  wrapper.querySelector('.btn-remove-de').addEventListener('click', () => {
    if (container.children.length > 1) wrapper.remove();
  });
  container.appendChild(wrapper);
}

function buildFormPayload() {
  const pinyin = $('form-pinyin').value.trim();
  const enInputs = Array.from(document.querySelectorAll('.en-input')).filter(i => i.value.trim());
  const translations = {
    [primaryLang]: enInputs.map(i => i.value.trim()),
  };
  const translationSources = {
    [primaryLang]: enInputs.map(i => i.dataset.source || 'user'),
  };
  if (secondaryLang) {
    const deInputs = Array.from(document.querySelectorAll('.de-input')).filter(i => i.value.trim());
    translations[secondaryLang] = deInputs.map(i => i.value.trim());
    translationSources[secondaryLang] = deInputs.map(i => i.dataset.source || 'user');
  }
  const payload = {
    zh_text: $('form-zh').value.trim(),
    pinyin: pinyin,
    translations,
    translation_sources: translationSources,
    tags: [...formTags],
    start_training: $('form-start-training').checked,
  };
  // Without an edit, the server keeps the form (or looks it up again for a
  // changed text).
  if ($('form-traditional').dataset.edited) payload.traditional = $('form-traditional').value.trim();
  return payload;
}

async function handleFormSubmit(e) {
  e.preventDefault();
  const payload = buildFormPayload();
  if (!payload.zh_text) { alert(t('vocab.zhRequired')); return; }
  const totalTranslations = Object.values(payload.translations).reduce((s, a) => s + a.length, 0);
  if (!totalTranslations) { alert(t('vocab.translationRequired')); return; }

  const signal = subjectSignal;
  // A second tap on Save during a slow request added the word twice.
  await withBusyButton($('word-form').querySelector('button[type="submit"]'), async () => {
    try {
      if (editingWordId) {
        await apiFetch(`/api/words/${editingWordId}`, {
          method: 'PUT',
          body: JSON.stringify(payload),
        });
      } else {
        await apiFetch('/api/words', {
          method: 'POST',
          body: JSON.stringify(payload),
        });
      }
      if (!signal.aborted) {
        resetForm();
        closeVocabSheet();
      }
      loadTags();
      loadWords();
      loadVocabSummary();
    } catch (e) {
      showToastError(e.message);
    }
  });
}

// deleteWord asks for confirmation and deletes a word. Returns true when
// the word was deleted.
async function deleteWord(id) {
  if (!confirm(t('vocab.confirmDelete'))) return false;
  try {
    await apiFetch(`/api/words/${id}`, { method: 'DELETE' });
    loadTags();
    loadWords();
    loadVocabSummary();
    return true;
  } catch (e) {
    showToastError(e.message);
    return false;
  }
}

async function resetWordProgress() {
  if (!editingWordId) return;
  if (!confirm(t('vocab.resetWordConfirm'))) return;
  const signal = subjectSignal;
  try {
    const word = await apiFetch(`/api/words/${editingWordId}/reset`, { method: 'POST' });
    if (!signal.aborted) openEditForm(word);
    loadWords();
  } catch (e) {
    showToastError(e.message);
  }
}

// libraryDiffLines turns a library diff (GET /api/words/{id}/library-diff)
// into the lines of the reset confirmation: removed glosses, glosses that
// come back, then the pinyin change. It is empty when a reset changes nothing.
function libraryDiffLines(diff) {
  const lines = [];
  for (const kind of ['remove', 'restore']) {
    for (const lang of Object.keys(diff?.[kind] || {}).sort()) {
      const texts = diff[kind][lang] || [];
      if (texts.length) lines.push({ kind, lang, texts });
    }
  }
  if (diff?.pinyin) lines.push({ kind: 'pinyin', mine: diff.pinyin.mine, library: diff.pinyin.library });
  if (diff?.traditional) lines.push({ kind: 'traditional', mine: diff.traditional.mine, library: diff.traditional.library });
  return lines;
}

// loadLibraryDiff shows "Reset to library" when the word differs from its
// library word, with the changes a reset makes in the confirmation box.
async function loadLibraryDiff(wordId, signal) {
  hide('form-library-reset-btn');
  hide('library-reset-confirm');
  if (!wordId) return;
  let lines = [];
  try {
    lines = libraryDiffLines(await apiFetch(`/api/words/${wordId}/library-diff`, { signal }));
  } catch { /* no reset offered */ }
  if (signal.aborted || lines.length === 0) return;
  $('library-reset-lines').innerHTML = lines.map(line => {
    const text = line.kind === 'pinyin' || line.kind === 'traditional'
      ? t(line.kind === 'pinyin' ? 'vocab.resetLibraryPinyin' : 'vocab.resetLibraryTraditional',
        { mine: line.mine || '—', library: line.library || '—' })
      : t(line.kind === 'remove' ? 'vocab.resetLibraryRemoves' : 'vocab.resetLibraryRestores',
        { lang: line.lang.toUpperCase(), texts: line.texts.join(', ') });
    return `<li>${escHtml(text)}</li>`;
  }).join('');
  show('form-library-reset-btn');
}

async function resetToLibrary() {
  if (!editingWordId) return;
  const signal = subjectSignal;
  try {
    const word = await apiFetch(`/api/words/${editingWordId}/reset-library`, { method: 'POST' });
    if (!signal.aborted) openEditForm(word);
    loadWords();
  } catch (e) {
    showToastError(e.message);
  }
}

async function toggleWordKnown() {
  if (!editingWordId) return;
  const signal = subjectSignal;
  const id = editingWordId;
  const known = !$('form-known-btn').dataset.known;
  try {
    await apiFetch(`/api/words/${id}/known`, { method: 'POST', body: JSON.stringify({ known }) });
    loadWords();
    const word = await apiFetch(`/api/words/${id}`, { signal });
    if (!signal.aborted) openEditForm(word);
  } catch (e) {
    if (isAbortError(e)) return;
    showToastError(e.message);
  }
}

async function applyPinyin(newPinyin) {
  if (!newPinyin) return;
  const field = $('form-pinyin');
  const current = field.value.trim();
  if (!current) {
    field.value = newPinyin;
  } else if (current !== newPinyin) {
    if (confirm(t('vocab.replacePinyin', { old: current, new: newPinyin }))) {
      field.value = newPinyin;
    }
  }
}

let pinyinTimer = null;
// Typing and blur both look up pinyin; the newest lookup wins.
const pinyinRequest = latestRequest();

async function fetchAndFillPinyin(zh) {
  if (!zh) return;
  const signal = pinyinRequest(subjectSignal);
  try {
    const result = await apiFetch('/api/pinyin', {
      method: 'POST',
      body: JSON.stringify({ zh_text: zh }),
      signal,
    });
    if (signal.aborted) return;
    await applyPinyin(result.pinyin);
  } catch (_) {}
}

// chineseFormsUpdate decides the Chinese and the Traditional field after a
// /api/chinese-forms lookup of the typed text. trad is the Traditional field
// ({value, auto: filled by this lookup, edited: send it on save}). A form the
// learner typed, or that the word already had, is kept. A typed traditional
// text is sent as the word's form; a dictionary form is not (the server fills
// the same form on save).
function chineseFormsUpdate(typed, res, trad) {
  const zh = res.simplified || typed;
  if (trad.value && !trad.auto) return { zh, trad };
  return { zh, trad: { value: res.traditional || '', auto: true, edited: zh !== typed } };
}

const chineseFormsRequest = latestRequest();

// applyChineseForms converts a traditional input in the Chinese field to
// simplified and fills the Traditional field (when leaving the field).
async function applyChineseForms() {
  const zhInput = $('form-zh');
  const typed = zhInput.value.trim();
  if (!typed) return;
  const signal = chineseFormsRequest(subjectSignal);
  let res;
  try {
    res = await apiFetch('/api/chinese-forms', {
      method: 'POST',
      body: JSON.stringify({ zh_text: typed }),
      signal,
    });
  } catch (_) { return; }
  if (signal.aborted || zhInput.value.trim() !== typed) return;
  const field = $('form-traditional');
  const { zh, trad } = chineseFormsUpdate(typed, res, {
    value: field.value.trim(), auto: field.dataset.auto === '1', edited: !!field.dataset.edited,
  });
  zhInput.value = zh;
  field.value = trad.value;
  field.dataset.auto = trad.auto ? '1' : '';
  field.dataset.edited = trad.edited ? '1' : '';
}

function initTranslateButton() {
  show('translate-btn');
}

async function handleTranslate() {
  const btn = $('translate-btn');
  const signal = subjectSignal;
  const zh = $('form-zh').value.trim();
  const enInputs = document.querySelectorAll('.en-input');
  const deInputs = document.querySelectorAll('.de-input');
  const en = enInputs.length > 0 ? enInputs[0].value.trim() : '';
  const de = deInputs.length > 0 ? deInputs[0].value.trim() : '';

  if (!zh && !en && !de) {
    alert(t('vocab.enterTextFirst'));
    return;
  }

  const origText = btn.textContent;
  btn.textContent = t('vocab.translating');
  btn.disabled = true;

  // A field whose translation fails stays empty, but a timeout is shown.
  const skipFailed = err => {
    if (isTimeoutError(err) || isAbortError(err)) throw err;
    return null;
  };

  try {
    // Translate zh → primary language (en-inputs-container) if that field is empty.
    // Uses the user's actual primary_lang setting, not a hardcoded 'EN' — the
    // primary/secondary language pair is user-configurable and can be swapped
    // (e.g. German as primary), so the target language must follow the field
    // it's about to fill, not the field's fixed DOM id (issue #342).
    const enPromise = (zh && !en)
      ? apiFetch('/api/translate', {
          method: 'POST',
          body: JSON.stringify({ zh_text: zh, target_lang: primaryLang }),
          timeoutMs: API_SLOW_TIMEOUT_MS,
          signal,
        }).catch(skipFailed)
      : Promise.resolve(null);

    // Translate zh → secondary language (de-inputs-container) if that field
    // is empty and a secondary language is configured.
    const dePromise = (zh && !de && secondaryLang)
      ? apiFetch('/api/translate', {
          method: 'POST',
          body: JSON.stringify({ zh_text: zh, target_lang: secondaryLang }),
          timeoutMs: API_SLOW_TIMEOUT_MS,
          signal,
        }).catch(skipFailed)
      : Promise.resolve(null);

    // Translate en/de → zh if zh field is empty
    const zhPromise = (!zh && (en || de))
      ? apiFetch('/api/translate', {
          method: 'POST',
          body: JSON.stringify({ source_text: en || de }),
          timeoutMs: API_SLOW_TIMEOUT_MS,
          signal,
        }).catch(skipFailed)
      : Promise.resolve(null);

    const [enResult, deResult, zhResult] = await Promise.all([enPromise, dePromise, zhPromise]);
    if (signal.aborted) return;

    if (zhResult) {
      if (zhResult.zh_text) $('form-zh').value = zhResult.zh_text;
      await applyPinyin(zhResult.pinyin);
    } else if (enResult) {
      await applyPinyin(enResult.pinyin);
    } else if (deResult) {
      await applyPinyin(deResult.pinyin);
    }

    if (enResult) {
      const translTexts = enResult.translations || (enResult.source_text ? [enResult.source_text] : []);
      if (translTexts.length > 0) {
        const container = $('en-inputs-container');
        container.innerHTML = '';
        for (const tr of translTexts) addEnInput(tr, 'cedict');
      }
    }

    if (deResult) {
      const translTexts = deResult.translations || (deResult.source_text ? [deResult.source_text] : []);
      if (translTexts.length > 0) {
        const container = $('de-inputs-container');
        container.innerHTML = '';
        for (const tr of translTexts) addDeInput(tr, 'cedict');
      }
    }
  } catch (e) {
    if (isAbortError(e)) return;
    showToastError(e.message);
  } finally {
    btn.textContent = origText;
    btn.disabled = false;
  }
}
