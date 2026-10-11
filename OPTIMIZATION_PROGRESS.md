# Group Bot Optimization

Original baseline: `0df7963886b7080f6e21d04864ab452eb0cada57`.
Implementation branch: `feat/group-moderation-reliability`.
Delivery: verified phase commits, direct merge/push to `main`, no PR.

Updated: 2026-10-11. API/Bot commit `8bc5596` and frontend commit `955f3b0`
are deployed to production. Dashboard date-range styling and tab alignment were
verified on desktop/mobile. Eight historical NULL-protection failures (six in
the reported group) were backed up and retried under their original update IDs;
all completed and generated verification records. Group notifications succeeded;
Telegram rejected private delivery with 403, preserved in the action ledger.
The owner explicitly authorized immediate deployment while deferring real
Telegram group testing and the 24-hour observation. Database backup restoration,
all 34 migrations, service readiness and public security checks passed. These
checks do not replace real-group acceptance. See `docs/PRODUCTION_RELEASE.md`.

| Item | Implementation | Local Evidence / Boundary |
| --- | --- | --- |
| 1 | Frozen question/options/answer/threshold snapshots; full answer-set validation | MySQL snapshots, altered questions, forged/partial answers and concurrent decisions |
| 2 | Strict AI output, default 0.90 gate, retain uncertain messages, administrator review | AI result validation and durable review workflows |
| 3 | Disabled accounts remain disabled for Telegram login | Authentication regression; sessions check current account state |
| 4 | Edited text/captions/entities reviewed with content-version guards | Message-version and stale-worker MySQL regressions |
| 5 | Message controls, detection, AI and replies execute in order | Content jobs retain group ordering; replies do not terminate moderation |
| 6 | Only recognized commands addressed to this Bot are consumed | Unknown/foreign command Bot regressions |
| 7 | One current verification pointer per group/member; old attempts superseded | MySQL attempt-generation regression |
| 8 | Shared verification lock, durable decision and recoverable completion | Approval/decline/expiry concurrency and restart/notification recovery |
| 9 | Explicit permanent actions; temporary restriction 60 seconds to 30 days | Runtime/write-time boundaries and invalid/overflow keyword durations |
| 10 | Prior/applied member permissions intersect current group policy | Restore conflict/crash regressions; changed restrictions pause restoration |
| 11 | Schedule signature includes configuration; persisted restoration intent | MySQL intent recovery, changed configuration and permission conflicts |
| 12 | Atomic warning events and durable revocations for all sources | Frozen escalation, once-only count, specific reversal and restart recovery |
| 13 | Unknown authority prevents destructive actions; current actors/targets rechecked | Live grant/operator/target regressions; rechecks inside operation locks |
| 14 | Separate notification/management/backend grants; sync preserves manual decisions | MySQL grant sync and session revocation regressions |
| 15 | Trusted own result-message IDs; persistent anonymous confirmation | Edit failure, restart and concurrent callback regression |
| 16 | Per-step action ledger, frozen Telegram payloads and outcome reconciliation | Duplicate/retry/timeout tests; notifications do not promise exactly-once delivery |
| 17 | Persistent due times/owner leases, fair queue, isolated AI and panic recovery | MySQL fairness/lease/stale-message tests; single Bot instance enforced |
| 18 | Full/targeted cleanup differentiated; success/failure/skipped counts | `/dban` mode and deletion boundary regressions |
| 19 | Deletion renews leases, honors retry_after, exposes permanent failures | Deletion lease/retry and administrator failed-task regression |
| 20 | Shared membership-transition keys and enabled-group checks | Two-update leave dedupe and disabled-group regression |
| 21 | Shared versioned group-guard decisions and durable failed exits | Concurrent approval, changed policy and 429/restart regressions |
| 22 | Server provider, hostname/action/time/replay checks and rate limiting | Captcha validation/replay; browser script failure/retry |
| 23 | Channel permission check before enablement; explicit membership errors | API permission and terminal polling tests; real channel deferred |
| 24 | Empty-bank error, drafts, restored captcha, network retry, approval polling | Desktop/mobile Mini App recovery and terminal states |
| 25 | Group-keyed views, cancelled prior reads and loading guards | Actual rapid-switch/late-response desktop/mobile regression |
| 26 | Duplicate guard, error/draft protection, confirmations, versioned configuration patches | MySQL 409/rollback; browser conflicts and simultaneous writes |
| 27 | Pagination/search, correct-index remap, import preview/export | 101st question and option-removal browser tests; API validation |
| 28 | Priority, normalized preview, regex cache and durable reply cooldown | Matching/cache/preview tests and MySQL cooldown behavior |
| 29 | Safe connection test, timeout, budget, breaker, cached results and context TTL | Safe egress/AI tests; production provider connectivity deferred |
| 30 | Whitelist/types/cross-field validation, inheritance and atomic bulk defaults | Stale-batch rollback; browser preview retained on conflict |
| 31 | Passwords 16-72 bytes, hash errors, last active super-admin protection | Auth tests and account mutation locks/transaction checks |
| 32 | Server sessions/revocation, recent Passkey identity check, login rate limiting | Session/auth/API tests; upgrade requires fresh login |
| 33 | Explicit time-range database aggregates and unified actions/results/reversals | More-than-200-row statistics and review authorization MySQL tests |
| 34 | Secret status, blank preserves keys, content-checked uploads and response headers | Upload/secret/setup tests; SSRF and Webhook protection retained |
| 35 | Batched retention, durable cooldowns, bounded caches and retained unfinished dependencies | Retention test and isolated 100000-row EXPLAIN ANALYZE; production load deferred |
| 36 | DB/worker/Webhook readiness, queue/429/AI/review metrics, CI and recovery runbook | Health/panic/metrics tests; CI passed; production backup restore and readiness passed |
| 37 | Opt-in raid alerts (20 requests/60 seconds) in join settings | Threshold/default/version tests; manual protection removed at owner's request |
| 38 | Opt-in new-member observation in join settings and duplicate-link observation in message control | Single-row policy dialogs, independent mute durations, migration preserves overrides; defaults remain off |
| 39 | Persistent reports/evidence/claims/decisions, penalty history and appeals | Concurrent claims, 429/restart, stale evidence, revoked actor and targeted reversal tests |
| 40 | Topic/ViaBot/migration fields, topic isolation and scoped menus | Idempotent migration preserves grants/warnings/cooldowns/origin; conflicts need manual recovery; capabilities panel removed at owner's request |

