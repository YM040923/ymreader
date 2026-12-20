# YMReader 配置说明

[English](CONFIGURATION.en.md) · [项目首页](../README.md) · [安装指南](INSTALL.md) · [常见问题](FAQ.md)

## 新安装与已有实例

新安装默认使用 `main` 完整源码，在项目根目录运行 `docker compose up -d --build`。默认 Compose 在本机构建，映射 `6682:3000`，本机访问 `http://localhost:6682`。**已有实例保留原端口、挂载、数据库文件名和配置**，不要用新模板覆盖。

下表区分 Go 服务未配置时的回退值和默认 Compose 的容器路径。相对路径以服务工作目录为准。

| 环境变量 | Go 回退值 | Compose 容器路径 | 宿主机目录 |
| --- | --- | --- | --- |
| `DATABASE_URL` | `./data/nowen-reader.db` | `/data/nowen-reader.db` | `./ymreader-storage/data` |
| `DATA_DIR` | `./.cache` | `/app/.cache` | `./ymreader-storage/cache` |
| `COMICS_DIR` | `./comics` | `/app/comics` | `./ymreader-storage/comics` |
| `NOVELS_DIR` | `./novels` | `/app/novels` | `./ymreader-storage/novels` |

这四处挂载都应由 YMReader 独立使用。`DATABASE_URL` 不随 `DATA_DIR` 变化。**不要整删 `DATA_DIR`**：`thumbnails/`、`pages/` 与站点配置 `site-config.json`、AI 配置 `ai-config.json`、115 授权 `private/drive115.json` 共用这个目录。限制目录及备份的访问权限。

- `PORT` 默认 `3000`。只改访问端口时，改映射左侧即可。默认 Compose 设置 `GIN_MODE=release`、`TZ=Asia/Shanghai`。`FRONTEND_DIR` 可指定前端构建目录；使用内嵌前端时留空。
- Docker 的 `PUID`、`PGID` 按宿主机实际权限设置。`UMASK` 控制新文件权限。`PERMISSION_FIX_MODE` 可选 `auto`、`off` 或 `relaxed`；宽松模式可能扩大权限，先核对共享目录的访问控制。
- `BASE_PATH` 留空或填 `/` 表示根路径。部署到 `/reader` 时设置 `BASE_PATH=/reader`，代理须保留前缀。仅当可信代理会重写转发头且客户端不能绕过它时，才启用 `TRUST_PROXY_HEADERS=true`。

同机 Nginx 示例（使用新安装的宿主机端口），可通过 `/reader/api/health` 验证：

```nginx
location /reader/ {
    proxy_pass http://127.0.0.1:6682;
    proxy_set_header Host $http_host;
    proxy_set_header X-Forwarded-Host $http_host;
    proxy_set_header X-Forwarded-Proto $scheme;
    proxy_set_header X-Forwarded-Prefix /reader;
}
```

## 本地书库与扫描

在 **设置 → 书库管理** 创建漫画、小说或混合库，填写一个或多个根目录，检查访问权限和自动扫描。Docker 先挂载再填**容器内路径**，例如挂载 `./ymreader-storage/extra:/mnt/extra:ro` 后填 `/mnt/extra`。只读目录不能上传或移动原件。不要把同一根目录分给多个库。

默认漫画、小说目录依次取环境变量、`site-config.json` 的 `comicsDir` / `novelsDir`、上表回退值。`extraComicsDirs`、`extraNovelsDirs` 是兼容旧配置的 JSON 字段，不是环境变量。优先使用设置页；手改 JSON 前停服备份，只改所需字段。

`registrationMode` 缺省为 `open`（开放注册），另有 `invite`（邀请）和 `closed`（关闭自行注册）。对外开放前确认注册策略。缩略图默认 400 × 560，`pageSize` 默认 24。

| `site-config.json` 中的 `scannerConfig` 字段 | 缺省值 | 用途 |
| --- | --- | --- |
| `syncCooldownSec` | 30 | 同步冷却时间（秒） |
| `fsDebounceMs` | 2000 | 文件变化后等待时间（毫秒） |
| `fullSyncBatchSize` | 50 | 完整同步每批条数 |
| `quickSyncIntervalSec` | 60 | 快速轮询间隔（秒） |
| `fullSyncIntervalSec` | 120 | 完整同步间隔（秒） |
| `md5Workers` | 2 | 校验并发数，网络挂载可降至 1 |

