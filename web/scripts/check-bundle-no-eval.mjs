// Fails CI if production shell or toolchain bundles contain CSP-blocked eval patterns.
import { readdirSync, readFileSync } from 'node:fs';
import { join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { dirname, resolve } from 'node:path';

const root = resolve(dirname(fileURLToPath(import.meta.url)), '..');
const dirs = [join(root, 'dist'), join(root, 'dist-toolchain')];

const patterns = [
  { name: 'eval()', re: /\beval\s*\(/ },
  { name: 'new Function', re: /\bnew\s+Function\b/ },
  { name: 'Function(return)', re: /Function\s*\(\s*['"]return/ },
  { name: 'setTimeout(string)', re: /setTimeout\s*\(\s*['"]/ },
];

function walk(dir, out) {
  for (const ent of readdirSync(dir, { withFileTypes: true })) {
    const p = join(dir, ent.name);
    if (ent.isDirectory()) walk(p, out);
    else if (/\.(js|mjs|cjs)$/.test(ent.name)) out.push(p);
  }
}

const bad = [];
for (const dir of dirs) {
  const files = [];
  walk(dir, files);
  for (const file of files) {
    const s = readFileSync(file, 'utf8');
    for (const p of patterns) {
      if (p.re.test(s)) bad.push({ file, pattern: p.name });
    }
  }
}

if (bad.length) {
  console.error('CSP unsafe-eval patterns in built bundles:');
  for (const { file, pattern } of bad) {
    console.error(`  ${pattern}: ${file}`);
  }
  process.exit(1);
}
console.log('check-bundle-no-eval: ok');