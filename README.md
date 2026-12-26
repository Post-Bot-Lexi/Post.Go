# PostBot on Render

The default Dockerfile builds a static Go executable and runs it as an unprivileged user. The image contains the executable, CA certificates and time zone data. The default command uses Telegram webhooks and MongoDB. There is no Python runtime in this image.

**Use isolated credentials to test this build. Keep the existing service available for rollback.** Passing the local tests does not establish full Python parity. See [native coverage and release checks](docs/native.md).

## Deployment

For a new service, select New → Blueprint, connect this repo on `PostBot.Go` and use `render.yaml`. The Blueprint selects a free Docker web service and waits for passing checks. The Dockerfile owns both the build and startup commands. Supply the requested variables at setup and add account and feature variables in Environment. Use `false` for registration until cutover.

If you already have a Docker web service, keep it and clear any custom Docker command once. Do not create another receiver with the same credentials. Use the default Dockerfile, leave the start command empty and set the health check path to `/health`. Render supplies `PORT`. No keepalive or polling receiver is required.

* Keep `BOT_TOKEN`, `OWNER_ID` or `OWNER_IDS`, `MONGODB_URI`, `MONGODB_DATABASE` and `WEBHOOK_SECRET_TOKEN`. Keep webhook authentication enabled.
* Set `WEBHOOK_URL` to the new HTTPS service origin or let Render supply its external hostname. An old origin would redirect registration and editor links to the previous service.
* Keep `API_ID`, `API_HASH` and `MT_SESSION` for account operations. Check the linked identity under `/mtproto_settings`. Keep the existing Python `PASS` value in Render Environment. A verified legacy value unlocks protected commands for configured owners only. Otherwise the bot prompts for the password. `OWNER_ACTION_PASSWORD` is optional and only overrides the password entered at that prompt. Leave it unset if you used only `PASS`. Never put secrets in the repository.
* Installation settings are loaded from MongoDB with environment defaults. Use the same bot identity for existing Telegram file references. Never run two receivers on the same live token or two workers on the same queue.
* Webhook registration is off by default. Use a dedicated test bot and test database. Remove the old service's `WEBHOOK_URL` so Render supplies the new URL. Keep a valid `WEBHOOK_SECRET_TOKEN` (1–256 letters, digits, underscores or hyphens).
* To register without shell access, set `REGISTER_WEBHOOK_ON_START=true` only on the intended receiver. The bot binds its port after MongoDB initialization, registers and verifies the webhook, sets menus and serves requests. Check the logs for `Webhook registration verified` and wait for `/health` to return 200. This setting repeats registration on every start, so remove it after successful registration when the token, URL and secret will stay unchanged. Alternatively run the binary with `register-webhook` once. Both paths preserve pending updates.
* For production, drain in-flight Python jobs, back up MongoDB and stop the old service before connecting the live credentials. A second worker may process pending operations even with registration disabled. Use one instance and avoid overlapping receivers during a switch.

### Native Go alternative

Use Go 1.27.5 from go.mod with the repository root as the working directory. Docker pins this version and is the recommended choice. For the native Go runtime use this build command.

```sh
mkdir -p bin && GOMAXPROCS=2 GOMEMLIMIT=1550MiB CGO_ENABLED=0 go build -p=1 -gcflags="github.com/gotd/td/tg=-N -l" -trimpath -ldflags="-s -w" -o bin/postbot ./cmd/postbot
```

Start with `./bin/postbot`. The same registration and environment settings apply to both runtimes.

## Storage and rollback

Back up the existing installation. Finish in-flight Python deliveries before switching. After stopping Python, open /auto with the same bot identity. If all active, non-cancelled Python tasks are untouched queued jobs with supported photo covers, the owner can review their destinations and choose Import & Start. Import marks those Python documents as migrated and uses each original report message ID. Cancelling the preview leaves the Python jobs untouched. Jobs with existing receipts, ambiguous deliveries or unsupported snapshots require review in the Python service. Never requeue a migrated job without reconciling its deliveries. Native entries use `go_inbox_v1`. Each queue retains the setup ID of every task. Unconfirmed operations stay in review. Check Telegram receipts before issuing /cancel to release a blocked queue. Pending updates use the bot token to protect their content. Drain the inbox before token rotation.

Use the Post menu to import a copy of the latest shared or personal Python draft. The original record remains untouched. Check media and formatting before publishing. To roll back, stop the Go service, reconcile pending sends and restore the original Python service and webhook. Do not drop pending updates or delete the database.

## Compatibility checks

`Dockerfile.compat` retains the earlier Go and Python integration for reference testing. It builds against the exact Python commit listed in `runtime/source.json`. The optional `serve-features` command needs this compatibility image. Its tests run separately from Go tests. They do not establish native behavior. Historical reports in docs describe earlier revisions.
