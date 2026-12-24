<template>
  <ServerGate>
    <NuxtLayout>
      <NuxtPage />
      <!--
        提示条位置：手机上放到底部（tab 栏上方），桌面仍放顶部。
        原来统一放 top-center，而编辑器的「预览/确定/清空」正好在弹层顶部，
        提示一出就直接盖住按钮，点不着。

        duration：
          v47 起按用户要求改成 **1 秒后自动收回**（原来 2.2 秒）。
          原来担心的「WebView 里倒计时被 hover 暂停导致永不收回」交给下面的
          CSS 兜底（容器不吃指针事件），不再靠拉长时长来规避。
          报错类提示单独在 utils/index.ts 里传 4 秒，1 秒根本来不及看。
      -->
      <Toaster
        richColors
        :position="toastPosition"
        :offset="toastOffset"
        :duration="1000"
        :visible-toasts="3"
      />

      <!--
        长按图片/视频的「保存到手机」弹层。
        它同时负责注册 window.__mmHandleBack：
        App 的返回键会先问它，有大图/弹层就先关掉，而不是直接退出 App。
      -->
      <MediaSaveDialog />

      <!--
        「音乐还在播」小胶囊（v28）：切页面 / 进编辑页后音乐由全局播放器接着放，
        否则用户在别的页面既看不到进度也没法暂停。
      -->
      <GlobalPlayer />
    </NuxtLayout>
  </ServerGate>
</template>

<script lang="ts" setup>
import { Toaster } from "vue-sonner";
import "@fancyapps/ui/dist/fancybox/fancybox.css";
import "~/assets/simple-markdown.scss";
import "~/assets/mobile.scss";
import "~/assets/aplayer.scss";
// fontsize.scss 放最后：它用 --mm-text-base 覆盖前两个文件里写死的 15px / 12.5px
import "~/assets/fontsize.scss";
import "~/assets/videofs.scss";
import ServerGate from "~/components/ServerGate.vue";
import MediaSaveDialog from "~/components/MediaSaveDialog.vue";
import GlobalPlayer from "~/components/GlobalPlayer.vue";
import { initFontScale } from "~/utils/fontscale";
import { installVideoFullscreen } from "~/utils/videofs";
import { installStatusBar } from "~/utils/statusbar";
import { installSingleAudio, setBackgroundPlay } from "~/utils/singleaudio";
import { handoffToGlobal, unstashPlayingMedia, isAnyMediaPlaying, keepPlayingInBackground } from "~/utils/globalmedia";
import { installBackNavigation } from "~/utils/backnav";
import { installExternalLinkHandler } from "~/utils/native";
import { installToastDurations } from "~/utils";
import { measureTabBarInset, scheduleMeasureTabBar } from "~/utils/bottombar";

const isMobile = ref(false);
/** 底部 Tab 栏视觉顶边离屏幕底部多远（px）。0 = 当前页面没有 Tab 栏 */
const tabBarInset = ref(0);
const syncViewport = () => {
  if (typeof window === "undefined") return;
  isMobile.value = window.innerWidth < 768;
  tabBarInset.value = measureTabBarInset();
};

let uninstallVideoFs: (() => void) | null = null;
let uninstallStatusBar: (() => void) | null = null;
let uninstallSingleAudio: (() => void) | null = null;
let uninstallBackNav: (() => void) | null = null;
let measureT1 = 0;
let measureT2 = 0;

/**
 * 双击屏幕最上方（状态栏那一带）回到顶部。
 *
 * 原生 iOS 双击状态栏会自动回顶，WebView 里没有这个能力，
 * 而页面本身又懒得再加一个悬浮按钮，所以在「顶部热区」自己判双击：
 * 只认 clientY 落在最上面 64px 的操作，不会误伤正文里的点击/双击。
 */
const TOP_ZONE = 64;
let lastTapAt = 0;
const toTop = () => window.scrollTo({ top: 0, behavior: "smooth" });

const onDblClick = (e: MouseEvent) => {
  if (e.clientY > TOP_ZONE) return;
  toTop();
};
const onTouchEnd = (e: TouchEvent) => {
  const t = e.changedTouches?.[0];
  if (!t || t.clientY > TOP_ZONE) return;
  const now = Date.now();
  if (now - lastTapAt < 320) {
    lastTapAt = 0;
    toTop();
  } else {
    lastTapAt = now;
  }
};

