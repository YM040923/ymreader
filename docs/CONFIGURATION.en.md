# YMReader configuration

[简体中文](CONFIGURATION.md) · [Project overview](../README.md) · [Installation](INSTALL.en.md) · [FAQ (Chinese)](FAQ.md)

## New and existing installations

For a new installation, use the complete `main` source tree and run `docker compose up -d --build` from the project root. The default Compose file builds locally and maps `6682:3000`. Open `http://localhost:6682` on the host. **Keep the ports, mounts, database filename and settings of an existing instance.** Do not overwrite them with the new installation template.

The Go defaults below apply when no override is set. Relative paths start at the service working directory.

| Variable | Go fallback | Compose container path | Host directory |
| --- | --- | --- | --- |
| `DATABASE_URL` | `./data/nowen-reader.db` | `/data/nowen-reader.db` | `./ymreader-storage/data` |
| `DATA_DIR` | `./.cache` | `/app/.cache` | `./ymreader-storage/cache` |
| `COMICS_DIR` | `./comics` | `/app/comics` | `./ymreader-storage/comics` |
| `NOVELS_DIR` | `./novels` | `/app/novels` | `./ymreader-storage/novels` |

Reserve all four mounts for YMReader. Changing `DATA_DIR` does not change `DATABASE_URL`. **Never delete the entire `DATA_DIR` to clear the cache.** It holds `thumbnails/` and `pages/` alongside site settings (`site-config.json`), AI settings (`ai-config.json`) and 115 authorization (`private/drive115.json`). Restrict access to this directory and its backups.

- `PORT` defaults to `3000`. To change only the public port, edit the left side of the mapping. Compose sets `GIN_MODE=release` and `TZ=Asia/Shanghai`. Set `FRONTEND_DIR` for a separate frontend build or leave it unset for the embedded UI.
- Match Docker `PUID` and `PGID` to host permissions. `UMASK` controls new file permissions. `PERMISSION_FIX_MODE` accepts `auto`, `off` or `relaxed`. Check share permissions before using `relaxed`, which can broaden access.
- An empty `BASE_PATH` or `/` serves the site at the root. For `/reader`, set `BASE_PATH=/reader` and preserve the prefix at the proxy. Enable `TRUST_PROXY_HEADERS=true` only if a trusted proxy overwrites forwarded headers and clients cannot bypass it.

Example for Nginx on the same host using the new installation port. Check `/reader/api/health` after deployment.

```nginx
location /reader/ {
    proxy_pass http://127.0.0.1:6682;
    proxy_set_header Host $http_host;
    proxy_set_header X-Forwarded-Host $http_host;
    proxy_set_header X-Forwarded-Proto $scheme;
    proxy_set_header X-Forwarded-Prefix /reader;
}
```

## Local libraries and scanning

In **Settings → Libraries**, create a comic, novel or mixed library. Add one or more roots and check access and automatic scanning. In Docker, mount the folder first, then enter the **container path**. For example, `./ymreader-storage/extra:/mnt/extra:ro` maps to `/mnt/extra`. Read-only mounts cannot accept uploads or moves. Do not assign the same root to multiple libraries.

Default comic and novel directories resolve in this order: environment variables, `comicsDir` / `novelsDir` in `site-config.json`, then the table above. `extraComicsDirs` and `extraNovelsDirs` are legacy JSON fields, not environment variables. Prefer the settings UI. Before editing JSON manually, stop the service, back up the file and change only the fields you need.

`registrationMode` defaults to `open` (self-registration). Alternatives are `invite` (invitation required) and `closed` (no self-registration). Review this before exposing the site. Thumbnails default to 400 × 560 and `pageSize` to 24.

| `scannerConfig` field in `site-config.json` | Default | Purpose |
| --- | --- | --- |
| `syncCooldownSec` | 30 | Sync cooldown in seconds |
| `fsDebounceMs` | 2000 | Delay after file changes in milliseconds |
| `fullSyncBatchSize` | 50 | Items per full sync batch |
| `quickSyncIntervalSec` | 60 | Quick poll interval in seconds |
| `fullSyncIntervalSec` | 120 | Full sync interval in seconds |
| `md5Workers` | 2 | Checksum workers; try 1 on network mounts |

