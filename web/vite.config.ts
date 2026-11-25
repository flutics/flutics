import { dirname, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { defineConfig } from 'vite';
import react from '@vitejs/plugin-react';

const root = dirname(fileURLToPath(import.meta.url));

export default defineConfig({
  plugins: [react()],
  resolve: {
    alias: {
      // rc-resize-observer → resize-observer-polyfill uses Function('return this')(); CSP-safe shim uses native RO.
      'resize-observer-polyfill': resolve(root, 'shims/resize-observer-polyfill.js'),
    },
  },
  server: {
    port: 5173,
    proxy: { '/api': 'http://localhost:8080', '/sso': 'http://localhost:8080', '/scim': 'http://localhost:8080' },
  },
  build: {
    outDir: 'dist',
    chunkSizeWarningLimit: 2000,
    sourcemap: false,
  },
});
