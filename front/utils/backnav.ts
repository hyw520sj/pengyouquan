/**
 * 返回逻辑（v30）：屏幕边缘滑动 / 返回键 统一走这里。
 *
 * 原生的 onBackPressed 只做一件事：执行 window.__mmHandleBack()，
 * 返回 true = 页面已处理（不退出），false = 真的退出 App。
 * 所以"返回"的层次全在这个函数里决定：
 *
 *   1. 有弹层开着（大图、存图弹窗、视频全屏、通知面板）→ 先关弹层
 *   2. 不是首页 → 回到上一个看过的页面（历史回退，没有历史就回首页）
 *   3. 在首页 → 第一次只提示「再滑动返回一次会退出应用」，2 秒内再滑一次才退
 *
 * 为什么不是"一路 back 到底就退出"：用户在首页其实没有"上一页"，
 * 直接退 App 容易误触；给一次提示 + 两秒窗口，是安卓 App 的通行做法。
 */
import { toast } from "vue-sonner";
import type { Router } from "vue-router";
import { isVideoFullscreen, exitVideoFullscreen } from "./videofs";

type BackHandler = () => boolean;

/** 组件自己注册的返回处理（弹层优先于页面导航） */
const handlers: BackHandler[] = [];

/** 组件挂载时注册，卸载时调返回值注销 */
export const registerBackHandler = (h: BackHandler) => {
  handlers.push(h);
  return () => {
    const i = handlers.indexOf(h);
    if (i >= 0) handlers.splice(i, 1);
  };
};

/** 两次返回退出的时间窗口（毫秒） */
const EXIT_WINDOW = 2000;
let lastBackAt = 0;

/**
 * 全屏优先关全屏（v34）。
 *
 * 两个来源：
 *   1. 我们自己的视频全屏图层（videofs.ts，普通 <video> 用）；
 *   2. **浏览器原生全屏** —— 圈里嵌的 B 站视频是 iframe，
 *      iframe 内部点全屏时，全屏元素挂在最顶层文档上：
 *      父文档的 document.fullscreenElement 就是那个 <iframe>。
 *      以前这里什么都不做，返回键直接把页面退掉，连滑两次就退出 App。
 *      现在先 exitFullscreen()，用户感觉是"退出全屏"，符合直觉。
 */
const exitFullscreenIfAny = (): boolean => {
  if (typeof document === "undefined") return false;
  if (document.fullscreenElement) {
    try {
      void document.exitFullscreen?.();
    } catch {
      /* 个别 WebView 不支持，忽略 */
    }
    return true;
  }
  const anyDoc = document as any;
  if (anyDoc.webkitFullscreenElement) {
    try {
      anyDoc.webkitExitFullscreen?.();
    } catch {
      /* ignore */
    }
    return true;
  }
  if (isVideoFullscreen()) {
    exitVideoFullscreen();
    return true;
  }
  return false;
};

export const installBackNavigation = (router: Router) => {
  const dispatch = (): boolean => {
    // 0) 全屏：先退全屏，绝不退页面
    if (exitFullscreenIfAny()) return true;

    // 1) 弹层：后注册的优先（后开的一般在最上层）
    for (let i = handlers.length - 1; i >= 0; i--) {
      try {
        if (handlers[i]()) return true;
      } catch {
        /* 单个处理函数炸了不能影响整体返回逻辑 */
      }
    }

    // 2) 页面导航
    const route = router.currentRoute.value;
    if (route.path !== "/") {
      const state = window.history.state as { back?: string | null } | null;
      if (state && state.back) {
        router.back();
      } else {
        // 冷启动直接落在这个页面（没有历史）——按"最终回首页"兜底
        router.push("/");
      }
      return true;
    }

    // 3) 首页：双击退出
    const now = Date.now();
    if (now - lastBackAt < EXIT_WINDOW) {
      lastBackAt = 0;
      return false; // 交给原生 finish()
    }
    lastBackAt = now;
    toast("再滑动返回一次会退出应用", { duration: 2000 });
    return true;
  };

  const w = window as any;
  w.__mmHandleBack = dispatch;

  return () => {
    if (w.__mmHandleBack === dispatch) delete w.__mmHandleBack;
  };
};
