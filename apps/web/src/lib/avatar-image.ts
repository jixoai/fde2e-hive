// FDE2E Hive web —— 头像裁剪几何与 WebP 编码管线
//
// 客户端在保存头像前完成：圆形遮罩裁剪（cover + zoom 1–3× + 拖拽平移、偏移钳制不出画面）
// → 绘制 256×256 canvas → `toBlob("image/webp")` 质量阶梯（从高到低）保证 ≤ 50 KiB。
// 纯几何与质量阶梯逻辑不依赖 canvas，可在 jsdom 单测；浏览器能力（canvas/Image/objectURL）
// 只在真正调用编码与解码时使用。

export const AVATAR_MAX_BYTES = 51200;
export const AVATAR_SIZE = 256;
export const AVATAR_MIN_ZOOM = 1;
export const AVATAR_MAX_ZOOM = 3;

/** 质量阶梯（高 → 低）；取第一个体积 ≤ 50 KiB 的输出。 */
export const AVATAR_QUALITY_LADDER = [0.85, 0.75, 0.65, 0.55, 0.45, 0.35] as const;

export const AVATAR_IMAGE_TYPE = "image/webp";

export const AVATAR_ERRORS = {
  notImage: "请选择图片文件",
  decodeFailed: "图片无法读取",
  tooComplex: "图片太复杂，无法压缩到 50KB 以内，请换一张",
  webpUnsupported: "当前浏览器不支持 WebP 压缩",
  canvasUnsupported: "当前浏览器不支持图片裁剪",
} as const;

/** 头像图片处理的本地可读错误（区别于服务端 ApiError）。 */
export class AvatarImageError extends Error {
  constructor(message: string) {
    super(message);
    this.name = "AvatarImageError";
  }
}

export type CropOffset = { x: number; y: number };

export type CropGeometryInput = {
  imageWidth: number;
  imageHeight: number;
  /** 1–3（超出范围会被钳制） */
  zoom: number;
  /**
   * 平移偏移，单位为**输出像素**（256×256 画布坐标系）：
   * 正 x 表示画面内容向右平移（裁剪窗口向左移动），正 y 表示内容向下平移。
   * 会被钳制到「裁剪框不超出原图边界」的范围内。
   */
  offset: CropOffset;
};

/** 源图上被裁出的正方形区域（源像素坐标）。 */
export type CropRect = { sx: number; sy: number; size: number };

export const ZERO_CROP_OFFSET: CropOffset = { x: 0, y: 0 };

function clamp(value: number, min: number, max: number): number {
  return Math.min(max, Math.max(min, value));
}

/** zoom 钳制到 1–3（非有限值回退 1）。 */
export function clampZoom(zoom: number): number {
  if (!Number.isFinite(zoom)) return AVATAR_MIN_ZOOM;
  return clamp(zoom, AVATAR_MIN_ZOOM, AVATAR_MAX_ZOOM);
}

function cropSourceSize(imageWidth: number, imageHeight: number, zoom: number): number {
  const minSide = Math.min(Math.max(1, imageWidth), Math.max(1, imageHeight));
  return minSide / clampZoom(zoom);
}

/** 以输出像素为单位的最大平移量（裁剪框中心相对画面中心的偏移）。 */
function maxOutputPan(imageWidth: number, imageHeight: number, zoom: number): CropOffset {
  const w = Math.max(1, imageWidth);
  const h = Math.max(1, imageHeight);
  const size = cropSourceSize(w, h, zoom);
  const maxSourceX = Math.max(0, (w - size) / 2);
  const maxSourceY = Math.max(0, (h - size) / 2);
  const sourceToOutput = AVATAR_SIZE / size;
  return { x: maxSourceX * sourceToOutput, y: maxSourceY * sourceToOutput };
}

/** 将平移偏移钳制到裁剪框不超出原图边界的范围（输出像素单位）。 */
export function clampCropOffset(input: CropGeometryInput): CropOffset {
  const max = maxOutputPan(input.imageWidth, input.imageHeight, input.zoom);
  const x = clamp(Number.isFinite(input.offset.x) ? input.offset.x : 0, -max.x, max.x);
  const y = clamp(Number.isFinite(input.offset.y) ? input.offset.y : 0, -max.y, max.y);
  /* 归一化 -0 → 0（避免比较/序列化歧义）。 */
  return { x: x === 0 ? 0 : x, y: y === 0 ? 0 : y };
}

/**
 * 计算源图裁剪矩形：cover 正方形（`size = min(w,h)/zoom`），中心随偏移移动并钳制在
 * `[0, w-size] × [0, h-size]` 内，保证裁剪框始终完全落在原图内（不露空白）。
 * 偏移为正表示画面内容向正方向平移，因此裁剪窗口中心反向移动。
 */
export function cropSourceRect(input: CropGeometryInput): CropRect {
  const w = Math.max(1, input.imageWidth);
  const h = Math.max(1, input.imageHeight);
  const size = cropSourceSize(w, h, input.zoom);
  const maxSx = Math.max(0, w - size);
  const maxSy = Math.max(0, h - size);
  const offset = clampCropOffset(input);
  const sourcePerOutput = size / AVATAR_SIZE;
  const sx = clamp((w - size) / 2 - offset.x * sourcePerOutput, 0, maxSx);
  const sy = clamp((h - size) / 2 - offset.y * sourcePerOutput, 0, maxSy);
  return { sx, sy, size };
}

/** 单次质量档的编码尝试；返回 null 表示浏览器不支持 WebP 输出。 */
export type EncodeAttempt = (quality: number) => Promise<Blob | null> | Blob | null;

