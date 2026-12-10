# Shinkyu Shotokan Website - AI Agent Guidelines

## Project Context

Go/Fiber monolith (PostgreSQL via GORM, HTMX frontend, Tailwind/DaisyUI styling) for a Shotokan karate dojo in South San Francisco operating since 1965. Manages class schedules (Pre-Karate through Adult), event/tournament calendar, instructor profiles, user accounts, and admin content tools.

---

## Current State of the Codebase (Read This First)

The layering described below is the **direction of travel, not a description of today's code**:

- **Reality**: Handlers are thick. ~42 call sites across `handlers/` reach through the `initializers.DB` global directly (calendar.go, admin.go, event.go, eventTemplate.go, classes.go), bypassing the queries layer. Business logic (date math, template merging, ICS generation) lives in handlers.
- **The reference refactor**: `services/passwordreset/` is the codebase's model of a "deep module" — one module owning a whole flow (`Request` / `Validate` / `Confirm`), with email delivery behind a `Mailer` interface seam (SMTP adapter for prod, in-memory adapter for tests). Study it before starting similar work.
- **Living backlog**: `docs/architecture-review-2026-12-04.md` is the current, fact-checked list of refactoring candidates and open items. Read it before proposing architectural changes; don't duplicate or contradict it.
- **Stale document warning**: `ARCHITECTURE_AUDIT_SUMMARY.md` (March 2026) is a historical plan whose "phases" were never executed as written. Do not treat its phase numbers or status claims as current.

---

## Architecture Patterns

```
HTTP Handler → Service Layer → Query Layer → Database
      ↑            ↑                ↑
    Routes    Business Logic      DB Queries (GORM)
```

