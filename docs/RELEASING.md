# 发布维护指南

本文说明 YMReader 当前仓库的构建和发布边界，供维护者核对操作。仓库独立维护，主线为 `main`，所有 Pull Request 以 `main` 为目标。`sync/upstream-deploy` 仅作同步/部署参考，不会自动跟随上游，也不是默认 PR 目标。不要根据文档推断某个版本已经发布；以仓库实际标签、GitHub Release 和 Actions 运行记录为准。

## 工作流职责

- `.github/workflows/docker.yml`：仅手动触发；从 `main` 构建并可发布 GHCR 的 `edge` 和 SHA 标签。它不是上游自动更新流程，也不发布正式版。
- `.github/workflows/build.yml`：手动填写版本只构建，默认不发布。推送 `vX.Y.Z` 标签或在匹配标签上手动勾选发布才会分发。先测服务端和网页，再构建 Linux amd64、arm64 镜像；两台对应架构的 Linux runner 分别导出离线镜像，并从同一镜像取出后端和原生 FPK 所需的运行库。预发布版不会更新 `latest`。
- `.github/workflows/flutter-apk-debug.yml`：仅手动构建调试 APK 并上传 artifact，不是正式发布。
- `server-ci.yml` 和 `flutter-ci.yml`：分别执行服务端/前端及 Flutter 检查，具体触发条件和步骤以工作流文件为准。

正式折角客户端应用 ID 为 `com.ymreader.zhejiao`。Next 是独立客户端，不包含在 `build.yml` 发布流程中。不要将未发布客户端的内部实现作为公开操作承诺。

## 发布渠道

- GHCR 使用仓库的 `GITHUB_TOKEN`。首次发布的个人容器包默认私有，公开代码仓库并不会同步开启镜像匿名拉取。先在 Packages 中核实归属并按需将包设为 Public，公开后不可转回私有。工作流会匿名检查两个平台是否可用，未通过则停止；详见 [GitHub 可见性说明](https://docs.github.com/en/packages/learn-github-packages/configuring-a-packages-access-control-and-visibility)。
- Docker Hub 使用仓库变量 `DOCKERHUB_USERNAME` 和 Secret `DOCKERHUB_TOKEN`，目标为该账号下的 `ymreader`。两项均未配置时仅发布 GHCR，配置不全会报错。确认有发布权限、仓库公开且允许拉取。
- 飞牛正式签名使用 `FNOS_SIGNING_KEY_BASE64` 和 `FNOS_SIGNING_CERT_BASE64` 两个仓库 Secret，由维护者在可信环境设置。没有签名时只做调试包验证，不将无签名 FPK 附到 Release。正式包还需按[飞牛指南](./FNOS-APP.md)做实机验收；发布到 GitHub 不等于应用商店上架。
- Android 未配置 `ANDROID_KEYSTORE_BASE64` 时不构建 APK。启用后仍需原有三个签名参数及证书检查，失败时不会发布不完整的 Android 版本。
- 离线镜像标签是 `ymreader:vX.Y.Z`，同版 `compose.offline.yml` 禁止拉取。发布前使用无镜像缓存的环境分别验证 `compose.yml` 和离线导入；检查两份 SHA256SUMS 的文件名与实际附件一致。

## 发布前核对

1. 检查目标提交位于预期的 `main` 历史中，确认代码审核与适用的 CI 已完成。
2. 确认版本号、客户端应用 ID、构建配置和工作流条件相符；手动运行时只能选择与版本匹配的 tag。
3. 检查发布所需的仓库 Secrets/权限是否由维护者在 GitHub 仓库设置中妥善配置。文档不提供密钥值、私有服务器路径或密钥导入命令。
4. 确认没有把签名文件、密码、令牌、个人数据或其他敏感内容放入提交、日志、artifact 或公开讨论。
5. 依据本次实际 Actions 结果核对产物、应用标识、签名及校验信息，再决定是否对外公布。

签名材料和凭据必须保存在受控环境，不得公开或提交。不要把签名文件上传到不明确、未确认授权或与该仓库无关的目标。不要在 Issue、聊天或公开日志中粘贴密钥内容。若没有正式构建记录、可核验的产物和发布记录，不要宣称版本已发布。

## 镜像、APK 与数据

GHCR 的 `edge`/SHA 镜像只对应 `docker.yml` 的手动 main 构建。其他镜像地址、标签及第三方 APK 来源需逐项核实；对未知镜像和 APK 不承诺可下载、完整性或安全性。正式版是否存在应以本仓库实际 Release 和对应构建记录为证。

YMReader 独立维护，分叉可能具有不兼容的数据模型和迁移。禁止让 YMReader 与其他分叉共用数据库或数据目录。升级前备份，并先核对该版本的真实变更和迁移行为；不要以其他分叉的说明替代本仓库记录。

## 维护者发布记录

发布任务会从构建提交生成源码压缩包，校验后与 `LICENSE`、第三方声明、Compose 文件和两架构离线镜像一同附在 Release；仅纳入已签名且通过检查的 FPK 或 APK。发布前请核对源码包中包含该版本实际使用的源文件和构建脚本，补齐依赖和外部程序所需的许可及对应源码。手动分发或另行构建的版本也需要配套交付，不能只给一个会继续变化的分支链接。

发布完成后，记录版本标签、源码提交、Actions 运行链接、实际渠道和产物校验信息。若镜像已上传但 Release 创建失败，先核对远端标签和摘要，补齐对应源码和说明，再宣布版本可用。

保留项目署名和许可证信息。分发或修改 GPL 覆盖的代码时，按许可证提供对应源码并保留适当署名。贡献方式、安全问题报告和当前项目支持渠道见仓库根目录的 [CONTRIBUTING.md](../CONTRIBUTING.md) 与 [SECURITY.md](../SECURITY.md)，Issue 入口为[本站 Issues](https://github.com/YM040923/ymreader/issues)。
