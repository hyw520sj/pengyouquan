/**
 * 页面内视频全屏（不用 Android 原生全屏）。
 *
 * 为什么不直接让 WebView 走原生全屏：
 *   Android 的全屏 video 是 WebView 之外单独挂的一个原生 View，
 *   于是两件事同时坏掉：
 *     1. 返回键不再经过页面 —— onBackPressed 里问 window.__mmHandleBack
 *        永远拿不到"我在全屏"这个状态，于是直接 finish()，用户感觉是退出了 App；
 *     2. 长按不再派发 DOM 事件，而且弹层在 WebView 里、被原生 View 盖住，
 *        所以"长按保存视频"的确认框根本浮不上来。
 *
 * 做法：拦住原生全屏，改成自己用一个 fixed 黑底图层装视频。
 *   · 视频节点移动到图层里，退出时再放回原位；
 *   · 因为还在 WebView 里，长按保存弹层（z-index 10100）能正常浮在上面。
 *
 * 交互（和「点开图片」保持同一套肌肉记忆）：
 *   进 —— 点一下视频；
 *   出 —— 向下滑动、点黑底、点右上角 ✕、按返回键，四种任选。
 *   （原来用的是双击，用户反馈"反人类"，已改掉。）
 */

const LAYER_ID = "mm-video-fs-layer";

/** 向下滑动多少像素算"要退出"（和看图下滑关闭的手感对齐） */
const SWIPE_CLOSE_PX = 90;

let layer: HTMLDivElement | null = null;
let current: HTMLVideoElement | null = null;
let originParent: Node | null = null;
let originNext: Node | null = null;

/** 图层里那个视频（图层第一个子元素是关闭按钮，不能用 firstElementChild） */
const layerVideo = (el: HTMLElement | null): HTMLVideoElement | null =>
  (el?.querySelector("video.mm-fs-video") as HTMLVideoElement | null) ?? null;

/** 清掉滑动过程中留下的行内样式（否则退出后视频会停在"淡出+移位"的状态） */
const resetVideoStyle = (v: HTMLVideoElement | null) => {
  if (!v) return;
  v.style.transition = "";
  v.style.transform = "";
  v.style.opacity = "";
};

const buildLayer = () => {
  const el = document.createElement("div");
  el.id = LAYER_ID;
  el.innerHTML =
    '<div class="mm-fs-close" role="button" aria-label="退出全屏">✕</div>' +
    '<div class="mm-fs-tip">向下滑动退出</div>';
  el.addEventListener("click", (e) => {
    // 点黑底或关闭按钮都退出；点视频本身不退出（要给播放/暂停和长按留机会）
    if ((e.target as HTMLElement)?.tagName === "VIDEO") return;
    exitVideoFullscreen();
  });

  /* ---------- 向下滑动关闭 ---------- */
  let startY = 0;
  let startX = 0;
  let tracking = false;

  el.addEventListener(
    "touchstart",
    (e) => {
      const t = e.touches[0];
      if (!t) return;
      startX = t.clientX;
      startY = t.clientY;
      tracking = true;
      el.style.transition = "none";
    },
    { passive: true },
  );

  el.addEventListener(
    "touchmove",
    (e) => {
      if (!tracking) return;
      const t = e.touches[0];
      if (!t) return;
      const dy = t.clientY - startY;
      const dx = Math.abs(t.clientX - startX);
      // 只跟竖直方向的手势，横向留给进度条拖动
      if (dy > 0 && dy > dx) {
        const v = layerVideo(el);
        if (v) {
          v.style.transform = `translateY(${Math.min(dy, 260)}px) scale(${Math.max(
            0.82,
            1 - dy / 900,
          )})`;
        }
      }
    },
    { passive: true },
  );

  const finishSwipe = (e: TouchEvent) => {
    if (!tracking) return;
    tracking = false;
    const t = e.changedTouches?.[0];
    const v = layerVideo(el);
    const reset = () => {
      if (!v) return;
      v.style.transition = "transform 0.18s ease";
      v.style.transform = "";
      // 复位完成后把行内样式彻底清空，避免和后面的退出逻辑打架
      setTimeout(() => {
        v.style.transition = "";
      }, 200);
    };
    if (!t) {
      reset();
      return;
    }
    const dy = t.clientY - startY;
    const dx = Math.abs(t.clientX - startX);
    if (dy > SWIPE_CLOSE_PX && dy > dx) {
      // 滑够了：顺势滑出去再关，手感更接近原生
      if (v) {
        v.style.transition = "transform 0.16s ease, opacity 0.16s ease";
        v.style.transform = `translateY(${dy + 160}px)`;
        v.style.opacity = "0";
        setTimeout(() => exitVideoFullscreen(), 130);
      } else {
        exitVideoFullscreen();
      }
      return;
    }
    reset();
  };

  el.addEventListener("touchend", finishSwipe, { passive: true });
  el.addEventListener("touchcancel", finishSwipe, { passive: true });

  document.body.appendChild(el);
  return el;
};

