import { useState, useEffect } from 'preact/hooks'
import { pb } from '../lib/pocketbase'
import type { Settings } from '../lib/pocketbase'
import { NewsletterAdminPanel, useNewsletterAdmin } from './NewsletterAdminPanel'
import { DAY_NAMES } from '../lib/newsletter'
import { WEEK_DAYS, type WeekStart } from '../lib/week'
import './SettingsForm.css'

interface FormData {
  instance_name: string
  subtitle: string
  instance_description: string
  favicon: File | null
  anonymous_submissions_enabled: boolean
  moderation_enabled: boolean
  week_start: WeekStart
  full_height_images_enabled: boolean
  custom_css: string
  custom_head: string
  ap_enabled: boolean
  ap_event_lead_days: number
  umami_src: string
  umami_website_id: string
  umami_host_url: string
  newsletter_enabled: boolean
  newsletter_send_day: number
  newsletter_send_time: string
  newsletter_footer: string
  weekend_picks_enabled: boolean
}

export function SettingsForm() {
  const [settings, setSettings] = useState<Settings | null>(null)
  const [formData, setFormData] = useState<FormData>({
    instance_name: 'Gather',
    subtitle: '',
    instance_description: '',
    favicon: null,
    anonymous_submissions_enabled: true,
    moderation_enabled: true,
    week_start: 'sunday',
    full_height_images_enabled: false,
    custom_css: '',
    custom_head: '',
    ap_enabled: false,
    ap_event_lead_days: 3,
    umami_src: '',
    umami_website_id: '',
    umami_host_url: '',
    newsletter_enabled: false,
    newsletter_send_day: 4,
    newsletter_send_time: '',
    newsletter_footer: '',
    weekend_picks_enabled: true
  })
  const [loading, setLoading] = useState(true)
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [success, setSuccess] = useState(false)
  // Saving the defaults then would add a second settings record
  const [loadFailed, setLoadFailed] = useState(false)
  const newsletter = useNewsletterAdmin()

  useEffect(() => {
    async function loadSettings() {
      try {
        const record = await pb.collection('settings').getFirstListItem<Settings>('')
        setSettings(record)
        setFormData({
          instance_name: record.instance_name || 'Gather',
          subtitle: record.subtitle || '',
          instance_description: record.instance_description || '',
          favicon: null,
          anonymous_submissions_enabled: record.anonymous_submissions_enabled ?? true,
          moderation_enabled: record.moderation_enabled ?? true,
          week_start: record.week_start || 'sunday',
          full_height_images_enabled: record.full_height_images_enabled ?? false,
          custom_css: record.custom_css || '',
          custom_head: record.custom_head || '',
          ap_enabled: record.ap_enabled ?? false,
          ap_event_lead_days: record.ap_event_lead_days ?? 3,
          umami_src: record.umami_src || '',
          umami_website_id: record.umami_website_id || '',
          umami_host_url: record.umami_host_url || '',
          newsletter_enabled: record.newsletter_enabled ?? false,
          newsletter_send_day: record.newsletter_send_day ?? 4,
          newsletter_send_time: record.newsletter_send_time || '',
          newsletter_footer: record.newsletter_footer || '',
          weekend_picks_enabled: record.weekend_picks_enabled ?? true
        })
      } catch (err: any) {
        if (err.status === 404) {
          // No settings record exists, use defaults (already set)
          setSettings(null)
        } else {
          setError('Failed to load settings. Reload the page to try again.')
          setLoadFailed(true)
        }
      } finally {
        setLoading(false)
      }
    }
    loadSettings()
  }, [])

  function handleLogoChange(e: Event) {
    const file = (e.target as HTMLInputElement).files?.[0]
    if (!file) return

    const validTypes = ['image/png', 'image/jpeg', 'image/svg+xml', 'image/webp', 'image/gif']
    if (!validTypes.includes(file.type)) {
      setError('Favicon must be an image (PNG, JPG, SVG, WebP, GIF). Raster images auto-convert to WebP.')
      return
    }

    if (file.size > 2 * 1024 * 1024) {
      setError('Favicon must be under 2MB')
      return
    }

    setFormData({ ...formData, favicon: file })
    setError(null)
  }

  async function handleLogoRemove() {
    if (!settings?.id) return

    try {
      const data = new FormData()
      data.append('favicon', '')

      const result = await pb.collection('settings').update<Settings>(settings.id, data)
      setSettings(result)
      setFormData({ ...formData, favicon: null })
    } catch (err: any) {
      setError('Failed to remove favicon')
    }
  }

  function handleCancel() {
    if (settings) {
      setFormData({
        instance_name: settings.instance_name || 'Gather',
        subtitle: settings.subtitle || '',
        instance_description: settings.instance_description || '',
        favicon: null,
        anonymous_submissions_enabled: settings.anonymous_submissions_enabled ?? true,
        moderation_enabled: settings.moderation_enabled ?? true,
        week_start: settings.week_start || 'sunday',
        full_height_images_enabled: settings.full_height_images_enabled ?? false,
        custom_css: settings.custom_css || '',
          custom_head: settings.custom_head || '',
        ap_enabled: settings.ap_enabled ?? false,
        ap_event_lead_days: settings.ap_event_lead_days ?? 3,
        umami_src: settings.umami_src || '',
        umami_website_id: settings.umami_website_id || '',
        umami_host_url: settings.umami_host_url || '',
        newsletter_enabled: settings.newsletter_enabled ?? false,
        newsletter_send_day: settings.newsletter_send_day ?? 4,
        newsletter_send_time: settings.newsletter_send_time || '',
        newsletter_footer: settings.newsletter_footer || '',
        weekend_picks_enabled: settings.weekend_picks_enabled ?? true
      })
    }
    setError(null)
  }

  async function handleSubmit(e: Event) {
    e.preventDefault()
    setSaving(true)
    setError(null)

    try {
      const data = new FormData()
      data.append('instance_name', formData.instance_name)
      data.append('subtitle', formData.subtitle)
      data.append('instance_description', formData.instance_description)
      data.append('anonymous_submissions_enabled', formData.anonymous_submissions_enabled.toString())
      data.append('moderation_enabled', formData.moderation_enabled.toString())
      data.append('week_start', formData.week_start)
      data.append('full_height_images_enabled', formData.full_height_images_enabled.toString())
      data.append('custom_css', formData.custom_css)
      data.append('custom_head', formData.custom_head)
      data.append('ap_enabled', formData.ap_enabled.toString())
      data.append('ap_event_lead_days', String(formData.ap_event_lead_days))
      data.append('umami_src', formData.umami_src)
      data.append('umami_website_id', formData.umami_website_id)
      data.append('umami_host_url', formData.umami_host_url)
      data.append('newsletter_enabled', formData.newsletter_enabled.toString())
      data.append('newsletter_send_day', formData.newsletter_send_day.toString())
      data.append('newsletter_send_time', formData.newsletter_send_time)
      data.append('newsletter_footer', formData.newsletter_footer)
      data.append('weekend_picks_enabled', formData.weekend_picks_enabled.toString())

      if (formData.favicon) {
        data.append('favicon', formData.favicon)
      }

      let result
      if (settings?.id) {
        result = await pb.collection('settings').update<Settings>(settings.id, data)
      } else {
        result = await pb.collection('settings').create<Settings>(data)
      }

      setSettings(result)
      setFormData({ ...formData, favicon: null })
      setSuccess(true)
      newsletter.reload()
      setTimeout(() => setSuccess(false), 3000)
    } catch (err: any) {
      setError('Failed to save settings. Please try again.')
    } finally {
      setSaving(false)
    }
  }

  if (loading) {
    return <div class="loading">Loading settings...</div>
  }

  return (
    <div class="settings-form">
      {error && <div class="error">{error}</div>}
      {success && <div class="success">Settings saved successfully</div>}

      <form onSubmit={handleSubmit}>
        {/* Branding Section */}
        <section class="settings-section">
          <h2>Branding</h2>

          <div class="form-group">
            <label for="instance_name">Site Name</label>
            <input
              type="text"
              id="instance_name"
              value={formData.instance_name}
              onInput={(e) => setFormData({ ...formData, instance_name: (e.target as HTMLInputElement).value })}
              required
              disabled={saving}
            />
          </div>

          <div class="form-group">
            <label for="subtitle">Subtitle</label>
            <input
              type="text"
              id="subtitle"
              value={formData.subtitle}
              onInput={(e) => setFormData({ ...formData, subtitle: (e.target as HTMLInputElement).value })}
              disabled={saving}
              maxLength={60}
              placeholder="e.g. Community events calendar"
            />
            <small class="field-hint">Short phrase shown below the site name in the header (3–5 words).</small>
          </div>

          <div class="form-group">
            <label for="instance_description">SEO Description</label>
            <textarea
              id="instance_description"
              value={formData.instance_description}
              onInput={(e) => setFormData({ ...formData, instance_description: (e.target as HTMLTextAreaElement).value })}
              disabled={saving}
              rows={2}
              placeholder="e.g. Discover community events happening in Perthshire — workshops, markets, festivals and more."
            />
            <small class="field-hint">Used in search results, social previews, and RSS feeds. Can be longer than the subtitle.</small>
          </div>

          <div class="form-group">
            <label>Favicon</label>
            {settings?.favicon && (
              <div class="favicon-preview">
                <img
                  src={pb.files.getURL(settings, settings.favicon, { thumb: '100x100' })}
                  alt="Current favicon"
                />
              </div>
            )}
            <input
              type="file"
              id="favicon"
              accept="image/*"
              onChange={handleLogoChange}
              disabled={saving}
            />
            <small class="field-hint">Square images work best (e.g. 400×400px). Automatically resized to 400px and converted to WebP.</small>
            {settings?.favicon && (
              <button
                type="button"
                onClick={handleLogoRemove}
                disabled={saving}
                class="btn btn-secondary"
              >
                Remove Favicon
              </button>
            )}
          </div>
        </section>

        {/* Behavior Section */}
        <section class="settings-section">
          <h2>Behavior</h2>

          <div class="form-group">
            <label>
              <input
                type="checkbox"
                checked={formData.anonymous_submissions_enabled}
                onChange={(e) => setFormData({ ...formData, anonymous_submissions_enabled: (e.target as HTMLInputElement).checked })}
                disabled={saving}
              />
              Enable anonymous event submissions
            </label>
            <small class="field-hint">When off, only logged-in users can submit events.</small>
          </div>

          <div class="form-group">
            <label>
              <input
                type="checkbox"
                checked={formData.moderation_enabled}
                onChange={(e) => setFormData({ ...formData, moderation_enabled: (e.target as HTMLInputElement).checked })}
                disabled={saving}
              />
              Enable moderation of new events
            </label>
            <small class="field-hint">New submissions from anyone but editors and admins wait for approval. When off, they are published straight away.</small>
          </div>

          <div class="form-group">
            <label for="week_start">Week starts on (calendar)</label>
            <select
              id="week_start"
              value={formData.week_start}
              onChange={(e) => setFormData({ ...formData, week_start: (e.target as HTMLSelectElement).value as WeekStart })}
              disabled={saving}
            >
              {WEEK_DAYS.map((day, i) => <option key={day} value={day}>{DAY_NAMES[i]}</option>)}
            </select>
          </div>

          <div class="form-group">
            <label>
              <input
                type="checkbox"
                checked={formData.full_height_images_enabled}
                onChange={(e) => setFormData({ ...formData, full_height_images_enabled: (e.target as HTMLInputElement).checked })}
                disabled={saving}
              />
              Enable full-height event images by default
            </label>
            <small class="field-hint">Each event can override this when it is edited.</small>
          </div>
        </section>

        {/* Newsletter Section */}
        <section class="settings-section">
          <h2>Weekend Picks</h2>

          <div class="form-group">
            <label>
              <input
                type="checkbox"
                checked={formData.weekend_picks_enabled}
                onChange={(e) => setFormData({ ...formData, weekend_picks_enabled: (e.target as HTMLInputElement).checked })}
                disabled={saving}
              />
              Enable Weekend Picks
            </label>
            <small class="field-hint">When off, the picks pages, links and home page teaser are removed from the public site and the What’s on this weekend email is switched off. Picks posts stay in the admin page.</small>
          </div>

          <NewsletterAdminPanel info={newsletter.info} />

          <div class="form-group">
            <label>
              <input
                type="checkbox"
                checked={formData.newsletter_enabled}
                onChange={(e) => setFormData({ ...formData, newsletter_enabled: (e.target as HTMLInputElement).checked })}
                disabled={saving}
              />
              Enable the What’s on this weekend email (the weekend picks, sent to subscribers)
            </label>
            <small class="field-hint">Only works while PocketBase mail (SMTP and sender address) is configured. If there is no picks post for the coming weekend, nothing is sent.</small>
          </div>

          <div class="form-group">
            <label for="newsletter_send_day">Send on</label>
            <select
              id="newsletter_send_day"
              value={formData.newsletter_send_day}
              onChange={(e) => setFormData({ ...formData, newsletter_send_day: Number((e.target as HTMLSelectElement).value) })}
              disabled={saving}
            >
              {DAY_NAMES.map((name, i) => <option key={i} value={i}>{name}</option>)}
            </select>
          </div>

          <div class="form-group">
            <label for="newsletter_send_time">At</label>
            <input
              type="time"
              id="newsletter_send_time"
              value={formData.newsletter_send_time}
              onInput={(e) => setFormData({ ...formData, newsletter_send_time: (e.target as HTMLInputElement).value })}
              disabled={saving}
            />
            <small class="field-hint">
              Server time zone{newsletter.info ? <>: <code>{newsletter.info.timezone}</code></> : ''}. It comes from the <code>TZ</code> environment variable. If a picks post goes up after this time, that week is skipped.
            </small>
          </div>

          <div class="form-group">
            <label for="newsletter_footer">Email footer (optional)</label>
            <textarea
              id="newsletter_footer"
              rows={3}
              value={formData.newsletter_footer}
              onInput={(e) => setFormData({ ...formData, newsletter_footer: (e.target as HTMLTextAreaElement).value })}
              disabled={saving}
              placeholder="Your organisation name and contact or postal address"
            />
            <small class="field-hint">Shown at the bottom of every email. Some regions expect a contact address in bulk mail. Publish a page with the slug <code>privacy</code> and a privacy policy link is added automatically.</small>
          </div>
        </section>

        {/* Analytics Section */}
        <section class="settings-section">
          <h2>Analytics</h2>

          <div class="form-group">
            <label for="umami_src">Umami Script URL</label>
            <input
              type="text"
              id="umami_src"
              value={formData.umami_src}
              onInput={(e) => setFormData({ ...formData, umami_src: (e.target as HTMLInputElement).value })}
              disabled={saving}
              placeholder="https://analytics.example.com/script.js"
            />
            <small class="field-hint">Supports relative paths (e.g. <code>/stats/script.js</code>) for proxy setups.</small>
          </div>

          <div class="form-group">
            <label for="umami_website_id">Umami Website ID</label>
            <input
              type="text"
              id="umami_website_id"
              value={formData.umami_website_id}
              onInput={(e) => setFormData({ ...formData, umami_website_id: (e.target as HTMLInputElement).value })}
              disabled={saving}
              placeholder="a1b2c3d4-e5f6-7890-abcd-ef1234567890"
            />
          </div>

          <div class="form-group">
            <label for="umami_host_url">Umami Host URL</label>
            <input
              type="text"
              id="umami_host_url"
              value={formData.umami_host_url}
              onInput={(e) => setFormData({ ...formData, umami_host_url: (e.target as HTMLInputElement).value })}
              disabled={saving}
              placeholder="/stats"
            />
            <small class="field-hint">Sets <code>data-host-url</code> on the tracking script. Use when proxying Umami behind a subpath (e.g. <code>/stats</code>).</small>
          </div>
        </section>

        {/* Advanced Section */}
        <section class="settings-section">
          <h2>Advanced</h2>

          <div class="form-group">
            <label>
              <input
                type="checkbox"
                checked={formData.ap_enabled}
                onChange={(e) => setFormData({ ...formData, ap_enabled: (e.target as HTMLInputElement).checked })}
                disabled={saving}
              />
              Enable ActivityPub federation
            </label>
          </div>

          <div class="form-group">
            <label for="ap_event_lead_days">Post events to the Fediverse this many days before</label>
            <input
              id="ap_event_lead_days"
              type="number"
              min={0}
              max={60}
              value={formData.ap_event_lead_days}
              onInput={(e) => setFormData({ ...formData, ap_event_lead_days: Math.max(0, Math.min(60, Number((e.target as HTMLInputElement).value) || 0)) })}
              disabled={saving}
            />
            <small class="field-hint">Posted once, at 09:00 server time, this many days before the event starts. Edits and cancellations go out straight away. 0 posts as soon as an event is published. Mobilizon is not affected.</small>
          </div>

          <div class="form-group">
            <label for="custom_head">Tracking / Head Code</label>
            <textarea
              id="custom_head"
              value={formData.custom_head}
              onInput={(e) => setFormData({ ...formData, custom_head: (e.target as HTMLTextAreaElement).value })}
              disabled={saving}
              rows={5}
              style="font-family: monospace"
              placeholder={'<script defer src="https://..." data-website-id="..."></script>'}
            />
            <small class="field-hint">HTML added to &lt;head&gt; on every page, for example an analytics script loaded with src. The site's security policy blocks inline scripts and tracking pixels.</small>
          </div>

          <div class="form-group">
            <label for="custom_css">Custom CSS</label>
            <textarea
              id="custom_css"
              value={formData.custom_css}
              onInput={(e) => setFormData({ ...formData, custom_css: (e.target as HTMLTextAreaElement).value })}
              disabled={saving}
              rows={10}
              style="font-family: monospace"
              placeholder="/* Add custom styles here */"
            />
          </div>
        </section>

        {/* Form Actions */}
        <div class="form-actions">
          <button
            type="button"
            onClick={handleCancel}
            disabled={saving}
            class="btn btn-secondary"
          >
            Cancel
          </button>
          <button type="submit" disabled={saving || loadFailed} class="btn btn-primary">
            {saving ? 'Saving...' : 'Save Settings'}
          </button>
        </div>
      </form>
    </div>
  )
}