## Verification

- Full Go tests with isolated MySQL 8.4.6 passed.
- The first GitHub run exposed an order-dependent login fixture on a fresh DB.
  That fixture now creates its own unique account, independent of bootstrap and
  earlier tests. Acceptance was rerun against a separate empty local database.
- Full `go test -race -p 1 ./...` and `go vet ./...` passed. Changed API and Bot
  packages were rerun with race after final correctness changes.
- Frontend production build passed. Vite still reports its existing CommonJS
  deprecation and a bundle-size advisory.
- 26 Playwright checks passed at 1440x1000 desktop and 390x844 mobile.
  Final bulk-page styling was checked again in both viewports.
- Screenshots inspected for question conflicts, safety, bulk defaults and pending
  approval. Frontend retains the repository's original design.
- Temporary MySQL tables with 100000 rows: message-history indexed lookup about
  0.07 ms versus about 45 ms without member/time indexes; safety rate lookup
  about 0.05 ms using the member/time index. These are synthetic local results,
  not production guarantees. Scripts are in `docs/`.

## Release Gate

The owner deferred real Telegram testing and subsequently authorized direct
production deployment. The release on 2026-10-11 retained one Bot instance,
backed up DB/config/uploads/old images and verified the final database restore
with identical row counts for every existing table. Real-group acceptance and
24-hour observation were explicitly waived for this release. Additive migrations
stay during code rollback; use `git revert` for code and stopped writes plus a
verified backup for database rollback. Never purge unfinished tasks or mark
unknown actions successful blindly.

Group upgrades with active restoration, unresolved external outcomes or
conflicting destination configuration pause both groups and create a review.
Resolve those states manually before resuming migration. Evidence-based deletion
using pre-upgrade message IDs is blocked; origin group IDs and audit events are
preserved. Real Telegram permission transfer has not been tested.