/**
 * 质量阶梯编码：从高到低尝试，返回第一个 `image/webp` 且 ≤ 51200 字节的 Blob。
 * - 任一次返回 null 或非 `image/webp`：浏览器不支持 WebP 压缩（立即抛可读错误）。
 * - 全部档位仍超限：抛「图片太复杂，无法压缩到 50KB 以内，请换一张」。
 */
export async function encodeWithLadder(tryEncode: EncodeAttempt): Promise<Blob> {
  for (const quality of AVATAR_QUALITY_LADDER) {
    const blob = await tryEncode(quality);
    if (blob === null || blob.type !== AVATAR_IMAGE_TYPE) {
      throw new AvatarImageError(AVATAR_ERRORS.webpUnsupported);
    }
    if (blob.size <= AVATAR_MAX_BYTES) return blob;
  }
  throw new AvatarImageError(AVATAR_ERRORS.tooComplex);
}

/** 可注入的 canvas 最小接口（单测用假 canvas；浏览器用真实 HTMLCanvasElement）。 */
export type AvatarCanvas = {
  width: number;
  height: number;
  getContext(contextId: "2d"): Pick<CanvasRenderingContext2D, "drawImage"> | null;
  toBlob(callback: (blob: Blob | null) => void, type?: string, quality?: number): void;
};

export type AvatarCanvasFactory = (width: number, height: number) => AvatarCanvas;

function createDefaultCanvas(width: number, height: number): AvatarCanvas {
  if (typeof document === "undefined") {
    throw new AvatarImageError(AVATAR_ERRORS.canvasUnsupported);
  }
  const canvas = document.createElement("canvas");
  canvas.width = width;
  canvas.height = height;
  return canvas as unknown as AvatarCanvas;
}

function canvasToBlob(
  canvas: AvatarCanvas,
  type: string,
  quality: number,
): Promise<Blob | null> {
  return new Promise((resolve) => {
    try {
      canvas.toBlob((blob) => resolve(blob), type, quality);
    } catch {
      resolve(null);
    }
  });
}

/**
 * 裁剪并编码头像：256×256 canvas → WebP 质量阶梯（≤ 51200 字节）。
 * 图片解码失败/浏览器不支持 canvas 或 WebP 均抛可读错误（AvatarImageError）。
 */
export async function renderAvatarBlob(
  image: CanvasImageSource,
  geom: CropGeometryInput,
  canvasFactory: AvatarCanvasFactory = createDefaultCanvas,
): Promise<Blob> {
  const rect = cropSourceRect(geom);
  if (!Number.isFinite(rect.size) || rect.size <= 0) {
    throw new AvatarImageError(AVATAR_ERRORS.decodeFailed);
  }
  const canvas = canvasFactory(AVATAR_SIZE, AVATAR_SIZE);
  const context = canvas.getContext("2d");
  if (!context) {
    throw new AvatarImageError(AVATAR_ERRORS.canvasUnsupported);
  }
  context.drawImage(
    image,
    rect.sx,
    rect.sy,
    rect.size,
    rect.size,
    0,
    0,
    AVATAR_SIZE,
    AVATAR_SIZE,
  );
  return encodeWithLadder((quality) =>
    canvasToBlob(canvas, AVATAR_IMAGE_TYPE, quality),
  );
}

export type LoadedImage = {
  image: HTMLImageElement;
  width: number;
  height: number;
  /** 预览用 objectURL；调用方在用完（关闭/重置/卸载）时负责 `URL.revokeObjectURL`。 */
  objectUrl: string;
};

const ALLOWED_IMAGE_TYPES = new Set([
  "image/png",
  "image/jpeg",
  "image/jpg",
  "image/webp",
  "image/gif",
]);

const IMAGE_EXTENSION_RE = /\.(?:png|jpe?g|webp|gif)$/i;

/**
 * 文件类型白名单：MIME 存在时只接受 png/jpeg/webp/gif（svg/heic/avif 等放行会导致
 * `<img>` 解码分歧或服务端嗅探拒绝）；MIME 缺失时回退扩展名判断。
 */
export function isImageFile(file: File): boolean {
  const rawType = (file.type ?? "").trim().toLowerCase();
  if (rawType) {
    const mime = rawType.split(";")[0]?.trim() ?? "";
    return ALLOWED_IMAGE_TYPES.has(mime);
  }
  return IMAGE_EXTENSION_RE.test(file.name ?? "");
}

/**
 * 读取本地图片文件：类型白名单（png/jpg/jpeg/webp/gif；MIME 缺失走扩展名）→ objectURL 解码。
 * 非图片抛「请选择图片文件」；解码失败抛「图片无法读取」。成功时返回 objectURL，由调用方
 * 在预览生命周期结束后 revoke（失败路径内部立即 revoke）。
 */
export async function readImageFile(file: File): Promise<LoadedImage> {
  if (!isImageFile(file)) {
    throw new AvatarImageError(AVATAR_ERRORS.notImage);
  }
  if (typeof URL === "undefined" || typeof URL.createObjectURL !== "function") {
    throw new AvatarImageError(AVATAR_ERRORS.decodeFailed);
  }
  const url = URL.createObjectURL(file);
  try {
    const image = await new Promise<HTMLImageElement>((resolve, reject) => {
      const img = new Image();
      img.onload = () => resolve(img);
      img.onerror = () => reject(new AvatarImageError(AVATAR_ERRORS.decodeFailed));
      img.src = url;
    });
    const width = image.naturalWidth || image.width;
    const height = image.naturalHeight || image.height;
    if (!width || !height) {
      throw new AvatarImageError(AVATAR_ERRORS.decodeFailed);
    }
    return { image, width, height, objectUrl: url };
  } catch (error) {
    URL.revokeObjectURL(url);
    if (error instanceof AvatarImageError) throw error;
    throw new AvatarImageError(AVATAR_ERRORS.decodeFailed);
  }
}
