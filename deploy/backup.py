#!/usr/bin/env python3
"""Offline snapshot and verified restore. Use a stopped single-writer vault."""
import argparse
import hashlib
import json
import os
from pathlib import Path, PurePosixPath
import sqlite3
from tempfile import TemporaryDirectory
import zipfile

AREAS = {"projects", "blog", "memos", "assets", ".history"}


def copy(src, dest):
    h = hashlib.sha256()
    while data := src.read(128 * 1024):
        h.update(data)
        dest.write(data)
    return h.hexdigest()


def check(db):
    if db.execute("PRAGMA integrity_check").fetchall() != [("ok",)]:
        raise ValueError("SQLite integrity check failed")


def backup(vault, state, target):
    if not all((vault / area).is_dir() for area in AREAS - {".history"}):
        raise ValueError("missing vault directories")
    if not (state / "index.sqlite").is_file():
        raise ValueError("missing index.sqlite")
    if target.resolve().is_relative_to(vault.resolve()):
        raise ValueError("choose a path outside the vault")
    with TemporaryDirectory(dir=target.parent) as work:
        snapshot = Path(work) / "index.sqlite"
        with sqlite3.connect((state / "index.sqlite").resolve().as_uri()+"?mode=ro", uri=True) as src, sqlite3.connect(snapshot) as dst:
            src.backup(dst)
            check(dst)
        entries = {}
        archive = Path(work) / "snapshot.zip"
        with zipfile.ZipFile(archive, 'x', compression=zipfile.ZIP_DEFLATED) as z:
            for area in sorted(AREAS):
                root = vault / area
                if root.is_symlink():
                    raise ValueError("linked vault directory")
                if not root.exists():
                    continue
                for directory, folders, files in os.walk(root, onerror=fail):
                    for name in folders + files:
                        p = Path(directory) / name
                        if p.is_symlink():
                            raise ValueError("symlinks cannot be backed up")
                        key = "vault/" + p.relative_to(vault).as_posix()
                        if p.is_dir():
                            z.writestr(key + "/", b"")
                        elif p.is_file():
                            with p.open("rb") as f, z.open(key,"w",force_zip64=True) as out:
                                entries[key] = copy(f, out)
                        else:
                            raise ValueError("special file in vault")
            with snapshot.open("rb") as f, z.open("state/index.sqlite","w",force_zip64=True) as out:
                entries["state/index.sqlite"] = copy(f, out)
            z.writestr("manifest.json", json.dumps(entries, sort_keys=True))
        with archive.open("rb") as f:
            os.fsync(f.fileno())
        os.link(archive, target)  # refuse overwrites, including dangling links


def fail(err):
    raise err


def restore(archive, target):
    if target.exists() or target.is_symlink():
        raise FileExistsError(target)
    with zipfile.ZipFile(archive) as z, TemporaryDirectory(dir=target.parent) as work:
        staging = Path(work) / "restore"
        expected = json.loads(z.read("manifest.json"))
        if "state/index.sqlite" not in expected:
            raise ValueError("missing SQLite snapshot")
        for area in AREAS:
            (staging / "vault" / area).mkdir(parents=True)
        for item in z.infolist():
            key = item.filename
            if key == "manifest.json":
                continue
            parts = PurePosixPath(key).parts
            if (not parts or ".." in parts or "\\" in key or ":" in key or
                (key != "state/index.sqlite" and
                 (len(parts)<2 or parts[0]!="vault" or parts[1] not in AREAS))):
                raise ValueError("invalid archive path")
            path = staging.joinpath(*parts)
            if item.is_dir():
                path.mkdir(parents=True,exist_ok=True)
                continue
            path.parent.mkdir(parents=True,exist_ok=True)
            with z.open(item) as src, path.open("xb") as dest:
                if expected.pop(key) != copy(src,dest):
                    raise ValueError("file hash mismatch")
        if expected:
            raise ValueError("incomplete backup")
        with sqlite3.connect(staging / "state/index.sqlite") as db:
            check(db)
            # Never reuse live cursors after restoring an older timeline.
            db.execute("UPDATE clock SET epoch=lower(hex(randomblob(16)))")
        staging.rename(target)


if __name__ == "__main__":
    os.umask(0o077)
    parser = argparse.ArgumentParser(description=__doc__)
    actions = parser.add_subparsers(dest="action", required=True)
    save = actions.add_parser("save")
    save.add_argument("vault", type=Path)
    save.add_argument("state", type=Path)
    save.add_argument("archive", type=Path)
    load = actions.add_parser("restore")
    load.add_argument("archive", type=Path)
    load.add_argument("new_directory", type=Path)
    args = parser.parse_args()
    if args.action == "save":
        backup(args.vault, args.state, args.archive)
    else:
        restore(args.archive, args.new_directory)
