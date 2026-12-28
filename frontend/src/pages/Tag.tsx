import { useEffect, useRef, useState } from 'preact/hooks'
import { pb, listUpcoming, Event, Tag as TagType } from '../lib/pocketbase'
import { usePageTitle } from '../lib/title'
import { EventTimeline } from '../components/EventTimeline'
import { SkeletonTimeline } from '../components/Skeleton'
import './Tag.css'

interface Props {
  path?: string
  name?: string
}

export function Tag({ name }: Props) {
  const [tag, setTag] = useState<TagType | null>(null)
  const [events, setEvents] = useState<Event[]>([])
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState<string | null>(null)
  const [page, setPage] = useState(1)
  const [hasMore, setHasMore] = useState(false)
  const [loadingMore, setLoadingMore] = useState(false)
  const [total, setTotal] = useState(0)
  usePageTitle(tag ? `#${tag.name}` : '')
  // Bumped when the route changes, so late replies for the last one are dropped.
  const generation = useRef(0)

  useEffect(() => {
    if (!name) return
    const current = ++generation.current
    setTag(null)
    setError(null)
    setLoading(true)
    setLoadingMore(false)

    async function load() {
      try {
        const tagRecord = await pb.collection('tags').getFirstListItem<TagType>(
          pb.filter('name = {:name}', { name })
        )
        if (current !== generation.current) return
        const upcoming = await listUpcoming({ tag: tagRecord.id, page: 1 })
        if (current !== generation.current) return
        setTag(tagRecord)
        setEvents(upcoming.items)
        setTotal(upcoming.totalItems)
        setPage(1)
        setHasMore(upcoming.items.length < upcoming.totalItems)
      } catch (err) {
        if (current === generation.current) setError(err instanceof Error ? err.message : 'Tag not found')
      } finally {
        if (current === generation.current) setLoading(false)
      }
    }

    load()
  }, [name])

  const loadMore = async () => {
    if (!tag) return
    setLoadingMore(true)
    const nextPage = page + 1
    const current = generation.current
    const more = await listUpcoming({ tag: tag.id, page: nextPage })
    if (current !== generation.current) return
    setEvents(prev => [...prev, ...more.items])
    setPage(nextPage)
    setHasMore(nextPage * more.perPage < more.totalItems)
    setLoadingMore(false)
  }

  if (loading) {
    return (
      <div class="tag-page">
        <SkeletonTimeline />
      </div>
    )
  }

  if (error || !tag) {
    return <div class="error">{error || 'Tag not found'}</div>
  }

  return (
    <div class="tag-page">
      <header class="tag-header">
        <h1 style={tag.color ? { color: tag.color } : undefined}>#{tag.name}</h1>
        <p class="tag-count">{total} event{total !== 1 ? 's' : ''}</p>
        <a href={`/feed/tag/${encodeURIComponent(tag.name)}.rss`} class="feed-link" data-umami-event="tag-rss" data-native>RSS Feed</a>
      </header>

      {events.length === 0 ? (
        <p class="no-events">No events with this tag yet.</p>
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
