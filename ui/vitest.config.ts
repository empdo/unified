import react from '@vitejs/plugin-react'
import { defineConfig } from 'vitest/config'

// Unit tests of the pure logic in src/. The browser tests are Playwright's (e2e/).
export default defineConfig({
  plugins: [react()],
  test: { environment: 'jsdom', setupFiles: ['src/test-setup.ts'], include: ['src/**/*.test.{ts,tsx}'] },
})
