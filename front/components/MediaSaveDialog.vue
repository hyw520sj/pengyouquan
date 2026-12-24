<template>
  <!--
    长按图片/视频的「是否保存」弹层。
    全局只挂一次（在 app.vue 里），触发由本组件内部的监听器负责：
    任何地方长按（或桌面右键）到尺寸足够大的图片/视频都会弹出来。
  -->
  <Teleport to="body">
    <div v-if="open" class="ms-mask" @click="close">
      <div class="ms-card" @click.stop>
        <div class="ms-title">保存到手机</div>
        <div class="ms-preview">
          <img v-if="kind === 'image'" :src="previewSrc || url" alt="" />
          <video v-else :src="url" muted playsinline preload="none" />
        </div>
        <div class="ms-desc">
          {{ kind === "image" ? "图片" : "视频" }}将保存到「下载 /
          {{ targetDir }}」目录
          <br />
          文件名：<b>{{ pendingName }}</b>
          <br />
          <!-- v52：让用户看得见"这次到底要不要联网" -->
          <span v-if="fromCache === true" class="ms-src ms-src-cache">
            已在本机缓存里，直接写入，不耗流量
          </span>
          <span v-else-if="fromCache === false" class="ms-src">
            本机没有这份原图缓存，保存时需要联网下载一次
          </span>
        </div>

        <!-- 保存中。走本地缓存时没有下载进度可言，别用一个永远 0% 的条吓人 -->
        <div v-if="saving" class="ms-progress">
          <template v-if="fromCache === true">
            <div class="ms-bar ms-bar-write"><i></i></div>
            <span class="ms-pct">写入本地…</span>
          </template>
          <template v-else>
            <div class="ms-bar"><i :style="{ width: pct + '%' }"></i></div>
            <span class="ms-pct">{{ pct }}%</span>
          </template>
        </div>

        <div class="ms-actions">
          <button class="ms-btn ms-btn-ghost" :disabled="saving" @click="close">取消</button>
          <button class="ms-btn ms-btn-primary" :disabled="saving" @click="confirm">
            {{ saving ? "保存中…" : "保存" }}
          </button>
        </div>
      </div>
    </div>
  </Teleport>
</template>

<script setup lang="ts">
import { toast } from "vue-sonner";
import { Fancybox } from "@fancyapps/ui/dist/index.esm.js";
import { useMediaSaveState, useNotificationState } from "~/store";
import {
  currentMediaDir,
  guessMediaName,
  isNativeApp,
  saveMediaPreferCache,
} from "~/utils/native";
import { exitVideoFullscreen, isVideoFullscreen } from "~/utils/videofs";
import { registerBackHandler } from "~/utils/backnav";

// 返回键处理函数（挂到 backnav 的调度表里，卸载时注销）
let unregisterBack: (() => void) | null = null;

const { open, url, kind } = useMediaSaveState();
const notification = useNotificationState();

const targetDir = computed(() => currentMediaDir());

/** 图片/视频至少要这么大，避免把工具栏里的小图标也当成长按对象 */
const MIN_SIZE = 80;

/** 保存中 / 进度 */
const saving = ref(false);
const pct = ref(0);
/** 当前这份字节在不在本地缓存里：null = 还没查完 */
const fromCache = ref<boolean | null>(null);
/** 预览图地址：优先用缓存里那份，避免弹窗一开就重新下一遍原图 */
const previewSrc = ref("");

/**
 * 当前长按命中的那个媒体。
 *
 * 为什么要多存 caption / index：
 *   文件名要跟朋友圈正文走（前 10 个字 + 图片N / 视频N），
 *   这些信息挂在 DOM 的 data-* 上，弹窗打开时就得取下来存住，
 *   否则用户点「保存」时 DOM 可能已经滚走或者被复用。
 * 为什么要存 saveUrl：
 *   宫格里的 <img> 用的是缓存下来的 blob: objectURL，
 *   DownloadManager 不认识 blob:，直接拿去保存必然失败 ——
 *   这就是「长按小图保存报错」的根因。data-save-url 上放的是原始远端地址。
 */
const pending = ref<{ url: string; kind: "image" | "video"; caption: string; index: number }>({
  url: "",
  kind: "image",
  caption: "",
  index: 0,
});

