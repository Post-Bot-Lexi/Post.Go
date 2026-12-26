# PostBot on Render

The default Dockerfile builds a static Go executable and runs it as an unprivileged user. The image contains the executable, CA certificates and time zone data. The default command uses Telegram webhooks and MongoDB. There is no Python runtime in this image.

**Use isolated credentials to test this build. Keep the existing service available for rollback.** Passing the local tests does not establish full Python parity. See [native coverage and release checks](docs/native.md).

## Deployment

Create a single Render Docker Web Service. Use the default Dockerfile, leave the start command empty and set the health check path to `/health`. Render supplies `PORT`. No keepalive or polling receiver is required.

* Keep `BOT_TOKEN`, `OWNER_ID` or `OWNER_IDS`, `MONGODB_URI`, `MONGODB_DATABASE` and `WEBHOOK_SECRET_TOKEN`. Keep webhook authentication enabled.
* Set `WEBHOOK_URL` to the new HTTPS service origin or let Render supply its external hostname. An old origin would redirect registration and editor links to the previous service.
* Keep `API_ID`, `API_HASH` and `MT_SESSION` for account operations. Check the linked identity under `/mtproto_settings`. Use `OWNER_ACTION_PASSWORD` for protected commands.
* Installation settings are loaded from MongoDB with environment defaults. Use the same bot identity for existing Telegram file references. Never run two receivers on the same live token or two workers on the same queue.
* Registration is explicit. Run `postbot register-webhook` with the matching credentials and URL only when ready to switch. The command preserves pending Telegram updates. Never register the production webhook from a test environment.

## Storage and rollback

Back up the existing installation. Drain legacy tasks first. Pending Python tasks are not converted to native checkpoints. Native entries use `go_inbox_v1`. Each queue retains the setup ID of every task. Unconfirmed operations stay in review. Check Telegram receipts before issuing /cancel to release a blocked queue. Pending updates use the bot token to protect their content. Drain the inbox before token rotation.

Use the Post menu to import a copy of the latest shared or personal Python draft. The original record remains untouched. Check media and formatting before publishing. To roll back, stop the Go service, reconcile pending sends and restore the original Python service and webhook. Do not drop pending updates or delete the database.

## Compatibility checks

`Dockerfile.compat` retains the earlier Go and Python integration for reference testing. It builds against the exact Python commit listed in `runtime/source.json`. The optional `serve-features` command needs this compatibility image. Its tests run separately from Go tests. They do not establish native behavior. Historical reports in docs describe earlier revisions.
