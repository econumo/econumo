import type { ConnectedAppDto } from '@/api/dto/authserver'
import { groupConnectedApps } from './groupConnectedApps'

function grant(id: string, clientId: string, isEmbeddable: boolean, extra: Partial<ConnectedAppDto> = {}): ConnectedAppDto {
  return {
    id,
    clientName: `Client ${clientId}`,
    redirectHost: 'example.test',
    isLoopback: false,
    isGlobal: false,
    createdAt: '2026-10-01 10:00:00',
    lastUsedAt: '2026-10-03 09:00:00',
    clientId,
    isEmbeddable,
    deletesData: false,
    resourceName: '',
    ...extra,
  }
}

test('ordinary grants stay single rows in order', () => {
  const a = grant('g1', 'c1', false)
  const b = grant('g2', 'c1', false)
  const c = grant('g3', 'c2', false)
  expect(groupConnectedApps([a, b, c])).toEqual([
    { kind: 'grant', grant: a },
    { kind: 'grant', grant: b },
    { kind: 'grant', grant: c },
  ])
})

test('grants of one embeddable client form one group at the position of its first grant', () => {
  const plain1 = grant('g1', 'c1', false)
  const app1 = grant('g2', 'app', true, { clientName: 'Planner', isGlobal: true })
  const plain2 = grant('g3', 'c2', false)
  const app2 = grant('g4', 'app', true, { clientName: 'Planner', isGlobal: true })
  expect(groupConnectedApps([plain1, app1, plain2, app2])).toEqual([
    { kind: 'grant', grant: plain1 },
    { kind: 'app', clientId: 'app', clientName: 'Planner', isGlobal: true, grants: [app1, app2], createdAt: app1.createdAt, lastUsedAt: app1.lastUsedAt },
    { kind: 'grant', grant: plain2 },
  ])
})

test('two embeddable clients make two groups', () => {
  const a1 = grant('g1', 'a', true)
  const b1 = grant('g2', 'b', true)
  const a2 = grant('g3', 'a', true)
  expect(groupConnectedApps([a1, b1, a2])).toEqual([
    { kind: 'app', clientId: 'a', clientName: 'Client a', isGlobal: false, grants: [a1, a2], createdAt: a1.createdAt, lastUsedAt: a1.lastUsedAt },
    { kind: 'app', clientId: 'b', clientName: 'Client b', isGlobal: false, grants: [b1], createdAt: b1.createdAt, lastUsedAt: b1.lastUsedAt },
  ])
})

test('a group is connected since its earliest connection and last used at its latest', () => {
  const late = grant('g1', 'app', true, { createdAt: '2026-10-05 10:00:00', lastUsedAt: '2026-10-05 11:00:00' })
  const recent = grant('g2', 'app', true, { createdAt: '2026-10-03 10:00:00', lastUsedAt: '2026-10-09 08:00:00' })
  const first = grant('g3', 'app', true, { createdAt: '2026-10-01 10:00:00', lastUsedAt: '2026-10-02 10:00:00' })
  const [entry] = groupConnectedApps([late, recent, first])
  expect(entry).toMatchObject({ kind: 'app', createdAt: '2026-10-01 10:00:00', lastUsedAt: '2026-10-09 08:00:00' })
})
