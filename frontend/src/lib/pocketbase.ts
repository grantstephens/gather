import PocketBase, { ClientResponseError, type BaseModel } from 'pocketbase'
import type { WeekStart } from './week'

export const pb = new PocketBase('/')

// PocketBase's own message is only "Failed to create record."; the reason a
// value was refused is on its field.
export function saveErrorMessage(err: unknown, fallback: string): string {
  if (err instanceof ClientResponseError) {
    const fields = (err.response.data ?? {}) as Record<string, { message?: unknown } | undefined>
    const [name, field] = Object.entries(fields)[0] ?? []
    if (typeof field?.message === 'string') {
      // the image messages are whole sentences; others need their field named
      return name === 'image' ? field.message : `${name}: ${field.message}`
    }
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
  // no requestKey: several series are looked up at once (picks)
  const next = await pb.send<{ items: Event[] }>('/api/events/upcoming', { query: { event: eventId }, requestKey: null })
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
  /** The zone events happen in; added by the server, not stored */
  time_zone?: string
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
// An expired login is no login: its requests are answered as a guest's.
export function getCurrentUser(): User | null {
  return pb.authStore.isValid ? (pb.authStore.model as User | null) : null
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

export function parseVirtualId(id: string): { baseId: string; date: string } | null {
  const idx = id.indexOf('__')
  if (idx === -1) return null
  return { baseId: id.substring(0, idx), date: id.substring(idx + 2) }
}
