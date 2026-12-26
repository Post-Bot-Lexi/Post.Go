# Migration review

**Review build only. Keep Python active.** See [independent audit](audit.md). Python reference moved from 0baa9177a27a6a6558c1cf7f5ef7723484d572a0 to [10b40a4](https://github.com/Post-Bot-Lexi/PostBot.py/commit/10b40a4db1bba2ba1647dd0eddfd1e6cf4bb9eda) via [PR 43](https://github.com/Post-Bot-Lexi/PostBot.py/pull/43). It changes only features/auto.py and tests/test_auto_settings.py. The Go base is daa3139628095acbeefba2742ee418564ac50f1a. No production calls or deployment are part of verification.

[Source cases](source-tests.tsv) lists 621 test functions. Eight have a direct mapping. Other rows require review even where a new test overlaps. [Symbols](symbols.tsv) lists static Python functions and parameters. [Routes](routes.tsv) records each Flask registration. These indexes include historical names for audit only. Dynamic callback and collection coverage is incomplete. Regenerate from a disposable checkout with `python3 -I scripts/inventory.py ../baseline`.

## Auto command and recovery

All inputs below are private owner messages. The destination code is in internal/server/autoinput.go. Tests use the HTTP handler, MongoDB and a fake Bot API transport. TestAutoProcessRestart starts two new Go test processes against the same disposable database, one before cancellation and one after. Other startup tests replace the boot ID in memory. No real Telegram account or Render redeploy was used.

| Python behavior | Input and expected result | Persistence | Go evidence | Scope |
|---|---|---|---|---|
| auto.handle_message | /auto during first, last or details sends one fresh Step 1 prompt. Only after successful response and conditional save, batch-delete the old prompt and command | Retain draft ID, ordinal and earlier queue. Clear range | TestRepeatAuto | Native inputs |
| auto.handle_message | Rejection or missing message ID leaves original input and panel untouched | No draft revision change | TestAutoFailedFreshPrompt | Native inputs |
| auto._queue_controls | Reopen queued status or begin another range. Repeating during the next range preserves the first season | Separate draft and ordered seasons | TestAutoQueueRepeat | Native queue |
| auto.recover_pending | Skip same-boot input, offer Continue or removal on a new boot. Continue retains the first source ID | Boot stamp, panel ID, revision | TestAutoBoot | Native queue |
| auto._advance_queue | Competing Start callbacks require the same owner, panel and current revision. Running status cannot relaunch | Conditional running transition | TestAutoStartOnce | Injected worker only |
| auto._cancel | Cancel drafts and queued seasons even when acknowledgement fails. Reject stale writes | Cancelled tombstone | TestAutoCancelFailedReply, TestAutoCancellationDuringReset, TestAutoBoot | Input only |
| auto._recovery_panel | Warn on prior journal or Python active work, never replay it from /auto | Existing records untouched | TestAutoCheckpoint, TestAutoLegacyUncertain | Manual reconciliation |
| auto._episode_number, _quality, _season_number | Normalize styled input and validate complete slots or infer a fully blank range | In memory | TestMetadata, TestScan | Selected aliases only |
| auto._scan_range, _advance_queue | Ordered processing, helper, final, first pin. Repeated wait and uncertain send handling | Journal revision and ordered results | TestDrain, TestAmbiguous, TestJournal | Synthetic pipeline |

**Execution boundary.** The binary accepts ranges and stores details. Its StartAuto hook has no production adapter. Start reports an unavailable worker and keeps the queue. The model has no live scan, media processing, helper account, link repair, reports or real posting. Caption validation and configuration snapshots are partial. Python records block execution and are never imported as Go inputs. A crashed running task stays held. A failed startup notice can be reopened by command. Other commands do not implement the complete supersession lifecycle. Multi-instance boot coordination, recovery after Mongo failures, callback deadlines, per-task Skip, running cancellation and the full 24-rule suite remain release blockers.

## Other workflows

All administrative rows are owner-only. Missing paths have no Go side effects or test coverage.

| Source | Input, transition and result | State | Go evidence | Status |
|---|---|---|---|---|
| bot.webhook, _health_response | GET / and /health, POST /webhook. Authenticate, insert and deduplicate | go_inbox_v1 | TestWebhook, TestMongo | Partial. Private messages and callbacks only |
| bot._nonuser_message_payload, root_menu_rows | /start or denied command. Default Lexi entities and disabled preview | go_panels_v1 | TestWebhook, TestPanelActions | Partial. Public users receive default denial. Access modes and command scopes missing |
| owner_settings.configure, destination_picker.selection | /settings and /post_settings. Open panel, choose chats, confirm, dismiss keyboard | settings and go_pickers_v1 | TestPickerRoundTrip, TestPicker | Partial. Other feature settings missing |
| bot.post_menu, draft_save | /post, create draft, latest draft, editor and preview | Scoped drafts | TestMongo | Partial. No complete library, import, duplicate or publication |
| bot.post_editor_* | Signed load, save, preview, first upload and rich content | drafts.data | TestEditor, TestMongo | Partial. Browser, media and Telegram rendering unverified |
| bot._rich_post_payload | Preview HTML, embed and file IDs | drafts | richPreview | Partial. Inline switch, layout and preview cleanup missing |
| bot.process_message | /details shows own ID, /done and /cancel handle selection | Panel or picker | TestPickerRoundTrip | Partial |
| core.mtproto_admin, anime_autolinks | Import Telethon v1 IPv4 and IPv6 sessions | Memory only | TestTelethon | Synthetic parser only |
| features.anime, change, replace_media | /anime, /change and /replace_media queues, mapping, covers | Legacy queues | Pending | Missing |
| bot and core.scheduled_task_queue | /edit, scheduling, delayed publishing and cleanup | Drafts and transient tasks | Pending | Missing |
| features.ongoing, caption_details, fake | /ongoing, /caption, /fake_buttons and templates | Settings | Pending | Missing |
| features.forward, copy_queue | /copy_messages and /copy_message reuse flow | Copy queue | Pending | Missing |
| owner_settings._run_protected | /export, /replace_links, /add_admin, /access_settings, /nonuser_message_settings | Password, grants and permissions | Pending | Locked out |
| features.allpromo, bot.font_menu | /allpromo, /font_changer and additional owner utilities | Multiple | Pending | Missing |
| Explicit exclusions | Widgets and Alarm Clock, /extract, /reset, /stop, /commands | Leave historical records unchanged | TestWebhook covers selected URLs | No registered handlers or assets |

The four original PR 43 Python tests passed offline under CPython 3.12.16 using pinned dependencies, a disposable source copy, an empty environment and disabled network calls. The harness logged unavailable unrelated admin storage and missing credentials for background cleanup. The Go transport assertions check the actual cleanup request order. No real messages were sent or deleted.
