"""Local synthetic performance smoke test, run from repository root via make bench."""
import datetime
import json
from pathlib import Path
import sqlite3
import statistics
import subprocess
from tempfile import TemporaryDirectory
from time import perf_counter
from recovery import Instance


def rss(proc):
    return round(int(subprocess.check_output(["ps", "-o", "rss=", "-p", str(proc.pid)]))/1024, 2)


def populate(vault, notes, memos):
    for name in ["projects", "memos"]:
        (vault/name).mkdir(parents=True)
    for i in range(notes):
        content = f"# 项目日志 {i}\n" + "文档优化与测试 notes build status and diary work #记录\n"*90
        (vault/"projects"/f"{i}.md").write_text(content.encode()[:4096].decode(errors="ignore"))
    for d in range(0, memos, 100):
        date = datetime.date(2025, 1, 1)+datetime.timedelta(days=d//100)
        with (vault/"memos"/f"{date}.md").open("w") as f:
            for i in range(d, min(memos, d+100)):
                f.write(f"<!-- memo: 0193b5a2-7c10-7000-8000-{i:012x} | 12:{i%60:02d}:00 -->\n记录 {i} #测试 ")
                f.write("示例日记内容 "*6+"\n\n---\n\n")


def measure(notes, memos):
    with TemporaryDirectory() as work:
        root = Path(work)
        populate(root/"vault", notes, memos)
        result = {"notes": notes, "memos": memos}
        start = perf_counter()
        app = Instance(root)
        try:
            result["initial_ms"] = round((perf_counter()-start)*1000, 2)
            result["initial_rss_mib"] = rss(app.proc)
            with sqlite3.connect(root/"state"/"index.sqlite") as db:
                epoch, revision = db.execute("select epoch, revision from clock").fetchone()
                assert revision == notes+memos
                result["index_mib"] = round(db.execute("pragma page_count").fetchone()[0] *
                                            db.execute("pragma page_size").fetchone()[0] / 2**20, 2)
            for route, data in [("notes/tree", None), ("sync", {"cursor":f"{epoch}:{revision}","operations":[]}),
                                ("search?q=notes",None)]:
                samples = []
                for _ in range(10):
                    start = perf_counter()
                    value = app.call(route, data)
                    samples.append((perf_counter()-start)*1000)
                    if route == "sync":
                        assert not value["changes"]
                result[route+"_median_ms"] = round(statistics.median(samples), 2)
            start = perf_counter()
            app.call("memos", {"id":"0193b5a2-7c10-7000-8001-000000000001",
                               "created_at":"2026-01-15T08:00:00Z","body":"记录一下"})
            result["post_ms"] = round((perf_counter()-start)*1000, 2)
            result["rss_mib"] = rss(app.proc)
        finally:
            app.stop()
        start = perf_counter()
        app = Instance(root)
        try:
            result["restart_ms"] = round((perf_counter()-start)*1000, 2)
            result["restart_rss_mib"] = rss(app.proc)
        finally:
            app.stop()
        print(json.dumps(result), flush=True)


if __name__ == "__main__":
    measure(0, 0)
    measure(1000, 5000)
