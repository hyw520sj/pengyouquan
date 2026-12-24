<template>
  <!--
    通知铃铛。
    只负责"显示未读数 + 开面板"，数据轮询和面板渲染都在 NotificationPanel.vue。
    variant:
      float —— 移动端首页/详情页的右上角悬浮球（页面本身没有顶部条可用）
      icon  —— 嵌进桌面右侧浮栏、移动端顶部条
  -->
  <button
    v-if="loggedIn"
    type="button"
    class="nb"
    :class="[`nb-${variant}`, { 'nb-away': away }]"
    :aria-label="unread > 0 ? `通知，${unread} 条未读` : '通知'"
    title="通知"
    @click.stop="toggle"
    data-np-anchor
  >
    <svg
      class="nb-svg"
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      stroke-width="1.8"
      stroke-linecap="round"
      stroke-linejoin="round"
      aria-hidden="true"
    >
      <path d="M18 8a6 6 0 0 0-12 0c0 7-3 9-3 9h18s-3-2-3-9" />
      <path d="M13.73 21a2 2 0 0 1-3.46 0" />
    </svg>

    <!-- 未读角标：>99 显示 99+，避免把铃铛整个盖住 -->
    <span v-if="unread > 0" class="nb-badge">{{
      unread > 99 ? "99+" : unread
    }}</span>
    <!-- 有未读时的呼吸圈，起"闪烁"提示作用 -->
    <span v-if="unread > 0" class="nb-ring" aria-hidden="true" />
  </button>
</template>

<script setup lang="ts">
import { useGlobalState, useNotificationState } from "~/store";

withDefaults(
  defineProps<{
    variant?: "float" | "icon";
  }>(),
  { variant: "icon" },
);

const global = useGlobalState();
const { unread, open } = useNotificationState();
const { y } = useWindowScroll();

const loggedIn = computed(() => !!global.value.userinfo?.token);

/**
 * 悬浮铃铛在页面往下滚之后自动淡出。
 *
 * 原因：它是 fixed 定位，永远待在屏幕右上角；而朋友圈卡片的「⋯」菜单
 * 也正好在右侧，滚动时卡片会从铃铛底下经过，点删除经常点到铃铛上。
 * 页面顶部那块是封面图，没有任何可点元素，所以只在顶部显示最安全。
 * 需要看通知时往上滑一下就回来了。
 */
const away = computed(() => y.value > 120);

const toggle = () => {
  open.value = !open.value;
};
</script>

<style scoped>
.nb {
  position: relative;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  padding: 0;
  border: 0;
  background: transparent;
  color: inherit;
  cursor: pointer;
  -webkit-tap-highlight-color: transparent;
}

.nb-svg {
  display: block;
  width: 20px;
  height: 20px;
}

.nb-badge {
  position: absolute;
  top: -5px;
  right: -7px;
  min-width: 15px;
  height: 15px;
  padding: 0 4px;
  border-radius: 999px;
  background: #f43f5e;
  color: #fff;
  font-size: 9px;
  font-weight: 600;
  line-height: 15px;
  text-align: center;
  font-variant-numeric: tabular-nums;
}

.nb-ring {
  position: absolute;
  inset: -6px;
  border-radius: 999px;
  border: 2px solid rgba(244, 63, 94, 0.55);
  animation: nb-ping 1.9s ease-out infinite;
  pointer-events: none;
}

@keyframes nb-ping {
  0% {
    transform: scale(0.65);
    opacity: 0.9;
  }
  70% {
    transform: scale(1.3);
    opacity: 0;
  }
  100% {
    transform: scale(1.3);
    opacity: 0;
  }
}

@media (prefers-reduced-motion: reduce) {
  .nb-ring {
    animation: none;
    opacity: 0.35;
  }
}

/* 嵌进已有工具栏时不需要额外背景，只把图标对齐即可 */
.nb-icon {
  width: 20px;
  height: 20px;
}

/* 悬浮球：只在移动端出现，浮在封面上，所以自带一层毛玻璃底 */
.nb-float {
  display: none;
}

@media (max-width: 767px) {
  .nb-float {
    position: fixed;
    /* App 沉浸式状态栏：WebView 里 env(safe-area-inset-top) 恒为 0，
       铃铛会被时钟/电量图标压住。原生把状态栏高度(dp)写进 --mm-safe-top，
       浏览器里该变量不存在，退回 env()。 */
    top: calc(10px + var(--mm-safe-top, env(safe-area-inset-top, 0px)));
    right: 12px;
    z-index: 55;
    display: inline-flex;
    width: 38px;
    height: 38px;
    border-radius: 999px;
    background: rgba(255, 255, 255, 0.82);
    color: #374151;
    backdrop-filter: blur(10px);
    -webkit-backdrop-filter: blur(10px);
    box-shadow: 0 2px 10px rgba(0, 0, 0, 0.14);
    transition: opacity 0.2s ease, transform 0.2s ease;
  }

  .nb-float.nb-away {
    opacity: 0;
    transform: translateY(-8px);
    pointer-events: none;
  }

  html.dark .nb-float {
    background: rgba(38, 38, 38, 0.82);
    color: #e5e7eb;
  }

  .nb-float .nb-badge {
    top: -2px;
    right: -2px;
    box-shadow: 0 0 0 1.5px rgba(255, 255, 255, 0.95);
  }

  html.dark .nb-float .nb-badge {
    box-shadow: 0 0 0 1.5px rgba(23, 23, 23, 0.95);
  }
}
</style>
