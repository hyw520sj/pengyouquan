/**
 * App（Capacitor 壳）相关的小工具：长按保存图片/视频、返回键分层关闭。
 *
 * 原生那一侧在 MainActivity.java：暴露 window.MomentNative.saveMedia()，
 * 并优先调用 window.__mmHandleBack() 决定返回键要不要退出 App。
 */

type MomentNativeBridge = {
  /** 返回是否成功入队 */
  saveMedia: (url: string, fileName: string, subDir: string) => boolean;
  /** 同上，但原生会边下边回调 window.__mmSaveProgress / __mmSaveDone */
  saveMediaWithProgress?: (url: string, fileName: string, subDir: string) => boolean;
  /**
   * v52：把网页已经缓存的字节直接写盘（不走网络）。
   * 返回是否已受理，最终结果走 window.__mmSaveDone。
   */
  saveMediaBase64?: (base64: string, fileName: string, subDir: string) => boolean;
  /** 用系统 Intent 打开一个非 http 协议的链接（weread:// 等），成功返回 true */
  openApp?: (uri: string) => boolean;
  /** 当前是否 WiFi/以太网（原生 ConnectivityManager，比 navigator.connection 准） */
  isWifi?: () => boolean;
  /** 切换状态栏图标深浅（沉浸式用） */
  setDarkMode?: (dark: boolean) => void;
  /** 状态栏高度（dp，不是物理像素） */
  statusBarHeight?: () => number;
  /** 底部导航栏高度（dp）。三大金刚键约 48，手势条约 24，0 = 没有 */
  navigationBarHeight?: () => number;
  /** 底部导航方式：three-button / gesture / none / unknown */
  navigationBarMode?: () => string;
  /** 后台播放开关：true = 退到后台时媒体继续播 */
  setBackgroundPlay?: (enabled: boolean) => void;
};

declare global {
  interface Window {
    MomentNative?: MomentNativeBridge;
    __mmHandleBack?: () => boolean;
  }
}

export const isNativeApp = () =>
  typeof window !== "undefined" &&
  !!(window as any).Capacitor?.isNativePlatform?.();

/** 保存时可选的「跟着朋友圈文字走」的命名信息 */
export type SaveExtra = {
  /** 所属朋友圈的正文，用来取前 10 个字做文件名 */
  caption?: string;
  /** 这条朋友圈里的第几个同类型媒体（从 1 开始），用来区分「图片1 / 图片2」 */
  index?: number;
};