In **Settings → Scan & organize**, exclusions match paths relative to the library root. `ebookTypeAutoDetect` defaults to `comics`: only comic directories use image density to classify EPUB, MOBI and AZW3. `off` uses the directory alone; `all` also checks novel directories. Saving the policy does not start a scan. Configure post-import actions separately. Back up and preview before moving originals. Hard links require the same filesystem on both sides.

### Supported file formats

| Type | Extensions |
| --- | --- |
| Comics and archives | `.zip` `.cbz` `.cbr` `.rar` `.7z` `.cb7` `.pdf` `.azw3` |
| Novels and ebooks | `.txt` `.epub` `.mobi` `.azw3` `.html` `.htm` `.pdf` |
| Images in archives | `.jpg` `.jpeg` `.png` `.gif` `.webp` `.bmp` `.avif` |

For manual installs, check 7-Zip, PDF renderers (`pdftoppm`, `mutool`) and the WebP encoder `cwebp` as needed. PDF tools use `PDF_RENDERER` or, when unset, `pdfRendererPath`, then fall back to the system `PATH`.

## 115 Drive

As an administrator, open **Settings → Libraries → 115 Drive**, authorize by QR code, choose an existing folder and create a private, read-only comic library. Start a manual sync. The remote folder is fixed and excluded from local automatic scans. Sync again after remote changes. Use the cover and chapter index preparation action for missing items.

Syncing, preparing and reading contact 115. Files are read on demand and cached locally. Some formats or server responses require downloading the entire archive. Disconnecting retains libraries and local caches and does not delete remote originals.

## Comic metadata and optional AI

Check the site-wide switch in **Settings → Metadata** (on by default). Turning it off preserves source preferences. Turn it back on and save before editing sources. The seven online sources are Bilibili Comics, Tencent Comics, AniList, Bangumi, MangaDex, MangaUpdates and Kitsu.

- **Global:** Enable, disable and reorder sources, then save source preferences separately. Saving does not start a job. Metadata language applies to batch lookups and library translation, not the UI.
- **Per library:** Open the library's source settings in Libraries. Customize that library or switch back to global inheritance. Review candidates and fields before filling gaps in bulk. Batch searches for 115 libraries use titles without reading remote originals.

AI is not required to create libraries or read books. In **Settings → AI services**, configure the cloud endpoint, model and key. Choose a default service or assign services by feature. Testing uses the current form without saving it. Even with a local model, check whether cloud services and fallbacks are enabled. If content must remain local, do not enable or test external services.

Depending on the feature, providers may receive filenames, titles, descriptions, covers or page images, text for translation and questions. Tests, retries and batch jobs may incur charges. Review data policies, user access and budgets before trying a small batch.

## Readers, bookmarks and recovery

Copy addresses from **Settings → About → Connect a reader**. `site` includes the deployment prefix without a trailing slash.

| Client | Address | Progress |
| --- | --- | --- |
| YMReader web or native | `site` | Read and write |
| Original Nowen Reader app | `site/upstream` | Chapter-relative positions; no legacy collection management |
| Komga-compatible reader | `site`; append `/api/v1` only for an explicit API URL | Writes back if the client submits progress |
| OPDS | `site/api/opds` | Can read existing progress; never writes it back, even in page streaming mode |

Create a dedicated key in **Settings → Account → API keys**. For OPDS, enter the account username and its full API key as the password, not the login password. Library download permission is required. Use HTTPS and keep keys out of URLs. Web comic bookmarks are stored on the server per account. Confirm sync succeeded and use the same account on other devices.

**Client compatibility does not imply database compatibility.** Never share or swap databases, caches or libraries between the two projects. Before upgrading, stop the service and back up the database directory, `DATA_DIR` and deployment files. Keep separate copies of originals. On migration conflicts, stop and preserve the failed state. Do not edit migration numbers. Restore the previous version with its matching backup. See the [FAQ (Chinese)](FAQ.md).

[Report an issue](https://github.com/YM040923/ymreader/issues) · [Security](../SECURITY.md)
