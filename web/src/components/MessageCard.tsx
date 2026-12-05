import React, { useState } from 'react';
import {
  CheckCircle2,
  Download,
  ExternalLink,
  FileDiff,
  FileText,
  GitBranch,
  MessageSquareReply,
  Play,
  Plus,
  RefreshCw,
  RotateCcw,
  ShieldAlert,
  Sparkles,
  TrendingDown,
  TrendingUp,
} from 'lucide-react';
import { api } from '../api';
import type { BotBinding, EmojiEntry, Message, NodeDevice } from '../types';
import { Markdown } from './Markdown';

interface MessageCardProps {
  msg: Message;
  isMine: boolean;
  emojis: EmojiEntry[];
  bindings: BotBinding[];
  nodes?: NodeDevice[];
  onReact: (msgId: string, emoji: string, present: boolean) => void;
  onOpenImage: (url: string, name: string) => void;
  onOpenDiff: (artifactId: string, title: string) => void;
  onHandoff: (msg: Message, binding: BotBinding) => void;
  onContinueTask: (msg: Message) => void;
  onOpenThread?: (taskId: string) => void;
  onRetryAttempt: (attemptId: string) => void;
  onDecidePermission: (permId: string, optionId: string) => Promise<void>;
  onSyncToNode?: (nodeId: string, repoName: string, branch: string) => Promise<void>;
}

