# Production Release: 2026-10-11

## Latest Release: Policy Dialogs

Application commit: `8bc559669c94f7126ae0359eabb1e472f287290e`.
Implementation commit: `45f24fa`; mobile checkbox correction: `8bc5596`.
Deployed on 2026-10-11 at 08:12:44 Asia/Shanghai. API/Bot stopped for about
14 seconds, including the final backup restore verification.

The owner requested moving duplicate-link detection into message control and
raid/new-member observation into join settings, each using one row and a
configuration dialog. The group safety page, Bot permissions panel and manual
quiz protection are removed. Their API routes return 404 and historical
protection rows no longer influence verification mode. Existing schema/data
remain available for code rollback.

Migration 34 copies the prior shared mute duration into
`duplicate_ad_mute_minutes`, preserving global values and each group's override
flag. Duplicate-link and new-member mutes can now be configured independently.
Existing detection switches and strategies were preserved.

Backup directory:
`/opt/1panel/docker/compose/telegram_bot/backups/release-20261011T001017Z-45f24fa`.
It includes source/configuration, uploads, old images, preflight and stopped-write
database dumps, checksum manifest and rollback compose/command. The final dump
was restored into isolated MySQL with identical row counts for all existing
tables. Production data migration was rehearsed before service replacement;
duration/override comparisons had zero mismatches. Rehearsal containers removed.

Validation: full Go/MySQL race suite and vet, additional migration/changed Bot
race tests, frontend build and 28 browser regressions passed after correcting
the policy select's accessible label. Final four policy workflows were rerun
on desktop/mobile after the checkbox correction, and screenshots inspected.
Production API/Bot/frontend are healthy; all 34 migrations applied, 14 worker
heartbeats ready, no ERROR-level API/Bot entries at verification. Default login
and unsigned Webhook remained HTTP 401.

Published frontend desktop/mobile smoke checks confirmed policy locations,
dialogs and native checkbox appearance with no horizontal overflow or JavaScript
exceptions. These checks used intercepted API fixtures and made zero production
configuration writes. Real Telegram group acceptance remains deferred.

## Initial Optimization Release

Application commit: `d03cdc9ce0c66b8799cd8a0419885c4e55155f2f`.
Site: https://tgbot.091014.xyz . API, Bot and frontend use the existing three
services and MySQL 8.4.6. One Bot instance is running.

The owner authorized immediate production deployment and explicitly deferred
Telegram test-group acceptance and the 24-hour observation period. No group
test messages or moderation actions were performed for acceptance.

## Backup and Migration

Private backup directory:
`/opt/1panel/docker/compose/telegram_bot/backups/release-20261010T155702Z-d03cdc9`.

- `database-preflight.sql`: restored and migrated in an isolated MySQL container
  with network access disabled. All migrations through version 33 passed.
- `database-final.sql`: taken after stopping API/Bot; restored again, with row
  counts identical for all 27 existing tables. Comparisons are saved as
  `row-counts-production.tsv` and `row-counts-restored.tsv`.
- `source-config.tar.gz`, `uploads.tar.gz` and `images.tar.gz`: original source,
  configuration, uploads and all three rollback images. Checksums verified.
- `rollback.yml`, `rollback-command.txt`, `images.json`, `deployed-images.json`:
  exact image references and the command to restart the recorded old images.

The three-service compose configuration, production `.env` and uploads volume
were preserved. Build context excludes backups to avoid sending private backup
contents to Docker builds.

API/Bot stopped at `2026-10-10T16:00:11Z`; new business readiness passed at
`2026-10-10T16:00:27Z` (2026-10-11 00:00:27 Asia/Shanghai).
The deployment marker is `.release-commit` in the production directory.

## Verification

- All three containers healthy; API database readiness and Bot worker/Webhook
  readiness passed. Production has all 33 schema migrations and one active
  super administrator.
- Public HTTPS login page, API health and hashed JavaScript/CSS assets returned
  successfully. Playwright desktop 1440x1000 and mobile 390x844 login checks
  found two login inputs, no horizontal overflow and no JavaScript exceptions.
- Default `admin` / `123456` login, unauthenticated settings and unsigned
  Webhook requests all returned HTTP 401.
- All global and group raid/observation/duplicate-ad policies remain disabled.
- Message-control reply and version columns exist. Authenticated production
  message-control interaction was not exercised; its isolated integration tests
  passed before release.
- At initial verification: no pending/failed update or content jobs, unknown
  actions, failed deletion tasks or AI calls. There were 776 completed updates.
  API/Bot logs contained no ERROR-level entries.
- Full Go/MySQL tests, race, vet, frontend build and 26 browser regressions passed
  before release. GitHub CI succeeded for the deployed commit:
  https://github.com/kj163kj/telegram_bot/actions/runs/38061523512 .

## Legacy States Requiring Attention

- Group `-1002841268851`, scheduled task `1`, has an active legacy restriction
  with a restoration snapshot but no applied-permission snapshot. New code
  refuses automatic restoration. The issue is recorded in state/task
  `last_error` and an idempotent `release_schedule_review` audit entry. Review
  the current Telegram permissions and intended baseline manually before
  repairing the state. Do not populate the missing snapshot from current
  permissions without establishing what the old task actually applied.
- Telegram rejects administrator-list retrieval for group `-2072726998415`
  with `member list is inaccessible`. Check Bot membership and access in that
  group. Unknown authority does not permit destructive moderation.

New sessions require logging in again after this upgrade. Real-group permission
changes, verification and AI-provider calls remain unverified in production.

## Rollback

Follow `RECOVERY_RUNBOOK.md`. The recorded rollback command restarts old images
while retaining additive schema changes. A database restore requires stopped
writes and comparison against the verified backup. Do not restore over a live
database or discard unknown external-action outcomes.
