// FDE2E Hive web —— 能力选择器单测（change hive-console-ux-v2 W2.7）
//
// 覆盖：组头 N/M 口径（必修 1）、脏态保存提示（必修 2）、三态/继承/过期/不可用拦截、
// 搜索四路（名称/slug/说明/组名 + 无结果）、预设差异、风险计数、破坏性门、chips、a11y。
import { useState } from "react";
import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, within } from "@testing-library/react";

import {
  PermissionPicker,
  type PermissionItem,
  type PermissionPickerProps,
} from "@/components/blocks/permission-picker";
import { CAPABILITY_CATALOG } from "@/lib/capability-catalog";

function makeItems(): PermissionItem[] {
  return CAPABILITY_CATALOG.map((item) => {
    if (item.slug === "tokens:read" || item.slug === "audit:read") {
      return { ...item, state: "inherited", reason: "继承自父账号 hive-platform，不可移除" };
    }
    if (item.slug === "webrtc:issue") {
      return {
        ...item,
        state: "expired",
        reason: "试用额度已于 2025-10-30 到期，续订后可重新启用",
      };
    }
    if (item.slug === "capabilities:write") {
      return { ...item, state: "unavailable", reason: "仅主账号 hive-platform 可操作" };
    }
    return { ...item };
  });
}

type HarnessProps = Omit<PermissionPickerProps, "value" | "onChange"> & {
  initialValue?: string[];
  onChange?: (next: string[]) => void;
};

function Harness({ initialValue = [], onChange, ...props }: HarnessProps) {
  const [value, setValue] = useState<string[]>(initialValue);
  return (
    <PermissionPicker
      {...props}
      value={value}
      onChange={(next) => {
        setValue(next);
        onChange?.(next);
      }}
    />
  );
}

function group(name: string): HTMLElement {
  return screen.getByRole("group", { name });
}

function rowCheckbox(name: string): HTMLElement {
  return screen.getByRole("checkbox", { name });
}

function searchInput(): HTMLElement {
  return screen.getByRole("searchbox", { name: "搜索能力" });
}

function saveButton(name: RegExp = /保存变更/): HTMLElement {
  return screen.getByRole("button", { name });
}

