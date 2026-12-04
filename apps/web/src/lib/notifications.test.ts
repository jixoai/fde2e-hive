import { afterEach, describe, expect, it, vi } from "vitest";

import {
  notificationPermission,
  requestNotificationPermission,
  showNewMailNotification,
} from "@/lib/notifications";

class FakeNotification {
  static permission: NotificationPermission = "granted";
  static requestPermission = vi.fn(async () => "granted" as NotificationPermission);
  static instances: FakeNotification[] = [];
  body: string;
  tag: string;
  onclick: (() => void) | null = null;
  close = vi.fn();
  constructor(_title: string, options: NotificationOptions = {}) {
    this.body = String(options.body ?? "");
    this.tag = String(options.tag ?? "");
    FakeNotification.instances.push(this);
  }
}

function setHidden(hidden: boolean) {
  Object.defineProperty(document, "hidden", { configurable: true, value: hidden });
}

afterEach(() => {
  FakeNotification.instances = [];
  FakeNotification.permission = "granted";
  setHidden(false);
});

describe("notifications", () => {
  it("授予且标签页隐藏时展示未读数量，不含发件人/主题", () => {
    vi.stubGlobal("Notification", FakeNotification);
    setHidden(true);
    expect(showNewMailNotification({ mailboxName: "收件箱", count: 2 })).toBe(true);
    expect(FakeNotification.instances).toHaveLength(1);
    expect(FakeNotification.instances[0].body).toBe("收件箱 新增 2 封未读");
    expect(FakeNotification.instances[0].tag).toBe("hive-mail-unread");
  });

  it("标签页可见、无新邮件或未授权时不展示", () => {
    vi.stubGlobal("Notification", FakeNotification);
    setHidden(false);
    expect(showNewMailNotification({ mailboxName: "收件箱", count: 2 })).toBe(false);
    setHidden(true);
    expect(showNewMailNotification({ mailboxName: "收件箱", count: 0 })).toBe(false);
    FakeNotification.permission = "denied";
    expect(showNewMailNotification({ mailboxName: "收件箱", count: 1 })).toBe(false);
    expect(FakeNotification.instances).toHaveLength(0);
  });

  it("权限请求只在 default 状态触发", async () => {
    vi.stubGlobal("Notification", FakeNotification);
    FakeNotification.permission = "default";
    await expect(requestNotificationPermission()).resolves.toBe("granted");
    expect(FakeNotification.requestPermission).toHaveBeenCalledTimes(1);
    FakeNotification.permission = "granted";
    await requestNotificationPermission();
    expect(FakeNotification.requestPermission).toHaveBeenCalledTimes(1);
    FakeNotification.permission = "default";
    expect(notificationPermission()).toBe("default");
  });
});