onMounted(() => {
  syncViewport();
  window.addEventListener("resize", syncViewport, { passive: true });

  // Tab 栏是「渲染出来才有」的（登录态 / 路由决定），首帧量不到，
  // 所以换页后、以及首屏 0.3s / 1.2s 各补量一次
  scheduleMeasureTabBar();
  measureT1 = window.setTimeout(syncViewport, 300);
  measureT2 = window.setTimeout(syncViewport, 1200);

  // 跨页面媒体保活：换页前把正在响的音频交接给全局播放器（v28），
  // 页面怎么销毁都不影响声音；回到原页时再把兜底搬运的元素送回去。
  useRouter().beforeEach(() => {
    handoffToGlobal();
    return true;
  });
  useRouter().afterEach(() => {
    nextTick(() => {
      unstashPlayingMedia();
      // 新页面可能带 / 不带底部 Tab 栏，高度要重量
      syncViewport();
    });
  });

  // 字号：读本地档位（没存过就按屏幕宽度猜一个）写到 <html> 上
  initFontScale();

  // 长按退格连续删除已移到原生层（MomentsWebView 包装 InputConnection），
  // 网页层兜底（v20~v22 的 backspace.ts）证实收不到国产输入法的手势，
  // 反而会注入合成 input 事件干扰输入法，已彻底移除

  // 视频全屏改成页面内图层：原生全屏会让返回键直接退出 App、
  // 也会让长按保存的确认框浮不上来
  uninstallVideoFs = installVideoFullscreen();

  // 沉浸式状态栏：把当前主题同步给原生（决定图标深浅），
  // 顺便把状态栏高度写进 --mm-safe-top，免得固定顶栏被时钟压住
  uninstallStatusBar = installStatusBar();

  // 同一时刻只允许一路声音：播音乐时开视频，音乐自动停（反之亦然）
  uninstallSingleAudio = installSingleAudio();

  // 提示条：成功/普通信息 1 秒收回（用户要求），报错、警告停 4 秒
  installToastDurations();

  // 返回：弹层 > 上一页 > 首页双击退出。
  // 原生 onBackPressed 只会问 window.__mmHandleBack，逻辑全在这里。
  uninstallBackNav = installBackNavigation(useRouter());
  // v35：target=_blank 的链接在 WebView 里点了没反应（Capacitor 没实现新窗口），
  // 统一拦下来用系统浏览器打开 —— 友链、朋友圈外链都靠这个
  installExternalLinkHandler();
  // 原生 onPause 要靠它判断「有没有东西在响」——
  // 以前的 DOM 查询找不到 APlayer 游离的 audio，会在后台把音乐掐掉。
  (window as any).__mmIsPlayingMedia = () => (isAnyMediaPlaying() ? "1" : "0");
  // v32：原生 onPause 里唯一还能做的事——让页面在后台把该响的重新拉起来。
  // （Activity 生命周期必须同步走完，不能再靠"跳过 onPause"保活，那样会闪退）
  (window as any).__mmKeepPlaying = () => keepPlayingInBackground();

  // App 冷启动 / 页面刷新后原生层的后台播放标志会归零。
  // v28 起后台播放固定开启（设置页只留说明文字，没有开关），这里无条件推 true。
  setBackgroundPlay(true);

  if (typeof document !== "undefined") {
    document.addEventListener("dblclick", onDblClick, true);
    document.addEventListener("touchend", onTouchEnd, { passive: true });
  }
});
onBeforeUnmount(() => {
  if (typeof window !== "undefined") {
    window.removeEventListener("resize", syncViewport);
    window.clearTimeout(measureT1);
    window.clearTimeout(measureT2);
  }
  uninstallVideoFs?.();
  uninstallVideoFs = null;
  uninstallStatusBar?.();
  uninstallStatusBar = null;
  uninstallSingleAudio?.();
  uninstallSingleAudio = null;
  uninstallBackNav?.();
  uninstallBackNav = null;
  if (typeof document !== "undefined") {
    document.removeEventListener("dblclick", onDblClick, true);
    document.removeEventListener("touchend", onTouchEnd);
  }
});

const toastPosition = computed<any>(() => (isMobile.value ? "bottom-center" : "top-center"));
/**
 * 底部提示条要抬到底部 Tab 栏**上面**。
 *
 * 以前是写死的 `100px + safe`：56(Tab) + 22(凸起的加号) + 22(余量)。
 * 这个数在「三大金刚键」机型上不够 —— 底部还压着一条约 48dp 的系统导航栏，
 * 而 WebView 是 edge-to-edge 的，`--mm-safe-bottom` 一到某些时机还没写进来，
 * 提示条就直接盖在「友链 / 加号 / 日历 / 我的」上。
 *
 * 现在改成量真实 DOM（utils/bottombar.ts）：Tab 栏顶边 + 凸起按钮的最高点，
 * 再加 14px 空隙。量不到（没有 Tab 栏 / 还没渲染）时退回原来的估值。
 */
const toastOffset = computed(() => {
  if (!isMobile.value) return "24px";
  const measured = tabBarInset.value;
  return measured > 0 ? `${measured + 14}px` : "calc(100px + var(--mm-safe-bottom, 0px))";
});
</script>

<style>
div.grecaptcha-badge {
  display: none !important;
}

/* 提示条容器不吃点击：即使位置算错，也不会把底下的按钮挡住 */
[data-sonner-toaster] {
  pointer-events: none !important;
}
[data-sonner-toast] {
  pointer-events: auto;
}
</style>
