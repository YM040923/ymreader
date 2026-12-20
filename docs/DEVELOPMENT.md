# 开发指南

本文面向 YMReader 的新贡献者和维护者。项目独立维护，主线为 `main`；`sync/upstream-deploy` 是同步/部署参考分支，不代表会自动跟随上游。Pull Request 目标应为 `main`。贡献前请阅读仓库根目录的 [CONTRIBUTING.md](../CONTRIBUTING.md) 和 [SECURITY.md](../SECURITY.md)，有问题可在[本站 Issues](https://github.com/YM040923/ymreader/issues)讨论。

## 环境要求

- Go 1.23 或更新版本
- Node.js 22.13+ 和 npm；运行 TypeScript 源码测试建议使用 Node.js 24
- Docker Compose（从源码启动或构建容器时需要）
- Flutter 3.x（仅开发 Flutter 客户端时需要）

## 首次运行

从源码启动服务，映射端口为 `6682`：

```bash
docker compose up -d --build
```

查看服务可用性和日志：

```bash
docker compose ps
docker compose logs -f
```

停止服务：

```bash
docker compose down
```

首次部署前查看仓库的 Compose 配置和卷映射，确认数据目录符合本机需求。不同分叉可能使用不同数据库结构；YMReader 数据库不得与其他分叉共用。升级前备份自己的数据目录。

## 本地开发

安装 Go 依赖：

```bash
go mod download
```

在仓库根目录启动前后端：

```bash
npm --prefix frontend ci
npm run dev
```

根目录的 `npm run dev` 调用 `scripts/dev.mjs`，后端监听 `5080`，前端监听 `5090`。前端开发代理转发到 `localhost:5080`。如果分两个终端启动，请先在仓库根目录设置 `PORT=5080` 再运行 `go run ./cmd/server`，然后在另一个终端运行 `npm --prefix frontend run dev`。未设置 `PORT` 的裸后端默认监听 `3000`，与开发代理不匹配。开发时请使用测试库，不要沿用生产环境的数据库路径。

## 构建与检查

Makefile 目标以当前 Makefile 为准，常用命令如下：

| 命令 | 用途 |
| --- | --- |
| `make build` | 构建当前平台后端二进制 |
| `make build-full` | 先构建前端，再构建后端完整版本 |
| `make frontend` | 执行 `npm ci` 和 `npm run build:all`，并检查 `web/dist/index.html` |
| `make test` | 执行 `go test ./... -v -race` |
| `make test-short` | 执行 `go test ./... -short` |
| `make test-cover` | 执行带 race 的测试并生成覆盖率报告 |
| `make vet` | 执行 `go vet ./...` |
| `make lint` | 执行 golangci-lint |
| `make docker` | 构建本地 Docker 镜像 |
| `make clean` | 清理构建产物 |

提交前按改动范围运行相关检查。CI 以工作流实际定义为准：`server-ci.yml` 检查前端、Go vet/race 测试及发布工具测试；`flutter-ci.yml` 检查 Flutter。不要把本地成功等同于 CI 已通过。

## Flutter 客户端

```bash
cd flutter_app
flutter pub get
flutter run
```

调试 APK 工作流 `flutter-apk-debug` 仅在手动触发时构建，并把文件保存为 Actions 构建产物，不代表正式发布。折角的正式应用 ID 为 `com.ymreader.zhejiao`，签名和正式构建要求见[发布指南](./RELEASING.md)。[折角 Next](../zhejiao_app/README.md) 是独立客户端，不包含在 `build.yml` 的发布流程中。

## 贡献流程

1. 基于 `main` 创建工作分支。
2. 进行范围清晰的修改，并运行相关本地检查。
3. 提交变更并推送到自己的仓库分支。
4. 创建目标为 `main` 的 Pull Request，描述动机、改动和检查结果。

保留原有版权与许可证信息。YMReader 独立维护；分叉或移植代码时应保留适当署名，并确保 GPL 要求的对应源码可获得。不要把不同分叉的数据目录或数据库混用。签名材料、凭据和其他敏感内容不得提交或公开；不要将签名文件上传到未明确授权且未确认的目标。镜像和 APK 的可用性取决于实际构建及发布记录，未知来源或未核实的产物不承诺可下载或可用。
