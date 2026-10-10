# Group Bot Optimization

Baseline: `0df7963886b7080f6e21d04864ab452eb0cada57`.
Branch: `feat/group-moderation-reliability`. Direct merge and push; no PR.
Production has not been changed during this implementation.

This is an implementation ledger, not a completion claim. "Implemented"
requires final integration, race and browser regression before release.

| Plan item | Current state | Remaining work |
| --- | --- | --- |
| 1 | Implemented | Final snapshot regression |
| 2 | Implemented | Low-confidence/uncertain results retain messages, persist review tickets, notify admins and support once-only Dashboard resolution |
| 3 | Implemented | Disabled Telegram account regression |
| 4 | Implemented | Message version checks for asynchronous AI |
| 5 | Implemented | Preserve order when AI moves to separate workers |
| 6 | Implemented | Unknown/foreign command browser and bot regression |
| 7 | Implemented | Superseded attempt regression |
| 8 | Implemented | Current attempt, group and member rechecks; frozen completion recovery tested |
| 9 | Partial | Validate every configuration duration at write time |
| 10 | Partial | Member concurrency locks/expired snapshot handling implemented; broader restore regression pending |
| 11 | Implemented | Persisted intents, current state reconciliation and conflict regression passed |
| 12 | Partial | Atomic warning revocation and escalation recovery |
| 13 | Implemented | Fresh callback/operator/backend checks; revocation and unknown permission tests passed |
| 14 | Implemented | Separate grant UI/API; sync preserves manual decisions and grants no new backend access |
| 15 | Implemented | Persistent anonymous confirmations and trusted edited results; restart/concurrent callback regression passed |
| 16 | Partial | Verification completion, join event dedupe and known-state mutation reconciliation implemented; general action recovery pending |
| 17 | Implemented | Persistent content jobs, per-group ordering, cross-group workers, panic recovery, message-version guards and lease-aware retries |
| 18 | Partial | Show cleanup success/failure/skipped counts |
| 19 | Implemented | Failure queue interface and lease regression |
| 20 | Implemented | Shared leave transition event keys, active-to-left checks and disabled-group regression passed |
| 21 | Implemented | Shared transactional service, request generations, versioned policy changes, durable leave state and visible failures; concurrency/429 regression passed |
| 22 | Implemented | Provider/hostname/action/time/replay regression |
| 23 | Partial | Validate required channel permissions before enabling |
| 24 | Partial | Refresh pending state and network/browser regression |
| 25 | Partial | Abort stale loads and disable unloaded forms |
| 26 | Partial | Settings versioning/incremental writes implemented; remaining specialized table forms need versions |
| 27 | Implemented | Pagination/import/export browser regression |
| 28 | Implemented | Explicit priority, server preview, per-user reply cooldown, normalized matching and bounded compiled regex cache |
| 29 | Implemented | Internal connection test, timeout, daily budget, circuit breaker, persisted result reuse and context TTL |
| 30 | Partial | Settings whitelist/types/cross-field constraints and inheritance implemented; batch preview pending |
| 31 | Implemented | Last super administrator and password regression |
| 32 | Partial | Recent identity UI and atomic session revocation implemented; final session/browser regression pending |
| 33 | Implemented | Explicit 7-day default/90-day maximum range and database aggregation for verification, moderation and AI metrics |
| 34 | Partial | Setup secret redaction/atomic setup and replacement UI implemented; asset regression pending |
| 35 | Partial | Core indexes and cooldown/context bounds added; scheduled retention maintenance remains |
| 36 | Pending | Business health/metrics, CI and recovery runbook |
| 37 | Pending | Raid alerts and manual protection |
| 38 | Pending | Observation period and repeated advertisement observation |
| 39 | Partial | Persistent AI review tickets and once-only resolution added; user report evidence/appeals remain |
| 40 | Partial | Migration, topic rules and capability-aware commands |

## Verification

- Portable Go and Node installed outside the repository.
- Go unit tests and vet passed before the latest API additions.
- Isolated MySQL tests passed for verification, moderation, expiry,
  snapshot immutability, concurrent decisions and queue fairness.
- Frontend production build passed before the latest question manager edits.
- MySQL completion retry and scheduled permission crash/conflict tests passed.
- Remote SSH closed connections during tests; local isolated MySQL 8.4 now used.
- Final race tests, browser tests, deployment and 24-hour observation pending.
- Persistent confirmation edit-failure/restart/concurrent-click and leave-event tests passed twice on isolated MySQL.

## Release Gate

Back up the database, deployment configuration and old images before each
production release. Use additive migrations. Start with a test group and
one-group observation for 24 hours before wider rollout. Keep one Bot instance.
Revert code with `git revert`; database rollback requires stopped writes and
verified backups. Never purge unfinished tasks.
