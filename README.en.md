# YMReader

**Organize local and 115 cloud comics by series and pick up where you left off in the reader you prefer.**

[简体中文](./README.md) · English · [Project history](https://github.com/YM040923/ymreader/blob/main/docs/PROJECT_HISTORY.md) · [Upstream](https://github.com/cropflre/nowen-reader) · [GPL v3](./LICENSE)

YMReader is an unofficial fork of [Nowen Reader (弄文阅读)](https://github.com/cropflre/nowen-reader), maintained independently by [YM040923](https://github.com/YM040923/ymreader). Thank you to **cropflre** and everyone who contributed to Nowen Reader. Its library manager, comic and novel readers, reading history and OPDS catalog made this project possible.

## Why a fork?

Nowen Reader serves people who read both comics and novels. I mostly read comics. My collection mixes manga volumes, individual chapters and archives containing dozens of chapters. I wanted one entry per series, with the volumes and chapters in reading order, so I could spend less time looking through folders. I also wanted to switch from the web reader to a tablet or a third-party app without losing my place.

That is why development here focuses on comics, from finding the right cover to turning the page and resuming on another device. **Novel reading is still supported.**

## What changes for comic readers?

- **Metadata and covers.** Bilibili Manga and Tencent Comic join AniList, Bangumi, MangaDex, MangaUpdates and Kitsu for a total of seven online comic metadata sources. Choose sources and their priority per library, compare covers, authors and translated titles, and select which fields to replace. You can also fetch just a missing cover.
- **115 cloud libraries.** Connect your 115 account and choose an existing folder. Browse local and cloud comics in the same interface, with on-demand access and caching. Depending on the format and the provider’s response, some archives still need to be read in full.
- **Shelf and motion.** Switch between a dimensional shelf, a flat cover grid and a list. The flat grid keeps covers and titles aligned. Series pages organize volumes and chapters, and the reader offers page transitions and an experimental realistic page turn for image comics on larger screens.
- **Reading modes.** The web reader supports single pages, double-page spreads, vertical scrolling and horizontal strips. Choose a reading direction and continue across chapters. This fork pays particular attention to chapter boundaries, page transitions and resuming inside a collected volume.
- **Reader compatibility.** Series browsing and continuous reading extend the original OPDS catalog. A Komga-compatible interface lets more third-party apps use the library, alongside a compatibility endpoint for the original Nowen Reader client.

> **Versions:** This overview describes the development version of YMReader. The public `main` branch may not contain every feature listed here. See [sync/upstream-deploy](https://github.com/YM040923/ymreader/tree/sync/upstream-deploy) for public development on series, continuous OPDS reading and Komga support. Check the branch or build you plan to install.

## Connecting a reader

All four interfaces use the same library and account permissions. `SITE` is your YMReader home address, including any reverse-proxy subpath and excluding the trailing slash. On builds with the new settings page, copy the addresses from **Settings → About → Connect a reader**.

| Client | Address to enter | Server API prefix | Reading progress |
| --- | --- | --- | --- |
| YMReader web or native client | `SITE` | `/api` | Read and write, including series resume |
| Original Nowen Reader client | `SITE/upstream` | `/upstream/api` | Read and write with chapter offsets |
| Komga-compatible comic reader | Usually `SITE` | `/api/v1` | Read and write if the client supports it |
| OPDS reader | `SITE/api/opds` | `/api/opds` | Existing progress may be exposed; no write-back |

Do not add `/api/v1` twice if your Komga client appends it automatically. If your client needs a separate key, manage it under **Settings → Account → API keys**. Do not share addresses containing credentials.

For example, if the first chapter has two pages, page 2 of chapter 2 in a Komga client is page 4 of the archive. The server tracks both positions so you can resume on the same page in the web reader. Cross-device resume requires the same account and a client that actually submits progress. Compatibility does not imply complete feature parity with any other server.

## Building and using YMReader

Choose a branch in the [YMReader repository](https://github.com/YM040923/ymreader). Some inherited guides and Compose examples still point to `cropflre/nowen-reader`. Pulling that image installs **upstream Nowen Reader**, not YMReader.

With Go, Node.js, npm and Make installed, run this from the root of your chosen branch:

```sh
make build-full
```

This builds the web client and embeds it in the server. Before upgrading, back up the database, configuration and deployment files, and keep a separate copy of your books. Reading exports provide a copy of your personal records. Library snapshots restore grouping rules, series assignments and related metadata. Neither replaces a full site backup.

- [Configuration and file formats](./docs/CONFIGURATION.en.md) · [FAQ](./docs/FAQ.md)
- [Development](./docs/DEVELOPMENT.md) · [Build targets](./Makefile) · [API reference](./docs/API.md) · [Mobile builds](./flutter_app/README.md)

Some documentation retains upstream names and examples. Check the code on your selected branch for differences.

## Feedback and license

YMReader is not an official Nowen Reader release. Please direct fork-specific feedback to the [YMReader project](https://github.com/YM040923/ymreader) maintainer, not to upstream. Include your build, reader and connection method. Remove server addresses, account information, keys and private library details before sharing.

Copyright remains with the respective rights holders. Modified by YM040923 on 2026-12-18, with changes to comic libraries, metadata, cloud storage, reading and protocol compatibility.

This project continues under the [GNU General Public License v3.0](./LICENSE) (GPL-3.0), without warranty. When redistributing, preserve copyright and license notices and the full license text, identify changes and their dates, and license derivative works under GPL v3. For binaries, container images and other non-source distributions, provide the complete corresponding source for that version as required by the license.
