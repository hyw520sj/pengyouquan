/**
 * App 外壳相关的界面细节：沉浸式状态栏、顶部/底部安全区。
 *
 * 为什么需要：
 *   1. Android 15（targetSdk 35）起强制 edge-to-edge，网页内容会顶到状态栏
 *      底下。背景透出来了，但状态栏图标还是"白色"，切到浅色主题的白页面上
 *      就完全看不见 —— 所以必须把当前主题告诉原生。
 *   2. WebView 里 env(safe-area-inset-top) 恒为 0，拿不到状态栏高度，
 *      固定顶栏会被时钟压住。这里改成问原生要像素值，写到 --mm-safe-top。
 *   3. v38：底部同理。edge-to-edge 之后 WebView 铺到了系统导航栏下面，
 *      老机型 / 设成「三大金刚键」的机器有一条 ~48dp 的系统栏，
 *      正好压住底部 Tab 栏（首页 / 友链 / + / 日历 / 我的）。
 *      这里把导航栏高度写进 --mm-safe-bottom，Tab 栏和页面底部留白都读它，
 *      于是「三大金刚键」机型整体上抬，手势条机型只抬一条细边。
 */
import { isNativeApp } from "~/utils/native";

const isDark = () =>
  typeof document !== "undefined" &&
  document.documentElement.classList.contains("dark");

const pushDarkMode = () => {
  try {
    window.MomentNative?.setDarkMode?.(isDark());
  } catch {
    /* 桥不在就什么都不做，浏览器里本来也不需要 */
  }
};

const applySafeTop = () => {
  try {
    const h = window.MomentNative?.statusBarHeight?.() || 0;
    if (h > 0) {
      document.documentElement.style.setProperty("--mm-safe-top", `${h}px`);
    }
  } catch {
    /* ignore */
  }
};

const applySafeBottom = () => {
  try {
    const bridge = window.MomentNative;
    if (!bridge?.navigationBarHeight) return;
    const h = bridge.navigationBarHeight() || 0;
    // 0 也要写：CSS 里给 --mm-safe-bottom 的默认值是 env()，
    // 而 Android WebView 的 env() 恒为 0，写 0 只是为了有个确定值。
    document.documentElement.style.setProperty("--mm-safe-bottom", `${h}px`);
    // 方便在 chrome://inspect 里一眼看出这台机器是哪种导航方式
    document.documentElement.dataset.navMode =
      bridge.navigationBarMode?.() || "unknown";
    document.documentElement.dataset.navBar = String(h);
  } catch {
    /* ignore */
  }
};

/**
 * 装上状态栏 / 安全区同步。返回卸载函数。
 * 浏览器里直接返回空函数，不产生任何副作用。
 */
export const installStatusBar = () => {
  if (typeof window === "undefined" || !isNativeApp()) return () => {};

  applySafeTop();
  applySafeBottom();
  pushDarkMode();

  // 白天/黑夜/自动模式，最终都落在 <html class="dark"> 上，
  // 盯着这个 class 就够了，不用去分辨用户选的是哪一种模式。
  const ob = new MutationObserver(() => pushDarkMode());
  ob.observe(document.documentElement, {
    attributes: true,
    attributeFilter: ["class"],
  });

  // 键盘弹出/收起、旋转都可能让状态栏高度变化
  const onResize = () => {
    applySafeTop();
    applySafeBottom();
  };
  window.addEventListener("orientationchange", onResize);
  window.addEventListener("resize", onResize);

  // 首帧之后 inset 回调才到，补一次
  const t1 = window.setTimeout(onResize, 300);
  const t2 = window.setTimeout(onResize, 1200);

  return () => {
    ob.disconnect();
    window.removeEventListener("orientationchange", onResize);
    window.removeEventListener("resize", onResize);
    window.clearTimeout(t1);
    window.clearTimeout(t2);
  };
};
