import type { Source } from '@/api/client'

export type TokenKind = Extract<Source['kind'], 'github' | 'jira' | 'bitbucket' | 'slack' | 'discord'>

type FieldSpec = { name: string; label: string; type: 'text' | 'email' | 'password'; inputMode?: 'url'; placeholder?: string; hint?: string }
type Step = { text: string; link?: string }

// manifest: the service needs an app made from a manifest first; the server serves it (GET /api/sources/:id/manifest).
export type TokenSpec = { fields: FieldSpec[]; steps: Step[]; manifest?: boolean }

// These texts mirror what each connector on the server checks; the server is the one that verifies them.
export const TOKEN_SOURCES: Record<TokenKind, TokenSpec> = {
  github: {
    fields: [{ name: 'token', label: 'Token', type: 'password', placeholder: 'ghp_…' }],
    steps: [
      { text: 'Create a classic token (GitHub notifications do not accept fine-grained tokens):', link: 'https://github.com/settings/tokens/new' },
      { text: 'Name it "Fidus", pick an expiration and tick notifications. Tick repo too to read comments in private repositories.' },
      { text: 'Generate it, copy it and paste it here. Fidus only reads: it never comments, closes or marks anything as read.' },
    ],
  },
  jira: {
    fields: [
      { name: 'site', label: 'Site', type: 'text', inputMode: 'url', placeholder: 'your-team.atlassian.net' },
      { name: 'email', label: 'Email', type: 'email', hint: 'The email you sign in to Atlassian with.' },
      { name: 'token', label: 'API token', type: 'password' },
    ],
    steps: [
      { text: 'Create an API token named "Fidus" and copy it:', link: 'https://id.atlassian.com/manage-profile/security/api-tokens' },
      { text: 'Fill in your Jira address, your Atlassian email and the token. Fidus reads the issues you are assigned, report or watch, and their comments.' },
    ],
  },
  bitbucket: {
    fields: [
      { name: 'email', label: 'Email', type: 'email', hint: 'Your Atlassian account email.' },
      { name: 'token', label: 'API token', type: 'password' },
      { name: 'workspace', label: 'Workspace', type: 'text', placeholder: 'my-team', hint: 'The part after bitbucket.org/ in your workspace URL.' },
    ],
    steps: [
      { text: 'Choose "Create API token with scopes" and pick Bitbucket:', link: 'https://id.atlassian.com/manage-profile/security/api-tokens' },
      { text: 'Select only read:user:bitbucket, read:repository:bitbucket and read:pullrequest:bitbucket, then copy the token.' },
      { text: 'Fill in your email, the token and your workspace. Fidus reads the pull requests you wrote or review.' },
    ],
  },
  slack: {
    fields: [{ name: 'token', label: 'User OAuth Token', type: 'password', placeholder: 'xoxp-…' }],
    steps: [
      { text: 'Create an app "From a manifest" and pick your workspace:', link: 'https://api.slack.com/apps?new_app=1' },
      { text: 'Replace the sample manifest with the one below, then Next and Create.' },
      { text: 'Open Install App, Install to Workspace and Allow, then copy the User OAuth Token from OAuth & Permissions.' },
    ],
    manifest: true,
  },
  discord: {
    fields: [{ name: 'token', label: 'Bot token', type: 'password' }],
    steps: [
      { text: 'Create an application, open Bot and turn on Message Content Intent:', link: 'https://discord.com/developers/applications' },
      { text: 'Reset the bot token and copy it. Discord only lets bots read, so Fidus reads the channels this bot can see, not your DMs.' },
      {
        text: 'Add the bot to each server with only View Channels and Read Message History: https://discord.com/oauth2/authorize?client_id=<APPLICATION_ID>&permissions=66560&scope=bot',
      },
    ],
  },
}

export const isTokenKind = (kind: Source['kind']): kind is TokenKind => kind in TOKEN_SOURCES
