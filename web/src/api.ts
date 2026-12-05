import type {
  Attachment,
  BotBinding,
  EmojiEntry,
  EndpointConfig,
  GiteaConfig,
  Invite,
  Message,
  NodeDevice,
  OfflineOutboxItem,
  PermissionRequest,
  Room,
  ServerInfo,
  SessionInfo,
  Task,
  User,
  WSEvent,
} from './types';

const TOKEN_KEY = 'baton_auth_token';
const ENDPOINT_KEY = 'baton_endpoints';
const DRAFT_PREFIX = 'baton_draft_';
const THEME_KEY = 'baton_theme';
const OUTBOX_KEY = 'baton_offline_outbox';

export function getOutbox(): OfflineOutboxItem[] {
  try {
    const raw = localStorage.getItem(OUTBOX_KEY);
    if (!raw) return [];
    const arr = JSON.parse(raw);
    return Array.isArray(arr) ? arr : [];
  } catch {
    return [];
  }
}

export function saveOutbox(items: OfflineOutboxItem[]) {
  try {
    localStorage.setItem(OUTBOX_KEY, JSON.stringify(items));
  } catch {
    // ignore
  }
}

export function getStoredToken(): string {
  return localStorage.getItem(TOKEN_KEY) || '';
}

export function setStoredToken(token: string) {
  if (token) {
    localStorage.setItem(TOKEN_KEY, token);
  } else {
    localStorage.removeItem(TOKEN_KEY);
  }
}

export function getEndpoints(): EndpointConfig {
  try {
    const raw = localStorage.getItem(ENDPOINT_KEY);
    if (raw) {
      const parsed = JSON.parse(raw);
      return {
        lanUrl: (parsed.lanUrl || '').replace(/\/+$/, ''),
        relayUrl: (parsed.relayUrl || '').replace(/\/+$/, ''),
      };
    }
  } catch {
    // ignore
  }
  const isTauri = '__TAURI_INTERNALS__' in window;
  return {
    lanUrl: isTauri ? 'http://127.0.0.1:8870' : '',
    relayUrl: '',
  };
}

export function saveEndpoints(cfg: EndpointConfig) {
  localStorage.setItem(
    ENDPOINT_KEY,
    JSON.stringify({
      lanUrl: cfg.lanUrl.trim().replace(/\/+$/, ''),
      relayUrl: cfg.relayUrl.trim().replace(/\/+$/, ''),
    }),
  );
}

export function getDraft(roomId: string): string {
  return localStorage.getItem(DRAFT_PREFIX + roomId) || '';
}

export function saveDraft(roomId: string, text: string) {
  if (text) {
    localStorage.setItem(DRAFT_PREFIX + roomId, text);
  } else {
    localStorage.removeItem(DRAFT_PREFIX + roomId);
  }
}

export function getStoredTheme(): 'system' | 'light' | 'dark' {
  const v = localStorage.getItem(THEME_KEY);
  if (v === 'light' || v === 'dark') return v;
  return 'system';
}

export function saveTheme(theme: 'system' | 'light' | 'dark') {
  localStorage.setItem(THEME_KEY, theme);
}

export class BatonAPI {
  activeBase = '';
  activeRoute: 'same-origin' | 'lan' | 'relay' = 'same-origin';

  async resolveEndpoint(): Promise<{ info: ServerInfo; route: 'same-origin' | 'lan' | 'relay'; base: string }> {
    const ep = getEndpoints();
    const candidates: Array<{ base: string; route: 'same-origin' | 'lan' | 'relay' }> = [];
    if (ep.lanUrl) candidates.push({ base: ep.lanUrl, route: 'lan' });
    if (ep.relayUrl) candidates.push({ base: ep.relayUrl, route: 'relay' });
    if (candidates.length === 0) {
      candidates.push({ base: '', route: 'same-origin' });
    } else if (!('__TAURI_INTERNALS__' in window)) {
      candidates.push({ base: '', route: 'same-origin' });
    }

    let lastErr: Error = new Error('无法连接到 Baton Hub');
    for (const cand of candidates) {
      try {
        const ctrl = new AbortController();
        const timer = setTimeout(() => ctrl.abort(), 3500);
        const resp = await fetch(`${cand.base}/v1/info`, { signal: ctrl.signal });
        clearTimeout(timer);
        if (!resp.ok) throw new Error(`HTTP ${resp.status}`);
        const info = (await resp.json()) as ServerInfo;
        this.activeBase = cand.base;
        this.activeRoute = cand.route;
        return { info, route: cand.route, base: cand.base };
      } catch (e: any) {
        lastErr = e instanceof Error ? e : new Error(String(e));
      }
    }
    throw lastErr;
  }

