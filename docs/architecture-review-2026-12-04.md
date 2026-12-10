# Architecture review — shinkyuShotokanWebsite

**Original review:** December 4, 2026 · ~5,100 lines of Go · zero test files at the time · no GLOSSARY.md or ADRs yet
**Status update:** December 9, 2026 — candidate 2 committed & pushed; CI deploy gate added; dependency triage done (item F); **candidate 7 deleted**; **housekeeping closed (item D)**; post-review work logged under Additional items.

> Converted from `architecture-review-20261204-123658.html`. The original claims were fact-checked on Dec 8: line counts, dead-code findings, and call-site numbers all held up (within snapshot drift).

## Status legend

| Badge | Meaning |
|---|---|
| ✅ Done | Implemented, tested, committed & pushed |
| 🟡 Partially started | Some of the work landed; the rest is backlog |
| ⬜ Backlog | Not started |

---

## Top recommendation (as originally written)

**Candidate 2 — Rebuild password reset as one deep module.** Smallest scope, densest friction fix: it deletes dead code, reverses the query→Fiber/SMTP inversion, collapses four copies of the password policy into one, and makes the flow testable through a single interface — all without touching the other 41 handler DB call sites. Do candidate 7 first as a free warm-up; treat candidate 1 (the database seam) as the strategic follow-on, applied domain by domain once this pattern is proven.

**Update (Dec 9):** Candidate 2 is committed (`3b3d0f5`) and pushed, with the event.go `%%` bug fix split into its own commit (`1601d65`). Candidate 7 was skipped (still backlog); candidate 5 got a partial fix along the way. Work done since the original review lives under **Additional items** below.

---

## 1 · Give the database a seam ⬜ Backlog

*Confidence: Strong · ports & adapters*
`initializers/connectToDb.go` · `utils/globals.go` · `queries/*.go` · `handlers/calendar.go` (+41 more call sites)

**Before — one global, ~130 reach-throughs** (verified Dec 8: 120 matches across 20 files)

```mermaid
flowchart TB
  H["handlers (7 files)"] -->|"42 direct calls"| DB[("initializers.DB global")]
  Q["queries package"] --> DB
  SV["services/auth"] --> DB
  H -.->|"bypassed, optional"| Q
  linkStyle 0 stroke:#dc2626,stroke-width:2px;
```

**After — one interface per domain.** A repository module per domain behind a small interface (`find · save · delete` — one method per need), with two adapters making the seam real: GORM adapter (production) and in-memory adapter (tests).

**Problem.** `initializers.DB` is a global that ~130 call sites across 21 files reach through; with no seam, nothing DB-touching can be tested without a live Postgres and boot-order choreography.

**Solution.** One repository module per domain behind a small interface; handlers and the queries package become callers, tests get an in-memory adapter.

- tests swap the adapter
- locality: SQL lives in one place
- 42 handler call sites collapse
- boot order stops mattering

> **Note from the Dec 8 verification:** the passwordreset implementation (candidate 2) took a *different* testing approach than this card suggests — real query code exercised against in-memory SQLite (`glebarez/sqlite`) rather than hand-written fake adapters. That avoids the adapter-drift risk (fakes passing tests while production SQL breaks). If candidate 1 proceeds, consider the test-DB approach as the default and revisit whether per-domain repository interfaces earn their keep at this scale.

---

## 2 · Rebuild password reset as one deep module ✅ Done (committed `3b3d0f5`, pushed)

*Confidence: Strong · in-process*
`services/auth/passwordReset.go` (dead, now deleted) · `handlers/auth.go:154–236` (live clone, now removed) · `queries/userQueries.go:42–59` · `services/emailService.go` (deleted) · `handlers/userHandler.go`

**Before — the flow scattered across 3 files, 2 directions**

```mermaid
flowchart TB
  FP["ForgotPassword handler"] --> CPT["CreatePasswordResetToken — queries package"]
  CPT ==>|"sends email inline"| SMTP["SendPasswordResetEmail → SMTP"]
  RP["ResetPasswordTokenPost handler"] --> CLONE["inline clone: validate, bcrypt, save, delete ×3"]
  DEAD["services/auth.ResetPassword — full flow, 0 callers"]:::dead
  classDef dead fill:#e7e5e4,stroke:#a8a29e,color:#78716c,stroke-dasharray:4 4;
  linkStyle 1 stroke:#dc2626,stroke-width:2px;
```

