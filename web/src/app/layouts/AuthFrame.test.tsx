import { act, render, screen } from '@testing-library/react'
import i18n from '@/app/i18n'
import { AuthFrame } from './AuthFrame'

afterEach(async () => {
  await act(() => i18n.changeLanguage('en'))
})

it('the footer link to the website follows the language without a reload', async () => {
  window.econumoConfig = {}
  render(<AuthFrame>form</AuthFrame>)
  const tags = '?utm_source=econumo-selfhosted&utm_medium=app&utm_campaign=auth-footer'
  const link = () => screen.getByRole('link', { name: '© econumo.com' })
  expect(link()).toHaveAttribute('href', `https://econumo.com/${tags}`)
  await act(() => i18n.changeLanguage('fr'))
  expect(link()).toHaveAttribute('href', `https://econumo.com/fr/${tags}`)
})
