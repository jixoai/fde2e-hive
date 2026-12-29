// FDE2E Hive web —— Token API 成员账号弹窗（启用成员 / 修改名称与席位 / 启用成功提示）
//
// 成员没有授权码明文：这里只管理 FDE2E 账号访问的启用、名称与席位，不显示任何密码或授权码；
// 成功对话框只提示「使用 FDE2E 账号密码直接登录」，不出现明文/复制授权码。
import { useEffect, useId, useState } from "react";
import { UserRoundIcon, UserRoundPlusIcon } from "lucide-react";
import { toast } from "sonner";

import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Field, FieldDescription, FieldError, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Spinner } from "@/components/ui/spinner";
import type { SubAccount, TokenAPICode } from "@/lib/api";
import { errorMessage } from "@/lib/errors";

import {
  useCreateTokenApiMember,
  useSubAccountsQuery,
  useTokenApiMembers,
  useUpdateTokenApiMember,
} from "./token-api-hooks";
import {
  MEMBER_DEFAULT_MAX_DEVICES,
  tokenApiSubjectTitle,
  validateMemberCreateForm,
  validateMemberEditForm,
  type MemberFormField,
} from "./token-api-model";

/** 可填入的成员候选（来自 /api/accounts/sub；读取失败则静默不显示）。 */
function CandidateList({
  candidates,
  selectedUsername,
  enabledUsernames,
  onPick,
}: {
  candidates: SubAccount[];
  selectedUsername: string;
  enabledUsernames: ReadonlySet<string>;
  onPick: (account: SubAccount) => void;
}) {
  if (candidates.length === 0) return null;
  return (
    <div className="flex flex-col gap-1.5">
      <span className="text-xs font-medium text-muted-foreground">名下成员（点击填入）</span>
      <div className="flex flex-wrap gap-1.5">
        {candidates.map((account) => {
          const username = account.username ?? "";
          if (!username) return null;
          const selected = selectedUsername === username;
          const enabled = enabledUsernames.has(username);
          return (
            <Button
              key={account.id}
              type="button"
              variant={selected ? "default" : "outline"}
              size="xs"
              aria-pressed={selected}
              disabled={enabled}
              title={enabled ? "该成员已启用 Token API" : undefined}
              onClick={() => onPick(account)}
            >
              <span className="font-mono">{username}</span>
              {account.displayName && account.displayName !== username ? (
                <span className="text-xs opacity-80">{account.displayName}</span>
              ) : null}
              {enabled ? <span className="text-xs opacity-80">已启用</span> : null}
            </Button>
          );
        })}
      </div>
    </div>
  );
}

