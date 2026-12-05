# Baton

[![CI](https://github.com/ZynexLab/Baton/actions/workflows/ci.yml/badge.svg)](https://github.com/ZynexLab/Baton/actions/workflows/ci.yml)
[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](LICENSE)

**Baton（接力棒 / 指挥棒）** 是一款面向极客与小团队的开源自托管局域网 IM 与跨设备任务接力工作台。

仓库地址：https://github.com/ZynexLab/Baton

- **Apple 风格原生 Agent IM**：一套 React + TypeScript 前端，支持 **1v1 Agent 直聊（无需 `@`）**、项目群多 Agent 接力、**任务子线程抽屉**、流式进度折叠、**50 MiB 通用文件附件**与离线待发队列；既可通过浏览器 / **PWA（支持锁屏原生 Web Push）**访问，也可通过 **Tauri v2（Rust）** 打包成带系统托盘、原生系统通知、开机自启与本机 Runner 托管的 macOS / Windows 桌面客户端。
- **跨设备双向任务与主动汇报**：支持 Codex → DSH → Antigravity 实时授权与 Diff 接力；同时支持 **Agent / 脚本主动发消息（`POST /v1/bot/messages` + `baton-runner notify`）**，让定时任务、构建脚本和 NAS 助手主动在 Baton 里敲你。
- **多地址自动漫游 & 云端反向隧道（`baton-relay`）**：Hub 可 7×24 常驻在家里 **NAS / Linux** 上（[deploy/docker-compose.nas.yml](deploy/docker-compose.nas.yml)），客户端与 `baton-runner` 均支持**局域网直连 + 云端 Relay 自动故障切换**，外出无感漫游且数据 100% 留本地。
- **语言无关的 `bot.yaml` 插件体系**：内置「项目助手」「长桥行情」和三大 Agent 适配器，另附 [examples/bots/nas-wol/](examples/bots/nas-wol/) 局域网 Wake-on-LAN 远程唤醒插件，任意脚本只需极短 `bot.yaml` 即可接入并支持图片与通用文件回传。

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

### 1. 在 NAS / Mac Docker 启动 Hub

- **NAS 极速模式（使用预编译静态二进制，无需在 NAS 现场编译）**：参见 [deploy/docker-compose.nas.yml](deploy/docker-compose.nas.yml) 与在线热备脚本 [scripts/backup-hub-sqlite.sh](scripts/backup-hub-sqlite.sh)。
- **源码构建模式**：
  ```bash
  docker compose -f deploy/docker-compose.yml up -d --build
  ```

打开浏览器访问 `http://<你的NAS或Mac局域网IP>:8870`，按向导创建第一个管理员账号。

> 开发调试也可直接运行本机二进制：`.\backend\bin\baton-hub.exe`（默认监听 `:8870`）。

### 2. 在 Windows / Mac / NAS 配对并启动 Runner（支持双地址漫游 & 主动汇报）

先在 Baton 界面的 **「设备」→「生成设备配对码」** 获取一次性配对码，然后在目标执行机运行：

```powershell
# 1. 检查本机已发现的 CLI（Codex / DSH / Antigravity / Longbridge）
.\backend\bin\baton-runner.exe doctor

# 2. 使用配对码完成配对（支持多个 --hub：在家直连 NAS，外出自动切云端 Relay）
.\backend\bin\baton-runner.exe pair `
  --hub "http://<NAS局域网IP>:8870" `
  --hub "https://<你的云端域名>" `
  --code "PAIR-XXXXXXXX" `
  --name "书房 Windows" `
  --workspace "im=个人IM:E:\Coding\IM"

# 3. 启动 Runner（支持 WS 心跳自愈、休眠重连与离线补传；也可在 Tauri 桌面端一键托管启停）
.\backend\bin\baton-runner.exe run

# 4. 任意脚本 / CI 主动向 Baton 会话发消息与文件附件
.\backend\bin\baton-runner.exe notify --list
.\backend\bin\baton-runner.exe notify --room room_xxx --file .\build.log "构建已完成，请查收日志"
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
