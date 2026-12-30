# Gather

[![Build](https://github.com/grantstephens/gather/actions/workflows/build.yml/badge.svg?branch=main)](https://github.com/grantstephens/gather/actions/workflows/build.yml)
[![Lint](https://github.com/grantstephens/gather/actions/workflows/lint.yml/badge.svg?branch=main)](https://github.com/grantstephens/gather/actions/workflows/lint.yml)
[![Docker image](https://github.com/grantstephens/gather/actions/workflows/docker-publish.yml/badge.svg?branch=main)](https://github.com/grantstephens/gather/actions/workflows/docker-publish.yml)
[![Latest release](https://img.shields.io/github/v/release/grantstephens/gather)](https://github.com/grantstephens/gather/releases/latest)
[![License: AGPL v3](https://img.shields.io/github/license/grantstephens/gather)](LICENSE)

A self-hosted community calendar. Collect, moderate, and share local events with your community.

Built with Go ([PocketBase](https://pocketbase.io)) and [Preact](https://preactjs.com). Single binary, no external dependencies.

**Live example:** [perthshire.events](https://perthshire.events)

<img width="1679" height="1369" alt="Gather home page showing the event calendar" src=".github/assets/screenshot.png" />

## Features

- Event submission with optional moderation workflow
- Role-based access control (user / editor / admin)
- Recurring events with per-occurrence cancellation (RRULE)
- ActivityPub federation — follow your calendar from Mastodon and other Fediverse apps
- Mobilizon federation — events appear on [Mobilizon](https://joinmobilizon.org) instances, and Mobilizon users can follow a single venue or town
- RSS and iCal feeds (global, per-tag, per-venue, per-event)
- Location-based events with OpenStreetMap — no Google Maps
- Proximity search ("events near me")
- Real-time updates via SSE subscriptions
- Editorial Picks — curated weekly roundups with home page teaser
- "What’s on this weekend" email — double opt-in email signup, sent only when there's a picks post for the coming weekend
- Custom pages (About, FAQ, Code of Conduct) with Markdown support
- OAuth2 social login (configurable via PocketBase)
- REST API with token authentication for external integrations
- Branded HTML email notifications for moderators
- Rate limiting on auth and submission endpoints
- Custom branding (name, subtitle, favicon, custom CSS, head code)
- Dark / light theme with system preference detection
- Single binary deployment with embedded frontend

## Hosted

Don't want to run a server? There's a free hosted version at [whatsonlocal.org](https://whatsonlocal.org). Custom domains are available: contact [hello@hub13.xyz](mailto:hello@hub13.xyz).

## Self-Hosting

### Docker Compose (recommended)

Create a `docker-compose.yml`:

```yaml
services:
  gather:
    image: ghcr.io/grantstephens/gather:latest
    container_name: gather
    restart: unless-stopped
    ports:
      - "8090:8090"
    volumes:
      - gather_data:/app/pb_data
    environment:
      - PB_ADMIN_EMAIL=admin@example.com
      - PB_ADMIN_PASSWORD=a-long-random-password
      - BASE_URL=https://your-domain.com
      - TZ=UTC

volumes:
  gather_data:
```

```bash
docker compose up -d
```

Your instance will be available at `http://localhost:8090`.

### Docker Run

```bash
docker run -d \
  --name gather \
  -p 8090:8090 \
  -v gather-data:/app/pb_data \
  -e PB_ADMIN_EMAIL=admin@example.com \
  -e PB_ADMIN_PASSWORD=a-long-random-password \
  -e BASE_URL=https://your-domain.com \
  -e TZ=UTC \
  ghcr.io/grantstephens/gather:latest
```

### Build from Source

Requires Go 1.27+, Node.js 22.12+, and libwebp-dev.

```bash
git clone https://github.com/grantstephens/gather.git
cd gather
make build       # builds frontend + Go binary
./gather serve   # starts on :8090
```

## Configuration

### First-Time Setup

Gather has two separate account systems (this is a PocketBase limitation):

- **PocketBase superuser** — manages the database at `/_/`. Created from the `PB_ADMIN_EMAIL` / `PB_ADMIN_PASSWORD` env vars.
- **App user** — logs into the frontend at `/login`. You'll need to register a separate account and then promote it to admin via the PocketBase dashboard (`/_/` > Collections > users > edit the record > set role to `admin`).

Once you have a frontend admin account:

1. Log in at `/login`
2. Go to **Admin** > **Settings** to configure. Every on/off switch is an "Enable …" checkbox:
   - **Branding**: site name, subtitle, SEO description for search engines and social previews, and favicon (auto-converted to WebP)
   - **Behavior**:
     - **Enable anonymous event submissions**: logged-out visitors can submit events. Off means only logged-in users can; the server rejects anonymous creates. On by default.
     - **Enable moderation of new events**: submissions from anyone but editors and admins wait for approval. Off publishes them straight away (and approves the venues and tags they bring). On by default.
     - **Week starts on**: any day, for the home page calendar.
     - **Enable full-height event images by default**: event pages show the whole image instead of a wide crop. Each event can override this ("Image on event page") when it is submitted or edited.
   - **Weekend Picks**: **Enable Weekend Picks** (on by default; off hides picks everywhere and stops the email) and the weekly email (see below)
   - **Analytics**: Umami script, website ID and host URL
   - **Advanced**: **Enable ActivityPub federation** (see below), how many days before an event it is posted to the Fediverse, tracking/head code and custom CSS

   OAuth2 social login providers are configured in the PocketBase dashboard (`/_/`).

### Environment Variables

| Variable | Default | Description |
|----------|---------|-------------|
| `PB_ADMIN_EMAIL` | `admin@example.com` | PocketBase superuser email |
| `PB_ADMIN_PASSWORD` | none (required) | PocketBase superuser password, reapplied on every restart |
| `BASE_URL` | `http://localhost:8090` | Public URL (used for ActivityPub, feeds, emails) |
| `PB_ENCRYPTION_KEY` | _(empty)_ | Encrypts the stored PocketBase settings, such as the SMTP password. 32 characters (`openssl rand -hex 16`; 16 and 24 also work); any other length is ignored with a warning. Keep it: without it an encrypted site won't start |
| `TZ` | none (compose: `UTC`) | **Required**: the server won't start without it. IANA name of the zone your events happen in (e.g. `Europe/London`, or `UTC`). Recurring events repeat on local dates in this zone ("2nd Tuesday", weekly at 19:00 across DST changes), and iCal feeds write them in it. Also sets the offset in JSON-LD dates, the 09:00 Fediverse posting time, the newsletter schedule and the times sent to Mobilizon (which falls back to `Europe/London` when unset). Set it before adding recurring events: changing it later can move them to a different day and bring back cancelled occurrences. |

### Reverse Proxy

Gather runs on port 8090. Put it behind nginx, Caddy, or similar for HTTPS.

Example Caddy config:

```
your-domain.com {
    reverse_proxy localhost:8090
}
```

### Backups

PocketBase has built-in automated backups enabled by default. All data also lives in the `pb_data` directory (or Docker volume) — back up this directory to preserve your database and uploaded files.

### Feeds

Your instance automatically provides:

- **RSS** at `/feed.rss` (all events), `/feed/tag/{tagname}` (by tag), at most 50 items: current and upcoming events first, then recent past ones
- **iCal** at `/feed.ics` (all events), `/ics/tag/{tagname}` (by tag), `/ics/event/{id}` (single event); a feed holds at most 1000 events, chosen the same way
- **ActivityPub** actor at `/ap/actor`, plus a relay and per-venue / per-town actors (see below)

### Fediverse and Mobilizon

Gather publishes events as ActivityPub. Everything on this page, the Fediverse posts, the Mobilizon relay and the venue and town actors, is controlled by **Enable ActivityPub federation** (Admin > Settings > Advanced). While it is off, every `/ap/...` endpoint and webfinger answer 404, nothing is queued for delivery, and no posts or picks announcements go out. A fresh install has it on. Three kinds of actor exist, each for a different audience:

| Actor | Handle | Who follows it | What they receive |
|---|---|---|---|
| Instance | `events@your-domain` | Mastodon and other Fediverse apps | Every event, as a post, a few days before it happens (see below) |
| Relay | `relay@your-domain` | A Mobilizon instance (its admin) | Every event, as a Mobilizon event, listed in Explore |
| Venue | `{venue-slug}@your-domain` | Mobilizon users | Events at that venue |
| Town | `town-{town-slug}@your-domain` | Mobilizon users | Events at any approved venue in that town |

**When events are posted to the Fediverse.** Not the moment they are published: each event is posted once, at 09:00 server time (`TZ`), a set number of days before it starts, so followers see it when it is useful. Set the number of days in **Admin > Settings > Advanced** (default 3; `0` posts as soon as an event is published). An event already inside that window posts straight away. Edits and cancellations go out immediately, but only for events followers have actually been sent; an event that was never posted and then cancelled sends nothing. Recurring events are timed from their next occurrence. Mobilizon (the relay, venue and town actors) still receives events as soon as they are published.

Venue and town handles are the venue's slug (the last part of its `/place/...` URL) and `town-` plus the lower-cased, hyphenated town name (`town-pitlochry`). Only approved venues resolve, so the normal venue approval is what controls this. The actors are created the first time someone looks them up, so there is nothing to set up.

**Getting your events onto a Mobilizon instance.** Mobilizon only lists remote events that were announced by an instance it follows. A Mobilizon admin follows your instance from the *Instances* page of the admin area, entering your domain (e.g. `gather.example.org`). Once the follow shows as approved, every event you publish afterwards is sent there, including edits, cancellations (shown as cancelled) and removals. Events published before the follow are not sent.

**Following one venue or town.** On Mobilizon, search for `town-pitlochry@gather.example.org` (or a venue handle) and follow the group. Its events show on the group's page, owned by that group. Venue and town actors are built for Mobilizon; following them from Mastodon is untested and may not deliver anything, so Mastodon users should follow `events@your-domain`.

**What Mobilizon shows.** Title, description, start and end time, venue with address and map, approved tags, and the event image. Registration is external: Mobilizon links back to the Gather event page. The `Cost:` and `Source:` lines Gather adds to descriptions are removed, and a link to the Gather page is added instead, so price is not shown on Mobilizon.

**Timezone.** Set the `TZ` environment variable (e.g. `Europe/London`) to the zone your events happen in, or Mobilizon will show the wrong local time.

**Timing.** Activities go through the delivery queue, which runs every 5 minutes, so allow a few minutes for changes to appear.

See [API.md](API.md#activitypub-federation) for the endpoints and the exact rules for each status change.

### "What’s on this weekend" email

Subscribers get the coming weekend's Editorial Picks post by email, once a week, and only if such a post exists.

1. Configure outgoing mail in the PocketBase dashboard (**Settings > Mail settings**): enable SMTP and set a sender address. The newsletter reuses this config and is forced off without it.
2. In **Admin > Settings > Weekend Picks**, tick **Enable the What’s on this weekend email** and choose the day and time. The schedule uses the server's time zone, which comes from the `TZ` environment variable (Docker defaults to `UTC`, so set it to your own zone, e.g. `Europe/London`).
3. A signup box appears under the calendar (and at the end of the page on phones). Sign-ups confirm by email (double opt-in) and every email has a one-click unsubscribe that deletes the address.

Things worth knowing:

- A picks post counts when it's visible, hasn't been sent, is dated Friday to Sunday of the coming weekend, and has at least one published event still to come. If the post goes up after the scheduled time, that week is skipped.
- **Enable Weekend Picks** (same section, on by default). Turn it off to take picks off the public site (nav and footer links, home page teaser, `/picks` pages, sitemap) and stop the email. Picks posts stay editable in the admin.
- Tracking: links carry `utm_*` parameters, and a tiny image reports opens to Umami as a `newsletter-open` event (a rough indicator only: Apple Mail and Gmail pre-load images).
- Publish a page with the slug `privacy` (**Admin > Pages**) and the signup box and emails link to it automatically. Start from [`docs/privacy-policy-template.md`](docs/privacy-policy-template.md). The **Email footer** setting is where a contact or postal address goes if your region expects one.
- For providers to honour one-click unsubscribe, your sending domain's DKIM signature should cover the `List-Unsubscribe` and `List-Unsubscribe-Post` headers.
- **Send test to me** (admin settings) emails your own address the picks post the next send would use, or failing that the nearest upcoming one (or the latest).

### Custom Pages

Create static pages (About, FAQ, Code of Conduct, etc.) from the Admin > Pages tab. Pages can appear in the navigation bar, footer, or both, and support Markdown content.

### PocketBase Admin

The PocketBase admin dashboard is available at `/_/` for direct database access, collection management, log viewing, and backup management.

## License

Licensed under the [GNU Affero General Public License v3.0](LICENSE). If you run a modified version as a network service, you must publish your source changes.
