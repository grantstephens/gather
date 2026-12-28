import { TZDate } from '@date-fns/tz'
import { format } from 'date-fns'

// The zone the site's events happen in. Times are entered and shown in it,
// whatever zone the visitor is in. Unset means the browser's own zone.
let siteZone: string | undefined

export function setSiteZone(name: string | undefined) {
  siteZone = undefined
  if (!name) return
  try {
    new Intl.DateTimeFormat('en', { timeZone: name })
    siteZone = name
  } catch {
    // a zone this browser doesn't know
  }
}

/** An instant as a Date whose fields (and date-fns output) read in the site zone. */
export function inSiteZone(value: string | Date, zone = siteZone): Date {
  const date = new Date(typeof value === 'string' ? value.replace(' ', 'T') : value)
  return zone ? new TZDate(date.getTime(), zone) : date
}

/** YYYY-MM-DD in the site zone; today when no instant is given. */
export function siteDate(value: string | Date = new Date(), zone = siteZone): string {
  return format(inSiteZone(value, zone), 'yyyy-MM-dd')
}

/** HH:mm in the site zone. */
export function siteTime(value: string | Date = new Date(), zone = siteZone): string {
  return format(inSiteZone(value, zone), 'HH:mm')
}

/** The ISO instant of a wall-clock date (YYYY-MM-DD) and time (HH:mm[:ss]) in the site zone. */
export function siteToISO(date: string, time: string, zone = siteZone): string {
  if (!zone) return new Date(`${date}T${time}`).toISOString()
  const [year, month, day] = date.split('-').map(Number)
  const [hour, minute, second = 0] = time.split(':').map(Number)
  return new Date(new TZDate(year, month - 1, day, hour, minute, second, zone).getTime()).toISOString()
}

/** The start and end of an event from the form's fields. An end time alone is on the start date. */
export function eventTimes(
  fields: { startDate: string; startTime: string; endDate: string; endTime: string },
  zone = siteZone,
): { start: string; end: string } | { error: string } {
  const { startDate, startTime, endDate, endTime } = fields
  const start = siteToISO(startDate, startTime, zone)
  if (!endTime) {
    return endDate ? { error: 'Add an end time, or clear the end date' } : { start, end: '' }
  }
  const end = siteToISO(endDate || startDate, endTime, zone)
  if (end < start) return { error: 'The event ends before it starts' }
  return { start, end }
}

// Calendar dates (YYYY-MM-DD) carry no zone, so the arithmetic is done in UTC.

export function addDays(date: string, days: number): string {
  const d = new Date(`${date}T00:00:00Z`)
  d.setUTCDate(d.getUTCDate() + days)
  return d.toISOString().slice(0, 10)
}

/** The Friday-to-Sunday weekend that is on, or comes next, on the given date. */
export function weekendOf(date: string): { friday: string; sunday: string } {
  const day = new Date(`${date}T00:00:00Z`).getUTCDay()
  const friday = addDays(date, day === 0 ? -2 : 5 - day)
  return { friday, sunday: addDays(friday, 2) }
}

/** The last date of a month given as YYYY-MM. */
export function monthEnd(month: string): string {
  const [year, m] = month.split('-').map(Number)
  return new Date(Date.UTC(year, m, 0)).toISOString().slice(0, 10)
}
