// FDE2E Hive web —— accounts 用户端「账号信息」页单测
import { beforeEach, describe, expect, it, vi } from "vitest";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { toast } from "sonner";

vi.mock("sonner", () => ({ toast: { success: vi.fn(), error: vi.fn() } }));

const mocks = vi.hoisted(() => ({
  useMe: vi.fn(),
  uploadAvatar: vi.fn(),
  removeAvatar: vi.fn(),
  readImageFile: vi.fn(),
  renderAvatarBlob: vi.fn(),
}));

vi.mock("@/lib/hooks", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/hooks")>();
  return {
    ...actual,
    useMe: mocks.useMe,
    useUploadAvatar: () => ({ mutateAsync: mocks.uploadAvatar, isPending: false }),
    useRemoveAvatar: () => ({ mutateAsync: mocks.removeAvatar, isPending: false }),
  };
});

vi.mock("@/lib/avatar-image", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/avatar-image")>();
  return {
    ...actual,
    readImageFile: mocks.readImageFile,
    renderAvatarBlob: mocks.renderAvatarBlob,
  };
});

import { AccountPage } from "@/routes/account-page";
import { ApiError } from "@/lib/api";
import { makeMe, renderPage } from "@/test/list-harness";

const loadedImage = {
  image: {} as HTMLImageElement,
  width: 800,
  height: 600,
  objectUrl: "blob:avatar-preview",
};

beforeEach(() => {
  vi.clearAllMocks();
  mocks.uploadAvatar.mockResolvedValue({
    ok: true,
    avatarUrl: "/api/avatars/u-self",
    avatarUpdatedAt: "2026-12-31T10:00:00.000Z",
  });
  mocks.removeAvatar.mockResolvedValue({ ok: true, avatarUrl: null, avatarUpdatedAt: null });
  mocks.readImageFile.mockResolvedValue(loadedImage);
  mocks.renderAvatarBlob.mockResolvedValue(new Blob([new Uint8Array(2048)], { type: "image/webp" }));
  mocks.useMe.mockReturnValue({
    isPending: false,
    isError: false,
    data: makeMe({ realm: "external", actorKind: "human" }),
    refetch: vi.fn(),
  });
});

