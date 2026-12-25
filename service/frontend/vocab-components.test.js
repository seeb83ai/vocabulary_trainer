import { describe, it, expect } from 'vitest';
import { loadFrontend } from '../../test-helpers/load-frontend.js';

const { renderComponentRow } = loadFrontend(['i18n.js', 'app.js', 'vocab-list.js', 'vocab-components.js'], [
  'renderComponentRow',
]);

describe('renderComponentRow pinyin column', () => {
  it('shows pinyin when present', () => {
    const html = renderComponentRow({ character: '女', pinyin: 'nǚ', definition_en: 'woman', definition_de: 'Frau' });
    expect(html).toContain('nǚ');
  });

  it('shows dash when pinyin is absent', () => {
    const html = renderComponentRow({ character: '女', definition_en: 'woman', definition_de: 'Frau' });
    expect(html).toContain('—');
  });

  it('shows dash when pinyin is empty string', () => {
    const html = renderComponentRow({ character: '女', pinyin: '', definition_en: 'woman' });
    expect(html).toContain('—');
  });

  it('escapes special chars in pinyin', () => {
    const html = renderComponentRow({ character: '女', pinyin: '<b>test</b>' });
    expect(html).not.toContain('<b>');
    expect(html).toContain('&lt;b&gt;');
  });
});
