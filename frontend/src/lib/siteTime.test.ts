import { describe, expect, it } from 'vitest'
import { eventTimes, siteDate, siteTime, siteToISO, weekendOf } from './siteTime'

const LONDON = 'Europe/London'
const NEW_YORK = 'America/New_York'

describe('site zone conversion', () => {
  it('keeps the wall-clock time either side of a DST change', () => {
    // UK clocks go forward on 29 March 2026
    expect(siteToISO('2026-03-28', '19:00', LONDON)).toBe('2026-03-28T19:00:00.000Z')
    expect(siteToISO('2026-03-29', '19:00', LONDON)).toBe('2026-03-29T18:00:00.000Z')
    expect(siteTime('2026-03-29 18:00:00.000Z', LONDON)).toBe('19:00')
  })

  it('dates an instant by the site, not by UTC', () => {
    expect(siteDate('2026-07-01 00:30:00.000Z', NEW_YORK)).toBe('2026-06-30')
    expect(siteDate('2026-06-30 23:30:00.000Z', LONDON)).toBe('2026-07-01')
  })
})

describe('eventTimes', () => {
  const fields = { startDate: '2026-07-01', startTime: '19:00', endDate: '', endTime: '' }

  it('puts an end time without a date on the start date', () => {
    expect(eventTimes({ ...fields, endTime: '22:00' }, LONDON)).toEqual({
      start: '2026-07-01T18:00:00.000Z',
      end: '2026-07-01T21:00:00.000Z',
    })
  })

  it('refuses an end that would be dropped or precede the start', () => {
    expect(eventTimes({ ...fields, endDate: '2026-07-02' }, LONDON)).toHaveProperty('error')
    expect(eventTimes({ ...fields, endTime: '01:00' }, LONDON)).toHaveProperty('error')
  })
})

describe('weekendOf', () => {
  it('stays on the current weekend from Friday to Sunday', () => {
    for (const date of ['2026-10-05', '2026-10-09', '2026-10-10', '2026-10-11']) {
      expect(weekendOf(date)).toEqual({ friday: '2026-10-09', sunday: '2026-10-11' })
    }
  })
})