describe("PermissionPicker · 组头与三态", () => {
  it("组头「已选 N/M」分子只数可调项，继承项由「N 项锁定」表达（必修 1）", () => {
    render(<Harness items={makeItems()} variant="page" baseline={[]} />);

    const tokens = group("令牌");
    expect(within(tokens).getByText("已选 0/1")).toBeInTheDocument();
    expect(within(tokens).getByText("1 项锁定")).toBeInTheDocument();

    fireEvent.click(within(tokens).getByRole("checkbox", { name: "管理令牌" }));

    const tokensAfter = group("令牌");
    expect(within(tokensAfter).getByText("已选 1/1")).toBeInTheDocument();
    /* 继承的「查看令牌」不进入分子，因此永远不会出现 2/2。 */
    expect(within(tokensAfter).queryByText("已选 2/2")).toBeNull();

    const audit = group("审计");
    expect(within(audit).getByText("已选 1（继承）")).toBeInTheDocument();
    expect(within(audit).getByText("1 项锁定")).toBeInTheDocument();
    expect(
      within(audit).getByRole("checkbox", { name: /^审计：已选 1（继承）/ }),
    ).toHaveAttribute("aria-disabled", "true");
  });

  it("组头三态：空 → mixed → 全选；锁定项不参与判定", () => {
    render(<Harness items={makeItems()} variant="page" baseline={[]} />);

    const domains = group("域名");
    const tri = () => within(group("域名")).getByRole("checkbox", { name: /^域名：/ });
    expect(tri()).toHaveAttribute("aria-checked", "false");

    fireEvent.click(within(domains).getByRole("checkbox", { name: "查看域名" }));
    expect(tri()).toHaveAttribute("aria-checked", "mixed");
    /* 部分选中必须显示混合态（横杠），而不是全选勾。 */
    expect(tri()).toHaveAttribute("data-indeterminate");
    const mixedIndicator = tri().querySelector('[data-slot="checkbox-indicator"]');
    const icons = Array.from(mixedIndicator?.querySelectorAll("svg") ?? []);
    expect(icons).toHaveLength(2);
    const minus = icons.find((icon) => icon.classList.contains("lucide-minus"));
    const check = icons.find((icon) => icon.classList.contains("lucide-check"));
    expect(minus).toHaveClass("group-data-[indeterminate]:block");
    expect(check).toHaveClass("group-data-[indeterminate]:hidden");

    fireEvent.click(tri());
    expect(tri()).toHaveAttribute("aria-checked", "true");
    expect(tri()).not.toHaveAttribute("data-indeterminate");
    expect(within(group("域名")).getByText("已选 3/3")).toBeInTheDocument();
  });

  it("继承 / 已过期 / 不可用真实拦截：禁用、不可聚焦、点击不改变选择", () => {
    const onChange = vi.fn();
    render(
      <Harness items={makeItems()} variant="page" baseline={[]} onChange={onChange} />,
    );

    const inherited = rowCheckbox("查看令牌");
    expect(inherited).toHaveAttribute("aria-disabled", "true");
    expect(inherited).toHaveAttribute("tabindex", "-1");
    fireEvent.click(inherited);

    const expired = rowCheckbox("签发音视频凭证");
    expect(expired).toHaveAttribute("aria-disabled", "true");
    expect(expired).toHaveAttribute("tabindex", "-1");
    fireEvent.click(expired);

    const unavailable = rowCheckbox("修改能力分配");
    expect(unavailable).toHaveAttribute("aria-disabled", "true");
    fireEvent.click(unavailable);

    expect(onChange).not.toHaveBeenCalled();
    expect(within(group("令牌")).getByText("继承自父账号 hive-platform，不可移除")).toBeInTheDocument();
    expect(within(group("实时音视频")).getByText(/试用额度已于/)).toBeInTheDocument();
    expect(within(group("能力管理")).getByText("仅主账号 hive-platform 可操作")).toBeInTheDocument();
  });

  it("全锁定且无继承的组显示「无可调项」，锁定数仍单列", () => {
    const items: PermissionItem[] = [
      {
        slug: "custom:read",
        name: "只读 X",
        group: "custom",
        risk: "read",
        state: "unavailable",
        reason: "仅主账号可操作",
      },
    ];
    render(<Harness items={items} variant="page" baseline={[]} />);
    const custom = group("custom");
    expect(within(custom).getByText("无可调项")).toBeInTheDocument();
    expect(within(custom).getByText("1 项锁定")).toBeInTheDocument();
  });

  it("危险行的读屏 meta 补「不可逆」（必修 5）", () => {
    render(<Harness items={makeItems()} variant="page" baseline={[]} />);
    const danger = rowCheckbox("释放域名");
    const ids = (danger.getAttribute("aria-describedby") ?? "").split(" ");
    const metaId = ids.find((id) => id.endsWith("-meta"));
    expect(metaId).toBeTruthy();
    expect(document.getElementById(metaId as string)).toHaveTextContent("权限等级危险，不可逆");
  });
});

