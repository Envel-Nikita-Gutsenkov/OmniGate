import fs from 'node:fs';
import path from 'node:path';
import vm from 'node:vm';
import { fileURLToPath } from 'node:url';

const ROOT = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '../..');

function makeStorage() {
  const store = new Map();
  return {
    getItem: (k) => (store.has(k) ? store.get(k) : null),
    setItem: (k, v) => store.set(k, String(v)),
    removeItem: (k) => store.delete(k),
    clear: () => store.clear(),
  };
}

// Minimal browser-like sandbox sufficient for pure render/helper modules.
export function loadUI(files) {
  const sandbox = {
    console,
    localStorage: makeStorage(),
    sessionStorage: makeStorage(),
    document: {
      documentElement: {
        dataset: {},
        className: '',
        setAttribute() {},
        removeAttribute() {},
        getAttribute() { return null; },
      },
      body: { classList: { add() {}, remove() {}, toggle() {} } },
      getElementById: () => null,
      querySelector: () => null,
      querySelectorAll: () => [],
      addEventListener() {},
    },
    matchMedia: () => ({ matches: false, addEventListener() {}, removeEventListener() {} }),
    window: {},
    location: { hash: '', pathname: '/', href: 'https://localhost/' },
    navigator: { language: 'en' },
    setTimeout,
    clearTimeout,
    setInterval,
    clearInterval,
    URLSearchParams,
    URL,
    addEventListener() {},
    removeEventListener() {},
  };
  sandbox.window = sandbox;
  const ctx = vm.createContext(sandbox);
  const defaults = [
    'web/static/js/core/i18n.ru.js',
    'web/static/js/core/i18n.en.js',
    'web/static/js/core/i18n.js',
    'web/static/js/core/core.js',
    'web/static/js/ui/status.js',
    'web/static/js/ui/components.js',
  ];
  for (const rel of (files || defaults)) {
    const full = path.join(ROOT, rel);
    vm.runInContext(fs.readFileSync(full, 'utf8'), ctx, { filename: rel });
  }
  vm.runInContext(
    'globalThis.S = S; globalThis.I18N = I18N; ' +
    'if (typeof UI !== "undefined") globalThis.UI = UI; ' +
    'if (typeof PAGE_SIZES !== "undefined") globalThis.PAGE_SIZES = PAGE_SIZES;',
    ctx,
  );
  return {
    ctx,
    run(code) { return vm.runInContext(code, ctx); },
    file(rel) {
      vm.runInContext(fs.readFileSync(path.join(ROOT, rel), 'utf8'), ctx, { filename: rel });
    },
    root: ROOT,
  };
}
