import { describe, expect, it } from 'vitest'
import { withNextDates } from './picks'
import type { Event } from './pocketbase'

const series: Event = {
  id: 'quiz',
  title: 'Pub quiz',
  description: '',
  status: 'published',
  start_datetime: '2026-01-02 19:00:00.000Z',
  recurrence_rule: 'FREQ=WEEKLY',
}

describe('withNextDates', () => {
  it('shows a series at its next date under its own ID, and keeps one with none left', async () => {
    const next = { ...series, id: 'quiz__20270108', start_datetime: '2027-01-08 19:00:00.000Z' }
    const [shown] = await withNextDates([series], async () => next)
    expect(shown).toMatchObject({ id: 'quiz', start_datetime: next.start_datetime })
    expect(await withNextDates([series], async () => undefined)).toEqual([series])
  })
})
