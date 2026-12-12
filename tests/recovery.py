"""Exercise crash replay, real backup/restore and concurrent clients on loopback."""
import concurrent.futures
import hashlib
import json
import os
from pathlib import Path
import socket
import subprocess
import sys
import tempfile
import time
from urllib.error import HTTPError, URLError
from urllib.request import Request, urlopen

ROOT = Path(__file__).resolve().parents[1]
SERVER = Path(os.getenv("CHLOVOID_SERVER", ROOT/"bin/chlovoid-server")).resolve()
BACKUP = ROOT / "deploy/backup.py"


class Instance:
    def __init__(self, root):
        self.root = root
        with socket.socket() as sock:
            sock.bind(("127.0.0.1", 0))
            listen = "127.0.0.1:%s" % sock.getsockname()[1]
        self.url = "http://" + listen + "/api/"
        self.token = os.urandom(32).hex()
        self.proc = subprocess.Popen([SERVER, "-listen", listen, "-vault", root / "vault",
                                      "-state", root / "state"],
                                     env={**os.environ, "CHLOVOID_TOKEN": self.token})
        for _ in range(3000):
            try:
                self.call("memos")
                return
            except URLError:
                if self.proc.poll() is not None:
                    raise
                time.sleep(.01)
        self.stop()
        raise TimeoutError("server startup")

    def stop(self, crash=False):
        if crash:
            self.proc.kill()
        else:
            self.proc.terminate()
        self.proc.wait(timeout=15)

    def call(self, api, payload=None, method=None):
        req = Request(self.url + api, method=method,
                      data=None if payload is None else json.dumps(payload).encode(),
                      headers={"Authorization": "Bearer " + self.token, "Content-Type": "application/json"})
        for attempt in range(12):
            try:
                with urlopen(req, timeout=15) as response:
                    return json.load(response)
            except HTTPError as e:
                if e.code == 409:
                    return json.load(e)
                if e.code != 429:
                    raise
                time.sleep(.05 * (attempt + 1))
        raise TimeoutError("rate limited")


def main():
    with tempfile.TemporaryDirectory() as tmp:
        home = Path(tmp)
        live = home/"live"
        restored = home/"restored"
        archive = home/"backup.zip"
        uuid = "0193b5a2-7c10-7000-8000-000000000001"
        body = {"operations": [{"kind": "append_memo", "id": uuid, "memo": {
            "id": uuid, "body": "durable", "created_at": "2026-01-01T12:00:00Z"}}]}
        app = Instance(live)
        try:
            locked = subprocess.run([SERVER, "-listen", "127.0.0.1:0", "-vault", live/"vault",
                                     "-state", live/"other-state"], env={**os.environ,"CHLOVOID_TOKEN":app.token},
                                    timeout=5,capture_output=True)
            assert locked.returncode and b"vault already locked" in locked.stderr
            first = app.call("sync", body)
        finally:
            app.stop(True)
        app = Instance(live)
        try:
            assert app.call("sync", body)["results"] == first["results"]
            assert len(app.call("memos")["items"]) == 1
            conflict = json.loads(json.dumps(body))
            conflict["operations"][0]["memo"]["body"] = "changed"
            assert app.call("sync", conflict)["results"][0]["status"] == "invalid"
            route = "notes/projects/test.md"
            base = app.call(route, {"content": "baseline"}, "PUT")["note"]["sha256"]

            def writer(i):
                return app.call(route, {"base_sha256": base, "content": str(i)}, "PUT")
            with concurrent.futures.ThreadPoolExecutor(max_workers=6) as pool:
                results = list(pool.map(writer, range(12)))
            assert sum(r["status"] == "ok" for r in results) == 1
            assert len({r["conflict_path"] for r in results if r["status"] == "conflict"}) == 11
            assert {f.read_text() for f in (live/"vault/projects").glob("*.md")} == set(map(str, range(12)))
        finally:
            app.stop()
        subprocess.run([sys.executable, BACKUP, "save", live/"vault", live/"state", archive],check=True)
        subprocess.run([sys.executable, BACKUP, "restore", archive, restored],check=True)
        def hashes(root):
            return {f.relative_to(root):hashlib.sha256(f.read_bytes()).digest()
                    for f in root.rglob("*") if f.is_file() and f.name!=".chlovoid.lock"}
        assert hashes(live/"vault") == hashes(restored/"vault")
        app = Instance(restored)
        try:
            replay = app.call("sync", {**body, "cursor": first["cursor"]})
            assert replay["reset"] and replay["results"] == first["results"]
            assert len(replay["changes"]) == 13
        finally:
            app.stop()
        print("OK: crash replay, changed operation ID rejection, 12 concurrent writers, verified restore")


if __name__ == "__main__":
    main()