const pendingName = computed(() =>
  guessMediaName(pending.value.url, pending.value.kind, {
    caption: pending.value.caption,
    index: pending.value.index,
  }),
);

/**
 * 从长按位置往上找媒体元素，以及它所属的那条朋友圈。
 *
 * 两段式遍历：先找到 IMG/VIDEO 本身，再从这个元素**继续往上**找
 * `[data-memo-text]`。一段式会漏掉正文 —— 因为 IMG 在 memo 容器内部，
 * 自下而上遍历时先撞到 IMG 就 return 了。
 */
/**
 * 大图（Fancybox）里长按时，拿到真正的「原图地址」和所属朋友圈。
 *
 * 大图里显示的 img 是 /preview 的压缩版，而且 Fancybox 把容器 Teleport 到
 * body 下 —— 它已经不在 memo 的 DOM 子树里了，往上找不到 data-memo-text。
 * 所以这里从 Fancybox 的 triggerEl（宫格里那个 <a>）反查。
 */
const fancyboxTrigger = (): HTMLElement | null => {
  try {
    const inst = (Fancybox as any).getInstance?.();
    const car = inst && inst.carousel;
    if (!car) return null;
    const slide = (car.slides || [])[car.page];
    return (slide && slide.triggerEl) || null;
  } catch {
    return null;
  }
};

const findMedia = (
  start: HTMLElement | null,
): { url: string; kind: "image" | "video"; caption: string; index: number } | null => {
  let node: HTMLElement | null = start;
  let media: HTMLElement | null = null;
  let mediaKind: "image" | "video" | null = null;

  while (node && node !== document.body) {
    const tag = node.tagName;
    const rect = node.getBoundingClientRect();
    const bigEnough = rect.width >= MIN_SIZE && rect.height >= MIN_SIZE;

    if (tag === "IMG" && bigEnough) {
      media = node;
      mediaKind = "image";
      break;
    }
    if (tag === "VIDEO" && bigEnough) {
      media = node;
      mediaKind = "video";
      break;
    }
    node = node.parentElement;
  }
  if (!media || !mediaKind) {
    /*
     * 兜底：往下找一层。
     *
     * 为什么要这一步：视频「还没点播放」时，<video> 被设成了 visibility:hidden
     * （为了藏掉原生那个"文件损坏"占位图形）。而 visibility:hidden 的元素
     * **不会被 elementFromPoint / 事件 target 命中** —— 手指按到的是盖在上面
     * 的播放键或外层 div，一路往上找永远找不到 VIDEO。
     * 表现就是用户说的「视频未播放时长按不弹保存框」。
     * 所以往上找不到，就往下问一句"你这块里有没有视频/图片"。
     */
    const inner = (start || document.body).querySelector?.("video, img") as
      | HTMLElement
      | null;
    if (!inner) return null;
    const r = inner.getBoundingClientRect();
    if (r.width < MIN_SIZE || r.height < MIN_SIZE) return null;
    media = inner;
    mediaKind = inner.tagName === "VIDEO" ? "video" : "image";
  }

  const inFancybox = !!media.closest(".fancybox__container");
  const trigger = inFancybox ? fancyboxTrigger() : null;

  // data-save-url 是权威地址（远端原图 / 原视频），没有才退回元素自身的 src。
  // 大图（Fancybox）里要优先从 triggerEl 上取：它身上带着宫格那一格的原始地址，
  // 而现在画在屏幕上的那个 img 只是 /preview 的压缩版。
  const declared =
    (trigger && (trigger.getAttribute("data-save-url") || trigger.getAttribute("data-orig"))) ||
    media.getAttribute("data-save-url") ||
    "";
  const own =
    mediaKind === "image"
      ? (media as HTMLImageElement).currentSrc || (media as HTMLImageElement).src || ""
      : (media as HTMLVideoElement).currentSrc || (media as HTMLVideoElement).src || "";

  let finalUrl = declared || own;
  // 既没有 data-save-url、又只有 blob:（缓存产物）→ 救不回来，别弹窗
  if (!finalUrl || (finalUrl.startsWith("blob:") && !declared)) return null;
  if (finalUrl.startsWith("data:")) return null;

  // 正文：大图用 triggerEl 往上找（Fancybox 的 img 已经不在 memo 子树里了）
  let caption = "";
  let p = (trigger || media).parentElement;
  while (p && p !== document.body) {
    const t = p.getAttribute("data-memo-text");
    if (t !== null) {
      caption = t;
      break;
    }
    p = p.parentElement;
  }

  // v55：弹窗里那张小预览图用它（后端 /preview，几百 KB），
  // 别为了"看一眼"把几 MB 的原图整个下下来。
  const previewDeclared =
    (trigger && trigger.getAttribute("data-preview")) ||
    media.getAttribute("data-preview") ||
    "";

  const index =
    Number(
      (trigger && trigger.getAttribute("data-media-index")) ||
        media.getAttribute("data-media-index") ||
        0,
    ) || 0;

  return { url: finalUrl, kind: mediaKind, caption, index, preview: previewDeclared };
};

