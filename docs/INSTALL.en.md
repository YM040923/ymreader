# YMReader Installation Guide

English · [简体中文](./INSTALL.md)

These commands are for **new installations**. Start in the complete [YMReader source tree](https://github.com/YM040923/ymreader) and choose one method. The Compose project and container are named `ymreader`. Host port `6682` maps to container port `3000`.

**Existing users:** keep your current configuration, port, database filename and mounts. Do not replace a working configuration with a new template. Never migrate, merge or share the original NowenReader database, cache or library. Back up your application data and books and verify actual mounts before updating. `/data/nowen-reader.db` inside the container is a compatibility path, not a connection to another instance.

Before changing an existing installation, read [upgrade, backup and rollback](./UPGRADING.md). **Do not wipe `cache`: it can contain settings and authorization data.**

## Build Docker locally without a published image

If no stable image is confirmed or you want to use local changes, use Docker Compose V2 with the repository's `docker-compose.yml`:

```bash
docker compose up -d --build
```

This builds directly from source for the host architecture. It still requires base images and dependencies. Repeat after updating the source. If dependency downloads fail, configure the `NPM_REGISTRY`, `GOPROXY` or `APK_FALLBACK` build arguments as needed without disabling verification.

## Published stable image

Use this method only after confirming the image and target architecture in [YMReader releases](https://github.com/YM040923/ymreader/releases). The repository is `ghcr.io/ym040923/ymreader`; `vX.Y.Z` describes the tag format, not an available release. Set the Compose project variable `YMREADER_VERSION` to the actual published number without `v`. In Bash:

```bash
read -r -p 'Published version X.Y.Z: ' YMREADER_VERSION
export YMREADER_VERSION
docker compose -f docker-compose.prod.yml pull && docker compose -f docker-compose.prod.yml up -d
```

Production, NAS and fnOS templates stop if the version is missing. To update, verify the new release and your backups, change the variable and repeat `pull` and `up -d` with the same file.

## NAS and fnOS

For a confirmed stable image, choose one of these files instead of the production template. Check the volume, user paths and access grants, adjust all host paths and set the version as above. Before a release is available, use the same isolated mounts in the local build template and follow the first section.

| Template | Example host root | Start command |
|---|---|---|
| `docker-compose.nas.yml` | `/volume1/docker/ymreader` | `docker compose -f docker-compose.nas.yml up -d` |
| `docker-compose.fnos.yml` | `/vol1/1000/docker/ymreader` | `docker compose -f docker-compose.fnos.yml up -d` |

Docker selects the architecture. The fnOS Compose file and [App Center FPK](./FNOS-APP.md) use the same container name and port; do not deploy both. Adjust the NAS templates' 512 MB memory limit to suit your device.

### Storage and permissions

Local and production templates use `./ymreader-storage` as their host root. On NAS, use the verified root above.

| Subdirectory | Container path | Contents |
|---|---|---|
| `data` | `/data` | Database; do not delete |
| `cache` | `/app/.cache` | Application data, thumbnails and page cache |
| `comics` | `/app/comics` | Manga |
| `novels` | `/app/novels` | Novels |

Mount additional authorized folders separately and add their container paths in web settings. For `permission denied`, check directory permissions and `ls -ln`, then set `PUID` and `PGID` to match actual ownership. If SMB/NFS does not support `chown`, consider `PERMISSION_FIX_MODE=relaxed` only for trusted directories after reviewing the permissions.

## Compile a standalone binary

Use Go 1.23+, Node.js 22.13+, npm, Make and a POSIX-compatible shell. `make build-full` installs locked frontend dependencies and copies the built SPA into `web/dist` before compiling Go. Linux/macOS example:

```bash
make build-full
mkdir -p ymreader-storage/data ymreader-storage/cache ymreader-storage/comics ymreader-storage/novels
PORT=6682 DATABASE_URL=./ymreader-storage/data/nowen-reader.db DATA_DIR=./ymreader-storage/cache COMICS_DIR=./ymreader-storage/comics NOVELS_DIR=./ymreader-storage/novels ./ymreader
```

The Windows executable is `ymreader.exe`. Do not share these runtime directories with a Docker instance. Only use prebuilt binaries if the project release actually lists one for your platform.

## Deploy under a subpath

For `https://example.com/reader/`, set these environment variables. Only trust proxy headers behind a trusted reverse proxy:

```yaml
environment:
  - BASE_PATH=/reader
  - TRUST_PROXY_HEADERS=true
```

Preserve the `/reader` prefix in Nginx:

```nginx
location /reader/ {
    proxy_pass http://127.0.0.1:6682;
    proxy_set_header Host $host;
    proxy_set_header X-Forwarded-Host $host;
    proxy_set_header X-Forwarded-Proto $scheme;
}
```

The health endpoint is `/reader/api/health`. Do not also expose root `/api`, `/assets` or `/sw.js` paths.

## First use

Visit `http://localhost:6682` (replace `localhost` with the host IP for remote access) and register an administrator. Place manga and novels in the isolated `comics` and `novels` folders for scanning, or upload through the web UI.

See [Configuration](./CONFIGURATION.en.md), [FAQ](./FAQ.md) and [Development](./DEVELOPMENT.md). YM040923 independently maintains this fork. [Report YMReader issues here](https://github.com/YM040923/ymreader/issues). Thanks to cropflre and the [Nowen Reader](https://github.com/cropflre/nowen-reader) contributors. Licensed under [GPL-3.0](../LICENSE).
