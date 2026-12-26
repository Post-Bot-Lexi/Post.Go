# Migration handoff and acceptance tests

This document is the original migration plan. See [native coverage](native.md) for implementation progress and unresolved release checks.

## Implementation prompt

Work directly on Post-Bot-Lexi/PostBot.go's default branch PostBot.Go. Read Post-Bot-Lexi/PostBot.py as a reference only. Compare both current revisions before changing anything. Preserve concurrent changes. Do not switch production, register the real webhook, read production secrets, write live MongoDB or send live Telegram messages. The owner handles live tests.

1. Regenerate the command, callback, permission, environment, editor and BSON schema inventory from the pinned source. Verify dynamic routes and all protected operations. Replace preview refusals with complete native workflows. Map each source test to a behavioral Go test, including failed writes and stale input. A response alone proves very little.
2. Port source markup inspection, attributed forwards, direct and ranged copy, multi-destination queues, broadcast and report editing. Then port Change quality selection, captions, video covers and media ID reuse. Port Anime starters, template counts, links, quality mapping, range repair and exact parent navigation. Wire Auto to the native scanner, processing chats, file helpers, mapped final delivery, pinning, repair and reports. Preserve the distinct setup message of each queued task through its report.
3. Complete the editor, drafts, publication, editing, replacement, Ongoing, Caption, fonts, Details, permissions, grants, exports, admin tools and installation settings. Verify access by owner, denied user and expired grant. Read existing Python records without deleting or overwriting newer fields. Test rollback on a sanitized copy.
4. Compare native results against the same raw updates and scripted Telegram responses in isolation. Never shadow-send to Telegram. Remove a Python dependency only after its entire stateful flow passes. Remove the compatibility runtime and Python build stage after all native flows pass, including restart and cancellation.
5. Run vet, normal and race tests with disposable MongoDB. Benchmark end-to-end admission, actual queue drain, memory, CPU, transferred bytes and idle requests on matching resources. Report unresolved gaps with evidence. Do not award a production rating based on parser benchmarks.

## Rule checks for each workflow

| Rules | Required evidence |
|---|---|
| 1–5, 8–9 | Uppercase bold underlined heading, one blank line, italic body. Italic plain prompts with ✨ for success. Internal small caps with ✚ Add and ❮❮ Back. Back only in children. Edit the current panel and retire transient messages. |
| 6–7 | Owner checks on every administrative entry, callback and resume. Event-driven webhook and timers, no idle scans, polling or self-pings. |
| 10–14 | New slash response succeeds before batch cleanup. Preserve old UI on failure, clear page prompts on navigation, edit same ID, preserve external buttons exactly and bind Back to a fixed parent without history. |
| 15–18 | No artificial waits. Share helpers. Measure latency, CPU, RAM, bandwidth and concurrency. Kill at each checkpoint and demonstrate that cancellation persists. |
| 19–22 | Compare original bytes or file IDs, captions, UTF-16 entity ranges and keyboards. Reuse existing media IDs where Telegram permits. Check English UI, consistent tone and 48 meaningful visible body characters. Verify real client wrapping separately. |
| 23 | Editable feature message followed immediately by separate italic “Select a option below.👇”. Cʜᴀɴɴᴇʟ and Gʀᴏᴜᴘ request managed chats with the appropriate channel flag. Validate manual forwards, links and all three ID forms. Append selections by edit. Dismiss with invisible removal message or exact ... after rejection. Delete helper and opener immediately. |
| 24 | Inject repeated exact retry_after and MTProto FloodWait on every operation. Persist deadline, offset and per-target receipt. One claimant retries each rejected operation in order. Cover multipart rewind, interruption, cancellation and uncertain delivery. Reconcile or hold for review. Never blindly repeat a send. |

## Reproduce offline

Run MongoDB 7 on 127.0.0.1 port 27091. Use a disposable checkout of the exact Python reference in a sibling directory named reference. Use a clean Python 3.12 virtual environment and Go from go.mod.

```sh
export LOCAL_MONGO_TEST=1
go vet ./...
go test -count=1 ./...
go test -race ./...
go test -run '^$' -bench FeatureAdmission -benchmem ./internal/server
go build -o bin/postbot ./cmd/postbot
python runtime/prepare.py ../reference staged
python -m pip install -r staged/requirements.txt pytest
cp -R ../reference/Tests ../reference/scripts staged/
(cd staged && python -m pytest -q Tests)
python Tests/runtime.py bin/postbot staged
python Tests/runtime.py bin/postbot staged --cancel-queued
```

The worker fixture blocks external sockets, uses dummy identities and removes its random test database. It exercises repeated webhook submissions, two tasks per special command, original report IDs for all four commands, unique helper URLs, native video file IDs and queued cancellation. It simulates the external MTProto session and helper replies. Real file bots, Telegram rendering, full season publication and Render resource usage remain separate acceptance tests.
