import React, { useState } from 'react';
import { Check, Copy, Cpu, Folder, KeyRound, Laptop, RefreshCw, Trash2 } from 'lucide-react';
import { api } from '../api';
import type { NodeDevice, User } from '../types';

interface DevicesViewProps {
  nodes: NodeDevice[];
  user: User;
  onRefresh: () => void;
}

export const DevicesView: React.FC<DevicesViewProps> = ({ nodes, user, onRefresh }) => {
  const [pairing, setPairing] = useState<{ code: string; expires_at: string } | null>(null);
  const [copied, setCopied] = useState(false);
  const [busy, setBusy] = useState(false);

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
    ? `baton-runner pair --hub "${hubHint}" --code ${pairing.code} --name "书房 Windows" --workspace "im=个人IM:E:\\Coding\\IM"`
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

  return (
    <div className="page-scroll">
      <div style={{ maxWidth: 880, margin: '0 auto' }}>
        <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', marginBottom: 18 }}>
          <div>
            <h2 style={{ margin: 0, fontSize: 20, letterSpacing: '-0.02em' }}>执行设备与机器人</h2>
            <div style={{ fontSize: 13, color: 'var(--text-secondary)', marginTop: 2 }}>
              在拥有项目目录或本地 Agent（Codex / DSH / Antigravity / 自定义 bot.yaml）的电脑上运行 Runner。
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
            <div style={{ fontSize: 12.5, marginBottom: 8 }}>
              在目标电脑（如 Windows 或另一台 Mac）终端执行下面命令完成配对：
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
          nodes.map((node) => (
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

              <div style={{ marginBottom: 12 }}>
                <div style={{ fontSize: 12, fontWeight: 600, color: 'var(--text-secondary)', marginBottom: 6, display: 'flex', alignItems: 'center', gap: 5 }}>
                  <Folder size={13} /> 已开放的工作区 ({node.workspaces.length})
                </div>
                {node.workspaces.length === 0 ? (
                  <div style={{ fontSize: 12.5, color: 'var(--text-tertiary)' }}>
                    尚未开放本地目录。可在该设备运行 <code>baton-runner add-workspace --path &lt;目录&gt;</code>
                  </div>
                ) : (
                  <div style={{ display: 'flex', flexWrap: 'wrap', gap: 6 }}>
                    {node.workspaces.map((ws) => (
                      <span key={ws.id} className="bot-chip">
                        <strong>{ws.label}</strong>
                        <span style={{ color: 'var(--text-tertiary)' }}>({ws.id})</span>
                      </span>
                    ))}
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
          ))
        )}
      </div>
    </div>
  );
};