export const isVideoFullscreen = () => !!current;

export const enterVideoFullscreen = (video: HTMLVideoElement) => {
  if (typeof document === "undefined" || current === video) return;
  if (current) exitVideoFullscreen();

  if (!layer) layer = buildLayer();

  originParent = video.parentNode;
  originNext = video.nextSibling;

  layer.appendChild(video);
  video.classList.add("mm-fs-video");
  // 进全屏顺手开始播：用户点全屏就是想看
  const p = video.play();
  if (p && typeof p.catch === "function") p.catch(() => {});
  current = video;
  document.documentElement.classList.add("mm-fs-on");
};

export const exitVideoFullscreen = () => {
  const video = current;
  if (!video) return;
  current = null;

  video.classList.remove("mm-fs-video");
  // 滑动关闭时会留 transform/opacity 行内样式，必须清掉，
  // 否则视频回到列表里是"透明 + 位移"的鬼样子
  resetVideoStyle(video);
  if (originParent) {
    try {
      if (originNext && originNext.parentNode === originParent) {
        originParent.insertBefore(video, originNext);
      } else {
        originParent.appendChild(video);
      }
    } catch {
      /* 原位置已经没了（比如列表被重渲染），那就留在图层里也行 */
    }
  }
  originParent = null;
  originNext = null;

  document.documentElement.classList.remove("mm-fs-on");
  if (layer && layer.parentNode) layer.parentNode.removeChild(layer);
  layer = null;
};

/** 最近一次按下屏幕的时间：用来识别"这是长按的尾巴，不是一次轻点" */
let lastTouchStart = 0;

/** 原生控制条大致高度：落在这个区域里的点击交给播放器自己处理 */
const CONTROL_STRIP_PX = 64;

/**
 * 轻点视频 → 进全屏。
 *
 * 为什么是 click 而不是 dblclick：双击要等 300ms 判定、还要连点两下，
 * 和「点开图片看大图」的心智完全对不上。改成单击，退出统一走滑动/返回键，
 * 两边的操作逻辑就一致了。
 *
 * 几种情况不接管：
 *   · 已经在我们自己的全屏图层里（再点就不是"进入"了）；
 *   · 长按保存弹层里那个小预览视频；
 *   · 长按刚结束（>420ms）—— 那种是用户想保存，不该顺手弹全屏；
 *   · 点在底部控制条上 —— 那是想暂停/拖进度，不能抢。
 */
const onVideoClick = (e: MouseEvent) => {
  const t = e.target as HTMLElement | null;
  if (!t || t.tagName !== "VIDEO") return;
  const video = t as HTMLVideoElement;
  if (current === video) return;
  if (video.closest(".ms-mask")) return;
  if (lastTouchStart && Date.now() - lastTouchStart > 420) {
    lastTouchStart = 0;
    return;
  }
  // 控制条区域：底部 64px（Chrome/WebView 的原生控件都在这里）
  const rect = video.getBoundingClientRect();
  if (rect.height > 0 && e.clientY > rect.bottom - CONTROL_STRIP_PX) return;

  e.preventDefault();
  e.stopPropagation();
  enterVideoFullscreen(video);
};

const onTouchStartAnywhere = () => {
  lastTouchStart = Date.now();
};

/**
 * 兜底：某些环境（iOS WKWebView、部分国产内核）会直接进原生全屏。
 * 一旦收到开始全屏的事件，立刻退出来再切到我们的图层，
 * 保证「返回键」「长按保存」这两件事的行为始终一致。
 */
const onBeginNativeFullscreen = (e: Event) => {
  const video = e.target as HTMLVideoElement;
  if (!video || video.tagName !== "VIDEO") return;
  try {
    (video as any).webkitExitFullscreen?.();
  } catch {
    /* ignore */
  }
  setTimeout(() => enterVideoFullscreen(video), 60);
};

export const installVideoFullscreen = () => {
  if (typeof document === "undefined") return () => {};
  document.addEventListener("click", onVideoClick, true);
  document.addEventListener("touchstart", onTouchStartAnywhere, {
    passive: true,
    capture: true,
  });
  document.addEventListener("webkitbeginfullscreen", onBeginNativeFullscreen, true);
  return () => {
    document.removeEventListener("click", onVideoClick, true);
    document.removeEventListener("touchstart", onTouchStartAnywhere, true);
    document.removeEventListener("webkitbeginfullscreen", onBeginNativeFullscreen, true);
    exitVideoFullscreen();
  };
};
