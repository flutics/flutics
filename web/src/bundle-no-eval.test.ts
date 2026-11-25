import { describe, it } from 'node:test';
import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { fileURLToPath } from 'node:url';
import { dirname, join } from 'node:path';

const webRoot = join(dirname(fileURLToPath(import.meta.url)), '..');

describe('production bundles avoid CSP-blocked eval', () => {
  it('check-bundle-no-eval passes on dist and dist-toolchain', () => {
    const r = spawnSync(process.execPath, [join(webRoot, 'scripts/check-bundle-no-eval.mjs')], {
      cwd: webRoot,
      encoding: 'utf8',
    });
    assert.equal(
      r.status,
      0,
      `check-bundle-no-eval failed:\n${r.stdout}\n${r.stderr}`,
    );
  });
});