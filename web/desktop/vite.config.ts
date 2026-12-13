import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'
import tailwindcss from '@tailwindcss/vite'
import fs from 'node:fs'
import path from 'node:path'

// The chooser is served by the desktop shell from its own embedded copy (web/desktop/embed.go),
// not by the Go server that embeds web/dist: relative asset paths, no public dir, no service worker.
export default defineConfig({
  root: import.meta.dirname,
  base: './',
  publicDir: false,
  plugins: [
    react(),
    tailwindcss(),
    {
      // emptyOutDir removes the committed placeholder the Go embed needs on a fresh checkout.
      name: 'keep-placeholder',
      closeBundle() {
        fs.writeFileSync(path.resolve(import.meta.dirname, 'dist/.gitkeep'), '')
      },
    },
  ],
  resolve: {
    alias: { '@': path.resolve(import.meta.dirname, '../src') },
  },
  server: { fs: { allow: ['..'] } },
  build: {
    outDir: 'dist',
    emptyOutDir: true,
  },
})
