# 安全报告与数据保护 / Security policy

## 报告方式

请将 YMReader 特有的问题交给本项目维护者。普通故障可提交到 [YMReader Issues](https://github.com/YM040923/ymreader/issues)。**公开 Issue、评论和 Pull Request 不是私密渠道。**

如果发现可能影响账号、私人书库或服务数据的问题，请先查看仓库的 **Security** 页。如果有 **Report a vulnerability** 入口，使用 GitHub 的私密报告功能。若没有该入口，请只在本项目公开请求建立私下联系，标题可用「请求安全联系渠道」，不要公开细节、受影响的实例或联系方式。确认双方认可的私密渠道后再发必要信息。

请提供版本或提交、部署方式、影响范围和已做的缓解措施。只使用自己的隔离测试环境及合成数据。不要发送密码、API 密钥、Cookie、115 授权文件、签名材料、数据库、完整配置、漫画原件或未脱敏日志。误发凭据时，请先在相应服务撤销并替换，不要只删除帖子。

## 维护范围

当前以 `main` 的服务端、网页端及本仓库的客户端源码为核对基准。请说明问题出现在当前代码、历史标签还是第三方构建。没有承诺持续维护所有历史分支、为第三方构建提供修复或在固定时限内响应。需要与上游协调时由维护者处理，除非已确认原版也单独受影响。

## 部署建议

- 首次启动时在可信网络创建管理员并检查注册策略。远程访问使用 HTTPS，只有在可信反向代理之后才信任代理请求头。
- 按账号和书库授予必要权限，给不同阅读器分配独立密钥。保护数据库、`DATA_DIR` 和备份，尤其不要把它们放到公开下载目录。
- 需要在线元数据、115 或 AI 时，先核对数据去向、提供方条款和费用。升级前按[回退指南](./docs/UPGRADING.md)保存配套备份。

## English

Public issues, comments and pull requests are not private. If **Security → Report a vulnerability** is available, use it. Otherwise request a private contact channel in [YMReader Issues](https://github.com/YM040923/ymreader/issues) without disclosing the problem, instance or personal contact details. Share only the affected revision, deployment method, impact and relevant mitigations in a confirmed private channel. Never send credentials, databases, signing material or private books. Revoke exposed credentials at the issuer.

The reference for maintenance is `main`; historical branches and third-party builds have no guaranteed support window. Use HTTPS for remote access, limit account access and keep private backups before upgrades.