describe("PermissionPicker · 搜索", () => {
  it("名称 / slug / 说明三合一即时过滤并高亮 <mark>", () => {
    render(<Harness items={makeItems()} variant="page" baseline={[]} />);

    fireEvent.change(searchInput(), { target: { value: "设备指纹" } });
    expect(rowCheckbox("查看审计日志")).toBeInTheDocument();
    expect(screen.queryByRole("checkbox", { name: "查看域名" })).toBeNull();
    expect(document.querySelectorAll("mark").length).toBeGreaterThan(0);

    fireEvent.change(searchInput(), { target: { value: "tunnels:release" } });
    expect(rowCheckbox("释放隧道")).toBeInTheDocument();
    expect(screen.queryByRole("checkbox", { name: "查看域名" })).toBeNull();
    expect(document.querySelectorAll("mark").length).toBeGreaterThan(0);

    fireEvent.change(searchInput(), { target: { value: "隧道" } });
    expect(rowCheckbox("查看隧道")).toBeInTheDocument();
    expect(rowCheckbox("管理隧道")).toBeInTheDocument();
    expect(rowCheckbox("释放隧道")).toBeInTheDocument();
    expect(screen.queryByRole("checkbox", { name: "查看域名" })).toBeNull();
  });

  it("无结果空态给清空 CTA，清空后恢复完整目录", () => {
    render(<Harness items={makeItems()} variant="page" baseline={[]} />);

    fireEvent.change(searchInput(), { target: { value: "zzz-not-found" } });
    expect(screen.getByText("没有匹配的能力")).toBeInTheDocument();
    expect(screen.queryByRole("checkbox", { name: "查看域名" })).toBeNull();

    const clearButtons = screen.getAllByRole("button", { name: "清空搜索" });
    fireEvent.click(clearButtons[clearButtons.length - 1] as HTMLElement);

    expect(rowCheckbox("查看域名")).toBeInTheDocument();
    expect(screen.queryByText("没有匹配的能力")).toBeNull();
  });

  it("搜索时自动展开有结果的组（折叠状态不再遮挡命中项）", () => {
    render(<Harness items={makeItems()} variant="page" baseline={[]} />);

    fireEvent.click(within(group("隧道")).getByRole("button"));
    expect(within(group("隧道")).getByRole("button")).toHaveAttribute("aria-expanded", "false");
    expect(within(group("隧道")).queryByRole("checkbox", { name: "查看隧道" })).toBeNull();

    fireEvent.change(searchInput(), { target: { value: "释放" } });

    const tunnels = group("隧道");
    expect(within(tunnels).getByRole("button")).toHaveAttribute("aria-expanded", "true");
    expect(within(tunnels).getByRole("checkbox", { name: "释放隧道" })).toBeInTheDocument();
  });
});

describe("PermissionPicker · 预设", () => {
  it("一键套用只写入可授予项，提示只写「已应用」并由摘要承担净变化", () => {
    const onChange = vi.fn();
    render(
      <Harness items={makeItems()} variant="dialog" baseline={[]} onChange={onChange} />,
    );

    fireEvent.click(screen.getByRole("button", { name: /运维/ }));

    expect(onChange).toHaveBeenLastCalledWith([
      "domains:read",
      "domains:write",
      "tunnels:read",
      "tunnels:write",
      "tunnels:release",
      "accounts:read",
      "accounts:write",
      "webrtc:read",
      "settings:read",
    ]);

    const noticeTitle = screen.getByText("已应用「运维」");
    const notice = noticeTitle.closest("details");
    expect(notice).not.toBeNull();
    /* 提示不重复净变化计数；新增/移除清单仍在详情里。 */
    expect(notice?.querySelector("summary")?.textContent).toBe("已应用「运维」");
    expect(within(notice as HTMLElement).getByText("新增")).toBeInTheDocument();
    expect(within(notice as HTMLElement).getByText("移除")).toBeInTheDocument();
    expect(within(notice as HTMLElement).getAllByRole("listitem").length).toBeGreaterThan(0);

    /* 授予按钮文案区分继承：生效 11 项、其中 2 项继承（必修 4）。 */
    expect(
      screen.getByRole("button", { name: /授予 11 项能力（含 2 项继承）/ }),
    ).toBeInTheDocument();
  });

  it("手动改动后预设提示消失", () => {
    render(<Harness items={makeItems()} variant="dialog" baseline={[]} />);

    fireEvent.click(screen.getByRole("button", { name: /只读/ }));
    expect(screen.getByText("已应用「只读」")).toBeInTheDocument();

    fireEvent.click(rowCheckbox("管理令牌"));
    expect(screen.queryByText("已应用「只读」")).toBeNull();
  });
});