Password policy was defined 4× (signup.go, passwordReset.go, userHandler.go, auth.go handler) · bcrypt cost 10 hardcoded at 5 sites.

**After — one module, two calls.** `services/passwordreset.Module` owns the flow behind `Request` / `Validate` / `Confirm`. Inside: token store · entropy policy (once) · bcrypt · sibling-token cleanup. Email sits at a seam — the `Mailer` interface — with an SMTP adapter (`SMTPMailer`) for production and an in-memory adapter (`MemoryMailer`) for tests.

**Problem.** The query layer imported Fiber and sent SMTP email inline; the service implementation was dead while the handler carried a copy-pasted clone, so no single file showed the whole flow.

**Solution.** One module owns request-and-confirm behind two calls; email sits at a seam with an SMTP adapter and an in-memory adapter for tests.

- one interface, one test surface
- policy defined once
- delete dead clone + query-layer email
- two adapters justify the seam

### Verification results (Dec 8)

Every requirement of this card is met:

| Requirement | Status | Where |
|---|---|---|
| One module owns request + confirm | ✅ | `services/passwordreset/passwordreset.go` — `Request`, `Validate`, `Confirm` on a `Module` wired once at startup (`routes/public.go`) |
| Entropy policy defined once | ✅ | `services/password/password.go` — `minEntropyBits = 60`; all four former sites (signup, change-password, reset handler, reset module) now call `password.Validate` / `password.Hash` |
| Bcrypt cost in one place | ✅ | `bcryptCost = 10` in the password package only |
| Email at a seam, two adapters | ✅ | `Mailer` interface; `SMTPMailer` (prod), `MemoryMailer` (tests) |
| Query-layer email/Fiber inversion reversed | ✅ | `queries/userQueries.go` no longer imports Fiber or the root services package; `CreatePasswordResetToken(userID)` returns `(token, error)` and sends nothing |
| Dead code deleted | ✅ | `services/auth/passwordReset.go` (96 lines) and `services/emailService.go` (58 lines) removed; zero stale references remain (`go build`, `go vet` clean) |
| Testable through one interface | ✅ | 8 tests in `passwordreset_test.go` + `password_test.go`, all passing. Coverage: known/unknown account (enumeration-safe), blank email, happy path (hash verified via bcrypt compare, token consumed, reuse rejected), mismatched passwords, weak password (token *not* consumed), expired token, supersede-on-re-request |

