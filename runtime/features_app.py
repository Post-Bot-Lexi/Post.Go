"""Private loopback adapter. Public HTTP and durable admission belong to Go."""
import asyncio
import hmac
import os
from flask import request
import bot

app = bot.app


def initialize():
    if not bot.supabase or not bot.OWNER_IDS:
        raise RuntimeError("Storage or owner configuration unavailable")
    for feature in ("anime", "auto", "forward", "change", "fake", "ongoing", "addadmin", "scan", "allpromo"):
        if not getattr(bot, "_" + feature + "_feature", None):
            raise RuntimeError(f"Failed to load {feature}")
    if not bot._ensure_aiogram_transport():
        raise RuntimeError("Telegram configuration unavailable")
    bot._initialize_background_services()


@app.get("/internal/ready")
def ready():
    return "", 204


@app.post("/internal/dispatch")
def dispatch():
    if not hmac.compare_digest(request.headers.get("X-Local-Auth", ""), os.environ["POSTBOT_LOCAL_AUTH"]):
        return "", 403
    data = request.get_json()
    update = bot.AiogramUpdate.model_validate(data, context={"bot": bot._AIROGRAM_BOT})
    for kind in ("message", "callback_query", "channel_post", "edited_channel_post"):
        event = getattr(update, kind, None)
        if event is None:
            continue
        payload = event.model_dump(mode="python", by_alias=True, exclude_none=True)
        if kind == "message" and payload["chat"]["type"] != "private":
            if payload.get("pinned_message"):
                bot.tg("deleteMessage", {"chat_id": payload["chat"]["id"], "message_id": payload["message_id"]})
            return "", 204
        actor = int((payload.get("from") or {}).get("id") or 0)
        if kind == "callback_query":
            if actor not in bot.OWNER_IDS:
                return "", 403
            bot.ACK_BACKGROUND.submit(bot.answer, payload["id"])
        if kind == "message" and actor and bot._AIROGRAM_LOOP and bot._COMMAND_SCOPE_USERS.get(actor) != bot.is_admin(actor):
            asyncio.run_coroutine_threadsafe(bot._register_user_command_scope(actor), bot._AIROGRAM_LOOP)
        # Synchronous handoff lets Go acknowledge completion only after the
        # handler returns or transfers work to its own durable feature queue.
        bot._process_update(bot._prepare_queued_update({kind: payload}))
        return "", 204
    return "", 400


def create_app():
    initialize()
    return app
