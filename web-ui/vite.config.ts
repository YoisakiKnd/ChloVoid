import adapter from '@sveltejs/adapter-static';
import { sveltekit } from '@sveltejs/kit/vite';
import tailwind from '@tailwindcss/vite';
import { defineConfig } from 'vite';

export default defineConfig({
  plugins: [{
    name: 'katex-woff2-only',
    enforce: 'pre',
    transform(code, id) {
      if (id.endsWith('/katex/dist/katex.min.css')) {
        return code.replace(/,url\([^)]*\.(?:ttf|woff)\)\s*format\([^)]+\)/g, '');
      }
    }
  }, tailwind(), sveltekit({ adapter: adapter({ fallback: 'index.html' }) })],
  server: { proxy: { '/api': 'http://127.0.0.1:8080' } }
});