describe("AccountPage", () => {
  it("展示名字、用户名与加入时间，以及登录与安全入口", async () => {
    renderPage(<AccountPage />, { route: "/account" });
    expect(await screen.findByText("账号信息")).toBeInTheDocument();
    expect(screen.getByText("Alice")).toBeInTheDocument();
    expect(screen.getByText("alice")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /登录与安全/ })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /修改密码/ })).toBeInTheDocument();
  });

  it("不展示 realm / actor_kind / role 等内部枚举", async () => {
    mocks.useMe.mockReturnValue({
      isPending: false,
      isError: false,
      data: makeMe({ role: "admin", realm: "internal", actorKind: "agent", email: "admin@fde2e.com" }),
      refetch: vi.fn(),
    });
    renderPage(<AccountPage />, { route: "/account" });
    expect(await screen.findByText("账号信息")).toBeInTheDocument();
    expect(screen.queryByText(/管理员|普通用户/)).toBeNull();
    expect(screen.queryByText(/管理员|普通用户|人类员工|AI 员工|外部|内部/)).toBeNull();
    expect(screen.queryByText(/internal|external|human|agent/)).toBeNull();
  });

  it("加载失败可重试", async () => {
    const refetch = vi.fn();
    mocks.useMe.mockReturnValue({ isPending: false, isError: true, data: undefined, refetch });
    renderPage(<AccountPage />, { route: "/account" });
    expect(await screen.findByText("加载失败")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "重试" })).toBeInTheDocument();
  });

  it("无头像：显示首字母 fallback 与「更换头像」，不显示「移除头像」", async () => {
    renderPage(<AccountPage />, { route: "/account" });
    expect(await screen.findByText("账号信息")).toBeInTheDocument();
    const fallback = document.querySelector('[data-slot="avatar-fallback"]');
    expect(fallback).not.toBeNull();
    expect(fallback?.textContent).toBe("A");
    expect(document.querySelector('[data-slot="avatar-image"]')).toBeNull();
    expect(screen.getByRole("button", { name: /更换头像/ })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /移除头像/ })).toBeNull();
  });

  it("有头像：显示 256 档头像图、移除按钮与上次更新时间", async () => {
    mocks.useMe.mockReturnValue({
      isPending: false,
      isError: false,
      data: makeMe({
        avatarUrl: "/api/avatars/u-self",
        avatarUpdatedAt: "2026-12-31T10:00:00.000Z",
      }),
      refetch: vi.fn(),
    });
    renderPage(<AccountPage />, { route: "/account" });
    expect(await screen.findByText("账号信息")).toBeInTheDocument();
    const img = document.querySelector('[data-slot="avatar-image"]');
    expect(img).not.toBeNull();
    expect(img?.getAttribute("src")).toBe(
      "/api/avatars/u-self/256?v=2026-12-31T10%3A00%3A00.000Z",
    );
    expect(screen.getByRole("button", { name: /移除头像/ })).toBeInTheDocument();
    expect(screen.getByText(/上次更新于/)).toBeInTheDocument();
  });

  it("有头像但无 avatarUpdatedAt（旧数据）时头像 URL 不带版本 query", async () => {
    mocks.useMe.mockReturnValue({
      isPending: false,
      isError: false,
      data: makeMe({ avatarUrl: "/api/avatars/u-self" }),
      refetch: vi.fn(),
    });
    renderPage(<AccountPage />, { route: "/account" });
    expect(await screen.findByText("账号信息")).toBeInTheDocument();
    const img = document.querySelector('[data-slot="avatar-image"]');
    expect(img?.getAttribute("src")).toBe("/api/avatars/u-self/256");
  });

  it("移除头像确认框：取消/移除按钮带 390 触控热区类，说明不含「可随时重新上传」", async () => {
    mocks.useMe.mockReturnValue({
      isPending: false,
      isError: false,
      data: makeMe({
        avatarUrl: "/api/avatars/u-self",
        avatarUpdatedAt: "2026-12-31T10:00:00.000Z",
      }),
      refetch: vi.fn(),
    });
    renderPage(<AccountPage />, { route: "/account" });
    fireEvent.click(await screen.findByRole("button", { name: /移除头像/ }));
    const confirm = await screen.findByRole("alertdialog");
    const cancel = within(confirm).getByRole("button", { name: "取消" });
    const action = within(confirm).getByRole("button", { name: "移除头像" });
    for (const button of [cancel, action]) {
      expect(button.className).toContain("max-md:h-11");
      expect(button.className).toContain("pointer-coarse:h-11");
    }
    expect(within(confirm).queryByText(/可随时重新上传/)).toBeNull();
    expect(within(confirm).getByText(/回退为名字首字母占位/)).toBeInTheDocument();
  });

  it("点击「更换头像」打开裁剪弹窗；选图→保存调用 upload 并关闭 + toast", async () => {
    renderPage(<AccountPage />, { route: "/account" });
    expect(await screen.findByText("账号信息")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: /更换头像/ }));
    const dialog = await screen.findByRole("dialog", { name: /更换头像/ });
    expect(dialog).toBeInTheDocument();

    const file = new File(["img"], "photo.png", { type: "image/png" });
    fireEvent.change(within(dialog).getByLabelText("选择图片文件"), {
      target: { files: [file] },
    });
    expect(await within(dialog).findByLabelText("头像裁剪预览")).toBeInTheDocument();
    expect(mocks.readImageFile).toHaveBeenCalledWith(file);

    fireEvent.click(within(dialog).getByRole("button", { name: /保存头像/ }));
    await waitFor(() => expect(mocks.uploadAvatar).toHaveBeenCalledTimes(1));
    expect(mocks.uploadAvatar.mock.calls[0][0]).toBeInstanceOf(Blob);
    expect(mocks.renderAvatarBlob).toHaveBeenCalledWith(
      loadedImage.image,
      expect.objectContaining({ imageWidth: 800, imageHeight: 600, zoom: 1 }),
    );
    await waitFor(() => expect(toast.success).toHaveBeenCalledWith("头像已更新"));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });

  it("上传失败（413）：弹窗内显示可读错误且不关闭，不 toast 成功", async () => {
    mocks.uploadAvatar.mockRejectedValue(
      new ApiError(413, "E_AVATAR_TOO_LARGE", "头像文件过大，请压缩到 50KB 以内"),
    );
    renderPage(<AccountPage />, { route: "/account" });
    fireEvent.click(await screen.findByRole("button", { name: /更换头像/ }));
    const dialog = await screen.findByRole("dialog", { name: /更换头像/ });
    fireEvent.change(within(dialog).getByLabelText("选择图片文件"), {
      target: { files: [new File(["img"], "photo.png", { type: "image/png" })] },
    });
    await within(dialog).findByLabelText("头像裁剪预览");
    fireEvent.click(within(dialog).getByRole("button", { name: /保存头像/ }));

    expect(await within(dialog).findByText("头像文件过大，请压缩到 50KB 以内")).toBeInTheDocument();
    expect(screen.getByRole("dialog", { name: /更换头像/ })).toBeInTheDocument();
    expect(toast.success).not.toHaveBeenCalled();
  });

  it("非图片文件：弹窗内显示可读错误且不发请求", async () => {
    const { AvatarImageError } = await import("@/lib/avatar-image");
    mocks.readImageFile.mockRejectedValue(new AvatarImageError("请选择图片文件"));
    renderPage(<AccountPage />, { route: "/account" });
    fireEvent.click(await screen.findByRole("button", { name: /更换头像/ }));
    const dialog = await screen.findByRole("dialog", { name: /更换头像/ });
    fireEvent.change(within(dialog).getByLabelText("选择图片文件"), {
      target: { files: [new File(["hello"], "note.txt", { type: "text/plain" })] },
    });
    expect(await within(dialog).findByText("请选择图片文件")).toBeInTheDocument();
    expect(mocks.uploadAvatar).not.toHaveBeenCalled();
  });

  it("裁剪弹窗：「取消」关闭且不保存；「重置」恢复缩放 1×", async () => {
    renderPage(<AccountPage />, { route: "/account" });
    fireEvent.click(await screen.findByRole("button", { name: /更换头像/ }));
    const dialog = await screen.findByRole("dialog", { name: /更换头像/ });
    fireEvent.change(within(dialog).getByLabelText("选择图片文件"), {
      target: { files: [new File(["img"], "photo.png", { type: "image/png" })] },
    });
    await within(dialog).findByLabelText("头像裁剪预览");
    expect(within(dialog).getByText("1.0×")).toBeInTheDocument();
    expect(within(dialog).getByRole("button", { name: /重置/ })).toBeInTheDocument();
    fireEvent.click(within(dialog).getByRole("button", { name: /重置/ }));
    expect(within(dialog).getByText("1.0×")).toBeInTheDocument();
    fireEvent.click(within(dialog).getByRole("button", { name: "取消" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(mocks.uploadAvatar).not.toHaveBeenCalled();
  });

  it("移除头像：先确认再调用 remove 并 toast；取消不调用", async () => {
    mocks.useMe.mockReturnValue({
      isPending: false,
      isError: false,
      data: makeMe({ avatarUrl: "/api/avatars/u-self" }),
      refetch: vi.fn(),
    });
    renderPage(<AccountPage />, { route: "/account" });
    fireEvent.click(await screen.findByRole("button", { name: /移除头像/ }));
    const confirm = await screen.findByRole("alertdialog");
    expect(within(confirm).getByText("移除头像？")).toBeInTheDocument();
    fireEvent.click(within(confirm).getByRole("button", { name: "取消" }));
    await waitFor(() => expect(screen.queryByRole("alertdialog")).toBeNull());
    expect(mocks.removeAvatar).not.toHaveBeenCalled();

    fireEvent.click(screen.getByRole("button", { name: /移除头像/ }));
    const dialog = await screen.findByRole("alertdialog");
    fireEvent.click(within(dialog).getByRole("button", { name: "移除头像" }));
    await waitFor(() => expect(mocks.removeAvatar).toHaveBeenCalledTimes(1));
    await waitFor(() => expect(toast.success).toHaveBeenCalledWith("已移除头像"));
  });
});
