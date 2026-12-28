import { useEffect, useState, useRef } from 'preact/hooks'
import { marked } from 'marked'
import { pb, Event, Tag, PicksRecord } from '../lib/pocketbase'
import { addDays, monthEnd, siteDate, siteTime, weekendOf } from '../lib/siteTime'
import { usePageTitle } from '../lib/title'
import { MiniCalendar } from '../components/MiniCalendar'
import type { WeekStart } from '../lib/week'
import { NewsletterSignup } from '../components/NewsletterSignup'
import { MOBILE_SIGNUP_AFTER } from '../lib/newsletter'
import { tagStyle } from '../lib/color'
import { EventTimeline } from '../components/EventTimeline'
import { SkeletonTimeline } from '../components/Skeleton'
import './Home.css'

const PAGE_SIZE = 20

interface Props {
  path?: string
  weekStartsOn?: WeekStart
  showPicks?: boolean
}

export function Home({ weekStartsOn, showPicks = false }: Props) { // showPicks false until settings load, so an instance that hides picks never flashes the teaser.
  usePageTitle('')
  const [events, setEvents] = useState<Event[]>([])
  const [tags, setTags] = useState<Tag[]>([])
  const [tagCounts, setTagCounts] = useState<Record<string, number>>({})
  const [eventDates, setEventDates] = useState<Map<string, string[]>>(new Map())
  const [loading, setLoading] = useState(true)
  const [loadingMore, setLoadingMore] = useState(false)
  const [hasMore, setHasMore] = useState(true)
  const [error, setError] = useState<string | null>(null)
  const [selectedDate, setSelectedDate] = useState<string | null>(null)
  const [selectedTags, setSelectedTags] = useState<Set<string>>(new Set())
  const [mobilePanel, setMobilePanel] = useState<'calendar' | 'tags' | 'towns' | null>(null)
  const [towns, setTowns] = useState<{ city: string; event_count: number }[]>([])
  const [selectedTown, setSelectedTown] = useState<string | null>(null)
  const pageRef = useRef(1)
  const loadingMoreRef = useRef(false)
  const sentinelRef = useRef<HTMLDivElement>(null)
  const today = siteDate()
  const [calendarMonth, setCalendarMonth] = useState(today.slice(0, 7))
  // Bumped when the filters change, so late replies for the old ones are dropped.
  const generation = useRef(0)
  const [currentPicks, setCurrentPicks] = useState<PicksRecord | null>(null)
  const [nextPicks, setNextPicks] = useState<PicksRecord | null>(null)
  // Reset all filters when the brand/logo link is clicked
  useEffect(() => {
    const reset = () => {
      setSelectedDate(null)
      setSelectedTown(null)
      setSelectedTags(new Set())
      setMobilePanel(null)
    }
    window.addEventListener('gather:reset-filters', reset)
    return () => window.removeEventListener('gather:reset-filters', reset)
  }, [])

  // Serialise selectedTags for use as a dependency key (Sets aren't comparable)
  const selectedTagsKey = [...selectedTags].sort().join(',')

  // Dates + tag colors for the month on show. It asks the listing's own endpoint,
  // so every date of a series gets a dot and the tag filter matches the list's.
  useEffect(() => {
    let stale = false
    const first = `${calendarMonth}-01`
    const last = monthEnd(calendarMonth)

    async function load() {
      const dateColors = new Map<string, string[]>()
      const params = new URLSearchParams({
        start: first > today ? first : today,
        end: last,
        pageSize: '100',
      })
      if (selectedTagsKey) params.set('tags', selectedTagsKey)
      // a few pages at most: a dot only says that a day has something on
      for (let page = 1; page <= 5 && last >= today; page++) {
        params.set('page', String(page))
        const resp = await fetch(`/api/events/expanded?${params}`)
        if (!resp.ok) return
        const data: { items: Event[]; totalItems: number; perPage: number } = await resp.json()
        for (const event of data.items) {
          const date = siteDate(event.start_datetime)
          const colors = dateColors.get(date) ?? []
          dateColors.set(date, colors)
          // fall back to empty string (→ default CSS color) if untagged
          const eventColors = event.expand?.tags?.map(t => t.color).filter((c): c is string => !!c) ?? []
          for (const color of eventColors.length ? eventColors : ['']) {
            if (!colors.includes(color)) colors.push(color)
          }
        }
        if (page * data.perPage >= data.totalItems) break
      }
      if (!stale) setEventDates(dateColors)
    }

    load().catch(() => {})
    return () => { stale = true }
  }, [calendarMonth, selectedTagsKey])

  // Fetch sidebar metadata in parallel: tags, tag counts, town counts
  useEffect(() => {
    Promise.all([
      pb.collection('tags').getFullList<Tag>(),
      pb.collection('tag_counts').getFullList<{ tag_id: string; event_count: number }>(),
      pb.collection('town_counts').getFullList<{ city: string; event_count: number }>(),
    ]).then(([tagList, tagCountRows, townRows]) => {
      setTags(tagList)
      const counts: Record<string, number> = {}
      tagCountRows.forEach(r => { counts[r.tag_id] = r.event_count })
      setTagCounts(counts)
      setTowns(townRows)
    }).catch(() => {})
  }, [])

  useEffect(() => {
    const { friday, sunday } = weekendOf(today)

    // Show current weekend picks until Sunday 17:00.
    // start_date is stored with a midnight time, so the end is the day after.
    if (today !== sunday || siteTime() < '17:00') {
      pb.collection('picks').getList<PicksRecord>(1, 1, {
        filter: `hidden = false && start_date >= "${friday}" && start_date < "${addDays(sunday, 1)}"`,
        sort: 'start_date',
        fields: 'id,title,slug,blurb',
        '$autoCancel': false,
      }).then(result => {
        setCurrentPicks(result.items[0] ?? null)
      }).catch(() => {})
    }

    // Peek at next weekend
    pb.collection('picks').getList<PicksRecord>(1, 1, {
      filter: `hidden = false && start_date >= "${addDays(friday, 7)}" && start_date < "${addDays(sunday, 8)}"`,
      sort: 'start_date',
      fields: 'id,slug',
      '$autoCancel': false,
    }).then(result => {
      setNextPicks(result.items[0] ?? null)
    }).catch(() => {})
  }, [])

  // Resolves to whether there are more pages, or null if the filters changed meanwhile.
  const fetchPage = async (page: number, date: string | null, town: string | null, tagIds: Set<string>): Promise<boolean | null> => {
    const current = generation.current
    const params = new URLSearchParams()
    params.set('page', String(page))
    params.set('pageSize', String(PAGE_SIZE))
    if (date) {
      params.set('start', date)
      params.set('end', date)
    } else {
      params.set('start', today)
    }
    if (town) {
      params.set('town', town)
    }
    if (tagIds.size > 0) {
      params.set('tags', [...tagIds].join(','))
    }
    const resp = await fetch(`/api/events/expanded?${params}`)
    if (!resp.ok) throw new Error(`Failed to load events: ${resp.status}`)
    const data: { items: Event[]; totalItems: number; page: number; perPage: number } = await resp.json()
    if (current !== generation.current) return null
    setEvents(prev => page === 1 ? data.items : [...prev, ...data.items])
    return page * PAGE_SIZE < data.totalItems
  }

  // Reset and load page 1 whenever any filter changes
  useEffect(() => {
    const current = ++generation.current
    pageRef.current = 1
    setLoading(true)
    setError(null)
    fetchPage(1, selectedDate, selectedTown, selectedTags)
      .then(more => { if (more !== null) setHasMore(more) })
      .catch(err => { if (current === generation.current) setError(err instanceof Error ? err.message : 'Failed to load events') })
      .finally(() => { if (current === generation.current) setLoading(false) })
  }, [selectedDate, selectedTown, selectedTagsKey])

  // Realtime SSE subscription — refetch page 1 on any published-events change
  useEffect(() => {
    let active = true
    pb.collection('events').subscribe('*', () => {
      if (!active) return
      // Refetches page 1 only — users who have scrolled deep will be reset to
      // the first page on the next realtime event. Acceptable for a calendar.
      fetchPage(1, selectedDate, selectedTown, selectedTags)
        .then(more => { if (active && more !== null) { pageRef.current = 1; setHasMore(more) } })
        .catch(() => {})
    }, { filter: "status = 'published'" }).catch(console.error)
    return () => {
      active = false
      pb.collection('events').unsubscribe('*')
    }
  }, [selectedDate, selectedTown, selectedTagsKey])

  // Infinite scroll
  useEffect(() => {
    const sentinel = sentinelRef.current
    if (!sentinel || !hasMore) return

    const observer = new IntersectionObserver(async (entries) => {
      if (!entries[0].isIntersecting || loadingMoreRef.current) return
      loadingMoreRef.current = true
      setLoadingMore(true)
      const nextPage = pageRef.current + 1
      try {
        const more = await fetchPage(nextPage, selectedDate, selectedTown, selectedTags)
        if (more !== null) {
          pageRef.current = nextPage
          setHasMore(more)
        }
      } finally {
        loadingMoreRef.current = false
        setLoadingMore(false)
      }
    }, { rootMargin: '300px' })

    observer.observe(sentinel)
    return () => observer.disconnect()
  }, [hasMore, selectedDate, selectedTown, selectedTagsKey, loading])

  const handleDateSelect = (date: string) => {
    setSelectedDate(prev => prev === date ? null : date)
  }

  const handleTagToggle = (tagId: string) => {
    setSelectedTags(prev => {
      const next = new Set(prev)
      if (next.has(tagId)) next.delete(tagId)
      else next.add(tagId)
      return next
    })
  }

  const formatSelectedDate = (dateStr: string) => {
    const date = new Date(dateStr + 'T00:00:00')
    return date.toLocaleDateString('en-US', { weekday: 'long', month: 'long', day: 'numeric' })
  }

  const handleTownSelect = (town: string) => {
    setSelectedTown(prev => prev === town ? null : town)
  }

  const togglePanel = (panel: 'calendar' | 'tags' | 'towns') => {
    setMobilePanel(prev => prev === panel ? null : panel)
  }

  const hasActiveFilters = selectedDate || selectedTown || selectedTags.size > 0

  const sidebarContent = (
    <aside class="home-sidebar">
      <div class="sidebar-section">
        <div class="sidebar-section-title">Browse by date</div>
        <MiniCalendar
          weekStartsOn={weekStartsOn}
          month={calendarMonth}
          onMonthChange={setCalendarMonth}
          today={today}
          eventDates={eventDates}
          selectedDate={selectedDate ?? undefined}
          onDateSelect={handleDateSelect}
        />
      </div>
      <NewsletterSignup />
      <div class="sidebar-section">
        <div class="sidebar-section-title">Browse by tag</div>
        <div class="tag-cloud">
          {[...tags]
            .sort((a, b) => (tagCounts[b.id] ?? 0) - (tagCounts[a.id] ?? 0))
            .map(tag => (
              <button
                key={tag.id}
                class={`tag${selectedTags.has(tag.id) ? ' tag--selected' : ''}`}
                style={tagStyle(tag.color)}
                onClick={() => handleTagToggle(tag.id)}
                data-umami-event="home-tag-click"
              >
                {tag.name}{tagCounts[tag.id] ? ` (${tagCounts[tag.id]})` : ''}
              </button>
            ))}
        </div>
      </div>
      {towns.length > 0 && (
        <div class="sidebar-section">
          <div class="sidebar-section-title">Browse by location</div>
          <div class="town-cloud">
            {towns.map(town => (
              <button
                key={town.city}
                class={`town ${selectedTown === town.city ? 'active' : ''}`}
                onClick={() => handleTownSelect(town.city)}
              >
                {town.city} ({town.event_count})
              </button>
            ))}
          </div>
        </div>
      )}
    </aside>
  )

  const mobileFilterBar = (
    <div class="mobile-filter-bar">
      <button
        class={`mobile-filter-btn ${mobilePanel === 'calendar' ? 'active' : ''}`}
        onClick={() => togglePanel('calendar')}
      >
        <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
          <rect x="3" y="4" width="18" height="18" rx="2" ry="2" />
          <line x1="16" y1="2" x2="16" y2="6" />
          <line x1="8" y1="2" x2="8" y2="6" />
          <line x1="3" y1="10" x2="21" y2="10" />
        </svg>
        Dates
      </button>
      <button
        class={`mobile-filter-btn ${mobilePanel === 'tags' ? 'active' : ''}`}
        onClick={() => togglePanel('tags')}
      >
        <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
          <path d="M20.59 13.41l-7.17 7.17a2 2 0 01-2.83 0L2 12V2h10l8.59 8.59a2 2 0 010 2.82z" />
          <line x1="7" y1="7" x2="7.01" y2="7" />
        </svg>
        Tags
      </button>
      <button
        class={`mobile-filter-btn ${mobilePanel === 'towns' ? 'active' : ''}`}
        onClick={() => togglePanel('towns')}
      >
        <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
          <path d="M12 2C8.13 2 5 5.13 5 9c0 5.25 7 13 7 13s7-7.75 7-13c0-3.87-3.13-7-7-7z"/>
          <circle cx="12" cy="9" r="2.5"/>
        </svg>
        Locations
      </button>
    </div>
  )

  if (loading) return (
    <div class="home">
      <div class="home-main">
        {mobileFilterBar}
        <SkeletonTimeline />
      </div>
      {sidebarContent}
    </div>
  )
  if (error) return <div class="error">{error}</div>

  return (
    <div class="home">
      <div class="home-main">
        {mobileFilterBar}
        {showPicks && currentPicks && (
          <div class="picks-teaser">
            <div class="picks-teaser-label">Editor's Picks</div>
            <h2 class="picks-teaser-title">
              <a href={`/picks/${currentPicks.slug}`}>{currentPicks.title}</a>
            </h2>
            {currentPicks.blurb && (
              <p class="picks-teaser-blurb">
                {(() => {
                  const html = (marked.parse(currentPicks.blurb) as string).replace(/<[^>]*>/g, '');
                  const txt = document.createElement('textarea');
                  txt.innerHTML = html;
                  return txt.value.slice(0, 200);
                })()}
              </p>
            )}
            <a href="/picks" class="picks-teaser-link">See all picks →</a>
          </div>
        )}
        {showPicks && nextPicks && (
          <p class="picks-next-teaser">
            <a href={`/picks/${nextPicks.slug}`}>Take a peek at next weekend →</a>
          </p>
        )}
        <div class="events-header">
          <h2>
            {selectedDate && selectedTown
              ? `${formatSelectedDate(selectedDate)} in ${selectedTown}`
              : selectedDate
                ? formatSelectedDate(selectedDate)
                : selectedTown
                  ? `Events in ${selectedTown}`
                  : 'Upcoming Events'}
          </h2>
          {hasActiveFilters && (
            <div class="active-filters">
              {selectedDate && (
                <button class="clear-filter" onClick={() => setSelectedDate(null)}>
                  Clear date
                </button>
              )}
              {selectedTown && (
                <button class="clear-filter" onClick={() => setSelectedTown(null)}>
                  Clear location
                </button>
              )}
              {selectedTags.size > 0 && (
                <button class="clear-filter" onClick={() => setSelectedTags(new Set())}>
                  Clear tags
                </button>
              )}
            </div>
          )}
        </div>
        {selectedTags.size > 0 && (
          <div class="filter-chips">
            {tags.filter(t => selectedTags.has(t.id)).map(tag => (
              <button
                key={tag.id}
                class="filter-chip"
                style={tagStyle(tag.color)}
                onClick={() => handleTagToggle(tag.id)}
              >
                {tag.name}
                <span class="filter-chip-x">&times;</span>
              </button>
            ))}
          </div>
        )}
        {events.length === 0 ? (
          <p class="no-events">
            {hasActiveFilters ? 'No events matching your filters' : 'No upcoming events'}
          </p>
        ) : (
          <EventTimeline
            events={events}
            // The sidebar is hidden below 900px, so phones get the signup inside the
            // list, after the first few events (not above them: too eager).
            inlineSlot={{ afterEvents: MOBILE_SIGNUP_AFTER, node: <div class="newsletter-mobile"><NewsletterSignup /></div> }}
          />
        )}
        <div ref={sentinelRef} />
        {loadingMore && <p class="loading-more">Loading more events...</p>}
      </div>
      {sidebarContent}

      {/* Mobile filter bar + panels */}
      {mobilePanel && (
        <div class="mobile-panel-backdrop" onClick={() => setMobilePanel(null)} />
      )}
      <div class={`mobile-panel ${mobilePanel === 'calendar' ? 'open' : ''}`}>
        <MiniCalendar
          weekStartsOn={weekStartsOn}
          month={calendarMonth}
          onMonthChange={setCalendarMonth}
          today={today}
          eventDates={eventDates}
          selectedDate={selectedDate ?? undefined}
          onDateSelect={(date) => { handleDateSelect(date); setMobilePanel(null) }}
        />
      </div>
      <div class={`mobile-panel mobile-panel-tags ${mobilePanel === 'tags' ? 'open' : ''}`}>
        <div class="tag-cloud">
          {[...tags]
            .sort((a, b) => (tagCounts[b.id] ?? 0) - (tagCounts[a.id] ?? 0))
            .map(tag => (
              <button
                key={tag.id}
                class={`tag${selectedTags.has(tag.id) ? ' tag--selected' : ''}`}
                style={tagStyle(tag.color)}
                onClick={() => handleTagToggle(tag.id)}
                data-umami-event="home-tag-click"
              >
                {tag.name}{tagCounts[tag.id] ? ` (${tagCounts[tag.id]})` : ''}
              </button>
            ))}
        </div>
      </div>
      <div class={`mobile-panel mobile-panel-towns ${mobilePanel === 'towns' ? 'open' : ''}`}>
        <div class="town-cloud">
          {towns.map(town => (
            <button
              key={town.city}
              class={`town ${selectedTown === town.city ? 'active' : ''}`}
              onClick={() => { handleTownSelect(town.city); setMobilePanel(null) }}
            >
              {town.city} ({town.event_count})
            </button>
          ))}
        </div>
      </div>
    </div>
  )
}
