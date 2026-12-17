import { defineConfig, type Plugin } from 'vite'
import react from '@vitejs/plugin-react'

export default defineConfig({
  plugins: [react(), preloadFonts(), keepPlaceholder()],
  // Relative asset paths, so the app works under any path prefix
  // (Home Assistant ingress serves add-ons under one).
  base: './',
  build: {
    outDir: 'dist',
    emptyOutDir: true,
    // The app, and the sign-in page for people who sign in with Jellyfin.
    rollupOptions: { input: { app: 'index.html', signin: 'signin/index.html' } },
  },
  // `pnpm dev` talks to a running `unified serve`.
  server: { proxy: { '/api': 'http://127.0.0.1:8080' } },
})

/**
 * Preloads the two fonts the first screen is set in (Latin Saira and Source
 * Serif), so they download alongside the script rather than after it renders,
 * and are there when the text first appears.
 */
function preloadFonts(): Plugin {
  const wanted = [/saira-latin-wdth-normal-[\w-]+\.woff2$/, /source-serif-4-latin-wght-normal-[\w-]+\.woff2$/]
  return {
    name: 'preload-fonts',
    apply: 'build',
    transformIndexHtml(_html, ctx) {
      const files = Object.keys(ctx.bundle ?? {}).filter((f) => wanted.some((re) => re.test(f)))
      // Relative to the page: signin/index.html is a folder down.
      const up = '../'.repeat(ctx.path.split('/').length - 2) || './'
      return files.map((f) => ({
        tag: 'link',
        attrs: { rel: 'preload', href: up + f, as: 'font', type: 'font/woff2', crossorigin: '' },
        injectTo: 'head' as const,
      }))
    },
  }
}

/**
 * Puts back dist/.keep, which the build empties out with the rest of dist.
 * It is the one file of dist in git, so that the Go code, which embeds dist,
 * builds from a fresh clone before the UI is built.
 */
function keepPlaceholder(): Plugin {
  return {
    name: 'keep-placeholder',
    apply: 'build',
    generateBundle() {
      this.emitFile({ type: 'asset', fileName: '.keep', source: '' })
    },
  }
}
