# Production Release: 2026-12-23

## Latest Release: Ticket Notices Show the Real Outcome (Backend Only)

Backend revision: `29053a0fd382c08410383447d455eba6d1de196d` (features `87f342c`, `8d4f428`, `a3cd2cd`;
`29053a0` only corrects a test). Cutover at `2026-12-23T12:25:24Z` (20:25:24
Asia/Shanghai) at the owner's request. Only api and bot were replaced; the
frontend stays on `5e7276e`. `.release-commit` is `29053a0`,
`.frontend-release-commit` is `5e7276e`.

- A ticket's penalty applies even if somebody else already removed the
  message. Once a ticket is decided, in Telegram or on the admin site,
  every notice sent for it shows the outcome and loses its buttons; a
  decision that failed says so and why.
- /ban and the other commands, sent as a reply to an anonymous
  administrator, answer as for any administrator.
- Invisible characters between custom emoji no longer keep a message.
- CI failed for `a3cd2cd`: a test counted the notices its first run had
  left in the same database. `29053a0` fixes the test; CI:
  https://github.com/kj163kj/telegram_bot/actions (commit `29053a0`).
- No migration (schema 57, 70 tables). Preflight: 11 of 11 files matched;
  backups taken. Healthy in 18 seconds, zero restarts, no error entries.
  Live state before and after: 216, 3, 108829, 241, 5, 6.
- Backups and evidence:
  `/opt/1panel/docker/compose/telegram_bot/backups/release-20261223-29053a0`.
- Rollback (api and bot image, source, backend marker):
  `bash /opt/1panel/docker/compose/telegram_bot/backups/release-20261223-29053a0/rollback.sh`.


## Previous Release: Deletion Rules and Administrator Notices

Application revision: `5e7276ebc61aa501e48f154a0a7f1e49fe02099f` for API,
bot and frontend (`2baf16c`, `e30c712`, `581f5d3`, `5e7276e`). Cutover at
`2026-12-23T11:43:38Z` (19:43:38 Asia/Shanghai) at the owner's request; previous
revision `d1ba4af` (released on 2026-12-15, not recorded here). Both
markers are now `5e7276e`.

- Administrator notices (new group approvals, reports, AI and safety
  tickets, appeals, AI service alerts) are no longer deleted after 30
  seconds; only the global 自删功能 removes them. A schedule's announcement
  in the group and a ticket's result for its reporter still go after 30
  seconds.
- Anonymous administrators count as administrators: the AI review skips
  them or leaves them to a person, keyword rules and replies respect
  忽略管理员, members they add are not muted for verification, their account
  is never punished, and any administrator may close the reply to their
  command. The AI review had deleted seven of their messages in 90 days.
- 通过机器人发送的消息 deletes a member's message sent through an inline bot.
  It used to match messages sent as a channel and other bots' edited
  messages instead.
- 含自定义表情消息 is now 纯自定义表情消息: a message goes only if it is
  nothing but custom emoji.
- No migration (schema 57, 70 tables), no compose or Dockerfile change.
  Images were built on the development machine with the telegram-bot-api
  stage cached; layer digests match. Preflight: 10 of 10 files matched the
  deployed source; backups taken. No rehearsal (no database change).
- First attempt (`backups/release-20261223-5e7276e`, cutover 11:38:18Z): a
  webhook delivery failed while the bot restarted, which keeps the bot
  unready for five minutes. It handled messages meanwhile, but Docker
  called it unhealthy after 140 seconds, `docker compose up --wait` gave up
  at once in spite of its 420-second limit, and the script rolled back by
  itself at 11:40:50Z.
- Second attempt (`backups/release-20261223-5e7276e-r2`): the scripts wait
  themselves (`wait_healthy` in env.sh) and fail only on repeated restarts
  or after 420 seconds; rollback.sh restores source and markers before it
  waits. Healthy in 19 seconds, zero restarts, no error entries. The
  deletion settings of all groups, the `local` transport and the cleanup
  account's login are unchanged. Live state before and after: 216, 3,
  108797, 241, 5, 5.
- Public checks: frontend, `/admin` and `/api/health` 200; anonymous admin
  and an unsigned webhook 401; `/api/uploads/` 404; the four served JS/CSS
  assets match the container.
- CI: https://github.com/kj163kj/telegram_bot/actions/runs/51320073261 .
- Backups and evidence:
  `/opt/1panel/docker/compose/telegram_bot/backups/release-20261223-5e7276e-r2`.
- Rollback (images, source and markers):
  `bash /opt/1panel/docker/compose/telegram_bot/backups/release-20261223-5e7276e-r2/rollback.sh`.


## Previous Release: 拒绝并封禁 Button (Backend Only)

Backend revision: `c4d12b3d421d995f8369aeba414088a9cc882c77`. Cutover at
`2026-12-12T13:14:19Z` (21:14:19 Asia/Shanghai) at the owner's request. Only
api and bot were replaced; the frontend stays on `a050775` and was not
restarted. `.release-commit` is `c4d12b3` and `.frontend-release-commit`
is `a050775`.

- The group verification message has two rows: 在私聊中验证, then 跳过验证,
  拒绝入群 and 拒绝并封禁 (formerly 拒绝并永久封禁, alone in a third row). The
  ban is still permanent.
- No migration (schema 55, 69 tables, columns unchanged). The Go image was
  built on the development machine; layer digests match. Preflight: 3 of 3
  files matched the deployed source; backups taken. No rehearsal (no
  database change).
- Cutover (detached, `docker compose up --no-deps api bot`) was healthy in
  15 seconds, with zero restarts and no error entries. The bot restarted
  its local Bot API server and kept the `local` transport; the shared app
  and the cleanup account's login are unchanged. Live state before and
  after: 129, 2, 87310, 240, 7, 3.
- Public checks: frontend, `/admin` and `/api/health` 200; anonymous admin
  and an unsigned webhook 401; `/api/uploads/` 404.
- CI: https://github.com/kj163kj/telegram_bot/actions/runs/48970719236 .
- Backups and evidence:
  `/opt/1panel/docker/compose/telegram_bot/backups/release-20261212-c4d12b3`.
- Rollback (api and bot image, source, backend marker):
  `bash /opt/1panel/docker/compose/telegram_bot/backups/release-20261212-c4d12b3/rollback.sh`.


## Previous Release: 系统配置 and One Shared Telegram App

Application revision: `a0507750cf906e91943afc42f78c8973561cff21` for API,
bot and frontend (features `4d268bb`, `550305f`; fix `a050775`). Cutover at
`2026-12-12T10:08:34Z` (18:08:34 Asia/Shanghai) at the owner's request;
previous revision `309027b`. Both markers are now `a050775`.

- 系统密钥 is now 系统配置 and also holds 清理账号 and 本地 Bot API. Both
  use one Telegram app, `telegram_api_id` and `telegram_api_hash`, edited
  together and checked with Telegram on save. The cleanup account logs in
  with only the phone number. Saving a different api_id logs it out.
- Migration 055 (schema 55, 69 tables, no column changes) copied the local
  Bot API pair into the shared app. The new bot deleted the old
  `local_bot_api_id` and `local_bot_api_hash` rows when it started. The
  bot stayed on the local Bot API server, and the cleanup account kept its
  login.
- A timeout whose member lookup Telegram refuses now waits 30 seconds
  before the next try, instead of retrying every 5 seconds.
- Two test files are deleted. The release scripts now handle deleted files
  (`deleted-files.txt`): the drift check covers them, `sync-source.py`
  removes them on promote and restores them on rollback, and the cutover
  checks they are gone.
- Images were built on the development machine, with the telegram-bot-api
  stage cached; layer digests match. The image upload was slow (about
  64 KB/s): the first try stopped at its 900-second limit halfway, and
  the rest was appended and checked with sha256.
- Preflight: 34 of 34 files matched the deployed source; backups taken.
  Rehearsal on a fresh dump: schema 54 -> 55, the shared app equal to the
  old pair, transport `local`.
- Cutover (detached) was healthy in 17 seconds, with zero restarts and no
  error entries. The only warnings are the two older ones (the admin sync
  of `-2072726998415` and the legacy scheduled restriction). Live state
  before and after: 127, 2, 87032, 240, 7, 3.
- After 11 minutes: 18 of 18 updates done, and 2 failed of 90 Telegram
  calls (before the fix, 1,849 of 2,252 failed). Average call time was
  about 62 ms.
- Public checks: frontend, `/admin` and `/api/health` 200; anonymous admin,
  transport and an unsigned webhook 401; `/api/uploads/` 404; the four
  served JS/CSS assets match the container.
- CI: https://github.com/kj163kj/telegram_bot/actions/runs/48957845788 .
- Backups and evidence:
  `/opt/1panel/docker/compose/telegram_bot/backups/release-20261212-a050775`.
- Rollback (images, source, markers; puts the old local Bot API rows back
  from the shared app first, so the bot stays on the local server):
  `bash /opt/1panel/docker/compose/telegram_bot/backups/release-20261212-a050775/rollback.sh`.


## Maintenance: Stuck Verifications of Deleted Accounts Closed (2026-12-12)

At `2026-12-12T09:44:56Z`, at the owner's request, the 3 remaining
expired join-request verifications were closed in the database (no
Telegram calls). They belonged to deleted accounts and had been retrying
since 2026-12-10: one decline whose outcome Telegram never confirmed, and
two failing with "user is deactivated". In one transaction the tokens
became `superseded`, their 3 pending completions became `superseded`, and
the one unresolved action was archived, as on 2026-12-09. Rows before the
change are in
`/opt/1panel/docker/compose/telegram_bot/backups/cleanup-20261212-stuck-verifications`.
No expired, undecided verification is left.


## Previous Release: Local Bot API Server

Application revision: `309027b4b7cf325d494752007756b86d8aa85404` for API,
bot and frontend (features `c617b75`, `cf7df3f`, `50e7b2b`, `5bb51da`,
`309027b`). Cutover at `2026-12-12T08:03:35Z` (16:03:35 Asia/Shanghai) at
the owner's request; previous revisions `0c4d66e` (backend) and `d41046e`
(frontend). Both markers are now `309027b`.

- The bot image carries Telegram's Bot API server (tdlib/telegram-bot-api
  `5df614c`, Bot API 10.5). It stays off until 总设置 → 本地 Bot API has an
  api_id and api_hash that Telegram accepts and is switched on. The bot then
  starts the server, logs the bot out of the cloud server, starts a new
  update epoch and points the webhook at `http://127.0.0.1:8443`; switching
  off reverses this (the cloud refuses the bot for 10 minutes after a
  logout).
- Migration 054 adds `telegram_transport_state` (one row, `cloud`) and three
  settings rows (`local_bot_api_enabled` 0, empty id and hash); schema 54,
  69 tables. Images built on the development machine; layer digests match.
