# Security Policy

## 安全边界说明

- **账号与会话**：所有用户密码使用 bcrypt 存储，设备会话支持单独下线撤销。
- **房间与附件隔离**：图片、Unified Diff 与日志附件严格按房间成员身份校验访问权限。
- **Runner 最小权限**：Runner 以本机普通用户权限主动出站连接 Hub，仅暴露设备主人显式配置的 `workspaces` 目录，执行 Diff 快照会自动跳过 `.env*`、`.key`、`.pem`、`credentials.json` 等私密文件。
- **公网中转**：通过 `baton-relay` 暴露外网入口时，请务必配合 Caddy / Nginx 启用 HTTPS/WSS，并使用高强度随机 `BATON_RELAY_TOKEN`。

## 报告安全漏洞

如发现权限绕过、凭据泄露或命令注入等安全问题，请勿直接公开提交 Issue，请通过 GitHub Security Advisory（`https://github.com/ZynexLab/Baton/security/advisories/new`）私密上报，我们会在确认后尽快修复并致谢。
