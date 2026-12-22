import { authorizationRequestFromSearch } from './authserver'

test('the OAuth query becomes the API request', () => {
  const search = new URLSearchParams({
    client_id: 'abc', redirect_uri: 'https://claude.ai/cb', response_type: 'code', code_challenge: 'x', code_challenge_method: 'S256',
    resource: 'https://checklists.example.test/mcp', scope: 'app_mcp', state: 's',
  })
  expect(authorizationRequestFromSearch(search)).toEqual({
    clientId: 'abc', redirectUri: 'https://claude.ai/cb', responseType: 'code', codeChallenge: 'x', codeChallengeMethod: 'S256',
    resource: 'https://checklists.example.test/mcp', scope: 'app_mcp', state: 's',
  })
  expect(authorizationRequestFromSearch(new URLSearchParams()).resource).toBe('')
})

// The server refuses the joined text; picking one would hide the other.
test('two resources are sent together, not the first alone', () => {
  const search = new URLSearchParams([['resource', 'https://a.example.test/mcp'], ['resource', 'https://b.example.test/mcp']])
  expect(authorizationRequestFromSearch(search).resource).toBe('https://a.example.test/mcp https://b.example.test/mcp')
})