describe("PermissionPicker · 摘要与保存提示", () => {
  it("风险计数随选择实时聚合，危险项点名", () => {
    render(<Harness items={makeItems()} variant="page" baseline={[]} />);

    fireEvent.click(rowCheckbox("释放域名"));
    fireEvent.click(rowCheckbox("查看域名"));

    const summary = screen.getByLabelText("变更摘要");
    expect(within(summary).getByText("危险 · 破坏性")).toBeInTheDocument();
    expect(within(summary).getByText("安全 · 只读")).toBeInTheDocument();
    expect(screen.getByText(/1 项破坏性能力/)).toBeInTheDocument();
    expect(screen.getByText(/保存后立即生效且不可撤销/)).toBeInTheDocument();
  });

  it("脏态只显示 diff 文案，不显示「已保存 · 共 N」（必修 2）", () => {
    const view = render(
      <Harness
        items={makeItems()}
        variant="page"
        savedCount={5}
        dirty={{ added: 2, removed: 1 }}
      />,
    );

    expect(screen.getByText("有未保存的变更（新增 2 · 回收 1）")).toBeInTheDocument();
    expect(screen.queryByText(/已保存 · 共 5/)).toBeNull();

    view.rerender(
      <Harness items={makeItems()} variant="page" savedCount={5} dirty={null} />,
    );
    expect(screen.getByText("已保存 · 共 5 项")).toBeInTheDocument();
  });

  it("保存时冻结 savedCount 快照：保存后即使调用方 savedCount 滞后也按提交数量显示", () => {
    const onSave = vi.fn();
    const view = render(
      <Harness
        items={makeItems()}
        variant="page"
        baseline={[]}
        savedCount={3}
        initialValue={["domains:read", "domains:write"]}
        onSave={onSave}
      />,
    );

    expect(screen.getByText("有未保存的变更（新增 2 · 回收 0）")).toBeInTheDocument();
    fireEvent.click(saveButton());
    expect(onSave).toHaveBeenCalledTimes(1);
    expect(onSave.mock.calls[0]?.[0]).toEqual(["domains:read", "domains:write"]);

    view.rerender(
      <Harness
        items={makeItems()}
        variant="page"
        baseline={[]}
        savedCount={3}
        dirty={null}
        initialValue={["domains:read", "domains:write"]}
        onSave={onSave}
      />,
    );
    expect(screen.getByText(/已保存 · 共 2 项/)).toBeInTheDocument();
  });

  it("chips 可移除可调整项；继承 chip 带锁且不可移除", () => {
    const onChange = vi.fn();
    render(
      <Harness
        items={makeItems()}
        variant="page"
        baseline={[]}
        initialValue={["domains:read"]}
        onChange={onChange}
      />,
    );

    const summary = screen.getByLabelText("变更摘要");
    expect(within(summary).getByText("查看令牌")).toBeInTheDocument();
    expect(within(summary).getAllByText("继承项，不可移除").length).toBeGreaterThan(0);
    expect(within(summary).queryByRole("button", { name: "移除 查看令牌" })).toBeNull();

    fireEvent.click(within(summary).getByRole("button", { name: "移除 查看域名" }));
    expect(onChange).toHaveBeenLastCalledWith([]);
  });
});