**Key principles** (aspirational — new code follows these even where older code doesn't):
- **Handlers are thin**: parse requests, call services/queries, return responses. No business logic.
- **Services own the rules**: password policy, token generation, flow orchestration.
- **Queries are dumb**: database operations only. The queries package must never import Fiber or send email.
- **Models match the schema**: light display helpers OK (`Class.DisplayName()`, `Event.SafeDescription()`); external side effects belong in services.

### File Organization Rules

| Directory | Purpose | What NOT to Put Here |
|-----------|---------|---------------------|
| `handlers/` | HTTP layer only: parsing, responses, status codes | Business logic, direct DB queries (use `queries/`) |
| `services/` | Business rules & flows: `auth/`, `password/`, `passwordreset/` | fiber.Ctx code, template rendering |
| `queries/` | GORM CRUD, cache reads/writes | Validation, business rules, external APIs |
| `models/` | GORM structs + TableName() | Logic-heavy methods |
| `middleware/` | Cross-cutting: auth checks (`requireAuth.go`) | Request-specific logic |
| `utils/` | Globals (TZ, Tabs, Classes), AppError type, cache invalidation hooks | Side effects, external dependencies |
| `structs/` | View models for templates (Tab, Page) | Persistence models (those live in `models/`) |
| `packages/cache/` | MemoryCache implementation | Business logic |
| `initializers/` | Startup: env loading, DB connection, AutoMigrate + seeding | Request-time code |
| `seeds/` | Seed data JSON (locations, classes, event_subtypes, event_templates, instructors, carousel_images) | Runtime-mutable state |
| `routes/` | Route registration: public.go, admin.go, owner.go | Handler logic |

### Code Style Requirements

**Imports**: two blocks separated by a blank line — stdlib and local packages together (alphabetized), then third-party. Module name is `shinkyuShotokan`. Keep files gofmt-clean.

**Errors**: never ignore them — return up the stack, log with context (`log.Printf("login failed for %s: %v", email, err)`), or convert to user-friendly messages in handlers only. The error type is `utils.AppError` (field is `Message`, not `Msg`; there is no `SendError` helper):

```go
type AppError struct {
	Code    int         // HTTP status code
	Message string      // User-friendly message
	Err     interface{} // Underlying cause (optional)
}
```

Standard variables: `utils.ErrNotFound`, `ErrUnauthorized`, `ErrForbidden`, `ErrValidation` (422 — the workhorse for form errors), `ErrInternal`, `ErrConflict`. Services return `*utils.AppError`; handlers render them. For HTMX-aware error rendering see `handleHTMXError` in `handlers/auth.go` (partial for hx requests, JSON otherwise).

**Naming**: functions `camelCase`, types `PascalCase`, variables match their purpose (`user` not `u`). New files: plain lowercase (`auth.go`) — existing camelCase files (`requireAuth.go`) are legacy.

### Commit Messages

Conventional Commits (`feat(auth): ...`, `fix(event): ...`, also `docs`/`refactor`/`chore`/`perf`/`test`). Imperative mood, subject under 72 chars, scope when relevant — match the scopes already in `git log`. Split unrelated fixes into their own commits so they stay bisectable and revertible.

---

## JWT & Authentication Patterns

**Flow**:
1. Credentials submitted → handler calls `services/auth.Login` / `Signup`
2. Service validates, generates JWT `{sub: userID, exp: timestamp}` signed HS256 with `HMAC_SECRET`
3. Handler sets the `Authorization` cookie (HTTPOnly, Path `/`, MaxAge 30 days)
4. Middleware extracts the cookie and attaches the user to `c.Locals("user")`

**Gotchas**:
- Token expiry is **hardcoded to 30 days** in `services/auth/login.go` and `signup.go`. There is no env var for it.
- Logout (`POST /admin/logout`) expires the cookie by setting a deliberately-expired token with MaxAge -1, plus an `HX-Redirect: /` header.
- Auth middleware **redirects to `/`** on failure — it does not return 401 JSON. Don't "fix" this casually; templates depend on it.

**Security rules**:
- Never log full tokens or secrets (even in development)
- `os.Getenv("HMAC_SECRET")` only—never hardcode; token generation fails loudly if unset
- Password hashing goes through `services/password` — bcrypt cost and minimum entropy (60 bits) are defined there, once. Never call bcrypt directly elsewhere.

### User Types & Permissions

Only **two** user types exist (`models.UserType`):

| Type | Access | Use Case |
|------|--------|----------|
| `owner` | Everything incl. `/owner/*` | Dojo owners |
| `admin` | All `/admin/*` routes | Staff managing content |

There is **no `student` type**. Signup defaults new accounts to `admin`; the first user in the database is promoted to `owner` by `setOwner()` in `initializers/syncDb.go`. A student/parent role would be a feature request, not something that exists.

### Middleware (`middleware/requireAuth.go`)

| Function | Applies To | Behavior |
|----------|-----------|----------|
| `RequireAuth()` | Entire `/admin` group | Any authenticated user; redirects to `/` on failure |
| `RequireOwnerAuth()` | `/owner` group only | Users with `Type == owner`; redirects otherwise |
| `AttachUser()` | All public routes | Optional auth: attaches user if cookie valid, continues anonymously either way. Also parses the `hx-request` header into `c.Locals("hxRequest")` |

**The admin group uses `RequireAuth`, not `RequireOwnerAuth`.** Only owner-only routes get `RequireOwnerAuth`.

---

## Database Access Rules

PostgreSQL via GORM. The connection is the global `initializers.DB`; there is no `queries.DB` — queries functions use it internally.

```go
// ✅ Good: query layer function, prepared statement
func GetUpcomingEvents() []models.Event {
	var events []models.Event
	initializers.DB.Where("date > ?", time.Now()).Order("date").Find(&events)
	return events
}

// ❌ Bad: new DB access written directly in a handler
db.Raw("SELECT * FROM events WHERE...")
```

Query functions return the result (or `(result, error)`) — never panic. New code adds a queries function rather than inline GORM in a handler; existing direct-DB handlers are known debt (architecture review candidate 1), not precedent to copy.

---

## Caching Strategy

`packages/cache/memory.go` — thread-safe in-memory cache (`sync.Map`) with TTL and periodic cleanup. Created once in `main.go` with a **5-minute TTL fixed at construction**, exposed as the global `queries.Cache` via `queries.InitCache()`.

```go
value, found := queries.Cache.Get("locations")   // returns (interface{}, bool)
queries.Cache.Set("classes", classes)            // no per-call TTL — it comes from construction
queries.Cache.Delete("instructors")
```

**Invalidation**: never delete keys ad hoc. Named hooks live in `utils/cacheHooks.go` (`InvalidateLocations`, `InvalidateClasses`, `InvalidateInstructors`, `InvalidateEventCoverPhotos`, `InvalidateEventCardPhotos`, ...). Admin mutation handlers call these after writes; if you add cached data, add a matching hook there.

**What gets cached**: infrequently-changing reference data — locations, classes, instructors, event cover/card photos. Keys are plain strings shared across packages (known debt: candidate 6 wants the cache module to own its keys).

---

## Frontend: HTMX + Tailwind/DaisyUI

HTMX is used throughout (~59 `hx-*` attributes across templates):
- `AttachUser` detects the `hx-request` header → `c.Locals("hxRequest")`; handlers branch on it
- Logout sets an `HX-Redirect` response header so HTMX clients navigate correctly
- Error rendering for hx requests goes through `handleHTMXError` (partial vs JSON)

**Styling**: Tailwind CSS 3 + DaisyUI, configured in `tailwind.config.js` (custom `myTheme`). Source is `src/input.css`; built stylesheet is `public/css/main.css`. Rebuild after template/style changes:
```bash
npx tailwindcss -i ./src/input.css -o ./public/css/main.css
```

**Caution — two styling paths exist**: `templates/top.html` links the built `/public/css/main.css`, but `templates/base.html` loads Tailwind and DaisyUI from CDNs. Check which layout a template uses before debugging "why isn't my style applying."

---

## Template System

~70 HTML files in `templates/` (plus `partials/` and `components/`), engine `github.com/gofiber/template/html/v2` with `PassLocalsToViews: true`. Helpers registered in `main.go` (`addEngineFuncs`):

| Function | Purpose | Notes |
|----------|---------|-------|
| `makeMap` | Map from key/value pairs | Keys must be strings; even count required |
| `htmlRender` | Casts string to raw `template.HTML` | ⚠️ Does **not** escape — the opposite. Admin-editable values through it are an XSS risk (open audit item) |
| `gmtRfc5545` | iCal export time format | `20060102T150405Z` in GMT |
| `yahooDateFormat` | Yahoo/Outlook date format | Uses `utils.TZ` (America/Los_Angeles) |
| `outlookCalInvite` | Outlook calendar link URL | Takes a `models.Event` |
| `startTimePSTString` | Pacific time string | `15:04:05` format |
| `formatTimePST` | Pacific time, custom layout | Two args: time + format |
| `isToday` | Same calendar day? | **Two args**: `{{ if isToday $now $event.StartTime }}` |
| `minus` | Subtraction | `{{ minus $end $start }}` (integers) |

**Best practices**: loops no deeper than 2 levels, no helper calls with >2 args; use partials for repeated sections; pass only what's needed from handlers; all display times go through `utils.TZ` — never format raw event times without converting.

---

## Startup: Migrations & Seeding

`main.go`'s `init()` runs: `LoadEnvVariables` → `ConnectToDb` → `SyncDb` → cache init.

**`initializers/syncDb.go` on every boot**:
1. **AutoMigrate** ~14 models — additive only; renames/type changes/constraint changes need manual SQL
2. **Seed from `seeds/*.json`** — each seed skips if its table already has rows (locations, classes, event_subtypes, event_templates, instructors, carousel_images)
3. **`setOwner()` bootstrap** — promotes the first user to owner when exactly one user exists with empty type

**Consequences**:
- Class pages/routes are **database-driven**: `utils.Classes = queries.GetClasses()` at startup; `routes/public.go` registers a route per class from that list. `seeds/classes.json` feeds the DB once — it is *not* read per request. Changing a class page URL means updating the DB (and seeds for fresh installs).
- New model → add it to the AutoMigrate list in `syncDb.go`.
- Seed dir resolves relative to the executable, falling back to cwd; `SyncDb()` fatals if missing, but package import is safe (no fatal in `init()`).

---

## File Upload Patterns

| Environment | UPLOAD_DIR | Served At |
|-------------|-----------|-----------|
| Local dev | `./upload` | `/upload/...` |
| Fly.io | `/data` (mounted volume) | `/upload/...` |

- Fiber serves uploads via `app.Static("/upload", os.Getenv("UPLOAD_DIR"))`; static assets in `public/` are served at `/public` and **copied into the Docker image** (not embedded in the binary)
- Store relative paths in the DB: `/assets/image_carousel/homepage1.jpg`, not absolute filesystem paths

Uploads are written inline by each handler (`os.MkdirAll` + `c.SaveFile` against `UPLOAD_DIR` — see `handlers/event.go`, `handlers/instructors.go`, `handlers/admin.go`). There is no shared files helper; centralizing this is architecture candidate 4's job. The old dead `services/filesService.go` was deleted (candidate 7, Dec 9 2026).

---

## Event Template System

`EventTemplate` ↔ `EventSubType` many-to-many via junction table `event_template_subtypes`:

```go
type EventTemplate struct {
	gorm.Model
	Name          string // "Tournament", "Promotional"
	StartTime     time.Time
	EndTime       time.Time
	CheckInTime   time.Time
	Description   string
	LocationID    string
	EventSubTypes []EventSubType `gorm:"many2many:event_template_subtypes;"`
}
```

Seeded subtypes: Pre-Karate, Youth & Adult, Youth, Teen & Adult, All Ages.

Admins pick a template when creating an event; it pre-fills default times (1970-01-01 placeholders for recurring events), check-in time, description with `%s` placeholders, location, and subtypes. Merging happens in `handlers/event.go` via `fmt.Sprintf` — **escape literal percent signs as `%%`** inside those format strings (live bug fixed in commit `1601d65`).

---

## Business Domain Knowledge

### Event Model (actual fields)

`models.Event`: `Title`, `Date`, `StartTime`, `EndTime`, `Location` (plain string), `PictureUrl`, `CardPicUrl`, `Alt`, `Description` (`template.HTML`), `SubType`, `RegistrationCloseDate`, `RegistrationCloseTime`.

There is **no `event_type` column and no `prerequisites` column** — categorization is via `SubType` (linked to seeded EventSubTypes) and event templates. Don't write code against fields that don't exist.

Display helpers: `SafeDescription()` (strips HTML for ICS/plain text), `GoogleDescription()`, `OutlookDescription()`, `GetCardPicUrl()` (falls back to PictureUrl).

### Class Structure

Programs by age group (from `seeds/classes.json`): Pre-Karate (4–8), Youth (9–12), Teen (13–17), Adult (18+).

A `Class` holds display info (`Name`, `Description`, `GetUrl`, ages, `Schedule` string, photos, `DisplayOrder`). Actual scheduled occurrences are **`ClassSession` rows** (`ClassName`, `Period`, `StartTime`, `EndTime`, `Location`, `IsCancelled`) grouped under a **`ClassPeriod`** date range. There is no `day_of_week`/`instructor_id` column on classes; instructors are managed separately (with `DisplayOrder` and hidden-toggle). Calendar color-coding per session type lives in `utils.ActualClasses`.

### Password Reset Flow

Implemented as the `services/passwordreset` deep module:
1. `/forgot-password` POST → handler calls `Module.Request(email, baseURL)`
2. Module creates a token via `queries.CreatePasswordResetToken(userID)` (DB row with `ExpiresAt`, `UsedAt`) and emails the link through the `Mailer` seam
3. **Enumeration-safe**: unknown accounts get an identical response — no token, no email, no error
4. `/reset-password/:token` POST → `Module.Confirm(token, newPassword, confirmPassword)` validates strength via `services/password`, then `queries.CompletePasswordReset` updates the password, marks the token used, and deletes sibling tokens **in one transaction**

The module is constructed once at startup in `routes/public.go` with `SMTPMailer`; tests swap in `MemoryMailer`. Token creation/send failures are intentionally swallowed (logged only) to prevent enumeration — an SMTP misconfiguration looks like success to users.

---

## Routes Overview

Registered in `routes/public.go`, `routes/admin.go`, `routes/owner.go`.

**Public** (no auth; user attached if logged in via `AttachUser`):

| Path | Handler | Purpose |
|------|---------|---------|
| `/` | `Home()` | Homepage: carousel, upcoming events |
| `/instructors`, `/instructors/sensei_sue` | `Instructors()`, `SenseiSue()` | Listing and bio (fixed route, **not** `:id`) |
| `/history` | `History()` | Dojo history |
| `/events/:id` | `Event()` | Event detail |
| `/requirements/:rank` | `Requirements()` | Belt requirements (10th kyu → 1st dan) |
| `/contact-us` | `ContactUs()` | Contact form |
| `/calendar`, `/calendar/:id` | `Calendar()`, `CalendarItemView()` | Calendar view, single event |
| `/gear` | `GearPage()` | Uniforms & gear |
| *(dynamic)* | `Classes()` | One route per class from `utils.Classes` (DB-seeded) at startup |

**Auth**: `/login`, `/signup` (GET+POST); `/forgot-password` (GET+POST, POST takes the passwordreset module as a handler arg); `/reset-password/:token` (GET+POST).

**Admin** (`/admin/*`, all behind `RequireAuth` — any logged-in user):
- Dashboard `/admin/` · Logout `POST /admin/logout` (yes, it lives in the admin group)
- Locations `/admin/locations/*` · Classes `/admin/classes/:id`, `/admin/calendar/:id`, `/admin/classSession*`, `/admin/classPeriod*`
- Events `/admin/events/*`, `/admin/event-templates/*`, `POST /admin/start_add_event`
- Instructors `/admin/instructors/*` (edit, add, move, toggle-hidden, upload-page-image)
- Carousel `/admin/carousel-images/*`, `/admin/upload-carousel-image` · Profile `/admin/userProfile*` · Change password `/admin/reset-password` · Gear `/admin/gear/*`

**Owner-only** (`/owner/*`, behind `RequireOwnerAuth`): `/owner/users` → `AdminUsersPage()`.

### Common Tasks

**Adding a public page**: create template following an existing page's layout → thin handler in `handlers/` → register in `routes/public.go`. No service layer needed unless fetching from DB; if so, add a queries function.

**Adding an admin feature**:
1. Model has required fields? Add them — and to the AutoMigrate list in `syncDb.go`
2. Queries functions for CRUD in `queries/`
3. Service layer if business logic exists (validation, notifications); call `utils.Invalidate*` hooks after mutations
4. Thin handler: parse, call service/query, render
5. Register in `routes/admin.go` — the group already applies `RequireAuth`. Owner-only routes go in `routes/owner.go` with `RequireOwnerAuth()`
6. Template form; rebuild CSS if new Tailwind classes are involved

**Carousel soft-delete pattern** (working admin CRUD example): `POST /admin/carousel-images/:id/remove` (soft delete, sets DeletedAt) · `/restore` · `/hard-delete`.

### Debugging Auth Bugs

1. Check logs — service/handler `log.Printf` calls include user IDs and context
2. Decode the `Authorization` cookie JWT; check `sub` and `exp` claims
3. Confirm user exists and hash matches (bcrypt via `services/password`)
4. Middleware redirects to `/` silently on failure — add temporary logging in `middleware/requireAuth.go`

Common causes: `HMAC_SECRET` unset/mismatched between environments; cookie issues (HTTPOnly, Path `/`, **no SameSite/Secure flags** — be deliberate if adding them); expired tokens (hardcoded 30 days).

---

## Testing & Commands

**Existing tests**: `services/passwordreset/passwordreset_test.go`, `services/password/password_test.go`, and `handlers/auth_test.go`. The two service tests exercise **real query code against in-memory SQLite** (`github.com/glebarez/sqlite`) rather than hand-written fake adapters — this avoids adapter-drift (fakes passing while production SQL breaks) and is the sanctioned strategy for DB-touching tests. Follow it.

Priority: services (pure logic) → queries (in-memory SQLite) → handlers (fiber `test.Ctx`, last). Test files colocate with their package.

**CI**: `.github/workflows/fly.yml` runs a gofmt check (`git ls-files '*.go' | xargs gofmt -l` must be empty), `go vet ./...`, and `go test ./... -race` on every push to main and PR. Deploys happen **only** via manual workflow dispatch, gated on green tests. Keep the suite fast and passing; run `gofmt -w` before committing — unformatted files fail the build.

```bash
go run main.go             # dev server (auto-migrates and seeds)
go test ./... -race        # matches CI exactly; suite is tiny
gofmt -l $(git ls-files '*.go')   # same check as the CI gate; gofmt -w to fix
go vet ./...               # static analysis (CI gate)
npx tailwindcss -i ./src/input.css -o ./public/css/main.css   # rebuild CSS
```

---

## Deployment & Environment

### Fly.io (`fly.toml`)

App `shinkyu-shotokan-website`, region `sjc`. Postgres is a separate Fly app over flycast (`DB_HOST = shinkyu-shotokan-website-db.flycast`). `UPLOAD_DIR = /data` with persistent volume; `PORT = 8080`; machines auto stop/start, min 0.

- Build args pin `GO_VERSION` — **keep in sync with the `go` directive in `go.mod`** (currently 1.26)
- Dockerfile copies `public/`, `templates/`, `seeds/` into the runtime image — read from disk at runtime, not embedded
- Secrets via `fly secrets`: `HMAC_SECRET` (`openssl rand -hex 32`), `SMTP_HOST/PORT/USERNAME/PASSWORD/FROM`. DB username/name/port are env in fly.toml; password via secrets

### Local Development

1. Copy `.env.example` → `.env` and fill in real values — one file configures both the app (godotenv; fatals if `DB_HOST`, `DB_NAME`, or `DB_PASSWORD` missing) and compose (docker-compose reads `.env` automatically for `${...}` interpolation). Gotcha: `env_file:` in a compose file injects variables into the *container* but does NOT feed `${...}` interpolation — don't use it for credentials
2. `docker compose -f docker-compose.dev.yml up -d` — postgres:16-alpine, port from `DB_PORT` (podman: `podman compose` works the same way)
3. `go run main.go` — AutoMigrate + seeding happen automatically on startup

---

## What to Avoid (Anti-Patterns)

### ❌ Don't Add Logic to Handlers

**Bad**:
```go
func CreateEvent(c *fiber.Ctx) error {
	var req CreateEventRequest
	if err := c.BodyParser(&req); err != nil {
		return c.Status(400).JSON(fiber.Map{"error": "invalid"})
	}
	if len(req.Title) < 3 { // business rule in handler = bad
		return c.Status(400).JSON(fiber.Map{"error": "Title too short"})
	}
	initializers.DB.Create(&event) // DB access in handler = known debt, don't add more
	return c.JSON(event)
}
```

**Good**:
```go
func CreateEvent(c *fiber.Ctx) error {
	var req CreateEventRequest
	if err := c.BodyParser(&req); err != nil {
		return handleHTMXError(c, 400, "Invalid request")
	}

	event, appErr := services.CreateEvent(req) // validation happens here
	if appErr != nil {
		return handleHTMXError(c, appErr.Code, appErr.Message)
	}

	return c.Redirect("/admin/events/" + strconv.FormatUint(uint64(event.ID), 10))
}
```

### ❌ Don't Mix Concerns Across Layers

Handlers don't query DB directly; services don't render templates or set cookies; queries don't validate business rules, import Fiber, or send email. Existing violations are debt, not precedent.

### ❌ Don't Trust the Docs Blindly (Including This One)

- Verify claims against code before acting on them — this file has drifted before
- `docs/architecture-review-2026-12-04.md` is fact-checked and current; `ARCHITECTURE_AUDIT_SUMMARY.md` is a stale historical plan
- If you find this file inaccurate, fix it in the same change

### ❌ Don't Over-Engineer Early

This is a dojo management site, not AWS. Avoid: microservices (monolith is fine); Redis/queues until scaling problems exist; complex caching (in-memory + TTL works); full test coverage on day one; hand-written fake adapters when in-memory SQLite through real query code works.

### ❌ Don't Ignore the Business Context

Karate instructors and dojo staff are the real users:
- Correctness beats performance — a parent checking class times shouldn't hit dead ends
- Mobile-friendly (parents look up times on phones); reliable on flaky connections (schedules checked at tournaments without WiFi)
- Respect tradition — no dramatic UI changes that confuse long-time students