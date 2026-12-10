import { describe, expect, it } from 'vitest'
import i18n from '@/app/i18n'
import type { AccountDto } from '@/api/dto/account'
import { moneyFormatter } from '@/lib/money'
import { EN_US_RECIPE } from '@/lib/numberFormat/recipe'
import { fixtureDeRecipe, fixtureOwner, fixtureUsd } from '@/test/fixtures'
import { accountCredit, compactMoney, creditLimitText, hasLeftLine, headerCreditText, kindLabel, leftText, settingsParts, wholeMoney } from './accountCredit'

const t = i18n.getFixedT('en')
// US marks with the label after the number, so the expectations read as the amounts always did
const money = moneyFormatter({ recipe: { ...EN_US_RECIPE, symbol: 'after', space: true }, lang: 'en' })

// amounts keep their symbol on the number's line; compare with plain spaces
const plain = (text: string | null) => text?.replace(/\u00a0/g, ' ') ?? null

function account(over: Partial<AccountDto> = {}): AccountDto {
  return {
    id: 'a1', owner: fixtureOwner, folderId: 'f1', name: 'Card', position: 0,
    currency: fixtureUsd, balance: '0', type: 0, kind: 'credit_card', negativeLimit: '1000',
    icon: 'wallet', sharedAccess: [], ...over,
  }
}

function credit(over: Partial<AccountDto> = {}) {
  const c = accountCredit(account(over))
  if (!c) throw new Error('expected credit facts')
  return c
}

describe('accountCredit', () => {
  it('is null without a credit setup', () => {
    expect(accountCredit(account({ kind: 'none' }))).toBeNull()
    expect(accountCredit(account({ kind: 'savings' }))).toBeNull()
    expect(accountCredit(account({ kind: undefined }))).toBeNull()
    expect(accountCredit(account({ negativeLimit: null }))).toBeNull()
    expect(accountCredit(account({ negativeLimit: undefined }))).toBeNull()
  })

  it('works out what is left', () => {
    expect(credit({ balance: '-300' })).toMatchObject({ available: '700', ratio: 0.3, over: false, inUse: true })
    expect(credit({ balance: '-1000' })).toMatchObject({ available: '0', ratio: 1, over: false })
    expect(credit({ balance: '-1050' })).toMatchObject({ available: '-50', ratio: 1, over: true })
    expect(credit({ balance: '100' })).toMatchObject({ available: '1100', ratio: 0, inUse: false })
  })

  it('ignores SQLite float noise beyond 8 decimals', () => {
    expect(credit({ balance: '-1000.0000000001' })).toMatchObject({ available: '0', ratio: 1, over: false })
    expect(credit({ balance: '-300.0000000001' })).toMatchObject({ available: '700', ratio: 0.3 })
    expect(credit({ balance: '-1000.00000001' })).toMatchObject({ over: false })
    expect(plain(leftText(money, credit({ balance: '-1000.00000001' }), account({ balance: '-1000.00000001' }), t))).toBe('0.00 $ left')
    expect(plain(leftText(money, credit({ balance: '-999.99999999' }), account({ balance: '-999.99999999' }), t))).toBe('0.00 $ left')
    expect(credit({ negativeLimit: '999.999', balance: '-1000' })).toMatchObject({ available: '-0.001', over: true })
  })

  it('keeps the 8 stored decimals of a 2-digit currency', () => {
    expect(credit({ negativeLimit: '2000000', balance: '-765432.12345678' }).available).toBe('1234567.87654322')
  })

  it('keeps every digit of a currency with more than 6', () => {
    const btc = { ...fixtureUsd, code: 'BTC', symbol: '₿', fractionDigits: 8 }
    const o = { currency: btc, negativeLimit: '1', balance: '-0.12345678' }
    expect(credit(o).available).toBe('0.87654322')
    expect(plain(leftText(money, credit(o), account(o), t))).toBe('0.87654322 ₿ left')
  })

  it('handles a zero limit', () => {
    expect(credit({ negativeLimit: '0', balance: '-5' })).toMatchObject({ available: '-5', ratio: 1, over: true })
    expect(credit({ negativeLimit: '0', balance: '0' })).toMatchObject({ ratio: 0, over: false })
  })
})

