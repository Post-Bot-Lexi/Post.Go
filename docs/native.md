# Native Go release checks

## What the tests exercise

Use a disposable MongoDB on loopback port 27091. Run from the repository root. The transport fixtures handle Telegram requests locally. No production credentials are required.

```sh
export LOCAL_MONGO_TEST=1
go mod verify
go vet ./...
go test -count=1 ./...
go test -race ./...
go test -run 'Native|Promo|Font' -count=1 -v ./internal/server
go run golang.org/x/vuln/cmd/govulncheck@v1.11.0 ./...
```

| Test | Evidence |
|---|---|
| TestNativeCommandEntry | Fresh responses for 29 command paths and cleanup ordering |
| TestNativeTaskReports | Two tasks per command, original setup and report IDs, duplicate protection, two copy destinations, forwarded buttons, video IDs and six Auto helper URLs |
| TestNativeTaskRecovery, TestNativeRepeatedWait | A rejected operation waits for its own deadline. Restart and cancellation are exercised with simulated deadlines |
| TestNativeNoUnconfirmedResend | Unconfirmed send held for review across startup |
| TestNativeAnimeLinks | Out-of-order manual links and generated helper links, quality button placement, unchanged external buttons and the original report ID |
| TestNativeAutoExtras | Native Auto settings override, season sticker, episode text and video note, cover IDs, poster and button layout |
| TestChangeQualityPositions | Per-episode and grouped quality indexing, including count resets |
| TestNativePolicySnapshot | Existing Auto quality settings and UTF-16 template expansion |
| TestNativeOwnerGrant, TestNativeExpiredPassword | Password challenge, encrypted input, owner restriction and expiry |
| TestNativePublish, TestNativeEdit | Saved version frozen for publication, delivery to two targets, unconfirmed publication and caption editing |
| TestLegacyDraftIsolation | Import creates a distinct draft and keeps unknown fields |
| TestNativeEnvironment | Existing environment defaults and explicit empty settings |

## Release blockers

The Go command entry tests exercise sample paths. They do not cover the entire Python feature set. Compare live behavior before switching.

* Verify large ranges and damaged sources. Native Auto holds incomplete ranges for review. Python's guided gap repair, helper reconciliation choices, document conversion and advanced settings editor still require comparison or implementation.
* Anime supports introductions, repeated templates and manual or generated quality links. Compare mixed templates, conflicting links and partial ranges with Python. Change and copy need comparison on quality rounds, missing IDs, hidden keyboards, direct mode and albums.
* Rich editing, review and publication cover one saved draft. Verify legacy drafts, multi-page libraries, other post types, templates, external button behavior, scheduled posts and reminder compatibility. Imported data is not a guarantee that every field renders.
* Account lookup, link replacement, access lists, promotion and exports need full permission and edge case verification. Native promotion resolves usernames through the linked account and checks the destination. Use only isolated test accounts. Do not grant real permissions for a smoke test.
* A database record in review is never proof of success. Reconcile interrupted operations before switching services. Queue state and inbox data must fit MongoDB document limits. Use a single instance.
* Measure CPU, memory, traffic, cold start and queue drain against Python on the same Render plan. Inspect all 24 rules in Telegram, including Back targets and page cleanup. No production performance claim follows from the offline tests.