function formatFileSize(bytes: number): string {
  if (!bytes || bytes < 0) return '0 B';
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`;
  return `${(bytes / (1024 * 1024)).toFixed(2)} MB`;
}

function formatTime(iso: string) {
  try {
    return new Date(iso).toLocaleTimeString('zh-CN', { hour: '2-digit', minute: '2-digit' });
  } catch {
    return '';
  }
}

export const MessageCard: React.FC<MessageCardProps> = ({
  msg,
  isMine,
  emojis,
  bindings,
  nodes = [],
  onReact,
  onOpenImage,
  onOpenDiff,
  onHandoff,
  onContinueTask,
  onOpenThread,
  onRetryAttempt,
  onDecidePermission,
  onSyncToNode,
}) => {
  const [pickerOpen, setPickerOpen] = useState(false);
  const [deciding, setDeciding] = useState(false);
  const [syncingNodeId, setSyncingNodeId] = useState('');

  const meta = msg.metadata || {};
  const imageAttachments = msg.attachments.filter((a) => a.kind === 'image');
  const fileAttachments = msg.attachments.filter((a) => a.kind !== 'image' && a.kind !== 'diff');
  const diffAttachment =
    msg.attachments.find((a) => a.kind === 'diff') ||
    (meta.delivery_artifact_id ? { id: meta.delivery_artifact_id, name: 'changes.diff' } : null);

  const renderFileAttachments = () => {
    if (fileAttachments.length === 0) return null;
    return (
      <div className="file-att-list">
        {fileAttachments.map((att) => (
          <a
            key={att.id}
            className="file-att-card"
            href={api.attachmentUrl(att.id, true)}
            download={att.name}
            target="_blank"
            rel="noreferrer"
          >
            <FileText size={18} style={{ flexShrink: 0, color: 'var(--accent)' }} />
            <div style={{ minWidth: 0, flex: 1 }}>
              <div className="file-att-name">{att.name}</div>
              <div className="file-att-meta">{formatFileSize(att.size)}</div>
            </div>
            <Download size={14} style={{ flexShrink: 0, opacity: 0.7 }} />
          </a>
        ))}
      </div>
    );
  };

  const execBindings = bindings.filter((b) => b.bot_kind === 'dsh' || b.bot_kind === 'antigravity' || b.bot_kind === 'script');
  const deviceLabel = [meta.node_name, meta.workspace_label].filter(Boolean).join(' · ');

  const renderBody = () => {
    // 1. Quote Card (Longbridge)
    if (msg.kind === 'quote' && meta.symbol) {
      const pct = Number(meta.percent ?? 0);
      const isUp = pct >= 0;
      return (
        <div className="quote-card">
          <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'baseline', marginBottom: 6 }}>
            <div>
              <strong style={{ fontSize: 15 }}>{meta.name || meta.symbol}</strong>
              <span style={{ marginLeft: 6, fontSize: 12, color: 'var(--text-tertiary)' }}>{meta.symbol}</span>
            </div>
            <span
              style={{
                display: 'inline-flex',
                alignItems: 'center',
                gap: 3,
                padding: '2px 7px',
                borderRadius: 99,
                fontSize: 12,
                fontWeight: 600,
                background: isUp ? 'var(--green-soft)' : 'var(--red-soft)',
                color: isUp ? 'var(--green)' : 'var(--red)',
              }}
            >
              {isUp ? <TrendingUp size={12} /> : <TrendingDown size={12} />}
              {isUp ? '+' : ''}
              {pct.toFixed(2)}%
            </span>
          </div>
          <div className="quote-price">
            {meta.last} <span style={{ fontSize: 13, fontWeight: 500, color: 'var(--text-secondary)' }}>{meta.currency}</span>
          </div>
          <div style={{ marginTop: 8, fontSize: 11.5, color: 'var(--text-tertiary)', display: 'flex', justifyContent: 'space-between' }}>
            <span>昨收 {meta.prev_close ?? '--'}</span>
            <span>查询于 {meta.queried_at ? formatTime(meta.queried_at) : formatTime(msg.created_at)}</span>
          </div>
          {meta.command && (
            <details style={{ marginTop: 8, fontSize: 11.5, color: 'var(--text-secondary)' }}>
              <summary style={{ cursor: 'pointer' }}>调用细节</summary>
              <div className="code-block" style={{ marginTop: 4 }}>
                {meta.command}
              </div>
            </details>
          )}
        </div>
      );
    }

    // 2. Permission Card (Interactive Tool Approval)
    if (msg.kind === 'permission' && msg.permission) {
      const p = msg.permission;
      const pending = p.status === 'pending';
      return (
        <div className="rich-card permission">
          <div className="rich-card-header">
            <span style={{ display: 'flex', alignItems: 'center', gap: 6 }}>
              <ShieldAlert size={15} /> 工具执行授权 · {p.title}
            </span>
            <span style={{ fontSize: 11.5, fontWeight: 500 }}>
              {pending ? '等待审批' : p.status === 'resolved' ? `已由 ${p.resolved_by_name || '成员'} 处理` : '已取消'}
            </span>
          </div>
          <div className="rich-card-body">
            {p.tool_name && (
              <div style={{ fontSize: 12, color: 'var(--text-secondary)', marginBottom: 6 }}>
                工具：<code>{p.tool_name}</code>
              </div>
            )}
            {p.arguments && <div className="code-block">{p.arguments}</div>}
          </div>
          <div className="rich-card-footer">
            {pending ? (
              p.options.map((opt) => (
                <button
                  key={opt.option_id}
                  className={opt.kind?.includes('allow') ? 'btn btn-primary btn-sm' : 'btn btn-secondary btn-sm'}
                  disabled={deciding}
                  onClick={async () => {
                    setDeciding(true);
                    try {
                      await onDecidePermission(p.id, opt.option_id);
                    } finally {
                      setDeciding(false);
                    }
                  }}
                >
                  {opt.name}
                </button>
              ))
            ) : (
              <span style={{ fontSize: 12, color: 'var(--text-secondary)' }}>
                决定结果：{p.options.find((o) => o.option_id === p.chosen_option_id)?.name || p.chosen_option_id || p.status}
              </span>
            )}
          </div>
        </div>
      );
    }

    // 3. Plan / Delivery / Review / Receipt / Status Rich Cards
    if (['plan', 'delivery', 'review', 'receipt', 'status'].includes(msg.kind)) {
      const titles: Record<string, string> = {
        plan: '实施方案',
        delivery: '执行交付',
        review: '代码审核结论',
        receipt: '设备连通回执',
        status: meta.state === 'interrupted' ? '执行中断 · 待核对' : '任务状态',
      };
      return (
        <div className={`rich-card ${msg.kind}`}>
          <div className="rich-card-header">
            <span style={{ display: 'flex', alignItems: 'center', gap: 6 }}>
              {msg.kind === 'receipt' ? <CheckCircle2 size={15} /> : <Sparkles size={15} />}
              {titles[msg.kind]}
            </span>
            {deviceLabel && <span style={{ fontSize: 11.5, fontWeight: 500, opacity: 0.85 }}>{deviceLabel}</span>}
          </div>
          <div className="rich-card-body">
            <Markdown text={msg.text} />
            {meta.content && msg.kind === 'receipt' && (
              <div className="code-block" style={{ marginTop: 8 }}>
                {meta.content}
              </div>
            )}
            {meta.diff_summary && (
              <div style={{ marginTop: 8, fontSize: 12, color: 'var(--text-secondary)' }}>改动概览：{meta.diff_summary}</div>
            )}
            {meta.gitea_branch && (
              <div className="gitea-sync-pill">
                <GitBranch size={12} />
                <span>
                  私有 Gitea：<code>{meta.gitea_repo ? `${meta.gitea_repo}@` : ''}{meta.gitea_branch}</code>
                  {meta.gitea_commit ? ` (${meta.gitea_commit})` : ''}
                </span>
              </div>
            )}
            {imageAttachments.length > 0 && (
              <div className="img-grid">
                {imageAttachments.map((att) => (
                  <img
                    key={att.id}
                    src={api.attachmentUrl(att.id)}
                    alt={att.name}
                    className="img-thumb"
                    onClick={() => onOpenImage(api.attachmentUrl(att.id), att.name)}
                  />
                ))}
              </div>
            )}
            {renderFileAttachments()}
          </div>
          <div className="rich-card-footer">
            {msg.kind === 'plan' &&
              execBindings.map((b) => (
                <button key={b.id} className="btn btn-primary btn-sm" onClick={() => onHandoff(msg, b)}>
                  <Play size={12} /> 交给 {b.bot_name} · {b.node_name}
                </button>
              ))}
            {diffAttachment && (
              <button
                className="btn btn-secondary btn-sm"
                onClick={() => onOpenDiff(diffAttachment.id, `${msg.sender_name} 的改动 Diff`)}
              >
                <FileDiff size={13} /> 查看改动 Diff
              </button>
            )}
            {meta.gitea_url && (
              <a
                className="btn btn-secondary btn-sm"
                href={meta.gitea_url}
                target="_blank"
                rel="noreferrer"
                style={{ textDecoration: 'none' }}
              >
                <ExternalLink size={12} /> 在 Gitea 查看
              </a>
            )}
            {meta.gitea_branch &&
              meta.gitea_repo &&
              onSyncToNode &&
              nodes
                .filter((n) => n.online && n.name !== meta.node_name)
                .map((targetNode) => (
                  <button
                    key={targetNode.id}
                    className="btn btn-primary btn-sm"
                    disabled={syncingNodeId === targetNode.id}
                    onClick={async () => {
                      setSyncingNodeId(targetNode.id);
                      try {
                        await onSyncToNode(targetNode.id, meta.gitea_repo, meta.gitea_branch);
                      } finally {
                        setSyncingNodeId('');
                      }
                    }}
                  >
                    <RefreshCw size={12} /> {syncingNodeId === targetNode.id ? '同步中…' : `同步到 ${targetNode.name}`}
                  </button>
                ))}
            {msg.task_id && onOpenThread && (
              <button className="btn btn-secondary btn-sm" onClick={() => onOpenThread(msg.task_id!)}>
                <GitBranch size={13} /> 任务线程
              </button>
            )}
            {msg.task_id && (
              <button className="btn btn-secondary btn-sm" onClick={() => onContinueTask(msg)}>
                <MessageSquareReply size={13} /> 接着说
              </button>
            )}
            {msg.attempt_id && (msg.kind === 'status' || meta.state === 'failed' || meta.state === 'interrupted') && (
              <button className="btn btn-secondary btn-sm" onClick={() => onRetryAttempt(msg.attempt_id!)}>
                <RotateCcw size={13} /> 重试本阶段
              </button>
            )}
          </div>
        </div>
      );
    }

    // 4. Plain Text / Image Bubble
    return (
      <div className="bubble plain">
        {meta.bot_name && (
          <div
            style={{
              fontSize: 11.5,
              marginBottom: 4,
              opacity: isMine ? 0.85 : 0.75,
              display: 'flex',
              alignItems: 'center',
              gap: 5,
            }}
          >
            <span>
              → {meta.bot_name}
              {meta.node_name ? ` · ${meta.node_name}` : ''}
              {meta.workspace_label ? ` · ${meta.workspace_label}` : ''}
            </span>
          </div>
        )}
        {meta.proactive && (
          <div style={{ fontSize: 11, marginBottom: 4, color: 'var(--accent)', fontWeight: 600 }}>
            ● Agent 主动汇报{meta.node_name ? ` · ${meta.node_name}` : ''}
          </div>
        )}
        {msg.text && <Markdown text={msg.text} />}
        {imageAttachments.length > 0 && (
          <div className="img-grid">
            {imageAttachments.map((att) => (
              <img
                key={att.id}
                src={api.attachmentUrl(att.id)}
                alt={att.name}
                className="img-thumb"
                onClick={() => onOpenImage(api.attachmentUrl(att.id), att.name)}
              />
            ))}
          </div>
        )}
        {renderFileAttachments()}
      </div>
    );
  };

  return (
    <div className={`msg-row ${isMine ? 'mine' : ''}`} id={`msg-${msg.id}`}>
      {!isMine && (
        <div
          className="avatar sm"
          style={{
            background:
              msg.sender_type === 'bot'
                ? 'linear-gradient(135deg, #5856D6, #007AFF)'
                : msg.avatar_color || '#007AFF',
          }}
        >
          {msg.sender_name.slice(0, 1).toUpperCase()}
        </div>
      )}
      <div className="msg-body-col">
        <div className="msg-meta">
          {!isMine && <span className="msg-sender">{msg.sender_name}</span>}
          <span>{formatTime(msg.created_at)}</span>
        </div>

        {renderBody()}

        <div className="reactions-bar">
          {msg.reactions.map((r) => (
            <button
              key={r.emoji}
              className={`reaction-pill ${r.mine ? 'mine' : ''}`}
              onClick={() => onReact(msg.id, r.emoji, !r.mine)}
            >
              <span>{r.emoji}</span>
              <span>{r.count}</span>
            </button>
          ))}
          <button
            className="reaction-add"
            title="添加表情回应"
            onClick={() => setPickerOpen((v) => !v)}
          >
            <Plus size={13} />
          </button>
          {pickerOpen && (
            <div className="emoji-popover" onMouseLeave={() => setPickerOpen(false)}>
              {emojis.map((e) => {
                const mine = msg.reactions.some((r) => r.emoji === e.symbol && r.mine);
                return (
                  <button
                    key={e.symbol}
                    className="emoji-btn"
                    title={e.label}
                    onClick={() => {
                      onReact(msg.id, e.symbol, !mine);
                      setPickerOpen(false);
                    }}
                  >
                    {e.symbol}
                  </button>
                );
              })}
            </div>
          )}
        </div>
      </div>
    </div>
  );
};