  private async request<T>(path: string, init: RequestInit = {}): Promise<T> {
    const token = getStoredToken();
    const headers = new Headers(init.headers);
    if (token) headers.set('Authorization', `Bearer ${token}`);
    if (init.body && !(init.body instanceof FormData) && !headers.has('Content-Type')) {
      headers.set('Content-Type', 'application/json');
    }
    const resp = await fetch(`${this.activeBase}${path}`, { ...init, headers });
    if (!resp.ok) {
      let msg = `请求失败 (${resp.status})`;
      try {
        const data = await resp.json();
        if (data?.message) msg = data.message;
      } catch {
        // ignore
      }
      const err: any = new Error(msg);
      err.status = resp.status;
      throw err;
    }
    return (await resp.json()) as T;
  }

  attachmentUrl(id: string, download = false): string {
    const token = encodeURIComponent(getStoredToken());
    const dl = download ? '&download=1' : '';
    return `${this.activeBase}/v1/attachments/${id}?token=${token}${dl}`;
  }

  wsUrl(): string {
    const token = encodeURIComponent(getStoredToken());
    let base = this.activeBase;
    if (!base) {
      base = window.location.origin;
    }
    const wsBase = base.replace(/^https:/, 'wss:').replace(/^http:/, 'ws:');
    return `${wsBase}/v1/ws/client?token=${token}`;
  }

  // Auth
  setupAdmin(username: string, displayName: string, password: string, deviceName: string) {
    return this.request<{ user: User; token: string; session_id: string }>('/v1/auth/setup', {
      method: 'POST',
      body: JSON.stringify({ username, display_name: displayName, password, device_name: deviceName }),
    });
  }

  login(username: string, password: string, deviceName: string) {
    return this.request<{ user: User; token: string; session_id: string }>('/v1/auth/login', {
      method: 'POST',
      body: JSON.stringify({ username, password, device_name: deviceName }),
    });
  }

  register(inviteCode: string, username: string, displayName: string, password: string, deviceName: string) {
    return this.request<{ user: User; token: string; session_id: string }>('/v1/auth/register', {
      method: 'POST',
      body: JSON.stringify({
        invite_code: inviteCode,
        username,
        display_name: displayName,
        password,
        device_name: deviceName,
      }),
    });
  }

  me() {
    return this.request<{ user: User; session_id: string; latest_seq: number }>('/v1/auth/me');
  }

  listSessions() {
    return this.request<{ sessions: SessionInfo[] }>('/v1/auth/sessions');
  }

  revokeSession(id: string) {
    return this.request<{ ok: boolean }>(`/v1/auth/sessions/${id}`, { method: 'DELETE' });
  }

  listEmojis() {
    return this.request<{ emojis: EmojiEntry[] }>('/v1/emojis');
  }

  listUsers() {
    return this.request<{ users: User[] }>('/v1/users');
  }

  listInvites() {
    return this.request<{ invites: Invite[] }>('/v1/invites');
  }

  createInvite(role: 'admin' | 'member', ttlHours = 72) {
    return this.request<Invite>('/v1/invites', {
      method: 'POST',
      body: JSON.stringify({ role, ttl_hours: ttlHours }),
    });
  }

  deleteInvite(code: string) {
    return this.request<{ ok: boolean }>(`/v1/invites/${code}`, { method: 'DELETE' });
  }

