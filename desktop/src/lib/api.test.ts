import { afterEach, describe, expect, it, vi } from 'vitest'
import { buildApiUrl, resolveApiBase, STORAGE_ADDR } from './api'

describe('api URL building', () => {
  afterEach(() => {
    vi.unstubAllEnvs()
    localStorage.removeItem(STORAGE_ADDR)
  })

  it('uses VITE_HARNIX_ADDR when set', () => {
    vi.stubEnv('VITE_HARNIX_ADDR', 'http://localhost:9999/')
    expect(resolveApiBase()).toBe('http://localhost:9999')
    expect(buildApiUrl('/v1/health')).toBe('http://localhost:9999/v1/health')
  })

  it('falls back to localStorage then default port', () => {
    localStorage.setItem(STORAGE_ADDR, 'http://127.0.0.1:18080')
    expect(resolveApiBase()).toBe('http://127.0.0.1:18080')
    expect(buildApiUrl('v1/runs', 'http://127.0.0.1:18080')).toBe('http://127.0.0.1:18080/v1/runs')
  })

  it('uses default when env and storage empty', () => {
    expect(resolveApiBase()).toBe('http://127.0.0.1:17432')
  })
})