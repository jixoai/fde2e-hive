// FDE2E Hive web —— 表格三态行单测（骨架列数 / widths 覆盖 / 整行状态承载）
import { describe, expect, it } from "vitest";
import { render, screen, within } from "@testing-library/react";

import { TableSkeletonRows, TableStateRow } from "@/components/blocks/table-states";

function renderSkeleton(props: { rows?: number; columns: number; widths?: readonly string[] }) {
  return render(
    <table>
      <tbody>
        <TableSkeletonRows {...props} />
      </tbody>
    </table>,
  );
}

describe("TableSkeletonRows", () => {
  it("默认渲染 rows × columns 个骨架，且逐列宽度按 DEFAULT_WIDTHS 节奏", () => {
    const { container } = renderSkeleton({ rows: 2, columns: 3 });
    const rows = screen.getAllByRole("row");
    expect(rows).toHaveLength(2);
    for (const row of rows) {
      expect(within(row).getAllByRole("cell")).toHaveLength(3);
    }
    expect(container.querySelectorAll('[data-slot="skeleton"]')).toHaveLength(6);

    const cells = within(rows[0] as HTMLElement).getAllByRole("cell");
    expect(cells[0]?.querySelector('[data-slot="skeleton"]')).toHaveClass("w-40", "h-5");
    expect(cells[1]?.querySelector('[data-slot="skeleton"]')).toHaveClass("w-28", "h-5");
    expect(cells[2]?.querySelector('[data-slot="skeleton"]')).toHaveClass("w-32", "h-5");
  });

  it("widths 覆盖逐列宽度（无覆盖的列回退默认节奏）", () => {
    const { container } = renderSkeleton({
      rows: 1,
      columns: 3,
      widths: ["w-10", "w-12"],
    });
    const skeletons = container.querySelectorAll('[data-slot="skeleton"]');
    expect(skeletons[0]).toHaveClass("w-10");
    expect(skeletons[1]).toHaveClass("w-12");
    // 第三列没有覆盖 → 仍取默认节奏第 3 档。
    expect(skeletons[2]).toHaveClass("w-32");
  });

  it("columns 为 0 时按 1 列兜底（不留空行）", () => {
    const { container } = renderSkeleton({ rows: 1, columns: 0 });
    expect(container.querySelectorAll('[data-slot="skeleton"]')).toHaveLength(1);
  });

  it("超过默认宽度档位的列循环复用宽度节奏", () => {
    const { container } = renderSkeleton({ rows: 1, columns: 7 });
    const skeletons = container.querySelectorAll('[data-slot="skeleton"]');
    expect(skeletons[6]).toHaveClass("w-40");
  });
});

describe("TableStateRow", () => {
  it("横跨全部列承载状态内容", () => {
    render(
      <table>
        <tbody>
          <TableStateRow columns={4}>
            <span>还没有数据</span>
          </TableStateRow>
        </tbody>
      </table>,
    );
    const cell = screen.getByRole("cell");
    expect(cell).toHaveAttribute("colspan", "4");
    expect(cell).toHaveClass("whitespace-normal");
    expect(cell).toHaveTextContent("还没有数据");
    expect(screen.getByRole("row")).toHaveClass("hover:bg-transparent");
  });
});
