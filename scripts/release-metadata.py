#!/usr/bin/env python3
"""Validate Actions inputs before passing them to build tools or registries."""
from datetime import datetime, timezone
import json
import os
from pathlib import Path
import re
import subprocess
import sys


def metadata(env, commit):
    tagged = env.get("GITHUB_REF_TYPE") == "tag"
    version = env.get("INPUT_VERSION", "").strip()
    if not version and tagged:
        version = env["GITHUB_REF_NAME"]
    version = version.removeprefix("v")
    number = r"(?:0|[1-9][0-9]*)"
    if not re.fullmatch(rf"{number}\.{number}\.{number}(?:-(?:alpha|beta|rc)\.[1-9][0-9]*)?", version):
        raise ValueError("Expected version X.Y.Z or X.Y.Z-rc.N (alpha/beta also supported)")
    tag = "v" + version
    publish = env.get("GITHUB_EVENT_NAME") == "push" or env.get("INPUT_PUBLISH") == "true"
    if publish and (not tagged or env.get("GITHUB_REF_NAME") != tag):
        raise ValueError("Publication must run against the matching existing vVERSION tag")
    raw_number = env.get("INPUT_BUILD_NUMBER", "").strip()
    if not raw_number:
        raw_number = str(int(env.get("BUILD_NUMBER_BASE") or "1000") + int(env["GITHUB_RUN_NUMBER"]))
    if not re.fullmatch(r"[1-9][0-9]*", raw_number) or int(raw_number) > 2099996000:
        raise ValueError("Android build number must be an integer from 1 to 2099996000")
    return {
        "version": version,
        "tag": tag,
        "commit": commit,
        "build_number": raw_number,
        "build_time": datetime.now(timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ"),
        "publish": str(publish).lower(),
        "prerelease": str("-" in version).lower(),
    }


def write_compose(folder, tag):
    if not re.fullmatch(r"v[0-9]+\.[0-9]+\.[0-9]+(?:-(?:local|(?:alpha|beta|rc)\.[1-9][0-9]*))?", tag):
        raise ValueError("Invalid image tag")
    template = Path(__file__).resolve().parents[1] / "docker-compose.prod.yml"
    text = template.read_text(encoding="utf-8")
    body = text[text.index("name: ymreader"):]
    image, count = re.subn(r"(?m)^    image: .+$", f"    image: ymreader:{tag}\n    pull_policy: never", body)
    if count != 1:
        raise ValueError("Expected one Compose image")
    (folder / "compose.offline.yml").write_text(image, encoding="utf-8", newline="\n")
    online = re.sub(r"(?m)^    image: .+$", f"    image: ghcr.io/ym040923/ymreader:{tag}", body)
    (folder / "compose.yml").write_text(online, encoding="utf-8", newline="\n")


def main():
    if len(sys.argv) == 4 and sys.argv[1] == "compose":
        write_compose(Path(sys.argv[2]), sys.argv[3])
        return 0
    commit = subprocess.check_output(["git", "rev-parse", "HEAD"], text=True).strip()
    try:
        values = metadata(os.environ, commit)
    except (ValueError, KeyError):
        print("Invalid release inputs: use a valid version and build number; publishing requires its matching version tag", file=sys.stderr)
        return 1
    Path("release-info.json").write_text(json.dumps(values, indent=2) + "\n")
    with open(os.environ["GITHUB_OUTPUT"], "a", encoding="utf-8") as output:
        for key, value in values.items():
            output.write(f"{key}={value}\n")
    print(f"Prepared {values['tag']} from {commit} (publish={values['publish']})")
    return 0


if __name__ == "__main__":
    sys.exit(main())
