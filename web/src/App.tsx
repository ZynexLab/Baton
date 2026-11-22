import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  Activity,
  Bot,
  Cpu,
  Image as ImageIcon,
  Link2,
  Menu,
  MessageSquare,
  Plus,
  Search,
  SendHorizontal,
  Settings,
  Smile,
  X,
} from 'lucide-react';
import {
  api,
  getDraft,
  getStoredTheme,
  getStoredToken,
  saveDraft,
  saveTheme,
  setStoredToken,
} from './api';
import { AdminView } from './components/AdminView';
import { AuthScreen } from './components/AuthScreen';
import { DevicesView } from './components/DevicesView';
import { DiffDrawer } from './components/DiffDrawer';
import { MessageCard } from './components/MessageCard';
import { BindBotModal, CodexImportModal, ImageLightbox, NewRoomModal, TasksDrawer } from './components/Modals';
import type {
  BotBinding,
  EmojiEntry,
  Message,
  NodeDevice,
  Room,
  ServerInfo,
  User,
  WSEvent,
} from './types';

interface PendingTarget {
  binding: BotBinding;
  sourceMessage?: Message;
  continueTaskId?: string;
  autoReview?: boolean;
}

interface PendingUpload {
  id: string;
  file: File;
  preview: string;
}

function makeUUID(): string {
  if (typeof crypto !== 'undefined' && crypto.randomUUID) return crypto.randomUUID();
  return 'id-' + Math.random().toString(36).slice(2) + Date.now().toString(36);
}

