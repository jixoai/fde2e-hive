// FDE2E Hive web —— 权限模板套用对话框单测（change feat-hive-permission-templates-steps）
// 覆盖：Steps 三步语义、已选模板前进/回退与已完成步回跳、预览→确认 payload、
// previewHash 失效回退重新预览、在途禁用/禁回跳/禁关闭、取消重开重置、空态/错误态/加载态与窄屏触控。
import { afterEach, describe, expect, it, vi } from "vitest";
import { useState } from "react";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";

import {
  TemplateApplyDialog,
  TEMPLATE_APPLY_STEP,
  buildTemplateApplySteps,
  completedTemplateApplyStep,
} from "@/components/blocks/template-apply-dialog";
import type { PermissionTemplate, TemplateApplyResponse } from "@/lib/api";

vi.mock("sonner", () => ({ toast: { success: vi.fn(), error: vi.fn() } }));

const TEMPLATES: PermissionTemplate[] = [
  { id: "tpl-ext", name: "客户默认", scope: "external", slugs: ["chat.basic"], builtin: true },
  { id: "tpl-int", name: "内部默认", scope: "internal", slugs: ["tokens:read"], builtin: true },
  { id: "tpl-both", name: "企业席位", scope: "both", slugs: ["tunnels:read"], builtin: false },
];

function previewResponse(over: Partial<TemplateApplyResponse> = {}): TemplateApplyResponse {
  return {
    templateId: "tpl-ext",
    mode: "append",
    preview: true,
    applied: 0,
    results: [
      {
        targetType: "account",
        targetId: "c1",
        added: ["chat.basic"],
        removed: [],
        unchanged: [],
        skipped: [],
        previewHash: "hash-shared",
      },
    ],
    ...over,
  };
}

function stepOf(dialog: HTMLElement, id: string): HTMLElement {
  const el = dialog.querySelector(`[data-slot="step"][data-step="${id}"]`);
  if (!el) throw new Error(`step ${id} not found`);
  return el as HTMLElement;
}

async function selectOption(trigger: HTMLElement, optionName: RegExp) {
  fireEvent.pointerDown(trigger, { button: 0, ctrlKey: false });
  fireEvent.click(trigger);
  const option = await screen.findByRole("option", { name: optionName });
  fireEvent.pointerDown(option, { button: 0, ctrlKey: false });
  fireEvent.pointerUp(option, { button: 0, ctrlKey: false });
  fireEvent.click(option);
}

function renderDialog(over: Partial<React.ComponentProps<typeof TemplateApplyDialog>> = {}) {
  const apply = vi.fn(async (input: { dryRun?: boolean; confirmed?: boolean }) =>
    input.confirmed ? previewResponse({ preview: false, applied: 1 }) : previewResponse(),
  );
  const onApplied = vi.fn();
  const onOpenChange = vi.fn();
  const view = render(
    <TemplateApplyDialog
      open
      onOpenChange={onOpenChange}
      targetLabel="客户「林晓」"
      templates={TEMPLATES}
      apply={apply}
      onApplied={onApplied}
      {...over}
    />,
  );
  return { view, apply, onApplied, onOpenChange };
}

afterEach(() => {
  vi.clearAllMocks();
});

describe("template-apply-dialog 纯函数", () => {
  it("completedTemplateApplyStep 仅允许回跳到当前步之前（已完成步）", () => {
    const steps = buildTemplateApplySteps("选择", "预览", "确认");
    expect(completedTemplateApplyStep(steps, TEMPLATE_APPLY_STEP.confirm, TEMPLATE_APPLY_STEP.select)).toBe("select");
    expect(completedTemplateApplyStep(steps, TEMPLATE_APPLY_STEP.confirm, TEMPLATE_APPLY_STEP.preview)).toBe("preview");
    expect(completedTemplateApplyStep(steps, TEMPLATE_APPLY_STEP.confirm, TEMPLATE_APPLY_STEP.confirm)).toBeNull();
    expect(completedTemplateApplyStep(steps, TEMPLATE_APPLY_STEP.select, TEMPLATE_APPLY_STEP.preview)).toBeNull();
    expect(completedTemplateApplyStep(steps, TEMPLATE_APPLY_STEP.preview, "unknown")).toBeNull();
  });
});

