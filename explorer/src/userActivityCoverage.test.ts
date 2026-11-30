import { readdirSync, readFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import { expect, it } from 'vitest'
import en from './locales/en'
import zh from './locales/zh'
import { USER_ACTIVITY_KIND_OPTIONS } from './userActivityKinds'

it('covers production activity constants, ledger reasons and settlement reasons', () => {
  const vmPath = fileURLToPath(new URL('../../vm/', import.meta.url))
  const source = readdirSync(vmPath).filter(name => name.endsWith('.go') && !name.endsWith('_test.go'))
    .map(name => readFileSync(`${vmPath}/${name}`, 'utf8')).join('\n')
  const kinds = new Set<string>([
    'TRANSFER_IN', 'TRANSFER_OUT', 'TRANSFER_SELF',
                                                                  
    'spot_order_expired_unfreeze_buy', 'spot_order_expired_unfreeze_sell',
    'rent_sweep_spot_unfreeze_buy', 'rent_sweep_spot_unfreeze_sell',
  ])
  for (const pattern of [
    /ActKind\w+\s*=\s*"([A-Z_]+)"/g,
    /Reason:\s*"([a-z_]+)"/g,
    /witnessSettlementMove\([^\n]*?"([a-z_]+)"/g,
    /\{"(witness_[a-z_]+)", plan\./g,
  ]) {
    for (const match of source.matchAll(pattern)) kinds.add(match[1])
  }
  for (const kind of kinds) {
    expect(USER_ACTIVITY_KIND_OPTIONS, kind).toContain(kind)
    for (const locale of [en, zh]) {
      expect((locale.userActivity.kind as Record<string, string>)[kind]?.trim(), kind).toBeTruthy()
    }
  }
  expect(new Set(USER_ACTIVITY_KIND_OPTIONS).size).toBe(USER_ACTIVITY_KIND_OPTIONS.length)
})
