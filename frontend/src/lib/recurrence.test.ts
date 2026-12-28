import { describe, expect, it } from 'vitest'
import { buildRule, followStartDate, parseRule, recurrenceLabel } from './recurrence'

const LONDON = 'Europe/London'
const NEW_YORK = 'America/New_York'

describe('parseRule', () => {
  it('refuses rules that rebuilding would change', () => {
    for (const rule of [
      'FREQ=WEEKLY;BYDAY=MO,WE',
      'FREQ=WEEKLY;INTERVAL=3',
      'FREQ=MONTHLY;BYDAY=2TU',
      'FREQ=MONTHLY;BYMONTHDAY=1',
      'RRULE:FREQ=WEEKLY',
    ]) {
      expect(parseRule(rule), rule).toBeNull()
    }
  })

  it('round-trips a last-weekday rule', () => {
    const rule = 'FREQ=MONTHLY;BYDAY=FR;BYSETPOS=-1'
    expect(buildRule(parseRule(rule)!)).toBe(rule)
  })
})

describe('until', () => {
  it('includes the whole chosen day in the site zone', () => {
    const form = { freq: 'WEEKLY' as const, interval: 1, monthly: null, until: '2026-06-30', count: 0 }
    expect(buildRule(form, LONDON)).toBe('FREQ=WEEKLY;UNTIL=20260630T225959Z')
    expect(buildRule(form, NEW_YORK)).toBe('FREQ=WEEKLY;UNTIL=20260701T035959Z')
    expect(parseRule(buildRule(form, NEW_YORK), NEW_YORK)?.until).toBe('2026-06-30')
  })

  it('reads an old midnight UNTIL as the day it names', () => {
    expect(parseRule('FREQ=WEEKLY;UNTIL=20260630T000000Z', NEW_YORK)?.until).toBe('2026-06-30')
  })
})

describe('followStartDate', () => {
  it('moves a weekday rule that described the old date', () => {
    expect(followStartDate('FREQ=MONTHLY;BYDAY=TU;BYSETPOS=2', '2026-10-13', '2026-10-21')).toBe(
      'FREQ=MONTHLY;BYDAY=WE;BYSETPOS=3',
    )
    expect(followStartDate('FREQ=MONTHLY;BYDAY=FR;BYSETPOS=-1', '2026-10-30', '2026-10-29')).toBe(
      'FREQ=MONTHLY;BYDAY=TH;BYSETPOS=-1',
    )
  })

  it('leaves a rule that did not describe it', () => {
    const rule = 'FREQ=MONTHLY;BYDAY=FR;BYSETPOS=-1'
    expect(followStartDate(rule, '2026-10-13', '2026-10-21')).toBe(rule)
  })
})

describe('recurrenceLabel', () => {
  it('includes the interval', () => {
    expect(recurrenceLabel('FREQ=DAILY;INTERVAL=2')).toBe('Repeats every 2 days')
    expect(recurrenceLabel('FREQ=WEEKLY;INTERVAL=3')).toBe('Repeats every 3 weeks')
    expect(recurrenceLabel('FREQ=MONTHLY;INTERVAL=3;BYDAY=FR;BYSETPOS=-1')).toBe(
      'Repeats every 3 months on the last Friday',
    )
  })
})
