import PocketBase, { ClientResponseError, type BaseModel } from 'pocketbase'
import type { WeekStart } from './week'

export const pb = new PocketBase('/')

// PocketBase's own message is only "Failed to create record."; the reason an
// image was refused is on its field.
export function saveErrorMessage(err: unknown, fallback: string): string {
  if (err instanceof ClientResponseError) {
    const reason: unknown = err.response.data?.image?.message
    if (typeof reason === 'string') return reason
  }
  return err instanceof Error ? err.message : fallback
}

// Types for our collections
export interface Event {
  id: string
  slug?: string
  title: string
  description: string
  start_datetime: string
  end_datetime?: string
  place?: string
  online_locations?: string[]
  tags?: string[]
  image?: string
  image_display?: '' | 'cropped' | 'full'
  collectionId?: string
  base_event_id?: string
  author?: string
  author_email?: string // only returned to admins and editors
  status: 'draft' | 'pending' | 'published' | 'cancelled'
  recurrence_rule?: string
  recurrence_exceptions?: string
  expand?: {
    place?: Place
    tags?: Tag[]
    author?: User
  }
}

// Returns the URL path for an event, preferring slug over ID. One date of a
// series (a virtual ID) links to the series' page with that date.
export function eventPath(event: Pick<Event, 'id' | 'slug'>): string {
  const occurrence = parseVirtualId(event.id)
  const path = `/event/${event.slug || occurrence?.baseId || event.id}`
  return occurrence ? `${path}?date=${occurrence.date}` : path
}

/**
 * The dates to show for a series: the one asked for (YYYYMMDD) if it is still
 * on, otherwise the next one. Undefined when the series has none left.
 */
export async function findOccurrence(eventId: string, date?: string): Promise<Event | undefined> {
  if (date) {
    try {
      return await pb.send<Event>(`/api/events/expanded/${eventId}__${date}`, {})
    } catch {
      // cancelled or not a date of this series
    }
  }
  const next = await pb.send<{ items: Event[] }>('/api/events/upcoming', { query: { event: eventId } })
  return next.items[0]
}

/**
 * One page of upcoming events at a place or with a tag. Each event appears once,
 * at its next date, including series that began in the past.
 */
export function listUpcoming(query: { place?: string; tag?: string; page: number }) {
  return pb.send<{ items: Event[]; totalItems: number; page: number; perPage: number }>(
    '/api/events/upcoming',
    { query: { ...query, pageSize: 50 } },
  )
}

/** Every upcoming event, soonest first, each once at its next date. */
export async function listAllUpcoming(): Promise<Event[]> {
  const events: Event[] = []
  for (let page = 1; ; page++) {
    const res = await pb.send<{ items: Event[]; totalItems: number }>('/api/events/upcoming', {
      query: { page, pageSize: 100 },
    })
    events.push(...res.items)
    if (res.items.length === 0 || events.length >= res.totalItems) return events
  }
}

export interface Place {
  id: string
  /** Readable URL segment (/place/{slug}); absent on rows from before slugs existed */
  slug?: string
  osm_id?: number
  osm_type?: 'node' | 'way' | 'relation'
  name: string
  address?: string
  /** GeoPoint field — replaces the old latitude/longitude number fields */
  location?: { lat: number; lon: number }
  city?: string
  country_code?: string
  osm_data?: Record<string, unknown>
  status: 'pending' | 'approved'
}

export interface Tag {
  id: string
  name: string
  color?: string
  status: 'pending' | 'approved'
}

export interface User {
  id: string
  email: string
  role?: 'user' | 'editor' | 'admin'
  display_name?: string
}

