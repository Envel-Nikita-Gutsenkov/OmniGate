import test from 'node:test';
import assert from 'node:assert/strict';
import { loadUI } from './helpers.mjs';

const env = loadUI();
const { ctx } = env;

test('Russian and English dictionaries have identical key sets', () => {
  const ru = Object.keys(ctx.I18N.ru).sort();
  const en = Object.keys(ctx.I18N.en).sort();
  assert.deepEqual(en, ru);
});

test('every dictionary value is a non-empty string', () => {
  for (const lang of ['ru', 'en']) {
    for (const [k, v] of Object.entries(ctx.I18N[lang])) {
      assert.equal(typeof v, 'string', `${lang}.${k} must be string`);
      assert.ok(v.trim().length > 0, `${lang}.${k} must not be empty`);
    }
  }
});

test('English dictionary contains no Russian Cyrillic text', () => {
  for (const [k, v] of Object.entries(ctx.I18N.en)) {
    assert.doesNotMatch(v, /[А-Яа-яЁё]/, `en.${k} contains Cyrillic: ${v}`);
  }
});

test('t falls back to English, then key itself', () => {
  ctx.S.lang = 'ru';
  assert.equal(ctx.t('ai_status_running'), ctx.I18N.ru.ai_status_running);
  ctx.S.lang = 'en';
  assert.equal(ctx.t('ai_status_running'), ctx.I18N.en.ai_status_running);
  assert.equal(ctx.t('definitely_missing_key'), 'definitely_missing_key');
});