  // Rooms & Messages
  listRooms() {
    return this.request<{ rooms: Room[] }>('/v1/rooms');
  }

  createRoom(
    kind: 'dm' | 'group' | 'agent',
    name: string,
    description: string,
    memberIds: string[],
    binding?: { node_id: string; bot_id: string; workspace_id?: string; access_policy?: 'owner_only' | 'all_members' },
  ) {
    return this.request<Room>('/v1/rooms', {
      method: 'POST',
      body: JSON.stringify({ kind, name, description, member_ids: memberIds, binding }),
    });
  }

  addRoomMember(roomId: string, userId: string) {
    return this.request<Room>(`/v1/rooms/${roomId}/members`, {
      method: 'POST',
      body: JSON.stringify({ user_id: userId }),
    });
  }

  markRead(roomId: string, seq?: number) {
    return this.request<{ ok: boolean }>(`/v1/rooms/${roomId}/read`, {
      method: 'POST',
      body: JSON.stringify({ seq: seq || 0 }),
    });
  }

  listMessages(roomId: string, before?: number) {
    const q = before ? `?before=${before}&limit=60` : '?limit=80';
    return this.request<{ messages: Message[] }>(`/v1/rooms/${roomId}/messages${q}`);
  }

  postMessage(
    roomId: string,
    payload: {
      client_msg_id?: string;
      kind?: string;
      text: string;
      reply_to_id?: string;
      attachment_ids?: string[];
      metadata?: Record<string, any>;
    },
  ) {
    return this.request<Message>(`/v1/rooms/${roomId}/messages`, {
      method: 'POST',
      body: JSON.stringify(payload),
    });
  }

  toggleReaction(messageId: string, emoji: string, present: boolean) {
    return this.request<Message>(`/v1/messages/${messageId}/reactions`, {
      method: 'POST',
      body: JSON.stringify({ emoji, present }),
    });
  }

  uploadAttachment(roomId: string, file: File, kind?: string) {
    const fd = new FormData();
    fd.append('file', file);
    const resolvedKind =
      kind && kind !== 'auto'
        ? kind
        : file.type.startsWith('image/')
          ? 'image'
          : file.name.toLowerCase().endsWith('.diff')
            ? 'diff'
            : 'file';
    fd.append('kind', resolvedKind);
    return this.request<Attachment>(`/v1/rooms/${roomId}/attachments`, {
      method: 'POST',
      body: fd,
    });
  }

  async fetchAttachmentText(id: string): Promise<string> {
    const resp = await fetch(this.attachmentUrl(id));
    if (!resp.ok) throw new Error(`读取附件失败 (${resp.status})`);
    return resp.text();
  }

  sync(since: number) {
    return this.request<{ events: WSEvent[]; next_seq: number }>(`/v1/sync?since=${since}`);
  }

  // Nodes, Bindings & Orchestration
  listNodes() {
    return this.request<{ nodes: NodeDevice[] }>('/v1/nodes');
  }

  createPairingCode(ttlMinutes = 30) {
    return this.request<{ code: string; expires_at: string }>('/v1/nodes/pairing-codes', {
      method: 'POST',
      body: JSON.stringify({ ttl_minutes: ttlMinutes }),
    });
  }

  renameNode(nodeId: string, name: string) {
    return this.request<NodeDevice>(`/v1/nodes/${nodeId}`, {
      method: 'PATCH',
      body: JSON.stringify({ name }),
    });
  }

  revokeNode(nodeId: string) {
    return this.request<{ ok: boolean }>(`/v1/nodes/${nodeId}`, { method: 'DELETE' });
  }

  updateNodeWorkspaces(
    nodeId: string,
    payload: {
      action: 'add' | 'remove' | 'add_root' | 'remove_root' | 'refresh';
      id?: string;
      label?: string;
      path?: string;
      read_only?: boolean;
    },
  ) {
    return this.request<NodeDevice>(`/v1/nodes/${nodeId}/workspaces`, {
      method: 'POST',
      body: JSON.stringify(payload),
    });
  }

