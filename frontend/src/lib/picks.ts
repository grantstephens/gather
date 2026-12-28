import type { Event } from './pocketbase'
import { siteDate } from './siteTime'

export interface PickerEvent {
  /** The event record's ID, which is what a picks post stores */
  id: string
  title: string
  /** For a series, its next date */
  start: string
}

/**
 * The events the picks editor offers. `upcoming` is in date order, each event
 * once at its next date. A selected event is always listed, so it can be
 * unticked: one that is no longer upcoming goes first, and a search never hides it.
 */
export function pickerEvents(
  upcoming: Event[],
  selected: Event[],
  selectedIds: string[],
  search: string,
): PickerEvent[] {
  const toPicker = (e: Event): PickerEvent => ({ id: e.base_event_id || e.id, title: e.title, start: e.start_datetime })
  const next = upcoming.map(toPicker)
  const nextIds = new Set(next.map(e => e.id))
  const past = selected.map(toPicker).filter(e => selectedIds.includes(e.id) && !nextIds.has(e.id))
  const query = search.trim().toLowerCase()
  return [
    ...past,
    ...next.filter(e => selectedIds.includes(e.id) || e.title.toLowerCase().includes(query)),
  ]
}

/**
 * A record holds a series' first date; this shows each at its next one instead,
 * under the record's own ID. A series with no date left keeps the record's.
 */
export function withNextDates(events: Event[], findNext: (id: string) => Promise<Event | undefined>): Promise<Event[]> {
  return Promise.all(events.map(async event => {
    if (!event.recurrence_rule) return event
    const next = await findNext(event.id).catch(() => undefined)
    return next ? { ...event, start_datetime: next.start_datetime, end_datetime: next.end_datetime } : event
  }))
}

/** The date (YYYY-MM-DD) of the earliest selected event, or '' if none is listed. */
export function earliestDate(events: PickerEvent[], selectedIds: string[]): string {
  const starts = events.filter(e => selectedIds.includes(e.id)).map(e => new Date(e.start).getTime())
  if (starts.length === 0) return ''
  return siteDate(new Date(Math.min(...starts)))
}
