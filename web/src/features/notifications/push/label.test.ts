import { deviceLabel } from './label'

const CHROME_WIN = 'Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0 Safari/537.36'
const SAFARI_MAC = 'Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.0 Safari/605.1.15'
const CHROME_ANDROID = 'Mozilla/5.0 (Linux; Android 14; Pixel 8) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0 Mobile Safari/537.36'

test.each([
  ['Mozilla/5.0 (iPhone; CPU iPhone OS 17_0 like Mac OS X) AppleWebKit/605.1.15 Version/17.0 Mobile/15E148 Safari/604.1', 'iPhone'],
  ['Mozilla/5.0 (iPad; CPU OS 17_0 like Mac OS X) AppleWebKit/605.1.15 Version/17.0 Mobile/15E148 Safari/604.1', 'iPad'],
  [SAFARI_MAC, 'Mac · Safari'],
  [CHROME_WIN, 'Windows · Chrome'],
  [CHROME_ANDROID, 'Android · Chrome'],
  ['', 'Browser'],
])('%s', (ua, expected) => {
  expect(deviceLabel(ua)).toBe(expected)
})

test('platform fills in a missing OS and the label is capped', () => {
  expect(deviceLabel('Chrome/1', 'Win32')).toBe('Windows · Chrome')
  expect(deviceLabel('x'.repeat(200) + ' Android Chrome/1').length).toBeLessThanOrEqual(64)
})
