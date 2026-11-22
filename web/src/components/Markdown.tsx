import React from 'react';

interface MarkdownProps {
  text: string;
}

function renderInline(line: string): React.ReactNode[] {
  const parts: React.ReactNode[] = [];
  const regex = /(`[^`]+`|\*\*[^*]+\*\*)/g;
  let last = 0;
  let m: RegExpExecArray | null;
  let key = 0;

  while ((m = regex.exec(line)) !== null) {
    if (m.index > last) {
      parts.push(line.slice(last, m.index));
    }
    const token = m[0];
    if (token.startsWith('`')) {
      parts.push(<code key={key++}>{token.slice(1, -1)}</code>);
    } else if (token.startsWith('**')) {
      parts.push(<strong key={key++}>{token.slice(2, -2)}</strong>);
    }
    last = m.index + token.length;
  }
  if (last < line.length) {
    parts.push(line.slice(last));
  }
  return parts;
}

export const Markdown: React.FC<MarkdownProps> = ({ text }) => {
  const blocks: React.ReactNode[] = [];
  const segments = text.split(/(```[\s\S]*?```)/g);

  segments.forEach((seg, idx) => {
    if (seg.startsWith('```') && seg.endsWith('```')) {
      const inner = seg.slice(3, -3);
      const nl = inner.indexOf('\n');
      const code = nl >= 0 ? inner.slice(nl + 1) : inner;
      blocks.push(
        <pre key={`code-${idx}`}>
          <code>{code}</code>
        </pre>,
      );
      return;
    }

    const lines = seg.split('\n');
    let listItems: string[] = [];
    const flushList = (key: string) => {
      if (listItems.length > 0) {
        blocks.push(
          <ul key={key}>
            {listItems.map((it, i) => (
              <li key={i}>{renderInline(it)}</li>
            ))}
          </ul>,
        );
        listItems = [];
      }
    };

    lines.forEach((line, lIdx) => {
      const trimmed = line.trim();
      if (trimmed.startsWith('- ') || trimmed.startsWith('* ')) {
        listItems.push(trimmed.slice(2));
        return;
      }
      flushList(`ul-${idx}-${lIdx}`);
      if (!trimmed) return;
      if (trimmed.startsWith('### ')) {
        blocks.push(
          <p key={`h3-${idx}-${lIdx}`} style={{ fontWeight: 650, fontSize: 14, marginTop: 8 }}>
            {renderInline(trimmed.slice(4))}
          </p>,
        );
      } else if (trimmed.startsWith('## ')) {
        blocks.push(
          <p key={`h2-${idx}-${lIdx}`} style={{ fontWeight: 700, fontSize: 15, marginTop: 10 }}>
            {renderInline(trimmed.slice(3))}
          </p>,
        );
      } else {
        blocks.push(<p key={`p-${idx}-${lIdx}`}>{renderInline(line)}</p>);
      }
    });
    flushList(`ul-end-${idx}`);
  });

  return <div className="md-content">{blocks}</div>;
};
