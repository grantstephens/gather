import { Event } from './pocketbase'
import { format } from 'date-fns'

export function shuffle<T>(array: T[]): T[] {
  const result = [...array]
  for (let i = result.length - 1; i > 0; i--) {
    const j = Math.floor(Math.random() * (i + 1))
    ;[result[i], result[j]] = [result[j], result[i]]
  }
  return result
}

export function groupEventsByDayShuffled(
  events: Event[],
  cache: Map<string, string[]>
): Map<string, Event[]> {
  const byDay = new Map<string, Event[]>()
  for (const event of events) {
    const dateKey = format(event.start_datetime, 'yyyy-MM-dd') ?? ''
    if (!byDay.has(dateKey)) byDay.set(dateKey, [])
    byDay.get(dateKey)!.push(event)
  }

  const result = new Map<string, Event[]>()
  for (const [dateKey, dayEvents] of byDay) {
    const byId = new Map(dayEvents.map(e => [e.id, e]))
    const cached = cache.get(dateKey)
    const isSameSet =
      cached !== undefined &&
      cached.length === byId.size &&
      cached.every(id => byId.has(id))

    let order: string[]
    if (isSameSet) {
      order = cached!
    } else {
      order = shuffle(dayEvents).map(e => e.id)
      cache.set(dateKey, order)
    }

    result.set(dateKey, order.map(id => byId.get(id)!))
  }

  // Evict cache entries for days no longer present, so the cache doesn't
  // grow unbounded over a long-lived session (infinite scroll, SSE updates).
  for (const dateKey of cache.keys()) {
    if (!byDay.has(dateKey)) cache.delete(dateKey)
  }

  return result
}
