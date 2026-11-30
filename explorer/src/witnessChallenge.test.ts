import { describe, expect, it } from 'vitest'
import { readChallengeStakeQuote } from './witnessChallenge'

describe('challenge contribution quotes', () => {
  it('keeps a 10 FB new case at the 10 FB protocol floor instead of inflating to 100 FB', () => {
    expect(readChallengeStakeQuote({
      quote: { required_challenge_stake: '1000000000', min_challenge_contribution: '1000000000' },
      remaining_challenge_stake: '1000000000',
      min_challenge_contribution: '1000000000', suggested_challenge_stake: '1000000000',
    })).toEqual({ raw: '1000000000', required: '1000000000', remaining: '1000000000', minimum: '1000000000' })
  })

  it('shows the true 2 FB remainder while proposing a valid 10 FB contribution', () => {
    expect(readChallengeStakeQuote({
      quote: { required_challenge_stake: '1000000000' },
      remaining_challenge_stake: '200000000',
      min_challenge_contribution: '1000000000', suggested_challenge_stake: '1000000000',
    })).toEqual({ raw: '1000000000', required: '1000000000', remaining: '200000000', minimum: '1000000000' })
  })

  it('keeps a larger dynamic remainder instead of imposing the case total on every contribution', () => {
    const result = readChallengeStakeQuote({ quote: { required_challenge_stake: '3000000000' }, remaining_challenge_stake: '2000000000' })
    expect(result.raw).toBe('2000000000')
    expect(result.required).toBe('3000000000')
    expect(result.minimum).toBe('1000000000')
  })

  it('does not sign a below-floor tail from an older node', () => {
    expect(readChallengeStakeQuote({ quote: { required_challenge_stake: '1000000000' }, remaining_challenge_stake: '1' }).raw).toBe('1000000000')
  })

  it('rejects malformed or missing quote amounts before signing', () => {
    for (const remaining of [undefined, '-1', '1.5', 'garbage']) {
      expect(() => readChallengeStakeQuote({ quote: { required_challenge_stake: '1000000000' }, remaining_challenge_stake: remaining })).toThrow()
    }
  })
})