describe("PermissionPicker · 破坏性门", () => {
  it("有破坏性项且未勾选确认 → 不可保存；勾选后放行并回调", () => {
    const onSave = vi.fn();
    render(
      <Harness items={makeItems()} variant="page" baseline={[]} onSave={onSave} />,
    );

    fireEvent.click(rowCheckbox("释放域名"));
    const save = saveButton();
    expect(save).toBeDisabled();

    fireEvent.click(screen.getByRole("checkbox", { name: /我确认这些能力可释放或吊销资源/ }));
    expect(saveButton()).toBeEnabled();

    fireEvent.click(saveButton());
    expect(onSave).toHaveBeenCalledTimes(1);
    expect(onSave.mock.calls[0]?.[0]).toEqual(["domains:release"]);
  });

  it("onConfirmDestructive 返回 false 时阻止保存", () => {
    const onSave = vi.fn();
    const veto = vi.fn(() => false);
    render(
      <Harness
        items={makeItems()}
        variant="page"
        baseline={[]}
        onSave={onSave}
        onConfirmDestructive={veto}
      />,
    );

    fireEvent.click(rowCheckbox("释放隧道"));
    fireEvent.click(screen.getByRole("checkbox", { name: /我确认这些能力可释放或吊销资源/ }));
    fireEvent.click(saveButton());

    expect(veto).toHaveBeenCalledTimes(1);
    expect(onSave).not.toHaveBeenCalled();
  });

  it("baseline 里已有的危险项不触发破坏性门（只对本次新增的 danger 确认）", () => {
    const onSave = vi.fn();
    render(
      <Harness
        items={makeItems()}
        variant="page"
        baseline={["tunnels:release"]}
        initialValue={["tunnels:release"]}
        onSave={onSave}
      />,
    );

    fireEvent.click(rowCheckbox("查看域名"));
    expect(saveButton()).toBeEnabled();
    fireEvent.click(saveButton());
    expect(onSave).toHaveBeenCalledTimes(1);
    expect(screen.queryByText(/项破坏性能力待授予/)).toBeNull();
  });

  it("移除全部危险项后仍会询问 onConfirmDestructive（供调用方弹二次确认）", () => {
    const onSave = vi.fn();
    const veto = vi.fn(() => false);
    render(
      <Harness
        items={makeItems()}
        variant="page"
        baseline={["tunnels:release"]}
        initialValue={["tunnels:release"]}
        onSave={onSave}
        onConfirmDestructive={veto}
      />,
    );

    fireEvent.click(rowCheckbox("释放隧道"));
    fireEvent.click(saveButton());

    expect(veto).toHaveBeenCalledTimes(1);
    expect(onSave).not.toHaveBeenCalled();
  });
});

describe("PermissionPicker · 形态与只读", () => {
  it("page 形态渲染左栏 header slot 与右栏摘要", () => {
    render(
      <Harness
        items={makeItems()}
        variant="page"
        baseline={[]}
        header={<div>主体面板</div>}
      />,
    );
    expect(screen.getByText("主体面板")).toBeInTheDocument();
    expect(screen.getByLabelText("变更摘要")).toBeInTheDocument();
  });

  it("hideSave（page 形态）：隐藏内置保存按钮与危险授予门（由步骤 3 承担），保留重置与「待确认」摘要", () => {
    const onSave = vi.fn();
    render(
      <Harness
        items={makeItems()}
        variant="page"
        baseline={[]}
        initialValue={["domains:read"]}
        onSave={onSave}
        hideSave
      />,
    );
    expect(screen.queryByRole("button", { name: /保存变更/ })).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: /重置/ })).toBeInTheDocument();
    /* 摘要照常展示 diff 与已选/风险计数（步骤 3 读取同一份模型）。 */
    const summary = screen.getByLabelText("变更摘要");
    expect(within(summary).getByText("变更摘要")).toBeInTheDocument();
    expect(within(summary).getByText("待确认")).toBeInTheDocument();
    expect(within(summary).queryByText("保存后生效")).not.toBeInTheDocument();
    expect(within(summary).getAllByText("查看域名").length).toBeGreaterThan(0);
    /* 新授予破坏性能力的确认勾选随保存按钮一起交给外层确认步，不在目录里出现。 */
    fireEvent.click(rowCheckbox("释放域名"));
    expect(screen.queryByText(/项破坏性能力待授予/)).not.toBeInTheDocument();
    expect(onSave).not.toHaveBeenCalled();
  });

  it("dialog 形态：搜索在顶部、目录可滚、摘要压底", () => {
    render(<Harness items={makeItems()} variant="dialog" baseline={[]} />);
    expect(searchInput()).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /授予 2 项能力（含 2 项继承）/ })).toBeInTheDocument();
    /* 无可调整选择时，恒定生效的继承项仍出现在底部 chips 里。 */
    expect(screen.getAllByText("查看令牌").length).toBeGreaterThan(0);
  });

  it("readOnly：所有 checkbox/预设/保存均禁用，仍可搜索浏览", () => {
    render(<Harness items={makeItems()} variant="page" baseline={[]} readOnly />);
    for (const checkbox of screen.getAllByRole("checkbox")) {
      /* Base UI 的 Checkbox 是非原生 span：禁用语义在 aria-disabled + tabindex=-1。 */
      expect(checkbox).toHaveAttribute("aria-disabled", "true");
      expect(checkbox).toHaveAttribute("tabindex", "-1");
    }
    expect(screen.getByRole("button", { name: /只读/ })).toBeDisabled();
    expect(screen.getByRole("button", { name: /运维/ })).toBeDisabled();
    expect(saveButton()).toBeDisabled();
    fireEvent.change(searchInput(), { target: { value: "释放" } });
    expect(rowCheckbox("释放隧道")).toBeInTheDocument();
  });
});

