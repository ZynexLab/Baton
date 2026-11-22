import React, { useEffect, useState } from 'react';
import { Download, FileDiff, X } from 'lucide-react';
import { api } from '../api';

interface DiffDrawerProps {
  artifactId: string | null;
  title?: string;
  onClose: () => void;
}

export const DiffDrawer: React.FC<DiffDrawerProps> = ({ artifactId, title, onClose }) => {
  const [content, setContent] = useState<string>('');
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState('');

  useEffect(() => {
    if (!artifactId) return;
    setLoading(true);
    setError('');
    api
      .fetchAttachmentText(artifactId)
      .then((txt) => setContent(txt))
      .catch((e) => setError(e.message || '加载改动失败'))
      .finally(() => setLoading(false));
  }, [artifactId]);

  if (!artifactId) return null;

  const lines = content.split('\n');

  return (
    <div className="drawer-backdrop" onClick={onClose}>
      <div className="drawer-panel" onClick={(e) => e.stopPropagation()}>
        <div className="stage-header">
          <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
            <FileDiff size={18} color="var(--accent)" />
            <strong>{title || '代码改动 Diff'}</strong>
          </div>
          <div style={{ display: 'flex', gap: 8 }}>
            <a
              className="btn btn-secondary btn-sm"
              href={api.attachmentUrl(artifactId, true)}
              download
              style={{ textDecoration: 'none' }}
            >
              <Download size={14} /> 下载 .diff
            </a>
            <button className="icon-btn" onClick={onClose} title="关闭">
              <X size={18} />
            </button>
          </div>
        </div>

        <div style={{ flex: 1, overflowY: 'auto', paddingBottom: 24 }}>
          {loading && <div style={{ padding: 24, color: 'var(--text-secondary)' }}>正在加载改动记录…</div>}
          {error && <div style={{ padding: 24, color: 'var(--red)' }}>{error}</div>}
          {!loading &&
            !error &&
            lines.map((line, i) => {
              let cls = 'diff-line';
              if (line.startsWith('diff --')) cls += ' file';
              else if (line.startsWith('@@')) cls += ' hunk';
              else if (line.startsWith('+') && !line.startsWith('+++')) cls += ' add';
              else if (line.startsWith('-') && !line.startsWith('---')) cls += ' del';
              return (
                <div key={i} className={cls}>
                  {line || ' '}
                </div>
              );
            })}
        </div>
      </div>
    </div>
  );
};
