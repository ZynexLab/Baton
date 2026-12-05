import React, { useEffect, useState } from 'react';
import { Bell, BellOff, Cpu, Globe, LogOut, Moon, Play, Plus, Power, Server, Smartphone, Square, Sun, Trash2, UserPlus, Wifi } from 'lucide-react';
import { api, getEndpoints, saveEndpoints } from '../api';
import {
  disableNativePush,
  enableNativePush,
  getNativePushState,
  invokeTauri,
  isTauriApp,
  type PushSupportState,
} from '../notifications';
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
  const [pushState, setPushState] = useState<PushSupportState>('ready');
  const [pushMsg, setPushMsg] = useState('');
  const [pushBusy, setPushBusy] = useState(false);

  // Tauri desktop native capabilities
  const tauriDesktop = isTauriApp();
  const [autostartEnabled, setAutostartEnabled] = useState(false);
  const [runnerStatus, setRunnerStatus] = useState<{ running: boolean; pid?: number; binary?: string; detail?: string } | null>(null);
  const [runnerBusy, setRunnerBusy] = useState(false);

  const loadDesktopState = async () => {
    if (!tauriDesktop) return;
    const auto = await invokeTauri<{ enabled: boolean }>('get_autostart_status');
    if (auto) setAutostartEnabled(Boolean(auto.enabled));
    const st = await invokeTauri<{ running: boolean; pid?: number; binary?: string; detail?: string }>('get_local_runner_status');
    if (st) setRunnerStatus(st);
  };

  const load = async () => {
    try {
      const s = await api.listSessions();
      setSessions(s.sessions || []);
      if (user.role === 'admin') {
        const inv = await api.listInvites();
        setInvites(inv.invites || []);
      }
      setPushState(await getNativePushState());
      await loadDesktopState();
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

        {/* Native Notifications & Desktop Capabilities */}
        <div className="panel-card">
          <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', marginBottom: 10 }}>
            <strong style={{ display: 'flex', alignItems: 'center', gap: 6 }}>
              <Bell size={15} /> 原生推送通知（完全走 Baton，不经第三方）
            </strong>
            <span className="conn-pill">
              <span className={`dot ${pushState === 'subscribed' || pushState === 'tauri' ? 'green' : 'amber'}`} />
              {pushState === 'tauri'
                ? '桌面系统通知'
                : pushState === 'subscribed'
                  ? 'Web Push 已订阅'
                  : pushState === 'denied'
                    ? '浏览器已拒绝权限'
                    : pushState === 'insecure_context'
                      ? '需 HTTPS 开启锁屏推送'
                      : '未订阅'}
            </span>
          </div>
          <div style={{ fontSize: 12.5, color: 'var(--text-secondary)', marginBottom: 10 }}>
            收到 Agent 主动汇报、任务交付或工具授权请求时，直接通过系统原生弹窗提醒（iOS/Android 添加到主屏幕 PWA 并经 HTTPS 访问即可锁屏推送）。
          </div>
          <div style={{ display: 'flex', gap: 8, alignItems: 'center', flexWrap: 'wrap' }}>
            <button
              className="btn btn-primary btn-sm"
              disabled={pushBusy}
              onClick={async () => {
                setPushBusy(true);
                setPushMsg('');
                try {
                  const res = await enableNativePush(navigator.userAgent.slice(0, 48));
                  setPushMsg(res.message);
                  setPushState(await getNativePushState());
                } finally {
                  setPushBusy(false);
                }
              }}
            >
              <Bell size={13} /> {pushState === 'subscribed' ? '重新校准/测试推送' : '开启原生推送通知'}
            </button>
            {pushState === 'subscribed' && (
              <button
                className="btn btn-secondary btn-sm"
                onClick={async () => {
                  await disableNativePush();
                  setPushState(await getNativePushState());
                  setPushMsg('已取消当前浏览器的 Web Push 订阅');
                }}
              >
                <BellOff size={13} /> 关闭本机推送
              </button>
            )}
            {pushMsg && <span style={{ fontSize: 12.5, color: 'var(--accent)' }}>{pushMsg}</span>}
          </div>

          {tauriDesktop && (
            <div style={{ marginTop: 14, paddingTop: 12, borderTop: '1px solid var(--border)', display: 'flex', flexDirection: 'column', gap: 10 }}>
              <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
                <div>
                  <div style={{ fontWeight: 600, fontSize: 13.5, display: 'flex', alignItems: 'center', gap: 6 }}>
                    <Power size={14} /> 桌面端随系统开机自启 & 托盘驻留
                  </div>
                  <div style={{ fontSize: 12, color: 'var(--text-secondary)' }}>
                    关闭主窗口将最小化到系统托盘保持实时消息与通知在线
                  </div>
                </div>
                <button
                  className={autostartEnabled ? 'btn btn-primary btn-sm' : 'btn btn-secondary btn-sm'}
                  onClick={async () => {
                    const next = !autostartEnabled;
                    const res = await invokeTauri<{ enabled: boolean }>('set_autostart_enabled', { enabled: next });
                    if (res) setAutostartEnabled(Boolean(res.enabled));
                  }}
                >
                  {autostartEnabled ? '已开启自启' : '开启开机自启'}
                </button>
              </div>

              <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
                <div>
                  <div style={{ fontWeight: 600, fontSize: 13.5, display: 'flex', alignItems: 'center', gap: 6 }}>
                    <Cpu size={14} /> 本机 baton-runner 托管
                  </div>
                  <div style={{ fontSize: 12, color: 'var(--text-secondary)' }}>
                    {runnerStatus?.running
                      ? `运行中 (PID ${runnerStatus.pid || '-'})`
                      : runnerStatus?.detail || '未运行 · 可在桌面端一键启停，无需手动开黑框'}
                  </div>
                </div>
                <button
                  className={runnerStatus?.running ? 'btn btn-danger btn-sm' : 'btn btn-primary btn-sm'}
                  disabled={runnerBusy}
                  onClick={async () => {
                    setRunnerBusy(true);
                    try {
                      if (runnerStatus?.running) {
                        await invokeTauri('stop_local_runner');
                      } else {
                        await invokeTauri('start_local_runner');
                      }
                      await loadDesktopState();
                    } finally {
                      setRunnerBusy(false);
                    }
                  }}
                >
                  {runnerStatus?.running ? <Square size={12} /> : <Play size={12} />}
                  {runnerStatus?.running ? '停止 Runner' : '启动本机 Runner'}
                </button>
              </div>
            </div>
          )}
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
