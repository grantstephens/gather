import { useEffect, useState } from 'preact/hooks'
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

  useEffect(() => {
    if (!name) return

    async function load() {
      try {
        const tagRecord = await pb.collection('tags').getFirstListItem<TagType>(
          pb.filter('name = {:name}', { name })
        )
        setTag(tagRecord)

        const upcoming = await listUpcoming({ tag: tagRecord.id, page: 1 })
        setEvents(upcoming.items)
        setTotal(upcoming.totalItems)
        setPage(1)
        setHasMore(upcoming.items.length < upcoming.totalItems)
      } catch (err) {
        setError(err instanceof Error ? err.message : 'Tag not found')
      } finally {
        setLoading(false)
      }
    }

    load()
  }, [name])

  const loadMore = async () => {
    if (!tag) return
    setLoadingMore(true)
    const nextPage = page + 1
    const more = await listUpcoming({ tag: tag.id, page: nextPage })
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
        <a href={`/feed/tag/${tag.name}.rss`} class="feed-link" data-umami-event="tag-rss">RSS Feed</a>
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
