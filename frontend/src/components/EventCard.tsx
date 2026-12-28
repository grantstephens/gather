import { format } from 'date-fns'
import { Event, eventPath, getImageUrl } from '../lib/pocketbase'
import { tagStyle } from '../lib/color'
import { inSiteZone } from '../lib/siteTime'
import './EventCard.css'

interface Props {
  event: Event
  variant?: 'featured' | 'compact'
  priority?: boolean
}

export function EventCard({ event, variant = 'featured', priority = false }: Props) {
  const startDate = inSiteZone(event.start_datetime)
  const imageUrl = getImageUrl(event, '400x300')

  if (variant === 'compact') {
    return (
      <a href={eventPath(event)} class="event-card event-card--compact" data-umami-event="event-click" data-umami-event-type="compact">
        <div class="event-card-compact-inner">
          <time class="event-card-date">
            {format(startDate, 'EEE, MMM d · h:mm a')}
          </time>
          <h3 class="event-card-title">{event.title}</h3>
          {event.expand?.place && (
            <div class="event-card-place">
              <svg class="icon-pin" width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M12 2C8.13 2 5 5.13 5 9c0 5.25 7 13 7 13s7-7.75 7-13c0-3.87-3.13-7-7-7z"/><circle cx="12" cy="9" r="2.5"/></svg>{event.expand.place.name}
            </div>
          )}
        </div>
        {imageUrl && (
          <div class="event-card-compact-thumb">
            <img
              src={imageUrl}
              srcset={`${getImageUrl(event, '200x150')} 200w, ${imageUrl} 400w`}
              sizes="80px"
              alt={event.title}
              width="80"
              height="60"
              loading="lazy"
            />
          </div>
        )}
      </a>
    )
  }

  // Featured variant (default)
  const cardClass = `event-card event-card--featured${!imageUrl ? ' event-card--no-image' : ''}`

  return (
    <a href={eventPath(event)} class={cardClass} data-umami-event="event-click" data-umami-event-type="featured">
      {imageUrl ? (
        <div class="event-card-thumb">
          <img
            src={imageUrl}
            srcset={`${getImageUrl(event, '200x150')} 200w, ${imageUrl} 400w, ${getImageUrl(event, '800x600')} 800w`}
            sizes="(max-width: 600px) 300px, 400px"
            alt={event.title}
            width="400"
            height="300"
            loading={priority ? 'eager' : 'lazy'}
            fetchpriority={priority ? 'high' : 'auto'}
          />
        </div>
      ) : (
        <div class="event-card-thumb">
          <div class="event-card-thumb-fallback" />
        </div>
      )}
      <div class="event-card-body">
        <time class="event-card-date">
          {format(startDate, 'EEE, MMM d · h:mm a')}
        </time>
        <h3 class="event-card-title">{event.title}</h3>
        {event.expand?.place && (
          <div class="event-card-place">
            <svg class="icon-pin" width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M12 2C8.13 2 5 5.13 5 9c0 5.25 7 13 7 13s7-7.75 7-13c0-3.87-3.13-7-7-7z"/><circle cx="12" cy="9" r="2.5"/></svg>{event.expand.place.name}
          </div>
        )}
        {event.expand?.tags && event.expand.tags.length > 0 && (
          <div class="event-card-tags">
            {event.expand.tags.map(tag => (
              <span
                key={tag.id}
                class="tag"
                style={tagStyle(tag.color)}
              >
                {tag.name}
              </span>
            ))}
          </div>
        )}
      </div>
    </a>
  )
}
