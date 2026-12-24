/**
 * 底部 Tab 栏的实际占位高度（v56）。
 *
 * 为什么不能再写死一个数字：
 *   Tab 栏本身 56px，中间那颗「+」还要往上凸 22px，再加上三大金刚键机型的
 *   `--mm-safe-bottom`（约 48px），同一份 CSS 在不同机器上能差出 50px。
 *   之前提示条 / 连接横幅统一用 `100px + safe` 估的，估小了就压在按钮上，
 *   估大了又飘在半空。
 *
 * 这里直接量真实 DOM：取 `.mtb` 的顶边，连同凸出来的发布按钮一起算，
 * 得到「屏幕底部 → Tab 栏视觉顶边」的像素值，写到 CSS 变量里给所有
 * 「贴底弹出的东西」共用（sonner 提示条、ConnBanner、悬浮播放器）。
 */

/** CSS 变量名：底部 Tab 栏视觉顶边离屏幕底部的距离（px） */
export const TABBAR_VAR = "--mm-tabbar-inset";

let raf = 0;

/**
 * 量一次并写进 CSS 变量。返回量到的值。
 * 页面上没有 Tab 栏（登录页 / 桌面端 / 宽屏）时清掉变量，让 CSS 走自己的兜底。
 */
export const measureTabBarInset = (): number => {
  if (typeof document === "undefined" || typeof window === "undefined") return 0;
  const root = document.documentElement;
  const bar = document.querySelector(".mtb") as HTMLElement | null;

  // display:none（桌面端 / 登录页）时 rect 全 0，不判一下会算出「整屏高」
  if (!bar || bar.getBoundingClientRect().height <= 0) {
    root.style.removeProperty(TABBAR_VAR);
    return 0;
  }

  const vh = window.innerHeight;
  const rect = bar.getBoundingClientRect();
  let inset = Math.max(0, Math.round(vh - rect.top));

  // 「+」按钮是 margin-top:-22px 凸出去的，不算进 .mtb 的盒模型，
  // 单看 bar.getBoundingClientRect() 会少算这 22px
  const pub = bar.querySelector(".mtb-publish-btn") as HTMLElement | null;
  if (pub) {
    const p = pub.getBoundingClientRect();
    inset = Math.max(inset, Math.round(vh - p.top));
  }

  if (inset > 0) root.style.setProperty(TABBAR_VAR, `${inset}px`);
  else root.style.removeProperty(TABBAR_VAR);
  return inset;
};

/** 合并同一帧内的多次测量请求 */
export const scheduleMeasureTabBar = () => {
  if (typeof window === "undefined") return;
  if (raf) return;
  raf = window.requestAnimationFrame(() => {
    raf = 0;
    measureTabBarInset();
  });
};
