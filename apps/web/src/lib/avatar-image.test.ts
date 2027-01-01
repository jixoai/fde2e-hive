// FDE2E Hive web —— 头像裁剪几何 / 质量阶梯 / 图片读取单测（纯函数，不依赖真实 canvas）
import { afterEach, describe, expect, it, vi } from "vitest";

import {
  AVATAR_ERRORS,
  AVATAR_MAX_BYTES,
  AVATAR_SIZE,
  AvatarImageError,
  ZERO_CROP_OFFSET,
  clampCropOffset,
  clampZoom,
  cropSourceRect,
  encodeWithLadder,
  isImageFile,
  readImageFile,
  renderAvatarBlob,
  type AvatarCanvas,
  type AvatarCanvasFactory,
} from "@/lib/avatar-image";
import { avatarImageUrl, initialsOf } from "@/lib/avatar";
import { resetUrlTokenForTests, setActiveUrlToken } from "@/lib/url-token";

function makeBlob(size: number, type = "image/webp"): Blob {
  return new Blob([new Uint8Array(size)], { type });
}

describe("avatarImageUrl / initialsOf", () => {
  it("无头像 base（null/undefined/空串/纯斜杠）返回 null", () => {
    expect(avatarImageUrl(null, 64)).toBeNull();
    expect(avatarImageUrl(undefined, 128)).toBeNull();
    expect(avatarImageUrl("", 256)).toBeNull();
    expect(avatarImageUrl("   ", 64)).toBeNull();
    expect(avatarImageUrl("/", 64)).toBeNull();
  });

  it("拼接档位并去掉尾斜杠", () => {
    expect(avatarImageUrl("/api/avatars/u-self", 64)).toBe("/api/avatars/u-self/64");
    expect(avatarImageUrl("/api/avatars/u-self/", 128)).toBe("/api/avatars/u-self/128");
    expect(avatarImageUrl("/api/avatars/u-self///", 256)).toBe("/api/avatars/u-self/256");
  });

  it("提供 version（avatarUpdatedAt）时追加 ?v= 并编码；缺失/null/空串退回无 query", () => {
    expect(avatarImageUrl("/api/avatars/u-self", 64, "2026-12-31T10:00:00.000Z")).toBe(
      "/api/avatars/u-self/64?v=2026-12-31T10%3A00%3A00.000Z",
    );
    expect(avatarImageUrl("/api/avatars/u-self", 256, "v 1/2")).toBe(
      "/api/avatars/u-self/256?v=v%201%2F2",
    );
    expect(avatarImageUrl("/api/avatars/u-self", 64, undefined)).toBe("/api/avatars/u-self/64");
    expect(avatarImageUrl("/api/avatars/u-self", 64, null)).toBe("/api/avatars/u-self/64");
    expect(avatarImageUrl("/api/avatars/u-self", 64, "")).toBe("/api/avatars/u-self/64");
    expect(avatarImageUrl(null, 64, "2026-12-31T10:00:00.000Z")).toBeNull();
  });

  it("URL 令牌模式：头像 URL 追加 token 查询，保留 ?v= 版本参数", () => {
    setActiveUrlToken("tok-tab");
    expect(avatarImageUrl("/api/avatars/u-self", 64)).toBe("/api/avatars/u-self/64?token=tok-tab");
    expect(avatarImageUrl("/api/avatars/u-self", 128, "2026-12-31T10:00:00.000Z")).toBe(
      "/api/avatars/u-self/128?v=2026-12-31T10%3A00%3A00.000Z&token=tok-tab",
    );
    resetUrlTokenForTests();
    expect(avatarImageUrl("/api/avatars/u-self", 64)).toBe("/api/avatars/u-self/64");
  });

  it("initialsOf 取首字符并大写，空串回退 ?", () => {
    expect(initialsOf("alice")).toBe("A");
    expect(initialsOf("  Bob")).toBe("B");
    expect(initialsOf("张三")).toBe("张");
    expect(initialsOf("")).toBe("?");
    expect(initialsOf("   ")).toBe("?");
  });
});

