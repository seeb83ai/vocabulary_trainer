// Loads the shipped page scripts from service/frontend/ for the Vitest tests.
import { readFileSync } from 'node:fs';
import { join } from 'node:path';

const FRONTEND_DIR = join(import.meta.dirname, '..', 'service', 'frontend');

const read = file => readFileSync(join(FRONTEND_DIR, file), 'utf8');

// pendingFetch never answers. Use it for scripts that send a request at load
// time, when the test does not need the reply.
export const pendingFetch = () => new Promise(() => {});

// loadFrontend evaluates the page scripts `files`, in page order, in one
// function scope and returns an object with the requested top-level `names`.
// Each call has its own scope, so page state does not leak between loads. A
// name is live: a read gives the current value, and an assignment
// (page.voiceUnavailable = true, page.loadNextCard = vi.fn()) also changes it
// for the scripts.
// Options:
//   html  - page file that becomes the document body. Scripts that add
//           listeners at load time (settings.js, mnemonics.js, texts.js) need it.
//   fetch - fetch stub for the scripts. Default: the global fetch at call time.
export function loadFrontend(files, names, { html, fetch } = {}) {
  if (html) document.body.innerHTML = read(html);
  const accessors = names.map(n => `get ${n}() { return ${n}; }, set ${n}(value) { ${n} = value; }`);
  const run = new Function('fetch', `${files.map(read).join('\n;\n')}\n;return { ${accessors.join(', ')} };`);
  return run(fetch || ((...args) => globalThis.fetch(...args)));
}