const ask = (found: {
  url: string;
  kind: "image" | "video";
  caption: string;
  index: number;
  preview?: string;
}) => {
  pending.value = found;
  url.value = found.url;
  kind.value = found.kind;
  saving.value = false;
  pct.value = 0;
  fromCache.value = null;
  previewSrc.value = "";
  open.value = true;

  // v54：预览图也必须走缓存。
  // 这里以前直接 :src="url"（远端原图），弹窗一开就等于又下了一遍几 MB 的原图 ——
  // 用户看到的就是「提示说来自本地缓存，但状态栏流量在跑」。
  //
  // v55：优先用 /preview 那一档（几百 KB）来当缩略图；
  // 只有这张图没有 previewUrl 时才退回原图（那种情况下大图本来也直接看原图）。
  // 原图真正落盘是在点「保存」的时候 —— 由 saveMediaPreferCache 负责顺手缓存，
  // 于是"保存过" = "本地有原图"，再点开大图就不会有「查看原图」。
  void (async () => {
    try {
      const { cachedMediaSrc } = await import("~/utils/cache");
      let src = "";
      if (found.preview) src = await cachedMediaSrc(found.preview, "preview");
      if (!src) src = await cachedMediaSrc(found.url, "orig");
      if (pending.value.url !== found.url) return;
      previewSrc.value = src || "";
      // 兜底下载原图的情况下，提示改口成「已缓存」
      if (src && !found.preview && fromCache.value === false) fromCache.value = true;
    } catch {
      /* 取不到就用远端地址兜底（模板里 previewSrc || url） */
    }
  })();

  // v52：问一句本地有没有这份字节。有就直写（不联网），没有才下载。
  // 结果只用于提示文案，真正的判断在 confirm 里还会再做一次（防止这中间被清空）。
  void (async () => {
    try {
      const { getCachedBlob } = await import("~/utils/cache");
      const blob = await getCachedBlob(found.url);
      // 面板已经换了对象就别再改状态，避免 A 的结果写到 B 的弹窗上
      if (pending.value.url !== found.url) return;
      fromCache.value = !!blob && blob.size > 0;
    } catch {
      fromCache.value = false;
    }
  })();
};

const close = () => {
  if (saving.value) return;
  open.value = false;
};

/**
 * 保存。
 *
 * v52：改为「先本机、后网络」。
 *   · 本地缓存里有这份字节 → 转 base64 交给原生直接写盘，**零请求**；
 *   · 没有 → 走原来的 DownloadManager 下载（带进度）。
 *
 * 这也顺带修掉了老问题：DownloadManager 只认 http(s) 地址，
 * 而宫格里的 <img> 显示的是 blob:（缓存产物），所以保存必须拿 data-save-url
 * 那份远端地址 —— 现在缓存命中时连那个远端地址都不用了。
 */
