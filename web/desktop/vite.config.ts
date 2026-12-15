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
        const dist = path.resolve(import.meta.dirname, 'dist')
        fs.writeFileSync(path.join(dist, '.gitkeep'), '')
        // Tailwind only styles what its @source paths reach; an unstyled chooser must fail the build.
        const css = fs.readdirSync(path.join(dist, 'assets')).filter((f) => f.endsWith('.css'))
        const text = css.map((f) => fs.readFileSync(path.join(dist, 'assets', f), 'utf8')).join('')
        for (const cls of ['.min-h-screen', '.flex-col', '.rounded-xl', '.bg-card']) {
          // Whole class names only: .flex-col-reverse must not stand in for .flex-col.
          if (!new RegExp(cls.replace(/[.*+?^${}()|[\]\\-]/g, '\\$&') + '(?![\\w-])').test(text)) {
            throw new Error(`chooser CSS lacks ${cls}: check @source in src/desktopChooser/chooser.css`)
          }
        }
        // The shell serves the chooser under default-src 'self': inline code and data: URLs would be refused.
        const html = fs.readFileSync(path.join(dist, 'index.html'), 'utf8')
        if (/<style|<script(?![^>]*\ssrc=)/.test(html) || text.includes('url(data:')) {
          throw new Error('chooser build has inline code or a data: URL, which its CSP blocks')
        }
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
    // The chooser's CSP (default-src 'self') refuses data: URLs, so small fonts must stay files.
    assetsInlineLimit: 0,
  },
})
