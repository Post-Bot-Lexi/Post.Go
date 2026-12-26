"""Isolated test process only. Deny non-local sockets before loading handlers."""
import os
import sys

if os.environ.get("POSTBOT_FIXTURE") == "1":
    def isolate(event, args):
        if event in {"socket.connect", "socket.getaddrinfo", "socket.sendto"}:
            addr = args[0] if event == "socket.getaddrinfo" else args[-1]
            if isinstance(addr, tuple):
                addr = addr[0]
            if addr not in {"127.0.0.1", "localhost", "::1"} and not str(addr).startswith("/"):
                raise AssertionError("External connection in offline test")
    sys.addaudithook(isolate)
    import itertools
    import json
    from types import SimpleNamespace
    import requests
    from aiogram import Bot
    sequence = itertools.count(10000)

    async def no_commands(*args, **kwargs):
        return True

    def fake(self, url, **kwargs):
        assert url.startswith("https://api.telegram.org/bot12:dummy/")
        method = url.split("/")[-1]
        data = kwargs.get("json", {})
        with open(os.environ["FIXTURE_LOG"], "a") as log:
            print(json.dumps([method, data]), file=log)
        result = {"message_id": data.get("message_id") or next(sequence)}
        if method == "getChat":
            result = {"id": int(data["chat_id"]), "type": "channel", "title": "Test"}
        if method == "getChatMember":
            result = {"status": "creator", "can_manage_chat": True, "can_post_messages": True}
        if method == "getMe":
            result = {"id": 12, "username": "ExampleBot", "is_bot": True}
        return SimpleNamespace(status_code=200, json=lambda: {"ok": True, "result": result})

    requests.Session.post = fake
    Bot.set_my_commands = Bot.delete_my_commands = no_commands
