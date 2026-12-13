/// <reference types="node" />
import { cp, readFile } from 'node:fs/promises';
import { dirname, join, normalize } from 'node:path';
import { fileURLToPath } from 'node:url';
import react from '@vitejs/plugin-react';
import { loadEnv, type Plugin, type ProxyOptions } from 'vite';
import { defineConfig } from 'vitest/config';

// The PDF viewer (pdf.js) reads character maps and the standard fonts from files when a PDF does not embed
// them (common for Korean text). They are served from this origin under pdfjs/, like every other file.
const pdfjsRoot = dirname(fileURLToPath(import.meta.resolve('pdfjs-dist/package.json')));
const pdfjsData = ['cmaps', 'standard_fonts'];

function pdfjsFiles(): Plugin {
  return {
    name: 'pdfjs-files',
    configureServer(server) {
      server.middlewares.use('/pdfjs/', async (request, response, next) => {
        const path = normalize(decodeURIComponent((request.url ?? '').split('?')[0] ?? '')).replace(/^[/\\]+/, '');
        if (!pdfjsData.some((dir) => path.startsWith(`${dir}/`))) return next();
        try {
          response.end(await readFile(join(pdfjsRoot, path)));
        } catch {
          next();
        }
      });
    },
    async writeBundle(options) {
      for (const dir of pdfjsData) {
        await cp(join(pdfjsRoot, dir), join(options.dir ?? 'dist', 'pdfjs', dir), { recursive: true });
      }
    },
  };
}

export default defineConfig(({ mode }) => {
  // The server serves web/dist from its own origin, so the page calls /api/... with no CORS and no server address.
  // `npm run dev` forwards /api to a local dev build of the server (go run -tags dev ./cmd/study).
  const env = loadEnv(mode, '.', 'STUDY_');
  const apiTarget = env.STUDY_API_PROXY ?? 'http://localhost:8091';
  const targetOrigin = new URL(apiTarget).origin;
  const proxy = {
    '/api': {
      target: apiTarget,
      changeOrigin: true,
      bypass(request) {
        // Translate only same-origin local requests; a foreign Origin is passed on unchanged
        // so the server's cross-site check keeps rejecting it.
        const origin = request.headers.origin;
        const host = request.headers.host;
        if (host && (origin === `http://${host}` || origin === `https://${host}`)) {
          request.headers.origin = targetOrigin;
        }
      },
    },
  } satisfies Record<string, ProxyOptions>;

  return {
    // Relative asset URLs keep the build independent of the path it is served from.
    base: './',
    plugins: [react(), pdfjsFiles()],
    // No asset goes into a style sheet as a data: address: the page's content policy loads fonts (those formulas
    // are set in) from this origin only.
    build: { assetsInlineLimit: 0 },
    server: { proxy },
    preview: { proxy },
    test: { include: ['src/**/*.test.{ts,tsx}'] },
  };
});
