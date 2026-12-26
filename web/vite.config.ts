import { fileURLToPath, URL } from 'node:url';
import tailwindcss from '@tailwindcss/vite';
import react from '@vitejs/plugin-react';
import { defineConfig } from 'vite';

const api = process.env.REPOMIND_API_URL ?? 'http://127.0.0.1:8080';

export default defineConfig({
  plugins: [react(), tailwindcss()],
  resolve: { alias: { '@': fileURLToPath(new URL('./src', import.meta.url)) } },
  server: {
    // Loopback only: the API may run without accounts.
    host: '127.0.0.1',
    port: 3000,
    proxy: { '/api': api, '/healthz': api, '/readyz': api },
  },
  build: { outDir: 'dist', sourcemap: false },
});
