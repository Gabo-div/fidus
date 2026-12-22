// The two ways to give an outside agent a token, written out with the address and the token filled in.

export function claudeCommand(address: string, secret: string): string {
  return `claude mcp add --transport http fidus ${address} --header "Authorization: Bearer ${secret}"`
}

export function configJson(address: string, secret: string): string {
  return JSON.stringify({ mcpServers: { fidus: { type: 'http', url: address, headers: { Authorization: `Bearer ${secret}` } } } }, null, 2)
}
