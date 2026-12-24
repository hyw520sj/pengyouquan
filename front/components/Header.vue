<template>
  <div
    v-if="$route.path !== '/new' && $route.path.indexOf('/edit/') < 0"
    class="header relative mb-3"
  >
    <div
      v-if="$route.path !== '/' && $route.path.indexOf('/memo/') < 0"
      :class="{ 'bg-[#4c4c4c]/80 z-10': y > 100 }"
      class="flex fixed justify-between items-center p-4 w-full md:w-[567px] text-white top-0"
    >
      <NuxtLink class="flex items-center" title="返回主页">
        <UIcon
          @click="navigateTo('/')"
          name="i-carbon-chevron-left"
          class="w-5 h-5 cursor-pointer mr-4"
        />
        <span v-if="$route.path === '/user/calendar'">日历检索</span>
        <span v-else-if="$route.path === '/sys/settings'">系统设置</span>
        <span v-else-if="$route.path === '/user/settings'">用户中心</span>
        <span v-else-if="$route.path.indexOf('/tags/') >= 0">
          {{ route.params.tag || "话题专栏" }}
        </span>
        <span v-else-if="$route.path === '/friend'">友情链接</span>
        <span v-else>
          <span v-if="!global.userinfo.token && $route.path === '/user/login'">
            登录
          </span>
          <span
            v-else-if="!global.userinfo.token && $route.path === '/user/reg'"
          >
            注册
          </span>
          <span v-else>{{ displayName }} 的空间</span>
        </span>
      </NuxtLink>
      <!--
        右侧操作区。整体包一层，保证「返回 ←  ...  操作」始终是两端对齐的两块；
        直接往顶栏里塞第三个元素会把铃铛挤到中间去。
      -->
      <div class="flex items-center gap-4">
        <!-- 移动端顶栏：铃铛只在手机上出现，桌面端用右侧浮栏里那颗，避免同时出现两个 -->
        <span class="sm:hidden inline-flex items-center">
          <NotificationBell />
        </span>
        <NuxtLink
          v-if="$route.path === '/user/settings' && global.userinfo.token"
          class="hidden sm:flex"
          title="登出"
          @click="logout"
        >
          <UIcon name="i-carbon-logout" class="w-5 h-5 cursor-pointer" />
        </NuxtLink>
        <!--
          v35：友链页的「添加」按钮。
          以前是一颗裸的白色 i-carbon-add 图标 —— 顶栏文字是白色、背景是封面照片，
          图一换成亮色就彻底看不见，用户反馈就是"加号消失了，找不到"。
          现在改成带白色底的小药丸按钮，任何封面上都有对比度。
        -->
        <button
          v-if="$route.path === '/friend' && isAdmin"
          type="button"
          class="flex items-center gap-1 rounded-full bg-white/92 px-2.5 py-1
                 text-[12px] font-medium text-gray-800 shadow-sm
                 active:bg-white"
          title="添加友情链接"
          @click="emit('add-friend')"
        >
          <UIcon name="i-carbon-add" class="w-3.5 h-3.5" />
          添加
        </button>
      </div>
    </div>

    <div
      class="dark:bg-neutral-800 hidden sm:flex sm:absolute sm:-right-10 sm:rounded sm:p-2 sm:flex-col sm:w-fit justify-end shadow w-full flex-row top-0 p-1 flex gap-2 bg-white"
    >
      <!-- 桌面端通知铃铛：放在浮栏最上面，和下面一排功能图标同一列 -->
      <span class="flex justify-center text-[#9fc84a]">
        <NotificationBell />
      </span>

      <svg
        v-if="mode.value === 'light'"
        class="lucide lucide-moon-star-icon cursor-pointer"
        @click="toggleMode"
        xmlns="http://www.w3.org/2000/svg"
        width="20"
        height="20"
        viewBox="0 0 24 24"
        fill="none"
        stroke="#FDE047"
        stroke-width="2"
        stroke-linecap="round"
        stroke-linejoin="round"
      >
        <path d="M12 3a6 6 0 0 0 9 9 9 9 0 1 1-9-9"></path>
        <path d="M20 3v4"></path>
        <path d="M22 5h-4"></path>
      </svg>

      <svg
        v-else
        class="lucide lucide-sun-icon cursor-pointer"
        @click="toggleMode"
        xmlns="http://www.w3.org/2000/svg"
        width="20"
        height="20"
        viewBox="0 0 24 24"
        fill="none"
        stroke="#FDE047"
        stroke-width="2"
        stroke-linecap="round"
        stroke-linejoin="round"
      >
        <circle cx="12" cy="12" r="4"></circle>
        <path d="M12 2v2"></path>
        <path d="M12 20v2"></path>
        <path d="m4.93 4.93 1.41 1.41"></path>
        <path d="m17.66 17.66 1.41 1.41"></path>
        <path d="M2 12h2"></path>
        <path d="M20 12h2"></path>
        <path d="m6.34 17.66-1.41 1.41"></path>
        <path d="m19.07 4.93-1.41 1.41"></path>
      </svg>

      <NuxtLink v-if="global.userinfo.token" to="/new" title="发表">
        <UIcon
          name="i-carbon-camera"
          class="text-[#9fc84a] w-5 h-5 cursor-pointer"
        />
      </NuxtLink>
      <NuxtLink
        v-if="$route.path !== '/user/calendar' && global.userinfo.token"
        to="/user/calendar"
        title="日历检索"
      >
        <UIcon
          name="i-jam-search-folder"
          class="text-[#9fc84a] w-5 h-5 cursor-pointer"
        />
      </NuxtLink>
      <NuxtLink v-if="$route.path === '/'" to="/friend" title="友情链接">
        <UIcon
          name="i-carbon-friendship"
          class="text-[#9fc84a] w-5 h-5 cursor-pointer"
        />
      </NuxtLink>
      <NuxtLink
        v-if="$route.path !== '/sys/settings' && isAdmin"
        to="/sys/settings"
        title="系统设置"
      >
        <UIcon
          name="i-carbon-settings"
          class="text-[#9fc84a] w-5 h-5 cursor-pointer"
        />
      </NuxtLink>
      <NuxtLink
        v-if="$route.path !== '/sys/users' && isAdmin"
        to="/sys/users"
        title="用户管理"
      >
        <UIcon
          name="i-carbon-user-multiple"
          class="text-[#9fc84a] w-5 h-5 cursor-pointer"
        />
      </NuxtLink>
      <NuxtLink
        v-if="$route.path !== '/user/settings' && global.userinfo.token"
        to="/user/settings"
        title="用户中心"
      >
        <UIcon
          name="i-carbon-user-avatar"
          class="text-[#9fc84a] w-5 h-5 cursor-pointer"
        />
      </NuxtLink>
      <NuxtLink v-if="!global.userinfo.token" to="/user/login" title="登录">
        <UIcon
          name="i-carbon-login"
          class="text-[#9fc84a] w-5 h-5 cursor-pointer"
        />
      </NuxtLink>
    </div>

    <!--
      v36 布局（按用户要求，与微信相反）：
        微信是「头像 + 昵称都塞在封面图里面」；
        我们要的是「头像跨在封面下沿，昵称/心情与头像同一水平高度、并在其右侧」。

      做法不能再把头像 absolute 挂在封面上（那样下面那行是独立的一块，
      文字会被推到行底、掉到头像下面 —— 就是 v35 被反馈的问题）。
      现在把头像放进信息行当普通 flex 子项，整行用 -mt-6 上提 24px：

        ┌───────────────封面图───────────────┐
        │                                    │
        │  ┌──────┐  ← 头像上 24px 在封面里    │
        └──│      │──────────────────────────┘
           │      │  昵称         ← items-center
           └──────┘  心情状态        两者的垂直中线都等于头像中线
      ↑ 头像下 52px 落在内容区

      行高由头像撑起（76px），items-center 保证文字中线 = 头像中线，
      所以不管有没有心情状态，昵称始终和头像在同一水平高度上。
    -->
    <div class="relative">
      <img class="header-img w-full" :src="assetUrl(props.user.coverUrl)" alt="" />
      <!-- 只在最底部压一点点暗，让白色头像描边在亮图上也能看清 -->
      <div
        class="pointer-events-none absolute inset-x-0 bottom-0 h-20
               bg-gradient-to-t from-black/40 to-transparent"
      ></div>
    </div>

    <!--
      昵称 / 心情：与头像同一行。

      ⚠️ 这一行必须是 relative（定位元素）。
      上面封面那层是 `relative`，按 CSS 绘制顺序，定位元素会盖在
      "普通静态块"之上。如果这行是静态的，就算 -mt-6 把它提到了封面里，
      头像压在封面上的那 24px 也会被封面盖住 —— 看起来就像头像整块
      掉到了封面下方。加上 relative 后 DOM 靠后的它才会画在封面之上。

      文字块的对齐方式（v37，按用户要求）：
        不是"文字整体居中于头像正中"，而是「文字块顶边贴住头像中线，
        整体落在头像下半区」—— 也就是名字的顶边正好压在头像的垂直中线上，
        心情状态自然接在名字下面，整块与头像中线对齐。
        头像 76px，所以中线在 38px 处：行用 items-start + 文字 mt-[38px]。

      v38：整块做水平镜像（用户要求「沿垂直方向镜像翻转」）：
        头像从最左挪到最右，昵称/心情跟着挪到它左边并改成右对齐。
        实现就是 flex-row-reverse + 文字 text-right，
        DOM 顺序和垂直对齐（mt-[38px]）都不用动。
    -->
    <div class="relative flex flex-row-reverse items-start gap-3 pl-4 pr-4 -mt-6 pb-2">
      <img
        :src="assetUrl(props.user.avatarUrl)"
        class="avatar w-[76px] h-[76px] shrink-0 rounded-xl
               ring-2 ring-white dark:ring-neutral-800 shadow-lg object-cover
               bg-white dark:bg-neutral-700"
      />
      <!-- mt-[38px] = 头像高度的一半，让文字块顶边与头像中线重合 -->
      <div class="min-w-0 flex-1 leading-tight mt-[38px] text-right">
        <div class="username text-[17px] font-bold truncate text-gray-800 dark:text-neutral-100">
          {{ displayName }}
        </div>
        <div
          v-if="props.user.slogan"
          class="slogon mt-0.5 text-xs truncate text-gray-500 dark:text-neutral-400"
        >
          {{ props.user.slogan }}
        </div>
      </div>
    </div>
  </div>
