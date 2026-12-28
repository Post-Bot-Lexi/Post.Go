# Storage and compatibility

One bot per database. Use only disposable data in this draft. Python readback and rollback have not been demonstrated.

| Collection | Keys and responsibility |
|---|---|
| go_inbox_v1 | Bot and update ID. Records encrypted input, due time, cancellation, delivery cursor, helper progress, receipts and review status. Successful broadcast receipts include chat and message IDs. Completed entries expire after seven days. |
| go_panels_v1 | Owner and bot key. Stores the current panel, actions, active flow, prompt IDs, queue and job snapshots. Existing queue writes match revision, active update and step. |
| go_pickers_v1 | Picker request IDs, selection, keyboard opening and cancellation state. Some task pickers live in the corresponding panel queue. |
| go_review_notices_v1 | Boot claim and retry deadline for prior checkpoint notices. |
| go_auto_runs_v1 | Earlier operation journal. Existing unresolved records still block unsafe replay. Native delivery progress lives in the inbox. |
| settings, feature_settings | Installation settings, Auto configuration, saved revisions and fallback configuration. |
| drafts | Configured owners share owner and admin_id zero drafts. The bot scope also accepts older drafts without go_bot. |
| auto_jobs_temp, auto_job_items_temp | Python compatibility. Eligible queued tasks require explicit import. Ambiguous deliveries remain blocked. |
| telegram_rate_limits | Bot API and MTProto deadlines, restored at startup. |
| converted_media_ids, bot_source_keyboards, go_custom_emoji_v1, bot_profiles | Converted Telegram file IDs, source keyboards, emoji fallback text and bot profile. |
| go_owner_failures_v1 | Owner operation failure records. |
| anime_sessions, anime_task_queues, anime_task_queue_items, anime_generated_links | Instance-specific prefixes possible. Drain and reconcile first. |
| change_task_queues, change_task_queue_items, copy_task_queue_items, scan_tasks, scam_tasks, addadmin_temporary_states, allpromo_pending | No replay or schema changes. Reconcile pending effects before switching. |

The Python Mongo adapter also holds transient state in memory including runtime_scheduled_tasks. Audit delayed sends, permissions and pending cleanup independently of MongoDB backups. No conversion, broad TTL changes or cleanup of legacy records. TestMongo verifies preservation of an ObjectID and an integer beyond exact float64 precision. A complete PyMongo round trip for dates, nulls, indexes and all legacy documents is outstanding.

## Recovery boundary

The retired Go input runner is no longer used. No existing database collections are dropped. Check any pre-native drafts before migration. Runtime connections, locks, timers, per-session peer lookups and unconfirmed upload buffers stay in memory. MongoDB records the logical work, not a snapshot of the Go process. A crash between Telegram acceptance and the receipt write can require manual review. A cancellation claim can be repeated during its database-only phase. A send with an unknown outcome cannot be safely repeated.
