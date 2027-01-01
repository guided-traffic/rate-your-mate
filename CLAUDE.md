# rate-your-mate

LAN party web app: players sign in with Steam, rate each other with achievements
(votes cost credits that refill over time), see a leaderboard, a timeline, a chat
and the multiplayer games the registered players own. User-facing docs and all
Helm values: [README.md](README.md) (German).

## Layout

| Path | What |
|------|------|
| [backend/](backend/) | Go API server (Gin), module `github.com/guided-traffic/rate-your-mate/backend` |
| [backend/main.go](backend/main.go) | Wiring: config → Steam connectivity check → DB → WebSocket hub → repositories → services → handlers → routes |
| [backend/config/](backend/config/config.go) | All settings come from env vars (`getEnv*` in `Load()`) |
| [backend/auth/](backend/auth/) | Steam OpenID login, Steam Web API client, JWT |
| [backend/handlers/](backend/handlers/) | HTTP handlers per area (auth, user, vote, chat, game, settings, achievement, websocket) |
| [backend/services/](backend/services/) | Business logic: credits, game sync and Steam Store calls, image/avatar cache, countdown |
| [backend/repository/](backend/repository/) | SQL access, one repository per table group |
| [backend/database/](backend/database/) | Connection setup for SQLite / MySQL / PostgreSQL, embedded migrations (golang-migrate), one directory per dialect under `migrations/` |
| [backend/websocket/](backend/websocket/) | Hub that pushes live updates (votes, chat, settings) to clients |
| [backend/defaults/](backend/defaults/) | `game_metadata.json`, baked into the image, overridable via ConfigMap |
| [frontend/](frontend/) | Angular SPA (standalone components), served by nginx in production |
| [helm/rate-your-mate/](helm/rate-your-mate/) | Helm chart: backend + frontend deployments, ingress, PVC, secrets, optional CNPG secret |
| [scripts/](scripts/) | Seed fake data / wipe data, locally and in Kubernetes |
| [start-demo.sh](start-demo.sh) | Starts backend and frontend locally (needs `backend/.env`) |

Request path: the ingress sends `/api/` to the backend service and `/` to the
frontend. The API lives under `/api/v1` (WebSocket at `/api/v1/ws`); `/health`
returns version info. Locally the frontend talks to `http://localhost:8080/api/v1`
([environment.ts](frontend/src/environments/environment.ts)).

## Database

`DB_TYPE` selects `sqlite` (default, file under `DB_PATH`), `mysql` or `postgres`.
Migrations run on startup from [backend/database/migrations/](backend/database/migrations/);
every schema change needs a migration for **all three** dialects. SQL in the
repositories is written with `?` placeholders; [conn.go](backend/database/conn.go)
rebinds them to `$n` for PostgreSQL. Upserts branch on `database.IsMySQL()`.

All admin settings are stored in `app_settings`. Change the runtime settings only
through [SettingsStore.Update](backend/services/settings_store.go), which stores them
first; a new setting needs a case in `encodeSettings` and `applyStored`. Only values
that differ from the deployment (env) are stored; they take precedence over it. The
countdown lifts only a pause that began before its target, because a
`COUNTDOWN_TARGET` in the past expires again on every start. Outside of the voting
window (from/to) there are no votes and no new credits.
The frontend opens and closes the voting window on its own clock
([settings.service.ts](frontend/src/app/services/settings.service.ts)); the backend
checks every vote.

Highlighted games have their own table (`highlighted_games`).

## Steam

- Owned games: `IPlayerService/GetOwnedGames` (needs `STEAM_API_KEY`).
- Game details and price: `store.steampowered.com/api/appdetails`.
- Review score: `IStoreBrowseService/GetItems` (no key). The old
  `store.steampowered.com/appreviews` endpoint redirects to the store front page.
- The `GameService` HTTP client does not follow redirects; a Steam redirect shows
  up as a 3xx error, not as a JSON parse error.
- Results are cached in `game_cache` for 24 h; failed fetches are retried after 24 h;
  a 429 pauses all Store calls for 5 min.

## Loading speed of the games page

`/games` is the start page, and its pinned games must never wait for anything
they do not need. What makes it fast, and what to keep in mind when changing it:

- **Early request**: an inline script in [index.html](frontend/src/index.html) asks
  for `GET /api/v1/games` and the first 9 images while the bundle still loads.
  [game.service.ts](frontend/src/app/services/game.service.ts) takes the result over
  and sends its own request if there is none. The script repeats the token key, the
  path and the image count (`eagerImages` in the component); change both places.
