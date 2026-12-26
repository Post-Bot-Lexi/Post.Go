# Storage and compatibility

One bot per database. Use only disposable data in this draft. Python readback and rollback have not been demonstrated.

| Collection | Keys and responsibility |
|---|---|
| go_inbox_v1 | Bot and update ID string. Indexed state, due date and sequence. Conditional claim before dispatch. Only completed records get expiry after seven days. Review or stranded sending entries block later work for that user until reconciled. |
| go_panels_v1, go_pickers_v1 | Bot and owner key, active message, allowed callback values, picker IDs and selections. |
| go_auto_input_v1 | Bot and owner key, revision, boot stamp, panel, draft and ordered seasons. Native document replaced only on matched revision. A queued entry contains source bounds, original details bytes and optional BSON policy. Input cancellation clears temporary content and retains a tombstone. BSON document size remains a limit. |
| go_auto_runs_v1 | Embedded key of bot, owner and run. Immutable operation list, revision, attempt, due time and confirmed results. Every result append requires the previous revision. No automatic resend after unknown outcome. |
| settings, feature_settings | Read installation, fall back to legacy installation, copy missing installation on explicit Post settings save. Only post_chat changes on existing installation. Auto snapshot reads settings/auto. Legacy auto_settings and ongoing_settings need compatibility work. |
| drafts | Native drafts scoped by go_bot plus admin_id and id. Targeted data updates. Existing shared Python admin_id zero is deliberately left untouched until ownership and rollback testing. |
| auto_jobs_temp, auto_job_items_temp | Active Python headers block a new Auto command. Items, mappings and legacy checkpoints are never converted. |
| telegram_rate_limits, process_cancel_fences, converted_media_ids | Existing Python retry, cancellation and media data untouched. No shared cross-runtime fencing. |
| anime_sessions, anime_task_queues, anime_task_queue_items, anime_generated_links | Instance-specific prefixes possible. Drain and reconcile first. |
| change_task_queues, change_task_queue_items, copy_task_queue_items, scan_tasks, scam_tasks, addadmin_temporary_states, allpromo_pending | No replay or schema changes. Reconcile pending effects before switching. |

The Python Mongo adapter also holds transient state in memory including runtime_scheduled_tasks. Audit delayed sends, permissions and pending cleanup independently of MongoDB backups. No conversion, broad TTL changes or cleanup of legacy records. TestMongo verifies preservation of an ObjectID and an integer beyond exact float64 precision. A complete PyMongo round trip for dates, nulls, indexes and all legacy documents is outstanding.
