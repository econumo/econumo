import type { FlowReportDto, NetWorthReportDto, ReportRowDto } from '@/api/dto/report'
import {
  cashFlow,
  flowGraph,
  changeRows,
  compareYears,
  netWorthGroupOf,
  netWorthInsight,
  netWorthSeries,
  rollUp,
  spendingInsight,
  bucketChanges,
  topGroups,
} from './reportMath'
import {
  FLOW_BALANCE, FLOW_HUB, FLOW_OTHER_EXPENSE, FLOW_OTHER_INCOME,
  FLOW_OTHER_REFUNDS, FLOW_REMAINING, FLOW_SAVED, FLOW_STAYED, FLOW_TO_SAVINGS, FLOW_TRANSFER_IN, FLOW_TRANSFER_OUT,
} from './reportMath'

const row = (id: string, amounts: string[], over: Partial<ReportRowDto> = {}): ReportRowDto => ({
  id,
  kind: 'category',
  name: id.toUpperCase(),
  icon: '',
  isArchived: 0,
  ownerUserId: null,
  amounts,
  planned: [],
  children: [],
  ...over,
})

const months = (from: string, n: number) =>
  Array.from({ length: n }, (_, i) => {
    const d = new Date(Number(from.slice(0, 4)), Number(from.slice(5, 7)) - 1 + i, 1)
    return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-01`
  })

describe('rollUp', () => {
  it('month step is the identity, projecting only the current month', () => {
    const b = rollUp(['2026-09-01', '2026-10-01'], ['10', '20'], 'month', new Date(2026, 9, 16))
    expect(b.map((x) => x.total)).toEqual(['10', '20'])
    expect(b[0].partial).toBe(false)
    expect(b[0].projected).toBe('10')
    expect(b[1].partial).toBe(true)
    expect(b[1].projected).toBe('38.75')
  })

  it('groups quarters and flags a window-cut quarter', () => {
    const ms = months('2026-02-01', 5)
    const b = rollUp(ms, ['1', '2', '3', '4', '5'], 'quarter', new Date(2027, 0, 5))
    expect(b.map((x) => [x.start, x.months, x.total, x.partial])).toEqual([
      ['2026-01-01', 2, '3', true],
      ['2026-04-01', 3, '12', false],
    ])
    expect(b[0].projected).toBe('3')
  })

  it('a current bucket cut by the window start is not projected', () => {
    const b = rollUp(['2026-09-01'], ['30'], 'quarter', new Date(2026, 8, 10))
    expect(b[0]).toMatchObject({ partial: true, total: '30', projected: '30' })
  })

  it('a current quarter with its first month in the window is projected', () => {
    const b = rollUp(['2026-07-01', '2026-08-01', '2026-09-01'], ['10', '10', '5'], 'quarter', new Date(2026, 8, 15))
    expect(b[0].partial).toBe(true)
    expect(Number(b[0].projected)).toBeCloseTo((25 * 3 * 30) / (2 * 30 + 15), 6)
  })

  it('projects a partial current year: Jan-Oct 15 scales by 12 / 9.48...', () => {
    const ms = months('2026-01-01', 10)
    const b = rollUp(ms, ms.map(() => '100'), 'year', new Date(2026, 9, 15))
    expect(b).toHaveLength(1)
    expect(b[0].total).toBe('1000')
    expect(b[0].partial).toBe(true)
    const elapsed = 9 + 15 / 31
    expect(Number(b[0].projected)).toBeCloseTo((1000 * 12) / elapsed, 4)
  })

  it('a full past year is not partial', () => {
    const ms = months('2025-01-01', 12)
    const b = rollUp(ms, ms.map(() => '1'), 'year', new Date(2026, 9, 15))
    expect(b[0]).toMatchObject({ months: 12, total: '12', partial: false, projected: '12' })
  })

  it('empty input gives no buckets', () => {
    expect(rollUp([], [], 'year')).toEqual([])
  })
})

describe('topGroups', () => {
  it('takes the n largest by window total, the rest are other', () => {
    const rows = [row('a', ['1']), row('b', ['5']), row('c', ['3']), row('d', ['2'])]
    expect(topGroups(rows, 2)).toEqual({ ids: ['b', 'c'], otherIds: ['d', 'a'] })
  })
})

describe('compareYears', () => {
  it('cuts the earlier year to the current month and runs through it', () => {
    const ms = months('2025-01-01', 24)
    const amounts = ms.map((_, i) => String(i + 1))
    const r = compareYears(ms, amounts, 2025, 2026, new Date(2026, 9, 3))
    expect(r.throughMonth).toBe(10)
    expect(r.slots).toHaveLength(10)
    expect(r.slots[0]).toEqual({ month: 1, earlier: '1', later: '13' })
    expect(r.earlierTotal).toBe('55')
    expect(r.laterTotal).toBe(String(13 + 14 + 15 + 16 + 17 + 18 + 19 + 20 + 21 + 22))
  })

  it('runs all 12 months when later is a past year; null where there is no data', () => {
    const ms = months('2025-06-01', 7)
    const r = compareYears(ms, ms.map(() => '1'), 2024, 2025, new Date(2026, 9, 3))
    expect(r.throughMonth).toBe(12)
    expect(r.slots[0]).toEqual({ month: 1, earlier: null, later: null })
    expect(r.slots[5]).toEqual({ month: 6, earlier: null, later: '1' })
    expect(r.laterTotal).toBe('7')
    expect(r.earlierTotal).toBe('0')
  })
})

describe('changeRows', () => {
  const ms = months('2026-01-01', 4)
  it('sorts by |diff| and gives null pct when a is 0', () => {
    const rows = [
      row('up', ['10', '10', '30', '30']),
      row('new', ['0', '0', '5', '5']),
      row('down', ['50', '50', '10', '10']),
    ]
    const r = changeRows(rows, ms, ['2026-01-01', '2026-02-01'], ['2026-03-01', '2026-04-01'])
    expect(r.map((x) => x.id)).toEqual(['down', 'up', 'new'])
    expect(r[0]).toMatchObject({ a: '100', b: '20', diff: '-80', pct: -80, monthlyAvg: '10' })
    expect(r[1]).toMatchObject({ a: '20', b: '60', diff: '40', pct: 200, monthlyAvg: '30' })
    expect(r[2].pct).toBeNull()
  })
})

describe('cashFlow', () => {
  it('computes saved as income minus spent', () => {
    const report: FlowReportDto = {
      currencyId: 'c',
      months: ['2026-01-01', '2026-02-01'],
      expense: [row('a', ['10', '20']), row('b', ['5', '5'])],
      income: [row('i', ['100', '50'], { kind: 'income_category' })],
      transfersIn: ['1', '2'],
      transfersOut: ['3', '4'],
      savings: [],
    }
    expect(cashFlow(report)).toEqual([
      { month: '2026-01-01', income: '100', spent: '15', saved: '85', transfersIn: '1', transfersOut: '3' },
      { month: '2026-02-01', income: '50', spent: '25', saved: '25', transfersIn: '2', transfersOut: '4' },
    ])
  })
  it('empty report gives no rows', () => {
    expect(cashFlow({ currencyId: 'c', months: [], expense: [], income: [], transfersIn: [], transfersOut: [], savings: [] })).toEqual([])
  })
})

describe('flowGraph', () => {
  const flow = (over: Partial<FlowReportDto>): FlowReportDto => ({
    currencyId: 'c', months: ['2026-01-01'], expense: [], income: [], transfersIn: ['0'], transfersOut: ['0'], savings: [], ...over,
  })
  const value = (g: ReturnType<typeof flowGraph>, id: string) => g.nodes.find((n) => n.id === id)?.value
  const balanced = (g: ReturnType<typeof flowGraph>) => {
    const into = g.links.filter((l) => g.nodes[l.target].id === FLOW_HUB).reduce((a, l) => a + Number(l.value), 0)
    const out = g.links.filter((l) => g.nodes[l.source].id === FLOW_HUB).reduce((a, l) => a + Number(l.value), 0)
    return [into, out]
  }

  it('income rows feed the hub; expense rows and Saved leave it', () => {
    const g = flowGraph(flow({
      income: [row('salary', ['1000'], { kind: 'income_category' })],
      expense: [row('food', ['300']), row('rent', ['500'])],
    }), false)
    expect(g.nodes.map((n) => n.id)).toEqual(['salary', FLOW_HUB, 'rent', 'food', FLOW_SAVED])
    expect(value(g, FLOW_SAVED)).toBe('200')
    expect(value(g, FLOW_BALANCE)).toBeUndefined()
    expect(balanced(g)).toEqual([1000, 1000])
  })

  it('top 5 income and top 6 expense rows, the rest folded into Other', () => {
    const income = Array.from({ length: 7 }, (_, i) => row(`i${i}`, [String(100 - i)], { kind: 'income_category' }))
    const expense = Array.from({ length: 9 }, (_, i) => row(`e${i}`, [String(50 - i)]))
    const g = flowGraph(flow({ income, expense }), false)
    expect(g.nodes.filter((n) => n.kind === 'income').map((n) => n.id)).toEqual(['i0', 'i1', 'i2', 'i3', 'i4', FLOW_OTHER_INCOME])
    expect(value(g, FLOW_OTHER_INCOME)).toBe(String(95 + 94))
    expect(g.nodes.filter((n) => n.kind === 'expense').map((n) => n.id)).toHaveLength(7)
    expect(value(g, FLOW_OTHER_EXPENSE)).toBe(String(44 + 43 + 42))
    const [into, out] = balanced(g)
    expect(into).toBe(out)
  })

  it('spending over income draws the gap from the balance', () => {
    const g = flowGraph(flow({
      income: [row('salary', ['1000'], { kind: 'income_category' })],
      expense: [row('rent', ['1300'])],
    }), false)
    expect(value(g, FLOW_BALANCE)).toBe('300')
    expect(value(g, FLOW_SAVED)).toBeUndefined()
    // income + from balance = spent + saved
    expect(balanced(g)).toEqual([1300, 1300])
  })

  it('budget scope splits Saved into savings accounts and everyday accounts', () => {
    const g = flowGraph(flow({
      income: [row('salary', ['1000'], { kind: 'income_category' })],
      expense: [row('rent', ['600'])],
      savings: [row('acc-s', ['150'], { kind: 'savings' }), row('acc-t', ['-50'], { kind: 'savings' })],
    }), true)
    expect(value(g, FLOW_TO_SAVINGS)).toBe('100')
    expect(value(g, FLOW_STAYED)).toBe('300')
    expect(value(g, FLOW_SAVED)).toBeUndefined()
    expect(balanced(g)).toEqual([1000, 1000])
  })

  it('budget scope: moving more to savings than was saved comes from the balance', () => {
    const g = flowGraph(flow({
      income: [row('salary', ['1000'], { kind: 'income_category' })],
      expense: [row('rent', ['900'])],
      savings: [row('acc-s', ['400'], { kind: 'savings' })],
    }), true)
    expect(value(g, FLOW_TO_SAVINGS)).toBe('400')
    expect(value(g, FLOW_STAYED)).toBeUndefined()
    expect(value(g, FLOW_BALANCE)).toBe('300')
    expect(balanced(g)).toEqual([1300, 1300])
  })

  it('savings taken out (negative) count as nothing moved: one Saved node', () => {
    const g = flowGraph(flow({
      income: [row('salary', ['1000'], { kind: 'income_category' })],
      expense: [row('rent', ['600'])],
      savings: [row('acc-s', ['-200'], { kind: 'savings' })],
    }), true)
    expect(value(g, FLOW_TO_SAVINGS)).toBeUndefined()
    expect(value(g, FLOW_STAYED)).toBeUndefined()
    expect(value(g, FLOW_SAVED)).toBe('400')
  })

  it('a savings member with a plan but no activity: one Saved node', () => {
    const g = flowGraph(flow({
      income: [row('salary', ['1000'], { kind: 'income_category' })],
      expense: [row('rent', ['600'])],
      savings: [row('acc-s', ['0'], { kind: 'savings' })],
    }), true)
    expect(value(g, FLOW_SAVED)).toBe('400')
    expect(value(g, FLOW_STAYED)).toBeUndefined()
  })

  it('an empty window gives no graph', () => {
    expect(flowGraph(flow({}), false).nodes).toEqual([])
  })

  it('the hub is income-only without transfers in or a balance draw', () => {
    const g = flowGraph(flow({ income: [row('salary', ['1000'], { kind: 'income_category' })], expense: [row('rent', ['300'])] }), false)
    expect(g.hubIncomeOnly).toBe(true)
  })

  it('my accounts: transfers in feed the hub, transfers out leave it, and it balances', () => {
    const g = flowGraph(flow({
      income: [row('salary', ['1000'], { kind: 'income_category' })],
      expense: [row('rent', ['600'])],
      transfersIn: ['200'],
      transfersOut: ['100'],
    }), false)
    // what is left is not income minus spending (400) once transfers cross: never called Saved
    expect(g.nodes.map((n) => n.id)).toEqual(['salary', FLOW_TRANSFER_IN, FLOW_HUB, 'rent', FLOW_TRANSFER_OUT, FLOW_REMAINING])
    expect(value(g, FLOW_HUB)).toBe('1200')
    expect(value(g, FLOW_REMAINING)).toBe('500')
    expect(value(g, FLOW_SAVED)).toBeUndefined()
    expect(g.hubIncomeOnly).toBe(false)
    expect(balanced(g)).toEqual([1200, 1200])
  })

  it('transfers out beyond what is left come from the balance', () => {
    const g = flowGraph(flow({
      income: [row('salary', ['1000'], { kind: 'income_category' })],
      expense: [row('rent', ['900'])],
      transfersOut: ['400'],
    }), false)
    expect(value(g, FLOW_TRANSFER_OUT)).toBe('400')
    expect(value(g, FLOW_BALANCE)).toBe('300')
    expect(value(g, FLOW_SAVED)).toBeUndefined()
    expect(g.hubIncomeOnly).toBe(false)
    expect(balanced(g)).toEqual([1300, 1300])
  })

  it('budget: transfers and savings together still balance', () => {
    const g = flowGraph(flow({
      income: [row('salary', ['1000'], { kind: 'income_category' })],
      expense: [row('rent', ['500'])],
      transfersIn: ['100'],
      transfersOut: ['50'],
      savings: [row('acc-s', ['200'], { kind: 'savings' })],
    }), true)
    expect(value(g, FLOW_TRANSFER_IN)).toBe('100')
    expect(value(g, FLOW_TRANSFER_OUT)).toBe('50')
    expect(value(g, FLOW_TO_SAVINGS)).toBe('200')
    expect(value(g, FLOW_STAYED)).toBe('350')
    expect(balanced(g)).toEqual([1100, 1100])
  })

  it('budget without savings members: one Saved node', () => {
    const g = flowGraph(flow({
      income: [row('salary', ['1000'], { kind: 'income_category' })],
      expense: [row('rent', ['600'])],
    }), true)
    expect(value(g, FLOW_SAVED)).toBe('400')
    expect(value(g, FLOW_STAYED)).toBeUndefined()
    expect(value(g, FLOW_TO_SAVINGS)).toBeUndefined()
  })

  it('an expense row netting below zero (refunds) feeds the hub, so Saved equals income minus spending', () => {
    const g = flowGraph(flow({
      income: [row('salary', ['1000'], { kind: 'income_category' })],
      expense: [row('rent', ['600']), row('shop', ['100', '-120'])],
    }), false)
    const refund = g.nodes.find((n) => n.id === 'shop')!
    expect(refund).toMatchObject({ kind: 'expense', value: '20', reversed: true })
    expect(g.nodes.indexOf(refund)).toBeLessThan(g.nodes.findIndex((n) => n.id === FLOW_HUB))
    // 1000 - (600 - 20)
    expect(value(g, FLOW_SAVED)).toBe('420')
    expect(g.hubIncomeOnly).toBe(false)
    expect(balanced(g)).toEqual([1020, 1020])
  })

  it('a negative row survives among many rows instead of lowering Other', () => {
    const expense = [...Array.from({ length: 9 }, (_, i) => row(`e${i}`, ['10'])), row('neg', ['-30'])]
    const g = flowGraph(flow({ income: [row('salary', ['1000'], { kind: 'income_category' })], expense }), false)
    expect(value(g, FLOW_OTHER_EXPENSE)).toBe('30')
    expect(g.nodes.find((n) => n.id === 'neg')).toMatchObject({ value: '30', reversed: true })
    expect(value(g, FLOW_SAVED)).toBe(String(1000 - 90 + 30))
  })

  it('beyond three refund-only rows, the rest fold into Other refunds', () => {
    const expense = [row('rent', ['500']), ...Array.from({ length: 5 }, (_, i) => row(`r${i}`, [String(-10 - i)]))]
    const g = flowGraph(flow({ income: [row('salary', ['1000'], { kind: 'income_category' })], expense }), false)
    expect(g.nodes.filter((n) => n.reversed).map((n) => n.id)).toEqual(['r4', 'r3', 'r2', FLOW_OTHER_REFUNDS])
    expect(value(g, FLOW_OTHER_REFUNDS)).toBe('21')
    const [into, out] = balanced(g)
    expect(into).toBe(out)
  })

  it('an income row netting below zero leaves the hub', () => {
    const g = flowGraph(flow({
      income: [row('salary', ['1000'], { kind: 'income_category' }), row('uncategorized', ['-200'], { kind: 'income_category' })],
      expense: [row('rent', ['500'])],
    }), false)
    const out = g.nodes.find((n) => n.id === 'uncategorized')!
    expect(g.nodes.indexOf(out)).toBeGreaterThan(g.nodes.findIndex((n) => n.id === FLOW_HUB))
    expect(out).toMatchObject({ value: '200', reversed: true })
    expect(value(g, FLOW_SAVED)).toBe('300')
    expect(g.hubIncomeOnly).toBe(false)
    expect(balanced(g)).toEqual([1000, 1000])
  })
})

describe('netWorthSeries', () => {
  const acc = (id: string, currencyId: string, balances: string[]) => ({ id, name: id, icon: '', currencyId, ownerUserId: 'u', balances })
  it('sums balances by group and in total', () => {
    const report: NetWorthReportDto = {
      currencyId: 'c',
      months: ['2026-01-01', '2026-02-01'],
      accounts: [acc('a', 'usd', ['10', '20']), acc('b', 'eur', ['1', '2']), acc('c', 'usd', ['5', '5'])],
    }
    const r = netWorthSeries(report, (a) => ({ id: a.currencyId, name: a.currencyId.toUpperCase() }))
    expect(r.groups).toEqual([
      { id: 'usd', name: 'USD', balances: ['15', '25'] },
      { id: 'eur', name: 'EUR', balances: ['1', '2'] },
    ])
    expect(r.total).toEqual(['16', '27'])
  })
  it('empty report gives empty arrays', () => {
    expect(netWorthSeries({ currencyId: 'c', months: [], accounts: [] }, () => ({ id: 'x', name: 'x' }))).toEqual({ groups: [], total: [] })
  })
})

describe('netWorthGroupOf', () => {
  const acc = (id: string, ownerUserId: string) => ({ id, name: id, icon: '', currencyId: 'c', ownerUserId, balances: [] })
  const groupOf = netWorthGroupOf({
    me: 'me',
    folderOf: { cash: 'f1', card: 'f2', loose: null },
    folders: [{ id: 'f1', name: 'Cash' }, { id: 'f2', name: 'Credit cards' }],
    owners: { bob: 'Bob' },
    names: { noFolder: 'No folder', otherOwner: 'Participant' },
  })
  it('puts my accounts in my folders', () => {
    expect(groupOf(acc('cash', 'me'))).toEqual({ id: 'folder:f1', name: 'Cash' })
    expect(groupOf(acc('card', 'me'))).toEqual({ id: 'folder:f2', name: 'Credit cards' })
  })
  it('my accounts without a folder get their own group', () => {
    expect(groupOf(acc('loose', 'me'))).toEqual({ id: 'nofolder', name: 'No folder' })
  })
  it("a partner's accounts go under the partner's name, whatever folder they sit in", () => {
    expect(groupOf(acc('cash', 'bob'))).toEqual({ id: 'owner:bob', name: 'Bob' })
    expect(groupOf(acc('x', 'eve'))).toEqual({ id: 'owner:eve', name: 'Participant' })
  })
})

describe('insights', () => {
  it('spending names the top group and its share', () => {
    const r = spendingInsight([row('a', ['30']), row('b', ['70'])])
    expect(r).toEqual({ key: 'reports.insight.spending_top', params: { id: 'b', name: 'B', amount: '70', share: '70' } })
  })
  it('spending with nothing spent is the empty insight', () => {
    expect(spendingInsight([]).key).toBe('reports.insight.empty')
  })
  it('net worth reports the change over the window', () => {
    expect(netWorthInsight(['100', '150'])).toEqual({ key: 'reports.insight.networth_up', params: { amount: '50' } })
    expect(netWorthInsight(['100', '70'])).toEqual({ key: 'reports.insight.networth_down', params: { amount: '30' } })
    expect(netWorthInsight(['100', '100']).key).toBe('reports.insight.networth_flat')
    expect(netWorthInsight(['100']).key).toBe('reports.insight.empty')
  })
})

describe('bucketChanges', () => {
  it('compares the last year with the one before, a running year through its projection', () => {
    const ms = months('2025-01-01', 22)
    const rows = [row('a', ms.map((m) => (m < '2026' ? '10' : '12'))), row('b', ms.map(() => '1'))]
    const c = bucketChanges(rows, ms, 'year', new Date(2026, 9, 31))!
    expect(c.earlier?.start).toBe('2025-01-01')
    expect(c.later.start).toBe('2026-01-01')
    const a = c.rows.find((r) => r.id === 'a')!
    expect(a).toMatchObject({ a: '120', b: '120', monthlyAvg: '12' })
    // Jan-Oct 31 is the full ten months: 120 projects to 144
    expect(Number(a.diff)).toBeCloseTo(24, 6)
    expect(a.pct).toBeCloseTo(20, 6)
    expect(c.rows[0].id).toBe('a')
  })

  it('a window-cut earlier bucket is not compared', () => {
    const ms = months('2025-11-01', 12)
    const c = bucketChanges([row('a', ms.map(() => '1'))], ms, 'year', new Date(2026, 9, 15))!
    expect(c.earlier).toBeNull()
    expect(c.rows[0]).toMatchObject({ b: '10', pct: null })
  })
})

it('spendingInsight names the top row by id', () => {
  expect(spendingInsight([row('a', ['30']), row('b', ['70'])]).params.id).toBe('b')
})

it('bucketChanges in Month step compares the last two complete months', () => {
  const ms = months('2026-01-01', 10)
  // rent is paid early each month: on Oct 23 the running month already holds it
  const rows = [row('rent', ms.map(() => '1000'))]
  const c = bucketChanges(rows, ms, 'month', new Date(2026, 9, 23))!
  expect(c.later.start).toBe('2026-09-01')
  expect(c.earlier?.start).toBe('2026-08-01')
  expect(c.rows[0]).toMatchObject({ a: '1000', b: '1000', diff: '0', pct: 0 })
})