- First attempt (`backups/release-20261212-309027b`, cutover 07:57:55Z):
  the new services came up healthy, but the final check compared every
  config file with its pre-release checksum and failed on the
  `docker-compose.yml` and `Dockerfile.go` this release changes. The script
  rolled back by itself at 07:58:25Z; migration 054 and its settings rows
  stayed, unused by the old images.
- Second attempt (`backups/release-20261212-309027b-r2`): the post-check
  skips the files the release changes, a `docker logs | grep -q` under
  `pipefail` that could fail with SIGPIPE became `grep -c`, and the schema
  checks expect 54 before and after. Preflight (28 of 28 files matched),
  rehearsal on a fresh database dump and cutover passed; healthy in 16
  seconds, zero restarts, no error entries. Live state before and after:
  127, 2, 86903, 240, 7, 3.
- Public checks: frontend, `/admin` and `/api/health` 200; anonymous admin
  and an unsigned webhook 401; `/api/uploads/` 404; the four served JS/CSS
  assets match the container.
- CI: https://github.com/kj163kj/telegram_bot/actions/runs/48948557714 .
- At 08:05:50Z, at the owner's request, the owner's api_id and api_hash
  were saved in the production settings and the local server switched on.
  The bot switched at 08:05:58Z; updates keep arriving at the usual rate
  through the local server. Average Telegram call time over the next hour
  was about 141 ms (2,377 calls), against about 285 ms through the cloud
  server.
- Known: three expired verifications of deleted accounts retry their
  timeout. The cloud server answered their decline with "user is
  deactivated" and retried every 30 seconds; the local server rejects the
  member lookup before it with `PARTICIPANT_ID_INVALID`, which has no retry
  delay, so they retry every 5 seconds.
- Backups and evidence:
  `/opt/1panel/docker/compose/telegram_bot/backups/release-20261212-309027b-r2`.
- Rollback (images, source and markers):
  `bash /opt/1panel/docker/compose/telegram_bot/backups/release-20261212-309027b-r2/rollback.sh`.
  Switch 本地 Bot API off first and wait until the bot reports `cloud`.


## Previous Release: Swipe to Leave a Group (Frontend Only)

Frontend revision: `d41046e8adb79ea3c41195cd1018b4481eb6dcce`. Cutover at
`2026-12-09T10:38:16Z` (18:38:16 Asia/Shanghai) at the owner's request.
api and bot stay on `0c4d66e` and were not restarted, so `.release-commit`
is `0c4d66e` and `.frontend-release-commit` is `d41046e`.

- 退出群组 moved from 入群相关设置 to the group list: a super administrator
  swipes a group left (finger, or two fingers on a trackpad; also a right
  click or the left arrow key) to show 退出, which asks for confirmation.
  Mouse dragging still reorders the list.
- No backend or database change; schema stays at 53 (68 tables). Frontend
  image built on the development machine and loaded on the server; layer
  digests match. Preflight: the 6 changed files matched the deployed
  source; backups taken.
- Cutover (detached, `docker compose up --no-deps frontend`) took 8
  seconds. api and bot kept their containers and stayed healthy; zero
  restarts and no error entries. Live state before and after: 109, 2,
  80611, 239, 25, 2.
- Public checks: frontend, `/admin` and `/api/health` 200; anonymous admin,
  the leave endpoint and an unsigned webhook 401; `/api/uploads/` 404; the
  four served JS/CSS assets match the container and the new bundle is
  served.
- CI: https://github.com/kj163kj/telegram_bot/actions/runs/48275465655 .
- Backups and evidence:
  `/opt/1panel/docker/compose/telegram_bot/backups/release-20261209-d41046e`.
- Rollback (frontend image, source and frontend marker):
  `bash /opt/1panel/docker/compose/telegram_bot/backups/release-20261209-d41046e/rollback.sh`.


## Maintenance: Stale Verifications Closed (2026-12-09)

