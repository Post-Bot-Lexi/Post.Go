# Owner-controlled runbook

**Blocked. Do not deploy this draft.** See [coverage](parity.md), [schema](schema.md), [configuration](environment.md) and [measurements](benchmarks.md).

## Local verification

Use Go 1.27.5, a race-capable C compiler and disposable MongoDB 7.0.24 on loopback port 27091. Run `sh Tests/check.sh`, then `sh Tests/smoke.sh`. Tests create randomly named test databases and drop only those databases. The smoke test uses a separate smoke_test database and dummy credentials. It checks health, a forbidden webhook and SIGTERM.

The proposed Render native service build is `go mod download && go mod verify && mkdir -p bin && go build -trimpath -o bin/postbot ./cmd/postbot`. Start with `./bin/postbot`. Bind on the supplied PORT and use /health. Set `REGISTER_WEBHOOK_ON_START=false` during manual cutover. The build has no polling or Python dependency. Render class capacity is unverified.

## Independent staging checklist

- Obtain separate authorization for an isolated bot, database, MTProto account and specific test chats. Verify identity and admin rights before any send.
- Compare Python and Go traces for each source case. Test new and populated settings, hidden commands, owner separation, UTF-16 entities, keyboard dismissal, rich previews, uploads, signed links and expired tokens in real clients.
- Repeat /auto at each input step. Reject one fresh send and retain the old range. Queue a valid season, partially enter the next one, reset, restart and continue. Check that cancellation survives restart.
- Reconcile in-flight sends and test repeated FloodWait, helper disconnect, blocked delivery, replacement input, Skip, rolling restart and rollback. Keep the 22-process workload offline.
- Complete all missing features and pass independent grading before considering production.

## Future switch and rollback

1. Verify backup and practice isolated restore plus Python readback. Freeze new work, drain or checkpoint pending work, and reconcile every uncertain operation against delivery records. Record webhook configuration and backlog securely.
2. After owner approval, stop Python and confirm all helpers and workers have exited. Never share an active identity between receivers. Preserve bot credentials, application and session identity, owner list and database privately. Use the new Render metadata. Review explicit webhook and editor URLs. Old Web App buttons may still point to the old hostname.
3. Only after registration and session support are complete, verify getMe, MongoDB, helper identity and setWebhook with drop_pending_updates=false. Check getWebhookInfo, pending count and errors. Validate one scoped draft, authorized test delivery, deduplication and recovery. Monitor resource use.
4. On divergence, unauthorized activity, duplicate effects, session mismatch or webhook failure, stop Go first. Preserve new writes. Reconcile all uncertain sends, pending updates and checkpoints. Restore compatible state and Python URL, restart Python and verify webhook ownership and queue state. Never blindly restore an older snapshot or replay all tasks.

Successful PR checks produce the postbot-linux-amd64-review Actions artifact. Extract the archive to preserve executable permissions. This is a test build. Use only an isolated MongoDB database and synthetic credentials.