**Bonus fixes that landed with this work (beyond the card's scope):**

1. **Atomic reset.** `CompletePasswordReset` wraps password update + token mark-used + sibling cleanup in a single GORM transaction. The old handler did three non-atomic writes — a crash between them could leave a used token still valid or a password changed without invalidation.
2. **Import-safe initializers (partial candidate 5).** `syncDb.go`'s `init()` no longer calls `log.Fatalf` on a missing seed directory; the fatal moved into `SyncDb()` itself, so test binaries can import the package safely.
3. **Unrelated drive-by bug fix.** `handlers/event.go:503` — `height="70%"` → `height="70%%"` inside an `fmt.Sprintf` template. The unescaped `%` was being parsed as a format verb, corrupting the tournament registration link's SVG and shifting positional date arguments. This was a live rendering bug; it was split into its own commit (`1601d65`) so it stays bisectable and revertible independently of the auth refactor.

**Remaining notes:**

- Landed as `3b3d0f5` (refactor) + `1601d65` (event.go fix); pushed to main. Production deploy still pending — deploys are now manual via workflow_dispatch (see Additional items, A).
- `Module.Request` intentionally swallows token-creation and email-send failures (logs only, returns nil) to prevent enumeration — operationally, an SMTP misconfiguration will look like success to users and surface only in logs. Acceptable trade-off; documented in the code comment.
- Handler-level tests don't exist yet, but the handler closures are now thin parse-and-render wrappers over tested module calls.

---

## 3 · Deepen the calendar view ⬜ Backlog

*Confidence: Worth exploring · in-process*
`handlers/calendar.go:58–151` · `structs/calendar.go` · `utils/globals.go` (TZ)

**Before — date math inside the HTTP handler.** The `Calendar` handler does month-grid date math (:58–72), pads weeks Sun → Sat, buckets events and sessions via two timezone paths, applies hardcoded colors + title tie-breaker. `time.LoadLocation` is reloaded locally, ignoring `utils.TZ`.

**After — pure module, testable through its interface.** Handler parses → renders only. A Calendar View module takes month + events + sessions in and returns a week grid; inside: month grid · day bucketing · color rules · one TZ path.

**Problem.** Month-grid date math, day bucketing, and color-coding run inside the HTTP handler with two inconsistent timezone paths (raw event dates vs. sessions converted to `utils.TZ`).

**Solution.** Extract a pure calendar view module: month + events + sessions in, week grid out; the handler parses and renders only.

- date math becomes testable
- one timezone path
- handler shrinks to parsing
- leverage: same grid feeds admin + public views

---

## 4 · Give event content a home ⬜ Backlog

*Confidence: Worth exploring · local-substitutable*
`handlers/event.go` (561 lines) · `models/Event.go` (`filesService` was deleted by candidate 7; upload paths are now handler-local debt)

**Before — one handler fans out into everything.** `StartAddEvent` (165 lines) does Sprintf template merge with positional args, tournament number + ordinal suffixes, `createEventIcs` → disk write with unsanitized filename, photo walk ×2 directories, and inline upload reading `os.Getenv("UPLOAD_DIR")` 16×. ICS generation duplicates `models.Event.SafeDescription`.

**After — call-graph collapse.** Handler parses → responds. One Event Content module absorbs template merge · tournament numbering · ICS generation · photo discovery · upload paths behind a small interface — one sanitization rule, one TZ path. (`filesService` no longer exists as an option — candidate 7 deleted it; uploads are handler-local.)

**Problem.** Template merging, tournament numbering, ICS generation, HTML stripping (duplicated with `models.Event.SafeDescription`), and photo walking all live in the handler file; uploads read `UPLOAD_DIR` from env 16 times.

**Solution.** One event content module absorbs merging, ICS generation, and photo discovery behind a small interface; uploads get one owner instead of ~6 inline copies (filesService was already deleted by candidate 7).

- sanitization rule lives once
- photo walk testable with temp dir
- 16 env reads collapse to one seam
- locality: content rules in one module

---

## 5 · Split syncDb into migration and seeding 🟡 Partially started

*Confidence: Worth exploring · local-substitutable*
`initializers/syncDb.go` (394 lines at review time; 401 now)

**Before — four responsibilities fused, fatal on import.** One file held `init()` with seed-dir discovery that called `log.Fatalf` and could kill the process on import, AutoMigrate ×14 models, six copy-pasted seed functions + local DTO structs duplicating model fields, and `setOwner()` — an ownership business rule spanning two packages.

**After — three modules, no import-time side effects.** Migration module (AutoMigrate only) · Seeding module (one generic seed over JSON files — six copies collapse into one implementation) · Owner bootstrap called explicitly at startup, not smuggled in seeding order. Importing any of these is safe: no `log.Fatalf` in `init()`.

**Problem.** One file fuses schema migration, six copy-pasted seed functions, an owner-promotion business rule, and a `log.Fatalf` in package `init()` — merely importing the package can kill the process.

**Solution.** Separate modules for migration, seeding (one generic function over JSON files), and owner bootstrap called explicitly at startup.

- import is safe
- six seeds collapse to one
- fatal errors leave init()
- DTO duplication disappears

### Verification results (Dec 8)

- ✅ **"Import is safe" landed** as a side effect of candidate 2: `init()` now logs instead of `log.Fatalf` on a missing seed directory; the fatal moved into `SyncDb()`. This was needed so test binaries could import `initializers` without a seeds folder.
- ⬜ **Not done:** migration/seeding split, generic seed function (six copies remain), owner bootstrap extraction, DTO duplication.

---

## 6 · Let the cache module own its keys ⬜ Backlog

*Confidence: Speculative · in-process*
`packages/cache/memory.go` · `queries/cache.go` · `utils/cacheHooks.go` · `handlers/event.go:25,71`

**Before — stringly-typed keys split across 3 packages.** Keys written as plain strings in `queries/`, deleted in `utils/cacheHooks.go`, read with unchecked type assertions in handlers. Renaming a key needs coordinated edits with no compile-time safety.

**After — keys and value types live inside the module.** The cache module owns key names + their value types; typed access at the interface. Inside (faded): TTL · cleanup goroutine · invalidation — renaming stays compile-checked.

**Problem.** Cache key names are stringly typed and split across three packages — written in `queries/`, deleted in `utils/cacheHooks.go`, read with unchecked type assertions in handlers; renaming a key needs coordinated edits with no compile-time safety.

**Solution.** Keys and their value types live inside the cache module's interface; invalidation becomes internal to the module.

- renames stay compile-checked
- assertions move behind the seam
- invalidation gains locality

---

## 7 · Delete what fails the deletion test ✅ Done (Dec 9)

*Confidence: Strong · in-process*
`services/filesService.go` · `utils/globals.go` (Events) · `queries/classPeriodQueries.go:9` · `handlers/calendar.go:18–22` · `main.go:20`

**Before — surface area that earns nothing.** Verified Dec 8, re-verified Dec 9 before deleting — all findings held:

| Item | Finding |
|---|---|
| `services/filesService.go` | dead — both branches identical, 0 callers (confirmed: zero references) |
| `utils.Events` | dead — zero readers (confirmed: written in `globals.go`, never read elsewhere) |
| `GetClassPeriodByName` | dead — no callers (confirmed: definition only) |
| handlers `CalendarDay` | shallow — shadows `structs.CalendarDay` |
| `main.MainCache` | shallow — exported global, used once |

**After — deletion test: complexity vanishes.** Delete all five. No complexity reappears at any call site — that is the deletion test passing in reverse. The interface shrinks; nothing deepens, because nothing was deep.

**Problem.** Five modules are dead or shallow: filesService's two branches are identical with zero callers, `utils.Events` has no readers, plus a dead query, a shadowed struct, and an exported global used once.

**Solution.** Delete them; make `MainCache` local. Nothing to replace — the deletion test says complexity simply vanishes.

- less surface to learn
- no phantom implementations
- free warm-up before bigger refactors

### Verification results (Dec 9)

| Item | Status | Detail |
|---|---|---|
| `services/filesService.go` | ✅ deleted | Identical branches confirmed; zero callers (all upload sites call `os.MkdirAll`/`c.SaveFile` directly). File removed. |
| `utils.Events` | ✅ deleted | Global declaration and its 4-entry placeholder assignment removed from `globals.go`. Also removed **`structs/Event.go`** — deleting its only consumer orphaned the type (the deletion test applied one level deeper). Zero template or handler references existed. |
| `GetClassPeriodByName` | ✅ deleted | Definition-only confirmed; removed from `classPeriodQueries.go`. Its sibling `GetClassPeriodById` stays (one live caller in `CalendarItemView`). |
| handlers `CalendarDay` | ✅ deleted | The local struct was fully shadowed: every use site already referenced the qualified `structs.CalendarDay`. Type declaration removed from `calendar.go`. |
| `main.MainCache` | ✅ made local | Package global replaced with a local `appCache` inside `init()`; the only consumer was `queries.InitCache(...)` in the same function. |

**Gate results:** `go build`, `go vet`, and `go test ./...` all clean after deletion; residual-reference greps return zero hits (only the legitimate `structs.CalendarDay` remains). No runtime behavior change — every deleted item was unreachable or write-only. One incidental improvement: `services/filesService.go` was one of the 6 unformatted files in item D; its removal leaves 5.

---

## Additional items (Dec 8–9, post-review)

Work identified during implementation review and follow-up discussion that wasn't in the original seven candidates.

### A · CI deploy gate ✅ Done (`d72c54c`)

`.github/workflows/fly.yml` replaced auto-deploy-on-push with a gated flow: push to main and pull requests run `go vet` + tests only; production deploys happen exclusively via manual **Run workflow** (workflow_dispatch), where the deploy job `needs:` the test job — Fly only ever sees green code. Go version tracks `go.mod`; deploy keeps its concurrency group. Rollback stays on Fly's side (`fly releases` / `fly rollback`).

### B · Audit `htmlRender` for XSS ⬜ Backlog

`main.go:46-48` registers an `htmlRender` template function that returns raw `template.HTML` with zero escaping. Verified usage: `templates/navbar.html:16` and `hamburger_menu.html:17` pipe `.Name` through it. If nav item names are ever admin-editable, that's a stored-XSS vector into every page. Audit where those names come from; if they're seed-only, document the constraint so it stays true.

### C · Be deliberate about AutoMigrate in production ⬜ Backlog (overlaps candidate 5)

`syncDb.go` runs AutoMigrate across ~14 models on **every startup** against the production database. GORM's AutoMigrate adds columns and indexes but won't safely handle renames, type changes, or constraint changes — with no rollback path. At minimum: document which schema changes are safe vs. require manual SQL; ideally move to numbered migration files once the schema stabilizes. Fold into candidate 5's migration/seeding split when that happens.

### D · Housekeeping ✅ Done (Dec 9)

- ✅ `.DS_Store` / `public/.DS_Store` untracked and ignored (`fa5bf4c`).
- ✅ **gofmt gate — resolved as fix-then-gate.** All six remaining unformatted files made clean (`b3cbe91`; formatting-only, zero behavior change), then a CI step fails the build listing any unformatted tracked `.go` file (`2e5e759`). The gate uses `git ls-files | xargs gofmt -l`, so local artifacts like `.worktrees/` never matter on checkout.
- ✅ **`-race` in CI** — adopted (`2e5e759`). Suite is three packages (~3s), race cost negligible; full `-race` run verified locally before wiring it in. AGENTS.md's "standard command" note now matches what CI actually runs.
- ✅ **Ignored listen error** — `app.Listen`'s return is now checked and `log.Fatalf`s with the port and cause (`d55c8ef`), matching how `ConnectToDb` reports startup failures. A failed bind no longer exits silently.

### E · Decide the testing strategy for DB-touching code ⬜ Decision pending (informs candidate 1)

The passwordreset tests proved in-memory SQLite (`glebarez/sqlite`) through **real query code** works well here, sidestepping fake-adapter drift (fakes passing tests while production SQL breaks). Standardize on test-DB before candidate 1 proceeds — it makes the database seam smaller ("move DB access behind interfaces for testability") rather than "build fake adapters per domain."

### F · Dependency vulnerability triage ✅ Done (Dec 9)

Dependabot flagged 38 alerts at first scan (7 critical). Final state verified against the live alert API:

- ✅ **Criticals closed** — zero remain. The x/crypto series and `cross-spawn` advisories auto-resolved as *fixed* when `4470ed6`/`fa5bf4c` landed on main. (An earlier note here claimed "~30 open alerts, 3 critical" after a re-scan; that count never matched the current tree.)
- ✅ **Go deps bumped to patched versions** — `github.com/gofiber/fiber/v2` v2.52.12 → v2.52.14 and `github.com/jackc/pgx/v5` v5.9.0 → v5.9.2 (indirect, via GORM's postgres driver). Both bump-only patches; build/vet/`-race` tests clean.
  - Reachability check before acting: zero calls to `AutoFormat`/`Format`/`BalancerForward` in the codebase, and GitHub's reachability analysis independently marks both fiber advisories *disabled*. No raw SQL (`.Raw(`/`.Exec(`) or dollar-quoted literals anywhere — pgx alert #33 is defense-in-depth here; all queries are GORM-parameterized.
  - Alerts close automatically once the bumps land on main.
- ✅ **npm alerts resolved by removal, not a major bump** — `glob` and `minimatch` were declared in `package.json` but used nowhere (no imports, no npm scripts exist; CSS build is plain `npx tailwindcss`). All four remaining moderate advisories required breaking majors (glob → 13+, minimatch → 11+). Removed both deps instead: `npm audit` now reports 0 vulnerabilities and the lockfile carries no copies of either package. Supersedes the earlier "accepted as dev-only build tools" note — they were dead weight, not tools in use.

---

## Suggested order from here

1. ~~Triage the critical Dependabot alerts~~ ✅ Done via item F — nothing critical remains open.
2. ~~Candidate 7~~ ✅ Done (Dec 9) — all five deleted (+ the orphaned `structs/Event.go`); one unformatted file cleared as a side effect.
3. **Item B (`htmlRender` XSS audit)** — small scope, real security question. Next up.
4. **Candidate 5 remainder + item C** — migration/seeding split next time schema work comes up.
5. **Candidates 3/4** when touching calendar or event code for other reasons.
6. **Candidate 1** strategically, domain by domain — after the testing-strategy decision (item E) is recorded.

---

*Vocabulary: module · interface · implementation · depth · seam · adapter · leverage · locality — per the codebase-design skill. No GLOSSARY.md or ADRs exist yet; none of these candidates contradict recorded decisions.*