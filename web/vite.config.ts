import react from '@vitejs/plugin-react';
import { createHash } from 'node:crypto';
import { readdirSync, readFileSync } from 'node:fs';
import { defineConfig, type Plugin } from 'vite';

// Gives the service worker the list of files to keep, and a version that changes with any of them.
function precache(): Plugin {
  return {
    name: 'precache-list',
    apply: 'build',
    enforce: 'post',
    generateBundle(_options, bundle) {
      const worker = bundle['sw.js'];
      if (worker?.type !== 'chunk') throw new Error('sw.js is missing from the build');
      const icons = readdirSync('public/icons').map((name) => 'icons/' + name);
      const files = [...Object.keys(bundle).filter((name) => name !== 'sw.js' && !name.endsWith('.map')), ...icons, 'manifest.webmanifest'].sort();
      const hash = createHash('sha256');
      for (const name of files) {
        const built = bundle[name];
        hash.update(name).update(!built ? readFileSync('public/' + name) : built.type === 'chunk' ? built.code : built.source);
      }
      const list = JSON.stringify(files.filter((name) => name !== 'index.html').map((name) => '/app/' + name).concat('/app/'));
      const code = worker.code.replaceAll('__FILES__', list).replaceAll('__VERSION__', JSON.stringify(hash.digest('hex').slice(0, 12)));
      if (code.includes('__FILES__') || code.includes('__VERSION__')) throw new Error('the file list was not put into sw.js');
      worker.code = code;
    },
  };
}

export default defineConfig({
  base: '/app/',
  plugins: [react(), precache()],
  build: {
    target: 'es2023',
    assetsInlineLimit: 0, // the security policy has no room for inline files
    modulePreload: { polyfill: false },
    rolldownOptions: {
      input: { main: 'index.html', sw: 'src/sw.ts' },
      output: { entryFileNames: (chunk) => (chunk.name === 'sw' ? 'sw.js' : 'assets/[name]-[hash].js') },
    },
  },
  test: { include: ['src/**/*.test.{ts,tsx}'] },
} as Parameters<typeof defineConfig>[0]);
