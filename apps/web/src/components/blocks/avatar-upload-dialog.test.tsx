// FDE2E Hive web —— 头像上传弹窗单测（objectURL 生命周期 / 触控命中区 / 文案精简）
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";

const mocks = vi.hoisted(() => ({
  uploadAvatar: vi.fn(),
  readImageFile: vi.fn(),
  renderAvatarBlob: vi.fn(),
}));

vi.mock("sonner", () => ({ toast: { success: vi.fn(), error: vi.fn() } }));

vi.mock("@/lib/hooks", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/hooks")>();
  return {
    ...actual,
    useUploadAvatar: () => ({ mutateAsync: mocks.uploadAvatar, isPending: false }),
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

import { AvatarUploadDialog } from "@/components/blocks/avatar-upload-dialog";
import { splitDialogSummary } from "@/test/dialog-layout";

function renderDialog(open = true) {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  return render(
    <QueryClientProvider client={queryClient}>
      <AvatarUploadDialog open={open} onOpenChange={() => undefined} />
    </QueryClientProvider>,
  );
}

function makeLoaded(url: string) {
  return {
    image: {} as HTMLImageElement,
    width: 800,
    height: 600,
    objectUrl: url,
  };
}

beforeEach(() => {
  vi.clearAllMocks();
  mocks.uploadAvatar.mockResolvedValue({
    ok: true,
    avatarUrl: "/api/avatars/u-self",
    avatarUpdatedAt: "2026-12-31T10:00:00.000Z",
  });
  mocks.renderAvatarBlob.mockResolvedValue(new Blob([new Uint8Array(1024)], { type: "image/webp" }));
});

afterEach(() => {
  vi.restoreAllMocks();
});

describe("AvatarUploadDialog", () => {
  it("不渲染操作说明/格式尺寸文案（仅保留必要约束）", async () => {
    renderDialog();
    const dialog = await screen.findByRole("dialog", { name: /更换头像/ });
    expect(dialog).toBeInTheDocument();
    expect(dialog.textContent).not.toContain("支持 PNG");
    expect(dialog.textContent).not.toContain("拖动调整位置");
    const input = screen.getByLabelText("选择图片文件");
    expect(input).toHaveAttribute("accept", "image/png,image/jpeg,image/webp,image/gif");
  });

  it("关闭与卸载时回收当前 objectURL（不泄漏 blob URL）", async () => {
    const revoke = vi.spyOn(URL, "revokeObjectURL").mockImplementation(() => undefined);
    mocks.readImageFile.mockResolvedValueOnce(makeLoaded("blob:first"));
    mocks.readImageFile.mockResolvedValueOnce(makeLoaded("blob:second"));

    const queryClient = new QueryClient({
      defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
    });
    const view = render(
      <QueryClientProvider client={queryClient}>
        <AvatarUploadDialog open onOpenChange={() => undefined} />
      </QueryClientProvider>,
    );
    const dialog = await screen.findByRole("dialog", { name: /更换头像/ });
    const input = screen.getByLabelText("选择图片文件");

    fireEvent.change(input, { target: { files: [new File(["a"], "a.png", { type: "image/png" })] } });
    await waitFor(() => expect(dialog.querySelector('img[src="blob:first"]')).not.toBeNull());
    expect(revoke).not.toHaveBeenCalled();

    // 关闭弹窗 → open=false effect 回收当前 objectURL。
    view.rerender(
      <QueryClientProvider client={queryClient}>
        <AvatarUploadDialog open={false} onOpenChange={() => undefined} />
      </QueryClientProvider>,
    );
    await waitFor(() => expect(revoke).toHaveBeenCalledWith("blob:first"));
    expect(revoke).toHaveBeenCalledTimes(1);

    // 重新打开后再选图，然后卸载组件 → 卸载 cleanup 回收。
    view.rerender(
      <QueryClientProvider client={queryClient}>
        <AvatarUploadDialog open onOpenChange={() => undefined} />
      </QueryClientProvider>,
    );
    const reopened = await screen.findByRole("dialog", { name: /更换头像/ });
    fireEvent.change(screen.getByLabelText("选择图片文件"), {
      target: { files: [new File(["b"], "b.png", { type: "image/png" })] },
    });
    await waitFor(() => expect(reopened.querySelector('img[src="blob:second"]')).not.toBeNull());
    view.unmount();
    expect(revoke).toHaveBeenCalledWith("blob:second");
  });

  it("窄屏/粗指针下滑块可拖动命中区扩到 ≥44px（不改官方视觉几何）", async () => {
    mocks.readImageFile.mockResolvedValueOnce(makeLoaded("blob:preview"));
    renderDialog();
    await screen.findByRole("dialog", { name: /更换头像/ });
    fireEvent.change(screen.getByLabelText("选择图片文件"), {
      target: { files: [new File(["a"], "a.png", { type: "image/png" })] },
    });
    await screen.findByLabelText("头像裁剪预览");
    const slider = document.querySelector('[data-slot="slider"]');
    expect(slider).not.toBeNull();
    expect(slider?.className).toContain("pointer-coarse:[&_[data-slot=slider-thumb]]:after:-inset-[17px]");
    expect(slider?.className).toContain("max-md:[&_[data-slot=slider-thumb]]:after:-inset-[17px]");
    expect(slider?.className).toContain("pointer-coarse:[&>div]:min-h-11");
  });

describe("AvatarUploadDialog · 三段标准布局", () => {
  it("为 split 三段：header 固定、DialogBody 唯一滚动、footer 固定无负 margin", async () => {
    renderDialog();
    const dialog = await screen.findByRole("dialog", { name: /更换头像/ });
    const info = splitDialogSummary(dialog);
    expect(info.isSplit).toBe(true);
    expect(info.headerHasPadding).toBe(true);
    expect(info.bodyIsScrollContainer).toBe(true);
    expect(info.footerFixed).toBe(true);
    expect(info.footerNoNegativeMargin).toBe(true);
    expect(info.allOk).toBe(true);
  });
});

});
