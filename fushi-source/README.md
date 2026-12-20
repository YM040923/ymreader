# 折角 · Fushi / Mihon 漫画源

这个目录是供支持 Mihon 扩展机制的阅读器加载的漫画源。它通过 **YMReader 原生接口**读取作品、分卷和图页，不是一个独立客户端，也不经过 Komga 或 OPDS 转换。它和[折角](../flutter_app/README.md)、[折角 Next](../zhejiao_app/README.md) 是三种不同的选择。

## 接入自己的服务器

1. 使用与宿主兼容的扩展构建。此处提供源码，不附带 APK；不要将早期文档中的文件名当成下载地址。
2. 在扩展设置里填写你自己的 YMReader 站点地址。保留反向代理子路径，不要加 `/api` 或 `/upstream`。默认的 `.invalid` 地址是占位符，不提供公共书库。旧安装升级后也请检查已经保存的地址。
3. 确认地址无误后，按需在 YMReader「设置 → 我的账户」创建专用 API 密钥，或使用宿主支持的站内登录。请勿分享密钥、登录信息、配置备份或私人书库截图。远程使用请选择 HTTPS。

书库和标签选项按服务器返回值加载。可按收藏、标签和顺序筛选。作品对应漫画，分卷或分话对应章节，图片页码由章节起始位置加话内下标得到。此扩展的阅读位置由宿主保存，不向服务端回写；若需要跨端续读，请考虑支持提交进度的 Komga 客户端或 YMReader 网页端。

## 构建范围

`nowen/` 是扩展模块，依赖 [Keiyoushi extensions-source](https://github.com/keiyoushi/extensions-source) 的构建环境。使用兼容的构建系统版本，将该目录置于其 `src/zh/nowen/`，在宿主构建工程执行 `./gradlew :src:zh:nowen:assembleRelease`。实际工具链、签名、产物名称和可用平台取决于宿主构建版本。不要覆盖已有模块，或将宿主源码及签名文件一并提交到本仓库。

本扩展由本项目独立维护，不代表 Fushi、Mihon 或 Keiyoushi 官方。请遵守各项目的许可与发行规则。见[第三方声明](../THIRD_PARTY_NOTICES.md)和[问题反馈](https://github.com/YM040923/ymreader/issues)。
