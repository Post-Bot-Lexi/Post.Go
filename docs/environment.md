# Configuration review

See [lookups](lookups.tsv) for Python sites. Never copy production values into tests. Server configuration is read once by Configure. Invalid startup input fails closed. TestWebhook exercises the combined fixture. TestPickerRoundTrip covers saved values and removal. Full per-key fixtures are pending.

| Input | Format, default and precedence | Sensitivity | Go use |
|---|---|---|---|
| BOT_TOKEN | Required numeric bot ID and token separated by a colon | Secret | HTTP and Mini App authentication |
| OWNER_ID, OWNER_IDS, OWNER_ID_&lt;number&gt; | Positive decimal IDs, comma, semicolon or whitespace. Union. At least one required | Private | Owners |
| MONGODB_URI, MONGODB_DATABASE | Required MongoDB URI and separate installation database | Secret URI, private name | MongoDB client |
| WEBHOOK_SECRET_TOKEN | Required unless explicitly disabled | Secret | Telegram header |
| REQUIRE_WEBHOOK_SECRET | Default true. Accept true, yes, on, 1 and false, no, off, 0. Invalid value fails | Policy | Header validation |
| WEBHOOK_URL, RENDER_EXTERNAL_URL, RENDER_EXTERNAL_HOSTNAME | First nonempty wins. Absolute HTTPS for URLs, bare hostname last. Append /webhook once | Public | Editor links. Render supplies the default webhook origin |
| PORT | Decimal 1 through 65535, default 5000 | Public | Bind all interfaces |
| POST_DESTINATION_ID | Optional single chat ID. settings installation post_chat wins, then feature_settings if installation absent, then environment. Empty saved array clears | Private | New drafts |
| API_ID, API_HASH, MT_SESSION | Optional decimal application ID, hash and Telethon v1 string. Required for helpers | Private ID, secret hash and session | Go MTProto client and account verification |
| PASS | Retain the exact Python value. An empty or unrecognized value leaves the password challenge enabled. | Secret | Only configured owners with a validated legacy setting skip the challenge |
| OWNER_ACTION_PASSWORD | Optional custom response to the challenge | Secret | The original verifier applies when unset |
| REGISTER_WEBHOOK_ON_START | On for Render web services outside pull request previews, off elsewhere | Policy | Set false to disable or true to enable explicitly |
| BOT_INSTANCE_ID | Optional normalized identifier, default primary | Private | Legacy anime prefix pending |
| FILE_BOTS, LINKS_CHANNEL_ID | Optional comma-separated handles and numeric chat, defaults empty | Private | Pending |
| CHANGE_DESTINATION_IDS, ANIME_DESTINATION_ID | Optional comma-separated numeric chats. Saved lists override Python defaults | Private | Pending |
| CAPTION_DESTINATION_ID, CAPTION_AUDIO, CAPTION_BRANDING, QUALITY_BUTTON_URL | Optional numeric ID, text, attribution and HTTP(S) URL, defaults unset | Private | Pending |
| RENDER_GIT_COMMIT | Optional source build metadata | Public | Pending |

The Python source uses two dynamic lookups for the helper credential trio and enumerates owner keys. No new runtime variable is required. LOCAL_MONGO_TEST enables tests only.

## Explicit webhook cutover

For manual cutover set `REGISTER_WEBHOOK_ON_START=false` before startup. After migration acceptance, stop the previous consumer, start the Go service, check its health and run `./bin/postbot register-webhook` once with the target environment. This mode exits without starting a worker. It verifies bot identity, preserves pending updates, requests five connections and checks the resulting URL and connection count. An unconfirmed registration requires operator review. Do not run against the production bot during migration.

## MTProto account

Keep API_ID, API_HASH and MT_SESSION in the hosting service environment. The session format matches Telethon StringSession version 1. Each approved account is bound to its credential fingerprint in settings.installation. The credentials themselves are never copied to the settings document. Opening the settings panel does not contact Telegram. Use Existing Session requests the user identity. Disconnect disables the binding locally. Revoke the session in Telegram Devices to sign out.

For a new session, run `go run ./cmd/mtproto-auth` on a trusted local machine with a private interactive terminal, stty, API_ID and API_HASH. It requests the phone, login code and two-step verification password if needed. Treat the printed value as a password. Do not run it in CI, service logs or a shared terminal. Use `go run ./cmd/mtproto-auth --existing` to check an existing session without printing it. Replace the environment value and verify the new account before use.
