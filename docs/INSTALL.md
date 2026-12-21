# YMReader 安装指南

[English](./INSTALL.en.md) · 简体中文

**新安装**请先看 [YMReader Releases](https://github.com/YM040923/ymreader/releases)。选择一种方式即可。飞牛用户可选[原生 FPK](./FNOS-APP.md)，端口 `6683`，无需容器。Docker 方案默认容器和项目名为 `ymreader`，宿主机 `6682` 映射到容器 `3000`。

**已有用户请保留原实例、端口、数据库文件名、配置和挂载。** 不要用新模板覆盖旧配置，不要迁移、合并或共用 NowenReader 的数据库、缓存和书库。升级前先备份应用数据和书籍，核对实际挂载。容器内 `/data/nowen-reader.db` 是兼容路径，不代表连接原版实例。

更新现有 YMReader 或从原版迁入前，请先阅读[升级、备份与回退](./UPGRADING.md)。**`cache` 目录里还可能有配置和授权数据，不能整目录清空。**

## 本地构建 Docker（无需发布镜像）

没有可核实的正式镜像，或需要运行本地修改时，使用 Docker Compose V2 和根目录的 `docker-compose.yml`：

```bash
docker compose up -d --build
```

该文件只从源码构建，按主机架构选择平台。构建仍需要基础镜像和依赖。更新源码后用同一命令重建。若下载依赖失败，可在构建时按需设置 `NPM_REGISTRY`、`GOPROXY` 或 `APK_FALLBACK` 构建参数；不要关闭校验。

## 直接拉取或离线导入

- **在线**：将发布页的 `compose.yml` 下载到一个新目录，在该目录执行 `docker compose up -d`。文件已固定到对应版本，无需 Git 或编译环境。
- **离线**：下载同一版本的 `compose.offline.yml` 和一份镜像（Intel/AMD 64 位选 `linux-amd64`，ARM 64 位选 `linux-arm64`）。先用 `docker load -i 实际镜像文件名.tar.gz` 导入，再执行 `docker compose -f compose.offline.yml up -d`。该模板不联网拉取镜像。
- **仓库模板**：`docker compose -f docker-compose.prod.yml up -d` 默认使用 GHCR 的 `latest`。可设 `YMREADER_VERSION` 固定版本（不带 `v`），也可将 `YMREADER_IMAGE` 设为发布页中的完整 Docker Hub 或 GHCR 镜像名，后者优先。

升级前先备份，用原有目录和挂载，确认新版本再替换标签。

## NAS 与飞牛

正式镜像可用时，按设备选择一份模板替代生产模板。先核对卷号、用户目录和授权，修改所有宿主机路径，设置上述版本变量。没有正式镜像时，把对应的独立挂载写入本地构建模板，按第一节操作。

| 模板 | 宿主机根目录示例 | 启动命令 |
|---|---|---|
| `docker-compose.nas.yml` | `/volume1/docker/ymreader` | `docker compose -f docker-compose.nas.yml up -d` |
| `docker-compose.fnos.yml` | `/vol1/1000/docker/ymreader` | `docker compose -f docker-compose.fnos.yml up -d` |

在线拉取时 Docker 自动匹配设备架构。飞牛 Compose 和[原生 FPK](./FNOS-APP.md) 独立运行，书库与数据库不会自动迁移。NAS 模板默认限制内存为 512 MB，可按设备调整。

### 持久化与权限

本地构建和生产模板的宿主机根目录为 `./ymreader-storage`；NAS 使用上表中核对后的路径。

| 根目录下的子目录 | 容器路径 | 用途 |
|---|---|---|
| `data` | `/data` | 数据库，勿删 |
| `cache` | `/app/.cache` | 应用数据、缩略图与页面缓存 |
| `comics` | `/app/comics` | 漫画 |
| `novels` | `/app/novels` | 小说 |

其他已授权目录可单独挂载，再在 Web 设置中添加容器内路径。遇到 `permission denied` 时先检查目录权限和 `ls -ln` 的 UID/GID，再设置 `PUID` 和 `PGID`。SMB/NFS 不支持 `chown` 时，在确认权限和风险后仅对可信目录考虑 `PERMISSION_FIX_MODE=relaxed`。

## 从源码编译二进制

需要 Go 1.23+、Node.js 22.13+、npm、Make 和兼容 POSIX 的 shell。`make build-full` 按锁文件安装前端依赖，构建并复制到 `web/dist` 后才编译 Go。Linux/macOS 示例：

```bash
make build-full
mkdir -p ymreader-storage/data ymreader-storage/cache ymreader-storage/comics ymreader-storage/novels
PORT=6682 DATABASE_URL=./ymreader-storage/data/nowen-reader.db DATA_DIR=./ymreader-storage/cache COMICS_DIR=./ymreader-storage/comics NOVELS_DIR=./ymreader-storage/novels ./ymreader
```

Windows 输出为 `ymreader.exe`。不要和 Docker 实例共用运行目录。仅在本项目发布页实际列出预编译文件时才下载对应平台产物。

## 部署到子路径

例如将服务发布在 `https://example.com/reader/`，配置以下环境变量。仅在可信反向代理后启用代理头：

```yaml
environment:
  - BASE_PATH=/reader
  - TRUST_PROXY_HEADERS=true
```

Nginx 应保留 `/reader` 前缀：

```nginx
location /reader/ {
    proxy_pass http://127.0.0.1:6682;
    proxy_set_header Host $host;
    proxy_set_header X-Forwarded-Host $host;
    proxy_set_header X-Forwarded-Proto $scheme;
}
```

健康检查地址为 `/reader/api/health`。不要同时暴露根路径 `/api`、`/assets` 或 `/sw.js`。

## 首次使用

浏览器打开 `http://localhost:6682`（远程访问将 `localhost` 换成主机 IP），按引导创建管理员账号。把漫画、小说分别放入独立目录 `comics`、`novels` 等待扫描，或通过网页上传。

参阅 [配置说明](./CONFIGURATION.md)、[常见问题](./FAQ.md)、[开发指南](./DEVELOPMENT.md)。本分支由 YM040923 独立维护，[问题反馈](https://github.com/YM040923/ymreader/issues)。感谢原作者 cropflre 与 [Nowen Reader](https://github.com/cropflre/nowen-reader) 贡献者，沿用 [GPL-3.0](../LICENSE)。
