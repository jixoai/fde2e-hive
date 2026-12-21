// FDE2E Hive web —— Token API 配置模板面板（列表/新建/编辑/批量应用/删除）
import { useState, type ReactNode } from "react";
import {
  FileJsonIcon,
  LayersIcon,
  PencilIcon,
  PlusIcon,
  RefreshCcwIcon,
  Trash2Icon,
} from "lucide-react";
import { toast } from "sonner";

import { ConfirmDestructive } from "@/components/blocks/confirm-destructive";
import { EmptyState } from "@/components/blocks/empty-state";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  Card,
  CardContent,
  CardDescription,
  CardFooter,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import { Spinner } from "@/components/ui/spinner";
import type { TokenAPITemplate } from "@/lib/api";
import { errorMessage } from "@/lib/errors";

import { TokenApiApplyDialog } from "./token-api-apply-dialog";
import {
  useDeleteTokenApiTemplate,
  useTokenApiCodes,
  useTokenApiMembers,
  useTokenApiTemplates,
} from "./token-api-hooks";
import { isTokenApiForbidden, TokenApiCardsSkeleton, TokenApiPanelError, TokenApiPermissionDenied } from "./token-api-states";
import { TokenApiTemplateDialog } from "./token-api-template-dialog";

function TemplateCard({
  template,
  onEdit,
  onApply,
  onDelete,
}: {
  template: TokenAPITemplate;
  onEdit: () => void;
  onApply: () => void;
  onDelete: () => void;
}) {
  return (
    <Card className="min-w-0">
      <CardHeader className="gap-2">
        <div className="flex flex-wrap items-start justify-between gap-2">
          <div className="flex min-w-0 flex-1 flex-col gap-1">
            <CardTitle className="break-words">{template.name}</CardTitle>
            <CardDescription className="break-words">
              {template.description || "未填写描述"}
            </CardDescription>
          </div>
          <Badge variant="outline" className="font-mono font-normal tabular-nums">
            {`v${template.version}`}
          </Badge>
        </div>
      </CardHeader>

      <CardContent className="flex flex-col gap-2">
        <div className="flex flex-wrap items-center gap-1.5">
          <span className="text-xs text-muted-foreground">参数</span>
          {template.params.length === 0 ? (
            <span className="text-xs text-muted-foreground">无</span>
          ) : (
            template.params.map((param) => (
              <span key={param.key} className="inline-flex items-center gap-1">
                <Badge
                  variant="outline"
                  className="font-mono font-normal"
                  title={param.label || param.key}
                >
                  {param.key}
                </Badge>
                {param.secret ? (
                  <Badge variant="outline" className="font-normal">
                    敏感
                  </Badge>
                ) : null}
              </span>
            ))
          )}
        </div>
        <p className="text-xs text-muted-foreground">
          {`已被 ${template.usedBy} 个授权码使用`}
        </p>
      </CardContent>

      <CardFooter className="flex flex-wrap items-center gap-2">
        <Button variant="outline" size="sm" onClick={onEdit}>
          <PencilIcon data-icon="inline-start" />
          编辑
        </Button>
        <Button variant="outline" size="sm" onClick={onApply}>
          <LayersIcon data-icon="inline-start" />
          批量应用
        </Button>
        <Button variant="destructive" size="sm" onClick={onDelete}>
          <Trash2Icon data-icon="inline-start" />
          删除
        </Button>
      </CardFooter>
    </Card>
  );
}

export function TokenApiTemplatesPanel({
  createOpen,
  onCreateOpenChange,
}: {
  createOpen: boolean;
  onCreateOpenChange: (open: boolean) => void;
}) {
  const templatesQuery = useTokenApiTemplates();
  const codesQuery = useTokenApiCodes();
  const membersQuery = useTokenApiMembers();
  const remove = useDeleteTokenApiTemplate();

  const [editing, setEditing] = useState<TokenAPITemplate | null>(null);
  const [deleteTarget, setDeleteTarget] = useState<TokenAPITemplate | null>(null);
  const [applyTarget, setApplyTarget] = useState<TokenAPITemplate | null>(null);

  const items = templatesQuery.data?.items ?? [];
  const codes = codesQuery.data?.items ?? [];
  const members = membersQuery.data?.items ?? [];

  let content: ReactNode;
  if (templatesQuery.isPending && items.length === 0) {
    content = <TokenApiCardsSkeleton label="Token API 模板加载中" />;
  } else if (isTokenApiForbidden(templatesQuery.error)) {
    content = <TokenApiPermissionDenied onRetry={() => void templatesQuery.refetch()} />;
  } else if (templatesQuery.isError) {
    content = (
      <TokenApiPanelError
        title="Token API 模板暂时无法加载"
        error={templatesQuery.error}
        onRetry={() => void templatesQuery.refetch()}
      />
    );
  } else if (items.length === 0) {
    content = (
      <EmptyState
        icon={<FileJsonIcon />}
        title="还没有配置模板"
        description="新建包含 {{参数}} 占位符的 JSON 模板，再批量应用到授权码。"
        action={
          <Button variant="outline" onClick={() => onCreateOpenChange(true)}>
            <PlusIcon data-icon="inline-start" />
            新建模板
          </Button>
        }
      />
    );
  } else {
    content = (
      <>
        <div className="flex flex-wrap items-center justify-between gap-2">
          <p className="text-sm text-muted-foreground" aria-live="polite">
            {`共 ${items.length} 个模板`}
          </p>
          <Button
            variant="outline"
            size="sm"
            onClick={() => {
              void templatesQuery.refetch();
              void codesQuery.refetch();
              void membersQuery.refetch();
            }}
            disabled={templatesQuery.isFetching}
          >
            {templatesQuery.isFetching ? (
              <Spinner data-icon="inline-start" />
            ) : (
              <RefreshCcwIcon data-icon="inline-start" />
            )}
            刷新
          </Button>
        </div>
        <div className="grid gap-3 lg:grid-cols-2">
          {items.map((template) => (
            <TemplateCard
              key={template.id}
              template={template}
              onEdit={() => setEditing(template)}
              onApply={() => setApplyTarget(template)}
              onDelete={() => setDeleteTarget(template)}
            />
          ))}
        </div>
      </>
    );
  }

  return (
    <>
      {content}

      <TokenApiTemplateDialog
        open={createOpen || editing !== null}
        template={editing}
        onOpenChange={(next) => {
          if (!next) {
            onCreateOpenChange(false);
            setEditing(null);
          }
        }}
      />

      {applyTarget ? (
        <TokenApiApplyDialog
          open
          onOpenChange={(next) => {
            if (!next) setApplyTarget(null);
          }}
          templates={items}
          codes={[...members, ...codes]}
          initialTemplateId={applyTarget.id}
          initialCodeIds={[]}
        />
      ) : null}

      <ConfirmDestructive
        open={deleteTarget !== null}
        onOpenChange={(next) => {
          if (!next) setDeleteTarget(null);
        }}
        title="删除模板？"
        description={
          <>
            模板「{deleteTarget?.name ?? ""}」将被永久删除。仍有授权码使用该模板时无法删除。
          </>
        }
        confirmLabel="删除模板"
        pending={remove.isPending}
        onConfirm={() => {
          const target = deleteTarget;
          if (!target) return;
          remove.mutate(target.id, {
            onSuccess: () => {
              toast.success(`已删除模板「${target.name}」`);
              setDeleteTarget(null);
            },
            onError: (error) => toast.error(errorMessage(error)),
          });
        }}
      />
    </>
  );
}
