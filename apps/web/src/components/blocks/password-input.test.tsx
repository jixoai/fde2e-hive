// FDE2E Hive web —— PasswordInput 单测（type 切换 / aria-label / aria-pressed / 值保留）
import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen } from "@testing-library/react";

import { PasswordInput } from "@/components/blocks/password-input";

describe("PasswordInput", () => {
  it("默认 password；切换后 text，再切换回 password，值不变", () => {
    const { container } = render(<PasswordInput id="pw" aria-label="密码" />);
    const input = screen.getByLabelText("密码");
    expect(input).toHaveAttribute("type", "password");

    fireEvent.change(input, { target: { value: "p@ssw0rd" } });
    fireEvent.click(screen.getByRole("button", { name: "显示密码" }));
    expect(screen.getByLabelText("密码")).toHaveAttribute("type", "text");
    expect(screen.getByLabelText("密码")).toHaveValue("p@ssw0rd");
    expect(screen.getByRole("button", { name: "隐藏密码" })).toHaveAttribute("aria-pressed", "true");

    fireEvent.click(screen.getByRole("button", { name: "隐藏密码" }));
    expect(screen.getByLabelText("密码")).toHaveAttribute("type", "password");
    expect(screen.getByLabelText("密码")).toHaveValue("p@ssw0rd");
    expect(container.querySelector('[data-slot="input-group"]')).not.toBeNull();
  });

  it("透传 autoComplete / required / aria-invalid 等属性；禁用时切换按钮不可点", () => {
    render(<PasswordInput id="pw" aria-label="密码" autoComplete="current-password" required disabled />);
    const input = screen.getByLabelText("密码");
    expect(input).toHaveAttribute("autocomplete", "current-password");
    expect(input).toBeRequired();
    expect(screen.getByRole("button", { name: "显示密码" })).toBeDisabled();
  });

  it("切换按钮带移动端 44px 热区类（max-md:size-11 / pointer-coarse:size-11）与 type=button", () => {
    render(<PasswordInput id="pw" aria-label="密码" />);
    const toggle = screen.getByRole("button", { name: "显示密码" });
    expect(toggle).toHaveAttribute("type", "button");
    expect(toggle.className).toContain("max-md:size-11");
    expect(toggle.className).toContain("pointer-coarse:size-11");
  });

  it("受控 onChange 照常触发（值由父级管理）", () => {
    const onChange = vi.fn();
    render(<PasswordInput id="pw" aria-label="新密码" value="abc" onChange={onChange} />);
    fireEvent.change(screen.getByLabelText("新密码"), { target: { value: "abcd" } });
    expect(onChange).toHaveBeenCalledTimes(1);
    expect(screen.getByLabelText("新密码")).toHaveValue("abc");
  });
});
