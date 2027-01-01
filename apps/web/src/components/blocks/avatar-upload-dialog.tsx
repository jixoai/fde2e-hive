// FDE2E Hive web —— 账号头像上传弹窗（选图 → 圆形遮罩裁剪 → WebP 256×256 ≤ 50 KiB → PUT）
//
// 纪律：官方 Dialog / Slider / Button / Alert / Spinner 组合，不覆盖官方几何、不硬编码颜色。
// 交互：选图（png/jpeg/webp/gif）→ 圆形遮罩预览（拖拽平移 + 滑杆 1–3× 缩放 + 重置）
// →「保存头像」经质量阶梯编码为 WebP（≤ 51200 字节）后 PUT /api/me/avatar。
// 非图片/解码失败/体积超限/服务端错误均在弹窗内以 Alert 可读展示，不发请求或保留弹窗。
import { useEffect, useId, useRef, useState } from "react";
import { ImageUpIcon, RotateCcwIcon, UploadIcon, ZoomInIcon } from "lucide-react";
import { toast } from "sonner";

import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogBody,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Slider } from "@/components/ui/slider";
import { Spinner } from "@/components/ui/spinner";
import {
  AVATAR_SIZE,
  AvatarImageError,
  ZERO_CROP_OFFSET,
  clampCropOffset,
  clampZoom,
  cropSourceRect,
  readImageFile,
  renderAvatarBlob,
  type CropOffset,
  type LoadedImage,
} from "@/lib/avatar-image";
import { errorMessage } from "@/lib/errors";
import { useUploadAvatar } from "@/lib/hooks";

const TOUCH_BUTTON = "max-md:h-11 pointer-coarse:h-11";
/*
 * 官方 Slider thumb 12px（含 1px 边框，padding box 10px）+ after:-inset-2 命中区仅 26px；
 * 窄屏/粗指针下扩到 after:-inset-[17px]（10 + 2×17 = 44×44）并把 Control 行高抬到 44px，
 * 不改官方视觉几何。
 */
const SLIDER_TOUCH =
  "max-md:[&>div]:min-h-11 pointer-coarse:[&>div]:min-h-11 max-md:[&_[data-slot=slider-thumb]]:after:-inset-[17px] pointer-coarse:[&_[data-slot=slider-thumb]]:after:-inset-[17px]";

export type AvatarUploadDialogProps = {
  open: boolean;
  onOpenChange: (open: boolean) => void;
};

function readableError(error: unknown): string {
  if (error instanceof AvatarImageError) return error.message;
  return errorMessage(error);
}

function revokeObjectUrl(url: string | null): void {
  if (!url) return;
  if (typeof URL !== "undefined" && typeof URL.revokeObjectURL === "function") {
    URL.revokeObjectURL(url);
  }
}

