# Release and Recovery

Keep one Bot process until multi-instance leases have been verified.
The standard release workflow includes a test group and 24 hours of single-group
observation. The owner explicitly authorized direct production deployment on
2026-10-11 while deferring those checks. Commit `8bc5596` is deployed; backup
restoration, migrations and production smoke checks passed. See
`PRODUCTION_RELEASE.md` for evidence, rollback paths and legacy-state warnings.

## Preflight

1. Record the Git SHA, running image digests and compose configuration.
2. Back up MySQL with a transaction-consistent dump, and back up configuration
   and uploads. Verify the dump can restore into an isolated MySQL 8 database.
3. Run the Go suite, isolated MySQL tests, race, vet, frontend build and browser
   tests. Migrations are additive; deployment must never reset existing data.
4. Start API and Bot with the new image, then check `/health/ready`, Webhook
   delivery and the test group before expanding the release.

## Monitor

Bot `/metrics` reports pending/failed updates and content jobs, unknown external
actions, pending reviews, failed deletion tasks and daily AI calls/failures/latency.
`task_heartbeats` reports each background worker's freshness and last failure.
Webhook health checks compare the registered URL and recent delivery errors.

Investigate growing backlog, two-minute stale core workers, repeated 429,
unknown actions and frequent human reversals before widening deployment.

## Recovery

1. Stop incoming writes and retain the current image/configuration/database dump.
2. For an external timeout, query Telegram state before attempting another
   mutation. Unknown message sends/deletions require human review; do not change
   every unknown ledger row to succeeded or clear the ledger.
3. Retry only failed steps with the same event key. Pending verification completion
   notifications and cleanup recover independently; cooldown deadlines stay frozen.
4. Revert code with `git revert <commit>`, rebuild the recorded image and restart.
   Leave additive schema changes in place when reverting application code.
5. A database rollback requires stopped writes, a verified backup and comparison
   of row counts and unfinished tasks. Do not restore over a live database.

## Retention

Maintenance deletes in batches of at most 1,000 rows. Completed message indexes
keep 48 hours, completed review evidence keeps 7 days, ended verification attempts
keep 24 hours, failed jobs keep 7 days, and successful action/audit history keeps
90 days. Pending work and unknown outcomes are retained. Active cooldowns are
stored independently of verification attempts.

## Group Upgrades

The migration barrier serializes member actions, verification and scheduled
permissions with the group transfer. Warnings, penalties, cooldowns and grants
transfer with origin group IDs preserved; historical message/audit IDs remain
at their original origin. Pending message cases cannot authorize deletion in
the upgraded group using old message IDs.

Active restoration, pending verification completion, unknown Telegram outcomes
or conflicting destination configuration pause both groups and create a review.
Inspect `group_migrations.last_error`, finish/reconcile outstanding decisions and
restoration, and resolve destination conflicts before resuming. Recovery requires
operator review; conflicting permissions/configuration are not merged automatically.

## Query Plans

Run `PERFORMANCE_CHECKS.sql` against isolated data and inspect slow-query digests.
`PERFORMANCE_FIXTURES.sql` uses connection-local temporary tables with 100000
rows to compare indexed scans with table scans; it does not modify application
records. Local message history: about 0.07 ms indexed versus 45 ms unindexed,
safety rate count about 0.05 ms. Production distribution and concurrency still
need measurement against representative traffic.
