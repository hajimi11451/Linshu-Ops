import { fileURLToPath, URL } from 'node:url'

import { defineConfig } from 'vite'
import vue from '@vitejs/plugin-vue'
import tailwindcss from '@tailwindcss/vite'

// https://vite.dev/config/
export default defineConfig({
  plugins: [
    vue(),
    tailwindcss(),
  ],
  resolve: {
    alias: {
      '@': fileURLToPath(new URL('./src', import.meta.url))
    },
  },
  build: {
    outDir: '../web/dist',
    emptyOutDir: true,
    chunkSizeWarningLimit: 1200,
  },
  server: {
    port: 9000,
    proxy: {
      '/user': {
        target: 'http://localhost:9003',
        changeOrigin: true
      },
      '/info': {
        target: 'http://localhost:9003',
        changeOrigin: true
      },
      '/api': {
        target: 'http://localhost:9003',
        changeOrigin: true
      },
      '/diagnosis': {
        target: 'http://localhost:9003',
        changeOrigin: true
      },
      '/ws': {
        target: 'ws://localhost:9003',
        ws: true,
        changeOrigin: true
      }
    }
  }
})