</template>
<script setup lang="ts">
import { assetUrl } from "~/utils";
import { toast } from "vue-sonner";
import type { UserVO } from "~/types";
import { useGlobalState } from "~/store";
import NotificationBell from "~/components/NotificationBell.vue";

const global = useGlobalState();
const route = useRoute();

const props = defineProps<{ user: UserVO }>();
const emit = defineEmits<{ (e: "add-friend"): void }>();

/*
 * v34：注册用户不一定填了昵称，后端以前直接返回空串，
 * 于是「进入 TA 的朋友圈」时大头像旁边是一片空白。
 * 昵称 → 用户名 → 兜底文案，三级回落。
 */
const displayName = computed(() => {
  const n = (props.user?.nickname || "").trim();
  if (n) return n;
  const u = ((props.user as any)?.username || "").trim();
  if (u) return u;
  return "未命名";
});

const mode = useColorMode();
const { y } = useWindowScroll();

// id=1 作为兼底，兼容 role 尚未初始化的历史账号
const isAdmin = computed(
  () =>
    global.value.userinfo?.id === 1 || global.value.userinfo?.role === "admin"
);

const logout = async () => {
  global.value.userinfo = {};
  await navigateTo("/");
};

const toggleMode = () => {
  if (mode.preference === "system") {
    mode.preference = "dark";
  } else if (mode.preference === "dark") {
    mode.preference = "light";
  } else {
    mode.preference = "system";
    toast.success("显示模式将跟随系统设置");
  }
};
</script>

<style scoped></style>
