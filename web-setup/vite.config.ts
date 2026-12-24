import { writeFileSync } from 'node:fs'
import { fileURLToPath, URL } from 'node:url'
import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'
import tailwindcss from '@tailwindcss/vite'

const isVercel = process.env.VERCEL === '1' || process.env.VERCEL === 'true'
const gitkeepPath = fileURLToPath(new URL('../internal/webui/dist/.gitkeep', import.meta.url))

export default defineConfig({
  plugins: [
    react(),
    tailwindcss(),
    {
      name: 'preserve-embed-gitkeep',
      closeBundle() {
        if (!isVercel) {
          writeFileSync(
            gitkeepPath,
            'placeholder so go:embed all:dist compiles before make web-setup runs\n',
            'utf8',
          )
        }
      },
    },
  ],
  define: {
    'import.meta.env.VITE_PUBLIC_DOWNLOAD_SITE': JSON.stringify(isVercel ? 'true' : 'false'),
  },
  resolve: {
    alias: {
      '@': fileURLToPath(new URL('./src', import.meta.url)),
    },
  },
  build: {
    // Vercel serves web-setup/dist; local remctl go:embed reads ../internal/webui/dist
    outDir: isVercel ? 'dist' : '../internal/webui/dist',
    emptyOutDir: true,
    sourcemap: false,
  },
  server: {
    port: 3002,
    proxy: {
      '/api/ops': {
        target: 'http://127.0.0.1:3001',
        changeOrigin: true,
      },
    },
  },
})
