export interface User {
  id: string;
  username: string;
  display_name: string;
  role: 'admin' | 'member';
  avatar_color: string;
  created_at: string;
}

export interface SessionInfo {
  id: string;
  device_name: string;
  created_at: string;
  last_seen_at: string;
  current: boolean;
}

export interface Invite {
  code: string;
  role: 'admin' | 'member';
  created_by: string;
  created_at: string;
  expires_at: string;
  used_by?: string;
  used_at?: string;
}

export interface ServerInfo {
  instance_name: string;
  version: string;
  protocol: string;
  setup_required: boolean;
  relay_connected: boolean;
  latest_seq: number;
}

export interface EmojiEntry {
  symbol: string;
  label: string;
}

export interface WorkspaceSpec {
  id: string;
  label: string;
  read_only?: boolean;
  auto_discovered?: boolean;
}

export interface BotSpec {
  id: string;
  name: string;
  kind: 'codex' | 'dsh' | 'antigravity' | 'builtin' | 'script';
  description?: string;
  triggers?: string[];
  requires_workspace?: boolean;
  available: boolean;
  auth_ready: boolean;
  status_note?: string;
  external_service?: string;
}

export interface NodeDevice {
  id: string;
  name: string;
  os: string;
  arch: string;
  owner_user_id: string;
  online: boolean;
  last_seen_at?: string;
  workspaces: WorkspaceSpec[];
  workspace_roots?: string[];
  bots: BotSpec[];
  created_at: string;
}

export interface GiteaConfig {
  enabled: boolean;
  url: string;
  token?: string;
  token_set?: boolean;
  owner: string;
  auto_create_repo: boolean;
  auto_sync_code: boolean;
  auto_archive: boolean;
  archive_repo: string;
}

export interface BotBinding {
  id: string;
  room_id: string;
  node_id: string;
  node_name: string;
  node_online: boolean;
  bot_id: string;
  bot_name: string;
  bot_kind: 'codex' | 'dsh' | 'antigravity' | 'builtin' | 'script';
  workspace_id?: string;
  workspace_label?: string;
  access_policy: 'owner_only' | 'all_members';
  auto_review_binding_id?: string;
  created_at: string;
}

export interface RoomMember {
  user_id: string;
  username: string;
  display_name: string;
  avatar_color: string;
  role: string;
}

export interface Room {
  id: string;
  kind: 'dm' | 'group' | 'agent';
  name: string;
  description?: string;
  created_by: string;
  created_at: string;
  last_message_at?: string;
  last_preview?: string;
  unread_count: number;
  last_read_seq: number;
  members: RoomMember[];
  bindings: BotBinding[];
}

export interface Attachment {
  id: string;
  room_id: string;
  kind: 'image' | 'diff' | 'log' | 'file';
  name: string;
  mime: string;
  size: number;
  width?: number;
  height?: number;
  sha256: string;
  created_at: string;
}

export interface ReactionSummary {
  emoji: string;
  count: number;
  mine: boolean;
}

export interface PermissionOption {
  option_id: string;
  name: string;
  kind?: string;
}

export interface PermissionRequest {
  id: string;
  attempt_id: string;
  room_id: string;
  message_id: string;
  tool_call_id?: string;
  title: string;
  tool_name?: string;
  arguments?: string;
  options: PermissionOption[];
  status: 'pending' | 'resolved' | 'cancelled';
  chosen_option_id?: string;
  resolved_by?: string;
  resolved_by_name?: string;
  resolved_at?: string;
  created_at: string;
}

export interface Message {
  id: string;
  seq: number;
  room_id: string;
  sender_type: 'user' | 'bot' | 'system';
  sender_id: string;
  sender_name: string;
  avatar_color?: string;
  kind: 'text' | 'plan' | 'delivery' | 'review' | 'permission' | 'quote' | 'image' | 'file' | 'receipt' | 'status';
  text: string;
  reply_to_id?: string;
  task_id?: string;
  attempt_id?: string;
  metadata?: Record<string, any>;
  attachments: Attachment[];
  reactions: ReactionSummary[];
  permission?: PermissionRequest;
  created_at: string;
}

export interface Attempt {
  id: string;
  task_id: string;
  room_id: string;
  stage: string;
  binding_id: string;
  node_id: string;
  node_name?: string;
  bot_id: string;
  bot_name?: string;
  bot_kind?: string;
  workspace_id?: string;
  workspace_label?: string;
  state: string;
  instruction: string;
  plan_text?: string;
  delivery_artifact_id?: string;
  result_text?: string;
  error_text?: string;
  logs?: string;
  created_at: string;
  updated_at: string;
}

export interface Task {
  id: string;
  room_id: string;
  title: string;
  created_by: string;
  source_message_id?: string;
  workflow_id: string;
  status: string;
  created_at: string;
  updated_at: string;
  attempts?: Attempt[];
}

export interface WSEvent {
  seq: number;
  type: string;
  room_id?: string;
  payload: any;
}

export interface EndpointConfig {
  lanUrl: string;
  relayUrl: string;
}

export interface OfflineOutboxItem {
  id: string;
  room_id: string;
  text: string;
  binding_id?: string;
  source_message_id?: string;
  continue_task_id?: string;
  workflow_id?: 'single' | 'implement-and-review';
  created_at: string;
}
