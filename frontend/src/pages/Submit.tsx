import { useState, useEffect, useRef } from 'preact/hooks'
import { route } from 'preact-router'
import { pb, Place, Tag, eventPath, isEditor, saveErrorMessage, Event as EventType } from '../lib/pocketbase'
import { eventTimes } from '../lib/siteTime'
import { usePageTitle } from '../lib/title'
import { PlaceSearch } from '../components/PlaceSearch'
import { TagPicker } from '../components/TagPicker'
import { MarkdownEditor } from '../components/MarkdownEditor'
import { RecurrencePicker } from '../components/RecurrencePicker'
import { ImageDisplayField } from '../components/ImageDisplayField'
import { isFullHeight, type ImageDisplay } from '../lib/imageDisplay'
import './Submit.css'

declare const umami: { track: (event: string, data?: Record<string, unknown>) => void } | undefined

interface Props {
  path?: string
  fullHeightDefault?: boolean
  anonymousEnabled?: boolean
  moderationEnabled?: boolean
}

export function Submit({ fullHeightDefault = false, anonymousEnabled = true, moderationEnabled = true }: Props) {
  usePageTitle('Submit an Event')
  const [title, setTitle] = useState('')
  const [description, setDescription] = useState('')
  const [startDate, setStartDate] = useState('')
  const [startTime, setStartTime] = useState('')
  const [endDate, setEndDate] = useState('')
  const [endTime, setEndTime] = useState('')
  const [place, setPlace] = useState<Place | null>(null)
  const [tags, setTags] = useState<Tag[]>([])
  const [image, setImage] = useState<File | null>(null)
  const [imagePreview, setImagePreview] = useState<string | null>(null)
  const [imageDisplay, setImageDisplay] = useState<ImageDisplay>('')
  const fullHeightImage = isFullHeight(imageDisplay, fullHeightDefault)
  const [email, setEmail] = useState('')
  const [recurrenceRule, setRecurrenceRule] = useState('')
  const [submitting, setSubmitting] = useState(false)
  const [error, setError] = useState<string | null>(null)

  const isLoggedIn = pb.authStore.isValid
  const publishesNow = !moderationEnabled || isEditor()
  const hasStartedForm = useRef(false)

  useEffect(() => {
    typeof umami !== 'undefined' && umami.track('submit-page-view', { logged_in: isLoggedIn })
  }, [])

  const handleTitleFocus = () => {
    if (!hasStartedForm.current) {
      hasStartedForm.current = true
      typeof umami !== 'undefined' && umami.track('submit-form-started', { logged_in: isLoggedIn })
    }
  }

  const handleImageChange = (e: Event) => {
    const file = (e.target as HTMLInputElement).files?.[0]
    if (file) {
      setImage(file)
      const reader = new FileReader()
      reader.onload = () => setImagePreview(reader.result as string)
      reader.readAsDataURL(file)
      typeof umami !== 'undefined' && umami.track('submit-image-added')
    }
  }

  const removeImage = () => {
    setImage(null)
    setImagePreview(null)
  }

  const handleSubmit = async (e: Event) => {
    e.preventDefault()
    setError(null)

    const trackValidationError = (reason: string) => {
      typeof umami !== 'undefined' && umami.track('submit-validation-error', { reason, logged_in: isLoggedIn })
    }

    // Validation
    if (!title.trim()) {
      setError('Title is required')
      trackValidationError('no_title')
      return
    }
    if (!startDate || !startTime) {
      setError('Start date and time are required')
      trackValidationError('no_start_datetime')
      return
    }
    if (!isLoggedIn && !email.trim()) {
      setError('Email is required for anonymous submissions')
      trackValidationError('no_email_anon')
      return
    }
    if (!place) {
      setError('Location is required')
      trackValidationError('no_location')
      return
    }

    const times = eventTimes({ startDate, startTime, endDate, endTime })
    if ('error' in times) {
      setError(times.error)
      trackValidationError('bad_end_datetime')
      return
    }

    setSubmitting(true)

    try {
      const formData = new FormData()
      formData.append('title', title.trim())
      formData.append('description', description.trim())
      formData.append('start_datetime', times.start)

      if (times.end) {
        formData.append('end_datetime', times.end)
      }

      if (place) {
        formData.append('place', place.id)
      }

      tags.forEach((t) => formData.append('tags', t.id))

      if (image) {
        formData.append('image', image)
        if (imageDisplay) formData.append('image_display', imageDisplay)
      }

      if (recurrenceRule) {
        formData.append('recurrence_rule', recurrenceRule)
      }

      if (!isLoggedIn && email) {
        formData.append('author_email', email.trim())
      }

      // Set status based on auth state
      formData.append('status', isLoggedIn ? 'published' : 'pending')

      // If logged in, set author
      if (isLoggedIn) {
        formData.append('author', pb.authStore.model?.id ?? '')
      }

      const created = await pb.collection('events').create(formData)
      // the server holds a member's event for review when moderation is on
      if (isLoggedIn && created.status !== 'pending') {
        route(eventPath(created as unknown as EventType))
      } else {
        route('/submitted')
      }
    } catch (err) {
      console.error('Failed to create event:', err)
      setError(saveErrorMessage(err, 'Failed to create event'))
      typeof umami !== 'undefined' && umami.track('submit-server-error', { logged_in: isLoggedIn })
    } finally {
      setSubmitting(false)
    }
  }

  if (!isLoggedIn && !anonymousEnabled) {
    return (
      <div class="submit-page">
        <h1>Submit an Event</h1>
        <div class="submit-notice">
          Event submissions are limited to logged-in users. <a href="/login" data-umami-event="submit-login-cta">Log in</a> to submit an event.
        </div>
      </div>
    )
  }

  return (
    <div class="submit-page">
      <h1>Submit an Event</h1>

      {!isLoggedIn && (
        <div class="submit-notice">
          {moderationEnabled ? (
            <>
              You are submitting anonymously. Your event will be reviewed before being published.{' '}
              <a href="/login" data-umami-event="submit-login-cta">Log in</a> to submit under your account.
            </>
          ) : (
            'You are submitting anonymously. Your event will be published straight away.'
          )}
        </div>
      )}

      {error && <div class="submit-error">{error}</div>}

      <form class="submit-form" onSubmit={handleSubmit}>
        <div class="form-group">
          <label for="title">Event Title *</label>
          <input
            type="text"
            id="title"
            value={title}
            onInput={(e) => setTitle((e.target as HTMLInputElement).value)}
            onFocus={handleTitleFocus}
            placeholder="What's happening?"
            required
          />
        </div>

        <div class="form-group">
          <label>Description</label>
          <MarkdownEditor
            value={description}
            onChange={setDescription}
            placeholder="Tell people more about your event..."
          />
        </div>

        <div class="form-row">
          <div class="form-group">
            <label for="startDate">Start Date *</label>
            <input
              type="date"
              id="startDate"
              value={startDate}
              onInput={(e) => setStartDate((e.target as HTMLInputElement).value)}
              required
            />
          </div>
          <div class="form-group">
            <label for="startTime">Start Time *</label>
            <input
              type="time"
              id="startTime"
              value={startTime}
              onInput={(e) => setStartTime((e.target as HTMLInputElement).value)}
              required
            />
          </div>
        </div>

        <div class="form-row">
          <div class="form-group">
            <label for="endDate">End Date</label>
            <input
              type="date"
              id="endDate"
              value={endDate}
              onInput={(e) => setEndDate((e.target as HTMLInputElement).value)}
            />
          </div>
          <div class="form-group">
            <label for="endTime">End Time</label>
            <input
              type="time"
              id="endTime"
              value={endTime}
              onInput={(e) => setEndTime((e.target as HTMLInputElement).value)}
            />
          </div>
        </div>

        <div class="form-group">
          <label>Repeat</label>
          <RecurrencePicker
            value={recurrenceRule}
            onChange={setRecurrenceRule}
            startDate={startDate}
          />
        </div>

        <div class="form-group">
          <label>Location</label>
          <PlaceSearch value={place} onChange={setPlace} />
        </div>

        <div class="form-group">
          <label>Tags</label>
          <TagPicker value={tags} onChange={setTags} />
        </div>

        <div class="form-group">
          <label>Event Image</label>
          {imagePreview ? (
            <div class={`image-preview${fullHeightImage ? ' image-preview--full' : ''}`}>
              <img src={imagePreview} alt="Preview" />
              <button type="button" class="image-remove" onClick={removeImage}>
                Remove
              </button>
            </div>
          ) : (
            <div class="image-upload">
              <input
                type="file"
                id="image"
                accept="image/*"
                onChange={handleImageChange}
              />
              <label for="image" class="image-upload-label">
                <span>Choose an image</span>
                <span class="image-upload-hint">Images auto-converted to WebP (max 20MB and 50 megapixels, no animated GIFs)</span>
              </label>
            </div>
          )}
        </div>

        {imagePreview && (
          <ImageDisplayField value={imageDisplay} onChange={setImageDisplay} siteDefaultFull={fullHeightDefault} />
        )}

        {!isLoggedIn && (
          <div class="form-group">
            <label for="email">Your Email *</label>
            <input
              type="email"
              id="email"
              value={email}
              onInput={(e) => setEmail((e.target as HTMLInputElement).value)}
              placeholder="We'll notify you when your event is approved"
              required
            />
            <p class="form-hint">Your email won't be displayed publicly.</p>
          </div>
        )}

        <div class="form-actions">
          <button type="submit" class="btn btn-primary btn-large" disabled={submitting} data-umami-event="event-submit">
            {submitting ? 'Submitting...' : publishesNow ? 'Publish Event' : 'Submit for Review'}
          </button>
        </div>
      </form>
    </div>
  )
}