describe("裁剪几何（输出 256×256，源图 cover 正方形，偏移钳制不出边界）", () => {
  it("zoom=1 中心裁剪：800×600 → size=600，居中 sx=100、sy=0", () => {
    const rect = cropSourceRect({
      imageWidth: 800,
      imageHeight: 600,
      zoom: 1,
      offset: ZERO_CROP_OFFSET,
    });
    expect(rect).toEqual({ sx: 100, sy: 0, size: 600 });
    expect(rect.sx + rect.size).toBeLessThanOrEqual(800);
    expect(rect.sy + rect.size).toBeLessThanOrEqual(600);
  });

  it("竖幅 600×800 zoom=1：size=600，居中 sx=0、sy=100", () => {
    expect(
      cropSourceRect({ imageWidth: 600, imageHeight: 800, zoom: 1, offset: { x: 0, y: 0 } }),
    ).toEqual({ sx: 0, sy: 100, size: 600 });
  });

  it("zoom=3 宽幅 800×600：size=200，居中 sx=300、sy=200", () => {
    expect(
      cropSourceRect({ imageWidth: 800, imageHeight: 600, zoom: 3, offset: { x: 0, y: 0 } }),
    ).toEqual({ sx: 300, sy: 200, size: 200 });
  });

  it("zoom 超出范围被钳制到 1–3；非法 zoom 回退 1", () => {
    expect(clampZoom(0.2)).toBe(1);
    expect(clampZoom(10)).toBe(3);
    expect(clampZoom(Number.NaN)).toBe(1);
    const atMax = cropSourceRect({ imageWidth: 800, imageHeight: 600, zoom: 99, offset: { x: 0, y: 0 } });
    expect(atMax.size).toBe(200);
    const atMin = cropSourceRect({ imageWidth: 800, imageHeight: 600, zoom: 0, offset: { x: 0, y: 0 } });
    expect(atMin.size).toBe(600);
  });

  it("偏移极端值被钳制：裁剪框始终落在原图内（宽幅与竖幅）", () => {
    for (const [w, h] of [
      [800, 600],
      [600, 800],
      [300, 300],
    ] as const) {
      for (const zoom of [1, 1.5, 2, 3]) {
        for (const offset of [
          { x: 99999, y: 99999 },
          { x: -99999, y: -99999 },
          { x: 0, y: 0 },
        ]) {
          const rect = cropSourceRect({ imageWidth: w, imageHeight: h, zoom, offset });
          expect(rect.sx).toBeGreaterThanOrEqual(0);
          expect(rect.sy).toBeGreaterThanOrEqual(0);
          expect(rect.sx).toBeLessThanOrEqual(w - rect.size);
          expect(rect.sy).toBeLessThanOrEqual(h - rect.size);
          expect(rect.size).toBeCloseTo(Math.min(w, h) / zoom, 6);
        }
      }
    }
  });

  it("clampCropOffset 输出像素单位：zoom=1 800×600 水平最大平移 256，垂直为 0", () => {
    // 源图多出 200px（居中各 100px）；输出/源比例 256/600 → 100*256/600 ≈ 42.67
    const clamped = clampCropOffset({
      imageWidth: 800,
      imageHeight: 600,
      zoom: 1,
      offset: { x: 1000, y: 1000 },
    });
    expect(clamped.x).toBeCloseTo(100 * (AVATAR_SIZE / 600), 5);
    expect(clamped.y).toBe(0);
    expect(
      clampCropOffset({ imageWidth: 800, imageHeight: 600, zoom: 1, offset: { x: -1000, y: -1000 } }).x,
    ).toBeCloseTo(-(100 * (AVATAR_SIZE / 600)), 5);
  });

  it("偏移正方向 = 画面内容平移（裁剪窗口反向移动）", () => {
    const rect = cropSourceRect({
      imageWidth: 800,
      imageHeight: 600,
      zoom: 1,
      offset: { x: 42.6667, y: 0 },
    });
    expect(rect.sx).toBeCloseTo(0, 3);
    expect(rect.sy).toBe(0);
  });

  it("正方形图 zoom=1 无平移空间", () => {
    const clamped = clampCropOffset({
      imageWidth: 256,
      imageHeight: 256,
      zoom: 1,
      offset: { x: 100, y: -100 },
    });
    expect(clamped).toEqual({ x: 0, y: 0 });
    expect(
      cropSourceRect({ imageWidth: 256, imageHeight: 256, zoom: 1, offset: { x: 100, y: -100 } }),
    ).toEqual({ sx: 0, sy: 0, size: 256 });
  });
});

