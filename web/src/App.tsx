import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  Activity,
  Bot,
  ChevronDown,
  ChevronRight,
  Cpu,
  FileText,
  Image as ImageIcon,
  Link2,
  Menu,
  MessageSquare,
  Paperclip,
  Plus,
  Search,
  SendHorizontal,
  Settings,
  Smile,
  Square,
  X,
} from 'lucide-react';
import {
  api,
  getDraft,
  getOutbox,
  getStoredTheme,
  getStoredToken,
  saveDraft,
  saveOutbox,
  saveTheme,
  setStoredToken,
} from './api';
import { AdminView } from './components/AdminView';
import { AuthScreen } from './components/AuthScreen';
import { DevicesView } from './components/DevicesView';
import { DiffDrawer } from './components/DiffDrawer';
import { MessageCard } from './components/MessageCard';
import { BindBotModal, CodexImportModal, ImageLightbox, NewRoomModal, TasksDrawer } from './components/Modals';
import { ThreadDrawer } from './components/ThreadDrawer';
import { showClientNotification, syncUnreadBadge } from './notifications';
import type {
  BotBinding,
  EmojiEntry,
  Message,
  NodeDevice,
  OfflineOutboxItem,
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
  isImage: boolean;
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
  const [attemptStepsById, setAttemptStepsById] = useState<Record<string, string[]>>({});
  const [expandedAttempts, setExpandedAttempts] = useState<Record<string, boolean>>({});
  const [outbox, setOutbox] = useState<OfflineOutboxItem[]>(getOutbox);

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
  const [newRoomNodeId, setNewRoomNodeId] = useState<string | undefined>(undefined);
  const [bindBotOpen, setBindBotOpen] = useState(false);
  const [codexOpen, setCodexOpen] = useState(false);
  const [tasksOpen, setTasksOpen] = useState(false);
  const [threadTaskId, setThreadTaskId] = useState<string | null>(null);
  const [diffViewer, setDiffViewer] = useState<{ id: string; title: string } | null>(null);
  const [lightbox, setLightbox] = useState<{ url: string; name: string } | null>(null);

  const lastSeqRef = useRef<number>(0);
  const messagesEndRef = useRef<HTMLDivElement | null>(null);
  const fileInputRef = useRef<HTMLInputElement | null>(null);
  const anyFileInputRef = useRef<HTMLInputElement | null>(null);
  const textareaRef = useRef<HTMLTextAreaElement | null>(null);
  const roomsRef = useRef<Room[]>([]);
  roomsRef.current = rooms;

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

  // Listen to Service Worker notification clicks & initial ?room= deep link
  useEffect(() => {
    const params = new URLSearchParams(window.location.search);
    const initialRoom = params.get('room');
    if (initialRoom) {
      setActiveRoomId(initialRoom);
      setTab('chats');
    }
    const onSwMessage = (event: MessageEvent) => {
      if (event.data?.type === 'baton:focus-room' && event.data.roomId) {
        setActiveRoomId(event.data.roomId);
        setTab('chats');
      }
    };
    navigator.serviceWorker?.addEventListener('message', onSwMessage);
    return () => navigator.serviceWorker?.removeEventListener('message', onSwMessage);
  }, []);

  // Sync unread badge across browser title, PWA app badge, and Tauri desktop tray
  useEffect(() => {
    const total = rooms.reduce((sum, r) => sum + (r.unread_count || 0), 0);
    syncUnreadBadge(total);
  }, [rooms]);

  // Flush queued offline messages when WS reconnects
  const flushOutbox = useCallback(async () => {
    const queued = getOutbox();
    if (queued.length === 0) return;
    const remaining: OfflineOutboxItem[] = [];
    for (const item of queued) {
      try {
        if (item.binding_id) {
          await api.createTask(item.room_id, {
            request_id: item.id,
            binding_id: item.binding_id,
            source_message_id: item.source_message_id,
            continue_task_id: item.continue_task_id,
            instruction: item.text,
            workflow_id: item.workflow_id || 'single',
          });
        } else {
          await api.postMessage(item.room_id, {
            client_msg_id: item.id,
            text: item.text,
          });
        }
      } catch {
        remaining.push(item);
      }
    }
    saveOutbox(remaining);
    setOutbox(remaining);
  }, []);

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
                last_preview: msg.text.slice(0, 64) || (msg.attachments.length ? `[${msg.attachments.length} 个附件]` : ''),
                last_message_at: msg.created_at,
                unread_count: isViewing || msg.sender_id === user?.id ? 0 : r.unread_count + 1,
              };
            }),
          );
          // Fire native OS/desktop notification if window is unfocused or user is viewing another room
          const isFromMe = msg.sender_type === 'user' && msg.sender_id === user?.id;
          const isVisibleHere = !document.hidden && msg.room_id === activeRoomId && tab === 'chats';
          if (!isFromMe && !isVisibleHere) {
            const roomName = roomsRef.current.find((r) => r.id === msg.room_id)?.name || 'Baton';
            const title =
              msg.kind === 'permission'
                ? `需要工具授权 · ${roomName}`
                : `${msg.sender_name} · ${roomName}`;
            const body = msg.text || (msg.attachments.length ? `发来 ${msg.attachments.length} 个附件` : '新消息');
            showClientNotification(title, body.slice(0, 120), () => {
              setActiveRoomId(msg.room_id);
              setTab('chats');
            }).catch(() => {});
          }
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
            setAttemptStepsById((prev) => {
              if (['completed', 'failed', 'cancelled', 'interrupted'].includes(p.state)) {
                const next = { ...prev };
                delete next[p.attempt_id];
                return next;
              }
              const line = [p.summary, p.chunk].filter(Boolean).join(' ').trim();
              if (!line) return prev;
              const existing = prev[p.attempt_id] || [];
              if (existing[existing.length - 1] === line) return prev;
              return { ...prev, [p.attempt_id]: [...existing.slice(-24), line] };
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
        flushOutbox().catch(() => {});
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
  }, [user, handleEvent, flushOutbox]);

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

  // File / Paste / Drop preparation (supports both images and generic files up to 8 attachments)
  const addUploadFiles = (files: FileList | File[]) => {
    const incoming = Array.from(files);
    if (!incoming.length) return;
    setUploads((prev) => {
      const roomLeft = 8 - prev.length;
      const toAdd = incoming.slice(0, roomLeft).map((file) => {
        const isImage = file.type.startsWith('image/');
        return {
          id: makeUUID(),
          file,
          isImage,
          preview: isImage ? URL.createObjectURL(file) : '',
        };
      });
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
    // Determine target binding before sending (supports Agent 1v1 Direct Chat without @)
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
    if (!dispatchTarget && (text.startsWith('/回图') || text.startsWith('/quote'))) {
      const matchBot = activeRoom.bindings.find((b) =>
        text.startsWith('/回图') ? b.bot_id === 'project-helper' : b.bot_id === 'longbridge',
      );
      if (matchBot) {
        dispatchTarget = { binding: matchBot };
      }
    }
    if (!dispatchTarget && activeRoom.kind === 'agent' && activeRoom.bindings.length > 0) {
      const primary = activeRoom.bindings[0];
      dispatchTarget = { binding: primary, autoReview: Boolean(primary.auto_review_binding_id) };
    }

    // If disconnected and no binary uploads pending, queue into offline outbox!
    if (!wsConnected && uploads.length === 0) {
      const queuedItem: OfflineOutboxItem = {
        id: makeUUID(),
        room_id: activeRoom.id,
        text: dispatchTarget ? finalInstruction : text,
        binding_id: dispatchTarget?.binding.id,
        source_message_id: dispatchTarget?.sourceMessage?.id,
        continue_task_id: dispatchTarget?.continueTaskId,
        workflow_id: dispatchTarget?.autoReview ? 'implement-and-review' : 'single',
        created_at: new Date().toISOString(),
      };
      const next = [...getOutbox(), queuedItem];
      saveOutbox(next);
      setOutbox(next);
      setDraft('');
      saveDraft(activeRoom.id, '');
      setTarget(null);
      setSending(false);
      return;
    }

    try {
      // Upload images & generic files first
      const attachmentIds: string[] = [];
      for (const up of uploads) {
        const att = await api.uploadAttachment(activeRoom.id, up.file, 'auto');
        attachmentIds.push(att.id);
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
      if (uploads.length === 0 && (err?.message?.includes('Failed to fetch') || err?.message?.includes('NetworkError'))) {
        const queuedItem: OfflineOutboxItem = {
          id: makeUUID(),
          room_id: activeRoom.id,
          text: dispatchTarget ? finalInstruction : text,
          binding_id: dispatchTarget?.binding.id,
          source_message_id: dispatchTarget?.sourceMessage?.id,
          continue_task_id: dispatchTarget?.continueTaskId,
          workflow_id: dispatchTarget?.autoReview ? 'implement-and-review' : 'single',
          created_at: new Date().toISOString(),
        };
        const next = [...getOutbox(), queuedItem];
        saveOutbox(next);
        setOutbox(next);
        setDraft('');
        saveDraft(activeRoom.id, '');
        setTarget(null);
      } else {
        alert(err.message || '发送失败');
      }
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
          <button
            className="icon-btn"
            title="新建会话"
            onClick={() => {
              setNewRoomNodeId(undefined);
              setNewRoomOpen(true);
            }}
          >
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

        {/* Peer Devices Quick-Access Strip (Windows ⇄ Mac via NAS Hub) */}
        {nodes.length > 0 && (
          <div className="sidebar-devices">
            <div className="sidebar-devices-header">
              <span>对等终端 ({nodes.filter((n) => n.online).length}/{nodes.length})</span>
              <button className="sidebar-devices-link" onClick={() => setTab('devices')}>
                管理
              </button>
            </div>
            <div className="sidebar-devices-row">
              {nodes.map((node) => (
                <button
                  key={node.id}
                  className={`device-pill ${node.online ? 'online' : ''}`}
                  title={
                    node.online
                      ? `点击直接与「${node.name}」对话或派发任务`
                      : `「${node.name}」当前离线（消息可排队等待上线）`
                  }
                  onClick={() => {
                    const existing = rooms.find(
                      (r) => r.kind === 'agent' && r.bindings.some((b) => b.node_id === node.id),
                    );
                    if (existing) {
                      setActiveRoomId(existing.id);
                      setTab('chats');
                      setSidebarOpen(false);
                    } else {
                      setNewRoomNodeId(node.id);
                      setNewRoomOpen(true);
                    }
                  }}
                >
                  <span className={`dot ${node.online ? 'green' : 'amber'}`} />
                  <span className="device-pill-name">{node.name}</span>
                </button>
              ))}
            </div>
          </div>
        )}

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
                    r.kind === 'agent'
                      ? 'linear-gradient(135deg, #5856D6, #AF52DE)'
                      : r.kind === 'group'
                        ? 'linear-gradient(135deg, #007AFF, #5856D6)'
                        : '#34C759',
                }}
              >
                {r.kind === 'agent' ? <Bot size={16} /> : r.name.slice(0, 1).toUpperCase()}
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
                  <div className="stage-title">
                    {activeRoom.name}
                    {activeRoom.kind === 'agent' && (
                      <span
                        style={{
                          marginLeft: 8,
                          fontSize: 11,
                          fontWeight: 600,
                          padding: '2px 7px',
                          borderRadius: 99,
                          background: 'var(--purple-soft)',
                          color: 'var(--purple)',
                          verticalAlign: 'middle',
                        }}
                      >
                        Agent 直聊
                      </span>
                    )}
                  </div>
                  <div className="stage-sub">
                    {activeRoom.kind === 'agent' && activeRoom.bindings[0] ? (
                      <span>
                        直连 {activeRoom.bindings[0].bot_name} · {activeRoom.bindings[0].node_name}
                        {activeRoom.bindings[0].workspace_label ? ` · ${activeRoom.bindings[0].workspace_label}` : ''}
                      </span>
                    ) : (
                      <span>{activeRoom.members.length} 位成员</span>
                    )}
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
                if (e.dataTransfer.files?.length) addUploadFiles(e.dataTransfer.files);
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
                  nodes={nodes}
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
                  onOpenThread={(taskId) => setThreadTaskId(taskId)}
                  onRetryAttempt={(attemptId) => api.retryAttempt(attemptId)}
                  onDecidePermission={async (permId, optionId) => {
                    await api.decidePermission(permId, optionId);
                  }}
                  onSyncToNode={async (targetNodeId, repoName, branch) => {
                    try {
                      await api.syncGiteaToNode({
                        room_id: activeRoom.id,
                        node_id: targetNodeId,
                        repo_name: repoName,
                        branch,
                      });
                    } catch (err: any) {
                      alert(err.message || '同步到目标设备失败');
                    }
                  }}
                />
              ))}

              {roomRunningAttempts.map((a) => {
                const steps = attemptStepsById[a.attempt_id] || [];
                const expanded = Boolean(expandedAttempts[a.attempt_id]);
                return (
                  <div key={a.attempt_id} className="live-attempt-card">
                    <div className="live-attempt-header">
                      <button
                        className="live-attempt-toggle"
                        onClick={() =>
                          setExpandedAttempts((prev) => ({ ...prev, [a.attempt_id]: !prev[a.attempt_id] }))
                        }
                      >
                        {expanded ? <ChevronDown size={14} /> : <ChevronRight size={14} />}
                        <span className="dot green" />
                        <strong>{a.bot_name}</strong>
                        <span style={{ opacity: 0.78 }}>({a.node_name})</span>
                        <span>：</span>
                        <span className="live-attempt-summary">
                          {a.summary || (a.state === 'queued' ? '排队等待设备接单…' : '正在执行中…')}
                        </span>
                        {steps.length > 0 && <span className="live-step-count">{steps.length} 步</span>}
                      </button>
                      <button
                        className="btn btn-ghost btn-sm"
                        style={{ color: 'var(--red)', padding: '2px 7px' }}
                        title="取消执行"
                        onClick={() => api.cancelAttempt(a.attempt_id).catch(() => {})}
                      >
                        <Square size={11} /> 停止
                      </button>
                    </div>
                    {expanded && steps.length > 0 && (
                      <div className="live-attempt-steps">
                        {steps.map((st, idx) => (
                          <div key={idx} className="live-attempt-step-line">
                            • {st}
                          </div>
                        ))}
                      </div>
                    )}
                  </div>
                );
              })}

              {outbox.filter((o) => o.room_id === activeRoom.id).length > 0 && (
                <div className="outbox-bar">
                  <span>
                    有 {outbox.filter((o) => o.room_id === activeRoom.id).length} 条待发送消息已暂存本地，连接恢复后将自动补发
                  </span>
                  <button className="btn btn-secondary btn-sm" onClick={() => flushOutbox()}>
                    立即重试
                  </button>
                </div>
              )}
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
                    {uploads.map((u) =>
                      u.isImage ? (
                        <div key={u.id} className="thumb-item">
                          <img src={u.preview} alt={u.file.name} />
                          <button
                            className="thumb-remove"
                            onClick={() => setUploads((prev) => prev.filter((x) => x.id !== u.id))}
                          >
                            <X size={11} />
                          </button>
                        </div>
                      ) : (
                        <div key={u.id} className="file-pill">
                          <FileText size={14} style={{ color: 'var(--accent)', flexShrink: 0 }} />
                          <span className="file-pill-name">{u.file.name}</span>
                          <button
                            className="icon-btn"
                            style={{ width: 20, height: 20 }}
                            onClick={() => setUploads((prev) => prev.filter((x) => x.id !== u.id))}
                          >
                            <X size={11} />
                          </button>
                        </div>
                      ),
                    )}
                  </div>
                )}

                <textarea
                  ref={textareaRef}
                  rows={1}
                  placeholder={
                    target
                      ? `给 ${target.binding.bot_name} 补充指令（回车发送，Shift+回车换行）…`
                      : activeRoom.kind === 'agent' && activeRoom.bindings[0]
                        ? `直接跟 ${activeRoom.bindings[0].bot_name} 对话（无需 @，回车发送，支持粘贴截图或拖入文件）…`
                        : '发消息、输入 @ 选择设备机器人，或粘贴截图 / 拖入文件…'
                  }
                  value={draft}
                  onChange={(e) => handleDraftChange(e.target.value)}
                  onPaste={(e) => {
                    if (e.clipboardData.files?.length) {
                      addUploadFiles(e.clipboardData.files);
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
                        if (e.target.files) addUploadFiles(e.target.files);
                        e.target.value = '';
                      }}
                    />
                    <input
                      ref={anyFileInputRef}
                      type="file"
                      multiple
                      hidden
                      onChange={(e) => {
                        if (e.target.files) addUploadFiles(e.target.files);
                        e.target.value = '';
                      }}
                    />
                    <button className="icon-btn" title="添加图片" onClick={() => fileInputRef.current?.click()}>
                      <ImageIcon size={17} />
                    </button>
                    <button className="icon-btn" title="添加文件附件（最大 50 MiB）" onClick={() => anyFileInputRef.current?.click()}>
                      <Paperclip size={17} />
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
        nodes={nodes}
        me={user}
        initialNodeId={newRoomNodeId}
        onClose={() => {
          setNewRoomOpen(false);
          setNewRoomNodeId(undefined);
        }}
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
          <ThreadDrawer
            taskId={threadTaskId}
            roomId={activeRoom.id}
            messages={activeMessages}
            bindings={activeRoom.bindings}
            onClose={() => setThreadTaskId(null)}
            onOpenDiff={(id, title) => setDiffViewer({ id, title })}
            onSendFollowUp={async (binding, taskId, instruction) => {
              await api.createTask(activeRoom.id, {
                request_id: makeUUID(),
                binding_id: binding.id,
                continue_task_id: taskId,
                instruction,
                workflow_id: 'single',
              });
            }}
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
