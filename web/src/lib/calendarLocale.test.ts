import { calendarLocale } from './calendarLocale'

it('names Portuguese months and weekdays the Brazilian way, like the pt catalogue', () => {
  expect(calendarLocale('pt').code).toBe('pt-BR')
})