describe("质量阶梯 encodeWithLadder", () => {
  it("高质档超限则降档；0.85 超限、0.75 通过 → 选 0.75", async () => {
    const tryEncode = vi.fn((quality: number) =>
      quality >= 0.8 ? makeBlob(AVATAR_MAX_BYTES + 1) : makeBlob(1024),
    );
    const blob = await encodeWithLadder(tryEncode);
    expect(blob.size).toBe(1024);
    expect(tryEncode.mock.calls.map(([q]) => q)).toEqual([0.85, 0.75]);
  });

  it("全部档位超限 → 抛可读错误", async () => {
    const tryEncode = vi.fn(() => makeBlob(AVATAR_MAX_BYTES + 1));
    await expect(encodeWithLadder(tryEncode)).rejects.toThrow(AVATAR_ERRORS.tooComplex);
    expect(tryEncode).toHaveBeenCalledTimes(6);
  });

  it("恰好 51200 字节视为通过", async () => {
    const blob = await encodeWithLadder(() => makeBlob(AVATAR_MAX_BYTES));
    expect(blob.size).toBe(AVATAR_MAX_BYTES);
  });

  it("返回 null 或非 image/webp → 抛「不支持 WebP 压缩」", async () => {
    await expect(encodeWithLadder(() => null)).rejects.toThrow(AVATAR_ERRORS.webpUnsupported);
    await expect(
      encodeWithLadder(() => makeBlob(100, "image/png")),
    ).rejects.toThrow(AVATAR_ERRORS.webpUnsupported);
  });

  it("抛出的都是 AvatarImageError", async () => {
    await expect(encodeWithLadder(() => null)).rejects.toBeInstanceOf(AvatarImageError);
  });
});

describe("renderAvatarBlob（注入假 canvas）", () => {
  function makeFakeCanvas(blobs: Array<Blob | null>): {
    factory: AvatarCanvasFactory;
    drawImage: ReturnType<typeof vi.fn>;
    sizes: Array<[number, number]>;
    qualities: number[];
  } {
    const drawImage = vi.fn();
    const sizes: Array<[number, number]> = [];
    const qualities: number[] = [];
    let index = 0;
    const factory: AvatarCanvasFactory = (width, height) => {
      sizes.push([width, height]);
      const canvas: AvatarCanvas = {
        width,
        height,
        getContext: () =>
          ({ drawImage }) as unknown as Pick<CanvasRenderingContext2D, "drawImage">,
        toBlob: (callback, _type, quality) => {
          qualities.push(quality ?? -1);
          callback(blobs[index++] ?? null);
        },
      };
      return canvas;
    };
    return { factory, drawImage, sizes, qualities };
  }

  it("绘制 256×256 并裁剪对应源区域；质量阶梯取第一个 ≤51200 的 blob", async () => {
    const { factory, drawImage, sizes, qualities } = makeFakeCanvas([
      makeBlob(AVATAR_MAX_BYTES + 10),
      makeBlob(2048),
    ]);
    const image = {} as CanvasImageSource;
    const blob = await renderAvatarBlob(
      image,
      { imageWidth: 800, imageHeight: 600, zoom: 1, offset: { x: 0, y: 0 } },
      factory,
    );
    expect(sizes).toEqual([[256, 256]]);
    expect(drawImage).toHaveBeenCalledWith(image, 100, 0, 600, 600, 0, 0, 256, 256);
    expect(qualities).toEqual([0.85, 0.75]);
    expect(blob.size).toBe(2048);
  });

  it("全部超限 → 可读错误", async () => {
    const { factory } = makeFakeCanvas(Array.from({ length: 6 }, () => makeBlob(AVATAR_MAX_BYTES + 1)));
    await expect(
      renderAvatarBlob(
        {} as CanvasImageSource,
        { imageWidth: 256, imageHeight: 256, zoom: 1, offset: { x: 0, y: 0 } },
        factory,
      ),
    ).rejects.toThrow(AVATAR_ERRORS.tooComplex);
  });

  it("getContext 为 null → 可读错误", async () => {
    const factory: AvatarCanvasFactory = () => ({
      width: 256,
      height: 256,
      getContext: () => null,
      toBlob: () => undefined,
    });
    await expect(
      renderAvatarBlob(
        {} as CanvasImageSource,
        { imageWidth: 256, imageHeight: 256, zoom: 1, offset: { x: 0, y: 0 } },
        factory,
      ),
    ).rejects.toThrow(AVATAR_ERRORS.canvasUnsupported);
  });
});