describe('hasLeftLine', () => {
  it('shows for a card always and for checking only while in use', () => {
    expect(hasLeftLine(credit({ balance: '100' }))).toBe(true)
    expect(hasLeftLine(credit({ kind: 'checking', negativeLimit: '500', balance: '2340.5' }))).toBe(false)
    expect(hasLeftLine(credit({ kind: 'checking', negativeLimit: '500', balance: '-120' }))).toBe(true)
    expect(hasLeftLine(null)).toBe(false)
  })
})

describe('leftText', () => {
  it('words what is left and the excess', () => {
    const a = account({ balance: '-300' })
    expect(plain(leftText(money, credit({ balance: '-300' }), a, t))).toBe('700.00 $ left')
    const b = account({ balance: '-1050' })
    expect(plain(leftText(money, credit({ balance: '-1050' }), b, t))).toBe('50.00 $ over limit')
  })

  it('uses the currency precision, like the balance beside it', () => {
    const o = { negativeLimit: '2000000', balance: '-765432.12345678' }
    expect(plain(leftText(money, credit(o), account(o), t))).toBe('1,234,567.88 $ left')
  })

  it('keeps exact digits for tiny amounts native rounding would print as zero', () => {
    const o = { negativeLimit: '999.999', balance: '-1000' }
    expect(plain(leftText(money, credit(o), account(o), t))).toBe('0.001 $ over limit')
    expect(plain(leftText(money, credit(o), account(o), t, 'whole'))).toBe('0.001 $ over limit')
    expect(plain(leftText(money, credit(o), account(o), t, 'compact'))).toBe('0.001 $ over limit')
    expect(plain(leftText(money, credit({ balance: '-1000' }), account({ balance: '-1000' }), t))).toBe('0.00 $ left')
  })

  it('rounds to whole units in whole mode and shortens in compact mode', () => {
    const o = { negativeLimit: '2000000', balance: '-765432.1' }
    expect(plain(leftText(money, credit(o), account(o), t, 'whole'))).toBe('1,234,568 $ left')
    expect(plain(leftText(money, credit(o), account(o), t, 'compact'))).toBe('1.2M $ left')
  })

  it('never puts a plain space between an amount and its symbol', () => {
    const o = { negativeLimit: '2000000', balance: '-765432.1' }
    for (const fit of ['full', 'whole', 'compact'] as const) {
      expect(leftText(money, credit(o), account(o), t, fit)).toMatch(/\S\u00a0\$/)
      expect(leftText(money, credit(o), account(o), t, fit)).not.toMatch(/ \$/)
    }
  })
})

describe('headerCreditText', () => {
  it('names the limit as Settings does, or how far over it the account is, without the symbol', () => {
    const o = { balance: '-300' }
    expect(plain(headerCreditText(money, credit(o), account(o), t))).toBe('limit 1K')
    const over = { balance: '-1050' }
    expect(plain(headerCreditText(money, credit(over), account(over), t))).toBe('50.00 over limit')
    const chk = { kind: 'checking', negativeLimit: '500', balance: '-600' }
    expect(plain(headerCreditText(money, credit(chk), account(chk), t))).toBe('100.00 over limit')
    const inUse = { kind: 'checking', negativeLimit: '500', balance: '-200' }
    expect(plain(headerCreditText(money, credit(inUse), account(inUse), t))).toBe('overdraft 500')
    const idle = { kind: 'checking', negativeLimit: '500', balance: '2340.5' }
    expect(plain(headerCreditText(money, credit(idle), account(idle), t))).toBe('overdraft 500')
  })

  it('shortens a limit only when nothing is lost', () => {
    const o = { negativeLimit: '12750', balance: '-300' }
    expect(plain(headerCreditText(money, credit(o), account(o), t))).toBe('limit 12,750')
    const round = { negativeLimit: '13000', balance: '-300' }
    expect(plain(headerCreditText(money, credit(round), account(round), t))).toBe('limit 13K')
  })

  it('keeps every stored digit of a limit in the header', () => {
    const o = { negativeLimit: '1000.125', balance: '-300' }
    expect(plain(headerCreditText(money, credit(o), account(o), t))).toBe('limit 1,000.125')
  })

  it('a tile steps a limit with cents down to whole units, then to the short form', () => {
    const o = { negativeLimit: '1234567.5', balance: '-300' }
    expect(plain(creditLimitText(money, credit(o), account(o), t, 'full'))).toBe('limit 1,234,567.50')
    expect(plain(creditLimitText(money, credit(o), account(o), t, 'whole'))).toBe('limit 1,234,568')
    expect(plain(creditLimitText(money, credit(o), account(o), t, 'compact'))).toBe('limit 1.2M')
  })

  it('a zero limit stays 0 at every fit', () => {
    const o = { negativeLimit: '0', balance: '0' }
    for (const fit of ['full', 'whole', 'compact'] as const) expect(plain(creditLimitText(money, credit(o), account(o), t, fit))).toBe('limit 0')
  })

  it('keeps the decimals of a limit that has them', () => {
    const o = { negativeLimit: '2500.5', balance: '-300' }
    expect(plain(headerCreditText(money, credit(o), account(o), t))).toBe('limit 2,500.50')
  })

  it('keeps every digit of an amount over the limit, like the header balance', () => {
    const o = { negativeLimit: '1000', balance: '-1000.123' }
    expect(plain(headerCreditText(money, credit(o), account(o), t))).toBe('0.123 over limit')
  })
})

