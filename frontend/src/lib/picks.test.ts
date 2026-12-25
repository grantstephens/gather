import { describe, expect, it } from 'vitest'
import { earliestDate, pickerEvents } from './picks'
import type { Event } from './pocketbase'

const event = (id: string, title: string, start: string, base?: string): Event => ({
  id,
  title,
  start_datetime: start,
  base_event_id: base,
  description: '',
  status: 'published',
})

const upcoming = [
  event('quiz__20270305', 'Pub quiz', '2027-03-05 12:00:00.000Z', 'quiz'),
  event('fair', 'Spring fair', '2027-03-06 12:00:00.000Z'),
  event('gig', 'Gig', '2027-03-20 12:00:00.000Z'),
]
const old = event('old', 'Burns night', '2027-01-25 12:00:00.000Z')

describe('pickerEvents', () => {
  it('keeps date order and stores a series under its own ID', () => {
    expect(pickerEvents(upcoming, [], [], '').map(e => e.id)).toEqual(['quiz', 'fair', 'gig'])
  })

  it('never hides a selected event', () => {
    const list = pickerEvents(upcoming, [old], ['old', 'gig'], 'fair')
    expect(list.map(e => e.id)).toEqual(['old', 'fair', 'gig'])
  })

  it('drops a past event once it is unticked', () => {
    expect(pickerEvents(upcoming, [old], [], '').map(e => e.id)).toEqual(['quiz', 'fair', 'gig'])
  })

  it('lists a selected series once', () => {
    const series = event('quiz', 'Pub quiz', '2026-01-02 12:00:00.000Z')
    expect(pickerEvents(upcoming, [series], ['quiz'], '').map(e => e.id)).toEqual(['quiz', 'fair', 'gig'])
  })
})

describe('earliestDate', () => {
  it('gives the date of the earliest selected event', () => {
    const list = pickerEvents(upcoming, [], [], '')
    expect(earliestDate(list, ['gig', 'fair'])).toBe('2027-03-06')
    expect(earliestDate(list, [])).toBe('')
  })
})
