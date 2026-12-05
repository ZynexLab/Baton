import React, { useEffect, useState } from 'react';
import { FileDiff, MessageSquareReply, RotateCcw, SendHorizontal, Square, Terminal, X } from 'lucide-react';
import { api } from '../api';
import type { BotBinding, Message, Task } from '../types';
import { Markdown } from './Markdown';

interface ThreadDrawerProps {
  taskId: string | null;
  roomId: string;
  messages: Message[];
  bindings: BotBinding[];
  onClose: () => void;
  onOpenDiff: (artifactId: string, title: string) => void;
  onSendFollowUp: (binding: BotBinding, taskId: string, instruction: string) => Promise<void>;
}

const stateLabels: Record<string, string> = {
  queued: '排队中',
  dispatched: '已派发',
  running: '执行中',
  waiting_permission: '等待授权',
  completed: '已完成',
  failed: '失败',
  interrupted: '中断待核对',
  cancelled: '已取消',
};

export const ThreadDrawer: React.FC<ThreadDrawerProps> = ({
  taskId,
  messages,
  bindings,
  onClose,
  onOpenDiff,
  onSendFollowUp,
}) => {
  const [task, setTask] = useState<Task | null>(null);
  const [loading, setLoading] = useState(false);
  const [replyText, setReplyText] = useState('');
  const [sending, setSending] = useState(false);

  const load = async () => {
    if (!taskId) return;
    setLoading(true);
    try {
      const t = await api.getTask(taskId);
      setTask(t);
    } catch {
      // ignore
    } finally {
      setLoading(false);
    }
  };

  useEffect(() => {
    if (!taskId) {
      setTask(null);
      return;
    }
    load();
  }, [taskId, messages.length]);

  if (!taskId) return null;

  const threadMessages = messages.filter((m) => m.task_id === taskId);
  const lastAttempt = task?.attempts?.[task.attempts.length - 1];
  const defaultBinding =
    bindings.find((b) => b.id === lastAttempt?.binding_id) ||
    bindings.find((b) => b.bot_id === lastAttempt?.bot_id) ||
    bindings[0];

  const handleFollowUp = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!replyText.trim() || !defaultBinding || sending) return;
    setSending(true);
    try {
      await onSendFollowUp(defaultBinding, taskId, replyText.trim());
      setReplyText('');
      await load();
    } finally {
      setSending(false);
    }
  };

  return (
    <div className="drawer-backdrop" onClick={onClose}>
      <div className="drawer-panel" style={{ width: 'min(580px, 94vw)' }} onClick={(e) => e.stopPropagation()}>
        <div className="drawer-header">
          <div style={{ minWidth: 0 }}>
            <div style={{ fontWeight: 600, display: 'flex', alignItems: 'center', gap: 6 }}>
              <MessageSquareReply size={15} /> 任务子线程
            </div>
            <div style={{ fontSize: 12, color: 'var(--text-secondary)', whiteSpace: 'nowrap', overflow: 'hidden', textOverflow: 'ellipsis' }}>
              {task?.title || taskId}
            </div>
          </div>
          <button className="icon-btn" onClick={onClose}>
            <X size={18} />
          </button>
        </div>

        <div className="drawer-body" style={{ display: 'flex', flexDirection: 'column', gap: 12 }}>
          {loading && !task && <div style={{ color: 'var(--text-secondary)', fontSize: 13 }}>加载线程中…</div>}

          {/* Attempts & Collapsible Logs */}
          {task?.attempts && task.attempts.length > 0 && (
            <div style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>
              <div style={{ fontSize: 12, fontWeight: 600, color: 'var(--text-secondary)' }}>
                执行阶段 ({task.attempts.length})
              </div>
              {task.attempts.map((a) => (
                <div key={a.id} className="panel-card" style={{ padding: 12, marginBottom: 0 }}>
                  <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', gap: 8 }}>
                    <div style={{ fontSize: 13, fontWeight: 600 }}>
                      {a.stage.toUpperCase()} · {a.bot_name || a.bot_id}
                      {a.node_name ? ` (${a.node_name})` : ''}
                    </div>
                    <span
                      className="bot-chip"
                      style={{
                        fontSize: 11,
                        padding: '2px 8px',
                        color: a.state === 'completed' ? 'var(--green)' : a.state === 'failed' ? 'var(--red)' : 'var(--accent)',
                      }}
                    >
                      {stateLabels[a.state] || a.state}
                    </span>
                  </div>
                  {a.instruction && (
                    <div style={{ fontSize: 12, color: 'var(--text-secondary)', marginTop: 4 }}>{a.instruction}</div>
                  )}
                  {a.error_text && (
                    <div style={{ fontSize: 12, color: 'var(--red)', marginTop: 6 }}>错误：{a.error_text}</div>
                  )}
                  {a.logs && (
                    <details style={{ marginTop: 8 }}>
                      <summary style={{ cursor: 'pointer', fontSize: 12, color: 'var(--text-secondary)', display: 'inline-flex', alignItems: 'center', gap: 4 }}>
                        <Terminal size={12} /> 执行过程日志
                      </summary>
                      <div className="code-block" style={{ marginTop: 6, maxHeight: 200, overflowY: 'auto' }}>
                        {a.logs}
                      </div>
                    </details>
                  )}
                  <div style={{ display: 'flex', gap: 6, marginTop: 8, flexWrap: 'wrap' }}>
                    {a.delivery_artifact_id && (
                      <button
                        className="btn btn-secondary btn-sm"
                        onClick={() => onOpenDiff(a.delivery_artifact_id!, `${a.bot_name || a.bot_id} Diff`)}
                      >
                        <FileDiff size={12} /> 查看 Diff
                      </button>
                    )}
                    {['queued', 'dispatched', 'running', 'waiting_permission'].includes(a.state) && (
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
                    {['failed', 'interrupted', 'cancelled'].includes(a.state) && (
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
          )}

          {/* Thread Timeline Messages */}
          <div style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>
            <div style={{ fontSize: 12, fontWeight: 600, color: 'var(--text-secondary)' }}>
              线程对话记录 ({threadMessages.length})
            </div>
            {threadMessages.map((m) => (
              <div
                key={m.id}
                style={{
                  padding: '10px 12px',
                  borderRadius: 12,
                  background: m.sender_type === 'user' ? 'var(--accent-soft)' : 'var(--bg-subtle)',
                  border: '1px solid var(--border)',
                }}
              >
                <div style={{ display: 'flex', justifyContent: 'space-between', fontSize: 11.5, color: 'var(--text-secondary)', marginBottom: 4 }}>
                  <strong>{m.sender_name}</strong>
                  <span>{new Date(m.created_at).toLocaleTimeString('zh-CN', { hour: '2-digit', minute: '2-digit' })}</span>
                </div>
                <Markdown text={m.text} />
              </div>
            ))}
          </div>
        </div>

        {defaultBinding && (
          <form
            onSubmit={handleFollowUp}
            style={{
              padding: '10px 14px',
              borderTop: '1px solid var(--border)',
              background: 'var(--bg-elevated)',
              display: 'flex',
              gap: 8,
            }}
          >
            <input
              className="input"
              placeholder={`接着对 ${defaultBinding.bot_name} 说（续接当前任务上下文）…`}
              value={replyText}
              onChange={(e) => setReplyText(e.target.value)}
            />
            <button type="submit" className="btn btn-primary btn-sm" disabled={sending || !replyText.trim()}>
              <SendHorizontal size={13} /> 发送
            </button>
          </form>
        )}
      </div>
    </div>
  );
};