export function TokenApiCreateMemberDialog({
  open,
  onOpenChange,
  onCreated,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onCreated: (member: TokenAPICode) => void;
}) {
  const create = useCreateTokenApiMember();
  const membersQuery = useTokenApiMembers();
  const subAccountsQuery = useSubAccountsQuery(open);
  const [username, setUsername] = useState("");
  const [name, setName] = useState("");
  const [maxDevices, setMaxDevices] = useState(String(MEMBER_DEFAULT_MAX_DEVICES));
  const [errors, setErrors] = useState<Partial<Record<MemberFormField, string>>>({});
  const [serverError, setServerError] = useState<string | null>(null);
  const usernameId = useId();
  const nameId = useId();
  const maxDevicesId = useId();

  useEffect(() => {
    if (!open) return;
    setUsername("");
    setName("");
    setMaxDevices(String(MEMBER_DEFAULT_MAX_DEVICES));
    setErrors({});
    setServerError(null);
  }, [open]);

  const subAccounts = subAccountsQuery.data?.items ?? [];
  const enabledUsernames = new Set(
    (membersQuery.data?.items ?? [])
      .map((item) => item.member?.username ?? "")
      .filter(Boolean),
  );
  const candidates = subAccounts.filter(
    (account) => Boolean(account.username) && !account.banned,
  );

  const submit = () => {
    const validated = validateMemberCreateForm(username, name, maxDevices);
    if (Object.keys(validated.errors).length > 0) {
      setErrors(validated.errors);
      setServerError(null);
      return;
    }
    setErrors({});
    setServerError(null);
    create.mutate(
      {
        username: validated.username,
        ...(validated.name ? { name: validated.name } : {}),
        maxDevices: validated.maxDevices,
      },
      {
        onSuccess: (result) => {
          onOpenChange(false);
          onCreated(result.member);
        },
        onError: (error) => setServerError(errorMessage(error)),
      },
    );
  };

  return (
    <Dialog
      open={open}
      onOpenChange={(next) => {
        if (!next) {
          setErrors({});
          setServerError(null);
        }
        onOpenChange(next);
      }}
    >
      <DialogContent className="w-[calc(100vw-2rem)] sm:max-w-md">
        <DialogHeader>
          <DialogTitle>启用成员账号</DialogTitle>
          <DialogDescription>
            将企业成员启用为 Token API 主体：成员在客户端使用 Hive 用户名与密码直接登录，无需授权码。
          </DialogDescription>
        </DialogHeader>

        {serverError ? (
          <Alert variant="destructive">
            <AlertTitle>启用失败</AlertTitle>
            <AlertDescription>{serverError}</AlertDescription>
          </Alert>
        ) : null}

        <form
          className="flex flex-col gap-3"
          noValidate
          onSubmit={(event) => {
            event.preventDefault();
            submit();
          }}
        >
          <Field data-invalid={errors.username ? true : undefined}>
            <FieldLabel htmlFor={usernameId}>成员用户名</FieldLabel>
            <Input
              id={usernameId}
              value={username}
              maxLength={64}
              autoComplete="off"
              spellCheck={false}
              placeholder="例如：zhangsan"
              aria-invalid={errors.username ? true : undefined}
              aria-describedby={`${usernameId}-hint`}
              onChange={(event) => setUsername(event.target.value)}
            />
            {errors.username ? (
              <FieldError>{errors.username}</FieldError>
            ) : (
              <FieldDescription id={`${usernameId}-hint`}>
                请输入已开通的企业成员 Hive 用户名（须为本账号名下子成员；管理员可启用任意有效账号）。
              </FieldDescription>
            )}
          </Field>

          <CandidateList
            candidates={candidates}
            selectedUsername={username.trim()}
            enabledUsernames={enabledUsernames}
            onPick={(account) => {
              const picked = account.username ?? "";
              setUsername(picked);
              if (!name && account.displayName) setName(account.displayName);
              setErrors((current) => ({ ...current, username: undefined }));
              setServerError(null);
            }}
          />

          <Field data-invalid={errors.name ? true : undefined}>
            <FieldLabel htmlFor={nameId}>名称（可选）</FieldLabel>
            <Input
              id={nameId}
              value={name}
              maxLength={64}
              placeholder="例如：设计部 张三"
              aria-invalid={errors.name ? true : undefined}
              onChange={(event) => setName(event.target.value)}
            />
            {errors.name ? (
              <FieldError>{errors.name}</FieldError>
            ) : (
              <FieldDescription>用于在成员列表中辨识；留空时使用成员显示名。</FieldDescription>
            )}
          </Field>

          <Field data-invalid={errors.maxDevices ? true : undefined}>
            <FieldLabel htmlFor={maxDevicesId}>设备席位上限</FieldLabel>
            <Input
              id={maxDevicesId}
              type="number"
              min={1}
              max={100}
              value={maxDevices}
              aria-invalid={errors.maxDevices ? true : undefined}
              onChange={(event) => setMaxDevices(event.target.value)}
            />
            {errors.maxDevices ? (
              <FieldError>{errors.maxDevices}</FieldError>
            ) : (
              <FieldDescription>默认 3 台；范围 1–100。</FieldDescription>
            )}
          </Field>

          <DialogFooter className="mt-1">
            <Button
              type="button"
              variant="outline"
              onClick={() => onOpenChange(false)}
              disabled={create.isPending}
            >
              取消
            </Button>
            <Button type="submit" disabled={create.isPending}>
              {create.isPending ? (
                <Spinner data-icon="inline-start" />
              ) : (
                <UserRoundPlusIcon data-icon="inline-start" />
              )}
              启用成员
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

export function TokenApiEditMemberDialog({
  open,
  member,
  onOpenChange,
}: {
  open: boolean;
  member: TokenAPICode | null;
  onOpenChange: (open: boolean) => void;
}) {
  const update = useUpdateTokenApiMember();
  const [name, setName] = useState("");
  const [maxDevices, setMaxDevices] = useState(String(MEMBER_DEFAULT_MAX_DEVICES));
  const [errors, setErrors] = useState<Partial<Record<MemberFormField, string>>>({});
  const [serverError, setServerError] = useState<string | null>(null);
  const nameId = useId();
  const maxDevicesId = useId();

  useEffect(() => {
    if (!open) return;
    setName(member ? tokenApiSubjectTitle(member) : "");
    setMaxDevices(String(member?.maxDevices ?? MEMBER_DEFAULT_MAX_DEVICES));
    setErrors({});
    setServerError(null);
  }, [open, member]);

  const submit = () => {
    if (!member) return;
    const validated = validateMemberEditForm(name, maxDevices);
    if (Object.keys(validated.errors).length > 0) {
      setErrors(validated.errors);
      setServerError(null);
      return;
    }
    setErrors({});
    setServerError(null);
    update.mutate(
      {
        id: member.id,
        patch: { name: validated.name, maxDevices: validated.maxDevices },
      },
      {
        onSuccess: () => {
          toast.success(`已保存成员「${validated.name}」`);
          onOpenChange(false);
        },
        onError: (error) => setServerError(errorMessage(error)),
      },
    );
  };

  return (
    <Dialog
      open={open}
      onOpenChange={(next) => {
        if (!next) {
          setErrors({});
          setServerError(null);
        }
        onOpenChange(next);
      }}
    >
      <DialogContent className="w-[calc(100vw-2rem)] sm:max-w-md">
        <DialogHeader>
          <DialogTitle>修改名称与席位</DialogTitle>
          <DialogDescription>
            {member
              ? `更新成员账号「${tokenApiSubjectTitle(member)}」的启用名称与最大设备席位；成员登录密码仍由其 FDE2E 账号管理。`
              : "更新成员账号的启用名称与设备席位。"}
          </DialogDescription>
        </DialogHeader>

        {serverError ? (
          <Alert variant="destructive">
            <AlertTitle>保存失败</AlertTitle>
            <AlertDescription>{serverError}</AlertDescription>
          </Alert>
        ) : null}

        <form
          className="flex flex-col gap-3"
          noValidate
          onSubmit={(event) => {
            event.preventDefault();
            submit();
          }}
        >
          <Field data-invalid={errors.name ? true : undefined}>
            <FieldLabel htmlFor={nameId}>名称</FieldLabel>
            <Input
              id={nameId}
              value={name}
              maxLength={64}
              aria-invalid={errors.name ? true : undefined}
              onChange={(event) => setName(event.target.value)}
            />
            {errors.name ? <FieldError>{errors.name}</FieldError> : null}
          </Field>

          <Field data-invalid={errors.maxDevices ? true : undefined}>
            <FieldLabel htmlFor={maxDevicesId}>设备席位上限</FieldLabel>
            <Input
              id={maxDevicesId}
              type="number"
              min={1}
              max={100}
              value={maxDevices}
              aria-invalid={errors.maxDevices ? true : undefined}
              onChange={(event) => setMaxDevices(event.target.value)}
            />
            {errors.maxDevices ? (
              <FieldError>{errors.maxDevices}</FieldError>
            ) : (
              <FieldDescription>
                {member
                  ? `当前已绑定 ${member.deviceCount} 台设备；席位上限不能低于已绑定设备数。`
                  : "范围 1–100。"}
              </FieldDescription>
            )}
          </Field>

          <DialogFooter className="mt-1">
            <Button
              type="button"
              variant="outline"
              onClick={() => onOpenChange(false)}
              disabled={update.isPending}
            >
              取消
            </Button>
            <Button type="submit" disabled={update.isPending}>
              {update.isPending ? <Spinner data-icon="inline-start" /> : null}
              保存席位
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

/** 成员启用成功提示：没有密码、没有授权码明文、没有复制按钮。 */
export function TokenApiMemberCreatedDialog({
  member,
  onClose,
}: {
  member: TokenAPICode | null;
  onClose: () => void;
}) {
  return (
    <Dialog
      open={member !== null}
      onOpenChange={(next) => {
        if (!next) onClose();
      }}
    >
      <DialogContent className="w-[calc(100vw-2rem)] sm:max-w-md">
        <DialogHeader>
          <DialogTitle>成员账号已启用</DialogTitle>
          <DialogDescription>
            {member
              ? `成员「${tokenApiSubjectTitle(member)}」现已可访问 Token API。`
              : "成员现已可访问 Token API。"}
          </DialogDescription>
        </DialogHeader>

        <Alert>
          <UserRoundIcon />
          <AlertTitle>使用 FDE2E 账号密码直接登录</AlertTitle>
          <AlertDescription>
            成员可在 Token API 客户端使用 FDE2E 账号密码直接登录；无需授权码，系统也不会显示或生成任何登录明文。
          </AlertDescription>
        </Alert>

        <DialogFooter className="mt-1">
          <Button type="button" onClick={onClose}>
            完成
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
