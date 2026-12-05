/* Baton Native Web Push Service Worker (zero third-party relay) */
self.addEventListener('install', () => {
  self.skipWaiting();
});

self.addEventListener('activate', (event) => {
  event.waitUntil(self.clients.claim());
});

self.addEventListener('push', (event) => {
  let data = { title: 'Baton', body: '你有一条来自 Agent 的新消息', room_id: '', tag: 'baton-msg', url: '/' };
  if (event.data) {
    try {
      data = Object.assign(data, event.data.json());
    } catch {
      data.body = event.data.text() || data.body;
    }
  }
  event.waitUntil(
    self.registration.showNotification(data.title || 'Baton', {
      body: data.body || '',
      icon: '/icon.svg',
      badge: '/icon.svg',
      tag: data.tag || 'baton-msg',
      renotify: true,
      requireInteraction: data.urgency === 'high',
      data: { room_id: data.room_id || '', url: data.url || '/' },
    }),
  );
});

self.addEventListener('notificationclick', (event) => {
  event.notification.close();
  const roomId = event.notification.data?.room_id || '';
  const targetUrl = event.notification.data?.url || (roomId ? `/?room=${encodeURIComponent(roomId)}` : '/');

  event.waitUntil(
    self.clients.matchAll({ type: 'window', includeUncontrolled: true }).then((clients) => {
      for (const client of clients) {
        if ('focus' in client) {
          client.focus();
          if (roomId) {
            client.postMessage({ type: 'baton:focus-room', roomId });
          }
          return;
        }
      }
      if (self.clients.openWindow) {
        return self.clients.openWindow(targetUrl);
      }
    }),
  );
});