export interface Settings extends BaseModel {
  instance_name: string
  subtitle: string
  instance_description: string
  anonymous_submissions_enabled: boolean
  moderation_enabled: boolean
  week_start?: '' | WeekStart
  full_height_images_enabled?: boolean
  custom_css: string
  custom_head: string
  ap_enabled: boolean
  ap_event_lead_days?: number
  ap_private_key: string
  ap_public_key: string
  favicon?: string
  umami_src: string
  umami_website_id: string
  umami_host_url: string
  newsletter_enabled: boolean
  newsletter_send_day: number
  newsletter_send_time: string
  newsletter_footer: string
  weekend_picks_enabled: boolean
}

export interface PageRecord extends BaseModel {
  title: string
  slug: string
  content: string
  show_in_nav: boolean
  show_in_footer: boolean
  sort_order: number
}

export interface PicksRecord extends BaseModel {
  title: string
  slug: string
  blurb: string
  events?: string[]
  hidden: boolean
  start_date?: string
  expand?: {
    events?: Event[]
  }
}

// Helper to get image URL
export function getImageUrl(record: Event, thumb?: string): string | undefined {
  if (!record.image) return undefined
  // Virtual/recurring events have synthetic IDs; use base_event_id for the real PocketBase record ID
  const realId = record.base_event_id || record.id
  const rec = { ...record, id: realId }
  return pb.files.getURL(rec as unknown as BaseModel, record.image, { thumb })
}

// Auth helpers
export function getCurrentUser(): User | null {
  return pb.authStore.model as User | null
}

export function isAdmin(): boolean {
  const user = getCurrentUser()
  return user?.role === 'admin'
}

export function isEditor(): boolean {
  const user = getCurrentUser()
  return user?.role === 'editor' || user?.role === 'admin'
}

export function canModerate(): boolean {
  return isEditor()
}

export function recurrenceLabel(rule: string): string {
  const parts: Record<string, string> = {}
  rule.split(';').forEach(p => {
    const [k, v] = p.split('=')
    if (k && v) parts[k.toUpperCase()] = v.toUpperCase()
  })

  const dayNames: Record<string, string> = {
    MO: 'Monday', TU: 'Tuesday', WE: 'Wednesday', TH: 'Thursday',
    FR: 'Friday', SA: 'Saturday', SU: 'Sunday',
  }
  const ordinals: Record<string, string> = {
    '1': '1st', '2': '2nd', '3': '3rd', '4': '4th', '5': '5th', '-1': 'last',
  }

  switch (parts.FREQ) {
    case 'DAILY': return 'Repeats daily'
    case 'WEEKLY':
      return parts.INTERVAL === '2' ? 'Repeats fortnightly' : 'Repeats weekly'
    case 'MONTHLY':
      if (parts.BYDAY && parts.BYSETPOS) {
        return `Repeats monthly on the ${ordinals[parts.BYSETPOS] || parts.BYSETPOS + 'th'} ${dayNames[parts.BYDAY] || parts.BYDAY}`
      }
      return 'Repeats monthly'
    case 'YEARLY': return 'Repeats yearly'
    default: return 'Repeats'
  }
}

export function buildRecurrenceRule(opts: {
  freq: string
  interval?: number
  byDay?: string
  bySetPos?: number
  until?: string
  count?: number
}): string {
  const parts = [`FREQ=${opts.freq.toUpperCase()}`]
  if (opts.interval && opts.interval > 1) parts.push(`INTERVAL=${opts.interval}`)
  if (opts.byDay) parts.push(`BYDAY=${opts.byDay.toUpperCase()}`)
  if (opts.bySetPos) parts.push(`BYSETPOS=${opts.bySetPos}`)
  if (opts.until) {
    const d = new Date(opts.until)
    parts.push(`UNTIL=${d.toISOString().replace(/[-:]/g, '').split('.')[0]}Z`)
  }
  if (opts.count && opts.count > 0) parts.push(`COUNT=${opts.count}`)
  return parts.join(';')
}

export function parseVirtualId(id: string): { baseId: string; date: string } | null {
  const idx = id.indexOf('__')
  if (idx === -1) return null
  return { baseId: id.substring(0, idx), date: id.substring(idx + 2) }
}
