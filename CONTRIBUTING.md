# Contributing to Baton

感谢你关注并参与 **Baton**（[ZynexLab/Baton](https://github.com/ZynexLab/Baton)）的开源建设！

## 开发环境要求

- **Go 1.24+**（Hub / Runner / Relay，纯 Go SQLite，无需 CGO）
- **Node.js 22+**（统一 React + TypeScript 前端）
- **Rust 1.85+**（仅构建 `desktop/` Tauri v2 桌面端时需要）

## 本地开发流程

### 1. 启动前端热更新（端口 5173，自动代理 `/v1` 到 `:8870`）

```bash
cd web
npm install
npm run dev
```

### 2. 启动 Go Hub 与测试

```bash
cd backend
go test -v ./...
go run ./cmd/baton-hub serve --listen 127.0.0.1:8870
```

### 3. 构建内嵌前端的单文件二进制

```bash
cd web && npm run build:embed
cd ../backend && go build -o bin/baton-hub ./cmd/baton-hub
```

### 4. 启动本地 Runner 联调

```bash
cd backend
go run ./cmd/baton-runner doctor
go run ./cmd/baton-runner pair --hub http://127.0.0.1:8870 --code PAIR-XXXX --name "Dev Machine" --workspace demo=.
go run ./cmd/baton-runner run
```

## 编写自定义机器人插件

参考 [examples/bots/image-gen-stub/](examples/bots/image-gen-stub/) 编写 `bot.yaml`，无需修改 Go 源码即可接入任意脚本或 AI 服务。

## 提交规范

- 提交 PR 前请确保 `npm --prefix web run build` 和 `go test ./...` 全部通过。
- 涉及 `protocol/v1` 变更时，请同步更新 [protocol/v1/README.md](protocol/v1/README.md) 与 [protocol/v1/schema.json](protocol/v1/schema.json)。