/** 文件名里不允许出现的字符，统一换成空格再去掉首尾空白 */
const sanitizeName = (s: string) =>
  (s || "")
    .replace(/[\\/:*?"<>|\r\n\t]/g, " ")
    .replace(/\s+/g, " ")
    .trim();

/**
 * 取朋友圈正文前 10 个字做文件名主干。
 *
 * 用 Array.from 而不是 slice(0, 10)：正文里常有 emoji，
 * 按 UTF-16 截断会把代理对劈成两半，得到一堆乱码方块。
 */
const captionStem = (caption?: string) => {
  const raw = sanitizeName(caption || "");
  if (!raw) return "朋友圈";
  const head = Array.from(raw).slice(0, 10).join("").trim();
  return head || "朋友圈";
};

/**
 * 从图片/视频地址推一个可读的文件名。
 *
 * 命名规则（用户 2026-11-04 指定）：
 *   正文前 10 个字 + "-" + 图片N / 视频N + 扩展名
 *   例：`南通站北广场建成后-视频1.mp4`、`咸蛋黄小屁股一哆一-图片2.jpg`
 *
 * 后缀里的序号解决的是「同一条朋友圈里多张图保存后重名」，
 * 不同朋友圈正文相同时 DownloadManager 会自己加 (1)、(2)。
 *
 * 没有传 caption 时（老调用点）仍退回原来「URL 末段 + 时间戳」的规则，
 * 保证不会突然出现一堆叫「朋友圈-图片1」的文件。
 */
export const guessMediaName = (
  url: string,
  kind: "image" | "video",
  extra?: SaveExtra,
) => {
  let path = "";
  try {
    const u = new URL(url, window.location.origin);
    const inner = u.searchParams.get("url");
    path = inner ? new URL(inner, u.origin).pathname : u.pathname;
  } catch {
    path = url;
  }

  let base = "";
  try {
    base = decodeURIComponent((path.split("/").pop() || "").replace(/[?#].*$/, ""));
  } catch {
    base = (path.split("/").pop() || "").replace(/[?#].*$/, "");
  }

  const matched = base.match(
    /\.(jpe?g|png|gif|webp|bmp|heic|mp4|m4v|webm|mov|avi)$/i,
  );
  const ext = matched
    ? matched[1].toLowerCase()
    : kind === "video"
      ? "mp4"
      : "jpg";

  // 有正文就用「正文前10字-图片N」，否则退回 URL 末段 + 时间戳
  if (extra && (extra.caption !== undefined || extra.index !== undefined)) {
    const stem = captionStem(extra.caption);
    const seq = extra.index && extra.index > 0 ? extra.index : 1;
    const tail = `${kind === "video" ? "视频" : "图片"}${seq}`;
    return `${stem}-${tail}.${ext}`;
  }

  const stem =
    base
      .replace(/\.[^.]+$/, "")
      .replace(/[^\w\u4e00-\u9fa5-]+/g, "")
      .slice(0, 24) || (kind === "video" ? "video" : "image");

  const d = new Date();
  const pad = (n: number) => String(n).padStart(2, "0");
  const stamp = `${d.getFullYear()}${pad(d.getMonth() + 1)}${pad(d.getDate())}-${pad(
    d.getHours(),
  )}${pad(d.getMinutes())}${pad(d.getSeconds())}`;

  return `${stem}-${stamp}.${ext}`;
};

/** 归档目录：按年-月分文件夹，moment/2026-10 */
export const currentMediaDir = () => {
  const d = new Date();
  const mm = String(d.getMonth() + 1).padStart(2, "0");
  return `moment/${d.getFullYear()}-${mm}`;
};

/**
 * 真正执行保存。
 * 原生里走 DownloadManager（落盘到 下载/moment/年-月），
 * 浏览器里退化成 <a download>。
 */
export const saveMediaToDevice = (
  url: string,
  kind: "image" | "video",
  extra?: SaveExtra,
) => {
  const fileName = guessMediaName(url, kind, extra);
  const dir = currentMediaDir();

  if (window.MomentNative?.saveMedia) {
    // 原生会把结果返回给网页，失败时前端才能老实提示，
    // 而不是"提示已保存、相册里却是个打不开的文件"
    const ok = window.MomentNative.saveMedia(url, fileName, dir);
    return { mode: ok === false ? ("failed" as const) : ("native" as const), dir, fileName };
  }

  try {
    const a = document.createElement("a");
    a.href = url;
    a.download = fileName;
    a.rel = "noopener";
    a.target = "_blank";
    document.body.appendChild(a);
    a.click();
    a.remove();
    return { mode: "browser" as const, dir, fileName };
  } catch {
    return { mode: "failed" as const, dir, fileName };
  }
};

/** 保存的进度回调 */
export type SaveHooks = {
  onProgress?: (pct: number) => void;
  onDone?: (ok: boolean) => void;
};

/**
 * 带进度的保存。
 *
 * 走原生 downloadWithProgress：DownloadManager 负责写公共下载目录
 * （targetSdk 35 下自己写会被 scoped storage 拦），
 * 原生另起线程轮询进度，再回调网页的
 * `window.__mmSaveProgress(pct)` / `window.__mmSaveDone(ok)`。
 *
 * 老 APK 没有这个桥时自动退回同步的 saveMediaToDevice，
 * 保证接口允许的情况下不会白屏。
 */
export const saveMediaWithHooks = (
  url: string,
  kind: "image" | "video",
  extra: SaveExtra | undefined,
  hooks: SaveHooks,
) => {
  const fileName = guessMediaName(url, kind, extra);
  const dir = currentMediaDir();
  const native = window.MomentNative;

  if (native?.saveMediaWithProgress) {
    const w = window as any;
    w.__mmSaveProgress = (p: number) => {
      hooks.onProgress?.(typeof p === "number" ? p : 0);
    };
    w.__mmSaveDone = (ok: boolean) => {
      // 回调只该来一次，处理完立刻摘掉，避免下一次保存串到旧闭包
      try {
        delete w.__mmSaveProgress;
        delete w.__mmSaveDone;
      } catch {
        /* ignore */
      }
      hooks.onDone?.(!!ok);
    };

    let queued = false;
    try {
      queued = native.saveMediaWithProgress(url, fileName, dir) !== false;
    } catch {
      queued = false;
    }
    if (!queued) {
      try {
        delete w.__mmSaveProgress;
        delete w.__mmSaveDone;
      } catch {
        /* ignore */
      }
      return { mode: "failed" as const, dir, fileName };
    }
    return { mode: "native" as const, dir, fileName };
  }

  const r = saveMediaToDevice(url, kind, extra);
  // 没有进度能力时也要给调用方一个终态，别让它一直转圈
  hooks.onDone?.(r.mode !== "failed");
  return r;
};

/* ------------------------------------------------------------------
 * v52：优先从本地缓存保存，命中就不发一次网络请求
 *
 * 用户原话：「点的图片实际上已经打开过、也查看过原图，保存时不应该再有流量」。
 * 以前不管有没有缓存，都把远端地址交给 DownloadManager，它必然重新下载 ——
 * 于是「保存一张正在屏幕上显示的图」也要跑一遍流量。
 *
 * 现在的顺序：
 *   1. 本地缓存里有这份字节（≤ 24MB）→ 转 base64 交给原生直接写盘，零请求；
 *   2. 没有 → 退回原来的 DownloadManager 下载（只能联网）。
 *
 * 为什么卡 24MB：base64 会膨胀 33%，且要整个串过一次 WebView 桥。
 * 图片（缩略图/预览图/原图三档上限 32MB）基本都在这条线内；
 * 几十兆的视频走 base64 会把内存和桥都压垮，宁可老老实实下载。
 * ------------------------------------------------------------------ */

/** 走 base64 直写的体积上限（原始字节） */
export const MAX_CACHE_SAVE_BYTES = 24 * 1024 * 1024;

/** Blob → 纯 base64（去掉 dataURL 前缀） */
const blobToBase64 = (blob: Blob): Promise<string> =>
  new Promise((resolve, reject) => {
    const reader = new FileReader();
    reader.onload = () => {
      const s = String(reader.result || "");
      const comma = s.indexOf(",");
      resolve(comma >= 0 ? s.slice(comma + 1) : s);
    };
    reader.onerror = () => reject(reader.error || new Error("读取缓存失败"));
    reader.readAsDataURL(blob);
  });

/**
 * 带进度的抓取（v55）。
 *
 * 只用于「保存图片、但本地没有这份字节」这条路：下这一次的同时顺手落盘，
 * 于是用户保存完再点开大图，看到的就是本地原图 —— 左下角不会又冒出「查看原图」。
 *
 * 返回：
 *   Blob        拿到了
 *   { tooBig }  体积超过 base64 直写上限，改用 DownloadManager（它写盘不经过 JS）
 *   null        拿不到（网络错误 / 非 2xx）
 */
const fetchBlobWithProgress = async (
  url: string,
  limit: number,
  onProgress?: (pct: number) => void,
): Promise<Blob | { tooBig: true } | null> => {
  let res: Response;
  try {
    res = await fetch(url);
  } catch {
    return null;
  }
  if (!res.ok) return null;

  const total = Number(res.headers.get("Content-Length") || 0);
  if (total && total > limit) return { tooBig: true };

  // 老 WebView 可能没有 body 流，退化成整块读（没有进度，但至少能存）
  if (!res.body) {
    try {
      const b = await res.blob();
      return b.size > limit ? { tooBig: true } : b;
    } catch {
      return null;
    }
  }

  const reader = res.body.getReader();
  const chunks: BlobPart[] = [];
  let got = 0;
  try {
    for (;;) {
      const { done, value } = await reader.read();
      if (done) break;
      if (!value) continue;
      chunks.push(value as unknown as BlobPart);
      got += value.length;
      if (got > limit) {
        try {
          await reader.cancel();
        } catch {
          /* ignore */
        }
        return { tooBig: true };
      }
      if (total) onProgress?.(Math.min(99, Math.floor((got / total) * 100)));
    }
  } catch {
    return null;
  }
  onProgress?.(100);
  return new Blob(chunks, { type: res.headers.get("Content-Type") || "" });
};

/**
 * 用本地字节保存（不联网）。
 *
 * 返回 null 表示这条路走不通（没有原生桥 / 没有 base64 接口），
 * 调用方应该退回 `saveMediaWithHooks`。
 *
 * `mode` 只影响调用方的提示文案：字节来自缓存写 "cache"，
 * 是刚刚联网抓到再直写的写 "native"（这样就不会骗用户说"未联网"）。
 */
export const saveMediaFromBlob = (
  blob: Blob,
  kind: "image" | "video",
  url: string,
  extra: SaveExtra | undefined,
  hooks: SaveHooks,
  mode: "cache" | "native" = "cache",
): { mode: "cache" | "native" | "failed"; dir: string; fileName: string } | null => {
  const native = window.MomentNative;
  if (!native?.saveMediaBase64) return null;
  if (!blob || !blob.size) return null;

  const fileName = guessMediaName(url, kind, extra);
  const dir = currentMediaDir();
  const w = window as any;

  w.__mmSaveDone = (ok: boolean) => {
    try {
      delete w.__mmSaveProgress;
      delete w.__mmSaveDone;
    } catch {
      /* ignore */
    }
    hooks.onDone?.(!!ok);
  };

  /*
   * base64 转换是异步的（FileReader），但调用方需要**同步**知道
   * 「这条路能不能走」——所以这里先把结果对象返回出去，
   * 真正写盘的结果用 hooks.onDone 回调。
   * 转换或入队失败时同样走 onDone(false)，不留下一个永远转圈的面板。
   */
  void (async () => {
    let queued = false;
    try {
      const base64 = await blobToBase64(blob);
      queued = native.saveMediaBase64!(base64, fileName, dir) !== false;
    } catch {
      queued = false;
    }
    if (!queued) {
      try {
        delete w.__mmSaveDone;
      } catch {
        /* ignore */
      }
      hooks.onDone?.(false);
    }
  })();

  return { mode, dir, fileName };
};

/**
 * 保存的首选入口：本地有就直写，没有才下载。
 *
 * @param url 远端绝对地址（data-save-url / data-orig）
 * @param cachedUrl 需要去缓存里查的地址（通常就是 url；图片传原图即可）
 */
export const saveMediaPreferCache = async (
  url: string,
  kind: "image" | "video",
  extra: SaveExtra | undefined,
  hooks: SaveHooks,
  cachedUrl?: string,
): Promise<{ mode: "cache" | "native" | "web" | "failed"; dir: string; fileName: string }> => {
  const dir = currentMediaDir();

  // 浏览器里没有原生桥，缓存直写这条路不存在，直接走原来的降级实现
  if (isNativeApp()) {
    try {
      const { getCachedBlob, cacheSetMedia } = await import("~/utils/cache");
      let blob = await getCachedBlob(cachedUrl || url);
      let fromNet = false;

      /*
       * v55：图片没缓存时，改成**在网页里下这一次**，下完顺手落盘。
       *
       * 为什么不再直接交给 DownloadManager：它是原生线程写盘，字节不回网页，
       * 于是「保存过」和「本地有原图」变成两件事 —— 用户保存完再点开大图，
       * 左下角还是挂着「查看原图」。这里自己下就能两头兼顾：
       * 进度照旧（fetch 流式读）、字节落进 IndexedDB、保存也走同一条路。
       *
       * 超过 base64 上限的图（>24MB）仍然交给 DownloadManager。
       */
      if ((!blob || !blob.size) && kind === "image") {
        const got = await fetchBlobWithProgress(url, MAX_CACHE_SAVE_BYTES, hooks.onProgress);
        if (got && got instanceof Blob) {
          blob = got;
          fromNet = true;
          void cacheSetMedia(url, got, "orig");
        }
      }

      if (blob && blob.size > 0 && blob.size <= MAX_CACHE_SAVE_BYTES) {
        const r = saveMediaFromBlob(blob, kind, url, extra, hooks, fromNet ? "native" : "cache");
        if (r) return r;
      }
    } catch {
      /* 缓存层出问题就退回下载，不能让「保存」整个失败 */
    }
  }

  return saveMediaWithHooks(url, kind, extra, hooks);
};

/* ------------------------------------------------------------------
 * 微信读书跳转
 * ------------------------------------------------------------------ */

/** 微信读书网页版搜索页，任何环境下都能打开 */
export const wereadSearchUrl = (keyword: string) =>
  `https://weread.qq.com/web/search/books?keyword=${encodeURIComponent(keyword)}`;

/** 微信读书 App 深链：直接落到这本书（跳到上次阅读的位置） */
export const wereadDeepLink = (bookId: string) =>
  `weread://reading?bId=${encodeURIComponent(bookId)}`;

/**
 * 打开微信读书里的某本书。
 *
 * 三种环境三种走法：
 *   1. App（Capacitor 壳）：交给原生 Intent。微信读书没装会返回 false，
 *      这时再退回网页版，用户至少不会点了没反应。
 *   2. 手机上但是浏览器：直接改 location 试深链，微信读书抢到就当打开了。
 *   3. 桌面浏览器：深链没人认领，直接开网页版。
 *
 * 返回 "app" | "web"，调用方据此决定要不要提示用户。
 */
export const openWereadBook = (bookId: string, fallbackKeyword?: string) => {
  const webUrl = fallbackKeyword
    ? wereadSearchUrl(fallbackKeyword)
    : wereadSearchUrl(bookId);

  if (!bookId) {
    window.open(webUrl, "_blank", "noopener");
    return "web" as const;
  }

  const native = window.MomentNative;
  if (native?.openApp) {
    // 走 intent:// 形式，带上包名，微信读书没装会走到 fallback
    const intentUrl =
      `intent://reading?bId=${encodeURIComponent(bookId)}` +
      `#Intent;scheme=weread;package=com.tencent.weread;end`;
    if (native.openApp(intentUrl)) return "app" as const;
    window.open(webUrl, "_blank", "noopener");
    return "web" as const;
  }

  if (isNativeApp()) {
    // 有 Capacitor 但没拿到桥（理论上不会），退回系统级跳转
    window.location.href = wereadDeepLink(bookId);
    return "app" as const;
  }

  const ua = typeof navigator !== "undefined" ? navigator.userAgent : "";
  const mobile = /Android|iPhone|iPad|iPod|Mobile/i.test(ua);
  if (mobile) {
    // 手机浏览器：先试深链，2 秒后页面还在就说明没被接管，退回网页版
    const start = Date.now();
    window.location.href = wereadDeepLink(bookId);
    setTimeout(() => {
      if (Date.now() - start < 2500 && !document.hidden) {
        window.open(webUrl, "_blank", "noopener");
      }
    }, 1600);
    return "app" as const;
  }

  window.open(webUrl, "_blank", "noopener");
  return "web" as const;
};

/* ==================================================================
 * v35：外部链接的打开方式
 *
 * 问题：友链页、朋友圈里的外链都是 <a target="_blank">。
 * Capacitor 的 WebView 没有实现 WebChromeClient.onCreateWindow，
 * 也没有 setSupportMultipleWindows(true) —— 于是点击 target=_blank
 * 不会开新窗口、也不会导航，表现就是"点了没反应"。
 *
 * 修法：点这些链接时拦下来，交给原生 Intent.ACTION_VIEW 打开系统浏览器。
 * 公众号文章这类页面在系统浏览器里能正常读（微信的限制只针对内嵌 WebView）。
 * 浏览器环境（非 App）保持原样，让浏览器自己开新标签。
 * ================================================================== */
export const openExternal = (rawUrl: string) => {
  const url = (rawUrl || "").trim();
  if (!/^https?:\/\//i.test(url)) return;

  const native = window.MomentNative;
  if (native?.openApp) {
    try {
      if (native.openApp(url)) return;
    } catch {
      /* 原生失败就退回 window.open */
    }
  }
  try {
    window.open(url, "_blank", "noopener");
  } catch {
    /* ignore */
  }
};

/**
 * 全局拦截 <a target="_blank">。
 * 站内相对链接（/memo/1、/tags/...）不拦，交给 vue-router 正常跳转。
 */
export const installExternalLinkHandler = () => {
  if (typeof document === "undefined") return;
  const w = window as any;
  if (w.__mmLinkHooked) return;
  w.__mmLinkHooked = true;

  document.addEventListener(
    "click",
    (ev) => {
      const target = ev.target as HTMLElement | null;
      const a = target?.closest?.('a[href][target="_blank"]') as HTMLAnchorElement | null;
      if (!a) return;
      const href = a.getAttribute("href") || "";
      if (!/^https?:\/\//i.test(href)) return; // 站内链接不处理
      ev.preventDefault();
      ev.stopPropagation();
      openExternal(href);
    },
    true,
  );
};
