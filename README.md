# Rest Coach

A tiny, mobile-first, pixel-art dashboard for **your own** Garmin Connect data:
last night's sleep, Body Battery, steps, resting heart rate, HRV, recent
workouts, and a set of short daily insight cards based on those signals.

It is a single Go binary serving one HTML page, with no database, no build step,
no npm, and no external image assets. Open it from Safari on an iPhone and use
**Share → Add to Home Screen**.

```
        .   *      .
     .        *        .
        R E S T   C O A C H
      sleep · energy · training
```

> Personal project. Not affiliated with, endorsed by, or supported by Garmin.
> It can only read data, never change or delete anything in your account.

---

## The Garmin integration: what I found and what this uses

This matters, because most older guides describe a login flow that is no longer
the best option.

### Short version

**Garmin now has an official, self-service, read-only Personal API for your own
data.** You create a Personal API key in Garmin Connect, and the app exchanges
it for a 24-hour bearer token. **No Garmin email or password is used, stored, or
scraped.**

This project uses that official Personal API.

The app's activity comparison was checked against a real Personal API response
rather than guessed from the Swagger page. The endpoints and fields it relies on
are listed under [Endpoints used](#how-it-works). In particular, the live
activity list returns `aerobicTrainingEffect` and `anaerobicTrainingEffect` on
every activity but `activityTrainingLoad` only sporadically, so the comparison
uses Training Effect, duration, and average heart rate. It does not invent a
Training Load number.

### The research

As of late 2026:

- **Official Garmin Connect Personal API** — intended for hobbyists and
  personal apps. You create a key at
  [connect.garmin.com → Settings → Personal API key](https://connect.garmin.com/app/settings/personalApiToken),
  choose an expiry (30/90/180 days or one year), and Garmin shows the key once.
  It is read-only and can be revoked at any time. This is what this app uses.
  Protocol reference:
  [developer.garmin.com/gc-developer-program/personal](https://developer.garmin.com/gc-developer-program/personal/personal-api/)
  and the
  [published OpenAPI spec](https://developer.garmin.com/gc-developer-program/personal/swagger-docs/).
- **`garmin/connect-personal-api-python`** — Garmin's own official Python
  client. There is no official Go client. Its protocol and the published
  OpenAPI spec were used as a reference for this implementation; no Python code
  is vendored or copied. The Go client here was checked endpoint by endpoint
  against the spec (paths, query parameters, and response field names).
- **`abrander/garmin-connect`** (Go, ~153 stars) — archived. Its README says it
  is unmaintained and broken. Not used.
- **`barnes-c/go-garminconnect`** (Go, active) — implements the older
  **unofficial, reverse-engineered SSO login** (email + password, token
  exchange). It is a reasonable choice if you specifically need the old
  email/password flow, but it is not necessary now and is more fragile.
- **`garminconnect` / `garth`** (Python) — the well-known unofficial libraries
  that reverse-engineer the Garmin Connect mobile/web login. Still useful, but
  this project does not need them.

### Why hand-rolled?

There is no maintained Go library for the official Personal API. The API surface
this dashboard needs is small (five wellness GETs, one recent-activities GET,
plus one token exchange), so the client lives in
[`internal/garmin`](internal/garmin/garmin.go) as a dependency-free, readable
implementation of the official protocol. That also keeps the secret handling
explicit and auditable.

### Disclaimer

The **API** is official, but this **application** is an unofficial personal
project. Garmin can change, rate-limit, or deprecate the Personal API, and the
JSON shapes can change. The client tolerates missing optional metrics (the
dashboard degrades instead of crashing), but a future Garmin change may still
require code updates. The older community libraries that use the
reverse-engineered SSO login are outside this project's scope. Use at your own
risk.

---

## What it shows

- **Daily insight cards** — instead of one long paragraph, the dashboard shows
  a small stack of cards: an overall verdict ("Rest day", "Take it easy", "Good
  to train", or "Great day to push") plus one card per signal that actually has
  data today (sleep, energy, recovery/HRV, and the recent-workout comparison).
  Missing signals are skipped rather than padded with an empty card. Each state
  has several neutral or warmly matter-of-fact phrasings; the wording changes
  from day to day but stays stable within the same day and the same inputs, so
  a refresh does not feel random. Low scores, short nights and lighter sessions
  are described as observations and suggestions, never as failures. The cards
  use Garmin's published sleep-score and Body Battery bands, plus HRV and
  resting heart rate compared with your own recent 7-day history. With no
  history yet they say so and fall back to today's values only.
- **A workout comparison** — the most recent workout from today or yesterday is
  compared with your own earlier sessions of the same activity type (cardio,
  tennis, swim, run, …). It reports whether that session was noticeably harder,
  lighter, or in line with your recent pattern, using Garmin's aerobic Training
  Effect, duration, and average heart rate. With no recent workout it says
  "No workout logged today or yesterday"; with fewer than three earlier sessions
  of that type it says there is no personal baseline yet instead of inventing
  one.
- **Last night's sleep** — duration, Garmin sleep score, deep/light/REM/awake
  breakdown, bedtime → wake time, average sleep stress.
- **Body Battery** — latest value, daily max/min, charged/drained.
- **Steps** — count, goal, distance.
- **Resting heart rate** — today's value and Garmin's 7-day average.
- **HRV** — overnight average, 7-day average, Garmin status (BALANCED,
  UNBALANCED, LOW, …).
- A small pixel bear whose pose follows the sleep score and, secondarily, Body
  Battery: asleep with z's, a groggy lie-in after a short night, a drowsy
  half-open pose after a fair night, or sitting up with open eyes and a smile
  after a good or excellent night. Plus a short coach line.

If a metric is not available (device doesn't support it, watch hasn't synced, or
Garmin returns an error), that card shows a friendly "no data" state and the
rest of the dashboard still renders.

---

## Quick start

Requirements: **Go 1.23+** and a Garmin Connect account.

### 1. Create a Personal API key

1. Sign in to [Garmin Connect](https://connect.garmin.com).
2. Open [Settings → Personal API key](https://connect.garmin.com/app/settings/personalApiToken).
3. Choose **Create Key**, accept the terms, pick an expiry (30/90/180/365 days).
4. Copy the key now. Garmin will not show it again.

Garmin emails you about a week before the key expires. Revoking the key in
Garmin Connect immediately cuts the app off.

### 2. Configure the environment

```sh
cp .env.example .env
$EDITOR .env          # set GARMIN_PERSONAL_API_KEY
set -a; . ./.env; set +a
```

Or export it directly:

```sh
export GARMIN_PERSONAL_API_KEY='your-key-here'
```

The app itself does **not** load `.env`; your shell does. `.env` is gitignored.

### 3. Run

```sh
go run ./cmd/server
```

Open <http://localhost:8080>.

The server starts even when no key is configured. The UI then shows a setup
message instead of crashing. To check that state automatically, run
`./scripts/smoke.sh` (no credentials needed).

### 4. Add it to your iPhone home screen

1. Make sure the iPhone and the Mac/server are on the same network.
2. Find the Mac's LAN address:

   ```sh
   ipconfig getifaddr en0
   ```

3. In Safari, open `http://<that-ip>:8080`.
4. **Share → Add to Home Screen**.

The page includes iOS standalone meta tags, a web manifest, and generated pixel
moon icons. It does not use a service worker, so plain HTTP on your LAN is fine
for local use. If Safari cannot connect, allow incoming connections for the Go
binary in macOS **System Settings → Network → Firewall**.

---

## Environment variables

| Variable | Required | Default | Purpose |
| --- | --- | --- | --- |
| `GARMIN_PERSONAL_API_KEY` | yes | — | The key created in Garmin Connect. **Secret.** Never committed. |
| `GARMIN_PERSONAL_API_BASE_URL` | no | `https://personal.connectapi.garmin.com` | Regional API root. Garmin's China host is `https://personal.connectapi.garmin.cn`. |
| `GARMIN_TOKEN_FILE` | no | `.garmin-token.json` | Where the 24-hour bearer token is cached. Created with mode `0600`; gitignored. |
| `PORT` | no | `8080` | HTTP port. `fly.toml` pins it to match `internal_port`. |
| `TZ` | no | system zone | IANA zone used to decide which day "today" is, e.g. `Europe/Amsterdam`. Important when deployed on a UTC server. |

`GARMIN_EMAIL` and `GARMIN_PASSWORD` are **not used**. Please do not put them in
this project's environment; the app intentionally has no password login. If you
are following an older guide that asks for them, that guide is describing the
reverse-engineered SSO flow, not the official Personal API.

### Token cache

The API key is exchanged for a bearer token that lasts 24 hours (or until the
key expires, if sooner). The token is cached so restarts do not need a new
exchange:

- default: `.garmin-token.json` in the working directory;
- mode `0600`;
- gitignored from the first commit;
- tied to a SHA-256 fingerprint of the API root + key, so changing the key
  invalidates it;
- the API key itself is **never** written to the file.

For a cache outside the repo:

```sh
export GARMIN_TOKEN_FILE="$HOME/.config/garmin-coach/token.json"
```

On Fly.io the cache is deliberately **ephemeral**: `fly.toml` points
`GARMIN_TOKEN_FILE` at `/tmp/garmin-token.json`, and no volume is mounted. If a
restart loses it, the app simply exchanges the key for a new token on the next
request. See [Token cache on Fly.io](#token-cache-on-flyio-deliberately-ephemeral).

---

## How it works

```
iPhone browser
    │  GET /                 (static pixel dashboard shell)
    │  GET /api/stats        (JSON, fetched by a tiny inline script)
    ▼
Go server
    │  1. POST /personalapitoken-service/.../token   Authorization: ApiKey <key>
    │     ← 24 h bearer JWT
    │  2. five wellness GETs in parallel with Authorization: Bearer <token>
    │  3. recent activities + 7-day recovery history (best effort)
    ▼
Garmin Connect Personal API
```

Endpoints used:

| Data | Endpoint |
| --- | --- |
| Steps, RHR fallback, Body Battery fallback | `/usersummary-service/v2/dailysummaries?startDate=…&endDate=…` |
| Sleep | `/sleep-service/sleep/dailySleep?date=…` |
| HRV | `/hrv-service/hrv/{date}` |
| Resting HR + 7-day average | `/wellness-service/wellness/dailyHeartRate?date=…` |
| Body Battery latest/min/max | `/wellness-service/wellness/bodyBattery/reports/daily?startDate=…&endDate=…` |
| Recent workouts + Training Effect | `/activitylist-service/activities/search/activities?start=0&limit=100&startDate=…&endDate=…` |

The activity date filters are **camelCase** `startDate` / `endDate`, matching
Garmin's official Python client (`search_activities`). The snake_case
`start_date` / `end_date` form is accepted by the server but silently ignored;
it was verified live that camelCase is what actually filters.

The per-activity detail endpoint (`/activity-service/activity/{activity_id}`)
was inspected while confirming the response shape. It nests the same metrics
under `summaryDTO` (with `trainingEffect` as the aerobic value), but the
dashboard only needs the list endpoint and does not issue per-activity requests.

Each request is independent. A failing endpoint produces a warning, not a
failed page. A 401 triggers one token re-exchange and one retry. The token
exchange and data requests never follow redirects, so the key/token cannot be
forwarded to another host.

For the recommendation’s personal baseline, the app also reads the previous 7
days: daily summaries and Body Battery use one date-range request each, while
sleep and HRV need one request per day. Those history requests are best-effort;
if Garmin cannot return them, the recommendation simply falls back to today’s
values and says so.

For the workout comparison, the app reads the previous 28 days of activities in
one request and keeps only earlier sessions of the same activity type. It needs
at least three of them before it compares; below that it names the session but
says there is no personal baseline for that type yet. The comparison is also
best-effort: if the activity request fails, the recovery readout still renders.

Garmin’s Training Effect is the primary intensity signal because it was present
on every activity in the live sample. Duration and average heart rate are
supporting signals. `activityTrainingLoad` was present on only one of sixty
activities, so it is not treated as available and no Training Load number is
invented. The thresholds used to call a session “harder” or “lighter” are local
engineering choices (±0.5 Training Effect, ±5 bpm, and ≥15% duration with a
five-minute minimum difference), not Garmin or medical cutoffs; the note always
shows the actual numbers it compared.

### HTTP routes

| Route | Purpose |
| --- | --- |
| `GET /` | The dashboard shell |
| `GET /api/stats` | Fresh JSON for today plus a `recommendation` object containing `headline`, `body`, `tier`, `hasBaseline`, `workoutNote`, and `insights`; `503` when the key is missing, `502`/`504` for upstream problems |
| `GET /healthz` | `{"ok":true,"garminConfigured":true|false}` |
| `GET /manifest.webmanifest` | PWA manifest |
| `GET /icon-192.png`, `/icon-512.png`, `/apple-touch-icon.png`, `/favicon.png` | Generated pixel-moon PNGs (no binary assets in the repo) |
| `GET /robots.txt` | `Disallow: /` |

The `recommendation.insights` array is the card list the dashboard renders. Each
entry is `{kind, headline, body, tier}` and `kind` is one of `sleep`, `energy`,
`recovery`, `workout`, or `verdict`. The `verdict` entry mirrors the overall
`headline` and `tier`; the other entries are present only when their signal has
data for today:

```json
"insights": [
  { "kind": "sleep", "headline": "52/100 · Short", "body": "…", "tier": "caution" },
  { "kind": "energy", "headline": "42/100", "body": "…", "tier": "good" },
  { "kind": "verdict", "headline": "Take it easy", "body": "…", "tier": "caution" }
]
```

`headline`, `body`, `tier`, `hasBaseline`, and `workoutNote` remain on the
recommendation object for backward compatibility with anything reading the
older shape.

---

## Project layout

```
cmd/server/main.go              entry point, env config, graceful shutdown
internal/garmin/garmin.go       official Personal API client + token cache
internal/garmin/activities.go   activity list + Training Effect fields
internal/garmin/garmin_test.go  fake-Garmin tests (no real credentials needed)
internal/garmin/activities_test.go  activity-list parsing tests
internal/recommend/recommend.go       recommendation rules + cited bands
internal/recommend/recommend_workout.go  workout comparison heuristics
internal/recommend/insights.go        insight cards + deterministic phrasing pools
internal/recommend/recommend_test.go  recommendation unit tests
internal/recommend/recommend_workout_test.go  workout comparison tests
internal/recommend/insights_test.go   insight shape, determinism, phrase-pool tests
internal/web/server.go          routes, JSON API, security headers
internal/web/dashboard.html     the entire pixel dashboard (inline CSS + JS)
internal/web/icon.go            runtime-generated PNG app icons
internal/web/server_test.go     shell / error-state / asset tests
scripts/smoke.sh                no-credentials end-to-end check
Dockerfile                      multi-stage build (Go builder → distroless)
.dockerignore                   keeps secrets, .git, and local caches out of the image
fly.toml                        Fly.io app, health check, VM size, scaling
```

No third-party Go dependencies. `go.mod` is intentionally tiny.

---

## Development

```sh
go build ./...
go vet ./...
go test ./...
```

The tests use `httptest` fake Garmin servers. They never touch a real account
and are safe to run in CI. `go test` also verifies that the API key does not end
up in the token cache and that the cache is mode `0600`.

To test the no-key UI state manually:

```sh
env -u GARMIN_PERSONAL_API_KEY PORT=8080 go run ./cmd/server
curl -s http://localhost:8080/api/stats | jq
```

You should get a friendly `503` with a hint mentioning `GARMIN_PERSONAL_API_KEY`,
while `GET /` still returns the full dashboard shell.

Or run the same checks end to end:

```sh
./scripts/smoke.sh
```

---

## Deploy to Fly.io

The repo includes everything needed: a multi-stage [`Dockerfile`](Dockerfile)
(static Go binary on a distroless runtime), [`fly.toml`](fly.toml), and
[`.dockerignore`](.dockerignore). **No secret is baked into any of them.**

### Prerequisites

- [flyctl](https://fly.io/docs/flyctl/install/) — on macOS: `brew install flyctl`
- A Fly.io account with billing configured (`fly auth signup` if needed).
- A Garmin Personal API key (see [above](#1-create-a-personal-api-key)).
- No local Docker required: `fly deploy` builds the image on Fly's builders.

### Steps

1. **Log in**

   ```sh
   fly auth login
   ```

2. **Review `fly.toml` (optional but recommended)**

   - `primary_region`: the Fly region closest to you
     ([list](https://fly.io/docs/reference/regions/)).
   - `TZ`: your IANA zone, so the dashboard's "today" is your local day.
   - `app`: Fly app names are globally unique. If `garmin-coach` is already
     taken, choose another name (for example `garmin-coach-<yourname>`).
     `fly launch` will also offer to pick one.

3. **Create the app** (does not deploy yet)

   ```sh
   fly launch --no-deploy
   ```

   `fly launch` detects the existing `fly.toml` and `Dockerfile`, creates the
   app and a public IP, and asks before changing anything. It does not create a
   database or any other resource.

4. **Set the Garmin key as a secret** — never in `fly.toml` or the Dockerfile:

   ```sh
   fly secrets set GARMIN_PERSONAL_API_KEY='your-key-here'
   ```

   On a fresh app this stores the secret; on a running app it triggers a
   rolling restart. You can also set it before the first `fly deploy`.

5. **Deploy**

   ```sh
   fly deploy
   ```

6. **Open it on first deploy**

   ```sh
   fly open
   ```

   The first request may pause briefly while the stopped machine starts
   (`auto_start_machines = true`). Confirm the key reached the machine:

   ```sh
   fly logs
   curl -s https://<your-app>.fly.dev/healthz
   # {"ok":true,"garminConfigured":true}
   ```

Useful follow-ups: `fly status`, `fly logs`, `fly secrets list` (shows names and
digests, never values), `fly scale show`, and `fly apps destroy <app>`.

### Token cache on Fly.io: deliberately ephemeral

`fly.toml` sets `GARMIN_TOKEN_FILE=/tmp/garmin-token.json`. No volume is
mounted, so the cached 24-hour bearer token disappears whenever the machine is
replaced (a deploy, host maintenance) or its ephemeral filesystem is otherwise
cleared. It may also be gone after the machine has been idle for a while. That
is fine: a token is only ever valid for 24 hours anyway.

This is intentional and safe:

- The token is **only a cache**. It is not needed at startup, and the file
  contains no health data.
- On the next `/api/stats` request the app automatically exchanges the API key
  for a fresh token — one extra POST to Garmin — and continues normally.
- A Fly volume would add a per-machine resource plus deploy/scale complexity to
  save that one request. Not worth it for a single-user dashboard.

If you ever want persistence anyway, mount a volume and point
`GARMIN_TOKEN_FILE` at it (for example `/data/garmin-token.json` with
`[mounts] source = "garmin_data"` and `destination = "/data"`). The app creates
the file with mode `0600` and writes it atomically.

### This deployment has NO authentication

The app has no login. Once `fly deploy` finishes and a public IP exists,
**anyone with the URL can read your Garmin sleep, Body Battery, steps, resting
heart rate, and HRV.** `robots.txt` only asks crawlers to stay out; app
hostnames are guessable and show up in certificate-transparency logs, so it is
not a security control. `/healthz` is intentionally unauthenticated for Fly's
health check.

Pick one:

1. **Keep it private (recommended, no code changes).** Reach the machine
   through `fly proxy 8080:8080` (opens <http://localhost:8080> on your laptop),
   Fly's private 6PN network, or Tailscale. If `fly launch` allocated public
   IPs, release them with `fly ips release <address>` (see `fly ips list`).
2. **Put auth in front.** A basic-auth reverse proxy, Cloudflare Access,
   Tailscale Serve/Funnel with auth, or `oauth2-proxy`. This keeps the app
   unchanged and works well from a phone.
3. **Accept the risk.** This is a read-only, low-value personal dashboard and
   the API key itself is never exposed. Only do this if you are comfortable
   with someone who guesses the hostname seeing your health metrics.

No auth code is included on purpose: a password gate for one HTML page plus one
JSON endpoint is easy, but an iOS home-screen web app re-authenticating is
awkward, and a reverse proxy gives stronger options (SSO, IP allowlists) without
touching the app.

### Changing configuration later

- **Rotate the key:** `fly secrets set GARMIN_PERSONAL_API_KEY='new-key'`
  (rolling restart), then revoke the old key in Garmin Connect.
- **Other env vars:** edit `[env]` in `fly.toml`, then `fly deploy`.
- **Region or VM size:** edit `fly.toml`, then `fly deploy` (or use `fly scale`).
- **Logs:** `fly logs`.

---

## Security and privacy

- **Secrets are environment-only.** The API key is read from
  `GARMIN_PERSONAL_API_KEY`, held in memory, and sent only to Garmin's token
  endpoint. It is never logged or written to disk.
- **The token cache is local and gitignored.** `.env`, `.env.*` (except
  `.env.example`), `.garmin-token.json`, `token.json`, `*.token.json`, and
  `secrets/` are ignored from the first commit.
- **No health data is persisted.** Each page load fetches fresh data; nothing is
  written to a database. The only file written is the bearer token cache.
- **Read-only.** The Personal API is read-only and the client only issues GETs
  after the token exchange. Nothing can edit your Garmin account.
- **No analytics, no third-party scripts, no external fonts or images.** The
  dashboard is one self-contained HTML file.
- **The app has no authentication.** It is designed for local personal use.
  **Do not expose it to the public internet as-is** — anyone who can reach it can
  see your health data. The shipped `fly.toml` is ready to deploy but does not
  add auth; read [This deployment has NO authentication](#this-deployment-has-no-authentication)
  and choose private networking, a reverse proxy, or accept the risk
  deliberately.

If a key leaks, revoke it in Garmin Connect and create a new one. The old key and
its tokens stop working immediately. Delete `.garmin-token.json` too.

---

## Limitations / notes

- **One user, one account.** No multi-user support.
- **No database.** The insight cards fetch the previous 7 days of recovery data
  and up to 28 days of activities on demand to build personal baselines; nothing
  is persisted. If that history is unavailable, the cards explain that they are
  reading today only or that there is no baseline yet.
- **The workout note is a comparison, not a Training Load score.** It uses
  Garmin’s aerobic Training Effect, duration, and average heart rate against
  the same activity type from the person’s own recent history. Per-activity
  `activityTrainingLoad` is sparse in the live response, so it is not used. The
  note does not change the recovery tier; it adds context.
- **Data availability depends on Garmin and your device.** Sleep/HRV/Body
  Battery are only present if your watch records them and has synced.
- **"Today" follows `TZ`.** If the server runs in UTC and you are not, set `TZ`
  or you may see yesterday's date around midnight.
- **The API key expires.** Garmin lets you choose 30/90/180/365 days. Set a
  calendar reminder or rotate it when the email arrives.
- **Sleep times** are formatted from Garmin's local timestamp fields; the
  dashboard does not attempt to re-timezone them.
- **Personal API availability** may vary by region/account. If the key page is
  not available to you, this app cannot work; a fallback to the older unofficial
  login is intentionally not included.

## Later tasks

- AI-generated daily narrative (the `Stats` struct is the intended input).

## License

MIT. See [LICENSE](LICENSE).
