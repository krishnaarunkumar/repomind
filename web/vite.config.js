import { defineConfig } from 'vite';
import react from '@vitejs/plugin-react';
export default defineConfig({
    plugins: [react()],
    server: {
        host: true,
        allowedHosts: true,
        proxy: {
            '/api': 'http://127.0.0.1:8080',
            '/healthz': 'http://127.0.0.1:8080',
        },
    },
    build: {
        outDir: 'dist',
        sourcemap: false,
    },
});