  getGiteaConfig() {
    return this.request<GiteaConfig>('/v1/gitea/config');
  }

  saveGiteaConfig(cfg: Partial<GiteaConfig>) {
    return this.request<GiteaConfig>('/v1/gitea/config', {
      method: 'PUT',
      body: JSON.stringify(cfg),
    });
  }

  testGiteaConfig(cfg?: { url?: string; token?: string; owner?: string; archive_repo?: string }) {
    return this.request<{ ok: boolean; username: string; owner: string; url: string; archive_url?: string }>(
      '/v1/gitea/test',
      {
        method: 'POST',
        body: JSON.stringify(cfg || {}),
      },
    );
  }

  syncGiteaToNode(payload: {
    room_id?: string;
    node_id: string;
    workspace_id?: string;
    repo_name: string;
    branch: string;
  }) {
    return this.request<{ workspace_id?: string; branch?: string; commit?: string; summary?: string }>(
      '/v1/gitea/sync-to-node',
      {
        method: 'POST',
        body: JSON.stringify(payload),
      },
    );
  }

  readCodexPlans(nodeId: string, link: string, cursor = '') {
    return this.request<{ thread: string; workspace: string; items: Array<{ id: string; text: string }>; cursor?: string }>(
      `/v1/nodes/${nodeId}/codex-plans`,
      {
        method: 'POST',
        body: JSON.stringify({ link, cursor }),
      },
    );
  }

  createBinding(
    roomId: string,
    payload: {
      node_id: string;
      bot_id: string;
      workspace_id?: string;
      access_policy?: 'owner_only' | 'all_members';
      auto_review_binding_id?: string;
    },
  ) {
    return this.request<BotBinding>(`/v1/rooms/${roomId}/bindings`, {
      method: 'POST',
      body: JSON.stringify(payload),
    });
  }

  deleteBinding(roomId: string, bindingId: string) {
    return this.request<{ ok: boolean }>(`/v1/rooms/${roomId}/bindings/${bindingId}`, { method: 'DELETE' });
  }

  createTask(
    roomId: string,
    payload: {
      request_id: string;
      binding_id: string;
      source_message_id?: string;
      continue_task_id?: string;
      instruction: string;
      workflow_id?: 'single' | 'implement-and-review';
      attachment_ids?: string[];
    },
  ) {
    return this.request<{ task: Task; attempt: any }>(`/v1/rooms/${roomId}/tasks`, {
      method: 'POST',
      body: JSON.stringify(payload),
    });
  }

  listRoomTasks(roomId: string) {
    return this.request<{ tasks: Task[] }>(`/v1/rooms/${roomId}/tasks`);
  }

  getTask(taskId: string) {
    return this.request<Task>(`/v1/tasks/${taskId}`);
  }

  getVapidPublicKey() {
    return this.request<{ public_key: string; enabled: boolean }>('/v1/push/vapid-public-key');
  }

  subscribePush(payload: { endpoint: string; device_name: string; keys: { p256dh: string; auth: string } }) {
    return this.request<{ ok: boolean }>('/v1/push/subscribe', {
      method: 'POST',
      body: JSON.stringify(payload),
    });
  }

  unsubscribePush(endpoint: string) {
    return this.request<{ ok: boolean }>('/v1/push/subscribe', {
      method: 'DELETE',
      body: JSON.stringify({ endpoint }),
    });
  }

  cancelAttempt(attemptId: string) {
    return this.request<{ ok: boolean }>(`/v1/attempts/${attemptId}/cancel`, { method: 'POST' });
  }

  retryAttempt(attemptId: string) {
    return this.request<any>(`/v1/attempts/${attemptId}/retry`, { method: 'POST' });
  }

  decidePermission(permId: string, optionId: string) {
    return this.request<PermissionRequest>(`/v1/permissions/${permId}/decide`, {
      method: 'POST',
      body: JSON.stringify({ option_id: optionId }),
    });
  }
}

export const api = new BatonAPI();
