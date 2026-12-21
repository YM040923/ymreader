import json
import os
from pathlib import Path
import socket
import subprocess
import sys
import tarfile
import tempfile
from urllib.request import build_opener, ProxyHandler


def check(package, version, arch):
    with tempfile.TemporaryDirectory(prefix="YMReader test ") as folder:
        root = Path(folder)
        with tarfile.open(package) as outer:
            outer.extractall(root, filter="data")
        app = root / "app"
        with tarfile.open(root / "app.tgz") as inner:
            inner.extractall(app, filter="data")
        with socket.socket() as sock:
            sock.bind(("127.0.0.1", 0))
            port = sock.getsockname()[1]
        data, books = root / "var", root / "书库 books"
        env = {"TRIM_APPDEST": str(app), "TRIM_PKGVAR": str(data), "TRIM_DATA_SHARE_PATHS": str(books),
               "TRIM_SERVICE_PORT": str(port), "PATH": os.defpath, "LC_ALL": "C.UTF-8"}

        def hook(name, *args, expected=0):
            result = subprocess.run([root / "cmd" / name, *args], env=env, timeout=55)
            if result.returncode != expected:
                raise RuntimeError(f"{name} {args}: {result.returncode} instead of {expected}")

        hook("install_init")
        assert not data.exists()
        data.mkdir()
        books.mkdir()
        hook("install_callback")
        for tool, flag in (("7z", "i"), ("mutool", "-v"), ("pdfinfo", "-v"),
                           ("pdftoppm", "-v"), ("cwebp", "-version"), ("ffmpeg", "-version")):
            subprocess.run([app / "bin" / tool, flag], env=env, stdout=subprocess.DEVNULL,
                           check=True, timeout=30)
        hook("main", "status", expected=3)
        opener = build_opener(ProxyHandler({}))
        for run in (1, 2):
            try:
                hook("main", "start")
                hook("main", "status")
                pid = (data / "ymreader.pid").read_text()
                hook("main", "start")
                assert (data / "ymreader.pid").read_text() == pid
                for path in ("/api/health", "/upstream/api/health"):
                    with opener.open(f"http://127.0.0.1:{port}{path}", timeout=5) as response:
                        health = json.load(response)
                    assert health["status"] == "ok" and health["version"] == version and health["runtime"]["arch"] == arch
                with opener.open(f"http://127.0.0.1:{port}/", timeout=5) as response:
                    assert b"/assets/" in response.read()
            finally:
                hook("main", "stop")
            hook("main", "status", expected=3)
            database = data / "data/ymreader.db"
            assert database.stat().st_size > 0
            assert (books / "comics").is_dir() and (books / "novels").is_dir()
            if run == 1:
                (data / "data/marker").write_bytes(b"keep")
                original = database.read_bytes()
                hook("upgrade_init")
                hook("upgrade_callback")
                assert database.read_bytes() == original
        hook("uninstall_init")
        hook("uninstall_callback")
        assert (data / "data/marker").read_bytes() == b"keep"
    print(f"Native FPK lifecycle and bundled tools passed for {arch}")


if __name__ == "__main__":
    check(*sys.argv[1:])
