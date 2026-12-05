import { api } from './api';

export function isTauriApp(): boolean {
  return typeof window !== 'undefined' && '__TAURI_INTERNALS__' in window;
}

export async function invokeTauri<T = any>(cmd: string, args?: Record<string, any>): Promise<T | null> {
  if (!isTauriApp()) return null;
  try {
    const internals = (window as any).__TAURI_INTERNALS__;
    if (internals && typeof internals.invoke === 'function') {
      return await internals.invoke(cmd, args || {});
    }
  } catch {
    // ignore
  }
  return null;
}

function urlBase64ToUint8Array(base64String: string): Uint8Array {
  const padding = '='.repeat((4 - (base64String.length % 4)) % 4);
  const base64 = (base64String + padding).replace(/-/g, '+').replace(/_/g, '/');
  const rawData = window.atob(base64);
  const outputArray = new Uint8Array(rawData.length);
  for (let i = 0; i < rawData.length; ++i) {
    outputArray[i] = rawData.charCodeAt(i);
  }
  return outputArray;
}

export type PushSupportState =
  | 'tauri'
  | 'subscribed'
  | 'ready'
  | 'denied'
  | 'insecure_context'
  | 'unsupported';

export async function getNativePushState(): Promise<PushSupportState> {
  if (isTauriApp()) return 'tauri';
  if (typeof window === 'undefined' || !('Notification' in window)) return 'unsupported';
  if (Notification.permission === 'denied') return 'denied';
  if (!window.isSecureContext) return 'insecure_context';
  if (!('serviceWorker' in navigator) || !('PushManager' in window)) return 'unsupported';
  try {
    const reg = await navigator.serviceWorker.getRegistration('/sw.js');
    if (reg) {
      const sub = await reg.pushManager.getSubscription();
      if (sub) return 'subscribed';
    }
  } catch {
    // ignore
  }
  return 'ready';
}

export async function enableNativePush(deviceName: string): Promise<{ ok: boolean; message: string }> {
  if (isTauriApp()) {
    await invokeTauri('send_native_notification', {
      title: 'Baton 桌面通知已就绪',
      body: '后台收到 Agent 回复或工具授权请求时将直接弹出系统原生通知。',
    });
    return { ok: true, message: '桌面端原生通知已启用' };
  }

  if (!('Notification' in window)) {
    return { ok: false, message: '当前浏览器不支持系统通知' };
  }
  const perm = await Notification.requestPermission();
  if (perm !== 'granted') {
    return { ok: false, message: '未授予系统通知权限，请在浏览器设置中允许通知' };
  }

  if (!window.isSecureContext || !('serviceWorker' in navigator) || !('PushManager' in window)) {
    return {
      ok: true,
      message: '已开启当前页面桌面提醒；如需关屏/锁屏 Web Push，请通过 HTTPS 域名（baton-relay）访问。',
    };
  }

  try {
    const { public_key, enabled } = await api.getVapidPublicKey();
    if (!enabled || !public_key) {
      return { ok: false, message: 'Hub 未启用 VAPID 密钥' };
    }
    const reg = await navigator.serviceWorker.register('/sw.js');
    await navigator.serviceWorker.ready;
    let sub = await reg.pushManager.getSubscription();
    if (!sub) {
      sub = await reg.pushManager.subscribe({
        userVisibleOnly: true,
        applicationServerKey: urlBase64ToUint8Array(public_key) as BufferSource,
      });
    }
    const json = sub.toJSON();
    if (!json.endpoint || !json.keys?.p256dh || !json.keys?.auth) {
      return { ok: false, message: '浏览器未返回完整推送密钥' };
    }
    await api.subscribePush({
      endpoint: json.endpoint,
      device_name: deviceName,
      keys: {
        p256dh: json.keys.p256dh,
        auth: json.keys.auth,
      },
    });
    return { ok: true, message: '原生 Web Push 已开启！锁屏或切到后台也能收到 Agent 提醒。' };
  } catch (err: any) {
    return { ok: false, message: err?.message || '订阅 Web Push 失败' };
  }
}

export async function disableNativePush(): Promise<void> {
  if (isTauriApp() || !('serviceWorker' in navigator)) return;
  try {
    const reg = await navigator.serviceWorker.getRegistration('/sw.js');
    const sub = await reg?.pushManager.getSubscription();
    if (sub) {
      const endpoint = sub.endpoint;
      await sub.unsubscribe();
      await api.unsubscribePush(endpoint).catch(() => {});
    }
  } catch {
    // ignore
  }
}

export async function showClientNotification(title: string, body: string, onClick?: () => void) {
  if (isTauriApp()) {
    await invokeTauri('send_native_notification', { title, body });
    return;
  }
  if (typeof window !== 'undefined' && 'Notification' in window && Notification.permission === 'granted') {
    const n = new Notification(title, { body, icon: '/icon.svg' });
    if (onClick) {
      n.onclick = () => {
        window.focus();
        onClick();
        n.close();
      };
    }
  }
}

export function syncUnreadBadge(totalUnread: number) {
  if (typeof document !== 'undefined') {
    document.title = totalUnread > 0 ? `(${totalUnread}) Baton` : 'Baton — Personal Agent IM';
  }
  if (typeof navigator !== 'undefined' && 'setAppBadge' in navigator) {
    const nav = navigator as any;
    if (totalUnread > 0) nav.setAppBadge?.(totalUnread).catch?.(() => {});
    else nav.clearAppBadge?.().catch?.(() => {});
  }
  if (isTauriApp()) {
    invokeTauri('set_unread_badge', { count: totalUnread }).catch(() => {});
  }
}