const confirm = async () => {
  if (saving.value) return;

  const item = pending.value;
  saving.value = true;
  pct.value = 0;

  let result: { mode: string; dir: string; fileName: string } | null = null;

  const hooks = {
    onProgress: (p: number) => {
      pct.value = Math.max(0, Math.min(100, p));
    },
    onDone: (ok: boolean) => {
      saving.value = false;
      open.value = false;
      if (!ok) {
        toast.error("保存失败，换个网络再试一次");
        return;
      }
      // 命中缓存时补一句来源，用户才知道这次没花流量
      const fromLocal = result?.mode === "cache";
      toast.success(
        fromLocal
          ? `已保存到「下载 / ${result?.dir}」（本地缓存，未联网）`
          : `已保存到「下载 / ${result?.dir}」`,
        { duration: 2600 },
      );
    },
  };

  try {
    result = await saveMediaPreferCache(
      item.url,
      item.kind,
      { caption: item.caption, index: item.index },
      hooks,
    );
  } catch {
    saving.value = false;
    open.value = false;
    toast.error("保存失败，长按可能没有生效");
    return;
  }

  if (result.mode === "failed") {
    saving.value = false;
    open.value = false;
    toast.error("保存失败，长按可能没有生效");
  }
};

/* ---------------- 长按 / 右键 ---------------- */

// Android WebView 长按会派发 contextmenu，桌面右键也是同一个事件
const onContextMenu = (e: Event) => {
  const found = findMedia(e.target as HTMLElement);
  if (!found) return; // 不是图片/视频就保留默认行为（比如选中文字）
  e.preventDefault();
  e.stopPropagation();
  ask(found);
};

let pressTimer: ReturnType<typeof setTimeout> | null = null;

const clearPress = () => {
  if (pressTimer) {
    clearTimeout(pressTimer);
    pressTimer = null;
  }
};

// 有些 WebView 长按不派发 contextmenu，这里补一个触摸计时器
const onTouchStart = (e: TouchEvent) => {
  clearPress();
  const t = e.touches[0];
  if (!t) return;
  const el = document.elementFromPoint(t.clientX, t.clientY) as HTMLElement | null;
  const found = findMedia(el);
  if (!found) return;
  pressTimer = setTimeout(() => {
    ask(found);
    // 触发后轻微震动，让用户知道"按到了"
    try {
      navigator.vibrate?.(15);
    } catch {
      /* 不支持就算了 */
    }
  }, 520);
};

/** 返回键分层关闭：先关弹层，再关通知面板，再退视频全屏，再关大图，最后才交给系统退出 */
const handleBack = () => {
  if (open.value) {
    open.value = false;
    return true;
  }
  if (notification.open.value) {
    notification.open.value = false;
    return true;
  }
  // 视频全屏：Android 原生全屏会把返回键直接交给 Activity 导致退出 App，
  // 所以全屏改成页面内的图层（utils/videofs.ts），这里先把它关掉
  if (isVideoFullscreen()) {
    exitVideoFullscreen();
    return true;
  }
  // Fancybox 打开时容器一定在 DOM 里
  if (document.querySelector(".fancybox__container")) {
    Fancybox.close();
    return true;
  }
  return false;
};

onMounted(() => {
  document.addEventListener("contextmenu", onContextMenu, true);
  document.addEventListener("touchstart", onTouchStart, {
    passive: true,
    capture: true,
  });
  document.addEventListener("touchmove", clearPress, {
    passive: true,
    capture: true,
  });
  document.addEventListener("touchend", clearPress, {
    passive: true,
    capture: true,
  });
  document.addEventListener("touchcancel", clearPress, {
    passive: true,
    capture: true,
  });

  // 返回逻辑统一交给 backnav 调度：弹层优先，其次是页面导航。
  // 以前是直接覆盖 window.__mmHandleBack，等于把页面导航那段吞掉了。
  unregisterBack = registerBackHandler(handleBack);

  if (isNativeApp()) {
    document.documentElement.classList.add("mm-native");
  }
});

onBeforeUnmount(() => {
  document.removeEventListener("contextmenu", onContextMenu, true);
  document.removeEventListener("touchstart", onTouchStart, true);
  document.removeEventListener("touchmove", clearPress, true);
  document.removeEventListener("touchend", clearPress, true);
  document.removeEventListener("touchcancel", clearPress, true);
  clearPress();
  unregisterBack?.();
  unregisterBack = null;
});
</script>