describe('kindLabel and settingsParts', () => {
  it('labels known kinds only', () => {
    expect(kindLabel(account(), t)).toBe('Credit card')
    expect(kindLabel(account({ kind: 'brokerage' }), t)).toBeNull()
    expect(kindLabel(account({ kind: 'none' }), t)).toBeNull()
    expect(kindLabel(account({ kind: undefined }), t)).toBeNull()
  })

  it('lists the settings suffix parts', () => {
    expect(settingsParts(money, account(), t).map(plain)).toEqual(['Credit card', 'limit 1,000.00 $'])
    expect(settingsParts(money, account({ negativeLimit: '1234567.87654322' }), t).map(plain)).toEqual(['Credit card', 'limit 1,234,567.88 $'])
    expect(settingsParts(money, account({ negativeLimit: null }), t)).toEqual(['Credit card'])
    expect(settingsParts(money, account({ kind: 'checking', negativeLimit: '500' }), t).map(plain)).toEqual(['Checking', 'overdraft 500.00 $'])
    expect(settingsParts(money, account({ kind: 'savings', negativeLimit: null }), t)).toEqual(['Savings'])
    expect(settingsParts(money, account({ kind: 'none', negativeLimit: null }), t)).toEqual([])
  })
})

describe('wholeMoney', () => {
  it('drops the fraction from amounts of at least 1 either way and leaves smaller ones to the exact format', () => {
    expect(wholeMoney(money, '-1234567.89', fixtureUsd)).toBe('\u22121,234,568\u00a0$')
    expect(wholeMoney(money, '1', fixtureUsd)).toBe('1\u00a0$')
    expect(wholeMoney(money, '-0.5', fixtureUsd)).toBeNull()
  })
})

describe('compactMoney', () => {
  it('shortens amounts of at least 1 in the reader language and leaves smaller ones to the exact format', () => {
    expect(compactMoney(money, '-1765432', fixtureUsd)).toBe('\u22121.8M\u00a0$')
    expect(compactMoney(money, '1234567.89', fixtureUsd)).toBe('1.2M\u00a0$')
    expect(compactMoney(money, '-0.5', fixtureUsd)).toBeNull()
  })

  it('stays whole under 1000, where a decimal would be wider', () => {
    expect(compactMoney(money, '765.43', fixtureUsd)).toBe('765\u00a0$')
    expect(compactMoney(money, '-999.6', fixtureUsd)).toBe('\u22121,000\u00a0$')
  })
})

describe('the number format', () => {
  it('places the label and marks as the format says, keeping the thresholds', () => {
    const us = moneyFormatter({ recipe: EN_US_RECIPE, lang: 'en' })
    const de = moneyFormatter({ recipe: fixtureDeRecipe, lang: 'de' })
    const o = { negativeLimit: '2000000', balance: '-765432.1' }
    expect(leftText(us, credit(o), account(o), t)).toBe('$1,234,567.90 left')
    expect(leftText(de, credit(o), account(o), t, 'whole')).toBe('1.234.568\u00a0$ left')
    expect(leftText(de, credit(o), account(o), t, 'compact')).toBe('1,2\u00a0Mio.\u00a0$ left')
    expect(compactMoney(us, '765.43', fixtureUsd)).toBe('$765')
  })
})
