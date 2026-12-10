import { http, HttpResponse } from 'msw'
import { server } from '@/test/msw'
import * as reportApi from './report'

beforeEach(() => {
  localStorage.clear()
  window.econumoConfig = {}
})

it('get-flow-report sends only the params that are set', async () => {
  const urls: URL[] = []
  server.use(
    http.get('*/api/v1/report/get-flow-report', ({ request }) => {
      urls.push(new URL(request.url))
      return HttpResponse.json({ success: true, message: '', data: { item: { currencyId: 'c', months: [], expense: [], income: [], transfersIn: [], transfersOut: [], savings: [] } } })
    }),
  )
  const report = await reportApi.getFlowReport({})
  expect(report.currencyId).toBe('c')
  expect(urls[0].search).toBe('')
  await reportApi.getFlowReport({ from: '2026-01-01', to: '2026-06-01', groupBy: 'tag' })
  expect(Object.fromEntries(urls[1].searchParams)).toEqual({ from: '2026-01-01', to: '2026-06-01', groupBy: 'tag' })
})

it('get-net-worth-report sends from/to and omits empty ones', async () => {
  const urls: URL[] = []
  server.use(
    http.get('*/api/v1/report/get-net-worth-report', ({ request }) => {
      urls.push(new URL(request.url))
      return HttpResponse.json({ success: true, message: '', data: { item: { currencyId: 'c', months: ['2026-01-01'], accounts: [] } } })
    }),
  )
  const report = await reportApi.getNetWorthReport({ from: '', to: '2026-06-01' })
  expect(report.months).toEqual(['2026-01-01'])
  expect(Object.fromEntries(urls[0].searchParams)).toEqual({ to: '2026-06-01' })
})
