/// <reference types="vitest/config" />
import { svelte } from '@sveltejs/vite-plugin-svelte';
import { svelteTesting } from '@testing-library/svelte/vite';
import { defineConfig, type Plugin } from 'vite';

// In production the Go server serves the kit's theme.js at a hashed /_kit/ path and rewrites index.html;
// the dev server serves the package's file at the plain path instead.
const kitThemeScript: Plugin = {
  name: 'kit-theme-script',
  configureServer(server) {
    server.middlewares.use((req, _res, next) => {
      const r = req as unknown as { url?: string }; // node's request type; @types/node is not installed
      if (r.url === '/_kit/theme.js') r.url = '/node_modules/@webmcp-kit/ui/theme.js';
      next();
    });
  },
};

export default defineConfig({
  plugins: [svelte(), svelteTesting(), kitThemeScript],
  build: {
    outDir: 'dist',
    emptyOutDir: true,
    sourcemap: false,
    assetsInlineLimit: 0,
  },
  server: {
    host: '127.0.0.1',
    proxy: {
      '/api': 'http://127.0.0.1:8791',
      '/auth': 'http://127.0.0.1:8791',
      '/favicon.svg': 'http://127.0.0.1:8791',
    },
  },
  test: {
    // Pure modules run in node; component tests opt into jsdom with a @vitest-environment comment.
    environment: 'node',
    css: true,
  },
});
