"""Run with a PostBot.py checkout path and its test dependencies installed."""
import html
import json
import os
from pathlib import Path
import re
import sys
from unittest.mock import patch

checkout = Path(sys.argv[1]).resolve()
sys.path[:0] = [str(checkout), str(checkout / "Tests")]
os.environ.clear()
from test_installation import Installation
import bot

commands = """
start settings post edit anime change auto copy_message copy_messages caption
fake_buttons replace_media ongoing allpromo font_changer details post_settings
auto_settings anime_settings change_settings mtproto_settings file_bots_settings
ong_settings nonuser_message_settings export replace_links done cancel
""".split()
cases = {cmd: (cmd, "") for cmd in commands}
for name, callback in {
    "settings_post": "cfg:open:post",
    "settings_auto": "as:open",
    "settings_anime": "cfg:open:anime",
    "settings_change": "cfg:open:change",
    "settings_ongoing": "cfg:open:ongoing",
    "settings_caption": "cfg:open:caption",
    "settings_fake": "cfg:open:fake",
    "settings_mtproto": "cfg:open:mtproto",
    "settings_files": "cfg:open:files",
}.items():
    cases[name] = ("settings", callback)
cases["edit_open"] = ("edit", "")
for action in ("p_buttons", "p_btn_add", "p_title_menu", "p_title", "p_media", "p_edit_back", "p_edit_cancel", "p_edit_cover"):
    cases[action] = ("edit", action)
for action in ("post_import", "post_drafts"):
    cases[action] = ("post", action)

dynamic = ("p_name", "p_title_menu", "p_buttons", "p_btn_edit", "p_btn_color",
           "p_all_color", "p_btn_text", "p_btn_link", "p_btn_copy", "p_media", "p_title", "p_rich_post", "builder", "p_btn_links", "empty_links")
for action in dynamic:
    cases["draft_" + action] = ("post", action)

def all_text_italic(value):
    depth = 0
    found = False
    for token in re.findall(r"<[^>]+>|[^<]+", value):
        lower = token.lower()
        if lower == "<i>":
            depth += 1
        elif lower == "</i>":
            depth -= 1
        elif not token.startswith("<") and token.strip():
            if depth <= 0:
                return False
            found = True
    return found and depth == 0


snapshots = {}
for name, (cmd, action) in cases.items():
    h = Installation()
    h.setUp()
    try:
        h.stack.enter_context(patch("features.copy_queue.clear"))
        h.message(1, text="/" + cmd)
        if name != cmd:
            h.calls.clear()
            if cmd == "edit":
                with patch.object(bot, "_edit_source_permission", return_value=(True, "")):
                    media = {"video": {"file_id": "file100"}} if name == "p_edit_cover" else {}
                    h.forward(2, 100, **media)
                if action:
                    action += ":" + list(bot.EDIT_DRAFTS)[-1][1]
            if action:
                h.calls.clear()
                if name.startswith("draft_"):
                    draft = {"created_by": h.uid, "id": "DEMO", "name": "Case Sensitive",
                             "button_items": [{"text": "Open", "kind": "url", "url": "https://example.org"}],
                             "button_row_formats": [1]}
                    h.stack.enter_context(patch.object(bot, "draft_load", return_value=draft))
                    h.stack.enter_context(patch.object(bot, "_builder_preview_refresh"))
                    action += ":DEMO:i:0" if action.startswith("p_btn_") else ":DEMO"
                if name == "draft_builder":
                    bot.builder(h.uid, 401, draft)
                elif name == "draft_empty_links":
                    draft["button_items"] = []
                    h.tap(401, "p_btn_links:DEMO")
                else:
                    h.tap(401, action)
        panel = next(p for method, p in h.calls if method in ("sendMessage", "editMessageText")
                     and (name != "draft_p_btn_links" or method == "editMessageText")
                     and not (p.get("reply_markup") or {}).get("remove_keyboard"))
        rows = (panel.get("reply_markup") or {}).get("inline_keyboard", [])
        snapshots[name] = {
            "text": html.unescape(re.sub("<[^>]+>", "", panel["text"])),
            "raw_text": panel["text"],
            "rows": [[[b["text"], b.get("style", "")] for b in row] for row in rows],
            "prompt_italic": not rows and all_text_italic(panel["text"]),
        }
    finally:
        h.doCleanups()

target = Path(__file__).resolve().parents[1] / "internal/server/testdata/python_ui.json"
target.write_text(json.dumps(snapshots, ensure_ascii=False, indent=2) + "\n", encoding="utf8")
