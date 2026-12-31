// FDE2E Hive web —— accounts 用户端「账号信息」/account（消费级扁平导航）
//
// 名字 / 用户名 / 可选联系方式；不展示 realm/actor_kind/role 等内部枚举。
// 基本信息卡顶部：72px 头像 +「更换头像」/「移除头像」（有头像才显示，确认后移除）。
// 退出登录在顶栏账户菜单（与登录与安全页）。数据源 GET /api/auth/me。
import { useState } from "react";
import { Link } from "react-router";
import { ImageUpIcon, KeyRoundIcon, ShieldCheckIcon, Trash2Icon } from "lucide-react";
import { toast } from "sonner";

import { AvatarUploadDialog } from "@/components/blocks/avatar-upload-dialog";
import { PageHeader } from "@/components/blocks/page-header";
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog";
import { Avatar, AvatarFallback, AvatarImage } from "@/components/ui/avatar";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Skeleton } from "@/components/ui/skeleton";
import { Spinner } from "@/components/ui/spinner";
import { avatarImageUrl, initialsOf } from "@/lib/avatar";
import { errorMessage } from "@/lib/errors";
import { formatDateTime } from "@/lib/format";
import { useMe, useRemoveAvatar } from "@/lib/hooks";

const TOUCH_BUTTON = "max-md:h-11 pointer-coarse:h-11";

function InfoRow({ label, value }: { label: string; value: React.ReactNode }) {
  return (
    <div className="flex items-center justify-between gap-4 py-1 text-sm">
      <span className="shrink-0 text-muted-foreground">{label}</span>
      <span className="min-w-0 text-right font-medium break-words">{value}</span>
    </div>
  );
}

export function AccountPage() {
  const me = useMe();
  const removeAvatar = useRemoveAvatar();
  const [uploadOpen, setUploadOpen] = useState(false);
  const [removeOpen, setRemoveOpen] = useState(false);

  if (me.isPending) {
    return (
      <div className="flex flex-col gap-4">
        <Skeleton className="h-7 w-32" />
        <Skeleton className="h-48 w-full" />
      </div>
    );
  }
  if (me.isError || !me.data) {
    return (
      <Card>
        <CardHeader>
          <CardTitle>加载失败</CardTitle>
        </CardHeader>
        <CardContent>
          <Button variant="outline" onClick={() => void me.refetch()}>
            重试
          </Button>
        </CardContent>
      </Card>
    );
  }

  const { account, primaryEmail } = me.data;
  const avatarSrc = avatarImageUrl(account.avatarUrl, 256, account.avatarUpdatedAt);
  const hasAvatar = Boolean(account.avatarUrl);
  const displayName = account.displayName || account.username || "";

  const confirmRemove = async () => {
    try {
      await removeAvatar.mutateAsync();
      setRemoveOpen(false);
      toast.success("已移除头像");
    } catch (error) {
      setRemoveOpen(false);
      toast.error(errorMessage(error));
    }
  };

  return (
    <div className="flex flex-col gap-4">
      <PageHeader title="账号信息" />
      <Card>
        <CardHeader>
          <CardTitle className="text-base">基本信息</CardTitle>
        </CardHeader>
        <CardContent className="flex flex-col gap-2">
          <div className="flex flex-wrap items-center gap-4">
            <Avatar size="xl">
              {avatarSrc ? (
                <AvatarImage
                  src={avatarSrc}
                  alt="头像"
                  keepMounted
                  className="absolute inset-0 data-error:hidden"
                />
              ) : null}
              <AvatarFallback className="font-medium">{initialsOf(displayName)}</AvatarFallback>
            </Avatar>
            <div className="flex min-w-0 flex-col gap-2">
              <div className="flex flex-wrap items-center gap-2">
                <Button
                  type="button"
                  variant="outline"
                  className={TOUCH_BUTTON}
                  onClick={() => setUploadOpen(true)}
                >
                  <ImageUpIcon data-icon="inline-start" />
                  更换头像
                </Button>
                {hasAvatar ? (
                  <Button
                    type="button"
                    variant="destructive"
                    className={TOUCH_BUTTON}
                    disabled={removeAvatar.isPending}
                    onClick={() => setRemoveOpen(true)}
                  >
                    <Trash2Icon data-icon="inline-start" />
                    移除头像
                  </Button>
                ) : null}
              </div>
              {hasAvatar && account.avatarUpdatedAt ? (
                <p className="text-xs text-muted-foreground">
                  上次更新于 {formatDateTime(account.avatarUpdatedAt)}
                </p>
              ) : null}
            </div>
          </div>
          <InfoRow label="名字" value={account.displayName || "—"} />
          <InfoRow
            label="用户名"
            value={<span className="font-mono">{account.username ?? "—"}</span>}
          />
          {primaryEmail ? (
            <InfoRow
              label="邮箱"
              value={<span className="font-mono">{primaryEmail}</span>}
            />
          ) : null}
          <InfoRow label="加入时间" value={formatDateTime(account.createdAt)} />
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <CardTitle className="text-base">登录与安全</CardTitle>
        </CardHeader>
        <CardContent className="flex flex-wrap gap-2">
          <Button variant="outline" render={<Link to="/account/security" />} nativeButton={false}>
            <ShieldCheckIcon data-icon="inline-start" />
            登录与安全
          </Button>
          <Button variant="outline" render={<Link to="/change-password" />} nativeButton={false}>
            <KeyRoundIcon data-icon="inline-start" />
            修改密码
          </Button>
        </CardContent>
      </Card>

      <AvatarUploadDialog open={uploadOpen} onOpenChange={setUploadOpen} />

      <AlertDialog
        open={removeOpen}
        onOpenChange={(open) => {
          if (!open && removeAvatar.isPending) return;
          setRemoveOpen(open);
        }}
      >
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>移除头像？</AlertDialogTitle>
            <AlertDialogDescription>
              移除后账号菜单、首页与账号信息页将回退为名字首字母占位。
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel className={TOUCH_BUTTON} disabled={removeAvatar.isPending}>
              取消
            </AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              className={TOUCH_BUTTON}
              disabled={removeAvatar.isPending}
              onClick={() => void confirmRemove()}
            >
              {removeAvatar.isPending && <Spinner data-icon="inline-start" />}
              移除头像
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  );
}
