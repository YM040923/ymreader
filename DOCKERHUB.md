# YMReader 容器安装

YMReader 是由 YM040923 独立维护的自托管漫画与小说阅读平台。Go 后端内嵌 Web 前端，默认使用 SQLite。支持漫画与小说扫描、标签与收藏、阅读进度同步、OPDS、多用户书库权限和可选 AI 服务。

- [项目主页](https://github.com/YM040923/ymreader) · [问题反馈](https://github.com/YM040923/ymreader/issues) · [安装指南](./docs/INSTALL.md)
- 镜像支持 Linux amd64 和 arm64。以 [Release](https://github.com/YM040923/ymreader/releases) 中列出的 Docker Hub 或 GHCR 完整地址为准，不要仅凭同名搜索结果安装。飞牛也可选[原生版](./docs/FNOS-APP.md)。
- 感谢原作者 cropflre 和 [Nowen Reader](https://github.com/cropflre/nowen-reader) 贡献者，沿用 [GPL-3.0](./LICENSE)。本分支的发布和支持由 YM040923 负责。

## 在线安装

在发布页下载 `compose.yml`，放到新目录，执行 `docker compose up -d`。默认地址为 `http://localhost:6682`。该文件固定对应版本，不要求用户自己编译。

## 离线安装

从同一版本下载 `compose.offline.yml` 和对应架构的 `ymreader-v版本-linux-amd64.tar.gz` 或 `ymreader-v版本-linux-arm64.tar.gz`。前者适合 Intel/AMD 64 位处理器，后者适合 ARM64。核对对应架构的 SHA256SUMS 后，把镜像压缩包改名为 `ymreader.tar.gz`，执行：

```bash
docker load -i ymreader.tar.gz
docker compose -f compose.offline.yml up -d
```

也可在 NAS 的容器管理器导入镜像并导入同版离线 Compose。模板固定本地标签 `ymreader:v版本`，不会在线拉取。若提示找不到镜像，先核对导入的架构和版本是否一致。

## 从本地源码构建

在 YMReader 完整源码根目录运行，**不需要已有的 YMReader 镜像**：

```bash
docker compose up -d --build
```

打开 `http://localhost:6682`，首次访问创建管理员账号。远程访问时把 `localhost` 换成宿主机 IP。容器名是 `ymreader`，端口映射为 `6682:3000`。

**已有实例请保留原配置和挂载，不要迁移、合并或共用原版数据库、缓存及书库。** 下列模板是替代方式，不是追加安装步骤。更新前先备份数据和书籍。

### 不使用 Compose

在 Bash 中从源码构建本地镜像，启动时禁止拉取同名远端镜像：

```bash
docker build -t ymreader:local . && \
docker run -d --pull=never --name ymreader --restart unless-stopped \
  -p 6682:3000 \
  -v "$PWD/ymreader-storage/data:/data" \
  -v "$PWD/ymreader-storage/cache:/app/.cache" \
  -v "$PWD/ymreader-storage/comics:/app/comics" \
  -v "$PWD/ymreader-storage/novels:/app/novels" \
  ymreader:local
```

## 从已发布的稳定镜像安装

仅在 [YMReader 发布页](https://github.com/YM040923/ymreader/releases) 确认存在对应版本及设备架构后使用。标签格式为 `vX.Y.Z`。没有可核实的正式版时请用上面的本地构建方式。

在 Bash 中输入实际版本号（不带 `v`），不要填写占位符：

```bash
read -r -p '已发布稳定版本号 X.Y.Z: ' YMREADER_VERSION
export YMREADER_VERSION
docker compose -f docker-compose.prod.yml pull && docker compose -f docker-compose.prod.yml up -d
```

NAS 和飞牛分别改用 `docker-compose.nas.yml`、`docker-compose.fnos.yml`，请先修改卷路径和权限。Docker 自动匹配架构。三份模板未设置版本时使用 GHCR 的 `latest`；`YMREADER_IMAGE` 可指定发布页列出的完整镜像名（优先于 `YMREADER_VERSION`）。更新时先备份，核实新版本后用原文件重新拉取并启动。

## 挂载与权限

| 本地构建和生产模板的宿主机路径 | 容器内路径 | 用途 |
|---|---|---|
| `./ymreader-storage/data` | `/data` | 数据库，勿删 |
| `./ymreader-storage/cache` | `/app/.cache` | 应用数据、缩略图和页面缓存 |
| `./ymreader-storage/comics` | `/app/comics` | 漫画 |
| `./ymreader-storage/novels` | `/app/novels` | 小说 |

容器内沿用 `/data/nowen-reader.db` 以保持兼容，宿主机目录独立。NAS 模板分别以 `/volume1/docker/ymreader` 和 `/vol1/1000/docker/ymreader` 为示例根目录，按实际授权修改。其他授权目录可分别挂载并在 Web 设置里添加容器内路径。

遇到 `permission denied`，先用 `ls -ln` 确认目录的实际 UID/GID，再在 Compose 的 `environment` 中设置 `PUID`、`PGID`。同组写入可按需设置 `UMASK=0002`。SMB/NFS 无法 `chown` 时，仅对可信目录考虑 `PERMISSION_FIX_MODE=relaxed`。

## 查看运行情况

```bash
docker ps --filter name=ymreader
docker logs -f ymreader
```
