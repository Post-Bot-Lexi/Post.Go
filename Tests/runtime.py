"""Run with a local disposable Mongo on 27091 and staged handlers. No live accounts."""
import json
import hashlib
import resource
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import time
import uuid

import pymongo
import requests

assert os.environ.get("LOCAL_MONGO_TEST") == "1"
uri = "mongodb://127.0.0.1:27091"
db = pymongo.MongoClient(uri, serverSelectionTimeoutMS=3000)["test_" + uuid.uuid4().hex]
root = "http://127.0.0.1:18326"
headers = {"X-Telegram-Bot-Api-Secret-Token": "fixture"}
session = requests.Session()
session.trust_env = False
with tempfile.TemporaryDirectory() as folder:
    log = Path(folder, "calls")
    env = dict(PATH=os.environ["PATH"], BOT_TOKEN="12:dummy", OWNER_ID="7", WEBHOOK_SECRET_TOKEN="fixture",
               PORT="18326", MONGODB_URI=uri, MONGODB_DATABASE=db.name, POSTBOT_FIXTURE="1",
               FIXTURE_LOG=str(log), PYTHONPATH=str(Path(__file__).resolve().parent / "offline"),
               WEBHOOK_URL="https://example.invalid/webhook")
    env.update(API_ID="123", API_HASH="fixture", MT_SESSION="fake")
    identity = hashlib.sha256("\0".join(env[k] for k in ("API_ID", "API_HASH", "MT_SESSION")).encode()).hexdigest()
    db.settings.insert_one(dict(_id="installation", verified={"session": identity},
        change_chats=[-1001111111112], anime_chats=[-1001111111114], links_chat=-1001111111115,
        helpers=["OneFileBot"], audio="Hindi #Official", branding="@Example", button_url="https://t.me/Example"))
    proc = subprocess.Popen([str(Path(sys.argv[1]).resolve()), "serve-features"], env=env, cwd=sys.argv[2])
    try:
        for _ in range(400):
            assert proc.poll() is None
            try:
                if session.get(root + "/health", timeout=1).ok:
                    break
            except requests.ConnectionError:
                pass
            time.sleep(.1)
        else:
            raise AssertionError("startup failed")
        assert session.get(root + "/internal/ready").status_code == 404
        assert session.post(root + "/webhook", json={}).status_code == 403
        for index, cmd in enumerate(("start post edit anime change auto copy_messages caption "
                                    "replace_media ongoing allpromo font_changer details settings "
                                    "post_settings auto_settings anime_settings change_settings mtproto_settings "
                                    "file_bots_settings ong_settings cancel").split(), 1):
            old = len(log.read_text().splitlines()) if log.exists() else 0
            data = {"update_id": index, "message": {"message_id": index, "date": int(time.time()),
                    "from": {"id": 7, "is_bot": False, "first_name": "Owner"},
                    "chat": {"type": "private", "id": 7}, "text": "/" + cmd}}
            for _ in range(2):
                assert session.post(root + "/webhook", headers=headers, json=data, timeout=5).ok
            for _ in range(200):
                row = db.go_feature_inbox_v1.find_one({"seq": index})
                if row and row["state"] in {"done", "review"}:
                    break
                time.sleep(.03)
            assert row["state"] == "done" and row["attempt"] == 1 and "raw" not in row, (cmd, row["state"])
            calls = [json.loads(line) for line in log.read_text().splitlines()[old:]]
            sent = [p for method, p in calls if method == "sendMessage" and p.get("text") not in ("\u2063", "...")]
            assert sent and "Go preview" not in sent[0]["text"], (cmd, calls)
            for pos, message in enumerate(sent):
                keyboard = (message.get("reply_markup") or {}).get("keyboard")
                if not keyboard:
                    continue
                assert pos > 0 and message["text"] == "<i>Select a option below.👇</i>", (cmd, sent)
                choices = [key for row in keyboard for key in row if "request_chat" in key]
                assert [key["text"] for key in choices] == ["Cʜᴀɴɴᴇʟ", "Gʀᴏᴜᴘ"]
                assert [key["request_chat"]["chat_is_channel"] for key in choices] == [True, False]
                assert all(key["request_chat"]["user_administrator_rights"]["can_manage_chat"] is True
                           for key in choices)
                assert not any("request_users" in key or "request_user" in key for row in keyboard for key in row)
            if cmd == "copy_messages":
                assert any((p.get("reply_markup") or {}).get("keyboard") for p in sent)
            print(cmd, sent[0]["text"][:45])
        assert db.go_feature_inbox_v1.count_documents({}) == index
        print(index, "commands passed, duplicate deliveries suppressed")
        # The retired singular spelling must never create work or reply.
        index += 1
        old = log.stat().st_size
        retired = {"update_id": index, "message": {"message_id": index, "date": int(time.time()),
                   "from": {"id": 7, "is_bot": False, "first_name": "Owner"},
                   "chat": {"type": "private", "id": 7}, "text": "/copy_message"}}
        assert session.post(root + "/webhook", headers=headers, json=retired, timeout=5).ok
        assert not db.go_feature_inbox_v1.find_one({"seq": index}), "retired alias created work"
        assert log.stat().st_size == old, "retired alias sent a reply"
        def send(tap=None, **payload):
            global index
            index += 1
            old = len(log.read_text().splitlines())
            data = {"update_id": index, "message": {"message_id": index, "date": int(time.time()),
                    "from": {"id": 7, "is_bot": False, "first_name": "Owner"},
                    "chat": {"type": "private", "id": 7}, **payload}}
            if tap:
                msg = data.pop("message")
                actor = msg["from"]
                msg.update(message_id=tap[0], text="Anime", **{"from": {"id": 12, "is_bot": True, "first_name": "Bot"}})
                data["callback_query"] = {"from": actor, "id": str(index), "chat_instance": "fixture",
                                          "message": msg, "data": tap[1]}
            assert session.post(root + "/webhook", headers=headers, json=data, timeout=5).ok
            for _ in range(200):
                if db.go_feature_inbox_v1.find_one({"seq": index, "state": "done"}):
                    break
                time.sleep(.03)
            else:
                raise AssertionError(("incomplete input", index))
            return [json.loads(line) for line in log.read_text().splitlines()[old:]]

        def forward(mid):
            return send(text="Example", forward_origin={"type": "channel", "chat": {"type": "channel",
                "id": -1001111111119}, "message_id": mid, "date": int(time.time())})

        cancel_queued = "--cancel-queued" in sys.argv[3:]
        cover = [{"file_id": "photo", "file_unique_id": "unique", "width": 320, "height": 180}]
        for name in ("change", "auto", "copy_messages"):
            trace = send(text="/" + name)
            if name == "copy_messages":
                trace += forward(7)
                trace += send(text="Confirm")
            for mid in (100, 200):
                if name == "change":
                    trace += send(photo=cover, caption="Cover")
                trace += forward(mid)
                trace += forward(mid + (2 if name == "auto" else 1))
                if name == "auto":
                    trace += send(photo=cover, caption="‣ Example Series\n➥ 𝐒ᴇᴀsᴏɴ: 01 Complete Series\n➥ 𝐄ᴘɪsᴏᴅᴇ: 01\n➥ 𝐀ᴜᴅɪᴏ: Hindi #Official\n➥ 𝐐ᴜᴀʟɪᴛʏ: Multi Quality\n◉ Presented By: @Example")
            tasks = {"auto": db.auto_jobs_temp, "change": db.change_task_queue_items,
                     "copy_messages": db.copy_task_queue_items}[name]
            def panel_id(item):
                return item.get("mid") or item.get("panel_message_id") or item.get("task", {}).get("change_report_message_id")
            ids = {panel_id(row) for row in tasks.find({"uid": 7})}
            edits = {p.get("message_id") for method, p in trace if method == "editMessageText"}
            assert len(ids) == 2 and ids <= edits, (name, ids, edits, [p.get("text","")[:100] for _,p in trace])
            if not cancel_queued and name == "copy_messages":
                before_copy = len(log.read_text().splitlines())
                last = tasks.find_one({"sequence": 2})
                send(tap=(last["mid"], "copyq:start:" + last["_id"]))
                for _ in range(200):
                    if not tasks.find_one():
                        break
                    time.sleep(.03)
                assert not tasks.find_one(), "worker did not finish"
                history = [json.loads(line) for line in log.read_text().splitlines()[before_copy:]]
                copied = [p["message_id"] for method, p in history if method == "copyMessage"]
                assert copied == [100, 101, 200, 201], copied
                assert ids == {p["message_id"] for method, p in history
                               if method == "editMessageText" and "✨ Copy completed successfully." in p["text"]}
                print("copy reports verified")
            if not cancel_queued and name in ("change", "auto"):
                start = next(p for m, p in reversed(trace) if m == "editMessageText"
                             and p.get("reply_markup", {}).get("inline_keyboard"))
                action = start["reply_markup"]["inline_keyboard"][0][0]["callback_data"]
                old = len(log.read_text().splitlines())
                send(tap=(start["message_id"], action))
                marker = "✨ Posted episodes" if name == "auto" else "✨ Range complete."
                for _ in range(300):
                    # Ignore an incomplete last line during concurrent writes.
                    lines = log.read_bytes().split(b"\n")[old:-1]
                    result = [json.loads(line) for line in lines]
                    reports = [p for method, p in result if method == "editMessageText" and marker in p["text"]]
                    if len(reports) >= 2:
                        break
                    time.sleep(.04)
                assert [p["message_id"] for p in reports] == sorted(ids), (name, ids, reports)
                if name == "change":
                    assert all("delivered 2" in p["text"] for p in reports)
                    assert [p["video"] for method, p in result if method == "sendVideo"] == [
                        "video-100", "video-101", "video-200", "video-201"]
                else:
                    assert all(f"TASK {i}" in p["text"] for i, p in enumerate(reports, 1))
                    buttons = [btn for method, p in result if method == "sendPhoto"
                               for row in p.get("reply_markup", {}).get("inline_keyboard", []) for btn in row
                               if "OneFileBot?start=fixture_" in btn.get("url", "")]
                    assert len({btn["url"] for btn in buttons}) == 6, buttons
                print(name, "reports verified")
            send(text="/cancel")
            assert not tasks.find_one({"uid": 7, "status": {"$ne": "cancelled"}})
            print(name, "two independent task IDs verified")
        send(text="/anime")
        def collection(suffix):
            return db[next(k for k in db.list_collection_names() if k.endswith(suffix))]
        def anime_id():
            return collection("anime_sessions").find_one()["state"]["animeT_process_message_id"]
        first = anime_id()
        send(tap=(first, "animeT:starter:none"))
        send(text="First post")
        send(tap=(first, "anime:done"))
        send(tap=(first, "animeT:queue:no-starters"))
        second = anime_id()
        assert first != second, (first, second)
        send(text="Second post")
        send(tap=(second, "anime:done"))
        saved = collection("anime_task_queue_items")
        assert {row["task"]["animeT_process_message_id"] for row in saved.find()} == {first, second}
        if not cancel_queued:
            old = len(log.read_text().splitlines())
            send(tap=(second, "animeT:queue:start"))
            for _ in range(150):
                if not saved.find_one():
                    break
                time.sleep(.04)
            result = [json.loads(line) for line in log.read_text().splitlines()[old:]]
            assert not saved.find_one()
            assert [(p["message_id"], p["text"].splitlines()[1]) for method, p in result
                    if method == "editMessageText" and "✨ Delivery complete" in p["text"]] == [
                        (first, "Name: First post"), (second, "Name: Second post")]
            assert [p["text"] for method, p in result if method == "sendMessage"] == ["First post", "Second post"]
            print("anime reports verified")
        send(text="/cancel")
        assert not saved.find_one()
        print("anime two independent task IDs verified")
        requests_sent = [json.loads(line) for line in log.read_text().splitlines()]
        size = sum(len(json.dumps(p, ensure_ascii=False, separators=(",", ":")).encode())
                   for _, p in requests_sent)
        print("Mock API requests", len(requests_sent), "compact JSON payload bytes", size)
        assert not any(method in ("getUpdates", "getFile") for method, _ in requests_sent)
        time.sleep(.25)
        after_cleanup = log.stat().st_size
        time.sleep(1)
        assert log.stat().st_size == after_cleanup, "unexpected idle Telegram traffic"
    finally:
        proc.terminate()
        proc.wait(timeout=35)
        db.client.drop_database(db.name)
        usage = resource.getrusage(resource.RUSAGE_CHILDREN)
        print("Child CPU seconds", round(usage.ru_utime + usage.ru_stime, 3),
              "largest child peak RSS KiB (Linux)", usage.ru_maxrss)
