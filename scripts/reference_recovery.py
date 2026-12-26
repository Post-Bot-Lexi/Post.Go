"""Run with env -i and -I from a disposable 10b40a4 source copy."""
import os
import sys
import unittest

if any(os.getenv(key) for key in ("BOT_TOKEN", "MT_SESSION", "MONGODB_URI", "API_HASH")):
    raise SystemExit("Use an isolated environment.")


def offline(event, args):
    if event.startswith(("socket.connect", "socket.sendto", "socket.getaddrinfo",
                         "socket.bind", "subprocess.", "os.system")):
        raise PermissionError(event)


sys.addaudithook(offline)
sys.path[:0] = [os.getcwd(), os.path.join(os.getcwd(), "tests")]
names = [
    "test_repeat_auto_restarts_only_unfinished_input",
    "test_auto_startup_only_recovers_previous_boot_draft",
    "test_auto_failed_fresh_prompt_preserves_range",
    "test_auto_repeat_keeps_queued_task_and_resets_only_next_range",
]
suite = unittest.defaultTestLoader.loadTestsFromNames(
    ["test_auto_settings.SettingsUI." + name for name in names]
)
result = unittest.TextTestRunner(verbosity=2).run(suite)
sys.exit(not result.wasSuccessful())
