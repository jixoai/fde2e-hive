// FDE2E Hive web —— 商品货架 `/pay/products` 单测（feat-pay-products-recharge-queue）
//
// 覆盖：列表成功（名称/分类/原价/到账积分/状态/二维码池计数）、池为 0 的 Tooltip 提示、
// 新建/编辑/删除对话框（校验、POST/PUT/DELETE 载荷、409 提示）、无 pay:operate 权限门、
// 403 权限不足态、错误态与 404 服务端错误。
import { afterEach, describe, expect, it, vi } from "vitest";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { Route, Routes } from "react-router";

import { PayApp } from "@/routes/pay/pay-app";
import {
  buildProductCreateInput,
  buildProductUpdateInput,
  emptyProductForm,
} from "@/routes/pay/products-page";
import { renderPage } from "@/test/list-harness";
import { PAY_APP, PAY_PRODUCT, mountPayApi } from "@/routes/pay/pay-test-fixtures";
import { splitDialogSummary } from "@/test/dialog-layout";

vi.mock("sonner", () => ({ toast: { success: vi.fn(), error: vi.fn() } }));

function renderPay(route: string) {
  return renderPage(
    <Routes>
      <Route path="/pay/*" element={<PayApp />} />
    </Routes>,
    { route },
  );
}

afterEach(() => {
  vi.unstubAllGlobals();
  window.localStorage.clear();
});

async function chooseOption(trigger: HTMLElement, optionName: string) {
  fireEvent.pointerDown(trigger, { button: 0, ctrlKey: false });
  fireEvent.click(trigger);
  const option = await screen.findByRole("option", { name: optionName });
  fireEvent.pointerDown(option, { button: 0, ctrlKey: false });
  fireEvent.pointerUp(option, { button: 0, ctrlKey: false });
  fireEvent.click(option);
}

describe("buildProductCreateInput / buildProductUpdateInput", () => {
  it("缺必填项返回字段错误；齐全时产出对齐后端的输入形状", () => {
    const empty = buildProductCreateInput(emptyProductForm());
    expect(empty.ok).toBe(false);
    if (!empty.ok) {
      expect(empty.errors.appId).toBeTruthy();
      expect(empty.errors.category).toBeTruthy();
      expect(empty.errors.name).toBeTruthy();
      expect(empty.errors.priceCents).toBeTruthy();
    }

    const full = buildProductCreateInput({
      ...emptyProductForm(),
      appId: PAY_APP.id,
      category: "Chat-Points",
      name: "100 积分",
      description: "  description ",
      thumbnailUrl: "https://example.com/thumb.png",
      priceCents: "1000",
      creditsCents: "100",
      status: "listed",
      sortOrder: "2",
    });
    expect(full.ok).toBe(true);
    if (full.ok) {
      expect(full.input).toEqual({
        appId: PAY_APP.id,
        category: "chat-points",
        name: "100 积分",
        description: "description",
        thumbnailUrl: "https://example.com/thumb.png",
        priceCents: 1000,
        creditsCents: 100,
        status: "listed",
        sortOrder: 2,
      });
    }
  });

  it("编辑载荷把空缩略图与空积分编码为清空值（thumbnailUrl:'' / creditsCents:-1）", () => {
    const result = buildProductUpdateInput({
      ...emptyProductForm(),
      appId: PAY_APP.id,
      category: "chat-points",
      name: "100 积分",
      priceCents: "1000",
    });
    expect(result.ok).toBe(true);
    if (result.ok) {
      expect(result.patch).toMatchObject({
        category: "chat-points",
        name: "100 积分",
        priceCents: 1000,
        thumbnailUrl: "",
        creditsCents: -1,
      });
    }
  });
});

