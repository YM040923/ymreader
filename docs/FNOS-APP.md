# 在飞牛安装 YMReader 原生版

原生版直接在 fnOS 上运行，不需要安装 Docker，也不在首次启动时拉取镜像。书库阅读可在本地进行，115、在线刮削和 AI 等功能仍需访问对应服务。

## 选包和安装

1. 在 [YMReader Releases](https://github.com/YM040923/ymreader/releases) 找到同一版本的原生 FPK 和校验文件。Intel 或 AMD 64 位设备选 `x86_64.fpk`，ARM 64 位设备选 `arm64.fpk`。未提供签名包时请用[容器或源码安装](./INSTALL.md)。标有 `unsigned` 的包只供本地调试，不是正式分发或上架包。
2. 确认 `6683` 未占用，在「应用中心 → 手动安装」选择对应 FPK，确认存储位置和目录权限。启动后从桌面打开 **YMReader 原生版**，或访问 `http://飞牛IP:6683`。请先在可信网络创建管理员账号，再考虑外网访问。
3. 将漫画放到 `ymreader-native/comics`，小说放到 `ymreader-native/novels`。使用已有目录时，先在飞牛给应用授权，再到「设置 → 书库管理」添加实际目录。不要用原版或容器的数据库目录作为书库。

## 升级与备份

- 原生版的应用 ID 和运行身份为 `ymreader-native`。旧 Docker 型 FPK 使用 `ymreader`，普通 Docker 默认端口 `6682`。它们是独立实例，不会互相接管或自动迁移。
- 数据库在应用数据 `TRIM_PKGVAR/data/ymreader.db`，配置、授权及缓存位于 `TRIM_PKGVAR/cache`。更换应用程序不会清空这两个目录。原件在共享目录，需另行备份。不要公开日志、备份或授权文件。
- 升级前停止应用并备份完整数据。请使用同架构、同应用 ID 的升级流程，不要先卸载。卸载脚本不主动删除数据，仍须核对系统清理选项。详情见[升级与回退](./UPGRADING.md)。

## 维护者构建

发布工作流从同一版 Linux 镜像导出原生程序、7-Zip、PDF 渲染、WebP、FFmpeg 和对应动态库。容器仅用于构建，FPK 没有 Docker 项目、挂载或镜像拉取步骤。每个架构使用独立的 Linux runner 测试服务、启停、重复启动和数据保留。这不能代替飞牛真机的应用中心安装、打开桌面入口、目录授权、升级和卸载验收。

本地测试需要 Python 3.12、[官方 fnpack](https://developer.fnnas.com/docs/cli/fnpack/index.md) 和从干净的同版 YMReader 镜像通过 `docker export` 得到的 `rootfs.tar`，不是 `docker save` 文件。不要从生产容器导出。下例以 x86_64 为例，ARM64 改为 `--platform arm` 并选用对应归档：

```bash
python3 -m pip install --require-hashes -r scripts/fpk/native/requirements.txt
python3 scripts/fpk/build-fpk.py --rootfs rootfs.tar --platform x86 --version 0.1.0 --nosign
python3 -B scripts/fpk/test_lifecycle.py -v
```

本地调试产物在 `dist/fpk/`。Windows 上的调试构建仅修正未签名包的 Linux 执行权限。正式打包使用 Linux 和飞牛开发者证书，见[发布指南](./RELEASING.md)。旧 `--image` 参数仅供维护旧 Docker 模板，需要匹配版本的 GHCR 标签与完整摘要，不适用于原生版。

[YMReader](https://github.com/YM040923/ymreader) 由 YM040923 独立维护，感谢 cropflre 和 [Nowen Reader](https://github.com/cropflre/nowen-reader) 贡献者。沿用 [GPL-3.0](../LICENSE)，问题请反馈到 [YMReader Issues](https://github.com/YM040923/ymreader/issues)。飞牛参考：[原生应用案例](https://developer.fnnas.com/docs/examples/native/index.md) · [应用签名](https://developer.fnnas.com/docs/quick-started/app-signing/index.md)。
