# YMReader 飞牛应用包说明

YMReader 是由 [YM040923](https://github.com/YM040923/ymreader) 独立维护的自托管漫画与小说阅读应用。支持书库扫描、封面与标签整理、单页与双页阅读、条漫模式、小说章节阅读、进度同步、OPDS 和多用户权限。在线元数据和可选 AI 服务需要联网，第三方服务可能收费。

感谢原作者 cropflre 和 [Nowen Reader](https://github.com/cropflre/nowen-reader) 贡献者。沿用 [GPL-3.0](../LICENSE) 授权。本分支的构建、发布和支持由 YM040923 负责，请到 [YMReader Issues](https://github.com/YM040923/ymreader/issues) 反馈问题。

## 安装方式

这里描述的是 Docker 型 FPK 模板，不代表已有正式包或通过应用中心审核。未发布稳定镜像或 FPK 时，请在完整源码根目录执行 `docker compose up -d --build`，详见[安装指南](./INSTALL.md)。普通 Compose 和 FPK 默认都使用 `ymreader` 容器和 `6682` 端口，请二选一。

**原版用户请保留原实例及配置，不要把本包作为原版升级包，不要迁移、合并或共用原版数据库、缓存和书库。** 升级已有 YMReader 实例时先核对身份、端口和挂载，备份应用数据及书籍。卸载前核实飞牛的数据清理选项。

- FPK 安装依赖 Docker 和可联网拉取的匹配架构镜像。首次打开飞牛桌面入口或 `http://飞牛IP:6682`，按引导创建管理员账号。
- 默认应用 ID、Docker 项目、容器和共享目录为 `ymreader`，应用用户与组为 `docker-ymreader`，桌面入口为 `ymreader.Application`。
- 共享目录下的 `comics` 和 `novels` 分别用于漫画和小说。只挂载应用自己的书籍共享目录，其他书库不会自动接入。需要额外挂载时优先采用普通 Compose 并核对授权。
- 数据库和缓存分开保存在应用自己的 `TRIM_PKGVAR/data` 和 `TRIM_PKGVAR/cache` 下。`install_init` 不提前创建目录；平台完成授权后，`install_callback` 以应用用户身份准备数据目录及 `cache/thumbnails`、`cache/pages`。同一应用升级沿用已有数据目录。

## 维护者打包

使用 Python 3.10+ 和飞牛官方 `fnpack`。`scripts/fpk/release.json` 仅保存默认身份和图标前缀，不预置镜像、版本或摘要。应用中心简介来自 `scripts/fpk/app-description.html`。目前沿用上游 `docs/assets/nowen-reader-fnos-icon-{64,256}.png` 图标素材；使用自有素材时通过 `--icon-prefix` 指定 `docs/assets` 下不含 `-尺寸.png` 的文件名前缀。

先确认自建镜像已发布至 `ghcr.io/ym040923/ymreader`，取得与稳定标签 `vX.Y.Z` 对应的注册表摘要和实际架构。不能使用本地镜像 ID、容器 ID 或 FPK 校验值替代。多架构包须使用覆盖目标架构的镜像索引摘要；只有确认同时覆盖 amd64、arm64 才能选 `all`。单架构分别选 `x86` 或 `arm`。

在 Bash 中逐项提供真实值（`fnpack` 已在 PATH 中，或另传 `--fnpack` 绝对路径）：

```bash
read -r -p '已发布稳定版 X.Y.Z（不带 v）: ' YMREADER_VERSION
read -r -p '注册表摘要（含 sha256: 前缀）: ' YMREADER_DIGEST
read -r -p '已核实的目标平台 x86/arm/all: ' FPK_PLATFORM
python3 scripts/fpk/build-fpk.py --version "$YMREADER_VERSION" --platform "$FPK_PLATFORM" --image "ghcr.io/ym040923/ymreader:v${YMREADER_VERSION}@${YMREADER_DIGEST}"
```

`--image` 必填，仓库必须匹配，标签必须与 `--version` 一致，摘要必须是 `sha256:` 加 64 位小写十六进制。脚本在调用 fnpack 前拒绝缺失和格式错误的参数；离线检查不能证明镜像存在、摘要归属或平台支持，须由发布者核实。

`--appname` 会同时影响共享目录、应用身份、容器、FPK 数据库文件名和桌面入口，不能用于覆盖原版。`--display-name` 仅改展示名，`--port` 改宿主机端口。包内仍监听 `3000`。

脚本校验归档内的身份、镜像、入口、权限和图标，输出 `dist/fpk/ymreader-<版本>.fpk`、`SHA256SUMS` 和 `package-info.json`。本地包不等于签名上架包。

## 本地回归测试

```bash
python3 -B scripts/fpk/test_lifecycle.py -v
```

身份、模板和摘要校验可离线测试。安装时序、目录权限和升级数据保留用例需 Linux 与 Bash。模板测试不能替代真机安装、启动、升级和卸载验收。

飞牛参考资料：[Docker 应用案例](https://developer.fnnas.com/docs/examples/docker/)、[Manifest](https://developer.fnnas.com/docs/core-concepts/manifest/)、[应用资源](https://developer.fnnas.com/docs/core-concepts/resource/)。
