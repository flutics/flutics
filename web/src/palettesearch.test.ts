import { describe, it } from 'node:test';
import assert from 'node:assert/strict';
import { recordItems } from './palettesearch.ts';

describe('recordItems', () => {
  it('maps hits to shell hrefs with app/type labels and drops unlinked types', () => {
    const items = recordItems('main', [
      { app: 'crm', app_name: 'CRM', type: 'contact', id: 'a b', title: 'Ada', subtitle: 'ada@x.io', path: '/contacts/a%20b' },
      { app: 'crm', app_name: 'CRM', type: 'contact', id: 'a b', title: 'Dup', path: '/contacts/a%20b' },
      { app: 'crm', app_name: 'CRM', type: 'note', id: '1', title: 'No link' },
      { app: 'crm', app_name: 'CRM', type: 'note', id: '2', title: 'Escape', path: '/c/../../settings' },
    ]);
    assert.deepEqual(items, [
      { key: 'crm/contact/a b', title: 'Ada', subtitle: 'ada@x.io', label: 'CRM · contact', to: '/w/main/apps/crm/contacts/a%20b' },
    ]);
  });
});