describe("商品货架 /pay/products", () => {
  it("成功：显示名称、分类、原价、到账积分、状态、二维码池可用/总数", async () => {
    mountPayApi({ capabilities: ["pay:read"] });
    renderPay("/pay/products");

    expect(await screen.findByText("100 积分")).toBeInTheDocument();
    expect(screen.getByText("chat-points")).toBeInTheDocument();
    expect(screen.getAllByText("¥10.00").length).toBeGreaterThan(0);
    expect(screen.getAllByText("100").length).toBeGreaterThan(0);
    expect(screen.getAllByText("已上架").length).toBeGreaterThan(0);
    expect(screen.getByText("1/2")).toBeInTheDocument();
  });

  it("池为 0：显示 0/0 并带 Tooltip 提示回退手输金额", async () => {
    mountPayApi({
      capabilities: ["pay:read"],
      fixtures: { products: [{ ...PAY_PRODUCT, qrPoolCount: 0, qrPoolAvailable: 0 }] },
    });
    renderPay("/pay/products");

    const zero = await screen.findByText("0/0");
    expect(zero).toBeInTheDocument();
    fireEvent.focus(zero);
    expect(
      await screen.findByText(/二维码池为空：购买时回退为手输金额/),
    ).toBeInTheDocument();
  });

  it("空态：引导新建商品（有 pay:operate 时给出主操作）", async () => {
    mountPayApi({ capabilities: ["pay:read", "pay:operate"], fixtures: { products: [] } });
    renderPay("/pay/products");

    expect(await screen.findByText("还没有商品")).toBeInTheDocument();
    expect(screen.getAllByRole("button", { name: /新建商品/ }).length).toBeGreaterThan(0);
  });

  it("无 pay:operate：不显示新建商品入口，空态提示需要能力", async () => {
    mountPayApi({ capabilities: ["pay:read"], fixtures: { products: [] } });
    renderPay("/pay/products");

    expect(await screen.findByText("还没有商品")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /新建商品/ })).not.toBeInTheDocument();
    expect(screen.getByText(/创建商品需要「操作交易」能力/)).toBeInTheDocument();
  });

  it("错误态：可重试", async () => {
    mountPayApi({
      capabilities: ["pay:read"],
      errors: { "GET /api/pay/products": { code: "E_INTERNAL", message: "服务异常", status: 500 } },
    });
    renderPay("/pay/products");

    expect(await screen.findByText("商品暂时无法加载")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "重试" })).toBeInTheDocument();
  });

  it("403：显示权限不足态", async () => {
    mountPayApi({
      capabilities: ["pay:read"],
      errors: { "GET /api/pay/products": { code: "E_FORBIDDEN", message: "没有交易服务的访问权限", status: 403 } },
    });
    renderPay("/pay/products");

    expect(await screen.findByText("权限不足")).toBeInTheDocument();
  });

  it("筛选回写 URL 并透传 appId/category/status 给列表接口", async () => {
    const api = mountPayApi({ capabilities: ["pay:read"] });
    renderPay("/pay/products?category=chat-points&status=listed");

    await screen.findByText("100 积分");
    const listReq = api.requests.find((r) => r.path === "/api/pay/products" && r.method === "GET");
    expect(listReq?.search).toContain("category=chat-points");
    expect(listReq?.search).toContain("status=listed");
  });

  it("新建商品：校验必填 → 提交 POST 形状（appId/category/name/priceCents/creditsCents/status/sortOrder）", async () => {
    const api = mountPayApi({ capabilities: ["pay:read", "pay:operate"] });
    renderPay("/pay/products");
    await screen.findByText("100 积分");

    fireEvent.click(screen.getByRole("button", { name: /新建商品/ }));
    const dialog = await screen.findByRole("dialog", { name: "新建商品" });

    fireEvent.click(within(dialog).getByRole("button", { name: "创建商品" }));
    expect(await within(dialog).findByText("请选择归属应用")).toBeInTheDocument();
    expect(await within(dialog).findByText("请输入商品分类")).toBeInTheDocument();
    expect(await within(dialog).findByText("请输入商品名称")).toBeInTheDocument();
    expect(api.requests.some((r) => r.path === "/api/pay/products" && r.method === "POST")).toBe(false);

    await chooseOption(within(dialog).getByLabelText("交易应用"), "小满的空间（app_AbCdEfGhIjKlMnOpQrStUv）");
    fireEvent.change(within(dialog).getByLabelText("分类"), { target: { value: "chat-points" } });
    fireEvent.change(within(dialog).getByLabelText("名称"), { target: { value: "500 积分" } });
    fireEvent.change(within(dialog).getByLabelText("描述（可选）"), { target: { value: "500 积分充值" } });
    fireEvent.change(within(dialog).getByLabelText("缩略图 URL（可选）"), {
      target: { value: "https://example.com/500.png" },
    });
    fireEvent.change(within(dialog).getByLabelText("原价（分）"), { target: { value: "5000" } });
    fireEvent.change(within(dialog).getByLabelText("到账积分（可选）"), { target: { value: "500" } });
    fireEvent.change(within(dialog).getByLabelText("排序"), { target: { value: "3" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "创建商品" }));

    await waitFor(() =>
      expect(api.requests.some((r) => r.path === "/api/pay/products" && r.method === "POST")).toBe(true),
    );
    const post = api.requests.find((r) => r.path === "/api/pay/products" && r.method === "POST");
    expect(post?.body).toEqual({
      appId: PAY_APP.id,
      category: "chat-points",
      name: "500 积分",
      description: "500 积分充值",
      thumbnailUrl: "https://example.com/500.png",
      priceCents: 5000,
      creditsCents: 500,
      status: "listed",
      sortOrder: 3,
    });
  });

  it("编辑商品：表单预填 → 清空到账积分提交 creditsCents=-1", async () => {
    const api = mountPayApi({ capabilities: ["pay:read", "pay:operate"] });
    renderPay("/pay/products");
    await screen.findByText("100 积分");

    fireEvent.click(screen.getByRole("button", { name: "商品 100 积分 的更多操作" }));
    fireEvent.click(await screen.findByRole("menuitem", { name: "编辑" }));
    const dialog = await screen.findByRole("dialog", { name: "编辑商品" });

    expect((within(dialog).getByLabelText("名称") as HTMLInputElement).value).toBe("100 积分");
    expect((within(dialog).getByLabelText("原价（分）") as HTMLInputElement).value).toBe("1000");
    expect((within(dialog).getByLabelText("到账积分（可选）") as HTMLInputElement).value).toBe("100");

    fireEvent.change(within(dialog).getByLabelText("名称"), { target: { value: "100 积分（新版）" } });
    fireEvent.change(within(dialog).getByLabelText("到账积分（可选）"), { target: { value: "" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "保存商品" }));

    await waitFor(() =>
      expect(api.requests.some((r) => r.method === "PUT" && r.path === `/api/pay/products/${PAY_PRODUCT.id}`)).toBe(true),
    );
    const put = api.requests.find((r) => r.method === "PUT" && r.path === `/api/pay/products/${PAY_PRODUCT.id}`);
    expect(put?.body).toMatchObject({
      name: "100 积分（新版）",
      creditsCents: -1,
      thumbnailUrl: "https://example.com/thumb.png",
    });
  });

  it("编辑商品：服务端 404 时在对话框内展示错误", async () => {
    mountPayApi({
      capabilities: ["pay:read", "pay:operate"],
      errors: {
        [`PUT /api/pay/products/${PAY_PRODUCT.id}`]: { code: "E_NOT_FOUND", message: "商品不存在", status: 404 },
      },
    });
    renderPay("/pay/products");
    await screen.findByText("100 积分");

    fireEvent.click(screen.getByRole("button", { name: "商品 100 积分 的更多操作" }));
    fireEvent.click(await screen.findByRole("menuitem", { name: "编辑" }));
    const dialog = await screen.findByRole("dialog", { name: "编辑商品" });
    fireEvent.click(within(dialog).getByRole("button", { name: "保存商品" }));

    expect(await within(dialog).findByRole("alert")).toHaveTextContent("商品不存在");
  });

  it("删除商品：确认后 DELETE；409 被充值订单引用时展示错误提示", async () => {
    const api = mountPayApi({ capabilities: ["pay:read", "pay:operate"] });
    renderPay("/pay/products");
    await screen.findByText("100 积分");

    fireEvent.click(screen.getByRole("button", { name: "商品 100 积分 的更多操作" }));
    fireEvent.click(await screen.findByRole("menuitem", { name: "删除" }));
    const dialog = await screen.findByRole("alertdialog", { name: "删除商品？" });
    fireEvent.click(within(dialog).getByRole("button", { name: "删除商品" }));

    await waitFor(() =>
      expect(api.requests.some((r) => r.method === "DELETE" && r.path === `/api/pay/products/${PAY_PRODUCT.id}`)).toBe(true),
    );
  });

  it("删除商品被充值订单引用（409）：toast 错误且不关闭确认框", async () => {
    const { toast } = await import("sonner");
    mountPayApi({
      capabilities: ["pay:read", "pay:operate"],
      errors: {
        [`DELETE /api/pay/products/${PAY_PRODUCT.id}`]: {
          code: "E_CONFLICT",
          message: "商品已被充值订单引用，不能删除（可下架）",
          status: 409,
        },
      },
    });
    renderPay("/pay/products");
    await screen.findByText("100 积分");

    fireEvent.click(screen.getByRole("button", { name: "商品 100 积分 的更多操作" }));
    fireEvent.click(await screen.findByRole("menuitem", { name: "删除" }));
    const dialog = await screen.findByRole("alertdialog", { name: "删除商品？" });
    fireEvent.click(within(dialog).getByRole("button", { name: "删除商品" }));

    await waitFor(() => expect(toast.error).toHaveBeenCalled());
    expect(screen.getByRole("alertdialog", { name: "删除商品？" })).toBeInTheDocument();
  });
});


describe("商品页 · 新建商品对话框三段标准布局", () => {
  it("新建商品对话框为 split 三段：header 固定、DialogBody 唯一滚动、footer 固定", async () => {
    mountPayApi({ capabilities: ["pay:read", "pay:operate"] });
    renderPay("/pay/products");
    expect(await screen.findByText(PAY_PRODUCT.name)).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: /新建商品/ }));
    const dialog = await screen.findByRole("dialog", { name: "新建商品" });
    const info = splitDialogSummary(dialog);
    expect(info.allOk).toBe(true);
  });
});
