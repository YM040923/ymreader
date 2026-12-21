# YMReader 升级与回退 / Upgrade and rollback

[项目首页](../README.md) · [新安装](./INSTALL.md) · [配置](./CONFIGURATION.md) · [更新记录](../CHANGELOG.md)

## 先判断你用的是哪套服务

| 当前情况 | 怎么做 |
| --- | --- |
| 已在使用 YMReader 容器 | 保留现有 Compose 项目、端口、镜像标识、数据库文件名、挂载和子路径。先备份，再用副本试升。 |
| 已在使用飞牛原生版 | 先停止应用，备份应用数据、配置和书库。用同一应用 ID `ymreader-native`、相同架构的新版 FPK 走升级流程，不先卸载。不要把旧 Docker 版或普通容器的数据直接指给原生版。 |
| 正在使用 Nowen Reader 或其他分支 | 不要替换原镜像。使用不同的项目名、容器名、端口和数据目录，另建 YMReader 实例。需要对照时用书籍副本或独立的只读挂载，勿让两套程序同时整理原件。 |
| 只有原版阅读客户端 | 无需迁移数据库。服务器地址用 YMReader 站点加 `/upstream`；接入的是已有 YMReader 账号，不会自动导入原站数据。 |
| 无法判断来源，或者启动时提示迁移冲突 | 停止重试，保留原数据目录及日志。先核实镜像、代码版本和挂载，勿改 `_migrations`、清空表或在原库上试错。 |

名称不是可靠的判断依据。旧实例仍可能使用 `nowen-reader` 作为容器名，新的 Compose 也保留 `/data/nowen-reader.db` 作为数据库文件名。结合「设置 → 关于」、部署记录、镜像标签和实际挂载判断。

## 为什么不能直接换镜像

Nowen Reader 与 YMReader 的迁移编号有重叠。例如上游的第 53 步处理目录快照，YMReader 的第 53 步建立作品索引。只看数字会把另一套程序做过的事误当成自己的迁移。旧书目合集也不等同于当前的作品归组。

YMReader 会在建表前检查已知冲突、缺失的关键表和未转换的旧合集；发现不兼容会中止。这个检查不是数据转换器，也不能让旧程序识别新数据库。当前没有承诺无损的跨分支整站导入方式。

## 备份什么

1. 在维护窗口停止**这一套**服务，确认没有其他实例写同一个数据库。用原来的项目名、Compose 文件和环境变量。对使用仓库默认模板的新安装，可在该项目目录运行 `docker compose stop ymreader`。
2. 备份 `DATABASE_URL` 所在的完整数据库目录，包括仍存在的 SQLite 辅助文件。不要在运行中只复制主 `.db` 文件。默认 Compose 对应宿主机的 `ymreader-storage/data`。
3. 备份整个 `DATA_DIR`，默认对应 `ymreader-storage/cache`。它不只是缩略图，还可能含站点、刮削、AI 设置和个人授权信息。单独备份原始书籍、Compose 文件、环境配置、反向代理配置和当前版本的源码提交或镜像摘要。
4. 将备份保存在受限目录，核对文件大小、校验值和可读性。既不要把备份放进漫画扫描目录，也不要发到 Issues 或 GitHub。先恢复一份到**独立目录**，确认能启动再升级原实例。

个人 JSON/CSV 导出不包含整套数据库。书库快照可恢复作品归组和资料，但不会回滚阅读进度。即使预览显示文件归属变更为零，标题、封面或标签也可能被覆盖；先核对作品和字段，确认后才应用。

## 在副本上试升

- 用独立端口、项目名、数据库及配置副本，禁止副本访问外部服务。不要在试验实例里扫码、同步 115、调用 AI 或批量刮削。若挂载书籍，请保持容器内路径一致并使用只读副本，避免启动扫描误判书籍缺失。
- 迁移 64 新增 `UserChapterProgress`，用于按话保存合订本的阅读位置。原库已有的文件进度继续保留；无法从一个文件页码推算出所有曾经读过的话内位置。
- 连续启动两次，检查服务版本、书库列表、作品归属、收藏、书签和几部作品的实际续读页。选一部多话合订本，核对上一话末页和下一话首页。健康检查成功不能代替这些检查。

## 切换与回退

确认试升成功后，停止正式服务并保存一份最新停机备份。源码安装用原有 Compose 配置和选定版本源码重建；镜像安装使用已核实的版本或摘要。不要覆盖旧挂载，不要删除原镜像和备份。启动后检查 `/api/health` 和 `/upstream/api/health`，部署在子路径时带上前缀，并重复副本验收。

发现异常时，先停止新实例，把失败现场和升级后的新增记录另存。使用**旧程序、同一时间点的旧数据库及配置副本**恢复，确认挂载后再启动。回退到旧备份不会包含备份之后的阅读或编辑，不能直接覆盖还需要保留的新数据。只有在确认需要且有单独备份时才处理原件。

## English checklist

1. Identify the server from the running build and mounts, not the database filename. Never point YMReader and upstream at the same database or cache. `/upstream` is a client adapter, not an importer. Do not renumber migrations.
2. Stop the writers. Save the entire database directory, `DATA_DIR` including private settings, deployment configuration and the exact previous image or source revision. Back up book files separately. Restrict access to backups. Exports and library snapshots are not site backups.
3. Rehearse on a separate, offline copy with separate ports and read-only book copies. Migration 64 adds per-chapter progress. Restart twice and compare actual library membership, bookmarks, favorites and positions. A zero-file layout diff may still overwrite metadata.
4. Take a fresh stopped backup before switching. Keep existing paths and check both health endpoints and real reading positions after startup. To roll back, preserve any newer records first, then use the previous program with its matching database and configuration backup. Never restore over the only copy.