export const App: React.FC = () => {
  const [theme, setTheme] = useState<'system' | 'light' | 'dark'>(getStoredTheme);
  const [serverInfo, setServerInfo] = useState<ServerInfo | null>(null);
  const [routeKind, setRouteKind] = useState<'same-origin' | 'lan' | 'relay'>('same-origin');
  const [connectError, setConnectError] = useState('');
  const [wsConnected, setWsConnected] = useState(false);

  const [user, setUser] = useState<User | null>(null);
  const [authReady, setAuthReady] = useState(false);

  const [tab, setTab] = useState<'chats' | 'devices' | 'admin'>('chats');
  const [sidebarOpen, setSidebarOpen] = useState(false);
  const [search, setSearch] = useState('');

  const [rooms, setRooms] = useState<Room[]>([]);
  const [nodes, setNodes] = useState<NodeDevice[]>([]);
  const [users, setUsers] = useState<User[]>([]);
  const [emojis, setEmojis] = useState<EmojiEntry[]>([]);
  const [activeRoomId, setActiveRoomId] = useState<string>('');
  const [messagesByRoom, setMessagesByRoom] = useState<Record<string, Message[]>>({});
  const [activeAttempts, setActiveAttempts] = useState<Record<string, any>>({});

  // Composer state
  const [draft, setDraft] = useState('');
  const [target, setTarget] = useState<PendingTarget | null>(null);
  const [uploads, setUploads] = useState<PendingUpload[]>([]);
  const [composerEmojiOpen, setComposerEmojiOpen] = useState(false);
  const [mentionQuery, setMentionQuery] = useState<string | null>(null);
  const [mentionIndex, setMentionIndex] = useState(0);
  const [sending, setSending] = useState(false);

  // Modals & Drawers
  const [newRoomOpen, setNewRoomOpen] = useState(false);
  const [bindBotOpen, setBindBotOpen] = useState(false);
  const [codexOpen, setCodexOpen] = useState(false);
  const [tasksOpen, setTasksOpen] = useState(false);
  const [diffViewer, setDiffViewer] = useState<{ id: string; title: string } | null>(null);
  const [lightbox, setLightbox] = useState<{ url: string; name: string } | null>(null);

  const lastSeqRef = useRef<number>(0);
  const messagesEndRef = useRef<HTMLDivElement | null>(null);
  const fileInputRef = useRef<HTMLInputElement | null>(null);
  const textareaRef = useRef<HTMLTextAreaElement | null>(null);

  // Apply theme
  useEffect(() => {
    const apply = () => {
      const dark =
        theme === 'dark' || (theme === 'system' && window.matchMedia('(prefers-color-scheme: dark)').matches);
      document.documentElement.setAttribute('data-theme', dark ? 'dark' : 'light');
    };
    apply();
    saveTheme(theme);
    const mq = window.matchMedia('(prefers-color-scheme: dark)');
    mq.addEventListener('change', apply);
    return () => mq.removeEventListener('change', apply);
  }, [theme]);

  const refreshRoomsAndNodes = useCallback(async () => {
    try {
      const [rRes, nRes, uRes] = await Promise.all([api.listRooms(), api.listNodes(), api.listUsers()]);
      setRooms(rRes.rooms || []);
      setNodes(nRes.nodes || []);
      setUsers(uRes.users || []);
      if (rRes.rooms?.length && !activeRoomId) {
        setActiveRoomId(rRes.rooms[0].id);
      }
    } catch {
      // ignore
    }
  }, [activeRoomId]);

  const initConnection = useCallback(async () => {
    setConnectError('');
    try {
      const { info, route } = await api.resolveEndpoint();
      setServerInfo(info);
      setRouteKind(route);
      lastSeqRef.current = info.latest_seq || 0;

      if (getStoredToken()) {
        try {
          const me = await api.me();
          setUser(me.user);
          lastSeqRef.current = me.latest_seq || lastSeqRef.current;
          const [eRes, rRes, nRes, uRes] = await Promise.all([
            api.listEmojis(),
            api.listRooms(),
            api.listNodes(),
            api.listUsers(),
          ]);
          setEmojis(eRes.emojis || []);
          setRooms(rRes.rooms || []);
          setNodes(nRes.nodes || []);
          setUsers(uRes.users || []);
          if (rRes.rooms?.length) {
            setActiveRoomId((prev) => prev || rRes.rooms[0].id);
          }
        } catch {
          setStoredToken('');
          setUser(null);
        }
      }
    } catch (err: any) {
      setConnectError(err.message || '无法连接 Baton Hub，请检查局域网地址或云端中转地址');
    } finally {
      setAuthReady(true);
    }
  }, []);

  useEffect(() => {
    initConnection();
  }, [initConnection]);

  // Load messages when active room changes
  const activeRoom = useMemo(() => rooms.find((r) => r.id === activeRoomId) || null, [rooms, activeRoomId]);

  useEffect(() => {
    if (!user || !activeRoomId) return;
    setDraft(getDraft(activeRoomId));
    setTarget(null);
    setUploads([]);
    api
      .listMessages(activeRoomId)
      .then((res) => {
        const list = res.messages || [];
        setMessagesByRoom((prev) => ({ ...prev, [activeRoomId]: list }));
        const maxSeq = list.length ? list[list.length - 1].seq : 0;
        if (maxSeq > 0) {
          api.markRead(activeRoomId, maxSeq).catch(() => {});
          setRooms((prev) => prev.map((r) => (r.id === activeRoomId ? { ...r, unread_count: 0 } : r)));
        }
      })
      .catch(() => {});
  }, [user, activeRoomId]);

  // Auto-scroll to bottom on new messages in active room
  const activeMessages = messagesByRoom[activeRoomId] || [];
  useEffect(() => {
    messagesEndRef.current?.scrollIntoView({ behavior: 'smooth' });
  }, [activeMessages.length, activeRoomId]);

  // Handle incoming WS / Sync event
  const handleEvent = useCallback(
    (ev: WSEvent) => {
      if (ev.seq && ev.seq > lastSeqRef.current) {
        lastSeqRef.current = ev.seq;
      }
      switch (ev.type) {
        case 'message.created': {
          const msg = ev.payload as Message;
          if (!msg?.id || !msg?.room_id) return;
          setMessagesByRoom((prev) => {
            const existing = prev[msg.room_id] || [];
            if (existing.some((m) => m.id === msg.id)) return prev;
            return { ...prev, [msg.room_id]: [...existing, msg] };
          });
          setRooms((prev) =>
            prev.map((r) => {
              if (r.id !== msg.room_id) return r;
              const isViewing = r.id === activeRoomId && tab === 'chats';
              if (isViewing) {
                api.markRead(r.id, msg.seq).catch(() => {});
              }
              return {
                ...r,
                last_preview: msg.text.slice(0, 64),
                last_message_at: msg.created_at,
                unread_count: isViewing || msg.sender_id === user?.id ? 0 : r.unread_count + 1,
              };
            }),
          );
          break;
        }
        case 'reaction.updated': {
          const { message_id, room_id, emoji, present, user_id } = ev.payload || {};
          if (!message_id || !room_id) return;
          setMessagesByRoom((prev) => {
            const list = prev[room_id];
            if (!list) return prev;
            return {
              ...prev,
              [room_id]: list.map((m) => {
                if (m.id !== message_id) return m;
                const current = [...m.reactions];
                const idx = current.findIndex((r) => r.emoji === emoji);
                const isMe = user_id === user?.id;
                if (present) {
                  if (idx >= 0) {
                    if (!(isMe && current[idx].mine)) {
                      current[idx] = {
                        ...current[idx],
                        count: current[idx].count + 1,
                        mine: current[idx].mine || isMe,
                      };
                    }
                  } else {
                    current.push({ emoji, count: 1, mine: isMe });
                  }
                } else if (idx >= 0) {
                  const nextCnt = current[idx].count - 1;
                  if (nextCnt <= 0) current.splice(idx, 1);
                  else current[idx] = { ...current[idx], count: nextCnt, mine: isMe ? false : current[idx].mine };
                }
                return { ...m, reactions: current };
              }),
            };
          });
          break;
        }
        case 'permission.resolved': {
          const perm = ev.payload;
          if (!perm?.room_id || !perm?.message_id) return;
          setMessagesByRoom((prev) => {
            const list = prev[perm.room_id];
            if (!list) return prev;
            return {
              ...prev,
              [perm.room_id]: list.map((m) => (m.id === perm.message_id ? { ...m, permission: perm } : m)),
            };
          });
          break;
        }
        case 'attempt.updated': {
          const p = ev.payload;
          if (p?.attempt_id) {
            setActiveAttempts((prev) => {
              const next = { ...prev };
              if (['completed', 'failed', 'cancelled', 'interrupted'].includes(p.state)) {
                delete next[p.attempt_id];
              } else {
                next[p.attempt_id] = p;
              }
              return next;
            });
          }
          break;
        }
        case 'node.updated':
        case 'room.updated': {
          refreshRoomsAndNodes();
          break;
        }
      }
    },
    [activeRoomId, tab, user?.id, refreshRoomsAndNodes],
  );

  // WebSocket lifecycle with cursor catch-up sync
  useEffect(() => {
    if (!user) return;
    let closed = false;
    let ws: WebSocket | null = null;
    let retryTimer: any = null;

    const connect = () => {
      if (closed) return;
      ws = new WebSocket(api.wsUrl());
      ws.onopen = async () => {
        setWsConnected(true);
        // Catch up any missed events since lastSeqRef
        if (lastSeqRef.current > 0) {
          try {
            const syncRes = await api.sync(lastSeqRef.current);
            for (const ev of syncRes.events || []) {
              handleEvent(ev);
            }
            if (syncRes.next_seq > lastSeqRef.current) {
              lastSeqRef.current = syncRes.next_seq;
            }
          } catch {
            // ignore
          }
        }
      };
      ws.onmessage = (e) => {
        try {
          const ev = JSON.parse(e.data) as WSEvent;
          handleEvent(ev);
        } catch {
          // ignore
        }
      };
      ws.onclose = () => {
        setWsConnected(false);
        if (!closed) {
          retryTimer = setTimeout(connect, 2500);
        }
      };
      ws.onerror = () => {
        ws?.close();
      };
    };

    connect();
    return () => {
      closed = true;
      clearTimeout(retryTimer);
      ws?.close();
    };
  }, [user, handleEvent]);

  const handleAuthenticated = async (u: User, token: string) => {
    setStoredToken(token);
    setUser(u);
    const [eRes, rRes, nRes, uRes] = await Promise.all([
      api.listEmojis(),
      api.listRooms(),
      api.listNodes(),
      api.listUsers(),
    ]);
    setEmojis(eRes.emojis || []);
    setRooms(rRes.rooms || []);
    setNodes(nRes.nodes || []);
    setUsers(uRes.users || []);
    if (rRes.rooms?.length) setActiveRoomId(rRes.rooms[0].id);
  };

  const handleLogout = () => {
    setStoredToken('');
    setUser(null);
    setRooms([]);
    setMessagesByRoom({});
  };

  // File / Paste / Drop image preparation
  const addImageFiles = (files: FileList | File[]) => {
    const incoming = Array.from(files).filter((f) => f.type.startsWith('image/'));
    if (!incoming.length) return;
    setUploads((prev) => {
      const roomLeft = 4 - prev.length;
      const toAdd = incoming.slice(0, roomLeft).map((file) => ({
        id: makeUUID(),
        file,
        preview: URL.createObjectURL(file),
      }));
      return [...prev, ...toAdd];
    });
  };

  // Mention detection in composer
  const mentionCandidates = useMemo(() => {
    if (mentionQuery === null || !activeRoom) return [];
    const q = mentionQuery.toLowerCase();
    return activeRoom.bindings.filter(
      (b) =>
        b.bot_name.toLowerCase().includes(q) ||
        b.bot_id.toLowerCase().includes(q) ||
        b.node_name.toLowerCase().includes(q),
    );
  }, [mentionQuery, activeRoom]);

  const handleDraftChange = (val: string) => {
    setDraft(val);
    if (activeRoomId) saveDraft(activeRoomId, val);
    const match = val.match(/(?:^|\s)@([^\s@]*)$/);
    if (match) {
      setMentionQuery(match[1]);
      setMentionIndex(0);
    } else {
      setMentionQuery(null);
    }
  };

  const selectMention = (binding: BotBinding) => {
    setTarget({
      binding,
      autoReview: Boolean(binding.auto_review_binding_id),
    });
    const cleaned = draft.replace(/(?:^|\s)@[^\s@]*$/, '').trimStart();
    setDraft(cleaned);
    if (activeRoomId) saveDraft(activeRoomId, cleaned);
    setMentionQuery(null);
    textareaRef.current?.focus();
  };

  const handleSend = async () => {
    if (!activeRoom || sending) return;
    const text = draft.trim();
    if (!text && uploads.length === 0 && !target?.sourceMessage) return;

    setSending(true);
    try {
      // Upload images first
      const attachmentIds: string[] = [];
      for (const up of uploads) {
        const att = await api.uploadAttachment(activeRoom.id, up.file, 'image');
        attachmentIds.push(att.id);
      }

      // Check if user typed explicit "@BotName ..." without picking from dropdown
      let dispatchTarget = target;
      let finalInstruction = text;
      if (!dispatchTarget && text.startsWith('@')) {
        for (const b of activeRoom.bindings) {
          if (
            text.toLowerCase().startsWith('@' + b.bot_name.toLowerCase()) ||
            text.toLowerCase().startsWith('@' + b.bot_id.toLowerCase())
          ) {
            dispatchTarget = { binding: b, autoReview: Boolean(b.auto_review_binding_id) };
            finalInstruction = text.replace(/^@\S+\s*/, '').trim();
            break;
          }
        }
      }
      // Also route `/回图` or `/quote` automatically if matching bot is bound
      if (!dispatchTarget && (text.startsWith('/回图') || text.startsWith('/quote'))) {
        const matchBot = activeRoom.bindings.find((b) =>
          text.startsWith('/回图') ? b.bot_id === 'project-helper' : b.bot_id === 'longbridge',
        );
        if (matchBot) {
          dispatchTarget = { binding: matchBot };
        }
      }

      if (dispatchTarget) {
        await api.createTask(activeRoom.id, {
          request_id: makeUUID(),
          binding_id: dispatchTarget.binding.id,
          source_message_id: dispatchTarget.sourceMessage?.id,
          continue_task_id: dispatchTarget.continueTaskId,
          instruction: finalInstruction,
          workflow_id: dispatchTarget.autoReview ? 'implement-and-review' : 'single',
          attachment_ids: attachmentIds,
        });
      } else {
        await api.postMessage(activeRoom.id, {
          client_msg_id: makeUUID(),
          text,
          attachment_ids: attachmentIds,
        });
      }

      setDraft('');
      saveDraft(activeRoom.id, '');
      setUploads([]);
      setTarget(null);
    } catch (err: any) {
      alert(err.message || '发送失败');
    } finally {
      setSending(false);
    }
  };

  if (!authReady) {
    return (
      <div className="auth-page">
        <div style={{ color: 'var(--text-secondary)' }}>正在连接 Baton…</div>
      </div>
    );
  }

  if (!user) {
    return (
      <AuthScreen
        serverInfo={serverInfo}
        connectError={connectError}
        onRetryConnect={initConnection}
        onAuthenticated={handleAuthenticated}
      />
    );
  }

  const filteredRooms = rooms.filter((r) => r.name.toLowerCase().includes(search.toLowerCase()));
  const roomRunningAttempts = Object.values(activeAttempts).filter((a) => a.room_id === activeRoomId);
  const routeLabel = routeKind === 'relay' ? '云端中转' : routeKind === 'lan' ? '局域网直连' : '已连接';

  return (
    <div className="app-shell">
      {/* Sidebar */}
      <aside className={`sidebar ${sidebarOpen ? 'open' : ''}`}>
        <div className="sidebar-top">
          <div className="brand-mark">
            <div className="brand-icon">B</div>
            <span>{serverInfo?.instance_name || 'Baton'}</span>
          </div>
          <button className="icon-btn" title="新建会话" onClick={() => setNewRoomOpen(true)}>
            <Plus size={18} />
          </button>
        </div>

        <div className="segmented">
          <button className={tab === 'chats' ? 'active' : ''} onClick={() => setTab('chats')}>
            <MessageSquare size={13} /> 会话
          </button>
          <button className={tab === 'devices' ? 'active' : ''} onClick={() => setTab('devices')}>
            <Cpu size={13} /> 设备
          </button>
          <button className={tab === 'admin' ? 'active' : ''} onClick={() => setTab('admin')}>
            <Settings size={13} /> 管理
          </button>
        </div>

        <div className="search-box">
          <Search size={14} />
          <input placeholder="搜索会话…" value={search} onChange={(e) => setSearch(e.target.value)} />
        </div>

        <div className="room-list">
          {filteredRooms.map((r) => (
            <button
              key={r.id}
              className={`room-item ${tab === 'chats' && r.id === activeRoomId ? 'active' : ''}`}
              onClick={() => {
                setActiveRoomId(r.id);
                setTab('chats');
                setSidebarOpen(false);
              }}
            >
              <div
                className={`avatar ${r.kind === 'dm' ? 'round' : ''}`}
                style={{
                  background:
                    r.kind === 'group' ? 'linear-gradient(135deg, #007AFF, #5856D6)' : '#34C759',
                }}
              >
                {r.name.slice(0, 1).toUpperCase()}
              </div>
              <div className="room-meta">
                <div className="room-title-row">
                  <span className="room-name">{r.name}</span>
                  {r.last_message_at && (
                    <span className="room-time">
                      {new Date(r.last_message_at).toLocaleTimeString('zh-CN', { hour: '2-digit', minute: '2-digit' })}
                    </span>
                  )}
                </div>
                <div className="room-preview-row">
                  <span className="room-preview">
                    {r.last_preview || (r.bindings.length ? `${r.bindings.length} 个机器人已接入` : r.description || '开始对话')}
                  </span>
                  {r.unread_count > 0 && <span className="badge">{r.unread_count}</span>}
                </div>
              </div>
            </button>
          ))}
        </div>

        <div className="sidebar-footer">
          <button className="conn-pill" onClick={() => setTab('admin')} title="点击切换局域网/云端地址">
            <span className={`dot ${wsConnected ? 'green' : 'amber'}`} />
            <span>{wsConnected ? routeLabel : '重连中…'}</span>
          </button>
          <span style={{ fontSize: 12, color: 'var(--text-secondary)', fontWeight: 500 }}>{user.display_name}</span>
        </div>
      </aside>

      {/* Main Content */}
      <main className="main-stage">
        {tab === 'devices' && <DevicesView nodes={nodes} user={user} onRefresh={refreshRoomsAndNodes} />}

        {tab === 'admin' && (
          <AdminView
            user={user}
            serverInfo={serverInfo}
            theme={theme}
            onChangeTheme={setTheme}
            onLogout={handleLogout}
            onReconnect={initConnection}
          />
        )}

        {tab === 'chats' && activeRoom && (
          <>
            <header className="stage-header">
              <div style={{ display: 'flex', alignItems: 'center', gap: 10, minWidth: 0 }}>
                <button className="icon-btn" onClick={() => setSidebarOpen((v) => !v)} title="切换侧栏">
                  <Menu size={18} />
                </button>
                <div className="stage-title-wrap">
                  <div className="stage-title">{activeRoom.name}</div>
                  <div className="stage-sub">
                    <span>{activeRoom.members.length} 位成员</span>
                    {activeRoom.description && <span>· {activeRoom.description}</span>}
                  </div>
                </div>
              </div>

              <div className="header-actions">
                <button className="btn btn-secondary btn-sm" onClick={() => setCodexOpen(true)}>
                  <Link2 size={13} /> 关联方案
                </button>
                <button className="btn btn-secondary btn-sm" onClick={() => setBindBotOpen(true)}>
                  <Bot size={13} /> 机器人 ({activeRoom.bindings.length})
                </button>
                <button className="btn btn-secondary btn-sm" onClick={() => setTasksOpen(true)}>
                  <Activity size={13} /> 任务
                  {roomRunningAttempts.length > 0 && <span className="badge">{roomRunningAttempts.length}</span>}
                </button>
              </div>
            </header>

            {activeRoom.bindings.length > 0 && (
              <div className="binding-strip">
                <span style={{ fontSize: 11.5, color: 'var(--text-tertiary)', flexShrink: 0 }}>点击快捷派单：</span>
                {activeRoom.bindings.map((b) => (
                  <button
                    key={b.id}
                    className="bot-chip"
                    onClick={() => {
                      setTarget({ binding: b, autoReview: Boolean(b.auto_review_binding_id) });
                      textareaRef.current?.focus();
                    }}
                  >
                    <span className={`dot ${b.node_online ? 'green' : 'amber'}`} />
                    <strong>@{b.bot_name}</strong>
                    <span style={{ color: 'var(--text-secondary)' }}>
                      {b.node_name}
                      {b.workspace_label ? ` · ${b.workspace_label}` : ''}
                    </span>
                  </button>
                ))}
              </div>
            )}

            <div
              className="message-scroll"
              onDragOver={(e) => e.preventDefault()}
              onDrop={(e) => {
                e.preventDefault();
                if (e.dataTransfer.files?.length) addImageFiles(e.dataTransfer.files);
              }}
            >
              {activeMessages.length === 0 && (
                <div style={{ margin: 'auto', textAlign: 'center', color: 'var(--text-secondary)', maxWidth: 420 }}>
                  <div style={{ fontSize: 16, fontWeight: 600, color: 'var(--text-primary)', marginBottom: 6 }}>
                    欢迎来到「{activeRoom.name}」
                  </div>
                  <div style={{ fontSize: 13 }}>
                    直接发消息、粘贴或拖入截图，或点击上方「机器人」绑定 Windows/Mac 上的项目助手、Codex、DSH、Antigravity 开始跨设备接力。
                  </div>
                </div>
              )}

              {activeMessages.map((msg) => (
                <MessageCard
                  key={msg.id}
                  msg={msg}
                  isMine={msg.sender_type === 'user' && msg.sender_id === user.id}
                  emojis={emojis}
                  bindings={activeRoom.bindings}
                  onReact={(id, emoji, present) => api.toggleReaction(id, emoji, present)}
                  onOpenImage={(url, name) => setLightbox({ url, name })}
                  onOpenDiff={(id, title) => setDiffViewer({ id, title })}
                  onHandoff={(sourceMessage, binding) => {
                    setTarget({
                      binding,
                      sourceMessage,
                      autoReview: Boolean(binding.auto_review_binding_id),
                    });
                    textareaRef.current?.focus();
                  }}
                  onContinueTask={(sourceMsg) => {
                    const b =
                      activeRoom.bindings.find((x) => x.bot_id === sourceMsg.sender_id) || activeRoom.bindings[0];
                    if (b && sourceMsg.task_id) {
                      setTarget({ binding: b, continueTaskId: sourceMsg.task_id, sourceMessage: sourceMsg });
                      textareaRef.current?.focus();
                    }
                  }}
                  onRetryAttempt={(attemptId) => api.retryAttempt(attemptId)}
                  onDecidePermission={async (permId, optionId) => {
                    await api.decidePermission(permId, optionId);
                  }}
                />
              ))}

              {roomRunningAttempts.map((a) => (
                <div
                  key={a.attempt_id}
                  style={{
                    alignSelf: 'flex-start',
                    padding: '8px 12px',
                    borderRadius: 12,
                    background: 'var(--accent-soft)',
                    color: 'var(--accent)',
                    fontSize: 12.5,
                    display: 'flex',
                    alignItems: 'center',
                    gap: 8,
                  }}
                >
                  <span className="dot green" />
                  <span>
                    <strong>{a.bot_name}</strong> ({a.node_name})：
                    {a.summary || (a.state === 'queued' ? '排队等待设备接单…' : '正在执行中…')}
                  </span>
                </div>
              ))}
              <div ref={messagesEndRef} />
            </div>

            {/* Composer */}
            <div className="composer-wrap">
              {mentionCandidates.length > 0 && (
                <div className="mention-menu">
                  {mentionCandidates.map((b, i) => (
                    <button
                      key={b.id}
                      className={`mention-item ${i === mentionIndex ? 'selected' : ''}`}
                      onClick={() => selectMention(b)}
                    >
                      <span>
                        <strong>@{b.bot_name}</strong>{' '}
                        <span style={{ fontSize: 12, color: 'var(--text-secondary)' }}>
                          {b.node_name}
                          {b.workspace_label ? ` · ${b.workspace_label}` : ''}
                        </span>
                      </span>
                      <span className={`dot ${b.node_online ? 'green' : 'amber'}`} />
                    </button>
                  ))}
                </div>
              )}

              {target && (
                <div className="handoff-banner">
                  <div style={{ minWidth: 0 }}>
                    <div style={{ fontWeight: 600, color: 'var(--accent)' }}>
                      {target.continueTaskId ? '接着说 → ' : '派单给 '}
                      {target.binding.bot_name} · {target.binding.node_name}
                      {target.binding.workspace_label ? ` · ${target.binding.workspace_label}` : ''}
                      {!target.binding.node_online && '（设备当前离线，将排队等待上线）'}
                    </div>
                    {target.sourceMessage && (
                      <div
                        style={{
                          fontSize: 12,
                          color: 'var(--text-secondary)',
                          whiteSpace: 'nowrap',
                          overflow: 'hidden',
                          textOverflow: 'ellipsis',
                        }}
                      >
                        引用：{target.sourceMessage.text.split('\n')[0]}
                      </div>
                    )}
                    {target.binding.auto_review_binding_id && (
                      <label style={{ display: 'inline-flex', alignItems: 'center', gap: 5, fontSize: 11.5, marginTop: 3 }}>
                        <input
                          type="checkbox"
                          checked={Boolean(target.autoReview)}
                          onChange={(e) => setTarget({ ...target, autoReview: e.target.checked })}
                        />
                        执行完成后自动触发审核机器人
                      </label>
                    )}
                  </div>
                  <button className="icon-btn" onClick={() => setTarget(null)}>
                    <X size={15} />
                  </button>
                </div>
              )}

              <div className="composer-box">
                {uploads.length > 0 && (
                  <div className="composer-thumbs">
                    {uploads.map((u) => (
                      <div key={u.id} className="thumb-item">
                        <img src={u.preview} alt={u.file.name} />
                        <button
                          className="thumb-remove"
                          onClick={() => setUploads((prev) => prev.filter((x) => x.id !== u.id))}
                        >
                          <X size={11} />
                        </button>
                      </div>
                    ))}
                  </div>
                )}

                <textarea
                  ref={textareaRef}
                  rows={1}
                  placeholder={
                    target
                      ? `给 ${target.binding.bot_name} 补充指令（回车发送，Shift+回车换行）…`
                      : '发消息、输入 @ 选择设备机器人，或直接粘贴截图…'
                  }
                  value={draft}
                  onChange={(e) => handleDraftChange(e.target.value)}
                  onPaste={(e) => {
                    if (e.clipboardData.files?.length) {
                      addImageFiles(e.clipboardData.files);
                    }
                  }}
                  onKeyDown={(e) => {
                    if (mentionCandidates.length > 0) {
                      if (e.key === 'ArrowDown') {
                        e.preventDefault();
                        setMentionIndex((i) => (i + 1) % mentionCandidates.length);
                        return;
                      }
                      if (e.key === 'ArrowUp') {
                        e.preventDefault();
                        setMentionIndex((i) => (i - 1 + mentionCandidates.length) % mentionCandidates.length);
                        return;
                      }
                      if (e.key === 'Enter' || e.key === 'Tab') {
                        e.preventDefault();
                        selectMention(mentionCandidates[mentionIndex]);
                        return;
                      }
                      if (e.key === 'Escape') {
                        setMentionQuery(null);
                        return;
                      }
                    }
                    if (e.key === 'Enter' && !e.shiftKey) {
                      e.preventDefault();
                      handleSend();
                    }
                  }}
                />

                <div className="composer-toolbar">
                  <div style={{ display: 'flex', alignItems: 'center', gap: 4, position: 'relative' }}>
                    <input
                      ref={fileInputRef}
                      type="file"
                      accept="image/png,image/jpeg,image/gif,image/webp"
                      multiple
                      hidden
                      onChange={(e) => {
                        if (e.target.files) addImageFiles(e.target.files);
                        e.target.value = '';
                      }}
                    />
                    <button className="icon-btn" title="添加图片（最多 4 张）" onClick={() => fileInputRef.current?.click()}>
                      <ImageIcon size={17} />
                    </button>
                    <button
                      className="icon-btn"
                      title="插入表情"
                      onClick={() => setComposerEmojiOpen((v) => !v)}
                    >
                      <Smile size={17} />
                    </button>
                    {composerEmojiOpen && (
                      <div className="emoji-popover" style={{ bottom: 38, left: 0 }} onMouseLeave={() => setComposerEmojiOpen(false)}>
                        {emojis.map((em) => (
                          <button
                            key={em.symbol}
                            className="emoji-btn"
                            title={em.label}
                            onClick={() => {
                              handleDraftChange(draft + em.symbol);
                              setComposerEmojiOpen(false);
                              textareaRef.current?.focus();
                            }}
                          >
                            {em.symbol}
                          </button>
                        ))}
                      </div>
                    )}
                  </div>

                  <button
                    className="btn btn-primary btn-sm"
                    disabled={sending || (!draft.trim() && uploads.length === 0 && !target?.sourceMessage)}
                    onClick={handleSend}
                  >
                    <SendHorizontal size={14} /> {target ? '派单' : '发送'}
                  </button>
                </div>
              </div>
            </div>
          </>
        )}
      </main>

      {/* Modals & Drawers */}
      <NewRoomModal
        open={newRoomOpen}
        users={users}
        me={user}
        onClose={() => setNewRoomOpen(false)}
        onCreated={(room) => {
          setRooms((prev) => [room, ...prev.filter((r) => r.id !== room.id)]);
          setActiveRoomId(room.id);
          setTab('chats');
        }}
      />

      {activeRoom && (
        <>
          <BindBotModal
            open={bindBotOpen}
            room={activeRoom}
            nodes={nodes}
            onClose={() => setBindBotOpen(false)}
            onChanged={refreshRoomsAndNodes}
          />
          <CodexImportModal
            open={codexOpen}
            room={activeRoom}
            nodes={nodes}
            onClose={() => setCodexOpen(false)}
            onImported={() => {}}
          />
          <TasksDrawer
            open={tasksOpen}
            room={activeRoom}
            onClose={() => setTasksOpen(false)}
            onOpenDiff={(id, title) => setDiffViewer({ id, title })}
          />
        </>
      )}

      <DiffDrawer
        artifactId={diffViewer?.id || null}
        title={diffViewer?.title}
        onClose={() => setDiffViewer(null)}
      />

      <ImageLightbox image={lightbox} onClose={() => setLightbox(null)} />
    </div>
  );
};
