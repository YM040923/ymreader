# 参与 YMReader / Contributing

欢迎提交问题、文档勘误、翻译、测试和代码。中文、英文都可以。请在 [YMReader](https://github.com/YM040923/ymreader) 讨论本分支的变化，不要让 Nowen Reader 的维护者替本分支排查问题。

## 先把问题说清楚

1. 搜索[已有问题](https://github.com/YM040923/ymreader/issues)。发现相同现象时，补充版本和最短复现步骤即可。新问题请选[错误报告或功能建议](https://github.com/YM040923/ymreader/issues/new/choose)。涉及隐私或安全时请先看[安全报告](./SECURITY.md)。
2. 写明服务端版本或提交、客户端版本、部署方式、书库类型和接入方式。区分首次打开、缓存命中、跨话阅读和断网恢复。不要贴整份日志、登录信息、账号、真实目录、云盘分享或未授权的漫画页面。
3. 尽量用自己制作的空白测试页复现。例如一个压缩包放入 `第01话/001.png`、`第01话/002.png` 和 `第02话/001.png`，说明点了哪一话、出现哪一页。对归组问题，保留会影响识别的标点、数字与层级，改掉私人名称。

涉及数据库结构、协议语义、文件删除、自动化任务或较大界面变化时，建议先用 Issue 说明目标、限制和回退方式。小错误可直接提 Pull Request。

## 提交改动

- 从本仓库 `main` 建分支，向 `main` 提交 Pull Request。`sync/upstream-deploy` 是同步参考，不用向两个分支分别提同一份修改。
- 一次解决一个问题，描述用户能观察到的变化和仍不支持的情况。避免无关格式化、构建产物、机器路径、账号数据、调试缓存及签名文件。检查 `git status` 和 `git diff --cached` 后再提交。
- 请勿重排已经发布的迁移编号。迁移需要验证新建、旧库副本升级、二次启动以及失败时数据仍可恢复。不能用原版数据库直接替换本项目数据库。
- 不在真实书库、付费服务或他人账号上跑破坏性测试。外部服务用本地样例代替；不要把模拟结果写成线上实测。

## 怎么验证

环境与启动命令见[开发指南](./docs/DEVELOPMENT.md)。按改动范围运行检查，并在 PR 中说明未运行的部分。

| 改动 | 最少要核对的内容 |
| --- | --- |
| Go 服务端 | 仓库根目录 `go test ./...`、`go vet ./...`；并发读写在支持的环境加 `go test -race ./...`。 |
| 网页 | 在 `frontend` 下运行 `npm ci`、`npm run lint`、`node --test "src/**/*.test.mts"`、`npm run build:all`。再用浏览器实点主流程、取消、空状态、重试和窄屏。 |
| 续读或客户端适配 | 测试不同页数的合订本、单文件、多账号和切换阅读器；按同一话同一页比对，不只比百分比。 |
| Android | 在对应 Flutter 工程运行 `flutter pub get`、`flutter analyze`、`flutter test`。说明设备与客户端版本，无需提供发布密钥。 |
| 文档、安装与发布 | 验证链接、默认端口、挂载和所选分支。脚本只做离线测试；不要为了验证文档发布镜像、推送标签或上传 APK。 |

## 贡献许可

只提交你有权贡献的内容。提交代码或文档表示同意按本项目的 [GPL v3](./LICENSE) 条款分发你的贡献，不要求转让版权。引入第三方代码、字体、图标或测试素材时，附上来源、版本、原作者和许可，保留原有声明，更新[第三方声明](./THIRD_PARTY_NOTICES.md)。无法确认再分发权时，请先提供链接和说明，不要上传文件。

请遵守[协作规范](./CODE_OF_CONDUCT.md)。

## English

Use [YMReader Issues](https://github.com/YM040923/ymreader/issues/new/choose) for this fork. Include server and reader versions, connection method, a small synthetic example and the expected result. Follow [security reporting](./SECURITY.md) for sensitive matters. Branch from and submit pull requests to `main`. Explain what you tested and what remains unverified. Keep real libraries, logs with personal data, credentials, generated files and signing material out of submissions. Contribute only material you may distribute under [GPL v3](./LICENSE), preserve third-party notices and follow the [community guidelines](./CODE_OF_CONDUCT.md).