<style scoped>
.ms-mask {
  position: fixed;
  inset: 0;
  /*
    层级要同时压过两个东西，缺一不可：
      1. Fancybox 的 .fancybox__container —— 库默认 1050；
      2. assets/mobile.scss 里给手机端写的 .fancybox__container { z-index: 9999 !important }。
     v18 只按第 1 条设了 3000，手机上依然是「弹窗打开了但被大图盖住」，
     v19 直接抬到 10000（并加 !important，防止再被别的 !important 规则翻盘）。
    v20 又加了一层：页面内视频全屏图层 #mm-video-fs-layer 是 10000，
    所以这里再往上抬到 10100 —— 全屏看视频时长按，确认框才浮得出来。
    Toaster 走 sonner 自己的容器，层级更高，不受影响。
  */
  z-index: 10100 !important;
  display: flex;
  align-items: flex-end;
  justify-content: center;
  background: rgba(0, 0, 0, 0.42);
  padding: 0 0 calc(12px + var(--mm-safe-bottom, 0px));
}

@media (min-width: 768px) {
  .ms-mask {
    align-items: center;
    padding: 24px;
  }
}

.ms-card {
  width: 100%;
  max-width: 360px;
  background: #fff;
  border-radius: 18px;
  padding: 16px;
  box-shadow: 0 -8px 40px rgba(0, 0, 0, 0.24);
}

.ms-title {
  font-size: 15px;
  font-weight: 600;
  color: #111827;
  text-align: center;
  margin-bottom: 12px;
}

.ms-preview {
  display: flex;
  align-items: center;
  justify-content: center;
  height: 120px;
  border-radius: 12px;
  overflow: hidden;
  background: #f3f4f6;
}

.ms-preview img,
.ms-preview video {
  max-width: 100%;
  max-height: 120px;
  object-fit: contain;
}

.ms-desc {
  margin: 10px 2px 14px;
  font-size: 12px;
  line-height: 1.5;
  color: #6b7280;
  text-align: center;
  word-break: break-all;
}

/* 缓存状态提示：命中是绿色（不耗流量），未命中是灰色（要下载） */
.ms-src {
  display: inline-block;
  margin-top: 4px;
  font-size: 11.5px;
  color: #9ca3af;
}

.ms-src-cache {
  color: #16a34a;
}

.ms-actions {
  display: flex;
  gap: 10px;
}

/* 保存进度：细长条 + 右侧百分比，位置就在按钮上方 */
.ms-progress {
  display: flex;
  align-items: center;
  gap: 8px;
  margin: 0 2px 12px;
}

.ms-bar {
  flex: 1;
  height: 6px;
  border-radius: 999px;
  background: #eef1e8;
  overflow: hidden;
}

.ms-bar > i {
  display: block;
  height: 100%;
  border-radius: 999px;
  background: linear-gradient(90deg, #9fc84a, #7cb342);
  transition: width 0.2s ease;
}

/* 纯本地写盘：没有百分比，用一段来回跑的条表示"在动" */
.ms-bar-write > i {
  width: 38%;
  animation: ms-write 1s ease-in-out infinite;
}

@keyframes ms-write {
  0% {
    transform: translateX(-105%);
  }
  100% {
    transform: translateX(275%);
  }
}

.ms-pct {
  min-width: 38px;
  text-align: right;
  font-size: 12px;
  color: #6b7280;
  font-variant-numeric: tabular-nums;
}

html.dark .ms-bar {
  background: #2f2f2f;
}

html.dark .ms-pct {
  color: #9ca3af;
}

.ms-btn {
  flex: 1;
  padding: 11px;
  border-radius: 12px;
  border: 0;
  font-size: 14px;
  font-weight: 600;
  cursor: pointer;
}

.ms-btn-ghost {
  background: #f3f4f6;
  color: #4b5563;
}

.ms-btn-primary {
  color: #fff;
  background: linear-gradient(135deg, #9fc84a, #7cb342);
}

html.dark .ms-card {
  background: #1f1f1f;
}

html.dark .ms-title {
  color: #f3f4f6;
}

html.dark .ms-preview {
  background: #2a2a2a;
}

html.dark .ms-desc {
  color: #9ca3af;
}

html.dark .ms-btn-ghost {
  background: #2f2f2f;
  color: #d1d5db;
}
</style>
