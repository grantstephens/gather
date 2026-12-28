import { useEffect, useState } from 'preact/hooks'
import { NewsletterBand } from '../components/NewsletterSignup'
import { renderMarkdown } from '../lib/markdown'
import { withNextDates } from '../lib/picks'
import { siteDate, weekendOf } from '../lib/siteTime'
import { usePageTitle } from '../lib/title'
import { pb, findOccurrence, PicksRecord, Event } from '../lib/pocketbase'
import { EventCard } from '../components/EventCard'
import './Picks.css'

interface Props {
  path?: string
}

function sortedEvents(events: Event[]): Event[] {
  return [...events].sort((a, b) =>
    new Date(a.start_datetime).getTime() - new Date(b.start_datetime).getTime()
  )
}

export function Picks(_props: Props) {
  const [posts, setPosts] = useState<PicksRecord[]>([])
  const [loading, setLoading] = useState(true)

  usePageTitle('Picks')
  const weekend = weekendOf(siteDate())

  useEffect(() => {
    // From Friday, so this weekend's post stays up through the weekend
    pb.collection('picks').getFullList<PicksRecord>({
      filter: `hidden = false && start_date >= "${weekend.friday}"`,
      sort: 'start_date',
      expand: 'events,events.place,events.tags',
      '$autoCancel': false,
    }).then(async records => {
      setPosts(await Promise.all(records.map(async post =>
        post.expand?.events
          ? { ...post, expand: { events: await withNextDates(post.expand.events, findOccurrence) } }
          : post
      )))
    }).catch(() => {}).finally(() => setLoading(false))
  }, [])

  if (loading) return <div class="loading">Loading...</div>

  return (
    <div class="picks-page">
      <h1>Picks</h1>
      {posts.length === 0 ? (
        <p class="no-events">No picks yet.</p>
      ) : (
        <div class="picks-list">
          {posts.map(post => {
            // start_date is a calendar date; its time part is always midnight
            const day = post.start_date?.slice(0, 10) ?? ''
            const current = day >= weekend.friday && day <= weekend.sunday
            return (
              <article key={post.id} class={`picks-item${current ? ' picks-item--current' : ''}`}>
                <header class="picks-item-header">
                  {current && <span class="picks-badge">This Weekend</span>}
                  <h2><a href={`/picks/${post.slug}`} data-umami-event="picks-post-click" data-umami-event-slug={post.slug}>{post.title}</a></h2>
                  {post.blurb && (
                    <div
                      class="picks-item-blurb"
                      dangerouslySetInnerHTML={{
                        __html: renderMarkdown(post.blurb)
                      }}
                    />
                  )}
                </header>
                {post.expand?.events && post.expand.events.length > 0 && (
                  <div class="picks-item-events">
                    {sortedEvents(post.expand!.events!).map(event => (
                      <EventCard key={event.id} event={event} variant="compact" />
                    ))}
                  </div>
                )}
              </article>
            )
          })}
        </div>
      )}
      <NewsletterBand />
    </div>
  )
}