- **Stored list**: [games-store.ts](frontend/src/app/services/games-store.ts) keeps the
  pinned games in localStorage for the next visit. An entry belongs to one login (the
  signature of its token) and `AuthService.removeToken()` deletes it.
- The games component is part of the main bundle, and the login callback is a guard
  ([auth-callback.guard.ts](frontend/src/app/guards/auth-callback.guard.ts)), not a page.
  Do not import `FormsModule` in the games component: it adds 40 KB to the main bundle.
- The section with all other games starts closed and has no cards in the DOM until it
  is opened.
- `index.html` is sent with `no-cache`, so a new release shows up on the next visit;
  the hashed bundles are kept for a year.
- Nothing covers the page while `/auth/me` runs; the overlay is for a lost backend only.
- **Server**: `buildGamesFromCache` loads owners and games with one query each. Never
  query per game there: players own thousands. The result stays in memory for 5 minutes.
- The ingress does not compress, so [gzip.go](backend/middleware/gzip.go) compresses
  the JSON of the protected routes, and the frontend image holds `.gz` files that nginx
  serves with `gzip_static`.
- **Images** (`/api/v1/games/images/<app id>.jpg`): browsers keep them for one day.
  The URL has no version, so do not raise that. Without a local copy the answer is a
  redirect to the Steam CDN, kept for 10 minutes, the same time a failed download is
  not repeated.

## Build and test

```sh
cd backend && gofmt -l . && go vet ./... && go test -race ./...
cd frontend && npm ci && npx ng test --watch=false && npx ng build
npx ng test --watch=false --coverage      # frontend coverage (v8)
```

[test.yml](.github/workflows/test.yml) runs exactly this on every pull request
and is called by [release.yml](.github/workflows/release.yml) before
semantic-release, so a red `main` does not release. `gofmt -l` must print nothing.

Backend:
- Repository tests run against SQLite always, and against PostgreSQL / MySQL when
  `RYM_TEST_POSTGRES_*` / `RYM_TEST_MYSQL_*` are set (see the header of
  [repository_test.go](backend/repository/repository_test.go)); CI starts both as
  service containers.
- Tests never reach the network. `TestMain` in `handlers`, `services` and `auth`
  replaces `http.DefaultTransport` and routes Steam hosts to `httptest` stubs;
  `GameService` has overridable base URLs (`storeAPIURL`, `storeBrowseURL`).
- [handlers/main_test.go](backend/handlers/main_test.go) mirrors the route table
  of `main.go`; a new route has to be added there too.

Frontend: Vitest via `@angular/build:unit-test`, specs next to the code
(`*.spec.ts`), shared builders in [src/testing/fixtures.ts](frontend/src/testing/fixtures.ts).
HTTP is tested with `HttpTestingController`; WebSocket, Audio and timers are faked.

## Release

Conventional Commits drive everything; **every push to `main` can release.**

1. [release.yml](.github/workflows/release.yml): semantic-release on push to `main`
   creates tag and GitHub release (`fix:` → patch, `feat:` → minor).
2. [build.yml](.github/workflows/build.yml) on the published release: builds and
   pushes `guidedtraffic/rate-your-mate-backend` and `-frontend` to Docker Hub,
   packages the chart and publishes it to the Helm repo on `gh-pages`
   (`https://guided-traffic.github.io/rate-your-mate`).

## Production

The production instance runs on the Kubernetes cluster **wds18-k8s-main**
(kubeconfig: `/Users/hfi/repos/business_onpremise/kubernetes_configs/wds18-k8s-main`,
context `kubernetes-admin@wds18-main`).

| What | Value |
|------|-------|
| Namespace | `rate-your-mate` |
| URL | `https://rym.wds18.de` (ingress class `hpi-external`) |
| Managed by | Flux: Kustomization `flux-system/rate-your-mate`, GitRepository `wds18-apps-flux` (`github.com/hans-fischer/wds18-apps-flux`), path `apps/rate-your-mate/app` |
| HelmRelease | `rate-your-mate/rate-your-mate`, chart from the HelmRepository above |
| Database | PostgreSQL, CloudNativePG cluster `rate-your-mate-postgres-cluster` (2 instances) |
| Backend data | PVC `rate-your-mate-backend-data` at `/app/data` (game image and avatar cache; the SQLite file when `DB_TYPE=sqlite`) |

- The chart version is `"*"` in the HelmRelease, so **every release reaches
  production automatically**, majors and migrations included. To hold a version,
  pin it there.
- The kubeconfig is admin-level: use it to inspect (`kubectl get`, logs). Change the
  cluster through the Flux repository, not with `kubectl apply/edit`.
