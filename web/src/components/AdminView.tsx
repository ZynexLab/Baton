import React, { useEffect, useState } from 'react';
import { Globe, LogOut, Moon, Plus, Server, Smartphone, Sun, Trash2, UserPlus, Wifi } from 'lucide-react';
import { api, getEndpoints, saveEndpoints } from '../api';
import type { Invite, ServerInfo, SessionInfo, User } from '../types';

interface AdminViewProps {
  user: User;
  serverInfo: ServerInfo | null;
  theme: 'system' | 'light' | 'dark';
  onChangeTheme: (t: 'system' | 'light' | 'dark') => void;
  onLogout: () => void;
  onReconnect: () => void;
}

export const AdminView: React.FC<AdminViewProps> = ({
  user,
  serverInfo,
  theme,
  onChangeTheme,
  onLogout,
  onReconnect,
}) => {
  const [invites, setInvites] = useState<Invite[]>([]);
  const [sessions, setSessions] = useState<SessionInfo[]>([]);
  const ep = getEndpoints();
  const [lanUrl, setLanUrl] = useState(ep.lanUrl);
  const [relayUrl, setRelayUrl] = useState(ep.relayUrl);
  const [savedMsg, setSavedMsg] = useState('');

  const load = async () => {
    try {
      const s = await api.listSessions();
      setSessions(s.sessions || []);
      if (user.role === 'admin') {
        const inv = await api.listInvites();
        setInvites(inv.invites || []);
      }
    } catch {
      // ignore
    }
  };

  useEffect(() => {
    load();
  }, []);

  const createInvite = async () => {
    await api.createInvite('member', 72);
    load();
  };

  const deleteInvite = async (code: string) => {
    await api.deleteInvite(code);
    load();
  };

  const revokeSession = async (id: string) => {
    await api.revokeSession(id);
    load();
  };

  const handleSaveEndpoints = () => {
    saveEndpoints({ lanUrl, relayUrl });
    setSavedMsg('已保存，正在重新探测连接…');
    onReconnect();
    setTimeout(() => setSavedMsg(''), 2500);
  };

  return (
    <div className="page-scroll">
      <div style={{ maxWidth: 820, margin: '0 auto' }}>
        <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', marginBottom: 18 }}>
          <div>
            <h2 style={{ margin: 0, fontSize: 20, letterSpacing: '-0.02em' }}>设置与实例管理</h2>
            <div style={{ fontSize: 13, color: 'var(--text-secondary)' }}>
              当前登录：{user.display_name} (@{user.username}) · {user.role === 'admin' ? '管理员' : '成员'}
            </div>
          </div>
          <button className="btn btn-danger" onClick={onLogout}>
            <LogOut size={14} /> 退出登录
          </button>
        </div>

        {/* Appearance */}
        <div className="panel-card">
          <div style={{ fontWeight: 600, marginBottom: 10 }}>外观主题</div>
          <div style={{ display: 'flex', gap: 8 }}>
            {[
              { id: 'system', label: '跟随系统', icon: <Server size={13} /> },
              { id: 'light', label: '浅色', icon: <Sun size={13} /> },
              { id: 'dark', label: '深色', icon: <Moon size={13} /> },
            ].map((item) => (
              <button
                key={item.id}
                className={theme === item.id ? 'btn btn-primary btn-sm' : 'btn btn-secondary btn-sm'}
                onClick={() => onChangeTheme(item.id as any)}
              >
                {item.icon} {item.label}
              </button>
            ))}
          </div>
        </div>

        {/* Dual-URL Network & Relay */}
        <div className="panel-card">
          <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', marginBottom: 10 }}>
            <strong>网络与云端中转配置</strong>
            <span className="conn-pill">
              <span className={`dot ${serverInfo?.relay_connected ? 'green' : 'amber'}`} />
              云端中转：{serverInfo?.relay_connected ? '已连入 Relay' : '未配置或离线'}
            </span>
          </div>
          <div className="field">
            <label style={{ display: 'flex', alignItems: 'center', gap: 5 }}>
              <Wifi size={12} /> 局域网 Hub 地址（在家优先直连）
            </label>
            <input
              className="input"
              placeholder="例如 http://192.168.1.10:8870"
              value={lanUrl}
              onChange={(e) => setLanUrl(e.target.value)}
            />
          </div>
          <div className="field">
            <label style={{ display: 'flex', alignItems: 'center', gap: 5 }}>
              <Globe size={12} /> 云服务器中转地址（外网自动回退）
            </label>
            <input
              className="input"
              placeholder="例如 https://im.yourdomain.com"
              value={relayUrl}
              onChange={(e) => setRelayUrl(e.target.value)}
            />
          </div>
          <div style={{ display: 'flex', alignItems: 'center', gap: 10 }}>
            <button className="btn btn-primary btn-sm" onClick={handleSaveEndpoints}>
              保存并重连
            </button>
            {savedMsg && <span style={{ fontSize: 12.5, color: 'var(--green)' }}>{savedMsg}</span>}
          </div>
        </div>

        {/* Invites (Admin only) */}
        {user.role === 'admin' && (
          <div className="panel-card">
            <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', marginBottom: 12 }}>
              <strong style={{ display: 'flex', alignItems: 'center', gap: 6 }}>
                <UserPlus size={15} /> 一次性成员邀请码
              </strong>
              <button className="btn btn-primary btn-sm" onClick={createInvite}>
                <Plus size={13} /> 生成邀请码
              </button>
            </div>
            {invites.length === 0 ? (
              <div style={{ fontSize: 13, color: 'var(--text-tertiary)' }}>暂无邀请码。生成后发给家人或团队成员即可注册加入。</div>
            ) : (
              <div style={{ display: 'flex', flexDirection: 'column', gap: 6 }}>
                {invites.map((inv) => (
                  <div
                    key={inv.code}
                    style={{
                      display: 'flex',
                      justifyContent: 'space-between',
                      alignItems: 'center',
                      padding: '8px 10px',
                      borderRadius: 10,
                      background: 'var(--bg-subtle)',
                    }}
                  >
                    <div>
                      <code style={{ fontWeight: 700, fontSize: 13.5 }}>{inv.code}</code>
                      <span style={{ marginLeft: 10, fontSize: 12, color: 'var(--text-secondary)' }}>
                        {inv.used_by ? '已使用' : `有效至 ${new Date(inv.expires_at).toLocaleString('zh-CN')}`}
                      </span>
                    </div>
                    <button className="icon-btn" onClick={() => deleteInvite(inv.code)} title="删除">
                      <Trash2 size={14} />
                    </button>
                  </div>
                ))}
              </div>
            )}
          </div>
        )}

        {/* Active Sessions */}
        <div className="panel-card">
          <strong style={{ display: 'flex', alignItems: 'center', gap: 6, marginBottom: 12 }}>
            <Smartphone size={15} /> 已登录设备 ({sessions.length})
          </strong>
          <div style={{ display: 'flex', flexDirection: 'column', gap: 6 }}>
            {sessions.map((s) => (
              <div
                key={s.id}
                style={{
                  display: 'flex',
                  justifyContent: 'space-between',
                  alignItems: 'center',
                  padding: '8px 10px',
                  borderRadius: 10,
                  background: 'var(--bg-subtle)',
                }}
              >
                <div>
                  <span style={{ fontWeight: 560 }}>{s.device_name}</span>
                  {s.current && (
                    <span style={{ marginLeft: 8, fontSize: 11, color: 'var(--accent)', fontWeight: 600 }}>当前设备</span>
                  )}
                  <div style={{ fontSize: 11.5, color: 'var(--text-tertiary)' }}>
                    最近活跃：{new Date(s.last_seen_at).toLocaleString('zh-CN')}
                  </div>
                </div>
                {!s.current && (
                  <button className="btn btn-secondary btn-sm" onClick={() => revokeSession(s.id)}>
                    下线
                  </button>
                )}
              </div>
            ))}
          </div>
        </div>
      </div>
    </div>
  );
};
