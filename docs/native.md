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
| TestLegacyDraftIsolation | Shared Python drafts remain untouched and outside the Go draft library |
| TestNativeEnvironment | Existing environment defaults and explicit empty settings |

## Additional native checks

* TestDraftLibraryPages checks navigation and isolation from shared records.
* TestPostImport and TestPrivateForwardImport check fresh links, resuming missing links and treating forwarded commands as content.
* TestScopedPostAccess checks the Font and Post menu, access expiry, restricted commands and destination isolation.
* TestCombinedEditAndCancel checks captions, links and covers in one edit and cancellation without changing the source.
* TestBuilderCounterAndPreview checks automatic previews and one count increment for two destinations.
* TestDraftDestinationRemoval checks that an explicitly empty list never falls back to installation defaults.
* TestIndividualButtonEdits covers changing a URL button to a styled copy button.
* TestRepairPendingAuto exercises source repair before any delivery, rejection of the wrong slot, cancellation and restart. A supplied video document stays a document and retains its file ID.
* TestResolveUnconfirmedGeneration supplies owner-verified links after an ambiguous File Bot response. No second generation request is made.
* TestNativeFormatEditor covers quality labels and helpers, custom video captions, entities, file IDs, extra media, switches, invalid input and isolated clearing.
* TestNativeFixedRoot distinguishes a directly opened Post panel from a child of Start.

* TestDirectAlbumCleanup checks two destinations before source cleanup.
* TestTelegramPublication and TestRichDraftButtons exercise message types, file IDs, captions, formatting and replacement of external actions with fresh URLs. TestLegacyAlbumPublication covers a photo and video preview and all preview IDs. The native draft album path accepts two to ten photos or videos without inline buttons. It blocks unsupported combinations.
* TestDraftTargetsIsolation checks that per-draft chat selections leave defaults unchanged.
* TestHiddenKeyboardRecovery checks channel keyboard updates and removal markers against delayed webhook events. The bounded cache is local to one process. Historical unobserved buttons cannot be recovered from this cache.
* TestSeparateAccountLookup checks a separate account page. Account requests never appear on destination keyboards.
* TestAutoBackupCompatibility checks native export, parsing, restoration, rejection of duplicate fields and retention of the previous version. Only the supported Auto fields are restored. Keep the original backup for Python-only settings. Previous restores the most recent pre-import snapshot. Review the recipient list before confirmation.

## Offline benchmarks

Run `go test -run '^$' -bench 'SeasonScan|NativeTaskPanel' -benchmem ./internal/server`. These measure validation of 300 labelled sources and construction of one task panel. They exclude Telegram, MongoDB and network latency.

* TestDirectChangeStream checks direct videos, counts and completion on the original message across restarts.
* TestTaskDestinationIsolation runs two jobs with distinct destinations on each of the four task commands.
* TestCustomResolutions and TestCustomResolutionScan check Auto settings with up to eight resolutions, invalid or duplicate entries and processing order for custom sizes.

* TestConfiguredLabelRepair checks custom quality aliases, field-only aliases, season and episode prefixes and conflicting labels. New Auto snapshots include scanner batch size, worker counts, progress intervals, metadata batch size and helper timing. Workers parse captions and prepare stored media references. Telegram deliveries stay ordered.
* TestTelegramAlbumCapture checks file IDs, captions and entities across album updates. Save after the expected count appears. TestDraftAlbumTypes covers mixed photo/video groups, audio groups, document groups and incompatible combinations.
* TestRenderCutoverConfig and TestRenderWebhookDefaults check Render defaults, explicit overrides, HTTPS and webhook secret validation.

* TestRecoveryActions checks restart, stale buttons, original report IDs, reconnect, link recheck, manual ranges, explicit regeneration and skipping one job. Only confirmed regeneration resets File Bot progress.
* TestImportPythonQueued checks migration of queued Python jobs with individual destinations, refusal of uncertain operations and rollback when a later task changes before import.
* TestProcessingLimits and TestParallelScanOrder cover input boundaries, progress updates and stable source order under parallel parsing.

## Release blockers

The Go command entry tests exercise sample paths. They do not cover the entire Python feature set. Compare live behavior before switching.

* Verify large ranges and damaged sources. Auto requests replacements for identifiable missing slots. Conflicting labels require manual review. Compare custom quality aliases, arbitrary resolutions, all advanced repair options and backup round trips against an actual installation. Native media reuse does not convert video documents into streaming video.
* Anime supports introductions, repeated templates and manual or generated quality links. Compare mixed templates, conflicting links and partial ranges with Python. Change and copy need comparison on quality rounds, missing IDs, hidden keyboards, direct mode and albums.
* Compare draft types, templates, external buttons and previously queued deliveries using a disposable copy of the original data. Imported data is not a guarantee that every field renders.
* Account lookup, link replacement, access lists, promotion and exports need full permission and edge case verification. Native promotion resolves usernames through the linked account and checks the destination. Use only isolated test accounts. Do not grant real permissions for a smoke test.
* A database record in review is never proof of success. Reconcile interrupted operations before switching services. Queue state and inbox data must fit MongoDB document limits. Use a single instance.
* Measure CPU, memory, traffic, cold start and queue drain against Python on the same Render plan. Inspect all 24 rules in Telegram, including Back targets and page cleanup. No production performance claim follows from the offline tests.
