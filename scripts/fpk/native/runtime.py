import hashlib
import io
import json
import posixpath
import re
import tarfile

ARCH = {"x86": ("x86_64", 62), "arm": ("aarch64", 183)}
TOOLS = ("7z", "mutool", "pdfinfo", "pdftoppm", "cwebp", "ffmpeg", "flock")


def check_elf(data, platform, name):
    if data[:6] != b"\x7fELF\x02\x01" or int.from_bytes(data[18:20], "little") != ARCH[platform][1]:
        raise ValueError(f"Wrong ELF architecture for {platform}: {name}")


def install_runtime(rootfs, app, platform):
    from elftools.elf.elffile import ELFFile

    binaries = app / "bin"
    runtime = app / "runtime"
    libs = runtime / "lib"
    binaries.mkdir()
    libs.mkdir(parents=True)
    loader = f"ld-musl-{ARCH[platform][0]}.so.1"
    with tarfile.open(rootfs, "r:") as archive:
        members = {m.name.removeprefix("./"): m for m in archive}

        def read(name):
            for _ in range(12):
                item = members[name]
                if item.isfile():
                    return archive.extractfile(item).read()
                if not (item.issym() or item.islnk()):
                    raise ValueError(f"Not a regular file: {name}")
                parent = posixpath.dirname(name) if item.issym() else ""
                name = posixpath.normpath(posixpath.join(parent, item.linkname)).lstrip("/")
            raise ValueError(f"Link cycle: {name}")

        server = read("app/nowen-reader")
        check_elf(server, platform, "ymreader")
        if ELFFile(io.BytesIO(server)).get_section_by_name(".dynamic") is not None:
            raise ValueError("YMReader must be statically linked")
        (binaries / "ymreader").write_bytes(server)
        (app / "packages.txt").write_bytes(read("usr/share/doc/ymreader/packages.txt"))
        pending = {name: f"usr/bin/{name}" for name in TOOLS}
        pending[loader] = f"lib/{loader}"
        while pending:
            name, path = pending.popitem()
            dest = (runtime if name in TOOLS or name == loader else libs) / name
            if dest.exists():
                continue
            data = read(path)
            check_elf(data, platform, path)
            dest.write_bytes(data)
            section = ELFFile(io.BytesIO(data)).get_section_by_name(".dynamic")
            if section is None:
                continue
            for entry in section.iter_tags("DT_NEEDED"):
                dep = entry.needed
                if not re.fullmatch(r"[A-Za-z0-9_+.-]+\.so(?:\.[A-Za-z0-9_.-]+)?", dep):
                    raise ValueError(f"Unexpected library name: {dep}")
                if not (libs / dep).exists():
                    for directory in ("usr/lib", "lib", "usr/lib/pulseaudio"):
                        if f"{directory}/{dep}" in members:
                            pending[dep] = f"{directory}/{dep}"
                            break
                    else:
                        raise ValueError(f"Missing {dep} required by {path}")
    for tool in TOOLS:
        wrapper = f'''#!/bin/sh
set -eu
base=$(CDPATH= cd -P -- "$(dirname -- "$0")/../runtime" && pwd)
exec "$base/{loader}" --library-path "$base/lib" "$base/{tool}" "$@"
'''
        (binaries / tool).write_text(wrapper, encoding="utf-8", newline="\n")


def executable(path):
    return path.startswith(("cmd/", "app/bin/")) or (path.startswith("app/runtime/") and not path.startswith("app/runtime/lib/"))


def windows_debug_modes(package):
    # Windows fnpack cannot encode Unix executable bits. Only normalize unsigned debug archives.
    def rewrite(data, prefix):
        output = io.BytesIO()
        with tarfile.open(fileobj=io.BytesIO(data), mode="r:gz") as archive, tarfile.open(fileobj=output, mode="w:gz", compresslevel=2) as result:
            replacements = {}
            if not prefix:
                payload = rewrite(archive.extractfile("app.tgz").read(), "app/")
                digest = hashlib.md5(payload, usedforsecurity=False).hexdigest()
                manifest = archive.extractfile("manifest").read().decode("utf-8")
                lines = [line for line in manifest.splitlines() if line.partition("=")[0].strip() != "checksum"]
                replacements = {"app.tgz": payload, "manifest": ("\n".join(lines) + f"\nchecksum              = {digest}\n").encode()}
            for member in archive:
                if not (member.isfile() or member.isdir()):
                    raise ValueError(member.name)
                member.mode = 0o755 if member.isdir() or executable(prefix + member.name) else 0o644
                if member.name in replacements:
                    value = replacements[member.name]
                    member.size = len(value)
                    result.addfile(member, io.BytesIO(value))
                else:
                    result.addfile(member, archive.extractfile(member) if member.isfile() else None)
        return output.getvalue()
    package.write_bytes(rewrite(package.read_bytes(), ""))


def verify_native(package, source, platform, branding):
    expected = {p.relative_to(source).as_posix(): p for p in source.rglob("*") if p.is_file()}
    expected.pop("manifest")
    # fnpack 1.3.4 also puts both resource declarations in app.tgz.
    for name in ("config/privilege", "config/resource"):
        expected["app/" + name] = expected[name]
    with tarfile.open(package) as outer:
        if not outer.getmember("wizard").isdir():
            raise ValueError("Missing wizard directory")
        manifest = outer.extractfile("manifest").read().decode("utf-8")
        fields = dict((k.strip(), v.strip()) for k, _, v in (line.partition("=") for line in manifest.splitlines()) if k.strip())
        for line in (source / "manifest").read_text(encoding="utf-8").splitlines():
            key, _, value = line.partition("=")
            if fields.get(key.strip(), "").strip("`") != value.strip().strip("`"):
                raise ValueError(f"Manifest mismatch: {key}")
        if fields["platform"] != platform or fields["appname"] != branding["appname"] or fields.get("install_dep_apps"):
            raise ValueError("Invalid native identity or dependencies")
        resource = json.load(outer.extractfile("config/resource"))
        privilege = json.load(outer.extractfile("config/privilege"))
        if resource != {"data-share": {"shares": [{"name": branding["appname"]}]}} or privilege["defaults"]["run-as"] != "package":
            raise ValueError("Invalid native resources or user")
        entry = json.loads((source / "app/ui/config").read_bytes())[".url"][fields["desktop_applaunchname"]]
        if entry["port"] != fields["service_port"] or entry["protocol"] != "http" or entry["url"] != "/":
            raise ValueError("Native desktop entry and service port disagree")
        payload = outer.extractfile("app.tgz").read()
        if fields.get('checksum') != hashlib.md5(payload, usedforsecurity=False).hexdigest():
            raise ValueError("fnpack checksum mismatch")
        with tarfile.open(fileobj=io.BytesIO(payload)) as app:
            for archive, prefix in ((outer, ""), (app, "app/")):
                for m in archive:
                    if m.isdir() or (not prefix and m.name in ("manifest", "app.tgz")):
                        continue
                    name = prefix + m.name.removeprefix("./")
                    if not m.isfile() or name.startswith("app/docker/"):
                        raise ValueError(f"Unexpected entry: {name}")
                    if name not in expected and not prefix and name.startswith("signature"):
                        continue
                    if name not in expected or archive.extractfile(m).read() != expected.pop(name).read_bytes():
                        raise ValueError(f"Unexpected or changed file: {name}")
                    if executable(name) and (not m.mode & 0o111 or m.mode & 0o022):
                        raise ValueError(f"Incorrect executable permissions: {name}")
    if expected:
        raise ValueError(f"Missing packaged files: {list(expected)}")
