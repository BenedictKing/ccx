import { afterEach, describe, expect, it, vi } from 'vitest'
import { versionService } from './version'

describe('版本更新提示', () => {
  afterEach(() => {
    vi.unstubAllGlobals()
    versionService.setCurrentVersion('')
  })

  it.each([
    ['v2.11.0-rc1', true],
    ['v2.11.0-rc2+build.3', true],
    ['2.10.9', true],
    ['v2.11.0', false],
    ['v2.11.0+build-rc1', false],
    ['v2.11.1-rc1', false],
    ['v2.12.0-beta.1', false]
  ] as const)('%s 只与最新正式版比较', async (current, hasUpdate) => {
    vi.stubGlobal('localStorage', { getItem: () => null, setItem: vi.fn() })
    vi.stubGlobal(
      'fetch',
      vi.fn().mockResolvedValue({
        status: 200,
        json: async () => [
          { tag_name: 'v3.0.0', prerelease: true },
          { tag_name: 'v2.12.0-rc1' },
          { tag_name: 'v2.11.0', html_url: 'https://example.com/release' }
        ]
      })
    )
    versionService.setCurrentVersion(current)
    expect(await versionService.checkForUpdates()).toMatchObject({
      latestVersion: 'v2.11.0',
      hasUpdate,
      status: hasUpdate ? 'update-available' : 'latest'
    })
  })
})
