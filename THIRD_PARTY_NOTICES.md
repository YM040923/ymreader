# YMReader 第三方声明 / Third-party notices

[项目首页](./README.md) · [GPL v3 全文](./LICENSE) · [变更记录](./CHANGELOG.md) · [发布要求](./docs/RELEASING.md)

## 项目来源

[YMReader](https://github.com/YM040923/ymreader) 是 [cropflre/nowen-reader](https://github.com/cropflre/nowen-reader) 的非官方分支。感谢 cropflre 和 Nowen Reader 的贡献者提供服务端、网页、移动端、漫画与小说阅读以及 OPDS 等基础功能。原有版权声明和 GPL v3 许可继续有效。YM040923 独立维护本分支，对本分支的修改、构建与支持负责。

2026-12-18 的改动涉及本地与 115 书库、作品归组、资料检索、阅读器、兼容接口、阅读位置和恢复预览。2026-12-20 整理了独立分发配置、文档和许可。原项目与后续开发的区分见[项目沿革](./docs/PROJECT_HISTORY.md)。历史提交、旧截图和原版图标不表示上游为本分支提供支持或认可。飞牛安装模板目前沿用仓库原有的图标资源。

## 客户端与扩展

- **折角**：由本仓库原有的 Flutter 客户端继续开发。**折角 Next** 的部分设计参数和组件做法来自 [Fushi](https://github.com/hajisensai/Fushi)，遵循其 [GPL v3](https://github.com/hajisensai/Fushi/blob/develop/LICENSE)。见[模块声明](./zhejiao_app/THIRD_PARTY_NOTICES.md)。
- **Phosphor Icons**：两套客户端的 `assets/fonts/Phosphor.ttf` 和 `Phosphor-Fill.ttf` 均标注版本 2.1，设计者为 Tobias Fried 和 Helena Zhang。Copyright (c) 2020 Phosphor Icons。原始字形按 [MIT 许可](./licenses/Phosphor-MIT.txt) 提供，来源见 [Phosphor Icons](https://phosphoricons.com)。
- **折角漫画源**：供兼容 Mihon 扩展机制的宿主使用。构建依赖 [Keiyoushi extensions-source](https://github.com/keiyoushi/extensions-source) 提供的构建系统；本仓库不包含完整宿主。详情见[模块说明](./fushi-source/README.md)。
- Flutter 软件包清单见[折角](./flutter_app/pubspec.yaml)和[折角 Next](./zhejiao_app/pubspec.yaml)。实际构建依赖以对应构建时的解析结果为准。发布者还需保留 Flutter 生成的第三方声明及所用原生库的许可。

## 服务端和网页

[Go 许可文件](./licenses/go/)保留了生成服务端程序时涉及的 Go 运行时、模块许可与额外通知。文件名中用下划线替代模块路径的斜线。版本和校验记录见 [go.mod](./go.mod)、[go.sum](./go.sum)。当前清单覆盖以 `CGO_ENABLED=0` 构建 `./cmd/server` 时 Linux amd64、Linux arm64 和 Windows amd64 的依赖并集，包含 SQLite 驱动、Gin、压缩及 PDF 读取等组件。

网页的依赖版本见 [package-lock.json](./frontend/package-lock.json)。以下是运行时依赖和相关组件的声明，原文保留在 [licenses/web](./licenses/web/)：

| 组件 | 许可或通知 |
| --- | --- |
| React、React DOM、Scheduler | [React](./licenses/web/react-LICENSE.txt) · [React DOM](./licenses/web/react-dom-LICENSE.txt) · [Scheduler](./licenses/web/scheduler-LICENSE.txt)，MIT |
| React Router | [react-router](./licenses/web/react-router-LICENSE.txt) · [react-router-dom](./licenses/web/react-router-dom-LICENSE.txt)，MIT |
| Cookie 解析 | [cookie](./licenses/web/cookie-LICENSE.txt) · [set-cookie-parser](./licenses/web/set-cookie-parser-LICENSE.txt)，MIT |
| Lucide / Feather 图标 | [Lucide](./licenses/web/lucide-react-LICENSE.txt)，ISC；其中源自 Feather 的部分遵循 [Feather MIT](./licenses/web/feather-MIT.txt)，另保留 Lucide 原文件中的署名 |
| 二维码 | [qrcode.react](./licenses/web/qrcode.react-LICENSE.txt)，ISC；包含 Project Nayuki 的 [QR Code generator](./licenses/web/qrcodegen-MIT.txt)，MIT |
| Mozilla PDF.js · Copyright 2024 Mozilla Foundation | [pdfjs-dist](./licenses/web/pdfjs-dist-LICENSE.txt)，Apache License 2.0 |
| Tailwind CSS | [Tailwind Labs](./licenses/web/tailwindcss-LICENSE.txt)，MIT |

2026-12-21 增加原生飞牛打包与离线镜像。镜像还包含基础系统和外部程序，如 7-Zip、Poppler、MuPDF、WebP 工具和 FFmpeg。原生 FPK 使用同一镜像里的工具、musl 和所需动态库，不运行容器。包内 `licenses` 与 `packages.txt` 分别保留项目许可和构建环境的软件包版本；Alpine 对应构建配方见 [aports](https://gitlab.alpinelinux.org/alpine/aports)。它们不是本项目重新授权的代码。发布镜像时须核对实际包版本、构建选项、对应许可证和源码提供要求；以上清单不能代替对最终产物的核对。

## 服务、内容与分发边界

115、漫画资料站、模型服务和第三方阅读器各自独立。本项目不代表这些服务，不提供账号、订阅、漫画、小说或封面素材的授权。软件许可不改变内容本身的版权。使用网络功能前请确认自己有权访问和处理相关数据。

分发修改过的程序、APK 或容器镜像时，请按 GPL v3 保留许可、版权和无担保说明，注明修改与日期，并按第 6 条提供与产物对应的完整源码和构建脚本。依赖、字体与资源另有条款时也须遵守。更新依赖、加入资源或切换构建平台时请同步核对本页与许可目录。若发现归属有误，请通过 [YMReader Issues](https://github.com/YM040923/ymreader/issues) 提供公开来源和需要更正的位置，不要附带私人文件。

## English summary

YMReader is an unofficial, independently maintained GPL v3 fork of Nowen Reader by cropflre and contributors. The fork’s changes and dates are documented in the [changelog](./CHANGELOG.md). Zhejiao Next adapts design and component work from Fushi. Both clients bundle Phosphor Icons under MIT. Original notices and license texts are in [licenses](./licenses/). Third-party services, publications and logos are not granted to you under the software license. For redistribution, retain applicable notices and provide complete corresponding source and build scripts for the exact artifacts. Recheck the dependencies and operating-system packages in each build.
