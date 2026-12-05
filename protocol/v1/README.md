# Baton Protocol v1

`protocol/v1` defines the shared wire contract between **Baton Hub**, **Baton Runner**, **Baton Relay**, and **Baton Clients** (Web / Tauri macOS & Windows).

## Design Principles

1. **Three Stable References**: Clients never see host file paths, drive letters, or native agent session IDs.
   - `binding_id`: an authorized `(node_id, bot_id, workspace_id)` binding in a room.
   - `source_message_id`: an immutable message version (such as a Codex plan) used as task input.
   - `artifact_id`: a room-scoped, integrity-checked attachment (image, unified diff, execution log, or file).
2. **Idempotency & Cursor Sync**:
   - Messages accept `client_msg_id` (deduplicated per user).
   - Tasks accept `request_id` (deduplicated per user; identical payload returns existing task/attempt, mismatched payload returns `409 Conflict`).
   - Every committed mutation advances a monotonic `seq` cursor; clients catch up on reconnect via `GET /v1/sync?since=<seq>`.
3. **Outbound Runner & Relay**:
   - Runners connect outbound to Hub over WebSocket (`/v1/ws/runner`), requiring no inbound ports on execution machines.
   - Hub optionally connects outbound to `baton-relay` over WebSocket (`/tunnel`), enabling external HTTPS/WSS access while keeping all data on your LAN host (e.g. Mac Docker).

## HTTP API Summary (`/v1`)

| Group | Endpoints |
| :--- | :--- |
| System & Auth | `GET /v1/health`, `GET /v1/info`, `POST /v1/auth/setup`, `POST /v1/auth/login`, `POST /v1/auth/register`, `POST /v1/auth/logout`, `GET /v1/auth/me`, `GET /v1/auth/sessions`, `DELETE /v1/auth/sessions/{id}` |
| Invites & Users | `GET /v1/invites`, `POST /v1/invites`, `DELETE /v1/invites/{code}`, `GET /v1/users` |
| Rooms & Messages | `GET /v1/rooms`, `POST /v1/rooms`, `GET /v1/rooms/{id}`, `POST /v1/rooms/{id}/members`, `POST /v1/rooms/{id}/read`, `GET /v1/rooms/{id}/messages`, `POST /v1/rooms/{id}/messages`, `POST /v1/messages/{id}/reactions` |
| Attachments | `POST /v1/rooms/{id}/attachments`, `GET /v1/attachments/{id}` |
| Sync | `GET /v1/sync?since={seq}` |
| Nodes & Bindings | `POST /v1/nodes/pairing-codes`, `POST /v1/nodes/pair`, `GET /v1/nodes`, `PATCH /v1/nodes/{id}`, `DELETE /v1/nodes/{id}`, `POST /v1/nodes/{id}/codex-plans`, `POST /v1/rooms/{id}/bindings`, `DELETE /v1/rooms/{id}/bindings/{bindingId}` |
| Tasks & Permissions | `POST /v1/rooms/{id}/tasks`, `GET /v1/rooms/{id}/tasks`, `GET /v1/tasks/{id}`, `POST /v1/attempts/{id}/cancel`, `POST /v1/attempts/{id}/retry`, `POST /v1/permissions/{id}/decide` |
| Proactive Bot Messaging | `GET /v1/bot/bindings`, `POST /v1/bot/messages` (authenticated via Runner `NodeToken`; enables agents & scripts to proactively post messages and file attachments) |
| Native Web Push (VAPID) | `GET /v1/push/vapid-public-key`, `POST /v1/push/subscribe`, `DELETE /v1/push/subscribe` (pure RFC 8291 `aes128gcm` + RFC 8292 VAPID, zero third-party IM relays) |

## WebSocket Envelopes

### Client Stream (`GET /v1/ws/client?token=...`)

```json
{
  "seq": 42,
  "type": "message.created | reaction.updated | room.updated | read.updated | node.updated | attempt.updated | permission.requested | permission.resolved",
  "room_id": "room_...",
  "payload": {}
}
```

### Runner Control Stream (`GET /v1/ws/runner?token=...`)

Runner → Hub:
- `runner.hello`: registers online status, OS/arch, configured workspaces, discovered bots & login readiness.
- `attempt.ack`: confirms attempt persisted locally on Runner before launching process.
- `attempt.progress`: ordered log/status chunk (`seq`, `summary`, `chunk`).
- `attempt.permission_request`: asks room members to approve a tool call (`permission_id`, `tool_call_id`, `title`, `tool_name`, `arguments`, `options`).
- `attempt.completed`: delivers final reply text, `delivery_artifact_id` (diff), `attachments[]`, `kind`, `metadata`, `session_bound`.
- `attempt.failed` / `attempt.interrupted` / `attempt.cancelled`: terminal state with error/partial diff.
- `codex.plans_result`: returns recent completed Codex plans for a thread link.

Hub → Runner:
- `attempt.dispatch`: dispatches an attempt with `attempt_id`, `task_id`, `stage`, `bot_id`, `workspace_id`, `instruction`, `plan_text`, `delivery_artifact_url`, `images[]`, `continue_session`.
- `attempt.cancel`: cancels an active attempt.
- `permission.decision`: relays the winning user decision (`permission_id`, `option_id`).
- `codex.read_plans`: asks Runner to query local Codex App Server for a thread URI.

## Error Codes

| HTTP Status | `code` | Meaning |
| :--- | :--- | :--- |
| `400` | `invalid_request` | Malformed body or invalid field |
| `401` | `unauthorized` | Missing, expired, or revoked token |
| `403` | `forbidden` | Insufficient room, admin, or bot execution permission |
| `404` | `not_found` | Room, message, node, task, or attachment not found |
| `409` | `conflict` | Idempotency key reused with different payload, or permission already resolved |
| `413` | `payload_too_large` | Attachment exceeds size limit |
| `503` | `node_offline` | Operation requires an online Runner (e.g. reading local Codex plans) |