**设置 → 扫描与整理** 中，路径排除针对书库内的相对路径。`ebookTypeAutoDetect` 默认 `comics`，只在漫画目录按图片占比识别 EPUB、MOBI、AZW3；`off` 只看目录，`all` 也检测小说目录。保存识别策略不会启动扫描。入库后整理另行配置，移动原件前先备份并预览；硬链接要求源和目标在同一文件系统。

### 支持的文件格式

| 类型 | 扩展名 |
| --- | --- |
| 漫画与压缩包 | `.zip` `.cbz` `.cbr` `.rar` `.7z` `.cb7` `.pdf` `.azw3` |
| 小说与电子书 | `.txt` `.epub` `.mobi` `.azw3` `.html` `.htm` `.pdf` |
| 包内图片 | `.jpg` `.jpeg` `.png` `.gif` `.webp` `.bmp` `.avif` |

手动部署时按需检查 7-Zip、PDF 渲染工具（`pdftoppm`、`mutool`）和 WebP 编码器 `cwebp`。PDF 工具依次查找 `PDF_RENDERER` 指定的位置、未设置该变量时的 `pdfRendererPath`，再尝试系统 `PATH`。

## 115 网盘

管理员在 **设置 → 书库管理 → 115 网盘** 扫码授权，选择已有文件夹创建私密、只读的漫画库，然后点 **手动同步**。远端目录固定，不参与本地自动扫描。文件变化后再次同步；缺封面或章节目录时可选 **补齐封面和目录**。

同步、补齐和阅读会访问网盘。文件按需读取并在本机缓存，部分格式或网盘响应需要下载整包。解绑会保留已建书库和本机缓存，不会删除网盘原件。

## 漫画资料源与可选 AI

在 **设置 → 元数据刮削** 确认全站开关（默认开启）。关闭时保留来源设置；重新开启并保存后才能编辑来源。七个在线源为哔哩哔哩漫画、腾讯动漫、AniList、Bangumi、MangaDex、MangaUpdates 和 Kitsu。

- **全局**：在「刮削源与优先级」启停、排序并单独保存。保存不会启动任务。资料语言用于批量刮削和全库翻译，不改变界面语言。
- **单库**：在书库管理选「本库刮削源」，选择「自定义本库」可独立设置；选「跟随全局设置」恢复继承。先核对候选和字段，再批量补缺。115 批量检索使用书名，不读取网盘原件。

不配置 AI 也能建库和阅读。需要时在 **设置 → AI 服务** 配置云端地址、模型和密钥，选择默认服务或按功能分配。测试使用当前表单，不会自动保存。使用本地模型时也请检查是否启用了云端服务和回退选项。不能接受数据外发时，不要启用外部服务或向其发起测试。

按所用功能，服务商可能收到文件名、书名、简介、封面或页面图片、待译文字和提问。测试、重试、批量任务都可能计费。先确认数据政策、调用权限和预算，再小批量试用。

## 阅读器、书签与恢复

在 **设置 → 关于 → 接入阅读器** 复制地址。以下「站点」包含子路径，不带末尾斜杠。

| 客户端 | 填写地址 | 进度 |
| --- | --- | --- |
| YMReader 网页或原生客户端 | `站点` | 可读写 |
| Nowen Reader 原版客户端 | `站点/upstream` | 按章节换算，不能管理旧版合集 |
| Komga 兼容阅读器 | `站点`，仅要求 API 地址时加 `/api/v1` | 客户端提交时可回写 |
| OPDS | `站点/api/opds` | 可读取已有进度，不回写，逐页阅读也不例外 |

在 **设置 → 我的账户 → API 密钥** 创建独立密钥。OPDS 的用户名填账号名，密码填该账号的完整 API 密钥，不填登录密码；还需书库下载权限。使用 HTTPS，不要把密钥拼进地址。网页漫画书签按账号保存到服务端；跨设备查看须使用同一账号并确认同步成功。

**原版客户端兼容不等于数据库兼容。** 不要共用或互换两边的数据库、缓存和书库。升级前停服备份数据库目录、`DATA_DIR` 和部署文件，另存书籍原件。迁移冲突时停服保留现场，不改迁移编号；用原版本和配套备份恢复，详见[常见问题](FAQ.md)。

[问题反馈](https://github.com/YM040923/ymreader/issues) · [安全说明](../SECURITY.md)
