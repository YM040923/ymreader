# YMReader / NowenReader · 项目演变与接手指南

想继续开发作品书库、OPDS 连读、Komga 兼容或折角 Android 客户端，请先切到 [sync/upstream-deploy](https://github.com/YM040923/ymreader/tree/sync/upstream-deploy)。默认的 main 不是这条线。

**接手分支**：[`sync/upstream-deploy`](https://github.com/YM040923/ymreader/tree/sync/upstream-deploy) · [核对时的文件树 `4109de35`](https://github.com/YM040923/ymreader/tree/4109de352dc6454a5a6171652b2b8b556a68d303)

上游：[cropflre/nowen-reader](https://github.com/cropflre/nowen-reader)。以下区分继承能力和本分支的维护记录，原许可及署名见仓库。

## 为什么这样做

同一部作品可能由多个文件或章节组成。这里要解决的是：书架显示一部作品时，第三方读者怎样按卷浏览、连续翻页，并把页码对应回正确的章节。先分清作品（Work）、章节或分卷（Unit）和底层文件，再讨论协议。

## 关键变化

日期按 Git 记录的 UTC 提交日排列；分支并行时，以对应提交和文件树为准。

### 2026-07-31

- **阅读基础** · [`55f2dcf`](https://github.com/YM040923/ymreader/commit/55f2dcf1cd436945d327e755607a72c5a6066047)  
  已有 OPDS-PSE 的逐页阅读能力。这个基础来自项目既有历史，不能把完整协议都算作后续改版新增。

### 2026-08-06

- **从文件到作品** · [`070e75c`](https://github.com/YM040923/ymreader/commit/070e75cb796de45dfa0bc28cb73569b71add910d)  
  加入虚拟分卷与连续出版物。目录里看见的条目不再总与单个源文件一一对应。

### 2026-11-01

- **跨卷逐页阅读** · [`8e83bc5`](https://github.com/YM040923/ymreader/commit/8e83bc537e918b7e5292b633771cf5a8d78ffbfe)  
  把多分卷作品的连续阅读落实到 PSE，不要求读者每次手动换卷。
- **连续归档与整理** · [`2af9713`](https://github.com/YM040923/ymreader/commit/2af97135b59c4f9575edc03ff62108c49fa713f0)  
  连读之外增加连续 CBZ、元数据继承和撤销，整理书库时要同时验证目录和真实文件。

### 2026-11-07

- **增加 Komga 兼容接口** · [`1f10dd7`](https://github.com/YM040923/ymreader/commit/1f10dd70d174e708dea9ac336473510ac834e377)  
  为使用 Komga 客户端的读者提供库、系列、书籍、分页图、下载和阅读进度接口。兼容的是已实现的接口集合，并非完整 Komga 服务。
- **原生源走独立接口** · [`e6fbcd9`](https://github.com/YM040923/ymreader/commit/e6fbcd97105eb4fc418b6ae4d3d252ab48d457e8)  
  加入 Mihon 机制的折角源，直接理解作品与分卷。它不是 Komga 的别名，也不是独立阅读器。
- **第二个客户端接入后端** · [`4ff969a`](https://github.com/YM040923/ymreader/commit/4ff969ac973f84b784ed533c6bb9ba42c399965f)  
  折角 Next 接入服务器并整合功能页；后来调整书架和详情布局，保留与原版并存的产品身份。
- **确定 Next 的视觉路线** · [`f042daa`](https://github.com/YM040923/ymreader/commit/f042daa52e20e43347ac3e8ffa599aa8f4ab7b95)  
  参考 Fushi 的暖色书架和详情头部，部分设计与组件的来源见该模块的第三方说明。

### 2026-11-27

- **保留后续界面修改** · [`4c59aa2`](https://github.com/YM040923/ymreader/commit/4c59aa26c0314d9d840a93e834dbec06e9d6ffb2)  
  补入书架与详情的后续更新。旧安装包的构建时间不一定等于这次源码提交时间。

### 2026-12-13

- **多根目录扫描保护** · [`4109de3`](https://github.com/YM040923/ymreader/commit/4109de352dc6454a5a6171652b2b8b556a68d303)  
  扫描不完整时保留 NAS 书籍。单个目录暂时不可读，不等于所有缺席文件都已被删除。

## 先选对 Android 工程

| 听到的名称 | 代码入口 | 快照中的含义 |
|---|---|---|
| 折角、原版、Nowen Reader | `flutter_app/` | Flutter 客户端，清单版本 `1.5.13+10013`。 |
| 折角 Next、仿 Fushi 版 | `zhejiao_app/` | 另一套 Flutter 应用，清单版本 `0.2.3+6`。改书架、详情和应用外壳先看这里。 |
| 折角漫画源、Fushi / Mihon 源 | `fushi-source/nowen/` | 阅读器加载的扩展，通过原生接口取作品、分卷和图页；不是另一套完整客户端。 |

`main` 下也有 `flutter_app`，但这不代表两条分支的客户端版本相同。上述版本来自源码清单，不构成公开安装包或签名承诺。

## 判断故障属于哪里

- 单卷能读、跨卷错页：先核对 Unit 的起始页和连续阅读的页码换算，再查图片返回。不要直接改动源压缩包。
- 只有外部客户端异常：先分清它走 OPDS、Komga 还是原生扩展，分别看路由与返回字段。Komga 的集合接口保留空结果，不意味着另有完整集合模型。
- 服务端已兼容而客户端没有入口：先核对实际安装的是哪一版，再对齐客户端和服务器提交。不要把服务端提交当作两套应用已经重新打包。

## 从哪里读起

以下链接固定到核对时的版本。开始修改前请比较接手分支的后续变化。

- [`internal/handler/routes_komga.go`](https://github.com/YM040923/ymreader/blob/4109de352dc6454a5a6171652b2b8b556a68d303/internal/handler/routes_komga.go)
- [`internal/handler/komga_handler_test.go`](https://github.com/YM040923/ymreader/blob/4109de352dc6454a5a6171652b2b8b556a68d303/internal/handler/komga_handler_test.go)
- [`internal/handler/routes_metadata.go`](https://github.com/YM040923/ymreader/blob/4109de352dc6454a5a6171652b2b8b556a68d303/internal/handler/routes_metadata.go)
- [`internal/service/opds_pse.go`](https://github.com/YM040923/ymreader/blob/4109de352dc6454a5a6171652b2b8b556a68d303/internal/service/opds_pse.go)
- [`internal/handler/opds_work_handler_test.go`](https://github.com/YM040923/ymreader/blob/4109de352dc6454a5a6171652b2b8b556a68d303/internal/handler/opds_work_handler_test.go)
- [`flutter_app`](https://github.com/YM040923/ymreader/tree/4109de352dc6454a5a6171652b2b8b556a68d303/flutter_app)
- [`zhejiao_app`](https://github.com/YM040923/ymreader/tree/4109de352dc6454a5a6171652b2b8b556a68d303/zhejiao_app)
- [`zhejiao_app/THIRD_PARTY_NOTICES.md`](https://github.com/YM040923/ymreader/blob/4109de352dc6454a5a6171652b2b8b556a68d303/zhejiao_app/THIRD_PARTY_NOTICES.md)
- [`fushi-source/README.md`](https://github.com/YM040923/ymreader/blob/4109de352dc6454a5a6171652b2b8b556a68d303/fushi-source/README.md)

## 下一次怎样验证

用一部两卷、每卷页数不同的样书。分别从 OPDS 单卷、PSE 连读和 Komga 进入，核对卷末到下卷首页、封面、页数、退出重进的进度。把拉取图片与主动写进度分开验证。再用临时书库模拟一处根目录不可用，其他书目不能被误清。

记录整理于 2026-12-14。本页描述版本证据和建议验证方法，不代表重新构建、部署或验收。