export function AvatarUploadDialog({ open, onOpenChange }: AvatarUploadDialogProps) {
  const inputId = useId();
  const zoomLabelId = useId();
  const inputRef = useRef<HTMLInputElement>(null);
  const objectUrlRef = useRef<string | null>(null);
  const readSeqRef = useRef(0);
  const dragRef = useRef<{
    pointerId: number;
    startX: number;
    startY: number;
    startOffset: CropOffset;
  } | null>(null);

  const upload = useUploadAvatar();
  const [loaded, setLoaded] = useState<LoadedImage | null>(null);
  const [zoom, setZoom] = useState(1);
  const [offset, setOffset] = useState<CropOffset>(ZERO_CROP_OFFSET);
  const [reading, setReading] = useState(false);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const clearLoaded = () => {
    readSeqRef.current += 1;
    revokeObjectUrl(objectUrlRef.current);
    objectUrlRef.current = null;
    setLoaded(null);
    setZoom(1);
    setOffset(ZERO_CROP_OFFSET);
    setReading(false);
    setError(null);
  };

  /* 弹窗关闭或卸载时回收 objectURL，避免内存泄漏。 */
  useEffect(() => {
    if (open) return;
    readSeqRef.current += 1;
    revokeObjectUrl(objectUrlRef.current);
    objectUrlRef.current = null;
    setLoaded(null);
    setZoom(1);
    setOffset(ZERO_CROP_OFFSET);
    setReading(false);
    setError(null);
    setSaving(false);
  }, [open]);

  useEffect(() => {
    return () => {
      readSeqRef.current += 1;
      revokeObjectUrl(objectUrlRef.current);
      objectUrlRef.current = null;
    };
  }, []);

  const handleFile = async (file: File | undefined) => {
    if (!file) return;
    const seq = ++readSeqRef.current;
    setError(null);
    setReading(true);
    try {
      const next = await readImageFile(file);
      if (seq !== readSeqRef.current) {
        revokeObjectUrl(next.objectUrl);
        return;
      }
      revokeObjectUrl(objectUrlRef.current);
      objectUrlRef.current = next.objectUrl;
      setLoaded(next);
      setZoom(1);
      setOffset(ZERO_CROP_OFFSET);
    } catch (cause) {
      if (seq === readSeqRef.current) setError(readableError(cause));
    } finally {
      if (seq === readSeqRef.current) setReading(false);
    }
  };

  const geometry = {
    imageWidth: loaded?.width ?? 1,
    imageHeight: loaded?.height ?? 1,
    zoom,
    offset,
  };
  const effectiveOffset = clampCropOffset(geometry);
  const rect = loaded ? cropSourceRect({ ...geometry, offset: effectiveOffset }) : null;
  const scale = rect ? AVATAR_SIZE / rect.size : 1;
  const previewStyle: React.CSSProperties =
    loaded && rect
      ? {
          width: loaded.width * scale,
          height: loaded.height * scale,
          left: -rect.sx * scale,
          top: -rect.sy * scale,
        }
      : {};

  const updateZoom = (nextZoom: number) => {
    const next = clampZoom(nextZoom);
    setZoom(next);
    if (loaded) {
      setOffset((previous) =>
        clampCropOffset({
          imageWidth: loaded.width,
          imageHeight: loaded.height,
          zoom: next,
          offset: previous,
        }),
      );
    }
  };

  const resetCrop = () => {
    setZoom(1);
    setOffset(ZERO_CROP_OFFSET);
    setError(null);
  };

  const handlePointerDown = (event: React.PointerEvent<HTMLDivElement>) => {
    if (!loaded || saving) return;
    dragRef.current = {
      pointerId: event.pointerId,
      startX: event.clientX,
      startY: event.clientY,
      startOffset: effectiveOffset,
    };
    event.currentTarget.setPointerCapture?.(event.pointerId);
  };

  const handlePointerMove = (event: React.PointerEvent<HTMLDivElement>) => {
    const drag = dragRef.current;
    if (!drag || drag.pointerId !== event.pointerId || !loaded || saving) return;
    setOffset(
      clampCropOffset({
        imageWidth: loaded.width,
        imageHeight: loaded.height,
        zoom,
        offset: {
          x: drag.startOffset.x + (event.clientX - drag.startX),
          y: drag.startOffset.y + (event.clientY - drag.startY),
        },
      }),
    );
  };

  const handlePointerEnd = (event: React.PointerEvent<HTMLDivElement>) => {
    if (dragRef.current?.pointerId !== event.pointerId) return;
    dragRef.current = null;
    event.currentTarget.releasePointerCapture?.(event.pointerId);
  };

  const closeAndReset = () => {
    clearLoaded();
    onOpenChange(false);
  };

  const handleOpenChange = (next: boolean) => {
    if (!next && saving) return;
    if (!next) clearLoaded();
    onOpenChange(next);
  };

  const save = async () => {
    if (!loaded || saving) return;
    setError(null);
    setSaving(true);
    try {
      const blob = await renderAvatarBlob(loaded.image, {
        imageWidth: loaded.width,
        imageHeight: loaded.height,
        zoom,
        offset: effectiveOffset,
      });
      await upload.mutateAsync(blob);
      toast.success("头像已更新");
      clearLoaded();
      onOpenChange(false);
    } catch (cause) {
      setError(readableError(cause));
    } finally {
      setSaving(false);
    }
  };

  return (
    <Dialog open={open} onOpenChange={handleOpenChange}>
      <DialogContent layout="split" className="sm:max-w-md">
        <DialogHeader>
          <DialogTitle>更换头像</DialogTitle>
        </DialogHeader>

        <DialogBody>
        {error ? (
          <Alert variant="destructive">
            <AlertTitle>无法更新头像</AlertTitle>
            <AlertDescription>{error}</AlertDescription>
          </Alert>
        ) : null}

        {loaded ? (
          <div className="flex flex-col items-center gap-4">
            <div
              role="img"
              aria-label="头像裁剪预览"
              className="relative size-64 cursor-grab touch-none overflow-hidden rounded-full bg-muted ring-1 ring-foreground/10 select-none active:cursor-grabbing"
              onPointerDown={handlePointerDown}
              onPointerMove={handlePointerMove}
              onPointerUp={handlePointerEnd}
              onPointerCancel={handlePointerEnd}
            >
              <img
                src={loaded.objectUrl}
                alt=""
                aria-hidden="true"
                draggable={false}
                className="pointer-events-none absolute max-w-none select-none"
                style={previewStyle}
              />
            </div>

            <div className="flex w-full flex-col gap-2">
              <div className="flex items-center justify-between text-sm">
                <span id={zoomLabelId} className="flex items-center gap-1.5">
                  <ZoomInIcon className="size-4 text-muted-foreground" aria-hidden="true" />
                  缩放
                </span>
                <span className="tabular-nums text-muted-foreground">{zoom.toFixed(1)}×</span>
              </div>
              <Slider
                className={SLIDER_TOUCH}
                value={[zoom]}
                min={1}
                max={3}
                step={0.01}
                aria-labelledby={zoomLabelId}
                onValueChange={(next) => {
                  const value = Array.isArray(next) ? Number(next[0]) : Number(next);
                  if (Number.isFinite(value)) updateZoom(value);
                }}
              />
            </div>

            <div className="flex w-full justify-center">
              <Button
                type="button"
                variant="outline"
                className={TOUCH_BUTTON}
                onClick={resetCrop}
                disabled={saving}
              >
                <RotateCcwIcon data-icon="inline-start" />
                重置
              </Button>
            </div>
          </div>
        ) : (
          <div className="flex flex-col items-center gap-3 rounded-lg border border-dashed border-border p-6 text-center">
            <ImageUpIcon className="size-8 text-muted-foreground" aria-hidden="true" />
            <input
              ref={inputRef}
              id={inputId}
              type="file"
              accept="image/png,image/jpeg,image/webp,image/gif"
              className="sr-only"
              aria-label="选择图片文件"
              onChange={(event) => {
                const file = event.target.files?.[0];
                /* 允许再次选择同一文件（失败后重试）也能触发 change。 */
                event.target.value = "";
                void handleFile(file);
              }}
            />
            <Button
              type="button"
              variant="outline"
              className={TOUCH_BUTTON}
              disabled={reading}
              onClick={() => inputRef.current?.click()}
            >
              {reading ? (
                <Spinner data-icon="inline-start" />
              ) : (
                <UploadIcon data-icon="inline-start" />
              )}
              选择图片
            </Button>
          </div>
        )}
        </DialogBody>

        <DialogFooter>
          <Button
            type="button"
            variant="outline"
            className={TOUCH_BUTTON}
            disabled={saving}
            onClick={closeAndReset}
          >
            取消
          </Button>
          <Button
            type="button"
            className={TOUCH_BUTTON}
            disabled={!loaded || reading || saving}
            onClick={() => void save()}
          >
            {saving ? <Spinner data-icon="inline-start" /> : null}
            保存头像
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
