# Baton

[![CI](https://github.com/ZynexLab/Baton/actions/workflows/ci.yml/badge.svg)](https://github.com/ZynexLab/Baton/actions/workflows/ci.yml)
[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](LICENSE)

**Baton（接力棒 / 指挥棒）** 是一款面向极客与小团队的开源自托管局域网 IM 与跨设备任务接力工作台。

仓库地址：https://github.com/ZynexLab/Baton

- **Apple 风格统一客户端**：一套 React + TypeScript 前端，既可通过浏览器直接访问（内置在 Hub 单二进制中），也可通过 **Tauri v2（Rust）** 打包成轻量级 macOS `.app` 与 Windows 桌面端。
- **跨设备任务与多 Agent 接力**：在 Mac 群聊中选中一条 Codex 实施方案，一键交给书房 Windows 上的 DSH 执行，收集代码改动 Diff 回传群聊，并自动触发 Antigravity 审核；支持群内实时工具授权与「接着说」续接原生会话。
- **内置极简云端中转（`baton-relay`）**：Hub 跑在家里的 Mac Docker / NAS 上，数据完全留在本地；外出时通过云服务器的 `baton-relay` + Caddy 自动 HTTPS 反向隧道无感接入，无需家里公网 IP 或端口映射。
- **语言无关的 `bot.yaml` 插件体系**：除内置的「项目助手（连通回执 / `/回图`）」「长桥行情」和三大 Agent 适配器外，任意 Python / Node / Shell 脚本（如生图服务）只需写一份极短的 `bot.yaml` 即可接入群聊。

---

## 架构总览

| 组件 | 语言 | 运行位置 | 职责 |
| :--- | :--- | :--- | :--- |
| **`baton-hub`** | Go + SQLite | Mac Docker / NAS / Windows / Linux | 账号与邀请码、私聊与项目群、图片与 Diff 附件、任务队列与状态机、内嵌 Web 前端 |
| **`baton-runner`** | Go | Windows / macOS（有项目目录与 CLI 的机器） | 主动出站连 Hub、本地工作区锁、断线结果补传、Codex / DSH / Antigravity / `bot.yaml` 执行 |
| **`baton-relay`** | Go | 公网云服务器（可选） | 轻量反向隧道中转（WebSocket + yamux），配合 Caddy 提供外网 HTTPS/WSS 入口 |
| **Baton Client** | React TS + Tauri v2 (Rust) | macOS / Windows / 浏览器 | 统一聊天界面、双地址智能切换（局域网直连优先，外网自动回退云端） |

---

## 快速部署与验收

### 1. 在 Mac Docker（或 NAS / Linux）启动 Hub

```bash
docker compose -f deploy/docker-compose.yml up -d --build
```

打开浏览器访问 `http://<你的Mac局域网IP>:8870`，按向导创建第一个管理员账号。

> 开发调试也可直接运行本机二进制：`.\backend\bin\baton-hub.exe`（默认监听 `:8870`）。

### 2. 在 Windows（或 Mac）配对并启动 Runner

先在 Baton 界面的 **「设备」→「生成设备配对码」** 获取一次性配对码，然后在目标执行机运行：

```powershell
# 1. 检查本机已发现的 CLI（Codex / DSH / Antigravity / Longbridge）
.\backend\bin\baton-runner.exe doctor

# 2. 使用配对码完成配对，并开放一个本地项目目录
.\backend\bin\baton-runner.exe pair `
  --hub "http://<Mac局域网IP>:8870" `
  --code "PAIR-XXXXXXXX" `
  --name "书房 Windows" `
  --workspace "im=个人IM:E:\Coding\IM"

# 3. 启动 Runner（主动出站连接 Hub，支持休眠重连与离线补传）
.\backend\bin\baton-runner.exe run
```

### 3. 10 秒跨设备连通性验收（「青松」回执 + `/回图`）

1. 在任意群聊顶部点 **「机器人」**，将 **「项目助手 · 书房 Windows · 个人IM」** 加入群聊。
2. 在 Mac 上发送 `@项目助手 生成回执 青松`（或点击群头快捷药丸后输入 `生成回执 青松`）。
3. Windows 会在选定目录创建 `receipts/<attempt_id>.txt`，Mac 群聊会收到带文件路径和 SHA-256 的回执卡。
4. 附带一张截图发送 `/回图`，验证图片附件上传、去重与机器人回图。

### 4. 真实多 Agent 接力（Codex → DSH → Antigravity）

1. 在项目群里分别绑定同一设备工作区的 **Codex**、**DSH** 和 **Antigravity**（绑定 DSH 时可勾选「执行完成后自动交给 Antigravity」）。
2. 点 **「关联方案」** 粘贴 `codex://threads/...`（或直接 `@Codex` 生成方案 / 粘贴方案原文）。
3. 在方案卡下方点击 **「交给 DSH · 书房 Windows」**，工具授权与进度会实时出现在群里。
4. 执行完成后点击 **「查看改动 Diff」** 审阅彩色代码差异，Antigravity 自动接手审核；点击 **「接着说」** 可继续同一原生会话。

### 5. 可选：在云服务器启用外网访问（`baton-relay`）

1. 在云服务器复制 `deploy/.env.example` 为 `deploy/.env`，填入你的域名 `BATON_DOMAIN` 和随机密钥 `BATON_RELAY_TOKEN`。
2. 在云服务器启动 Relay + Caddy（自动申请 HTTPS 证书）：
   ```bash
   docker compose -f deploy/docker-compose.relay.yml --env-file deploy/.env up -d --build
   ```
3. 在 Mac Docker 的 `deploy/.env` 中配置相同的 `BATON_RELAY_URL=wss://你的域名` 和 `BATON_RELAY_TOKEN`，重启 `baton-hub` 即可。
4. 在 Baton 客户端 **「管理」→「网络与云端中转配置」** 同时填入局域网地址和云端域名：在家自动局域网直连，出门自动无缝切云端。

---

## 自定义机器人（`bot.yaml`）

参考 [examples/bots/image-gen-stub/](examples/bots/image-gen-stub/)：在 Runner 的 `bots/` 目录（Windows 默认 `%LOCALAPPDATA%\Baton\runner\bots\`，macOS 默认 `~/.baton/runner/bots/`）新建子目录并放入 `bot.yaml` 和你的脚本，重启 Runner 即可在群里绑定。

---

## 迁移旧版 PersonalIM 数据

如果这台电脑上保留了旧版单机 `PersonalIM` 的 `messages.sqlite3`，可一键无损导入（支持幂等重跑）：

```powershell
.\backend\bin\baton-hub.exe migrate-legacy `
  --db "$env:LOCALAPPDATA\PersonalIM\messages.sqlite3" `
  --owner "<你的Baton管理员用户名>"
```

---

## 打包桌面客户端与多平台二进制

- **构建全平台 Go 二进制 + 内嵌前端**：
  - Windows：`.\scripts\build-release.ps1`
  - macOS / Linux：`./scripts/build-release.sh`
- **构建轻量桌面端（Tauri v2）**：
  - macOS（生成 `Baton.app` / `.dmg`）：`cd desktop && npm install && npm run build`
  - Windows（需安装 Visual Studio C++ Build Tools）：`cd desktop && npm install && npm run build`

---

## 仓库目录结构

- `backend/` — Go 核心工程（`cmd/baton-hub`、`cmd/baton-runner`、`cmd/baton-relay`、`internal/`）
- `web/` — Apple 风格统一前端（React + TypeScript + Vite）
- `desktop/` — Tauri v2 跨端桌面壳（Rust）
- `protocol/v1/` — 共享协议文档与 JSON Schema
- `deploy/` — Hub / Relay 的 Dockerfile、Docker Compose 与 Caddy 配置
- `examples/bots/` — 自定义 `bot.yaml` 机器人示例（生图机器人模板）
- `docs/` — 局域网自托管设计文档
- `.github/` — GitHub Actions CI、多平台 Release 自动构建与 Issue 模板

---

## 参与贡献与安全

- 开发指南与 PR 规范见 [CONTRIBUTING.md](CONTRIBUTING.md)
- 安全边界与漏洞反馈见 [SECURITY.md](SECURITY.md)
- 本项目基于 [MIT License](LICENSE) 开源
