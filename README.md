# PostBot on Render

The default Dockerfile builds a static Go executable and runs it as an unprivileged user. The image contains the executable, CA certificates and time zone data. The default command uses Telegram webhooks and MongoDB. There is no Python runtime in this image.

**Use isolated credentials to test this build. Keep the existing service available for rollback.** Passing the local tests does not establish full Python parity. See [native coverage and release checks](docs/native.md).

## Deployment

For a new service, select New → Blueprint, connect this repo on `PostBot.Go` and use `render.yaml`. The Blueprint selects a free Docker web service and waits for passing checks. The Dockerfile owns both the build and startup commands. Supply the requested variables at setup and add account and feature variables in Environment. Use `false` for registration until cutover.

For Docker, leave Docker Command empty or use `./bin/postbot`. The image also supports `/usr/local/bin/postbot`. If you already have a Docker web service, keep it. Do not create another receiver with the same credentials. Use the default Dockerfile, leave the start command empty and set the health check path to `/health`. Render supplies `PORT`. No keepalive or polling receiver is required.

* Keep `BOT_TOKEN`, `OWNER_ID` or `OWNER_IDS`, `MONGODB_URI`, `MONGODB_DATABASE` and `WEBHOOK_SECRET_TOKEN`. Keep webhook authentication enabled.
* Set `WEBHOOK_URL` to the new HTTPS service origin or let Render supply its external hostname. An old origin would redirect registration and editor links to the previous service.
* Keep `API_ID`, `API_HASH` and `MT_SESSION` for account operations. Check the linked identity under `/mtproto_settings`. Keep the existing Python `PASS` value in Render Environment. A verified legacy value unlocks protected commands for configured owners only. Otherwise the bot prompts for the password. `OWNER_ACTION_PASSWORD` is optional and only overrides the password entered at that prompt. Leave it unset if you used only `PASS`. Never put secrets in the repository.
* Installation settings are loaded from MongoDB with environment defaults. Use the same bot identity for existing Telegram file references. Never run two receivers on the same live token or two workers on the same queue.
* Webhook registration is off by default. Use a dedicated test bot and test database. Remove the old service's `WEBHOOK_URL` so Render supplies the new URL. Keep a valid `WEBHOOK_SECRET_TOKEN` (1–256 letters, digits, underscores or hyphens).
* To register without shell access, set `REGISTER_WEBHOOK_ON_START=true` only on the intended receiver. The bot binds its port after MongoDB initialization, registers and verifies the webhook, sets menus and serves requests. Check the logs for `Webhook registration verified` and wait for `/health` to return 200. This setting repeats registration on every start, so remove it after successful registration when the token, URL and secret will stay unchanged. Alternatively run the binary with `register-webhook` once. Both paths preserve pending updates.
* For production, drain in-flight Python jobs, back up MongoDB and stop the old service before connecting the live credentials. A second worker may process pending operations even with registration disabled. Use one instance and avoid overlapping receivers during a switch.

### Native Go alternative

Choose the Blueprint path `render-native.yaml` on branch `PostBot.Go` to supply both commands automatically. A manual native service requires both fields. Use Go 1.27.5 from go.mod and the repository root. The build command is `sh scripts/build.sh`.

Start with `./bin/postbot`. The same registration and environment settings apply to both runtimes.

## Storage and rollback

Back up the existing installation. Finish in-flight Python deliveries before switching. After stopping Python, open /auto with the same bot identity. If all active, non-cancelled Python tasks are untouched queued jobs with supported photo covers, the owner can review their destinations and choose Import & Start. Import marks those Python documents as migrated and uses each original report message ID. Cancelling the preview leaves the Python jobs untouched. Jobs with existing receipts, ambiguous deliveries or unsupported snapshots require review in the Python service. Never requeue a migrated job without reconciling its deliveries. Native entries use `go_inbox_v1`. Each queue retains the setup ID of every task. Unconfirmed operations stay in review. Check Telegram receipts before issuing /cancel to release a blocked queue. Pending updates use the bot token to protect their content. Drain the inbox before token rotation.

Open /post → Import Posts and forward a post. The bot saves a new draft and preserves valid URLs, asking only for missing or unsupported links. Check media and formatting before publishing. To roll back, stop the Go service, reconcile pending sends and restore the original Python service and webhook. Do not drop pending updates or delete the database.

## Post and edit workflows

* Open /post → New Post and send a name of up to 100 characters. Choose Title for the normal input or Virtual Editor. The builder refreshes its preview after content changes.
* Use Buttons to adjust individual labels, links, copy text, colors and layout. Use Links to update URLs in order. Add a label first and set its URL in Links, or send Label - https://example.org. Foreign callbacks are never reused.
* Destination accepts up to ten channels or groups. Select chats and confirm to replace the draft list. Use Remove and the numbered list to remove one saved destination.
* **Publish sends immediately.** Choose Review for a separate confirmation screen. Both paths freeze the content and destinations before delivery. Check Telegram before retrying any delivery reported as uncertain.
* Open /edit and forward a post or send its Telegram link. Stage caption, media, button, URL or video cover changes. Save Edit applies them together. Cancel Edit leaves the source unchanged.
* Members with active access can open Font and Post from /start. Their drafts are separate from owner drafts and do not inherit owner destinations. Only owners can use administrative commands.

## Compatibility checks

`Dockerfile.compat` retains the earlier Go and Python integration for reference testing. It builds against the exact Python commit listed in `runtime/source.json`. The optional `serve-features` command needs this compatibility image. Its tests run separately from Go tests. They do not establish native behavior. Historical reports in docs describe earlier revisions.
