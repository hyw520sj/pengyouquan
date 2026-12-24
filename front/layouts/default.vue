<template>
  <!--
    页面外壳。
    桌面端：居中 567px 的窄栏 + 阴影，保持原样式。
    移动端：全宽、无阴影、底部留出 Tab 栏和安全区的高度。
  -->
  <!--
    v38：底部留白 = Tab 栏 64px + --mm-safe-bottom（原生导航栏高度）。
    三大金刚键机型这一条会变成 64+48，页面整体上抬，最后一条朋友圈不会被系统键压住。
  -->
  <div
    class="app-shell h-full dark:bg-neutral-900"
    :class="'pb-[calc(64px+var(--mm-safe-bottom,0px))] md:pb-0'"
  >
    <slot />
    <Footer />
  </div>

  <!-- 桌面端回到顶部 -->
  <div
    title="到顶部"
    v-if="y > 200"
    @click="y = 0"
    class="hidden md:block bottom-[20%] right-[10%] lg:right-[15%] xl:right-[20%] 2xl:right-[28%] fixed flex items-center justify-center cursor-pointer"
  >
    <UIcon
      name="i-lets-icons-expand-top-stop"
      class="w-10 h-10 text-gray-500"
    ></UIcon>
  </div>

  <!-- 移动端底部 Tab 栏（组件内部用媒体查询控制显示） -->
  <MobileTabBar />

  <!--
    通知：面板全局只挂一次（未读数轮询在它内部），
    悬浮铃铛只出现在「没有顶部工具条」的页面上——
    首页和朋友圈详情页本身没有顶栏，只能在右上角浮一个；
    其余页面的顶栏里已经有铃铛（见 Header.vue），重复挂会出两个铃铛。
  -->
  <NotificationPanel />
  <NotificationBell v-if="showFloatBell" variant="float" />

  <!-- 连接不稳 / 连不上时的提示条：只在 degraded、offline 时露头 -->
  <ConnBanner />
</template>

<script lang="ts" setup>
import type { SysConfigVO, UserVO } from "~/types";
import { useGlobalState } from "~/store";
import MobileTabBar from "~/components/MobileTabBar.vue";
import NotificationBell from "~/components/NotificationBell.vue";
import NotificationPanel from "~/components/NotificationPanel.vue";
import ConnBanner from "~/components/ConnBanner.vue";
import { connSwitchEvent } from "~/utils/conn";
import { memoReloadEvent } from "~/event";

const route = useRoute();

// 与 Header.vue / Memo.vue 里「顶部条是否显示」的判断保持一致：
// 只有首页完全没有顶部工具条，才需要那个悬浮铃铛。
// 朋友圈详情页有自己的顶栏（返回 + ⋮ 菜单），铃铛放进那条栏里，
// 否则固定定位的悬浮球会正好盖住右上角的删除菜单。
const showFloatBell = computed(() => route.path === "/");

const global = useGlobalState();
const open = useState<boolean>("sidebarOpen", () => false);
const currentUser = useState<UserVO>("userinfo");
const sysConfig = useState<SysConfigVO>("sysConfig");

// 系统配置是公开接口，必须独立获取且无条件赋值：
// 登录页要靠 sysConfig.enableRegister 决定是否显示「去注册」按钮。
//
// 关键：这个 await 在 layout setup 最外层，**一旦抛异常整个布局就挂**（白屏）。
// 断网启动时必然抛，所以必须兜：先读缓存 → 再请求 → 请求失败就沿用缓存。
// 三条都没数据时才用一个最小可用的默认值顶着，保证页面能渲染出来。
const SYS_CONFIG_CACHE = "sysConfig";
const fallbackSysConfig = {
  title: "朋友圈",
  favicon: "/favicon.png",
  enableRegister: false,
  enableComment: true,
  maxCommentLength: 300,
  memoMaxHeight: 300,
  commentOrder: "desc",
  timeFormat: "time",
  enableS3: false,
  enableAutoLoadNextPage: false,
  enableGoogleRecaptcha: false,
} as unknown as SysConfigVO;

// 统一出口：兜底之后这里一定是对象，下面的 useHead 直接取字段，不用到处判空
let sysConfigVO: SysConfigVO = fallbackSysConfig;
// ① 缓存兜底：断网启动时至少样式和标题是对的
const cachedConfig = await peekCache<SysConfigVO>(SYS_CONFIG_CACHE);
if (cachedConfig) sysConfig.value = cachedConfig;

try {
  const fresh = await useMyFetch<SysConfigVO>("/sysConfig/get");
  sysConfigVO = fresh;
  sysConfig.value = fresh;
  void writeCache(SYS_CONFIG_CACHE, fresh);
} catch {
  sysConfigVO = cachedConfig || fallbackSysConfig;
  sysConfig.value = sysConfigVO;
}

// 当前用户资料：未登录时接口返回管理员的公开资料（无 email），仅用于渲染页头封面。
// 加 try/catch 兜底，避免该请求任何异常导致布局渲染中断、整页空白的级联问题。
const PROFILE_CACHE = "user:profile";
let currentProfile: UserVO | null = null;
try {
  currentProfile = await useMyFetch<UserVO>("/user/profile");
  if (currentProfile) void writeCache(PROFILE_CACHE, currentProfile);
} catch {
  currentProfile = (await peekCache<UserVO>(PROFILE_CACHE)) || null;
}
if (currentProfile) {
  currentUser.value = currentProfile;
  // 把服务端的最新角色写回本地登录信息：
  // 1) 老会话的 localStorage 里没有 role 字段，这一步可以补上，无需重新登录
  // 2) 管理员在后台改过角色后，前端也能及时生效
  if (currentProfile.role) {
    global.value.userinfo = { ...global.value.userinfo, role: currentProfile.role };
  }
}
const { y } = useWindowScroll();
useHead({
  title: sysConfigVO.title,
  link: [
    {
      rel: "shortcut icon",
      type: "image/png",
      href: sysConfigVO.favicon || "/favicon.png",
    },
    {
      rel: "apple-touch-icon-precomposed",
      href: sysConfigVO.favicon || "/favicon.png",
    },
    {
      rel: "alternate",
      type: "application/rss+xml",
      title: "我的 RSS 订阅",
      href: sysConfigVO.rss || `/rss`,
    },
  ],
  style: [
    {
      innerHTML: sysConfigVO.css || "",
    },
  ],
  script: [
    {
      type: "text/javascript",
      innerHTML: sysConfigVO.js || "",
    },
  ],
});

if (sysConfigVO.enableGoogleRecaptcha) {
  useHead({
    script: [
      {
        type: "text/javascript",
        src: `https://recaptcha.net/recaptcha/api.js?render=${sysConfigVO.googleSiteKey}`,
      },
    ],
  });
}

/**
 * 自动切到另一条线路之后：不 reload 页面，只让列表重新拉一次。
 * 这就是「后台自动连接」和「无感切换」的落点——
 * 以前是 window.location.reload()，用户看到的就是"又重连了一次"。
 */
const offSwitch = connSwitchEvent.on(() => {
  memoReloadEvent.emit("conn-switched");
});
onBeforeUnmount(() => offSwitch());
</script>

<style scoped>
/* 桌面端保持原来的窄栏 + 阴影；移动端全宽铺满，交给底部 Tab 栏 */
.app-shell {
  width: 100%;
  margin: 0 auto;
}

@media (min-width: 768px) {
  .app-shell {
    width: 567px;
    box-shadow: 0 25px 50px -12px rgba(0, 0, 0, 0.25);
  }
}
</style>
