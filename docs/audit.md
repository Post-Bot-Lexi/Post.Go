# Go migration audit

Historical review of merge ddd5ab4 against the Python reference 10b40a4. The default Go branch is PostBot.Go. Keep the production webhook on Python.

## Regression coverage

Run the repository workflow with disposable MongoDB on port 27091 and LOCAL_MONGO_TEST=1. The independent tests in internal/server and internal/auto exercise draft cleanup on command changes, failed inputs, cancellation during waits, review holds, startup notices, mixed seasons and repeated helper links. The HTTP fixture uses a fake Telegram transport. TestDrain simulates 22 seasons. These tests do not measure Telegram delivery throughput.

## Verification work

1. The native queue now uses the MongoDB inbox and panel records. Exercise scanning, every change destination, saved message IDs, helper replies, mapped final posts, pinning and reports in order. Verify repair, retry and skip on a single failed task.
2. Verify session reuse, reconnect and safe reconciliation of uncertain deliveries.
3. Implement remaining command and editor flows. TestAuditOtherCommands checks response availability only. TestUnavailableRunnerPreservesQueue verifies that a missing helper configuration cannot consume the queue. Replace these preview expectations with end-to-end assertions as handlers land.
4. Validate existing settings and pending Python records against a sanitized database copy. Legacy checkpoint notices require review. Test restart, concurrent starts, cancellation and rollback before cutover.
5. Finish Python test mapping and the 25-rule UI and performance audit. Verify webhook registration, delivery, resource usage and rollback in isolation. Exclude widgets and alarm clock.
