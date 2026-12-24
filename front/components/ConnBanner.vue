<template>
  <!--
    连接提示条。
    只在「连接不稳」或「彻底连不上」时出现，正常情况完全不占位。
    位置：手机贴底部（Tab 栏上方），桌面贴顶部——和 Toaster 的取舍一致，
    避免挡住编辑器的操作按钮。
  -->
  <Transition name="conn-slide">
    <div v-if="visible" class="conn-bar" :class="[barClass, isMobile ? 'is-bottom' : 'is-top']">
      <UIcon :name="icon" class="conn-icon" />

      <div class="conn-text">
        <p class="conn-title">{{ title }}</p>
        <p class="conn-sub">{{ subtitle }}</p>
      </div>

      <button class="conn-btn" :disabled="retrying" @click="retry">
        {{ retrying ? "重试中…" : "重试" }}
      </button>
    </div>
  </Transition>
</template>

<script setup lang="ts">
import { connState, retryNow } from "~/utils/conn";
import { isCellularNetwork } from "~/utils/mirror";

const retrying = ref(false);
const isMobile = ref(false);

const syncViewport = () => {
  if (typeof window === "undefined") return;
  isMobile.value = window.innerWidth < 768;
};

onMounted(() => {
  syncViewport();
  window.addEventListener("resize", syncViewport, { passive: true });
});
onBeforeUnmount(() => {
  if (typeof window !== "undefined") {
    window.removeEventListener("resize", syncViewport);
  }
});

/**
 * 只在 degraded / offline 时露头：
 *   · ok      → 不显示（绝大多数时候）
 *   · probing → 不显示。后台探测是静默的，弹一下又收回去反而像卡顿
 *   · degraded→ 黄色，"正在自动切换线路"，不用用户动手
 *   · offline → 红色，给可执行动作：切 WiFi / 开移动数据
 */
const visible = computed(
  () => connState.value === "degraded" || connState.value === "offline",
);

const barClass = computed(() =>
  connState.value === "offline" ? "is-offline" : "is-degraded",
);

const icon = computed(() =>
  connState.value === "offline"
    ? "i-carbon-wifi-off"
    : "i-carbon-network-4",
);

const title = computed(() =>
  connState.value === "offline" ? "连不上服务器" : "网络不太稳定",
);

/**
 * 离线文案要说人话：
 * 光说"失败了"没用，得告诉用户现在能做什么。
 * 而且必须**每条线路都试满各自的重试次数**才走到这里 ——
 * 中途的失败在上层已经被吃掉（换线路 / 退避重试），不打扰用户。
 */
const subtitle = computed(() => {
  if (connState.value !== "offline") {
    return "正在自动切换备用线路，可以继续浏览缓存内容";
  }
  if (isCellularNetwork()) {
    return "内网、IPv6、FRP 都没响应。请关掉 App 重新打开，或切到 WiFi 再试";
  }
  return "内网、局域网、IPv6、FRP 都没响应。请关掉 App 重新打开，或切到移动数据再试";
});

const retry = async () => {
  if (retrying.value) return;
  retrying.value = true;
  try {
    await retryNow();
  } finally {
    retrying.value = false;
  }
};
</script>

<style scoped>
.conn-bar {
  position: fixed;
  left: 8px;
  right: 8px;
  z-index: 60;
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 10px 12px;
  border-radius: 14px;
  box-shadow: 0 8px 24px rgba(0, 0, 0, 0.12);
  backdrop-filter: blur(8px);
}

/*
  手机贴底部，让开 Tab 栏 + 安全区。
  高度来自 utils/bottombar.ts 的实测值（Tab 栏顶边 + 凸起的「+」按钮），
  不再靠 `100px + safe` 猜 —— 猜小了就压在按钮上，猜大了飘在半空。
  兜底 100px 只用于「还没量到」的那一瞬。
*/
.conn-bar.is-bottom {
  bottom: calc(var(--mm-tabbar-inset, 100px) + 14px);
}

/* 桌面贴顶部居中，宽度跟窄栏一致 */
.conn-bar.is-top {
  top: 14px;
  left: 50%;
  right: auto;
  transform: translateX(-50%);
  width: min(92vw, 520px);
}

.is-degraded {
  background: rgba(255, 251, 235, 0.96);
  border: 1px solid #fde68a;
  color: #92400e;
}

.is-offline {
  background: rgba(254, 242, 242, 0.97);
  border: 1px solid #fecaca;
  color: #991b1b;
}

.conn-icon {
  width: 20px;
  height: 20px;
  flex: 0 0 auto;
}

.conn-text {
  flex: 1 1 auto;
  min-width: 0;
}

.conn-title {
  margin: 0;
  font-size: 13px;
  font-weight: 600;
  line-height: 1.3;
}

.conn-sub {
  margin: 2px 0 0;
  font-size: 11.5px;
  line-height: 1.5;
  opacity: 0.92;
}

.conn-btn {
  flex: 0 0 auto;
  padding: 6px 12px;
  font-size: 12.5px;
  font-weight: 600;
  color: #fff;
  background: currentColor;
  border: none;
  border-radius: 10px;
  cursor: pointer;
}

/* 让按钮底色跟着状态走，文字保持白色 */
.is-degraded .conn-btn {
  background: #d97706;
}
.is-offline .conn-btn {
  background: #dc2626;
}
.conn-btn:disabled {
  opacity: 0.65;
}

.conn-slide-enter-active,
.conn-slide-leave-active {
  transition: opacity 0.22s ease, transform 0.22s ease;
}
.conn-slide-enter-from,
.conn-slide-leave-to {
  opacity: 0;
  transform: translateY(8px);
}
.conn-bar.is-top.conn-slide-enter-from,
.conn-bar.is-top.conn-slide-leave-to {
  transform: translate(-50%, -8px);
}
</style>