describe("PermissionPicker · dialog 形态 hideSave（外层 Steps 页脚承接）", () => {
  it("dialog hideSave：隐藏内置取消/保存动作与危险授予门，保留统计、chips 与未保存提示", () => {
    const onSave = vi.fn();
    const onCancel = vi.fn();
    render(
      <Harness
        items={makeItems()}
        variant="dialog"
        baseline={[]}
        onSave={onSave}
        onCancel={onCancel}
        hideSave
      />,
    );
    /* 无内置「取消 / 授予 N 项能力」动作行。 */
    expect(screen.queryByRole("button", { name: "取消" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /授予 \d+ 项能力/ })).not.toBeInTheDocument();
    expect(onSave).not.toHaveBeenCalled();
    expect(onCancel).not.toHaveBeenCalled();
    /* 底部摘要统计与 chips 保留（继承项也出现在 chips 里）。 */
    expect(screen.getByText("已选")).toBeInTheDocument();
    expect(screen.getByText(/安全 \d+/)).toBeInTheDocument();
    expect(screen.getAllByText("查看令牌").length).toBeGreaterThan(0);
    /* 新授予破坏性能力的告警与确认勾选随保存一起交给外层确认步。 */
    fireEvent.click(rowCheckbox("释放域名"));
    expect(screen.queryByText(/项破坏性能力/)).not.toBeInTheDocument();
    expect(screen.queryByRole("checkbox", { name: /我确认这些能力可释放或吊销资源/ })).not.toBeInTheDocument();
    /* 未保存提示保留且随选择更新。 */
    expect(screen.getByText(/有未保存的变更（新增 1/)).toBeInTheDocument();
    /* 预设差异提示在 dialog + hideSave 下默认折叠（不挤占列表视口；摘要区仍有统计/chips）。 */
    fireEvent.click(screen.getByRole("button", { name: /运维/ }));
    const notice = screen.getByText("已应用「运维」").closest("details");
    expect(notice).not.toBeNull();
    expect(notice).not.toHaveAttribute("open");
    expect(within(notice as HTMLElement).getAllByRole("listitem").length).toBeGreaterThan(0);
    /* 未传 hideSave 的 dialog 形态（/invite-registrations）保持展开：已有「已应用」用例覆盖 summary 可见。 */
  });

  it("dialog 默认（未传 hideSave）：仍渲染取消与内置保存动作（/invite-registrations 不回归）", () => {
    const onSave = vi.fn();
    render(
      <Harness
        items={makeItems()}
        variant="dialog"
        baseline={[]}
        onSave={onSave}
        onCancel={vi.fn()}
      />,
    );
    expect(screen.getByRole("button", { name: "取消" })).toBeInTheDocument();
    const saveBtn = screen.getByRole("button", { name: /授予 \d+ 项能力/ });
    expect(saveBtn).toBeInTheDocument();
    /* 390 触控：摘要条动作带 44px 触控类。 */
    expect(screen.getByRole("button", { name: "取消" }).className).toContain("max-md:h-11");
    expect(saveBtn.className).toContain("max-md:h-11");
    fireEvent.click(rowCheckbox("释放域名"));
    /* 危险授予门仍生效：出现破坏性告警与确认勾选，未勾选确认时内置保存被禁用。 */
    expect(screen.getByText(/项破坏性能力/)).toBeInTheDocument();
    const gate = screen.getByRole("checkbox", { name: /我确认这些能力可释放或吊销资源/ });
    expect(screen.getByRole("button", { name: /授予 \d+ 项能力/ })).toBeDisabled();
    fireEvent.click(gate);
    expect(screen.getByRole("button", { name: /授予 \d+ 项能力/ })).toBeEnabled();
  });
});
