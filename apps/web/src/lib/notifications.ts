// Desktop notification helper for new mail. Notifications are opt-in, only fire
// while the tab is hidden, and never include sender/subject content — only the
// mailbox name and unread delta.
export type NewMailNotice = {
  mailboxName: string;
  count: number;
};

export function notificationsSupported(): boolean {
  return typeof Notification !== "undefined";
}

export function notificationPermission(): NotificationPermission {
  if (!notificationsSupported()) return "denied";
  return Notification.permission;
}

export async function requestNotificationPermission(): Promise<NotificationPermission> {
  if (!notificationsSupported()) return "denied";
  if (Notification.permission !== "default") return Notification.permission;
  return Notification.requestPermission();
}

export function showNewMailNotification(notice: NewMailNotice): boolean {
  if (!notificationsSupported() || Notification.permission !== "granted") return false;
  if (typeof document === "undefined" || !document.hidden) return false;
  const count = Math.max(0, notice.count);
  if (count === 0) return false;
  const notification = new Notification("Hive 邮件", {
    body: `${notice.mailboxName} 新增 ${count} 封未读`,
    tag: "hive-mail-unread",
  });
  notification.onclick = () => {
    window.focus();
    notification.close();
  };
  return true;
}
