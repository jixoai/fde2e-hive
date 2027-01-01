// FDE2E Hive web —— Dialog（shadcn/ui base-nova 官方件收编 + 三段标准布局最小增补）
//
// 官方出处：https://ui.shadcn.com/r/styles/base-nova/dialog.json（registry:ui，style=base-nova）
// 官方结构逐字保留：DialogContent 默认 `grid gap-4 p-4 sm:max-w-sm`、DialogHeader `gap-2`、
// DialogFooter `-mx-4 -mb-4 ... border-t bg-muted/50 p-4 sm:flex-row sm:justify-end`；
// 官方无 DialogBody（内容与 header/footer 同级放在 grid 里，整框随内容长高）。
//
// Hive 增补（change feat-hive-dialog-layout-standard；不改默认路径行为）：
//   1. DialogContent 新增 `layout?: "default" | "split"`：`split` 为三段标准布局
//      （`flex flex-col max-h-[calc(100dvh-2rem)] gap-0 overflow-hidden p-0`），
//      固定 DialogHeader / 可滚动 DialogBody / 固定 DialogFooter；
//      `default`（默认）仍是官方 `grid gap-4 p-4`，既有小确认框不回归。
//   2. 新增 DialogBody（`min-h-0 flex-1 overflow-y-auto` 唯一滚动区；split 下承接
//      `px-4 py-2`；`scrollable={false}` / `padded={false}` 留给 Steps 内嵌向导）。
//   3. DialogHeader / DialogFooter 在 split 下自动切换三段内距（header `px-4 pt-4 pb-2`、
//      footer 抵消官方负 margin 并 `shrink-0`），避免调用方手写 `mx-0 mb-0 p-0` 抵消官方样式。
"use client"

import * as React from "react"
import { Dialog as DialogPrimitive } from "@base-ui/react/dialog"
import { cn } from "@/lib/utils"

import { Button } from "@/components/ui/button"
import { IconPlaceholder } from "@/components/icon-placeholder"

type DialogLayout = "default" | "split"

const DialogLayoutContext = React.createContext<{
  layout: DialogLayout
  showCloseButton: boolean
}>({ layout: "default", showCloseButton: true })

function Dialog({ ...props }: DialogPrimitive.Root.Props) {
  return <DialogPrimitive.Root data-slot="dialog" {...props} />
}

function DialogTrigger({ ...props }: DialogPrimitive.Trigger.Props) {
  return <DialogPrimitive.Trigger data-slot="dialog-trigger" {...props} />
}

function DialogPortal({ ...props }: DialogPrimitive.Portal.Props) {
  return <DialogPrimitive.Portal data-slot="dialog-portal" {...props} />
}

function DialogClose({ ...props }: DialogPrimitive.Close.Props) {
  return <DialogPrimitive.Close data-slot="dialog-close" {...props} />
}

function DialogOverlay({
  className,
  ...props
}: DialogPrimitive.Backdrop.Props) {
  return (
    <DialogPrimitive.Backdrop
      data-slot="dialog-overlay"
      className={cn(
        "fixed inset-0 isolate z-50 bg-black/10 duration-100 supports-backdrop-filter:backdrop-blur-xs data-open:animate-in data-open:fade-in-0 data-closed:animate-out data-closed:fade-out-0",
        className
      )}
      {...props}
    />
  )
}

/**
 * 默认 `layout="default"` 与官方 base-nova `grid gap-4 p-4 sm:max-w-sm` 路径逐字一致。
 * `layout="split"`：三段标准布局（固定 header / 可滚动 body / 固定 footer），
 * `max-h-[calc(100dvh-2rem)]` 为默认高度上限，可由调用方 className 覆盖（如 `max-h-[88vh]`）。
 */
