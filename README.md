# Rest Coach

A tiny, mobile-first, pixel-art dashboard for **your own** Garmin Connect data:
last night's sleep, Body Battery, steps, resting heart rate, and HRV.

It is a single Go binary serving one HTML page, with no database, no build step,
no npm, and no external image assets. Open it from Safari on an iPhone and use
**Share → Add to Home Screen**.

```
        .   *      .
     .        *        .
        R E S T   C O A C H
      sleep · energy · steps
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
this dashboard needs is small (five GETs plus one token exchange), so the client
lives in [`internal/garmin`](internal/garmin/garmin.go) as a dependency-free,
readable implementation of the official protocol. That also keeps the secret
handling explicit and auditable.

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

- **Last night's sleep** — duration, Garmin sleep score, deep/light/REM/awake
  breakdown, bedtime → wake time, average sleep stress.
- **Body Battery** — latest value, daily max/min, charged/drained.
- **Steps** — count, goal, distance.
- **Resting heart rate** — today's value and Garmin's 7-day average.
- **HRV** — overnight average, 7-day average, Garmin status (BALANCED,
  UNBALANCED, LOW, …).
- A small pixel bear whose mood follows the sleep score (rested / steady /
  tired), plus a short coach line.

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
| `PORT` | no | `8080` | HTTP port. |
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

On Fly.io, point it at a mounted volume if you want the token to survive
machine restarts (deployment is a later task).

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
    │  2. five GETs in parallel with Authorization: Bearer <token>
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

Each request is independent. A failing endpoint produces a warning, not a
failed page. A 401 triggers one token re-exchange and one retry. The token
exchange and data requests never follow redirects, so the key/token cannot be
forwarded to another host.

### HTTP routes

| Route | Purpose |
| --- | --- |
| `GET /` | The dashboard shell |
| `GET /api/stats` | Fresh JSON for today; `503` when the key is missing, `502`/`504` for upstream problems |
| `GET /healthz` | `{"ok":true,"garminConfigured":true|false}` |
| `GET /manifest.webmanifest` | PWA manifest |
| `GET /icon-192.png`, `/icon-512.png`, `/apple-touch-icon.png`, `/favicon.png` | Generated pixel-moon PNGs (no binary assets in the repo) |
| `GET /robots.txt` | `Disallow: /` |

---

## Project layout

```
cmd/server/main.go              entry point, env config, graceful shutdown
internal/garmin/garmin.go       official Personal API client + token cache
internal/garmin/garmin_test.go  fake-Garmin tests (no real credentials needed)
internal/web/server.go          routes, JSON API, security headers
internal/web/dashboard.html     the entire pixel dashboard (inline CSS + JS)
internal/web/icon.go            runtime-generated PNG app icons
internal/web/server_test.go     shell / error-state / asset tests
scripts/smoke.sh                no-credentials end-to-end check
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
  see your health data. Before a Fly.io deploy, put it behind auth (Fly private
  networking/Tailscale, a password gate, or an identity-aware proxy). That is
  deliberately out of scope for this first scaffold.

If a key leaks, revoke it in Garmin Connect and create a new one. The old key and
its tokens stop working immediately. Delete `.garmin-token.json` too.

---

## Limitations / notes

- **One user, one account.** No multi-user support.
- **No database.** No history, trends, or caching beyond the token.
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
- Fly.io deployment, with `fly secrets`, a persistent volume for the token
  cache, `TZ`, and authentication before the app is publicly reachable.

## License

MIT. See [LICENSE](LICENSE).
