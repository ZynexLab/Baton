import React, { useState } from 'react';
import { Check, Copy, Cpu, Folder, FolderPlus, FolderSearch, KeyRound, Laptop, RefreshCw, Trash2, X } from 'lucide-react';
import { api } from '../api';
import type { NodeDevice, User } from '../types';

interface DevicesViewProps {
  nodes: NodeDevice[];
  user: User;
  onRefresh: () => void;
}

export const DevicesView: React.FC<DevicesViewProps> = ({ nodes, user, onRefresh }) => {
  const [pairing, setPairing] = useState<{ code: string; expires_at: string } | null>(null);
  const [pairOS, setPairOS] = useState<'mac' | 'windows'>('mac');
  const [copied, setCopied] = useState(false);
  const [busy, setBusy] = useState(false);

  // Remote workspace editor state per node
  const [editor, setEditor] = useState<{
    nodeId: string;
    mode: 'add' | 'add_root';
    path: string;
    label: string;
  } | null>(null);
  const [wsBusyNode, setWsBusyNode] = useState<string>('');
  const [wsFeedback, setWsFeedback] = useState<Record<string, { ok: boolean; text: string }>>({});

  const hubHint = api.activeBase || window.location.origin;

  const generateCode = async () => {
    setBusy(true);
    try {
      const res = await api.createPairingCode(30);
      setPairing(res);
    } finally {
      setBusy(false);
    }
  };

  const pairCmd = pairing
    ? pairOS === 'mac'
      ? `./baton-runner pair --hub "${hubHint}" --code ${pairing.code} --name "MacBook" && ./baton-runner add-root --path "$HOME/Code" && ./baton-runner run`
      : `.\\baton-runner.exe pair --hub "${hubHint}" --code ${pairing.code} --name "Windows PC"`
    : '';
  const multiHubHint = pairing
    ? `baton-runner set-hubs --hub "${hubHint}" --hub "https://你的云端域名"`
    : '';

  const copyCmd = () => {
    if (!pairCmd) return;
    navigator.clipboard.writeText(pairCmd);
    setCopied(true);
    setTimeout(() => setCopied(false), 1800);
  };

  const revoke = async (node: NodeDevice) => {
    if (!window.confirm(`确定撤销设备「${node.name}」的凭据吗？该设备将立即断开连接。`)) return;
    await api.revokeNode(node.id);
    onRefresh();
  };

  const runWorkspaceAction = async (
    nodeId: string,
    payload: { action: 'add' | 'remove' | 'add_root' | 'remove_root' | 'refresh'; id?: string; label?: string; path?: string },
    successMsg: string,
  ) => {
    setWsBusyNode(nodeId);
    setWsFeedback((prev) => {
      const next = { ...prev };
      delete next[nodeId];
      return next;
    });
    try {
      await api.updateNodeWorkspaces(nodeId, payload);
      setWsFeedback((prev) => ({ ...prev, [nodeId]: { ok: true, text: successMsg } }));
      if (payload.action === 'add' || payload.action === 'add_root') {
        setEditor(null);
      }
      onRefresh();
    } catch (err: any) {
      setWsFeedback((prev) => ({ ...prev, [nodeId]: { ok: false, text: err.message || '操作失败' } }));
    } finally {
      setWsBusyNode('');
    }
  };

  return (
    <div className="page-scroll">
      <div style={{ maxWidth: 880, margin: '0 auto' }}>
        <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', marginBottom: 18 }}>
          <div>
            <h2 style={{ margin: 0, fontSize: 20, letterSpacing: '-0.02em' }}>执行设备与机器人</h2>
            <div style={{ fontSize: 13, color: 'var(--text-secondary)', marginTop: 2 }}>
              Windows 与 Mac 对等接入 NAS 中枢，无需重启即可远程增删工作区或配置代码根目录自动扫描。
            </div>
          </div>
          <div style={{ display: 'flex', gap: 8 }}>
            <button className="btn btn-secondary" onClick={onRefresh}>
              <RefreshCw size={14} /> 刷新
            </button>
            {user.role === 'admin' && (
              <button className="btn btn-primary" disabled={busy} onClick={generateCode}>
                <KeyRound size={14} /> 生成设备配对码
              </button>
            )}
          </div>
        </div>

        {pairing && (
          <div className="panel-card" style={{ borderColor: 'var(--accent)', background: 'var(--accent-soft)' }}>
            <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', marginBottom: 8 }}>
              <strong style={{ color: 'var(--accent)' }}>一次性配对码：{pairing.code}</strong>
              <span style={{ fontSize: 12, color: 'var(--text-secondary)' }}>30 分钟内有效</span>
            </div>
            <div style={{ display: 'flex', gap: 6, marginBottom: 8 }}>
              <button
                className={pairOS === 'mac' ? 'btn btn-primary btn-sm' : 'btn btn-secondary btn-sm'}
                onClick={() => setPairOS('mac')}
              >
                macOS 终端命令
              </button>
              <button
                className={pairOS === 'windows' ? 'btn btn-primary btn-sm' : 'btn btn-secondary btn-sm'}
                onClick={() => setPairOS('windows')}
              >
                Windows PowerShell 命令
              </button>
            </div>
            <div style={{ fontSize: 12.5, marginBottom: 8 }}>
              在目标电脑运行配对命令即可上线（工作区可随时在下方卡片里远程增删，不强制配对时指定）：
            </div>
            <div className="code-block" style={{ marginBottom: 10 }}>
              {pairCmd}
            </div>
            <div style={{ fontSize: 12, color: 'var(--text-secondary)', marginBottom: 10 }}>
              笔记本外出漫游时，可追加云端中转自动切换：<code>{multiHubHint}</code>
            </div>
            <div style={{ display: 'flex', gap: 8 }}>
              <button className="btn btn-primary btn-sm" onClick={copyCmd}>
                {copied ? <Check size={13} /> : <Copy size={13} />} {copied ? '已复制命令' : '复制配对命令'}
              </button>
              <button className="btn btn-secondary btn-sm" onClick={() => setPairing(null)}>
                收起
              </button>
            </div>
          </div>
        )}

        {nodes.length === 0 ? (
          <div className="panel-card" style={{ textAlign: 'center', padding: 40, color: 'var(--text-secondary)' }}>
            <Laptop size={36} style={{ opacity: 0.4, marginBottom: 10 }} />
            <div style={{ fontWeight: 560, color: 'var(--text-primary)', marginBottom: 4 }}>尚未配对任何执行设备</div>
            <div style={{ fontSize: 13 }}>点击右上角「生成设备配对码」，在 Windows 或 Mac 上启动 `baton-runner` 即可接入。</div>
          </div>
        ) : (
          nodes.map((node) => {
            const canManage = user.role === 'admin' || node.owner_user_id === user.id;
            const isEditing = editor?.nodeId === node.id;
            const isWsBusy = wsBusyNode === node.id;
            const fb = wsFeedback[node.id];
            const roots = node.workspace_roots || [];

            return (
              <div key={node.id} className="panel-card">
                <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', marginBottom: 12 }}>
                  <div style={{ display: 'flex', alignItems: 'center', gap: 10 }}>
                    <span className={`dot ${node.online ? 'green' : 'amber'}`} style={{ width: 9, height: 9 }} />
                    <div>
                      <div style={{ fontWeight: 600, fontSize: 15 }}>{node.name}</div>
                      <div style={{ fontSize: 12, color: 'var(--text-secondary)' }}>
                        {node.os || 'unknown'}/{node.arch || '?'} · {node.online ? '在线' : '离线'} · ID: <code>{node.id}</code>
                      </div>
                    </div>
                  </div>
                  {user.role === 'admin' && (
                    <button className="btn btn-danger btn-sm" onClick={() => revoke(node)}>
                      <Trash2 size={13} /> 撤销凭据
                    </button>
                  )}
                </div>

                {/* Remote Workspace & Auto-Scan Roots Manager */}
                <div style={{ marginBottom: 14 }}>
                  <div
                    style={{
                      display: 'flex',
                      justifyContent: 'space-between',
                      alignItems: 'center',
                      flexWrap: 'wrap',
                      gap: 8,
                      marginBottom: 8,
                    }}
                  >
                    <div style={{ fontSize: 12, fontWeight: 600, color: 'var(--text-secondary)', display: 'flex', alignItems: 'center', gap: 5 }}>
                      <Folder size={13} /> 已开放的工作区 ({node.workspaces.length})
                    </div>
                    {canManage && node.online && (
                      <div style={{ display: 'flex', gap: 6, flexWrap: 'wrap' }}>
                        <button
                          className="btn btn-secondary btn-sm"
                          disabled={isWsBusy}
                          onClick={() =>
                            setEditor(
                              isEditing && editor?.mode === 'add'
                                ? null
                                : { nodeId: node.id, mode: 'add', path: '', label: '' },
                            )
                          }
                        >
                          <FolderPlus size={12} /> 添加目录
                        </button>
                        <button
                          className="btn btn-secondary btn-sm"
                          disabled={isWsBusy}
                          onClick={() =>
                            setEditor(
                              isEditing && editor?.mode === 'add_root'
                                ? null
                                : { nodeId: node.id, mode: 'add_root', path: '', label: '' },
                            )
                          }
                        >
                          <FolderSearch size={12} /> 添加代码根目录
                        </button>
                        <button
                          className="btn btn-ghost btn-sm"
                          disabled={isWsBusy}
                          title="立即重新扫描该设备的代码根目录"
                          onClick={() => runWorkspaceAction(node.id, { action: 'refresh' }, '已刷新工作区扫描')}
                        >
                          <RefreshCw size={12} /> 刷新扫描
                        </button>
                      </div>
                    )}
                  </div>

                  {roots.length > 0 && (
                    <div style={{ display: 'flex', flexWrap: 'wrap', alignItems: 'center', gap: 6, marginBottom: 8 }}>
                      <span style={{ fontSize: 11.5, color: 'var(--text-tertiary)' }}>自动扫描根目录：</span>
                      {roots.map((rootPath) => (
                        <span
                          key={rootPath}
                          className="bot-chip"
                          style={{ background: 'var(--accent-soft)', borderColor: 'transparent', fontSize: 11.5 }}
                        >
                          <FolderSearch size={11} style={{ color: 'var(--accent)' }} />
                          <code>{rootPath}</code>
                          {canManage && node.online && (
                            <button
                              className="icon-btn"
                              style={{ width: 16, height: 16 }}
                              title="移除该扫描根目录"
                              disabled={isWsBusy}
                              onClick={() =>
                                runWorkspaceAction(node.id, { action: 'remove_root', path: rootPath }, '已移除扫描根目录')
                              }
                            >
                              <X size={11} />
                            </button>
                          )}
                        </span>
                      ))}
                    </div>
                  )}

                  {node.workspaces.length === 0 ? (
                    <div style={{ fontSize: 12.5, color: 'var(--text-tertiary)' }}>
                      暂未绑定具体项目目录（纯聊天模式下可直接对话；需要读写项目代码时，点上方「添加目录」或「添加代码根目录」即可即时生效）。
                    </div>
                  ) : (
                    <div style={{ display: 'flex', flexWrap: 'wrap', gap: 6 }}>
                      {node.workspaces.map((ws) => (
                        <span key={ws.id} className="bot-chip">
                          <strong>{ws.label}</strong>
                          <span style={{ color: 'var(--text-tertiary)' }}>({ws.id})</span>
                          {ws.auto_discovered && (
                            <span
                              style={{
                                fontSize: 10.5,
                                padding: '0 5px',
                                borderRadius: 99,
                                background: 'var(--bg-hover)',
                                color: 'var(--text-secondary)',
                              }}
                            >
                              自动扫描
                            </span>
                          )}
                          {!ws.auto_discovered && canManage && node.online && (
                            <button
                              className="icon-btn"
                              style={{ width: 16, height: 16 }}
                              title="移除该工作区"
                              disabled={isWsBusy}
                              onClick={() =>
                                runWorkspaceAction(node.id, { action: 'remove', id: ws.id }, `已移除工作区 ${ws.label}`)
                              }
                            >
                              <X size={11} />
                            </button>
                          )}
                        </span>
                      ))}
                    </div>
                  )}

                  {isEditing && editor && (
                    <form
                      onSubmit={(e) => {
                        e.preventDefault();
                        if (!editor.path.trim()) return;
                        runWorkspaceAction(
                          node.id,
                          editor.mode === 'add'
                            ? { action: 'add', path: editor.path.trim(), label: editor.label.trim() }
                            : { action: 'add_root', path: editor.path.trim() },
                          editor.mode === 'add' ? '已添加工作区并立即生效' : '已添加代码根目录并完成自动扫描',
                        );
                      }}
                      style={{
                        marginTop: 10,
                        padding: 10,
                        borderRadius: 10,
                        background: 'var(--bg-subtle)',
                        border: '1px solid var(--border)',
                        display: 'flex',
                        flexWrap: 'wrap',
                        gap: 8,
                        alignItems: 'center',
                      }}
                    >
                      <input
                        className="input"
                        style={{ flex: '2 1 240px', padding: '6px 10px', fontSize: 12.5 }}
                        placeholder={
                          editor.mode === 'add_root'
                            ? node.os === 'windows'
                              ? '代码根目录，例如 E:\\Coding（将自动发现一层子项目）'
                              : '代码根目录，例如 /Users/you/Code（将自动发现一层子项目）'
                            : node.os === 'windows'
                              ? '本机目录绝对路径，例如 D:\\Projects\\MyApp'
                              : '本机目录绝对路径，例如 /Users/you/Projects/MyApp'
                        }
                        value={editor.path}
                        onChange={(e) => setEditor({ ...editor, path: e.target.value })}
                      />
                      {editor.mode === 'add' && (
                        <input
                          className="input"
                          style={{ flex: '1 1 130px', padding: '6px 10px', fontSize: 12.5 }}
                          placeholder="显示名称（可选）"
                          value={editor.label}
                          onChange={(e) => setEditor({ ...editor, label: e.target.value })}
                        />
                      )}
                      <button type="submit" className="btn btn-primary btn-sm" disabled={isWsBusy || !editor.path.trim()}>
                        {isWsBusy ? '下发中…' : '确认添加'}
                      </button>
                      <button type="button" className="btn btn-secondary btn-sm" onClick={() => setEditor(null)}>
                        取消
                      </button>
                    </form>
                  )}

                  {fb && (
                    <div
                      style={{
                        marginTop: 6,
                        fontSize: 12,
                        color: fb.ok ? 'var(--green)' : 'var(--red)',
                      }}
                    >
                      {fb.text}
                    </div>
                  )}
                </div>

                <div>
                  <div style={{ fontSize: 12, fontWeight: 600, color: 'var(--text-secondary)', marginBottom: 6, display: 'flex', alignItems: 'center', gap: 5 }}>
                    <Cpu size={13} /> 可用机器人 ({node.bots.length})
                  </div>
                  <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fill, minmax(240px, 1fr))', gap: 8 }}>
                    {node.bots.map((bot) => (
                      <div
                        key={bot.id}
                        style={{
                          padding: '10px 12px',
                          borderRadius: 11,
                          background: 'var(--bg-subtle)',
                          border: '1px solid var(--border)',
                        }}
                      >
                        <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
                          <strong style={{ fontSize: 13 }}>{bot.name}</strong>
                          <span
                            style={{
                              fontSize: 11,
                              padding: '1px 7px',
                              borderRadius: 99,
                              background: bot.available ? 'var(--green-soft)' : 'var(--bg-hover)',
                              color: bot.available ? 'var(--green)' : 'var(--text-tertiary)',
                            }}
                          >
                            {bot.status_note || (bot.available ? '就绪' : '未安装')}
                          </span>
                        </div>
                        {bot.description && (
                          <div style={{ fontSize: 12, color: 'var(--text-secondary)', marginTop: 4 }}>{bot.description}</div>
                        )}
                      </div>
                    ))}
                  </div>
                </div>
              </div>
            );
          })
        )}
      </div>
    </div>
  );
};
