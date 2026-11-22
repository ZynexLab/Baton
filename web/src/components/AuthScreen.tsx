import React, { useState } from 'react';
import { Globe, Server, Wifi } from 'lucide-react';
import { api, getEndpoints, saveEndpoints } from '../api';
import type { ServerInfo, User } from '../types';

interface AuthScreenProps {
  serverInfo: ServerInfo | null;
  connectError: string;
  onRetryConnect: () => void;
  onAuthenticated: (user: User, token: string) => void;
}

export const AuthScreen: React.FC<AuthScreenProps> = ({
  serverInfo,
  connectError,
  onRetryConnect,
  onAuthenticated,
}) => {
  const initialMode = serverInfo?.setup_required ? 'setup' : 'login';
  const [mode, setMode] = useState<'setup' | 'login' | 'register'>(initialMode);
  const [showEndpoints, setShowEndpoints] = useState(!serverInfo);

  const ep = getEndpoints();
  const [lanUrl, setLanUrl] = useState(ep.lanUrl);
  const [relayUrl, setRelayUrl] = useState(ep.relayUrl);

  const [username, setUsername] = useState('');
  const [displayName, setDisplayName] = useState('');
  const [password, setPassword] = useState('');
  const [inviteCode, setInviteCode] = useState('');
  const [deviceName, setDeviceName] = useState(() => {
    const ua = navigator.userAgent;
    if (ua.includes('Macintosh')) return 'Mac 客户端';
    if (ua.includes('Windows')) return 'Windows 客户端';
    return '浏览器';
  });
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');

  React.useEffect(() => {
    if (serverInfo?.setup_required) setMode('setup');
    else if (mode === 'setup') setMode('login');
  }, [serverInfo?.setup_required]);

  const handleSaveEndpoints = () => {
    saveEndpoints({ lanUrl, relayUrl });
    setShowEndpoints(false);
    onRetryConnect();
  };

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    setError('');
    setBusy(true);
    try {
      let res;
      if (mode === 'setup') {
        res = await api.setupAdmin(username, displayName || username, password, deviceName);
      } else if (mode === 'register') {
        res = await api.register(inviteCode, username, displayName || username, password, deviceName);
      } else {
        res = await api.login(username, password, deviceName);
      }
      onAuthenticated(res.user, res.token);
    } catch (err: any) {
      setError(err.message || '操作失败');
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="auth-page">
      <div className="auth-card">
        <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', marginBottom: 18 }}>
          <div className="brand-mark" style={{ fontSize: 18 }}>
            <div className="brand-icon" style={{ width: 34, height: 34, fontSize: 16 }}>B</div>
            <div>
              <div>{serverInfo?.instance_name || 'Baton'}</div>
              <div style={{ fontSize: 11.5, fontWeight: 400, color: 'var(--text-secondary)' }}>
                自托管局域网 IM · 跨设备 Agent 接力台
              </div>
            </div>
          </div>
          <button
            className="btn btn-secondary btn-sm"
            onClick={() => setShowEndpoints((v) => !v)}
            title="配置局域网与云端中转地址"
          >
            <Server size={13} /> 服务器
          </button>
        </div>

        {connectError && (
          <div
            style={{
              padding: '10px 12px',
              borderRadius: 10,
              background: 'var(--red-soft)',
              color: 'var(--red)',
              fontSize: 12.5,
              marginBottom: 14,
            }}
          >
            {connectError}
          </div>
        )}

        {showEndpoints && (
          <div className="panel-card" style={{ padding: 14, marginBottom: 16 }}>
            <div style={{ fontWeight: 600, fontSize: 13, marginBottom: 10 }}>双地址连接配置</div>
            <div className="field">
              <label style={{ display: 'flex', alignItems: 'center', gap: 5 }}>
                <Wifi size={12} /> 局域网 Hub 地址（优先直连）
              </label>
              <input
                className="input"
                placeholder="例如 http://192.168.1.10:8870（同源访问可留空）"
                value={lanUrl}
                onChange={(e) => setLanUrl(e.target.value)}
              />
            </div>
            <div className="field">
              <label style={{ display: 'flex', alignItems: 'center', gap: 5 }}>
                <Globe size={12} /> 云服务器中转地址（外网自动切换）
              </label>
              <input
                className="input"
                placeholder="例如 https://im.yourdomain.com"
                value={relayUrl}
                onChange={(e) => setRelayUrl(e.target.value)}
              />
            </div>
            <button className="btn btn-primary btn-sm" style={{ width: '100%' }} onClick={handleSaveEndpoints}>
              保存并重连
            </button>
          </div>
        )}

        {serverInfo && (
          <>
            {!serverInfo.setup_required && (
              <div className="segmented" style={{ margin: '0 0 16px', gridTemplateColumns: '1fr 1fr' }}>
                <button className={mode === 'login' ? 'active' : ''} onClick={() => setMode('login')}>
                  登录账号
                </button>
                <button className={mode === 'register' ? 'active' : ''} onClick={() => setMode('register')}>
                  邀请码注册
                </button>
              </div>
            )}

            {serverInfo.setup_required && (
              <div
                style={{
                  padding: '10px 12px',
                  borderRadius: 10,
                  background: 'var(--accent-soft)',
                  color: 'var(--accent)',
                  fontSize: 12.5,
                  marginBottom: 14,
                }}
              >
                首次启动实例：请创建第一个管理员账号。
              </div>
            )}

            <form onSubmit={handleSubmit}>
              {mode === 'register' && (
                <div className="field">
                  <label>一次性邀请码</label>
                  <input
                    className="input"
                    required
                    placeholder="例如 A1B2-C3D4"
                    value={inviteCode}
                    onChange={(e) => setInviteCode(e.target.value)}
                  />
                </div>
              )}

              <div className="field">
                <label>用户名</label>
                <input
                  className="input"
                  required
                  minLength={2}
                  placeholder="小写字母或数字，例如 chen"
                  value={username}
                  onChange={(e) => setUsername(e.target.value)}
                />
              </div>

              {(mode === 'setup' || mode === 'register') && (
                <div className="field">
                  <label>显示昵称</label>
                  <input
                    className="input"
                    placeholder="群聊中展示的名字"
                    value={displayName}
                    onChange={(e) => setDisplayName(e.target.value)}
                  />
                </div>
              )}

              <div className="field">
                <label>密码</label>
                <input
                  className="input"
                  type="password"
                  required
                  minLength={6}
                  placeholder="至少 6 位"
                  value={password}
                  onChange={(e) => setPassword(e.target.value)}
                />
              </div>

              <div className="field">
                <label>当前设备名称</label>
                <input className="input" value={deviceName} onChange={(e) => setDeviceName(e.target.value)} />
              </div>

              {error && <div style={{ color: 'var(--red)', fontSize: 12.5, marginBottom: 10 }}>{error}</div>}

              <button className="btn btn-primary" type="submit" disabled={busy} style={{ width: '100%', padding: '10px' }}>
                {busy
                  ? '处理中…'
                  : mode === 'setup'
                    ? '创建管理员并进入 Baton'
                    : mode === 'register'
                      ? '使用邀请码加入'
                      : '登录'}
              </button>
            </form>
          </>
        )}
      </div>
    </div>
  );
};
