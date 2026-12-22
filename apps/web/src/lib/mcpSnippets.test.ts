import { describe, expect, it } from 'vitest'
import { claudeCommand, configJson } from './mcpSnippets'

describe('MCP snippets', () => {
  it('builds the Claude Code command', () => {
    expect(claudeCommand('https://fidus.example.ts.net/mcp', 'fidus_mcp_abc')).toBe(
      'claude mcp add --transport http fidus https://fidus.example.ts.net/mcp --header "Authorization: Bearer fidus_mcp_abc"',
    )
  })

  it('builds the mcpServers block', () => {
    expect(JSON.parse(configJson('https://fidus.example.ts.net/mcp', 'fidus_mcp_abc'))).toEqual({
      mcpServers: {
        fidus: { type: 'http', url: 'https://fidus.example.ts.net/mcp', headers: { Authorization: 'Bearer fidus_mcp_abc' } },
      },
    })
  })
})
