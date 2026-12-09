# Architecture review — shinkyuShotokanWebsite

**Original review:** December 4, 2026 · ~5,100 lines of Go · zero test files at the time · no GLOSSARY.md or ADRs yet
**Status update:** December 8, 2026 — implementation status verified against the working tree (see each candidate below).

> Converted from `architecture-review-20261204-123658.html`. The original claims were fact-checked on Dec 8: line counts, dead-code findings, and call-site numbers all held up (within snapshot drift).

## Status legend

| Badge | Meaning |
|---|---|
| ✅ Done | Implemented and verified in the working tree (commit pending) |
| 🟡 Partially started | Some of the work landed; the rest is backlog |
| ⬜ Backlog | Not started |

---

## Top recommendation (as originally written)

**Candidate 2 — Rebuild password reset as one deep module.** Smallest scope, densest friction fix: it deletes dead code, reverses the query→Fiber/SMTP inversion, collapses four copies of the password policy into one, and makes the flow testable through a single interface — all without touching the other 41 handler DB call sites. Do candidate 7 first as a free warm-up; treat candidate 1 (the database seam) as the strategic follow-on, applied domain by domain once this pattern is proven.

**Update (Dec 8):** Candidate 2 is implemented in the working tree and verified — see below. Candidate 7 was skipped (still backlog); candidate 5 got a partial fix along the way.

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

## 2 · Rebuild password reset as one deep module ✅ Done (uncommitted, verified Dec 8)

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
3. **Unrelated drive-by bug fix.** `handlers/event.go:503` — `height="70%"` → `height="70%%"` inside an `fmt.Sprintf` template. The unescaped `%` was being parsed as a format verb, corrupting the tournament registration link's SVG and shifting positional date arguments. This was a live rendering bug; it deserves its own line in the commit message (or its own commit).

**Remaining notes:**

- Work is **uncommitted**. Commit before anything else touches this tree.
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
`handlers/event.go` (561 lines) · `models/Event.go` · `services/filesService.go` (dead — still present, see candidate 7)

**Before — one handler fans out into everything.** `StartAddEvent` (165 lines) does Sprintf template merge with positional args, tournament number + ordinal suffixes, `createEventIcs` → disk write with unsanitized filename, photo walk ×2 directories, and inline upload reading `os.Getenv("UPLOAD_DIR")` 16×. ICS generation duplicates `models.Event.SafeDescription`.

**After — call-graph collapse.** Handler parses → responds. One Event Content module absorbs template merge · tournament numbering · ICS generation · photo discovery · upload paths behind a small interface — one sanitization rule, one TZ path. `filesService` becomes the real upload adapter or gets deleted.

**Problem.** Template merging, tournament numbering, ICS generation, HTML stripping (duplicated with `models.Event.SafeDescription`), and photo walking all live in the handler file; uploads read `UPLOAD_DIR` from env 16 times.

**Solution.** One event content module absorbs merging, ICS generation, and photo discovery behind a small interface; filesService becomes the real upload adapter or gets deleted.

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

## 7 · Delete what fails the deletion test ⬜ Backlog (not started)

*Confidence: Strong · in-process*
`services/filesService.go` · `utils/globals.go` (Events) · `queries/classPeriodQueries.go:9` · `handlers/calendar.go:18–22` · `main.go:20`

**Before — surface area that earns nothing.** Verified Dec 8 — all still present:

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

---

## Suggested order from here

1. **Commit candidate 2** (with the event.go `%%` fix called out in the message, or split into its own commit).
2. **Candidate 7** — still the cheapest win; ~30 minutes of deletions.
3. **Candidate 5 remainder** — the import-safety half is done; the migration/seeding split is next time the schema work comes up.
4. **Candidates 3/4** when touching calendar or event code for other reasons.
5. **Candidate 1** strategically, domain by domain — and decide first whether repository interfaces or test-DB-backed queries (the approach candidate 2 proved out) fit this codebase better.

---

*Vocabulary: module · interface · implementation · depth · seam · adapter · leverage · locality — per the codebase-design skill. No GLOSSARY.md or ADRs exist yet; none of these candidates contradict recorded decisions.*