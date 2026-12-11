import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'
import tailwindcss from '@tailwindcss/vite'

export default defineConfig({
  plugins: [react(), tailwindcss()],
  build: {
    outDir: '../internal/server/dist',
    emptyOutDir: true,
    // Use terser instead of esbuild minifier to avoid corrupting pre-minified
    // @xterm/xterm@6.0.0 InputHandler.requestMode (xterm.js#5800 ReferenceError on DECRQM)
    minify: 'terser',
  },
  server: {
    proxy: {
      '/api': 'http://127.0.0.1:3083',
    },
  },
})
