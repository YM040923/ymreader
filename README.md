# YMReader

**把散话、分卷和合订本放回同一部作品里。** YMReader 是一套自托管漫画书库和阅读器，支持本地目录与 115 网盘，也保留小说阅读。

[English](./README.en.md) · [安装](./docs/INSTALL.md) · [配置](./docs/CONFIGURATION.md) · [升级与回退](./docs/UPGRADING.md) · [常见问题](./docs/FAQ.md) · [更新记录](./CHANGELOG.md) · [反馈](https://github.com/YM040923/ymreader/issues)

## 为什么做 YMReader

我平时看漫画比较多。有的漫画一卷一个文件，有的一话一个文件，还有的把几十话装进同一个压缩包。我想在书架上只看到一部作品，点进去再选卷、选话。换到平板或另一款阅读器，也能接着上次那一页往下读。

[Nowen Reader（弄文阅读）](https://github.com/cropflre/nowen-reader) 已经提供了书库管理、漫画和小说阅读、阅读记录与 OPDS 目录。感谢原作者 **cropflre** 和所有贡献者开放源码，让我能在这个基础上专门改进漫画体验。

[YMReader](https://github.com/YM040923/ymreader) 是 **YM040923 独立维护的非官方分支**。两边分别发布和维护，本分支的问题请在这里反馈。了解设计选择和关键提交，请看[项目沿革](./docs/PROJECT_HISTORY.md)。

## 漫画阅读特色

### 115 直连：扫码授权后直选网盘目录，建只读书库，无需挂载

### 多元刮削：支持哔哩哔哩漫画和腾讯动漫

### 炫酷 UI 动效

### 多种阅读模式：连续阅读、横向无限滚动

### 多种协议：兼容 Komga 和 OPDS

## 界面实拍

| 首页 · 层叠书架 | 书库 · 封面悬停 |
| :---: | :---: |
| ![首页层叠书架](docs/screenshots/ymreader-shelf.jpg) | ![立体书库与封面悬停效果](docs/screenshots/ymreader-library.jpg) |

![作品详情 · 悬浮书封](docs/screenshots/ymreader-detail.jpg)

## 第一次安装

先打开 [下载与安装包](https://github.com/YM040923/ymreader/releases)，按设备选一种方式。没有对应附件时，可用下方源码构建。

| 环境 | 安装方式 | 默认端口 |
| --- | --- | --- |
| 飞牛 fnOS | 下载 `ymreader-native` 的 `x86_64` 或 `arm64` 原生 FPK，在应用中心手动安装，[无需 Docker](./docs/FNOS-APP.md) | `6683` |
| Docker | 下载 `compose.yml`，在所在目录执行 `docker compose up -d`，自动匹配架构 | `6682` |
| 拉不到镜像 | 下载对应 `linux-amd64` 或 `linux-arm64` 的 `.tar.gz` 和 `compose.offline.yml`，按[离线安装](./DOCKERHUB.md)导入 | `6682` |

**从源码构建**（需 Git、Docker 和 Compose V2）：

```sh
git clone --branch main https://github.com/YM040923/ymreader.git
cd ymreader
docker compose up -d --build
```

1. 飞牛原生版从桌面打开，Docker 版访问 `http://localhost:6682`。远程访问请将 `localhost` 换成主机地址。首次启动先在可信网络创建管理员账号，再决定是否开放注册。
2. 在飞牛的 `ymreader-native` 共享目录或 Docker 的 `ymreader-storage` 目录下，漫画放 `comics`，小说放 `novels`。已有藏书先授权或挂载，再到「设置 → 书库管理」选择应用能访问的路径。
3. 在「设置 → 元数据刮削」调整来源。使用 115 或外部 AI 服务不是本地阅读的前提。

[安装指南](./docs/INSTALL.md)包含 NAS、子路径和二进制构建方法。另见[容器说明](./DOCKERHUB.md)和[飞牛应用包](./docs/FNOS-APP.md)。镜像模板、版本标签和客户端源码不等于正式安装包；只有[本项目 Releases](https://github.com/YM040923/ymreader/releases) 实际列出的产物才是对应版本的公开发行物。

> **已经在用 Nowen Reader？请另建实例。** 原版客户端可以接入，不表示两套服务端能共用数据库。部分相同编号的迁移含义不同。不要直接换镜像、共用数据和缓存目录或改迁移编号。已有 YMReader 实例也请保留原端口、配置、数据库文件名和挂载，先读[升级与回退](./docs/UPGRADING.md)。

## 接入阅读器

在「设置 → 关于 → 接入阅读器」复制地址。下表的 `站点` 指首页地址，包含反向代理子路径，不含末尾 `/`。

| 阅读器 | 客户端填写 | 服务端前缀 | 进度与限制 |
| --- | --- | --- | --- |
| YMReader 网页、折角、折角 Next | `站点` | `/api` | 支持按作品续读。客户端可用功能取决于其版本。 |
| Nowen Reader 原版客户端 | `站点/upstream` | `/upstream/api` | 换算章节进度和书签，支持可对应的小说划线与偏好；不提供旧版合集管理。 |
| 支持 Komga 的漫画阅读器 | 通常填 `站点` | `/api/v1` | 支持按话记录、标记已读和清除进度；客户端若自动追加 `/api/v1`，不要重复填写。 |
| OPDS 阅读器 | `站点/api/opds` | `/api/opds` | 可读取已有进度，不回写；预加载图片不会算作已读。 |

例如，第 1 话有 2 页，Komga 里第 2 话的第 2 页就是合订本的第 4 页。跨端续读请使用同一账号，阅读器也要实际提交进度。需要 API 密钥时，在「设置 → 我的账户」创建，不要拼进分享地址。兼容入口不代表完整实现其他产品的所有功能。

## 数据、隐私和备份

- 网站数据库、阅读记录和配置保存在部署端。新安装的 `ymreader-storage/cache` 还含站点配置和授权信息，**不能整目录当临时缓存删除**。
- 绑定 115、搜索元数据、下载封面或调用 AI 时，相关请求会发往对应服务。根据功能，可能涉及文件名、书名、图片或正文。请检查服务条款、账号权限、数据使用范围和费用。项目不提供书籍或第三方服务的使用授权。
- 「同步与备份」里的 JSON/CSV 是个人数据导出。书库快照用于恢复归组和作品资料，文件归属不变也可能覆盖手改资料；确认前请核对具体字段。两者都不能代替整站备份。

## 文档与参与

| 目标 | 入口 |
| --- | --- |
| 排查安装、阅读或同步问题 | [常见问题](./docs/FAQ.md) · [报告问题或建议](https://github.com/YM040923/ymreader/issues/new/choose) · [安全报告](./SECURITY.md) |
| 参与开发 | [贡献指南](./CONTRIBUTING.md) · [协作规范](./CODE_OF_CONDUCT.md) · [开发环境](./docs/DEVELOPMENT.md) · [接口参考](./docs/API.md) |
| 选择移动端工程 | [折角](./flutter_app/README.md) · [折角 Next](./zhejiao_app/README.md) · [Fushi / Mihon 扩展](./fushi-source/README.md) |
| 构建和分发 | [发布指南](./docs/RELEASING.md) · [第三方声明](./THIRD_PARTY_NOTICES.md) · [项目沿革](./docs/PROJECT_HISTORY.md) |

普通问题和 Pull Request 请提交到 **YMReader**，目标分支为 `main`。请勿把本分支特有的问题转给上游，也不要公开账号信息、密钥、数据库或私人书库截图。

## 许可与致谢

原项目和各项贡献的版权归各自权利人所有。YM040923 于 2026-12-18 修改了书库、刮削、网盘读取、阅读器和协议兼容实现，2026-12-20 整理独立构建与开源文档。详见[变更记录](./CHANGELOG.md)。

本项目沿用 [GNU General Public License v3.0](./LICENSE)，不提供担保。分发修改版时请保留版权、许可与无担保声明，标明修改及日期，并将受该许可约束的派生作品整体按 GPL v3 授权。分发程序、镜像或 APK 时，须按 GPL v3 第 6 条提供与实际版本对应的完整源码和必要构建脚本。第三方组件另有[各自的许可与声明](./THIRD_PARTY_NOTICES.md)。