At `2026-12-09T05:07Z`, at the owner's request, 28 expired join-request
verifications that had been retrying since October were closed directly in
the database (no Telegram calls): 25 retrying declines (21 blocked by a
decline whose outcome Telegram never confirmed, 5 failing with "user is
deactivated"), one stuck while deciding and two never decided. In one
transaction the tokens became `superseded`, their 26 pending completions
`superseded` (no late notices or bans), and their 21 unresolved actions
archived, as 失败任务 → 归档 does. The retry warnings stopped. Rows before
the change:
`/opt/1panel/docker/compose/telegram_bot/backups/cleanup-20261209-stuck-verifications`.
Join requests still open in Telegram, if any, are left to the group admins.


## Previous Release: Permanent Ban Button, Leaving Groups, No Channels

Application revision: `0c4d66e18851658e42553b938e53e7e1ec75d283` for API,
bot and frontend (features `8a8ed1e`, `4088749`, `3e06e2e`, `612d221`,
`86b9175`, `8f29001`; tests `0c4d66e`). Cutover at `2026-12-09T05:02:05Z`
(13:02:05 Asia/Shanghai) at the owner's request; previous revisions
`591b175` (backend) and `b4a4a47` (frontend). Both markers are now
`0c4d66e`.

- The group verification message has a third row, 拒绝并永久封禁: the
  verification is declined and the user banned for good. 拒绝入群 now
  applies the group's cooldown in both join modes.
- Super administrators can make the bot leave a group (入群相关设置 →
  群组 → 退出群组). The approval is withdrawn at once and the bot's leave
  task leaves the chat; adding it back needs approval again.
- Channels are never stored: their join requests are ignored, the chat
  type is kept per group, and a background check removes any stored
  channel. In production it typed all 8 stored chats as groups or
  supergroups (the denied `-1004308999366` as unavailable); no channel was
  stored.
- Frontend: command settings and 清理账号 line up with the rest of the
  page, 题库 and 验证模式 sit under 验证内容, and the administrator list is
  compact.
- Migration 053 adds the nullable `groups.chat_type`. Schema 52 → 53,
  tables 68, columns `629 1298924907662` → `630 1299145340514`; production
  `.env` unchanged.
- Images built on the development machine (19 Go test packages, no
  failure) and loaded on the server; layer digests match. Preflight: the 28
  changed files matched the deployed source; backups taken. Rehearsal on
  the fresh dump: exactly the one column added, state unchanged.
- Cutover (detached, `--wait-timeout 420`) took 17 seconds; all services
  healthy with zero restarts, no error entries, panics or new warnings; the
  chat_types task ran without errors. Live state before and after: 108, 2,
  80082, 239, 23, 1.
- Public checks: frontend, `/admin` and `/api/health` 200; anonymous admin,
  the new leave endpoint and an unsigned webhook 401; `/api/uploads/` 404;
  the four served JS/CSS assets match the container.
- CI: https://github.com/kj163kj/telegram_bot/actions/runs/48231718530 .
- Backups and evidence:
  `/opt/1panel/docker/compose/telegram_bot/backups/release-20261209-0c4d66e`.
- Rollback (images, source and both markers; the new column stays and is
  ignored by the previous code):
  `bash /opt/1panel/docker/compose/telegram_bot/backups/release-20261209-0c4d66e/rollback.sh`.


## Previous Release: Exact Cooldown Bans in Mute Mode (Backend Only)

Backend revision: `591b175852a34b2f17106e2f35bd4d3bc3ca6551` for api and
bot. Cutover at `2026-12-08T06:00:15Z` (14:00:15 Asia/Shanghai) at the
owner's request; previous backend revision `bac1c8f`. The frontend stays on
`b4a4a47` and was not restarted, so `.release-commit` is `591b175` and
`.frontend-release-commit` is `b4a4a47`.

- Checked first: in the mute-on-join mode a failed, timed-out or rejected
  verification already removed the member with a ban until the group's
  cooldown ends. In production (`-1002246080207`, cooldown 10 minutes) the
  latest removals banned for exactly 600 seconds.
- Fixed the floor: bans were at least two minutes, so a one-minute cooldown
  banned for two, and a member who had already left was not banned when
  under a minute remained. The floor is now the shortest ban the Telegram
  client sends safely, 35 seconds plus its HTTP timeout (55 seconds with
  production's 20-second timeout), clear of Telegram's rule that a ban
  under 30 seconds is permanent. The same floor applies to rejoining during
  the cooldown.
- No database change; schema stays at 52 (68 tables). Go image built on
  the development machine (19 Go test packages, no failure) and loaded on
  the server; layer digests match. Preflight: the 7 changed files matched
  the deployed source; backups taken. No rehearsal (no schema change).
- Cutover (detached, `docker compose up --no-deps api bot`,
  `--wait-timeout 420`) took 16 seconds; api and bot healthy and ready with
  zero restarts, no error entries or panics; the frontend kept its
  container. Live state before and after: 102, 2, 78077, 239, 110, 1. The
  bot's remaining warnings are the known retries of 25 join-request
  timeouts pending since 2026-11-17.
- Public checks: frontend, `/admin` and `/api/health` 200; anonymous admin
  and an unsigned webhook 401; `/api/uploads/` 404.
- CI: https://github.com/kj163kj/telegram_bot/actions/runs/47997270426 .
- Backups and evidence:
  `/opt/1panel/docker/compose/telegram_bot/backups/release-20261208-591b175`.
- Rollback (api and bot image, source and backend marker):
  `bash /opt/1panel/docker/compose/telegram_bot/backups/release-20261208-591b175/rollback.sh`.


## Previous Release: Admin Panel Layout (Frontend Only)

Frontend revision: `b4a4a471a3814ce8581e8af8e3f57e34604e55dd` (features
`d59a829`, `d1f9a5c`, `24649f2`, `c008f72`, `90fa86d`, `b57a4cf`; docs
`536a2fe`, `b4a4a47`). Cutover at `2026-12-07T17:54:22Z` (2026-12-08
01:54:22 Asia/Shanghai) at the owner's request. api and bot stay on
`bac1c8f` and were not restarted, so `.release-commit` is `bac1c8f` and
`.frontend-release-commit` is `b4a4a47`.

- 日志 is a tab of 数据 and 题库 a tab of 入群相关设置; the tab rows scroll
  sideways when they do not fit. The group feature list and the global
  settings list are otherwise unchanged, as the owner asked.
- Settings pages (third level) have titled sections and in-pane
  second-level pages: 入群相关设置, 指令管理, AI识别 and 消息管控; the keyword
  and scheduled restriction editors are grouped (高级 folded). Plan:
  `docs/ADMIN_PANEL_REORG_PLAN.md`.
- Scrolling fixes: the group feature list on short windows, sheet bodies
  that swallowed the wheel or swipe, the verification message editor on
  phones, and the settings pane running off the right edge between 901 and
  1099 px.
- No backend or database change; schema stays at 52 (68 tables). Frontend
  image built on the development machine and loaded on the server; layer
  digests match. Preflight: the 33 changed files matched the deployed
  source; backups taken. No rehearsal (nothing touches the database).
- Cutover (detached, `docker compose up --no-deps frontend`,
  `--wait-timeout 420`) took 8 seconds. api and bot kept their containers
  (started 11:00Z) and stayed healthy; zero restarts and no error entries
  in any service. Live state before and after: 96, 2, 76921 → 76922
  (one action from live traffic), 238, 158, 0.
- Public checks: frontend, `/admin` and `/api/health` 200; anonymous admin
  and an unsigned webhook 401; `/api/uploads/` 404; the four served JS/CSS
  assets match the container and the served bundle is the new one.
- CI: https://github.com/kj163kj/telegram_bot/actions/runs/47882328405 (and
  https://github.com/kj163kj/telegram_bot/actions/runs/47877512029 for the
  first batch).
- Backups and evidence:
  `/opt/1panel/docker/compose/telegram_bot/backups/release-20261207-b4a4a47`.
- Rollback (frontend image, source and frontend marker):
  `bash /opt/1panel/docker/compose/telegram_bot/backups/release-20261207-b4a4a47/rollback.sh`.


## Previous Release: AI Model Failover and Probe

Application revision: `bac1c8fe32ac983a838cb0722c36ee253c1d7bdd` (features
`b96f6e0`, `bac1c8f`) for API, bot and frontend. Cutover at
`2026-12-07T11:00:12Z` (19:00:12 Asia/Shanghai) at the owner's request;
previous revision `3602411`.

- The per-model circuit breaker is gone. A failed call marks its model down
  at once and the same check moves on to the backup. Checks never call a
  down model: the primary is used while it works, the backup while the
  primary is down, and no model while both are down, when checks are
  skipped (messages pass unreviewed) and counted per group. The bot probes
  each down primary or backup every minute and switches back to the
  primary as soon as it works. The super admins are told of each change of
  the model in use once (to backup, AI unavailable, AI recovered, back to
  the primary, backup recovered); the per-group outage notices are gone. A
  manual model test also updates health and logs its failure. The model
  list shows a down model and its last error instead of the breaker.
- Migration 052 creates `ai_model_health` and `ai_service_state` (one
  row). `ai_model_breakers` is no longer read and is kept so the previous
  release still runs after a rollback; drop it in a later release. Schema
  51 → 52, tables 66 → 68, columns `616 1275785664656` →
  `629 1298924907662`; production `.env` unchanged.
- Models at cutover: NVIDIA (id 4) primary, DeepSeek (id 1) backup, one
  super admin with a linked Telegram account. The first probe found both
  available (serving primary, nothing announced) and closed the stale open
  outage of `-1003932174297` (9 skipped checks since 07:29Z).
- Images built on the development machine (19 Go test packages, no
  failure) and loaded on the server; layer digests match. Preflight: the
  16 changed files matched the deployed source; backups taken. Rehearsal on
  the fresh dump: exactly the two new tables (5 and 8 columns), the state
  row, no health rows, the breaker table kept, state unchanged.
- Cutover (run detached, `--wait-timeout 420`) took 16 seconds; all
  services healthy with zero restarts, no error entries, panics or
  warnings; the ai_probe task runs without errors. Live state before and
  after: 96, 2, 76381, 238, 158, 0.
- Public checks: frontend, `/admin` and `/api/health` 200; anonymous
  admin, `/api/admin/ai-models` and an unsigned webhook 401;
  `/api/uploads/` 404; the four served JS/CSS assets match the container.
- CI: https://github.com/kj163kj/telegram_bot/actions/runs/47804127969 .
- Backups and evidence:
  `/opt/1panel/docker/compose/telegram_bot/backups/release-20261207-bac1c8f`.
- Rollback (images, source and markers; the new tables stay and are
  ignored by the previous code):
  `bash /opt/1panel/docker/compose/telegram_bot/backups/release-20261207-bac1c8f/rollback.sh`.


## Previous Release: Any Public AI Host

Application revision: `3602411cfaffed54e533847daa1622802d58fae0` (feature
`3602411`; docs `1c6cd58`, `bf32486`) for API, bot and frontend. Cutover at
`2026-12-07T09:51:38Z` (17:51:38 Asia/Shanghai) at the owner's request;
previous revision `5e94eac`.

- The AI host allowlist is optional: an empty `AI_ALLOWED_HOSTS` allows any
  host. HTTPS on port 443 and the block on private and reserved addresses
  (typed or resolved) stay. The owner asked to drop the restriction after
  "AI base_url host is not in AI_ALLOWED_HOSTS".
- **`.env` changed in one line**: `AI_ALLOWED_HOSTS=api.openai.com,
  api.anthropic.com,www.kuaiaiapi.com` became `AI_ALLOWED_HOSTS=`. The
  cutover checked that this was the only change; the previous file is kept
  as `environment.before.env`, and the rollback restores it before the
  previous images start (the previous code reads an empty list as "allow
  nothing"). `docker-compose.yml` defaults to an empty list.
- No database change; schema stays at 51 (66 tables, columns
  `616 1275785664656`). Images built on the development machine (19 Go
  test packages, no failure) and loaded on the server; layer digests match.
  Preflight: the 9 changed files matched the deployed source; backups taken.
- Cutover took 16 seconds; all services healthy with zero restarts, no
  error entries, panics or new warnings; api, bot and frontend run with an
  empty `AI_ALLOWED_HOSTS`. Live state before and after: 96, 1, 76268, 238,
  158, 0. The open AI outage of `-1003932174297` (KuaiAI circuit, last
  failure 08:20Z) predates the release.
- Public checks: frontend, `/admin` and `/api/health` 200; anonymous admin
  and an unsigned webhook 401; `/api/uploads/` 404; the four served JS/CSS
  assets match the container.
- CI: https://github.com/kj163kj/telegram_bot/actions/runs/47791761373 .
- Backups and evidence:
  `/opt/1panel/docker/compose/telegram_bot/backups/release-20261207-3602411`.
- Rollback (.env, source, markers, then images; no schema change):
  `bash /opt/1panel/docker/compose/telegram_bot/backups/release-20261207-3602411/rollback.sh`.


## Previous Release: /dban History Deletion and AI Keyword Match Modes

Application revision: `5e94eac23bbe9e6ac4892b150b5555528a54fb5d` (features
`06e2277`, `ea07786`, `5e94eac`; formatting `0c90109`) for API, bot and
frontend. Cutover at `2026-12-06T16:57:01Z` (2026-12-07 00:57:01
Asia/Shanghai) at the owner's request; previous revision `0555014`.

- `/dban N` and `/dban all` also delete the target's latest N, or all (up
  to 20000), messages in the group. The Telegram user account (清理账号)
  only finds them; the bot deletes them with deleteMessages, in a
  background job, and reports the count. Without the account logged in and
  in the group, /dban still bans and deletes the replied message only. The
  deleted account cleanup now holds the account only while it reads lists.
- The AI review keyword gate matches as keyword replies do: keywords
  (fuzzy or exact) or regular expressions, validated on save, with a
  try-match. Only `-1002246080207` uses the gate (white list, one keyword
  without separators), so splitting keywords on commas changes nothing.
- Migration 050 creates `dban_history_jobs`; 051 adds
  `keyword_gate_match_type` (default keyword) and `keyword_gate_match_mode`
  (default fuzzy) to `spam_filter_settings`. Schema 49 → 51, tables
  65 → 66, columns `599 1241947999745` → `616 1275785664656`; production
  `.env` unchanged.
- Images built on the development machine (19 Go test packages, no
  failure) and loaded on the server; layer digests match. Preflight: the
  29 changed files matched the deployed source; backups taken. Rehearsal on
  the fresh dump: exactly the expected 17 columns and one table, every gate
  still fuzzy keywords, no jobs, state unchanged.
- Cutover (run detached, `--wait-timeout 420`) took 17 seconds; all
  services healthy with zero restarts, no error entries, panics or new
  warnings; the dban_history and deleted_account_cleanup tasks run without
  errors. Live state before and after: 93, 1, 74744, 238, 157, 0.
- Public checks: frontend, `/admin` and `/api/health` 200; anonymous
  admin, keyword preview, `/api/admin/mtproto` and an unsigned webhook 401;
  `/api/uploads/` 404; the four served JS/CSS assets match the container.
- CI: https://github.com/kj163kj/telegram_bot/actions/runs/47674729457 .
- Backups and evidence:
  `/opt/1panel/docker/compose/telegram_bot/backups/release-20261207-5e94eac`.
- Rollback (images, source and markers; the new table and columns stay and
  are ignored by the previous code):
  `bash /opt/1panel/docker/compose/telegram_bot/backups/release-20261207-5e94eac/rollback.sh`.


## Previous Release: /dban on an Already Banned Member

Application revision: `05550146b8c069b1a7766d76003d59ed73060f75` (fix
`0555014`) for API, bot and frontend. Cutover at `2026-12-06T11:43:59Z`
(19:43:59 Asia/Shanghai) at the owner's request; previous revision
`d47768a`.

- In 🐬海豚测速 (`-1002246080207`) an administrator banned two users with
  /dban and then replied /dban to their older messages; each later /dban
  stopped with "目标权限无法确认或目标是管理员". /dban on a member who is
  already banned now deletes the replied message without banning again;
  /ban, /kick, /mute and /warn on such a member answer "该用户已被封禁，
  无需重复操作"; administrators and failed lookups keep the old reply.
- No database change; schema stays at 49 (65 tables, columns
  `599 1241947999745`); production `.env` unchanged. Images built on the
  development machine (19 Go test packages, no failure) and loaded on the
  server; layer digests match.
- **First cutover attempt failed and rolled back.** At 11:37:39Z the
  restart answered one webhook delivery with 502 (11:37:47Z). The bot's
  readiness stays failed for five minutes after a reported delivery error,
  longer than the 210-second `compose --wait`, so the cutover gave up and
  the rollback restored the previous images; the rollback also waited 210
  seconds and stopped before restoring the three source files. The bot
  served throughout and Telegram kept no backlog (pending updates 0).
  Records are kept as `attempt1-*`. With `--wait-timeout 420` in cutover
  and rollback, the second attempt was healthy in 16 seconds.
- All services healthy with zero restarts, no error entries or panics.
  Live state before and after: 93, 1, 74369, 238, 157, 0. Public checks:
  frontend, `/admin` and `/api/health` 200; anonymous admin,
  `/api/admin/mtproto` and an unsigned webhook 401; `/api/uploads/` 404;
  the four served JS/CSS assets match the container.
- CI: https://github.com/kj163kj/telegram_bot/actions/runs/47644023513 .
- Backups and evidence:
  `/opt/1panel/docker/compose/telegram_bot/backups/release-20261206-0555014`.
- Rollback (images, source and markers; no schema change):
  `bash /opt/1panel/docker/compose/telegram_bot/backups/release-20261206-0555014/rollback.sh`.


## Previous Release: Deleted Account Cleanup

Application revision: `d47768a55a3df26a7470db9a0b16d2201c75e412` (features
`9646827`, `35bae55`, `1d82e9d`, `39baa23`, `d47768a`) for API, bot and
frontend. Cutover at `2026-12-06T10:54:40Z` (18:54:40 Asia/Shanghai) at the
owner's request; previous revision `7b8c36e`.

- Group menu -> 注销账号清理 (off by default, interval 24 hours, global
  default and per-group override) and 总设置 -> 清理账号 (super
  administrators). A Telegram user account (the owner's api_id/api_hash,
  shown as an iPad) only reads a group's removed users and members over
  MTProto (gotd/td) and finds deleted accounts; the bot removes them
  through the Bot API (unbanChatMember for the removed users list,
  banChatMember then unbanChatMember for members). No account is logged
  in yet, so nothing runs until a super administrator logs one in and a
  group turns the cleanup on.
- Migration 049 creates `mtproto_account` (api hash, login code hash and
  session encrypted with a key derived from `JWT_SECRET`),
  `deleted_cleanup_runs` and `deleted_account_cleanups`. Schema 48 → 49,
  tables 62 → 65, columns `571 1177673687739` → `599 1241947999745`;
  production `.env` unchanged.
- **Incident during the release.** The first image build ran on the
  production server (from 10:21Z). Compiling the Go tests with gotd/td ran
  the 8 GB server, which has no swap, out of memory: from about 10:27Z the
  database stopped answering, the bot could not open it and restarted 8
  times, and at 10:35:00Z the kernel OOM-killed mysqld. MySQL restarted at
  10:35:05Z (crash recovery finished, `CHECK TABLE` OK on the main tables,
  schema and counts intact); the bot was healthy again at 10:40:27Z after
  Telegram's webhook delivery error aged out. The kill also ended the
  build, so no cutover ran. Impact: about 8 minutes without bot processing
  (18:27–18:35 Asia/Shanghai) and one more failed update (156 → 157); API
  and frontend stayed up but database requests failed in that window.
- Images are now built off the server: on the development machine (8
  cores, 16 GB) from the same `release.tar.gz` (19 Go test packages, no
  failure), saved, uploaded and loaded. The layer digests on the server
  match the build (image IDs differ only by the storage driver). Future
  releases must not compile on the production server.
- Preflight: the 28 changed files matched the deployed source; backups
  taken (SQL dump, source, environment, uploads, rollback images
  `nmverify-rollback-*:20261206-d47768a`). Rehearsal on a fresh dump
  (disposable MySQL 8.4.6, internal network, production grants): exactly
  the 28 columns of the three new tables, the cleanup off everywhere, no
  account, and reviews (93), models (1), actions, unresolved actions (238),
  failed updates (157) and failed deletions (0) unchanged.
- Cutover took 15 seconds; all services healthy with zero restarts, no
  error entries or panics. Live state before and after: 93, 1, 74306, 238,
  157, 0. Remaining warnings predate the release: historical overdue
  join-request tokens, the scheduled restriction of `-1002841268851` that
  needs manual review (logged since 08:18Z), and an admin sync of
  `-2072726998415` whose member list is inaccessible.
- Public checks: frontend, `/admin` and `/api/health` 200; anonymous
  admin, settings write, `/api/admin/mtproto`, its code step and a group's
  cleanup page, and an unsigned webhook 401; `/api/uploads/` 404; the four
  served JS/CSS assets match the container.
- CI: https://github.com/kj163kj/telegram_bot/actions/runs/47636656744 .
- Backups and evidence:
  `/opt/1panel/docker/compose/telegram_bot/backups/release-20261206-d47768a`.
- Rollback (images, source and markers; the three new tables stay and are
  ignored by the previous code):
  `bash /opt/1panel/docker/compose/telegram_bot/backups/release-20261206-d47768a/rollback.sh`.


## Previous Release: Join Gate (Mute on Join)

Application revision: `7b8c36e46340162ac558570368d37da4ba27033b` (features
`77b606f`, `0b7a9e1`, `bc3fc7d`, `17396db`, `7b8c36e`) for API, bot and
frontend. Cutover at `2026-12-06T08:18:40Z` (16:18:40 Asia/Shanghai) at the
owner's request; previous revision `c8becff`.

- New setting 入群相关设置 → 入群方式 (`join_gate_mode`, global default and
  per-group override): Telegram 入群审批 (`join_request`, default, the
  existing flow) or 进群后禁言验证 (`mute_on_join`: a member who joins a
  supergroup directly is muted until verified; failing, timing out or a
  rejection removes them until the cooldown ends). Join requests keep their
  flow in both modes; all other settings and reply texts are shared and
  unchanged. Every group stays on `join_request` until an admin switches it.
- Migration 048 is additive: `quiz_tokens.join_method` (default `request`)
  and `member_restriction_snapshots.source` (default `moderation`). Schema
  47 → 48; columns `569 1174271036056` → `571 1177673687739`; production
  `.env` unchanged.
- Preflight: the 16 changed files matched the deployed source; backups taken
  (SQL dump, source, environment, uploads, rollback images
  `nmverify-rollback-*:20261206-7b8c36e`). Image build ran 18 Go test
  packages with no failure. Rehearsal on the fresh dump (disposable MySQL
  8.4.6, internal network, production grants): exactly the two columns
  added, `join_gate_mode` default `join_request` with no other override, and
  reviews (93), models (1), actions (74145), unresolved actions (238),
  failed updates (156), failed deletions (0) unchanged. The first rehearsal
  run passed every check but stopped on a `comm` collation error in its
  summary line; `env.sh` was fixed and the rehearsal rerun in full. The live
  cutover produced the same columns.
- Cutover took 15 seconds; all services healthy with zero restarts, no
  error entries or panics. Bot warnings come only from the 27 historical
  overdue join-request tokens (expired 2026-10-11 to 2026-12-04) whose
  members Telegram reports as not found. Live state before and after:
  93, 1, 74151, 238, 156, 0.
- Public checks: frontend, `/admin` and `/api/health` 200, anonymous admin,
  anonymous settings write and unsigned webhook 401, `/api/uploads/` 404;
  the four served JS/CSS assets match the container.
- CI: https://github.com/kj163kj/telegram_bot/actions/runs/47626357421 .
- Backups and evidence:
  `/opt/1panel/docker/compose/telegram_bot/backups/release-20261206-7b8c36e`.
- Rollback (images, source and markers; the additive schema stays and is
  ignored by the previous code; members muted by a pending mute-on-join
  verification would need an admin to lift the mute):
  `bash /opt/1panel/docker/compose/telegram_bot/backups/release-20261206-7b8c36e/rollback.sh`.


## Previous Release: hCaptcha Parent Domain

Application revision: `c8becffe652d486e5e232815844bea274c3d6981` (fix
`6150e4b`) for API, bot and frontend. Cutover at `2026-12-06T06:51:00Z`
(14:51:00 Asia/Shanghai) at the owner's request; previous revision `a7c4af4`.

- hCaptcha's hostname is accepted when it is the site's hostname or a
  parent domain with at least two labels (production: `091014.xyz` for
  `tgbot.091014.xyz`), or `not-provided`. Unrelated domains, a bare
  top-level domain and sibling subdomains are still rejected; Turnstile and
  reCAPTCHA keep the exact match. This applies to join requests and to the
  captcha check before saving a new configuration.
- No database change; schema stays at 47; production `.env` unchanged.
  Preflight and rehearsal passed. The first image build stopped on a false
  check: the unchanged frontend reused its cached build step, which prints
  no "built in". `build.sh` in this release folder now accepts a cached
  frontend step and builds the Go image with `--no-cache`, so the 18 Go
  test packages ran in the image build. Live state before and after:
  reviews (93), models (1), actions (74050), unresolved actions (238),
  failed updates (156), failed deletions (0); schema `569 1174271036056`.
- Cutover took 15 seconds; all services healthy with zero restarts and no
  error entries. Public checks passed; the four served JS/CSS assets match
  the container.
- Backups and evidence:
  `/opt/1panel/docker/compose/telegram_bot/backups/release-20261206-c8becff`.
- Rollback (images, source and markers):
  `bash /opt/1panel/docker/compose/telegram_bot/backups/release-20261206-c8becff/rollback.sh`.


## Previous Release: Verified Captcha Configuration Changes

Application revision: `a7c4af41441d5ca44f4acb316a0e18d72ff41816` for API, bot
and frontend. Cutover at `2026-12-06T06:33:12Z` (14:33:12 Asia/Shanghai) at
the owner's request; previous revision `e2bc473` for all three.

- Changing the captcha provider, keys, reCAPTCHA action or minimum score in
  总设置 → 人机验证 is saved only after a captcha answer made with the new
  configuration passes the same checks as a join request. The captcha
  widget is shared by the join page and the settings sheet.
- Rejections logged since e2bc473 show why hCaptcha still failed: 163
  answers with success and no error codes, all with hostname `091014.xyz`
  for the site `tgbot.091014.xyz`; the exact hostname check rejected every
  one (no join request passed, 272 declined). Fixed in `6150e4b`, not part
  of this release.
- No database change; schema stays at 47; production `.env` unchanged.
  Preflight, image build (18 Go test packages, no failure) and rehearsal on
  a disposable MySQL 8.4.6 passed. Live state before and after cutover:
  reviews (93), models (1), actions (74031), unresolved actions (238),
  failed updates (156), failed deletions (0); schema `569 1174271036056`.
- Cutover took 15 seconds; all services healthy with zero restarts and no
  error entries. Public checks: frontend, `/admin` and `/api/health` 200,
  anonymous admin, anonymous settings write and unsigned webhook 401,
  upload directory 404; the four served JS/CSS assets match the container.
- CI: https://github.com/kj163kj/telegram_bot/actions/runs/47616194523 .
- Backups and evidence:
  `/opt/1panel/docker/compose/telegram_bot/backups/release-20261205-a7c4af4`.
- Rollback (images, source and markers):
  `bash /opt/1panel/docker/compose/telegram_bot/backups/release-20261205-a7c4af4/rollback.sh`.


## Previous Release: hCaptcha Verification Fix

Application revision: `e2bc473150e4f218903cd76aef5f8bc0d9c5ba34` for API, bot
and frontend. Cutover at `2026-12-04T12:58:36Z` (20:58:36 Asia/Shanghai) at
the owner's request; previous revision `1d2744e` for all three.

- Cause: the captcha provider was switched from Turnstile to hCaptcha
  between 2026-11-28 and 2026-12-03 (database backups). From 12-03 about
  11:00 CST every captcha check was rejected (108 of 108 after the 12-03
  restart), so join requests timed out and were declined (124 on 12-04 by
  20:00). The widget loaded and the secret was valid; the server logged
  only `<nil>` as the reason.
- Rejections now record the provider's error codes, hostname and challenge
  time. hCaptcha requests carry the `sitekey` parameter; the documented
  hostname `not-provided` is accepted, any other hostname must still match
  `site_url`. The frontend renders hCaptcha from its `onload` callback and
  resets the widget after a rejected token.
- No database change; schema stays at 47; production `.env` unchanged.
  Preflight, image build (18 Go test packages, no failure) and rehearsal on
  a disposable MySQL 8.4.6 passed. Live state before and after: reviews
  (93), models (1), actions (72117 before the rehearsal, 72123 after the
  cutover from new bot activity), unresolved actions (237), failed updates
  (161), failed deletions (9); schema `569 1174271036056` unchanged.
- Cutover took 15 seconds; all services healthy with zero restarts and no
  error entries. Public checks: frontend and `/api/health` 200, anonymous
  admin and unsigned webhook 401, upload directory 404; the four served
  JS/CSS assets match the container and include the hCaptcha onload
  callback.
- CI: https://github.com/kj163kj/telegram_bot/actions/runs/47337558203 .
- Backups and evidence:
  `/opt/1panel/docker/compose/telegram_bot/backups/release-20261204-e2bc473`.
- Rollback (images, source and markers):
  `bash /opt/1panel/docker/compose/telegram_bot/backups/release-20261204-e2bc473/rollback.sh`.


## Previous Release: Code Review Fixes CR-001 to CR-009

Application revision: `1d2744e70a7d8222d8e66f994f1eb914be4feb8c` for API, bot
and frontend. Cutover at `2026-12-03T09:50:46Z` (17:50:46 Asia/Shanghai) at
the owner's request; previous revision `a67d36d` for all three. Details and
regression tests: [REVIEW_FIXES_20261203.md](REVIEW_FIXES_20261203.md).

- Telegram-created accounts get a random password; password login and
  re-authentication need completed first login for every role. Startup
  checked existing accounts once: none carried the old fixed placeholder.
- The webhook is registered with `max_connections=1`, so Telegram delivers
  updates in order; the webhook task confirms it every minute. Late updates
  are no longer offered a retry that would fail again.
- API and bot exit when their database lock session is lost and Docker
  restarts them (the 2026-11-30/12-01 loss failed 130 updates over about
  19 hours).
- Login limits count failures per account and client; uploads no longer list
  directories; the API refuses a weak `JWT_SECRET` (production: 64
  characters); admin Telegram login data is valid for one hour; the
  frontend sends nosniff, referrer policy and `frame-ancestors`.
- No database change; schema stays at 47; production `.env` unchanged.
  Preflight: the 20 changed files that existed matched the deployed source;
  backups taken (SQL dump, source, environment, uploads, rollback images
  `nmverify-rollback-*:20261203-1d2744e`). Image build ran 18 Go test
  packages with no failure.
- Rehearsal on a disposable MySQL 8.4.6 with the fresh dump and production
  grants passed. Live state before and after cutover: reviews (93), models
  (1), actions (70584), unresolved actions (237), failed updates (163) and
  failed deletions (9); schema `569 1174271036056` unchanged.
- Cutover took 15 seconds; all services healthy with zero restarts and no
  error entries. Public checks: frontend and `/api/health` 200, anonymous
  admin, unsigned webhook and unknown login 401, `/api/uploads/appearance/`
  404; the four served JS/CSS assets match the container (`index.html`
  differs only by Cloudflare Rocket Loader rewriting).
- CI: https://github.com/kj163kj/telegram_bot/actions/runs/47073154531 .
- Backups and evidence:
  `/opt/1panel/docker/compose/telegram_bot/backups/release-20261203-1d2744e`.
- Rollback (images, source and markers):
  `bash /opt/1panel/docker/compose/telegram_bot/backups/release-20261203-1d2744e/rollback.sh`.
  The old code registers the webhook again without `max_connections`
  (Telegram default 40).


## Previous Release: AI Review Edits, Banned Senders and Ticket Reasons

Application revision: `a67d36d5b36e99bc6bb36c312fabae2c966e3e2b` for API, bot
and frontend. Cutover at `2026-12-03T08:19:36Z` (16:19:36 Asia/Shanghai) at
the owner's request; previous revision `44d55e8` for all three.

- When a message is edited while its AI check runs, the check is cancelled
  within about 0.3 seconds and the edited version is checked at once. A
  cancelled call is not an AI failure (no breaker count, no outage). In
  ticket #162 the old behaviour held the edited version back for 11 seconds.
- A confident AI violation by a sender who is already banned (e.g. by an
  admin's /dban while the AI answered) only removes the message; no ticket.
  Ticket reasons now say "sender is a group admin" or "Telegram did not
  confirm the sender" instead of one combined reason.
- Ticket decisions on a banned member remove the message (already deleted
  counts as done) and skip a mute, warning or kick, which would lift the ban;
  判为正常 no longer needs a member check; a penalty on an admin is refused as
  "目标是群管理员"; a failed member lookup is retried.
- No database change; schema stays at 47. Preflight: the 10 changed files
  matched the deployed source; backups taken (SQL dump, source, environment,
  uploads, rollback images `nmverify-rollback-*:20261203-a67d36d`). Image
  build ran 18 Go test packages with no failure.
- The rehearsal was skipped at the owner's request (no migration). The
  cutover compared the live schema before and after (unchanged) and kept
  reviews (93), models (1), actions (70536), unresolved actions (237), failed
  updates (163) and failed deletions (9) unchanged.
- Cutover took 15 seconds; all services healthy with zero restarts and no
  error entries. Public checks: frontend and `/api/health` 200, anonymous
  admin and unsigned webhook 401; the four served JS/CSS assets match the
  container and carry the new ticket reason labels.
- CI: https://github.com/kj163kj/telegram_bot/actions/runs/47063616563 .
- Backups and evidence:
  `/opt/1panel/docker/compose/telegram_bot/backups/release-20261203-a67d36d`.
- Rollback (images, source and markers):
  `bash /opt/1panel/docker/compose/telegram_bot/backups/release-20261203-a67d36d/rollback.sh`.


## Previous Release: Rich-Text Message Templates

Application revision: `44d55e8ddae318d156478784d1003dd9a1a5ff78` for API, bot
and frontend. Cutover at `2026-11-28T14:21:53Z` (22:21:53 Asia/Shanghai) at
the owner's request; previous revision `2063c4e` for all three.

- Default templates and fixed bot messages use Telegram HTML, as approved in
  the template preview: a bold title with an emoji, bold durations and group
  names, italic reasons, quoted report and appeal reasons, a monospace Chat
  ID and appeal syntax. Variables, settings and editors are unchanged.
- Appeal replies, ticket results and review notices are now sent as HTML
  (they were plain text). Review notices are built from the ticket, so a
  handled notice keeps its formatting; the reviewed message is an
  expandable quote.
- Migration 047 changes data only: templates that still held an old default
  in settings, group_settings and message_control_settings became the new
  default; customized values were left alone. 83 values were upgraded; the
  global private welcome message is customized and stays as the owner wrote
  it. The previous code also sends these templates as HTML, so a rollback
  needs no data change.
- Preflight: the 18 changed files matched the deployed source; backups taken
  (SQL dump, source, environment, uploads, rollback images
  `nmverify-rollback-*:20261128-44d55e8`). Image build ran 18 Go test
  packages with no failure.
- Rehearsal on the fresh dump (disposable MySQL 8.4.6, internal network,
  production grants): schema 46 → 47 with no column change; old defaults
  83 → 0, new defaults 0 → 83, checksum of customized templates unchanged;
  reviews (88), models (1), actions (65503), unresolved actions (228),
  failed updates (36) and failed deletions (9) unchanged. The live cutover
  gave the same results.
- Cutover took 40 seconds; all services healthy with zero restarts and no
  error entries. Public checks: frontend and `/api/health` 200, anonymous
  admin and unsigned webhook 401; the four served JS/CSS assets match the
  container and carry the new default text.
- CI: https://github.com/kj163kj/telegram_bot/actions/runs/46152989058 .
- Backups and evidence:
  `/opt/1panel/docker/compose/telegram_bot/backups/release-20261128-44d55e8`.
- Rollback (images, source and markers; upgraded templates stay):
  `bash /opt/1panel/docker/compose/telegram_bot/backups/release-20261128-44d55e8/rollback.sh`.


## Previous Release: Backup AI Model, Verdict Reuse, Telegram Ticket Buttons, Task Backlog

Application revision: `2063c4e8ce1bdf635b1857b08e8e773b77db6e89` for API, bot and
frontend. Cutover at `2026-11-28T10:41:17Z` (18:41:17 Asia/Shanghai) at the
owner's request; previous revisions `2687fa9` (API, bot) and `4776099`
(frontend).

- A backup AI model is tried when the primary fails, is circuit-broken or
  has used its daily budget; only when both fail is the check an outage.
  Results and logs name the model. No backup is configured yet, so AI
  review behaves as before until an owner marks one.
- Identical messages of 20 characters or more reuse one AI verdict per group
  for two hours (hashes only, no text stored); rejecting an AI review drops
  the verdict.
- Review notices for AI, appeal and safety tickets name the group, link the
  message and carry one row of buttons (e.g. 删除并禁言 / 判为正常 /
  打开后台) usable by the group's admins; the group report card puts its
  three actions on one row.
- Failed tasks can be archived (status kept, never resent). The bot confirms
  unresolved ban/unban/restrict actions against Telegram and archives
  message sends, deletions and edits older than 48 hours.
- Migrations 044 (`ai_models.backup`), 045 (`ai_verdict_cache`) and 046
  (`archived_at` on action_ledger and five task queues) are additive.
- Preflight: the 34 changed files matched the deployed source; backups taken
  (SQL dump, source, environment, uploads, rollback images
  `nmverify-rollback-*:20261128-2063c4e`). Image build ran 18 Go test
  packages with no failure.
- Rehearsal on the fresh dump (disposable MySQL 8.4.6, internal network,
  production grants): schema 43 → 46, 14 new columns as designed, and
  reviews (88), models (1), actions (65286), unresolved actions (228),
  failed updates (36) and failed deletions (9) unchanged. The live cutover
  produced the same schema and counts.
- Cutover took 24 seconds; all services healthy with zero restarts and no
  error entries. Public checks: frontend and `/api/health` 200, anonymous
  admin and unsigned webhook 401; the four served JS/CSS assets match the
  container.
- First backlog run: 215 items archived (206 unresolved message sends older
  than 48 hours and 9 failed deletions); 1 recent unresolved ban checked and
  left unknown (member state differs). Left for an admin: 18 unresolved and
  1 running join-request declines, 3 unresolved bans, 36 failed updates.
- CI: https://github.com/kj163kj/telegram_bot/actions/runs/46134893898 .
- Backups and evidence:
  `/opt/1panel/docker/compose/telegram_bot/backups/release-20261128-2063c4e`.
- Rollback (images, source and markers; the additive schema stays and is
  ignored by the previous code):
  `bash /opt/1panel/docker/compose/telegram_bot/backups/release-20261128-2063c4e/rollback.sh`.


## Previous Release: Frontend Detail Fixes

Frontend revision: `477609907ea9db8b53556f63604066a8acfc8784`. API and bot stay
at `2687fa9`; their containers were not recreated. Cutover at
`2026-11-28T06:28:04Z` (14:28:04 Asia/Shanghai) at the owner's request;
previous frontend revision `ed5acbd`.

- Fixes from the layout audit (46 screens, desktop and mobile): spaced action
  buttons in tickets and failed tasks; answer options keep their height on
  phones; button icons no longer shrink; hidden file pickers stay hidden;
  one close-button style for all dialogs; named, full-height task switch;
  amber warning badges; Chinese status text, AI risk type names and readable
  bulk-setting values with units; consistent 已开启 / 已关闭; lowercase
  command titles; verification stats and AI summary fit on phones; a hint in
  the empty right pane on desktop; centred login title; compact error page on
  phones; AI model editor field order.
- No database change; schema stays at 43. Preflight: the 21 changed files
  matched the deployed `ed5acbd`; backups taken (SQL dump, source,
  environment, uploads, rollback image
  `nmverify-rollback-frontend:20261128-ed5acbd`).
- Image `nmverify-frontend:release-20261128-4776099`
  (`sha256:e7082843205f5e0fce9363d34624e092fbaac59c2ffdc1ba2adcebf706bc6515`).
  Cutover (`docker compose up --no-deps frontend`) took 8 seconds. API and bot
  kept their containers, images and restart counts; all services healthy with
  zero restarts and no error entries.
- Public checks: frontend and `/api/health` 200, anonymous admin and unsigned
  webhook 401; the four served JS/CSS assets match the container and the CSS
  carries the new styles.
- CI: https://github.com/kj163kj/telegram_bot/actions/runs/46115774257 .
- Backups and evidence:
  `/opt/1panel/docker/compose/telegram_bot/backups/release-20261128-4776099`.
- Rollback (frontend image, changed source files and frontend marker):
  `bash /opt/1panel/docker/compose/telegram_bot/backups/release-20261128-4776099/rollback.sh`.


## Previous Release: Frontend Motion and Interaction Details

Frontend revision: `ed5acbdaa791c55d695a745b2967641b2d49b669`. API and bot stay
at `2687fa9`; their containers were not recreated. Cutover at
`2026-11-27T16:36:46Z` (2026-11-28 00:36:46 Asia/Shanghai) at the owner's
request; previous frontend revision `2687fa9`.

- Motion plan phases 1–5 (`docs/FRONTEND_MOTION_PLAN.md`): one set of motion
  tokens; full reduced-motion coverage; hover styles only on hover-capable
  pointers; press feedback by input type; no right-pane replay when a sheet
  closes; four duration tiers and three curves; a lighter entry cascade;
  dialogs animate out, take focus and return it to their opener; busy controls
  dim only after 150 ms and requests over 300 ms show a progress bar; smoother
  selected states and fade-in for error and empty messages.
- No database change; schema stays at 43. Preflight: the 37 changed files
  matched the deployed baseline; backups taken (SQL dump, source, environment,
  uploads, rollback image `nmverify-rollback-frontend:20261127-2687fa9`).
- Image `nmverify-frontend:release-20261127-ed5acbd`
  (`sha256:df4a229e64bde65e335a77fd622cfaf43abbb6c4b3676818b0794f9689033e5d`).
  Cutover (`docker compose up --no-deps frontend`) took 7 seconds. API and bot
  kept their containers, images and restart counts; all services healthy with
  zero restarts and no error entries.
- Public checks: frontend and `/api/health` 200, anonymous admin and unsigned
  webhook 401; the four served JS/CSS assets match the container and the CSS
  carries the new styles.
- CI: https://github.com/kj163kj/telegram_bot/actions/runs/46032629431 .
- Backups and evidence:
  `/opt/1panel/docker/compose/telegram_bot/backups/release-20261127-ed5acbd`.
- Rollback (frontend image, changed source files and frontend marker):
  `bash /opt/1panel/docker/compose/telegram_bot/backups/release-20261127-ed5acbd/rollback.sh`.


## Previous Release: AI Outage Labels and Review Prompts

Application revision: `2687fa90e241fdc351809404aa539b6d90ea4409`.
Cutover at `2026-11-26T17:34:53Z` (2026-11-27 01:34:53 Asia/Shanghai) at the
owner's request; previous revision `d85af92`.

- AI service failures are recorded as "AI 不可用" outages (one per group,
  opening and recovery notices) instead of manual reviews; AI reviews carry a
  review reason and show the AI verdict. Replies are parsed from SSE or JSON
  and from prose-wrapped answers; upstream errors keep a redacted excerpt.
- New review and matcher prompts; Chinese default rule definitions.
- Migration 042 created `ai_review_outages` and relabelled the 75 open
  AI-error reviews as `ai_unavailable`, archiving them. Migration 043 updated
  the 41 rules still holding an old default definition; the one edited rule
  kept its text. Open reviews dropped from 85 to 10 (7 AI, 3 reports).
- First attempt `release-20261126-57b7985` stopped at the image build: a new
  test compared migration text with LF line endings and failed on the CRLF
  release archive. Nothing was switched; fixed in `2687fa9`.
- Rehearsal on the fresh dump (internal network, production grants) and the
  live cutover produced identical counts. Cutover took 15 seconds; services
  healthy, zero restarts, no ERROR entries; failed updates (36), unknown
  actions (228) and failed deletions (10) unchanged. Public checks: frontend
  and `/api/health` 200, anonymous admin and unsigned webhook 401; the served
  bundle contains the new labels.
- CI: https://github.com/kj163kj/telegram_bot/actions/runs/45867795114 .
- Backups and evidence:
  `/opt/1panel/docker/compose/telegram_bot/backups/release-20261126-2687fa9`.
- Rollback (042/043 data stays; the previous code ignores the new table):
  `bash /opt/1panel/docker/compose/telegram_bot/backups/release-20261126-2687fa9/rollback.sh`.

## Previous Release: AI Review Admin Bypass Switch

Application revision: `d85af9228f0c18eb40c4045344523bfd22d5abe7`.
Cutover at `2026-11-26T16:20:19Z` (2026-11-27 00:20:19 Asia/Shanghai) at the
owner's request; previous revision `3f9d843`.

Adds the per-group "跳过管理员发言" switch to AI review settings. Migration 041
adds `spam_filter_settings.skip_admins TINYINT NOT NULL DEFAULT 1`, so every
group keeps skipping admins until the switch is turned off. Reviewed admins are
never punished automatically; violations go to manual review.

- Images: `nmverify-go:release-20261126-d85af92`
  (`sha256:794b59c56cc35d0b00ab36553f0789df36d7e80b5f4926b1b4d706c1aa004a40`) and
  `nmverify-frontend:release-20261126-d85af92`
  (`sha256:a72593af87a95660fcfb1f848cb96d80fe50388f83ad2e6ef850ccdc2a3618fc`).
- Rehearsal: the fresh dump was restored into a disposable MySQL 8.4.6 on an
  internal-only network with the production application grants; the new API
  applied 041, all 6 settings rows read `skip_admins=1`, table count stayed 60.
  The disposable containers and network were removed.
- Cutover took 15 seconds; schema is at 41 and the live column matches the
  rehearsal. All services healthy with zero restarts and no ERROR entries;
  readiness passed; failed updates (36), unknown actions (228) and failed
  deletions (10) unchanged. Public checks: frontend and `/api/health` 200,
  anonymous admin and unsigned webhook 401, four assets match the container and
  the served bundle contains the new switch.
- CI: https://github.com/kj163kj/telegram_bot/actions/runs/45856262257 .
- Backups (SQL dump, source, environment, uploads, rollback images
  `nmverify-rollback-*:20261126-3f9d843`):
  `/opt/1panel/docker/compose/telegram_bot/backups/release-20261126-d85af92`.
- Rollback (041 is additive and ignored by the previous code):
  `bash /opt/1panel/docker/compose/telegram_bot/backups/release-20261126-d85af92/rollback.sh`.

## Previous Release: Command Response Latency

Application revision: `3f9d843ab9d7517b203f3f93f615f09b1136a5eb`.
Cutover at `2026-11-26T15:11:05Z` (23:11:05 Asia/Shanghai) on
`vps-hk-vpstown.091014.xyz:22` at `/opt/1panel/docker/compose/telegram_bot`,
at the owner's request. The previous running revision was `6c17c98`
(released 2026-11-25, migration 040; backup `backups/release-20261125-6c17c98`).

Included since `6c17c98`: the reply-only `/dban` fixes (`d818567`, `3c3df79`,
`69e97a0`) and the command latency work (`79ba0f5`, `9728f57`, `3bf97cf`,
`3f9d843`): immediate queue dispatch, a cached Bot username, and fewer
sequential member lookups before command replies. Locked rechecks before
Telegram mutations are unchanged. No migration, Compose, Dockerfile or
environment change; schema stays at 40.

Running images:

- API and Bot: `nmverify-go:release-20261126-3f9d843`,
  `sha256:1aa7d3a3b292476b2daf659046820dd2c83e86d546191bfe3d6e554610f20d9b`.
- Frontend: `nmverify-frontend:release-20261126-3f9d843`,
  `sha256:a599c8665912ccaf2076627c5878d0af67347bb58a01075eda8e17090c487613`.
- Compose aliases point to these images; all three containers carry
  `org.opencontainers.image.revision=3f9d843ab9d7517b203f3f93f615f09b1136a5eb`.

The production source tree uses CRLF line endings. The release and baseline
archives were generated with `core.autocrlf=true`, so all 20 release files
matched the deployed baseline byte for byte before they were promoted.

Backups and evidence (root-only):
`/opt/1panel/docker/compose/telegram_bot/backups/release-20261126-3f9d843`.
It holds a single-transaction SQL dump (60 tables, 7 triggers, matching the live
schema), source and environment backups, uploads, the three previous images
(`nmverify-rollback-*:20261126-6c17c98` and `previous-images.tar.gz`), checksum
manifests, cutover state, readiness and metrics snapshots, and
`release-verification.json`.

Validation:

- CI for `3f9d843` passed Go/MySQL tests, race, vet, frontend build and all 84
  browser checks (one flaky `CR021` Escape-dialog check passed on rerun):
  https://github.com/kj163kj/telegram_bot/actions/runs/45832911155 .
- Both images built on the server; the Go image ran its test suite.
- Cutover took 14 seconds. API, Bot and frontend became healthy with zero
  restarts; API and Bot readiness reported the database ready; no ERROR-level
  entries or panics. Existing historical verification-expiry retry warnings
  continue, as after the previous release.
- Public frontend and `/api/health` returned 200; anonymous admin access and an
  unsigned webhook returned 401; four public JS/CSS assets matched the new
  frontend container.
- Real updates (a group message and a join request) were processed after the
  cutover. Failed updates (36), unknown external actions (228) and failed
  deletions (10) were unchanged and were not retried or cleared.
- No Telegram test messages or acceptance punishments were performed.

Application-image rollback (no schema change to reverse):

```sh
bash /opt/1panel/docker/compose/telegram_bot/backups/release-20261126-3f9d843/rollback.sh
```

## Previous Release: CR-001–CR-022 Review Fixes

Application revision: `7a77056df542b248aff4582817cf4316d0b9474e`.
Released at `2026-11-07T06:09:20Z` (14:09:20 Asia/Shanghai).
The owner explicitly requested updating the production services on
`vps-hk-vpstown.091014.xyz:22` at `/opt/1panel/docker/compose/telegram_bot`.
The reviewed local revision includes all upstream `main` changes; the release
was transferred as a Git archive without local credentials or environment files.

CR-001 through CR-022 are included. CR-023 authorization-source behavior remains
unchanged. See `REVIEW_FIXES_20261107.md` for the implementation and local tests.

Running images:

- API and Bot: `nmverify-go:review-20261107-7a77056`,
  `sha256:93fade44a8f75bbdcc63cebab49350d1df602ec2b84d25c634383d7745c849f8`.
- Frontend: `nmverify-frontend:review-20261107-7a77056`,
  `sha256:2473807c341d84003b20bbe4841fb341d3d44a83415c7703c17a180dbb82cd3e`.
- The normal Compose image aliases point to those images. All three containers
  carry `org.opencontainers.image.revision=7a77056df542b248aff4582817cf4316d0b9474e`.

Backups and evidence are retained in the root-only directory:

`/opt/1panel/docker/compose/telegram_bot/backups/review-fixes-20261107-7a77056`

It contains preflight and stopped-write final SQL dumps, source and environment
backups, uploads, the three previous application images, checksum manifests,
rehearsal and production data hashes, deployment results, and `rollback.yml`.
The final SQL dump is 44,152,919 bytes. Existing `.env`, the uploads volume and
application database grants were preserved.

Database release:

- MySQL remains 8.4.6. Migrations advanced from 36 to 39.
- A disposable MySQL container restored the production backup with no external
  network or published ports. The successful rehearsal included binary logging,
  `log_bin_trust_function_creators=0`, and retrying partially applied DDL.
- The first cutover stopped at migration 037 with MySQL error 1419: database-level
  `TRIGGER` permission is insufficient for this DDL under the production binary
  logging policy. The previous application images were automatically restored;
  no production SQL dump was restored. That attempt is archived in `attempt-1/`.
- The successful cutover used a temporary administrator connection to run the
  existing migration runner. Its API listened only on loopback inside the database
  network namespace. The temporary container was removed before normal services
  resumed with the original application account.
- Application grants and global MySQL safety settings were not changed.
- Before starting public API/Bot writes, all 58 original business-table data hashes
  matched the stopped-write snapshot. The expected changes were the new
  `telegram_queue_group_order` table, three migration records, seven account-version
  triggers, new columns and the internal recovery marker.
- Migration 018 was already applied and was not replayed. Historical inheritance
  corrections still require the evidence-based procedure in `REVIEW_DATA_RECOVERY.md`.

Validation:

- Both Docker image builds succeeded on the server; the Go image ran its test suite.
- API, Bot and frontend readiness returned HTTP 200 and Docker health was healthy
  at cutover; the successful cutover observation window was approximately 52 seconds.
- Public HTTPS API and frontend routes passed. Four public JavaScript/CSS asset
  hashes matched the new frontend container.
- Anonymous administrator access and an unsigned webhook returned 401.
- Public desktop and mobile Chrome login pages returned HTTP 200, displayed both
  login inputs, had no horizontal overflow and produced no JavaScript exceptions.
- At the initial post-release inspection all containers had zero restarts and no
  ERROR-level entries or panics. Existing warnings include historical verification
  retries and a scheduled task lacking an applied-permissions snapshot.
- The existing 104 failed updates and 99 unknown external actions were retained,
  without bulk retry or forced confirmation. No Telegram test messages or acceptance
  punishments were performed.

Post-release observation recorded a Cloudflare 525 at `2026-11-07T06:13:29Z`.
Telegram reported zero pending updates, and public unsigned webhook requests
continued returning 401. The existing Bot readiness policy retains recent webhook
delivery errors for five minutes. At `2026-11-07T06:21:00Z` (14:21 Asia/Shanghai),
Bot readiness had returned to 200, all three containers were healthy with zero
restarts, and Telegram still had zero pending updates. The last delivery-error
timestamp had not advanced. No CDN, origin TLS or MySQL global safety setting was
changed to suppress the observation.

Application-image rollback, retaining additive schema changes:

```sh
cd /opt/1panel/docker/compose/telegram_bot
docker compose -f docker-compose.yml \
  -f backups/review-fixes-20261107-7a77056/rollback.yml \
  up -d --no-build api bot frontend
```

If old images have been pruned, load `images-before.tar` first. SQL restoration
requires stopped writes and explicit review of the final backup; do not restore
over active production writes or clear unknown action records.

## Previous Release: Frontend Usability and Dialog Interactions

Frontend commit: `223ee2cb5adb961dfc9e4f5b554441d511eca437`.
Released at `2026-10-16T10:34:16Z` (18:34:16 Asia/Shanghai).
Pushed directly to `main` without PR. API and Bot services remain at `56ab990`
and retain their running containers and images.

This release improves frontend usability while preserving the project's original
styling and colors (no design skill applied):
- Global Escape keyboard handler to close dialogs, drawer sheets, and modal editors
  (`SettingSheet`, `QuestionManager`, `KeywordManager`, `UserManager`,
  `ScheduledRestrictionManager`, `Settings` AI editor, `SpamFilterManager`,
  `GroupBotAdminsManager`, and `ReviewQueue`).
- Secondary confirmation dialog before removing administrator accounts.
- Quick reset button in `LogManager` when active filters are applied.
- Fixed refresh button callback in `FailedTasks`.
- Submitting state feedback ("保存中…") and duplicate click prevention in `SettingSheet`
  and `QuestionManager`.
- Synchronized AI moderation guidance copy in `SpamFilterManager` with review queue behavior.
- Code chunking optimization via `manualChunks` in `vite.config.js` to isolate icon
  assets and third-party vendor libraries.

Deployment:
- Remote host: `root@31.57.10.10:22` at `/opt/1panel/docker/compose/telegram_bot`.
- Backup archive: `backups/frontend-optimize-20261016-223ee2c/` with rollback image
  `nmverify-frontend-rollback:frontend-optimize-20261016-223ee2c`.
- Frontend container rebuilt and restarted; health check returned `healthy`.
- Public HTTPS origin `https://tgbot.091014.xyz` and hashed assets verified HTTP 200.

## Previous Release: Processing Recovery and Review Workflows

Application commit: `56ab990134fe026642b53c942a099a190fcad27a`.
Released at `2026-10-16T08:50:52Z` (16:50:52 Asia/Shanghai).
Implementation commits: `f98b948` (backend), `979f08b` (frontend), `56ab990`
(readiness and operating notes). No PR was created. Audit items 1 and 3 remain
unchanged at the owner's request. Frontend uses the existing project styling;
no design skill, new component library or animation system was applied.

See `PROCESSING_RECOVERY.md` for all fixed audit items and recovery boundaries.
Migration 36 adds durable rate decisions, deletion evidence versions and review
decision generations/history. API and Bot healthchecks now use business
readiness. Notification delivery has its own worker. Verification completion
failures and older tasks/reviews are accessible through paginated admin tools.
Failed review decisions may be revised only when no completed/unknown external
steps exist; partial completed decisions may be archived with their audit trail.

Private backup:
`/opt/1panel/docker/compose/telegram_bot/backups/processing-recovery-20261016-56ab990`.
It contains preflight and stopped-write final SQL dumps, old source/configuration,
uploads, all three rollback images, checksum manifest, row comparisons and
`rollback.yml`. The preflight dump was restored to an isolated native MySQL
8.4.6 instance on the workstation and migrated successfully: all 57 existing
tables retained their row counts. Production was checked again after migration
and before restarting Bot workers, with the same result (apart from the new
migration record). No test container was created on the workstation or server.

The reverse proxy was inspected: host OpenResty sets X-Real-IP and appends
X-Forwarded-For. Production trusts loopback and the exact Docker gateway
`172.18.0.1/32`; it does not trust the entire private subnet. Default credentials
and unsigned Webhook requests continue returning 401 at the HTTPS origin.

Validation:
- Full isolated MySQL Go tests and vet passed locally.
- Linux CI passed full MySQL tests, race, vet, frontend build and all 44 browser
  checks: https://github.com/kj163kj/telegram_bot/actions/runs/38875619984 .
- All three production containers healthy; API DB and Bot worker readiness passed;
  no ERROR-level API/Bot entries or panics during the post-release check.
- Public desktop/mobile Chrome login checks: HTTP 200, two login inputs, no
  horizontal overflow and no JavaScript exceptions.
- No Telegram test-group messages or acceptance punishments were performed.
  The owner's earlier waiver remains in effect.
- Local temporary restore/test databases, helper code, browser artifacts and
  temporary SSH key copy are removed after verification. Production rollback
  backups are retained deliberately.

Rollback images with the additive schema retained:
`docker compose -f docker-compose.yml -f backups/processing-recovery-20261016-56ab990/rollback.yml up -d --no-build api bot frontend`.
For source rollback revert implementation commits on an independent branch and
verify before publishing. Restoring SQL requires stopped writes and backup checks.

## Previous Release: Verification Message Lifecycle

API/Bot application commit: `1e7162366d4811390b6ceb0a6a4b369f3c224fda`.
Released on 2026-10-16 at 14:49:07 Asia/Shanghai. API database and all Bot
task readiness checks passed; all three application services are healthy.
Frontend retains `23f59272baf56de160a80e8cb313f64a3c5999ae` and its container.
The owner previously authorized direct production releases without a PR or
Telegram test group. This release fixes duplicate verification notices and
cleanup after approval, expiry, supersession and externally approved membership.

Repeated pending join requests reuse the current token, challenge and deadline.
Recorded message IDs and a token-scoped action ledger prevent successful welcome
sends from being repeated. A queued repeat after approval checks membership
before creating another attempt. Private verification replacements retain the
correct old chat target for deletion.

Migration 35 adds a durable cleanup marker. Verification messages are scheduled
for deletion at expiry when their IDs are recorded; terminal decisions accelerate
that schedule. Cleanup runs independently of cooldown actions and result notices.
Recovery preserves completed cleanup proven by the completion/action records,
including cases where a later private result notice failed. Existing deletion
tasks and their errors remain intact.

Backup directory:
`/opt/1panel/docker/compose/telegram_bot/backups/verification-messages-20261016-2cb2e09`.
It contains consistent database dumps, source/configuration, uploads, previous
backend images, image/container metadata, and rollback commands. The initial
dump restored successfully to isolated MySQL 8.4.6 using tmpfs with no network;
table names and migration versions matched. That disposable container and its
data were removed immediately. No production database restore was performed.

CI for the initial application (`2a156f9`) and final recovery correction passed:
https://github.com/kj163kj/telegram_bot/actions/runs/38861982421 .
Final correction CI:
https://github.com/kj163kj/telegram_bot/actions/runs/38862852373 .
Checks cover Go/MySQL integration, race, vet, frontend build and 38 browser tests.
Regression cases include concurrent repeat requests, unchanged quiz/deadline,
late repeats after approval, private target replacement, expiry during Telegram
decision failure, external approval, old superseded tokens, result-notice failure
and preservation of previously completed cleanup. No live test messages were sent.

Historical recovery registered the outstanding known verification message IDs.
The stopped-write database snapshot proved the delete queue had been empty.
Completion/action evidence proved many old records had already registered
cleanup before a private result notice failed. A guarded transaction removed
1,020 upgrade-created duplicate tasks only, preserving leased tasks and recording
the operation in `admin_logs`. Removed rows and follow-up observations are saved
privately in `cleanup-reconcile.tsv` and related evidence files.

At verification, no group-message deletion tasks or unqueued terminal-token
cleanup remained. Two private-message deletions failed: Telegram rejected one
message deletion and reported the other user deactivated. Those errors remain
visible. Four failed Telegram updates and one unknown decline action predate
this release and were not retried or cleared by this maintenance operation.

Use the backup's rollback compose/command to return to the prior backend image.
Migration 35 is additive and can remain when reverting code. Restore source
and the recorded release marker alongside an image rollback; do not restore a
live database merely to reverse this code change.

## Previous Release: Admin Dialog and Layout Updates

Frontend commit: `23f59272baf56de160a80e8cb313f64a3c5999ae`.
Released on 2026-10-11 at 20:08:43 Asia/Shanghai at the owner's request.
Twenty owner commits and test-only correction `3e42393` were pushed directly
to `main`. The correction scopes the policy switch assertion to the enable
checkbox instead of matching both switches. Its production frontend inputs
are identical to `23f5927`; the deployed marker records that application commit.

Includes shared scrolling dialogs, message-control detail dialogs, policy
strategy choices, question/log controls and empty states, and layout fixes for
keywords, scheduled restrictions, AI settings, users and bulk settings.
The new local preview tool is excluded from production build inputs and was
not deployed. Only frontend was recreated; API/Bot retain their container IDs
and code `8bc559669c94f7126ae0359eabb1e472f287290e`. No schema or production
configuration changes were made.

Backup directory:
`/opt/1panel/docker/compose/telegram_bot/backups/admin-owner-20261011T120127Z-23f5927`.
A transaction-consistent database dump restored successfully in isolated
MySQL 8.4.6 with no network access; table names and migration versions matched
production. Live writes continued, so cross-time row counts were not compared.
Source/configuration, uploads, the previous frontend image and a rollback
command are preserved; backup checksums passed before deployment.

CI for `3e42393` passed Go/MySQL tests, race, vet, frontend build and all
38 browser tests:
https://github.com/kj163kj/telegram_bot/actions/runs/38137845020 .
Local frontend build and browser validation also passed after correcting the
ambiguous assertion (36 unchanged cases plus two targeted reruns).
Published short-screen checks passed for five dialogs at desktop/mobile widths
and 640px height. Dialog bounds stayed within the viewport, with no JavaScript
exceptions or horizontal page overflow. Representative screenshots were inspected.
Forty regular desktop/mobile published page checks also passed. Authenticated
scenes used intercepted API fixtures with zero production writes. Evidence is
saved as `published-validation.tar.gz` in the backup directory; release/image
metadata, metrics and this archive are covered by `RELEASE_SHA256SUMS`.

All three services are healthy. API database and all 14 Bot task readiness
checks passed. Pending/failed Telegram updates and content jobs, failed deletion
tasks and unknown actions were zero. Six reviews remained pending and five AI
failures were recorded for the day. The webhook worker had 11 historical
failures and a current successful heartbeat. These records were not modified.

Use the backup's `rollback-command.txt` to restore the previous frontend image;
do not restore a live database for this frontend rollback. Real Telegram group
acceptance remains deferred by the owner.

## Previous Release: Owner Admin Updates

Frontend commit: `8f58e3cd25ad5d3cc14c83911be293063045987d`.
Released on 2026-10-11 at 16:52:36 Asia/Shanghai at the owner's request.
The owner's commits were already on GitHub; `git push origin main` confirmed
the branch was current. Only frontend was recreated. API/Bot retain
`8bc559669c94f7126ae0359eabb1e472f287290e` and their existing container IDs.
No schema or production configuration changes were made.

Includes the owner's restored font sizes/weights, command-setting version
preservation, Passkey identity dialog, profile overflow fix, review cards,
admin user dialog placement, question search/pagination and keyword/settings
layout changes. This supersedes the previous release's 400/600 weight choice.

Backup directory:
`/opt/1panel/docker/compose/telegram_bot/backups/admin-owner-20261011T085127Z-8f58e3c`.
The transaction-consistent database dump restored successfully in an isolated
MySQL 8.4.6 container with no network access. All table names and migration
versions matched production; live writes continued, so row counts from
different times were not compared. Source/configuration, uploads, old frontend
image, checksums and a frontend rollback command are preserved in that directory.

Application CI passed:
https://github.com/kj163kj/telegram_bot/actions/runs/38125436988 .
Go/MySQL tests, race, vet, frontend build and 38 browser tests passed.
Published asset smoke checks passed 28 desktop/mobile scenes, with no JavaScript
exceptions or horizontal page overflow. Authenticated scenes used intercepted
API fixtures and made no production writes. Four additional desktop/mobile
checks covered the user editor and Passkey identity dialogs; screenshots were
inspected. Published validation evidence and release/image metadata are saved
in the backup directory and verified by `RELEASE_SHA256SUMS`.
Real Telegram group acceptance remains deferred by the owner.

All three services are healthy; API database and all 14 Bot task readiness
checks passed. Pending/failed Telegram updates and content jobs, failed deletion
tasks and unknown actions were zero. Five reviews were pending and four AI
failures were recorded for the day. The webhook worker had five historical
failures but a current successful heartbeat. These records were not modified.

Use the backup's `rollback-command.txt` to restore the old frontend image.
Do not restore a live database to reverse this frontend release.

## Previous Release: Admin Style Optimization

Frontend commit: `9e8f023e9e7d11a62a231c9473980c24051dbfd7`.
The owner approved checkpoint 2 and explicitly requested push and production
deployment. Released on 2026-10-11 at 12:06:51 Asia/Shanghai. API and Bot retain
their existing images and container IDs; only frontend was recreated. No schema
or production configuration changes were made. `.frontend-release-commit`
records the deployed application version.

This release includes the missing message-control field guard, CSS modules and
tokens, all 12 admin style improvements, and the approved 400/600 font weights.
The original cream/gold design is retained. Mini App styling remains unchanged.

Backup directory:
`/opt/1panel/docker/compose/telegram_bot/backups/admin-style-20261011T040432Z-9e8f023`.
It contains a transaction-consistent database dump, source/configuration,
uploads, previous frontend image, rollback compose/command and checksums.
The dump restored successfully in an isolated MySQL 8.4.6 container with no
network access; table names and migration versions matched production. Live
writes continued, so row counts at different times were not compared. The
temporary restore container and its volume were removed. No production data
restore was performed.

Application CI passed:
https://github.com/kj163kj/telegram_bot/actions/runs/38110228620 .
This includes Go/MySQL tests, race, vet, frontend build and 32 browser tests.
Local visual verification covered 102 scenes; all 24 Mini App states had zero
pixel/style differences. Published asset smoke checks covered 14 desktop/mobile
scenes with no JavaScript exceptions or horizontal overflow. The login page used
the live API; authenticated admin and quiz checks used intercepted fixtures and
made zero production writes. Screenshots were inspected. Real Telegram group
acceptance remains deferred by the owner.

All three services are healthy. API database readiness and all 14 Bot worker
readiness checks passed. At verification, pending/failed Telegram updates,
pending/failed content jobs, failed deletions and unknown actions were zero.
One pending review and one AI failure earlier in the day remain visible; this
frontend release does not modify those records.

`style-validation.tar.gz`, `smoke-results.json`, `release-result.json` and image
metadata are preserved privately in the backup directory with checksums.
Automatic approval review blocked cleanup of local `%TEMP%\nmstyle\`; those
temporary files remain. Use the recorded frontend rollback command if needed;
do not restore a live database to reverse a CSS release.

## Previous Release: Dashboard Layout and Historical Queue Recovery

Frontend commit: `955f3b0dda1d3b135e7a866692f76a198f127b25`.
API/Bot remain at `8bc559669c94f7126ae0359eabb1e472f287290e`; their existing
removal of legacy group protection already fixes the nullable SQL query.
Frontend was replaced on 2026-10-11 around 08:29 Asia/Shanghai, with no API/Bot
restart or schema change. `.frontend-release-commit` records the frontend version.

Statistics date-range text now uses the existing setting colors and an accent
border. Both the four review-status tabs and three statistics tabs use equal
columns and horizontal centered content on desktop/mobile. Error paragraphs wrap.

Backup directory:
`/opt/1panel/docker/compose/telegram_bot/backups/dashboard-20261011T002920Z-955f3b0`.
It contains a consistent online database dump, source/configuration, uploads,
old frontend image, checksum manifest and frontend rollback compose/command.
Checksums passed before queue recovery. No database restore was performed for
this release; use the prior release's restored backup evidence as historical
validation, not as a restore check of this new dump.

The reported `until_at>UTC_TIMESTAMP()` NULL scan errors were historical failed
join requests preceding the policy release. Eight records across two groups
(six in the reported group) had no action ledger entries or later verification
records; Telegram membership checks reported all eight users as left. Recovery
preserved original queue/update IDs and payloads. A guarded transaction requeued
only those unchanged failed records and added one `maintenance/task_retry` audit
entry per record. Recovery did not directly approve any join request.

All eight updates completed on their first retry and each created one verification
token. All eight group notifications succeeded. All eight private messages failed
with Telegram 403 `bot can't initiate conversation with a user`; these action
failures remain recorded. The group notices provide the verification fallback.
At verification there were zero remaining NULL-query failures or unfinished
Telegram updates. Queue results and action outcomes are recorded in the backup's
`recovery-result.tsv` and `recovery-verification.tsv`.

Validation: frontend build, four targeted desktop/mobile browser regressions,
MySQL NULL-protection regression twice with race enabled, and Go vet passed.
Published frontend smoke checks passed at 1440x1000 and 390x844 with no horizontal
overflow or JavaScript exceptions; screenshots inspected. Browser API fixtures
made zero production writes. All three services healthy; API/Bot database and
worker readiness passed. Real Telegram test-group acceptance remains deferred.

Frontend rollback uses the recorded command and retains recovered verification
and audit data. Do not reverse external notifications or restore a live database
merely to roll back the layout.

## Previous Release: Policy Dialogs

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
