import { useEffect, useRef, useState } from 'preact/hooks'
import { pb, listUpcoming, Event, Place as PlaceType } from '../lib/pocketbase'
import { usePageTitle } from '../lib/title'
import { EventTimeline } from '../components/EventTimeline'
import { SkeletonTimeline } from '../components/Skeleton'
import './Place.css'

interface Props {
  path?: string
  id?: string
}

export function Place({ id: ref }: Props) {
  // The route parameter is the place's slug (or, on old links, its record id).
  const [place, setPlace] = useState<PlaceType | null>(null)
  const [events, setEvents] = useState<Event[]>([])
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState<string | null>(null)
  const [page, setPage] = useState(1)
  const [hasMore, setHasMore] = useState(false)
  const [loadingMore, setLoadingMore] = useState(false)
  const [total, setTotal] = useState(0)
  usePageTitle(place ? place.name : '')
  // Bumped when the route changes, so late replies for the last one are dropped.
  const generation = useRef(0)

  useEffect(() => {
    if (!ref) return
    const current = ++generation.current
    setPlace(null)
    setError(null)
    setLoading(true)
    setLoadingMore(false)

    async function load() {
      try {
        const placeRecord = await pb.collection('places').getFirstListItem<PlaceType>(
          pb.filter('slug = {:ref} || id = {:ref}', { ref }),
        )
        if (current !== generation.current) return
        const upcoming = await listUpcoming({ place: placeRecord.id, page: 1 })
        if (current !== generation.current) return
        setPlace(placeRecord)
        setEvents(upcoming.items)
        setTotal(upcoming.totalItems)
        setPage(1)
        setHasMore(upcoming.items.length < upcoming.totalItems)
      } catch (err) {
        if (current === generation.current) setError(err instanceof Error ? err.message : 'Place not found')
      } finally {
        if (current === generation.current) setLoading(false)
      }
    }

    load()
  }, [ref])

  const loadMore = async () => {
    if (!place) return
    setLoadingMore(true)
    const nextPage = page + 1
    const current = generation.current
    const more = await listUpcoming({ place: place.id, page: nextPage })
    if (current !== generation.current) return
    setEvents(prev => [...prev, ...more.items])
    setPage(nextPage)
    setHasMore(nextPage * more.perPage < more.totalItems)
    setLoadingMore(false)
  }

  if (loading) {
    return (
      <div class="place-page">
        <SkeletonTimeline />
      </div>
    )
  }

  if (error || !place) {
    return <div class="error">{error || 'Place not found'}</div>
  }

  return (
    <div class="place-page">
      <header class="place-header">
        <h1>{place.name}</h1>
        {place.address && <p class="place-address">{place.address}</p>}
        {place.city && <p class="place-city">{place.city}</p>}
        <p class="place-count">{total} event{total !== 1 ? 's' : ''}</p>
      </header>

      {events.length === 0 ? (
        <p class="no-events">No events at this place yet.</p>
      ) : (
        <>
          <EventTimeline events={events} />
          {hasMore && (
            <button class="btn btn-secondary" onClick={loadMore} disabled={loadingMore}>
              {loadingMore ? 'Loading...' : 'Load more'}
            </button>
          )}
        </>
      )}
    </div>
  )
}
