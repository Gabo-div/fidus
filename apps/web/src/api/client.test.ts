import { afterEach, describe, expect, it, vi } from 'vitest'
import { mockApi } from '@/test/render'
import { api } from './client'

afterEach(() => vi.unstubAllGlobals())

describe('A refused request', () => {
  it.each([
    ['one that asks for a code', { error: 'enter a code', code_required: true }, true],
    ['any other', { error: 'not allowed' }, false],
  ])('says whether it is %s', async (_case, answer, codeRequired) => {
    mockApi({ 'POST /api/integrations/1/keys': () => Response.json(answer, { status: 403 }) })
    await expect(api.issueIntegrationKey(1, { keep_old_hours: 0 })).rejects.toMatchObject({ status: 403, codeRequired })
  })
})
