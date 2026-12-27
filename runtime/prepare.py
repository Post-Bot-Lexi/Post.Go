"""Stage verified compatibility handlers. Never fetch code at service startup."""
from pathlib import Path
from hashlib import sha256
import json
import shutil
import sys

source, dest = map(Path, sys.argv[1:])
manifest = json.loads(Path(__file__).with_name("source.json").read_text())
for name, expected in manifest["files"].items():
    raw = (source / name).read_bytes()
    actual = sha256(raw).hexdigest()
    if actual != expected:
        raise SystemExit(f"Unexpected Python revision for {name}: expected {expected}, got {actual}")
    if name == "bot.py":
        # Go owns webhook registration, receipt, scheduling and acknowledgement.
        # Do not import either Python entry point or allow a polling fallback.
        text = raw.decode()
        start = text.index("def start_update_receiver():")
        end = text.index("def register_default_admin_rights()", start)
        text = text[:start] + text[end:text.index("def register_webhook():", end)]
        text = text.replace('print(f"UPDATE ERROR: {exc}", flush=True)\n            traceback.print_exc()', 'raise')
        if "start_polling(" in text or "start_update_receiver()" in text:
            raise SystemExit("Unexpected transport in handler module")
        raw = text.encode()
    out = dest / name
    out.parent.mkdir(exist_ok=True, parents=True)
    out.write_bytes(raw)
shutil.copyfile(Path(__file__).with_name("features_app.py"), dest / "features_app.py")
