import { describe, it } from 'node:test';
import assert from 'node:assert/strict';
import en from './locales/en.ts';
import ptBR from './locales/pt-BR.ts';
import { pickLocale, resolveLocale, formatCurrency, formatDate, formatNumber, localizeApp } from './locale.ts';

describe('i18n catalogs', () => {
  it('en and pt-BR have the same keys and non-empty values', () => {
    assert.deepEqual(Object.keys(en).sort(), Object.keys(ptBR).sort());
    for (const [key, value] of Object.entries(en)) {
      assert.equal(value, key, `en catalog value must mirror its English source key: ${key}`);
      assert.ok(ptBR[key]?.trim(), `pt-BR value is empty for: ${key}`);
    }
  });

  it('resolves explicit preference, browser language, then English', () => {
    assert.equal(resolveLocale('pt-BR', ['en-US']), 'pt-BR');
    assert.equal(resolveLocale('en', ['pt-BR']), 'en');
    assert.equal(resolveLocale('', ['pt-BR', 'en']), 'pt-BR');
    assert.equal(resolveLocale(undefined, ['pt', 'en']), 'pt-BR');
    assert.equal(resolveLocale(undefined, ['fr-FR', 'en-US']), 'en');
    assert.equal(resolveLocale(undefined, ['fr-FR']), 'en');
    assert.equal(pickLocale([]), 'en');
  });

  it('formats dates, numbers and currencies with Intl for the active locale', () => {
    assert.notEqual(formatNumber(1234.5, 'pt-BR'), formatNumber(1234.5, 'en'));
    assert.match(formatCurrency(1234.5, 'BRL', 'pt-BR'), /R\$/);
    assert.notEqual(formatDate('2026-01-15', 'pt-BR'), formatDate('2026-01-15', 'en'));
    assert.match(formatDate('2026-01-15', 'en', { month: 'long', day: 'numeric', timeZone: 'America/Sao_Paulo' }), /15/);
    // timeStyle must give date and time, not throw.
    assert.match(formatDate('2026-01-15T14:30:00Z', 'en', { dateStyle: 'short', timeStyle: 'short', timeZone: 'UTC' }), /1\/15\/26.*2:30/);
  });

  it('picks localized manifest labels with fallback', () => {
    const app = { name: 'Sales', description: 'Base', labels: { 'pt-BR': { name: 'Vendas', description: 'PT' } } };
    assert.deepEqual(localizeApp(app, 'pt-BR'), { ...app, name: 'Vendas', description: 'PT' });
    assert.equal(localizeApp(app, 'en').name, 'Sales');
  });
});
