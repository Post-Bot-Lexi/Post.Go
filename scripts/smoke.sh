#!/bin/sh
# Run with an empty, disposable local MongoDB. No Telegram update is submitted.
set -eu
env -i PORT=18235 BOT_TOKEN=12:dummy OWNER_ID=7 WEBHOOK_SECRET_TOKEN=fake MONGODB_URI=mongodb://127.0.0.1:27091 MONGODB_DATABASE=smoke_test ./bin/postbot &
pid=$!
trap 'kill "$pid" 2>/dev/null || true' EXIT
curl --noproxy '*' -fsS --retry 6 --retry-connrefused --retry-delay 1 http://127.0.0.1:18235/health
test "$(curl --noproxy '*' -s -o /dev/null -w '%{http_code}' -X POST http://127.0.0.1:18235/webhook)" = 403
kill -TERM "$pid"
wait "$pid"
trap - EXIT