function DialogContent({
  className,
  children,
  showCloseButton = true,
  layout = "default",
  ...props
}: DialogPrimitive.Popup.Props & {
  showCloseButton?: boolean
  layout?: DialogLayout
}) {
  const split = layout === "split"
  return (
    <DialogPortal>
      <DialogOverlay />
      <DialogPrimitive.Popup
        data-slot="dialog-content"
        data-layout={layout}
        className={cn(
          "fixed top-1/2 left-1/2 z-50 grid w-full max-w-[calc(100%-2rem)] -translate-x-1/2 -translate-y-1/2 gap-4 rounded-xl bg-popover p-4 text-sm text-popover-foreground ring-1 ring-foreground/10 duration-100 outline-none sm:max-w-sm data-open:animate-in data-open:fade-in-0 data-open:zoom-in-95 data-closed:animate-out data-closed:fade-out-0 data-closed:zoom-out-95",
          split &&
            "flex max-h-[calc(100dvh-2rem)] flex-col gap-0 overflow-hidden p-0",
          className
        )}
        {...props}
      >
        <DialogLayoutContext.Provider value={{ layout, showCloseButton }}>
          {children}
        </DialogLayoutContext.Provider>
        {showCloseButton && (
          <DialogPrimitive.Close
            data-slot="dialog-close"
            aria-label="关闭"
            render={
              <Button
                variant="ghost"
                className="absolute top-2 right-2 max-md:size-11 pointer-coarse:size-11"
                size="icon-sm"
              />
            }
          >
            <IconPlaceholder
              lucide="XIcon"
              tabler="IconX"
              hugeicons="Cancel01Icon"
              phosphor="XIcon"
              remixicon="RiCloseLine"
            />
            <span className="sr-only">Close</span>
          </DialogPrimitive.Close>
        )}
      </DialogPrimitive.Popup>
    </DialogPortal>
  )
}

function DialogHeader({ className, ...props }: React.ComponentProps<"div">) {
  const { layout, showCloseButton } = React.useContext(DialogLayoutContext)
  return (
    <div
      data-slot="dialog-header"
      className={cn(
        "flex flex-col gap-2",
        layout === "split" &&
          "shrink-0 px-4 pt-4 pb-2",
        layout === "split" && showCloseButton && "pr-12 max-md:pr-16",
        className
      )}
      {...props}
    />
  )
}

function DialogBody({
  className,
  scrollable = true,
  padded = true,
  ...props
}: React.ComponentProps<"div"> & {
  /** `true`（默认）＝唯一可滚动内容区；`false`＝交给内部内容区（如 Steps）自己滚动。 */
  scrollable?: boolean
  /** split 布局下的内距与段落节奏（`px-4 py-2 gap-4`，对齐官方 DialogContent gap-4）；
   *  `false` 留给自带内距的 Steps 内嵌向导。 */
  padded?: boolean
}) {
  const { layout } = React.useContext(DialogLayoutContext)
  const split = layout === "split"
  const paddedSplit = split && padded
  return (
    <div
      data-slot="dialog-body"
      data-scrollable={scrollable ? "true" : "false"}
      className={cn(
        "min-h-0 flex-1",
        scrollable
          ? "overflow-y-auto overscroll-contain"
          : "flex flex-col overflow-hidden",
        paddedSplit && "flex flex-col gap-4 px-4 py-2",
        className
      )}
      {...props}
    />
  )
}

function DialogFooter({
  className,
  showCloseButton = false,
  children,
  ...props
}: React.ComponentProps<"div"> & {
  showCloseButton?: boolean
}) {
  const { layout } = React.useContext(DialogLayoutContext)
  const split = layout === "split"
  return (
    <div
      data-slot="dialog-footer"
      className={cn(
        split
          ? "flex shrink-0 flex-col-reverse gap-2 rounded-b-xl border-t bg-muted/50 p-4 sm:flex-row sm:justify-end"
          : "-mx-4 -mb-4 flex flex-col-reverse gap-2 rounded-b-xl border-t bg-muted/50 p-4 sm:flex-row sm:justify-end",
        className
      )}
      {...props}
    >
      {children}
      {showCloseButton && (
        <DialogPrimitive.Close render={<Button variant="outline" />}>
          Close
        </DialogPrimitive.Close>
      )}
    </div>
  )
}

function DialogTitle({ className, ...props }: DialogPrimitive.Title.Props) {
  return (
    <DialogPrimitive.Title
      data-slot="dialog-title"
      className={cn(
        "cn-font-heading text-base leading-none font-medium",
        className
      )}
      {...props}
    />
  )
}

function DialogDescription({
  className,
  ...props
}: DialogPrimitive.Description.Props) {
  return (
    <DialogPrimitive.Description
      data-slot="dialog-description"
      className={cn(
        "text-sm text-muted-foreground *:[a]:underline *:[a]:underline-offset-3 *:[a]:hover:text-foreground",
        className
      )}
      {...props}
    />
  )
}

export {
  Dialog,
  DialogBody,
  DialogClose,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogOverlay,
  DialogPortal,
  DialogTitle,
  DialogTrigger,
}
