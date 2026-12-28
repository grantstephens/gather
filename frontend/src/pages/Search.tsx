import { useEffect, useState } from 'preact/hooks'
import { Event, Place, Tag } from '../lib/pocketbase'
import { usePageTitle } from '../lib/title'
import { EventTimeline } from '../components/EventTimeline'
import { tagStyle } from '../lib/color'
import { placeHref } from '../lib/placeHref'
import { SkeletonTimeline } from '../components/Skeleton'
import './Search.css'

interface Props {
  path?: string
  /** ?q=, passed by the router, which reuses the page for the next search */
  q?: string
}

export function Search({ q: query = '' }: Props) {
  const [events, setEvents] = useState<Event[]>([])
  const [places, setPlaces] = useState<Place[]>([])
  const [tags, setTags] = useState<Tag[]>([])
  const [loading, setLoading] = useState(false)
  const [searched, setSearched] = useState(false)
  usePageTitle(query.trim() ? `Search results for "${query.trim()}"` : 'Search')

  // Search when query changes
  useEffect(() => {
    if (!query.trim()) {
      setEvents([])
      setPlaces([])
      setTags([])
      setSearched(false)
      return
    }

    setLoading(true)
    setSearched(true)

    const controller = new AbortController()
    fetch(`/api/search?q=${encodeURIComponent(query.trim())}&limit=20`, { signal: controller.signal })
      .then(r => r.json())
      .then((data: { events: Event[]; places: Place[]; tags: Tag[] }) => {
        setEvents(data.events)
        setPlaces(data.places)
        setTags(data.tags)
      })
      .catch(() => {
        if (controller.signal.aborted) return
        setEvents([])
        setPlaces([])
        setTags([])
      })
      .finally(() => { if (!controller.signal.aborted) setLoading(false) })
    return () => controller.abort()
  }, [query])

  const totalResults = events.length + places.length + tags.length

  if (!searched && !loading) {
    return (
      <div class="search-page">
        <header class="search-header">
          <h1>Search</h1>
          <p class="search-query">Type in the search bar above to find events, places, and tags.</p>
        </header>
      </div>
    )
  }

  if (loading) {
    return (
      <div class="search-page">
        <header class="search-header">
          <h1>Search results</h1>
          <p class="search-query">for "{query}"</p>
        </header>
        <SkeletonTimeline />
      </div>
    )
  }

  return (
    <div class="search-page">
      <header class="search-header">
        <h1>Search results</h1>
        <p class="search-query">
          {totalResults === 0
            ? `No results for "${query}"`
            : `${totalResults} result${totalResults !== 1 ? 's' : ''} for "${query}"`}
        </p>
      </header>

      {tags.length > 0 && (
        <section class="search-section">
          <h2 class="search-section-title">Tags ({tags.length})</h2>
          <div class="search-tags">
            {tags.map(tag => (
              <a key={tag.id} href={`/tag/${encodeURIComponent(tag.name)}`} class="tag" style={tagStyle(tag.color)} data-umami-event="search-tag-click" data-umami-event-tag={tag.name}>
                {tag.name}
              </a>
            ))}
          </div>
        </section>
      )}

      {places.length > 0 && (
        <section class="search-section">
          <h2 class="search-section-title">Places ({places.length})</h2>
          <div class="search-places">
            {places.map(place => (
              <a key={place.id} href={placeHref(place)} class="search-place-link" data-umami-event="search-place-click" data-umami-event-place={place.name}>
                <span class="search-place-name">{place.name}</span>
                {place.city && <span class="search-place-city">{place.city}</span>}
              </a>
            ))}
          </div>
        </section>
      )}

      {events.length > 0 && (
        <section class="search-section">
          <h2 class="search-section-title">Events ({events.length})</h2>
          <EventTimeline events={events} />
        </section>
      )}
    </div>
  )
}
