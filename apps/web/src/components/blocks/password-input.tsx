// FDE2E Hive web —— 密码输入框（带可见/隐藏切换，官方 InputGroup 组合）
//
// 需求（Owner 2026-12-31）：「account 的登录页面的密码输入框，需要支持切换可见与否」。
// 官方件组合：InputGroup + InputGroupInput（底层仍是官方 Input）+ InputGroupAddon/InputGroupButton
// （底层官方 Button）+ lucide EyeIcon/EyeOffIcon 单色图标；type 在 password/text 间切换，值由
// 父级受控/register 透传不变。可访问性：aria-label 随状态切换（显示密码 / 隐藏密码）、
// aria-pressed、移动端 44px 触控热区。
import { useState } from "react";
import { EyeIcon, EyeOffIcon } from "lucide-react";

import {
  InputGroup,
  InputGroupAddon,
  InputGroupButton,
  InputGroupInput,
} from "@/components/ui/input-group";

export function PasswordInput({
  className,
  ...inputProps
}: Omit<React.ComponentProps<"input">, "type">) {
  const [visible, setVisible] = useState(false);
  return (
    <InputGroup className={className}>
      <InputGroupInput {...inputProps} type={visible ? "text" : "password"} />
      <InputGroupAddon align="inline-end">
        <InputGroupButton
          type="button"
          variant="ghost"
          size="icon-xs"
          className="text-muted-foreground hover:text-foreground size-8 max-md:size-11 pointer-coarse:size-11"
          aria-label={visible ? "隐藏密码" : "显示密码"}
          aria-pressed={visible}
          aria-controls={inputProps.id}
          disabled={inputProps.disabled}
          onClick={() => setVisible((value) => !value)}
        >
          {visible ? <EyeOffIcon aria-hidden="true" /> : <EyeIcon aria-hidden="true" />}
        </InputGroupButton>
      </InputGroupAddon>
    </InputGroup>
  );
}
