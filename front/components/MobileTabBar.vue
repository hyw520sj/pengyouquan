<template>
  <!--
    移动端底部 Tab 栏。
    桌面端（>=768px）完全隐藏，沿用原来的侧边/浮动布局。
    中间那颗凸起的是「发表」，做成原生 App 的手感。
  -->
  <!--
    v38：底部 padding 读 --mm-safe-bottom（App 里是原生实测的导航栏高度）。
    三大金刚键机型上这条 padding 会把整条 Tab 栏顶到系统栏上方，
    手势条机型只顶一条细边，浏览器里是 0，三者都不会再和系统键重叠。
  -->
  <nav
    v-if="visible"
    class="mtb"
    :style="{ paddingBottom: 'var(--mm-safe-bottom, env(safe-area-inset-bottom, 0px))' }"
  >
    <div class="mtb-row">
      <NuxtLink to="/" class="mtb-item" :class="{ on: route.path === '/' }">
        <UIcon name="i-carbon-home" class="mtb-icon" />
        <span class="mtb-text">首页</span>
      </NuxtLink>

      <NuxtLink
        v-if="loggedIn"
        to="/friend"
        class="mtb-item"
        :class="{ on: route.path === '/friend' }"
      >
        <UIcon name="i-carbon-friendship" class="mtb-icon" />
        <span class="mtb-text">友链</span>
      </NuxtLink>
      <span v-else class="mtb-item mtb-empty" />

      <div class="mtb-publish">
        <NuxtLink
          v-if="canWrite && route.path !== '/new'"
          to="/new"
          class="mtb-publish-btn"
          aria-label="发表朋友圈"
        >
          <UIcon name="i-carbon-add" class="w-7 h-7" />
        </NuxtLink>
        <span v-else class="mtb-publish-btn mtb-publish-btn-off">
          <UIcon name="i-carbon-add" class="w-7 h-7" />
        </span>
      </div>

      <NuxtLink
        v-if="loggedIn"
        to="/user/calendar"
        class="mtb-item"
        :class="{ on: route.path.startsWith('/user/calendar') }"
      >
        <UIcon name="i-carbon-calendar" class="mtb-icon" />
        <span class="mtb-text">日历</span>
      </NuxtLink>
      <span v-else class="mtb-item mtb-empty" />

      <NuxtLink
        :to="loggedIn ? '/user/settings' : '/user/login'"
        class="mtb-item"
        :class="{ on: route.path === (loggedIn ? '/user/settings' : '/user/login') }"
      >
        <UIcon :name="loggedIn ? 'i-carbon-user-avatar' : 'i-carbon-login'" class="mtb-icon" />
        <span class="mtb-text">{{ loggedIn ? '我的' : '登录' }}</span>
      </NuxtLink>
    </div>
  </nav>
</template>

<script setup lang="ts">
import { useGlobalState } from "~/store";

const route = useRoute();
const global = useGlobalState();

const loggedIn = computed(() => !!global.value.userinfo?.token);
const canWrite = computed(
  () => loggedIn.value && global.value.userinfo?.role !== "readonly",
);

// 登录/注册页不需要底部导航：那两个页面本身就是全屏表单，
// 左下角的「首页」和右下角的「登录」只会让人分心（还容易点错）。
const visible = computed(
  () => !["/user/login", "/user/reg"].includes(route.path),
);
</script>

<style scoped>
.mtb {
  display: none;
}

@media (max-width: 767px) {
  .mtb {
    display: block;
    position: fixed;
    left: 0;
    right: 0;
    bottom: 0;
    z-index: 50;
    background: rgba(255, 255, 255, 0.94);
    backdrop-filter: blur(14px);
    -webkit-backdrop-filter: blur(14px);
    border-top: 1px solid rgba(0, 0, 0, 0.07);
  }

  html.dark .mtb {
    background: rgba(23, 23, 23, 0.94);
    border-top-color: rgba(255, 255, 255, 0.08);
  }

  .mtb-row {
    display: grid;
    grid-template-columns: repeat(5, 1fr);
    align-items: center;
    height: 56px;
  }

  .mtb-item {
    display: flex;
    flex-direction: column;
    align-items: center;
    justify-content: center;
    gap: 2px;
    height: 100%;
    color: #9ca3af;
    text-decoration: none;
    transition: color 0.15s ease, transform 0.1s ease;
    -webkit-tap-highlight-color: transparent;
  }

  .mtb-item:active {
    transform: scale(0.92);
  }

  .mtb-item.on {
    color: #7cb342;
  }

  html.dark .mtb-item.on {
    color: #9fc84a;
  }

  .mtb-icon {
    width: 22px;
    height: 22px;
  }

  .mtb-text {
    font-size: 10px;
    line-height: 1;
    letter-spacing: 0.02em;
  }

  /* 中间凸起的发布按钮 */
  .mtb-publish {
    display: flex;
    justify-content: center;
  }

  .mtb-publish-btn {
    display: flex;
    align-items: center;
    justify-content: center;
    width: 50px;
    height: 50px;
    margin-top: -22px;
    border-radius: 50%;
    color: #fff;
    background: linear-gradient(135deg, #9fc84a, #7cb342);
    box-shadow: 0 6px 16px rgba(124, 179, 66, 0.45);
    transition: transform 0.12s ease;
    -webkit-tap-highlight-color: transparent;
  }

  .mtb-publish-btn:active {
    transform: scale(0.9);
  }

  .mtb-publish-btn-off {
    background: #d1d5db;
    box-shadow: none;
  }

  .mtb-empty {
    pointer-events: none;
  }
}
</style>