describe("isImageFile（四类白名单）", () => {
  it("接受 png/jpeg/webp/gif（含 MIME 参数与 image/jpg 变体）", () => {
    for (const type of [
      "image/png",
      "image/jpeg",
      "image/jpg",
      "image/webp",
      "image/gif",
      "image/png;charset=utf-8",
      "IMAGE/JPEG",
    ]) {
      expect(isImageFile(new File(["x"], "a.bin", { type }))).toBe(true);
    }
  });

  it("拒绝 svg/heic/avif/bmp 与伪装扩展名的非图 MIME", () => {
    for (const type of ["image/svg+xml", "image/heic", "image/avif", "image/bmp", "text/plain"]) {
      expect(isImageFile(new File(["x"], "photo.png", { type }))).toBe(false);
    }
  });

  it("MIME 缺失时按扩展名放行 png/jpg/jpeg/webp/gif（不区分大小写），其余拒绝", () => {
    for (const name of ["a.png", "a.JPG", "a.jpeg", "a.webp", "a.GIF"]) {
      expect(isImageFile(new File(["x"], name))).toBe(true);
    }
    for (const name of ["a.svg", "a.heic", "a.avif", "a.txt", "noext"]) {
      expect(isImageFile(new File(["x"], name))).toBe(false);
    }
  });
});

describe("readImageFile", () => {
  const originalCreate = URL.createObjectURL;
  const originalRevoke = URL.revokeObjectURL;

  afterEach(() => {
    URL.createObjectURL = originalCreate;
    URL.revokeObjectURL = originalRevoke;
    vi.unstubAllGlobals();
  });

  it("非图片文件（.txt）→ 「请选择图片文件」，不创建 objectURL", async () => {
    const create = vi.fn();
    URL.createObjectURL = create;
    await expect(
      readImageFile(new File(["hello"], "note.txt", { type: "text/plain" })),
    ).rejects.toThrow(AVATAR_ERRORS.notImage);
    expect(create).not.toHaveBeenCalled();
  });

  it("无 MIME 但扩展名 png 可接受；解码成功返回宽高与 objectURL", async () => {
    const create = vi.fn(() => "blob:mock-url");
    const revoke = vi.fn();
    URL.createObjectURL = create;
    URL.revokeObjectURL = revoke;
    class FakeImage {
      onload: (() => void) | null = null;
      onerror: (() => void) | null = null;
      naturalWidth = 800;
      naturalHeight = 600;
      width = 800;
      height = 600;
      set src(_value: string) {
        queueMicrotask(() => this.onload?.());
      }
    }
    vi.stubGlobal("Image", FakeImage as unknown as typeof Image);
    const loaded = await readImageFile(new File(["x"], "photo.png"));
    expect(create).toHaveBeenCalledTimes(1);
    expect(revoke).not.toHaveBeenCalled();
    expect(loaded.width).toBe(800);
    expect(loaded.height).toBe(600);
    expect(loaded.objectUrl).toBe("blob:mock-url");
  });

  it("解码失败 → 「图片无法读取」并回收 objectURL", async () => {
    const revoke = vi.fn();
    URL.createObjectURL = vi.fn(() => "blob:bad");
    URL.revokeObjectURL = revoke;
    class BrokenImage {
      onload: (() => void) | null = null;
      onerror: (() => void) | null = null;
      set src(_value: string) {
        queueMicrotask(() => this.onerror?.());
      }
    }
    vi.stubGlobal("Image", BrokenImage as unknown as typeof Image);
    await expect(
      readImageFile(new File(["bad"], "broken.jpg", { type: "image/jpeg" })),
    ).rejects.toThrow(AVATAR_ERRORS.decodeFailed);
    expect(revoke).toHaveBeenCalledWith("blob:bad");
  });
});