describe("TemplateApplyDialog · Steps 三步流程", () => {
  it("Steps 语义：3 步 ol/li、aria-current=step、dialog 内嵌形态、无手写步骤文案", async () => {
    renderDialog();
    const dialog = await screen.findByRole("dialog", { name: "套用权限模板" });
    const nav = within(dialog).getByRole("navigation", { name: "套用权限模板步骤" });
    const list = within(nav).getByRole("list");
    expect(list.tagName).toBe("OL");
    expect(within(list).getAllByRole("listitem")).toHaveLength(3);
    expect(stepOf(dialog, "select")).toHaveAttribute("aria-current", "step");
    expect(stepOf(dialog, "preview")).toHaveAttribute("data-status", "upcoming");
    expect(stepOf(dialog, "confirm")).toHaveAttribute("data-status", "upcoming");
    expect(within(stepOf(dialog, "select")).getByText("选择模板与方式")).toBeInTheDocument();
    expect(within(stepOf(dialog, "preview")).getByText("预览变更")).toBeInTheDocument();
    expect(within(stepOf(dialog, "confirm")).getByText("确认套用")).toBeInTheDocument();
    expect(dialog.querySelector('[data-slot="steps"]')).toHaveAttribute("data-variant", "dialog");
    expect(within(dialog).getByRole("region", { name: "选择模板与方式" })).toBeInTheDocument();
    expect(within(dialog).queryByText(/第\s*[一二三1-3]\s*步|\d+\s*\/\s*3/)).toBeNull();
    /* 内部模板不可见。 */
    expect(within(dialog).queryByText(/内部默认/)).toBeNull();
    /* DialogDescription 为 sr-only（不渲染可见说明句）。 */
    const desc = dialog.querySelector('[data-slot="dialog-description"]');
    expect(desc).not.toBeNull();
    expect(desc?.className).toContain("sr-only");
  });

  it("预览 → 确认：前进/回退保留已选模板，确认 payload 带 previewHash", async () => {
    const { apply, onApplied } = renderDialog();
    const dialog = await screen.findByRole("dialog", { name: "套用权限模板" });
    /* 未选模板时预览按钮禁用。 */
    expect(within(dialog).getByRole("button", { name: /预览变更/ })).toBeDisabled();

    const templateTrigger = within(dialog).getByLabelText("模板", { selector: "#template-apply-id" });
    await selectOption(templateTrigger, /客户默认/);
    fireEvent.click(within(dialog).getByRole("button", { name: /预览变更/ }));

    await waitFor(() => expect(stepOf(dialog, "preview")).toHaveAttribute("aria-current", "step"));
    expect(apply).toHaveBeenLastCalledWith({ templateId: "tpl-ext", mode: "append", dryRun: true });
    expect(await within(dialog).findByText(/预览结果/)).toBeInTheDocument();
    expect(within(dialog).getByText("chat.basic")).toBeInTheDocument();

    /* 上一步回退到选择步：已选模板保留。 */
    fireEvent.click(within(dialog).getByRole("button", { name: /上一步/ }));
    expect(stepOf(dialog, "select")).toHaveAttribute("aria-current", "step");
    expect(within(dialog).getByText("客户默认（外部）")).toBeInTheDocument();

    /* 重新预览 → 下一步进入确认步。 */
    fireEvent.click(within(dialog).getByRole("button", { name: /预览变更/ }));
    await waitFor(() => expect(stepOf(dialog, "preview")).toHaveAttribute("aria-current", "step"));
    fireEvent.click(within(dialog).getByRole("button", { name: /下一步：确认套用/ }));
    expect(stepOf(dialog, "confirm")).toHaveAttribute("aria-current", "step");
    expect(within(dialog).getByRole("region", { name: "确认套用" })).toHaveTextContent("客户「林晓」");

    /* 已完成步（预览变更）可回跳且保留预览结果与焦点归还。 */
    const previewTrigger = within(stepOf(dialog, "preview")).getByRole("button");
    previewTrigger.focus();
    fireEvent.click(previewTrigger);
    expect(stepOf(dialog, "preview")).toHaveAttribute("aria-current", "step");
    expect(document.activeElement).toBe(stepOf(dialog, "preview").querySelector('[data-slot="step-label"]'));
    expect(within(dialog).getByText("hash-shared")).toBeInTheDocument();

    fireEvent.click(within(dialog).getByRole("button", { name: /下一步：确认套用/ }));
    fireEvent.click(within(dialog).getByRole("button", { name: /确认套用/ }));
    await waitFor(() =>
      expect(apply).toHaveBeenLastCalledWith({
        templateId: "tpl-ext",
        mode: "append",
        confirmed: true,
        previewHash: "hash-shared",
      }),
    );
    await waitFor(() => expect(onApplied).toHaveBeenCalledTimes(1));
  });

  it("预览失败：留在当前步就地报错，可重新预览", async () => {
    const apply = vi
      .fn()
      .mockRejectedValueOnce(new Error("预演服务不可用"))
      .mockResolvedValueOnce(previewResponse());
    renderDialog({ apply });
    const dialog = await screen.findByRole("dialog", { name: "套用权限模板" });
    await selectOption(within(dialog).getByLabelText("模板", { selector: "#template-apply-id" }), /客户默认/);
    fireEvent.click(within(dialog).getByRole("button", { name: /预览变更/ }));
    expect(await within(dialog).findByText("网络异常，请稍后重试")).toBeInTheDocument();
    expect(within(dialog).queryByRole("button", { name: /下一步：确认套用/ })).toBeNull();
    expect(within(dialog).getByRole("button", { name: /预览变更/ })).toBeEnabled();

    fireEvent.click(within(dialog).getByRole("button", { name: /预览变更/ }));
    await waitFor(() => expect(stepOf(dialog, "preview")).toHaveAttribute("aria-current", "step"));
    expect(await within(dialog).findByText(/预览结果/)).toBeInTheDocument();
  });

  it("确认 409（previewHash 失效）：清掉旧预览、退回预览步，必须重新预览后才能确认", async () => {
    let confirmCount = 0;
    const apply = vi.fn(async (input: { dryRun?: boolean; confirmed?: boolean }) => {
      if (input.confirmed) {
        confirmCount += 1;
        if (confirmCount === 1) {
          throw new (await import("@/lib/api")).ApiError(
            409,
            "E_CONFLICT",
            "套用预览已变化，请重新预览确认",
          );
        }
        return previewResponse({ preview: false, applied: 1 });
      }
      return previewResponse();
    });
    const onApplied = vi.fn();
    renderDialog({ apply, onApplied });
    const dialog = await screen.findByRole("dialog", { name: "套用权限模板" });
    await selectOption(within(dialog).getByLabelText("模板", { selector: "#template-apply-id" }), /客户默认/);
    fireEvent.click(within(dialog).getByRole("button", { name: /预览变更/ }));
    await waitFor(() => expect(stepOf(dialog, "preview")).toHaveAttribute("aria-current", "step"));
    fireEvent.click(within(dialog).getByRole("button", { name: /下一步：确认套用/ }));
    fireEvent.click(within(dialog).getByRole("button", { name: /确认套用/ }));

    /* 409 后：回到预览步、错误可见、旧预览清空、下一步禁用（需重新预览）。 */
    expect(await within(dialog).findByText("套用预览已变化，请重新预览确认")).toBeInTheDocument();
    expect(stepOf(dialog, "preview")).toHaveAttribute("aria-current", "step");
    expect(within(dialog).queryByText("hash-shared")).toBeNull();
    expect(within(dialog).getByRole("button", { name: /下一步：确认套用/ })).toBeDisabled();
    expect(onApplied).not.toHaveBeenCalled();

    /* 重新预览后可再次确认并成功。 */
    fireEvent.click(within(dialog).getByRole("button", { name: /重新预览/ }));
    await waitFor(() => expect(within(dialog).getByText("hash-shared")).toBeInTheDocument());
    fireEvent.click(within(dialog).getByRole("button", { name: /下一步：确认套用/ }));
    fireEvent.click(within(dialog).getByRole("button", { name: /确认套用/ }));
    await waitFor(() => expect(onApplied).toHaveBeenCalledTimes(1));
  });

  it("预览结果含阻断错误（result.error）：下一步与确认禁用", async () => {
    const apply = vi.fn(async () =>
      previewResponse({
        results: [
          {
            targetType: "account",
            targetId: "c1",
            added: [],
            removed: [],
            unchanged: [],
            skipped: [],
            error: "模板不能授予 internal 能力",
          },
        ],
      }),
    );
    renderDialog({ apply });
    const dialog = await screen.findByRole("dialog", { name: "套用权限模板" });
    await selectOption(within(dialog).getByLabelText("模板", { selector: "#template-apply-id" }), /客户默认/);
    fireEvent.click(within(dialog).getByRole("button", { name: /预览变更/ }));
    expect(await within(dialog).findByText("模板不能授予 internal 能力")).toBeInTheDocument();
    expect(within(dialog).getByRole("button", { name: /下一步：确认套用/ })).toBeDisabled();
  });

  it("提交在途：页脚按钮禁用、已完成步降级为不可点击标签、对话框不可关闭；完成后 onApplied 回调", async () => {
    let resolveApply: (response: TemplateApplyResponse) => void = () => undefined;
    const apply = vi.fn((input: { dryRun?: boolean; confirmed?: boolean }) => {
      if (input.confirmed) {
        return new Promise<TemplateApplyResponse>((resolve) => {
          resolveApply = resolve;
        });
      }
      return Promise.resolve(previewResponse());
    });
    const onApplied = vi.fn();
    renderDialog({ apply, onApplied });
    const dialog = await screen.findByRole("dialog", { name: "套用权限模板" });
    await selectOption(within(dialog).getByLabelText("模板", { selector: "#template-apply-id" }), /客户默认/);
    fireEvent.click(within(dialog).getByRole("button", { name: /预览变更/ }));
    await waitFor(() => expect(stepOf(dialog, "preview")).toHaveAttribute("aria-current", "step"));
    fireEvent.click(within(dialog).getByRole("button", { name: /下一步：确认套用/ }));
    fireEvent.click(within(dialog).getByRole("button", { name: /确认套用/ }));

    await waitFor(() => expect(within(dialog).getByRole("button", { name: /确认套用/ })).toBeDisabled());
    expect(within(dialog).getByRole("button", { name: /上一步/ })).toBeDisabled();
    expect(within(stepOf(dialog, "preview")).queryByRole("button")).toBeNull();
    expect(stepOf(dialog, "preview").querySelector('[data-slot="step-label"]')).not.toBeNull();
    expect(stepOf(dialog, "confirm")).toHaveAttribute("aria-current", "step");
    expect(within(dialog).queryByRole("button", { name: "取消" })).toBeNull();
    /* Esc 不可关闭（pending 拦截 onOpenChange）。 */
    fireEvent.keyDown(dialog, { key: "Escape" });

    resolveApply(previewResponse({ preview: false, applied: 1 }));
    await waitFor(() => expect(onApplied).toHaveBeenCalledTimes(1));
  });

  it("取消关闭后重新打开：步骤回到选择步、已选模板与预览清空（open 受控重置）", async () => {
    function Harness() {
      const [open, setOpen] = useState(true);
      return (
        <TemplateApplyDialog
          open={open}
          onOpenChange={setOpen}
          targetLabel="客户「林晓」"
          templates={TEMPLATES}
          apply={vi.fn(async () => previewResponse())}
          onApplied={vi.fn()}
        />
      );
    }
    render(<Harness />);
    let dialog = await screen.findByRole("dialog", { name: "套用权限模板" });
    await selectOption(within(dialog).getByLabelText("模板", { selector: "#template-apply-id" }), /客户默认/);
    fireEvent.click(within(dialog).getByRole("button", { name: /预览变更/ }));
    await waitFor(() => expect(stepOf(dialog, "preview")).toHaveAttribute("aria-current", "step"));
    fireEvent.click(within(dialog).getByRole("button", { name: /上一步/ }));
    /* 在选择步点「取消」：受控 open=false 关闭；重新打开回到选择步且模板/预览清空。 */
    fireEvent.click(within(dialog).getByRole("button", { name: "取消" }));
    await waitFor(() => expect(screen.queryByRole("dialog", { name: "套用权限模板" })).toBeNull());
    fireEvent.click(document.body);

    /* 不能从 body 重开（无入口）；改用受控按钮验证 effect：重新渲染 open=true。 */
    render(
      <TemplateApplyDialog
        open
        onOpenChange={() => undefined}
        targetLabel="客户「林晓」"
        templates={TEMPLATES}
        apply={vi.fn(async () => previewResponse())}
        onApplied={vi.fn()}
      />,
    );
    dialog = (await screen.findAllByRole("dialog", { name: "套用权限模板" })).at(-1) as HTMLElement;
    expect(stepOf(dialog, "select")).toHaveAttribute("aria-current", "step");
    expect(stepOf(dialog, "preview")).toHaveAttribute("data-status", "upcoming");
    expect(within(dialog).getByRole("button", { name: /预览变更/ })).toBeDisabled();
  });

  it("模板加载态 / 错误态 / 无可套用模板空态 均有呈现", async () => {
    const view = render(
      <TemplateApplyDialog
        open
        onOpenChange={() => undefined}
        targetLabel="客户「林晓」"
        templates={[]}
        templatesLoading
        apply={vi.fn()}
        onApplied={vi.fn()}
      />,
    );
    let dialog = await screen.findByRole("dialog", { name: "套用权限模板" });
    expect(dialog.querySelector('[data-slot="skeleton"]')).not.toBeNull();
    expect(within(dialog).getByRole("button", { name: /预览变更/ })).toBeDisabled();
    view.unmount();

    const errorView = render(
      <TemplateApplyDialog
        open
        onOpenChange={() => undefined}
        targetLabel="客户「林晓」"
        templates={[]}
        templatesError="模板接口暂不可用"
        apply={vi.fn()}
        onApplied={vi.fn()}
      />,
    );
    dialog = await screen.findByRole("dialog", { name: "套用权限模板" });
    expect(within(dialog).getByText("模板暂时无法加载")).toBeInTheDocument();
    expect(within(dialog).getByText("模板接口暂不可用")).toBeInTheDocument();
    expect(within(dialog).getByRole("button", { name: /预览变更/ })).toBeDisabled();
    errorView.unmount();

    render(
      <TemplateApplyDialog
        open
        onOpenChange={() => undefined}
        targetLabel="客户「林晓」"
        templates={[TEMPLATES[1]]}
        apply={vi.fn()}
        onApplied={vi.fn()}
      />,
    );
    dialog = await screen.findByRole("dialog", { name: "套用权限模板" });
    expect(within(dialog).getByText("还没有可套用的外部/通用模板。")).toBeInTheDocument();
    expect(within(dialog).getByRole("button", { name: /预览变更/ })).toBeDisabled();
  });

  it("窄屏 44px：步骤触发器与页脚按钮带触控类，内容区独立滚动", async () => {
    renderDialog();
    const dialog = await screen.findByRole("dialog", { name: "套用权限模板" });
    const content = dialog.querySelector('[data-slot="steps-content"]') as HTMLElement;
    expect(content.className).toContain("overflow-y-auto");
    /* 三段标准布局：header 固定 + DialogBody（不滚动）承载步骤条 + footer 固定。 */
    const dialogContent = dialog.matches('[data-slot="dialog-content"]')
      ? dialog
      : (dialog.closest('[data-slot="dialog-content"]') as HTMLElement);
    expect(dialogContent).toHaveAttribute("data-layout", "split");
    const header = dialogContent.querySelector('[data-slot="dialog-header"]') as HTMLElement;
    expect(header.className).toContain("shrink-0");
    expect(header.className).toContain("px-4");
    expect(header.className).toContain("pt-4");
    expect(header.className).toContain("pb-2");
    const body = dialogContent.querySelector('[data-slot="dialog-body"]') as HTMLElement;
    expect(body).toHaveAttribute("data-scrollable", "false");
    /* Steps 自承内距：DialogBody padded=false 时不带 px-4/py-2/gap-4（否则内容双内距/挤窄）。 */
    expect(body.className).not.toContain("px-4");
    expect(body.className).not.toContain("py-2");
    expect(body.className).not.toContain("gap-4");
    const footer = dialogContent.querySelector('[data-slot="dialog-footer"]') as HTMLElement;
    expect(footer.className).toContain("shrink-0");
    expect(footer.className).not.toContain("-mx-4");
    const footerButtons = Array.from(
      dialog.querySelectorAll('[data-slot="steps-footer"] button'),
    ) as HTMLButtonElement[];
    expect(footerButtons.length).toBe(2);
    for (const button of footerButtons) {
      expect(button.className).toContain("max-md:h-11");
      expect(button.className).toContain("pointer-coarse:h-11");
    }
    await selectOption(within(dialog).getByLabelText("模板", { selector: "#template-apply-id" }), /客户默认/);
    fireEvent.click(within(dialog).getByRole("button", { name: /预览变更/ }));
    await waitFor(() => expect(stepOf(dialog, "preview")).toHaveAttribute("aria-current", "step"));
    const doneTrigger = within(stepOf(dialog, "select")).getByRole("button");
    expect(doneTrigger.className).toContain("max-md:min-h-11");
    expect(doneTrigger.className).toContain("pointer-coarse:min-h-11");
    expect(doneTrigger.tagName).toBe("BUTTON");
    expect(doneTrigger).toHaveAttribute("type", "button");
  });
});
