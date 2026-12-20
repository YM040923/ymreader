# YMReader

**One shelf entry per series, whether you collect chapters, volumes or multi-chapter archives.** YMReader is a self-hosted comic library and reader for local folders and 115 cloud storage. You can still read novels, too.

[简体中文](./README.md) · [Installation](./docs/INSTALL.en.md) · [Configuration](./docs/CONFIGURATION.en.md) · [Upgrade and rollback](./docs/UPGRADING.md) · [Changelog](./CHANGELOG.md) · [Issues](https://github.com/YM040923/ymreader/issues)

## Why a fork?

I mostly read comics. Some of my books come as one file per volume, others as one file per chapter, and sometimes a single archive contains dozens of chapters. I want to find a series on the shelf, pick a chapter, then switch to a tablet or a different reader without having to find my place again.

[Nowen Reader (弄文阅读)](https://github.com/cropflre/nowen-reader) already had library management, comic and novel readers, reading history and an OPDS catalog. Thanks to **cropflre** and all the upstream contributors for making their work available and giving me a place to start.

[YMReader](https://github.com/YM040923/ymreader) is an **unofficial fork maintained independently by YM040923**. Development and support are separate from upstream. See [project history](./docs/PROJECT_HISTORY.md) for the decisions and commits behind this fork.

## What changes for comic readers?

| Task | How YMReader handles it |
| --- | --- |
| Find the right cover and metadata | Bilibili Manga and Tencent Comic join AniList, Bangumi, MangaDex, MangaUpdates and Kitsu. Choose sources and priority per library, compare translated titles and covers, and decide which fields to replace. |
| Read local and cloud collections | Mount local folders or authorize a 115 account and select an existing subfolder. The cloud library is read-only. Syncing the directory and filling missing covers are separate actions. Some archives require a full read, depending on the format and provider response. |
| Organize a series | Switch between a dimensional shelf, flat cover grid and list. Browse volumes, chapters and extras. If the automatic grouping is wrong, preview a different rule for that folder before applying it. |
| Switch screens | The web reader supports single pages, spreads, vertical scrolling and horizontal strips. Choose a reading direction, continue across chapters and use page transitions. Realistic page turns are experimental and limited to larger screens with image comics. |
| Connect another app | Series browsing and continuous reading extend the upstream OPDS catalog. Komga and original-client compatibility let more readers use the same library. |

## First installation

**Start with the source on `main`.** You need Git, Docker and Compose V2. The initial build downloads base images and dependencies, not a prebuilt YMReader image.

```sh
git clone --branch main https://github.com/YM040923/ymreader.git
cd ymreader
docker compose up -d --build
```

1. Open `http://localhost:6682` on the host, or replace `localhost` with its address. Create the administrator account on a trusted network before deciding whether to allow registration.
2. Put comics you are entitled to use in `ymreader-storage/comics` and novels in `ymreader-storage/novels`. For an existing collection, mount a folder and select its **container path** in library management.
3. Choose metadata sources in settings. Neither a 115 account nor an AI service is required for local reading.

See [installation](./docs/INSTALL.en.md) for NAS, reverse-proxy subpaths and building a binary. [Container notes](./DOCKERHUB.md) and [fnOS packaging](./docs/FNOS-APP.md) are in Chinese. Templates, tags and client sources do not imply that binaries are available. Check [YMReader Releases](https://github.com/YM040923/ymreader/releases) for actual published artifacts.

> **Already running Nowen Reader? Use a separate instance.** Client compatibility does not imply database compatibility. Some migration numbers mean different things in the two projects. Never swap server images over a shared database or cache, or edit migration numbers. For an existing YMReader instance, keep its port, mounts, configuration and database filename. Read [upgrade and rollback](./docs/UPGRADING.md) first.

## Connect a reader

Copy the address in **Settings → About → Connect a reader**. `SITE` is your home address, including any proxy subpath, without the final slash.

| Reader | Enter | API prefix | Progress and limits |
| --- | --- | --- | --- |
| YMReader web, Zhejiao or Zhejiao Next | `SITE` | `/api` | Series resume. Features vary by client version. |
| Original Nowen Reader app | `SITE/upstream` | `/upstream/api` | Chapter progress and bookmarks, compatible novel highlights and settings. No legacy collection management. |
| Komga-compatible app | Usually `SITE` | `/api/v1` | Per-chapter progress, completion and reset. Do not append `/api/v1` twice. |
| OPDS reader | `SITE/api/opds` | `/api/opds` | Can expose existing progress but cannot write it back. Prefetching images does not mark them read. |

If chapter 1 has two pages, page 2 of chapter 2 in a Komga reader corresponds to page 4 of the archive. Use the same account on both devices and a reader that sends progress. Manage API keys under **Settings → Account**. Never embed a key in a shared URL. Compatibility covers selected operations, not entire third-party products.

## Data, privacy and backups

- The database, history and configuration live on your server. `ymreader-storage/cache` also contains settings and authorization data. **Do not delete the whole directory to clear thumbnails.**
- Connecting 115, searching metadata, loading covers and invoking AI contact the relevant services. Depending on the operation, filenames, titles, images or text may leave your server. Check each provider’s policies, permissions and fees. This project does not supply books or grant rights to third-party services.
- JSON and CSV exports contain personal reading data. A library snapshot can restore grouping and metadata, including edited fields even when no files change series. Review the affected fields first. Neither export nor snapshot replaces a full backup.

## Documentation and participation

Most detailed guides below are in Chinese. English reports and contributions are welcome.

- [FAQ](./docs/FAQ.md) · [Report a bug or request a feature](https://github.com/YM040923/ymreader/issues/new/choose) · [Security reporting](./SECURITY.md)
- [Contributing](./CONTRIBUTING.md) · [Community guidelines](./CODE_OF_CONDUCT.md) · [Development](./docs/DEVELOPMENT.md) · [API reference](./docs/API.md)
- [Zhejiao](./flutter_app/README.md) · [Zhejiao Next](./zhejiao_app/README.md) · [Fushi / Mihon extension](./fushi-source/README.md)
- [Release guide](./docs/RELEASING.md) · [Third-party notices](./THIRD_PARTY_NOTICES.md) · [Project history](./docs/PROJECT_HISTORY.md)

Send pull requests to `main` in **YMReader**. Please do not send fork-specific reports upstream. Keep account details, credentials, databases and private library screenshots out of public reports.

## License and attribution

Copyright remains with the respective rights holders. YM040923 modified the library, metadata, cloud access, reader and protocol implementations on 2026-12-18 and updated independent packaging and project documentation on 2026-12-20. See the [changelog](./CHANGELOG.md).

YMReader continues under the [GNU General Public License v3.0](./LICENSE), without warranty. When distributing modified versions, preserve copyright, license and warranty notices, identify changes and their dates, and license covered derivative works under GPL v3. For binaries, images or APKs, provide complete corresponding source and the required build scripts for that exact version under GPL v3 section 6. Third-party components retain their [own notices and licenses](./THIRD_PARTY_NOTICES.md).
