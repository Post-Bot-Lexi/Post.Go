# PostBot on Render

This is a staged Go migration. Keep production on the existing service until the owner has tested the replacement with isolated credentials.

## Which build to test

* The Dockerfile runs `postbot serve-features`. Go owns the public listener, webhook authentication, update deduplication, MongoDB inbox, ordering, cancellation priority, health and editor routing. One private Python worker runs the reference features and their existing task journals. Both processes run inside one service. No separate Python deployment or polling receiver is needed.
* Running the Go executable without arguments runs the native preview. It still has incomplete commands. The Docker integration tests do not certify native parity.
* The image builds against the exact public PostBot.py commit in `runtime/source.json`. The build verifies each required file before packaging and strips receiver startup. No code is fetched at runtime. Updating the reference requires reviewing the manifest, build pin and CI pin together.

## Test setup

Use one Render Docker Web Service with health path `/health`, the default Docker command, and a **separate** test token, owner, database and test account. The worker runs recovery on startup. Never let two instances recover the same tasks. No keepalive or polling fallback is installed.

Keep the Python environment variable names. The essentials are `BOT_TOKEN`, `OWNER_ID` or `OWNER_IDS`, `MONGODB_URI`, `MONGODB_DATABASE` and `WEBHOOK_SECRET_TOKEN`. Keep webhook verification enabled. Preserve `BOT_INSTANCE_ID`, feature settings, passwords and MTProto credentials for the matching installation. Use the new HTTPS service origin as `WEBHOOK_URL` or let Render supply the hostname. A copied old URL would point the editor and registration to the old service. Render supplies `PORT`.

Registration is explicit. Only after confirming the token and service URL, use `postbot register-webhook` in the matching environment. This changes Telegram routing and keeps pending updates. No production registration was performed as part of this migration.

## Recovery

The feature inbox uses a separate collection, `go_feature_inbox_v1`. Completed entries drop the encrypted body and expire after seven days. Pending bodies depend on the same bot token. Drain before rotation. Interrupted dispatches stay in review. Inspect destination receipts and the feature journal before issuing /cancel to release a blocked owner. A completed inbox entry confirms handler handoff, not successful publication. Avoid overlapping deployments. Stop the replacement before restoring Python and registering its original webhook. Reconcile outstanding Go updates before rollback.

See [migration work and acceptance criteria](docs/finish.md) for remaining native ports. Earlier audit documents describe the standalone preview at their recorded commits.
