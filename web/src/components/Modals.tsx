import React, { useEffect, useState } from 'react';
import { Download, FileDiff, Link2, RotateCcw, Square, X } from 'lucide-react';
import { api } from '../api';
import type { BotBinding, NodeDevice, Room, Task, User } from '../types';

export const NewRoomModal: React.FC<{
  open: boolean;
  users: User[];
  nodes: NodeDevice[];
  me: User;
  initialNodeId?: string;
  onClose: () => void;
  onCreated: (room: Room) => void;
}> = ({ open, users, nodes, me, initialNodeId, onClose, onCreated }) => {
  const [kind, setKind] = useState<'agent' | 'group' | 'dm'>('agent');
  const [name, setName] = useState('');
  const [desc, setDesc] = useState('');
  const [selected, setSelected] = useState<string[]>([]);
  const [nodeId, setNodeId] = useState('');
  const [botId, setBotId] = useState('');
  const [workspaceId, setWorkspaceId] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');

  useEffect(() => {
    if (!open || nodes.length === 0) return;
    const preferred = (initialNodeId && nodes.find((n) => n.id === initialNodeId)) || nodes.find((n) => n.id === nodeId) || nodes[0];
    if (initialNodeId) {
      setKind('agent');
    }
    if (preferred && (initialNodeId || !nodeId)) {
      setNodeId(preferred.id);
      const firstReadyBot = preferred.bots.find((b) => b.available) || preferred.bots[0];
      setBotId(firstReadyBot?.id || '');
      setWorkspaceId('');
    }
  }, [open, nodes, initialNodeId]);

  if (!open) return null;

  const others = users.filter((u) => u.id !== me.id);
  const currentNode = nodes.find((n) => n.id === nodeId);
  const currentBot = currentNode?.bots.find((b) => b.id === botId);

  const submit = async (e: React.FormEvent) => {
    e.preventDefault();
    setError('');
    setBusy(true);
    try {
      let room: Room;
      if (kind === 'agent') {
        const finalName =
          name.trim() || [currentBot?.name || botId, currentNode?.name].filter(Boolean).join(' · ') || 'Agent 直聊';
        room = await api.createRoom('agent', finalName, desc || '1v1 Agent 直聊（直接发消息即可对话，无需 @）', [], {
          node_id: nodeId,
          bot_id: botId,
          workspace_id: workspaceId,
          access_policy: 'owner_only',
        });
      } else {
        room = await api.createRoom(kind, name, desc, selected);
      }
      setName('');
      setDesc('');
      setSelected([]);
      onCreated(room);
      onClose();
    } catch (err: any) {
      setError(err.message || '创建失败');
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="modal-backdrop" onClick={onClose}>
      <div className="modal-card" onClick={(e) => e.stopPropagation()}>
        <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', marginBottom: 14 }}>
          <strong style={{ fontSize: 16 }}>新建会话</strong>
          <button className="icon-btn" onClick={onClose}>
            <X size={18} />
          </button>
        </div>

        <div className="segmented" style={{ margin: '0 0 14px', gridTemplateColumns: '1fr 1fr 1fr' }}>
          <button type="button" className={kind === 'agent' ? 'active' : ''} onClick={() => setKind('agent')}>
            Agent 直聊
          </button>
          <button type="button" className={kind === 'group' ? 'active' : ''} onClick={() => setKind('group')}>
            项目群聊
          </button>
          <button type="button" className={kind === 'dm' ? 'active' : ''} onClick={() => setKind('dm')}>
            成员私聊
          </button>
        </div>

        <form onSubmit={submit}>
          {kind === 'agent' && (
            <>
              {nodes.length === 0 ? (
                <div style={{ fontSize: 13, color: 'var(--text-secondary)', marginBottom: 12 }}>
                  还没有已配对的执行设备。先去「设备」页配对一台 Windows / Mac / NAS Runner，即可开启 1v1 Agent 直聊。
                </div>
              ) : (
                <>
                  <div className="field">
                    <label>选择执行设备</label>
                    <select
                      className="select"
                      value={nodeId}
                      onChange={(e) => {
                        const id = e.target.value;
                        setNodeId(id);
                        const n = nodes.find((x) => x.id === id);
                        setBotId(n?.bots[0]?.id || '');
                        setWorkspaceId(n?.workspaces[0]?.id || '');
                      }}
                    >
                      {nodes.map((n) => (
                        <option key={n.id} value={n.id}>
                          {n.name} ({n.online ? '在线' : '离线'})
                        </option>
                      ))}
                    </select>
                  </div>
                  <div className="field">
                    <label>选择直聊 Agent</label>
                    <select className="select" value={botId} onChange={(e) => setBotId(e.target.value)}>
                      {(currentNode?.bots || []).map((b) => (
                        <option key={b.id} value={b.id}>
                          {b.name} ({b.status_note || (b.available ? '就绪' : '未就绪')})
                        </option>
                      ))}
                    </select>
                  </div>
                  {(currentNode?.workspaces?.length || 0) > 0 && (
                    <div className="field">
                      <label>默认工作区（可选 · 留空即可自由直聊）</label>
                      <select className="select" value={workspaceId} onChange={(e) => setWorkspaceId(e.target.value)}>
                        <option value="">不绑定工作区（纯聊天 / 临时目录）</option>
                        {currentNode!.workspaces.map((w) => (
                          <option key={w.id} value={w.id}>
                            {w.label} ({w.id}){w.auto_discovered ? ' · 自动扫描' : ''}
                          </option>
                        ))}
                      </select>
                    </div>
                  )}
                  <div className="field">
                    <label>会话备注名（留空自动生成）</label>
                    <input
                      className="input"
                      placeholder={[currentBot?.name || 'Agent', currentNode?.name].filter(Boolean).join(' · ')}
                      value={name}
                      onChange={(e) => setName(e.target.value)}
                    />
                  </div>
                </>
              )}
            </>
          )}

          {kind === 'group' && (
            <>
              <div className="field">
                <label>群名称</label>
                <input
                  className="input"
                  required
                  placeholder="例如 个人 IM 开发"
                  value={name}
                  onChange={(e) => setName(e.target.value)}
                />
              </div>
              <div className="field">
                <label>说明（可选）</label>
                <input
                  className="input"
                  placeholder="描述这个群要协作的项目或机器人"
                  value={desc}
                  onChange={(e) => setDesc(e.target.value)}
                />
              </div>
            </>
          )}

          {kind !== 'agent' && (
            <div className="field">
              <label>{kind === 'dm' ? '选择私聊对象' : '邀请成员（可选）'}</label>
              {others.length === 0 ? (
                <div style={{ fontSize: 12.5, color: 'var(--text-tertiary)' }}>
                  当前实例只有你一位成员。可在「管理」页生成邀请码邀请他人加入。
                </div>
              ) : (
                <div style={{ display: 'flex', flexWrap: 'wrap', gap: 6 }}>
                  {others.map((u) => {
                    const active = selected.includes(u.id);
                    return (
                      <button
                        type="button"
                        key={u.id}
                        className={active ? 'btn btn-primary btn-sm' : 'btn btn-secondary btn-sm'}
                        onClick={() => {
                          if (kind === 'dm') setSelected([u.id]);
                          else setSelected((prev) => (active ? prev.filter((id) => id !== u.id) : [...prev, u.id]));
                        }}
                      >
                        {u.display_name} (@{u.username})
                      </button>
                    );
                  })}
                </div>
              )}
            </div>
          )}

          {error && <div style={{ color: 'var(--red)', fontSize: 12.5, marginBottom: 10 }}>{error}</div>}

          <div style={{ display: 'flex', justifyContent: 'flex-end', gap: 8 }}>
            <button type="button" className="btn btn-secondary" onClick={onClose}>
              取消
            </button>
            <button
              type="submit"
              className="btn btn-primary"
              disabled={
                busy ||
                (kind === 'dm' && selected.length !== 1) ||
                (kind === 'agent' && (!nodeId || !botId))
              }
            >
              {busy ? '创建中…' : '创建'}
            </button>
          </div>
        </form>
      </div>
    </div>
  );
};

export const BindBotModal: React.FC<{
  open: boolean;
  room: Room;
  nodes: NodeDevice[];
  onClose: () => void;
  onChanged: () => void;
}> = ({ open, room, nodes, onClose, onChanged }) => {
  const [nodeId, setNodeId] = useState('');
  const [botId, setBotId] = useState('');
  const [workspaceId, setWorkspaceId] = useState('');
  const [accessPolicy, setAccessPolicy] = useState<'all_members' | 'owner_only'>('all_members');
  const [autoReviewId, setAutoReviewId] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');

  useEffect(() => {
    if (open && nodes.length > 0 && !nodeId) {
      setNodeId(nodes[0].id);
      if (nodes[0].bots.length > 0) setBotId(nodes[0].bots[0].id);
      if (nodes[0].workspaces.length > 0) setWorkspaceId(nodes[0].workspaces[0].id);
    }
  }, [open, nodes]);

  if (!open) return null;

  const currentNode = nodes.find((n) => n.id === nodeId);
  const reviewCandidates = room.bindings.filter((b) => b.bot_kind === 'antigravity' || b.bot_kind === 'codex');

  const submit = async (e: React.FormEvent) => {
    e.preventDefault();
    setError('');
    setBusy(true);
    try {
      await api.createBinding(room.id, {
        node_id: nodeId,
        bot_id: botId,
        workspace_id: workspaceId,
        access_policy: accessPolicy,
        auto_review_binding_id: autoReviewId,
      });
      onChanged();
      onClose();
    } catch (err: any) {
      setError(err.message || '绑定失败');
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="modal-backdrop" onClick={onClose}>
      <div className="modal-card" onClick={(e) => e.stopPropagation()}>
        <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', marginBottom: 14 }}>
          <strong style={{ fontSize: 16 }}>将设备机器人加入「{room.name}」</strong>
          <button className="icon-btn" onClick={onClose}>
            <X size={18} />
          </button>
        </div>

        {room.bindings.length > 0 && (
          <div style={{ marginBottom: 16 }}>
            <div style={{ fontSize: 12, fontWeight: 600, color: 'var(--text-secondary)', marginBottom: 6 }}>当前已绑定</div>
            <div style={{ display: 'flex', flexDirection: 'column', gap: 6 }}>
              {room.bindings.map((b: BotBinding) => (
                <div
                  key={b.id}
                  style={{
                    display: 'flex',
                    justifyContent: 'space-between',
                    alignItems: 'center',
                    padding: '7px 10px',
                    borderRadius: 9,
                    background: 'var(--bg-subtle)',
                    fontSize: 12.5,
                  }}
                >
                  <span>
                    <strong>{b.bot_name}</strong> · {b.node_name}
                    {b.workspace_label ? ` · ${b.workspace_label}` : ''}
                  </span>
                  <button
                    className="btn btn-ghost btn-sm"
                    style={{ color: 'var(--red)' }}
                    onClick={async () => {
                      await api.deleteBinding(room.id, b.id);
                      onChanged();
                    }}
                  >
                    移除
                  </button>
                </div>
              ))}
            </div>
          </div>
        )}

        {nodes.length === 0 ? (
          <div style={{ fontSize: 13, color: 'var(--text-secondary)' }}>请先在「设备」页配对至少一台 Runner。</div>
        ) : (
          <form onSubmit={submit}>
            <div className="field">
              <label>选择执行设备</label>
              <select
                className="select"
                value={nodeId}
                onChange={(e) => {
                  const id = e.target.value;
                  setNodeId(id);
                  const n = nodes.find((x) => x.id === id);
                  setBotId(n?.bots[0]?.id || '');
                  setWorkspaceId(n?.workspaces[0]?.id || '');
                }}
              >
                {nodes.map((n) => (
                  <option key={n.id} value={n.id}>
                    {n.name} ({n.online ? '在线' : '离线'})
                  </option>
                ))}
              </select>
            </div>

            <div className="field">
              <label>选择机器人</label>
              <select className="select" value={botId} onChange={(e) => setBotId(e.target.value)}>
                {(currentNode?.bots || []).map((b) => (
                  <option key={b.id} value={b.id}>
                    {b.name} — {b.status_note || b.kind}
                  </option>
                ))}
              </select>
            </div>

            <div className="field">
              <label>绑定工作区（可选 · 留空支持自由直聊）</label>
              <select className="select" value={workspaceId} onChange={(e) => setWorkspaceId(e.target.value)}>
                <option value="">不绑定目录（自由对话 / 临时工作区）</option>
                {(currentNode?.workspaces || []).map((w) => (
                  <option key={w.id} value={w.id}>
                    {w.label} ({w.id}){w.auto_discovered ? ' · 自动扫描' : ''}
                  </option>
                ))}
              </select>
            </div>

            <div className="field">
              <label>谁可以向此机器人派单</label>
              <select className="select" value={accessPolicy} onChange={(e) => setAccessPolicy(e.target.value as any)}>
                <option value="all_members">群内所有成员</option>
                <option value="owner_only">仅设备主人本人</option>
              </select>
            </div>

            {botId === 'dsh' && reviewCandidates.length > 0 && (
              <div className="field">
                <label>执行完成后自动交接审核（可选）</label>
                <select className="select" value={autoReviewId} onChange={(e) => setAutoReviewId(e.target.value)}>
                  <option value="">不自动触发审核</option>
                  {reviewCandidates.map((rb) => (
                    <option key={rb.id} value={rb.id}>
                      完成后自动交给 {rb.bot_name} · {rb.node_name}
                    </option>
                  ))}
                </select>
              </div>
            )}

            {error && <div style={{ color: 'var(--red)', fontSize: 12.5, marginBottom: 10 }}>{error}</div>}

            <div style={{ display: 'flex', justifyContent: 'flex-end', gap: 8 }}>
              <button type="button" className="btn btn-secondary" onClick={onClose}>
                关闭
              </button>
              <button type="submit" className="btn btn-primary" disabled={busy || !botId}>
                {busy ? '绑定中…' : '加入此群'}
              </button>
            </div>
          </form>
        )}
      </div>
    </div>
  );
};

export const CodexImportModal: React.FC<{
  open: boolean;
  room: Room;
  nodes: NodeDevice[];
  onClose: () => void;
  onImported: () => void;
}> = ({ open, room, nodes, onClose, onImported }) => {
  const codexNodes = nodes.filter((n) => n.online && n.bots.some((b) => b.id === 'codex' && b.available));
  const [nodeId, setNodeId] = useState('');
  const [link, setLink] = useState('');
  const [manualText, setManualText] = useState('');
  const [mode, setMode] = useState<'link' | 'paste'>(codexNodes.length > 0 ? 'link' : 'paste');
  const [items, setItems] = useState<Array<{ id: string; text: string }>>([]);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState('');

  useEffect(() => {
    if (open && codexNodes.length > 0 && !nodeId) {
      setNodeId(codexNodes[0].id);
      setMode('link');
    }
  }, [open, nodes]);

  if (!open) return null;

  const fetchPlans = async () => {
    setError('');
    setLoading(true);
    try {
      const res = await api.readCodexPlans(nodeId, link);
      setItems(res.items || []);
      if (!res.items || res.items.length === 0) {
        setError('该会话中未找到已完成的回复或方案。');
      }
    } catch (err: any) {
      setError(err.message || '读取失败');
    } finally {
      setLoading(false);
    }
  };

  const importPlan = async (text: string) => {
    setLoading(true);
    try {
      await api.postMessage(room.id, {
        kind: 'plan',
        text,
        metadata: { source: mode === 'link' ? link : 'manual_paste' },
      });
      setManualText('');
      setItems([]);
      onImported();
      onClose();
    } catch (err: any) {
      setError(err.message || '导入失败');
    } finally {
      setLoading(false);
    }
  };

  return (
    <div className="modal-backdrop" onClick={onClose}>
      <div className="modal-card" style={{ width: 'min(620px, 95vw)' }} onClick={(e) => e.stopPropagation()}>
        <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', marginBottom: 14 }}>
          <strong style={{ fontSize: 16, display: 'flex', alignItems: 'center', gap: 6 }}>
            <Link2 size={16} /> 关联方案到当前群
          </strong>
          <button className="icon-btn" onClick={onClose}>
            <X size={18} />
          </button>
        </div>

        <div className="segmented" style={{ margin: '0 0 14px', gridTemplateColumns: '1fr 1fr' }}>
          <button className={mode === 'link' ? 'active' : ''} onClick={() => setMode('link')}>
            从在线设备读取 Codex 链接
          </button>
          <button className={mode === 'paste' ? 'active' : ''} onClick={() => setMode('paste')}>
            直接粘贴方案原文
          </button>
        </div>

        {mode === 'link' ? (
          <>
            {codexNodes.length === 0 ? (
              <div style={{ fontSize: 13, color: 'var(--text-secondary)', marginBottom: 12 }}>
                当前没有检测到在线且安装了 Codex CLI 的设备，你可以切到「直接粘贴方案原文」。
              </div>
            ) : (
              <>
                <div className="field">
                  <label>读取哪台设备上的 Codex</label>
                  <select className="select" value={nodeId} onChange={(e) => setNodeId(e.target.value)}>
                    {codexNodes.map((n) => (
                      <option key={n.id} value={n.id}>
                        {n.name}
                      </option>
                    ))}
                  </select>
                </div>
                <div className="field">
                  <label>Codex 会话链接</label>
                  <div style={{ display: 'flex', gap: 8 }}>
                    <input
                      className="input"
                      placeholder="codex://threads/..."
                      value={link}
                      onChange={(e) => setLink(e.target.value)}
                    />
                    <button className="btn btn-primary" disabled={loading || !link.trim()} onClick={fetchPlans}>
                      {loading ? '读取中…' : '读取'}
                    </button>
                  </div>
                </div>
              </>
            )}

            {items.length > 0 && (
              <div style={{ display: 'flex', flexDirection: 'column', gap: 8, maxHeight: 320, overflowY: 'auto' }}>
                {items.map((it) => (
                  <div key={it.id} className="panel-card" style={{ padding: 12, marginBottom: 0 }}>
                    <div
                      style={{
                        fontSize: 12.5,
                        maxHeight: 110,
                        overflow: 'hidden',
                        whiteSpace: 'pre-wrap',
                        marginBottom: 8,
                      }}
                    >
                      {it.text}
                    </div>
                    <button className="btn btn-primary btn-sm" onClick={() => importPlan(it.text)}>
                      选中并发布为方案卡
                    </button>
                  </div>
                ))}
              </div>
            )}
          </>
        ) : (
          <>
            <div className="field">
              <label>方案内容（支持 Markdown）</label>
              <textarea
                className="input"
                rows={8}
                placeholder="粘贴你在任意 Agent 里写好的实施方案，发布后可直接点按钮交给指定设备上的 DSH 执行…"
                value={manualText}
                onChange={(e) => setManualText(e.target.value)}
              />
            </div>
            <div style={{ display: 'flex', justifyContent: 'flex-end', gap: 8 }}>
              <button className="btn btn-secondary" onClick={onClose}>
                取消
              </button>
              <button
                className="btn btn-primary"
                disabled={loading || !manualText.trim()}
                onClick={() => importPlan(manualText.trim())}
              >
                发布为方案卡
              </button>
            </div>
          </>
        )}

        {error && <div style={{ color: 'var(--red)', fontSize: 12.5, marginTop: 10 }}>{error}</div>}
      </div>
    </div>
  );
};

export const TasksDrawer: React.FC<{
  open: boolean;
  room: Room;
  onClose: () => void;
  onOpenDiff: (artifactId: string, title: string) => void;
}> = ({ open, room, onClose, onOpenDiff }) => {
  const [tasks, setTasks] = useState<Task[]>([]);
  const [loading, setLoading] = useState(false);

  const load = async () => {
    setLoading(true);
    try {
      const res = await api.listRoomTasks(room.id);
      setTasks(res.tasks || []);
    } finally {
      setLoading(false);
    }
  };

  useEffect(() => {
    if (open) load();
  }, [open, room.id]);

  if (!open) return null;

  const stateLabels: Record<string, string> = {
    queued: '等待接单',
    dispatched: '已派发',
    running: '执行中',
    waiting_permission: '等待授权',
    completed: '已完成',
    failed: '失败',
    interrupted: '执行中断',
    cancelled: '已取消',
  };

  return (
    <div className="drawer-backdrop" onClick={onClose}>
      <div className="drawer-panel" style={{ width: 'min(560px, 94vw)' }} onClick={(e) => e.stopPropagation()}>
        <div className="stage-header">
          <strong>群内任务与执行日志</strong>
          <div style={{ display: 'flex', gap: 6 }}>
            <button className="btn btn-secondary btn-sm" onClick={load}>
              刷新
            </button>
            <button className="icon-btn" onClick={onClose}>
              <X size={18} />
            </button>
          </div>
        </div>
        <div style={{ flex: 1, overflowY: 'auto', padding: 16 }}>
          {loading && <div style={{ color: 'var(--text-secondary)' }}>加载中…</div>}
          {!loading && tasks.length === 0 && <div style={{ color: 'var(--text-tertiary)' }}>暂无任务记录。</div>}
          {tasks.map((t) => (
            <div key={t.id} className="panel-card" style={{ padding: 14 }}>
              <div style={{ fontWeight: 600, marginBottom: 8 }}>{t.title}</div>
              {(t.attempts || []).map((a) => (
                <div
                  key={a.id}
                  style={{
                    padding: 10,
                    borderRadius: 10,
                    background: 'var(--bg-subtle)',
                    border: '1px solid var(--border)',
                    marginBottom: 8,
                  }}
                >
                  <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', fontSize: 12.5 }}>
                    <strong>
                      {a.bot_name} · {a.node_name} {a.workspace_label ? `· ${a.workspace_label}` : ''}
                    </strong>
                    <span className="conn-pill">{stateLabels[a.state] || a.state}</span>
                  </div>
                  {a.error_text && <div style={{ color: 'var(--red)', fontSize: 12, marginTop: 6 }}>{a.error_text}</div>}
                  {a.logs && (
                    <details style={{ marginTop: 6, fontSize: 12 }}>
                      <summary style={{ cursor: 'pointer', color: 'var(--text-secondary)' }}>查看执行日志</summary>
                      <div className="code-block" style={{ marginTop: 4, maxHeight: 200 }}>
                        {a.logs}
                      </div>
                    </details>
                  )}
                  <div style={{ display: 'flex', gap: 6, marginTop: 8 }}>
                    {a.delivery_artifact_id && (
                      <button
                        className="btn btn-secondary btn-sm"
                        onClick={() => onOpenDiff(a.delivery_artifact_id!, `${a.bot_name} 改动 Diff`)}
                      >
                        <FileDiff size={12} /> 查看 Diff
                      </button>
                    )}
                    {(a.state === 'queued' || a.state === 'running' || a.state === 'dispatched') && (
                      <button
                        className="btn btn-danger btn-sm"
                        onClick={async () => {
                          await api.cancelAttempt(a.id);
                          load();
                        }}
                      >
                        <Square size={11} /> 取消
                      </button>
                    )}
                    {(a.state === 'failed' || a.state === 'interrupted' || a.state === 'cancelled') && (
                      <button
                        className="btn btn-secondary btn-sm"
                        onClick={async () => {
                          await api.retryAttempt(a.id);
                          load();
                        }}
                      >
                        <RotateCcw size={12} /> 重试
                      </button>
                    )}
                  </div>
                </div>
              ))}
            </div>
          ))}
        </div>
      </div>
    </div>
  );
};

export const ImageLightbox: React.FC<{
  image: { url: string; name: string } | null;
  onClose: () => void;
}> = ({ image, onClose }) => {
  if (!image) return null;
  return (
    <div className="modal-backdrop" onClick={onClose}>
      <div style={{ position: 'relative', maxWidth: '92vw', maxHeight: '90vh' }} onClick={(e) => e.stopPropagation()}>
        <img
          src={image.url}
          alt={image.name}
          style={{ maxWidth: '90vw', maxHeight: '82vh', borderRadius: 14, display: 'block', boxShadow: 'var(--shadow-lg)' }}
        />
        <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', marginTop: 10, color: '#fff' }}>
          <span style={{ fontSize: 13 }}>{image.name}</span>
          <div style={{ display: 'flex', gap: 8 }}>
            <a className="btn btn-secondary btn-sm" href={`${image.url}&download=1`} download={image.name} style={{ textDecoration: 'none' }}>
              <Download size={13} /> 保存原图
            </a>
            <button className="btn btn-secondary btn-sm" onClick={onClose}>
              关闭
            </button>
          </div>
        </div>
      </div>
    </div>
  );
};
