import { afterEach, describe, expect, it, vi } from 'vitest'
import { createServer } from 'vite'

describe('vite env exposure', () => {
  afterEach(() => {
    vi.unstubAllEnvs()
    vi.resetModules()
  })

  it('inlines only ECONUMO_VERSION and ECONUMO_COMMIT', async () => {
    vi.stubEnv('ECONUMO_NOTIFY_WEBPUSH_KEY', 'sentinel-key')
    vi.stubEnv('ECONUMO_NOTIFY_TELEGRAM_TOKEN', '1:sentinel-token')
    vi.stubEnv('ECONUMO_VERSION', '9.9.9')
    vi.stubEnv('ECONUMO_COMMIT', 'abc123')
    vi.resetModules()
    const { default: config } = await import('./vite.config')
    const server = await createServer({
      ...config,
      configFile: false,
      plugins: [],
      root: import.meta.dirname,
      logLevel: 'silent',
      server: { middlewareMode: true, hmr: false, watch: null },
      appType: 'custom',
    })
    try {
      const result = await server.transformRequest('/src/test/fixtures/viteEnv.ts')
      const code = result?.code ?? ''
      expect(code).toContain('9.9.9')
      expect(code).toContain('abc123')
      expect(code).not.toContain('sentinel-key')
      expect(code).not.toContain('sentinel-token')
    } finally {
      await server.close()
    }
  })
})
