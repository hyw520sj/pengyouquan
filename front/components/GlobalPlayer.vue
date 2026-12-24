<template>
  <!--
    「音乐还在播」小胶囊（v28），v33 升级成迷你播放条，v34 支持拖动。

    v34 新增：
      · 整条可拖动（pointer 事件，拖的时候不做页面滚动）
      · 松手后自动吸附到最近的左右边缘
      · 吸附后 2.6s 自动隐藏，只在边缘留一个小音符把手，点一下再出来
        —— 用户看朋友圈时不再被这条横条挡住内容
  -->
  <Transition name="mm-fade">
    <div
      v-if="hasGlobalTrack"
      ref="pillEl"
      class="mm-global-pill"
      :class="{ 'is-dragging': dragging, 'is-free': !dock }"
      :style="pillStyle"
      @pointerdown="onDown"
      @pointermove="onMove"
      @pointerup="onUp"
      @pointercancel="onUp"
      @click="onPillClick"
    >
      <div class="mm-gp-info">
        <span class="mm-gp-title">{{ title }}</span>
        <span v-if="subtitle" class="mm-gp-sub">{{ subtitle }}</span>
      </div>

      <button
        class="mm-gp-btn"
        :aria-label="iconLabel"
        @pointerdown.stop
        @click.stop="toggleGlobalPlay"
      >
        <UIcon :name="iconName" class="w-4 h-4" />
      </button>
      <button class="mm-gp-btn" aria-label="下一首" @pointerdown.stop @click.stop="onNext">
        <UIcon name="i-carbon-skip-forward" class="w-4 h-4" />
      </button>
      <!-- v40：播放列表（待播放的所有歌曲，可删） -->
      <button
        class="mm-gp-btn"
        aria-label="播放列表"
        title="播放列表"
        @pointerdown.stop
        @click.stop="toggleList"
      >
        <UIcon name="i-carbon-list" class="w-4 h-4" />
      </button>
      <button
        class="mm-gp-btn mm-gp-mode"
        :aria-label="modeLabel"
        :title="modeLabel"
        @pointerdown.stop
        @click.stop="onCycleMode"
      >
        <UIcon :name="modeIcon" class="w-4 h-4" />
      </button>
      <button
        class="mm-gp-btn"
        aria-label="关闭播放"
        @pointerdown.stop
        @click.stop="stopGlobalPlay"
      >
        <UIcon name="i-carbon-close" class="w-4 h-4" />
      </button>
    </div>
  </Transition>

  <!-- 吸附隐藏后的小把手：贴着屏幕边缘，点一下把播放条叫回来 -->
  <Transition name="mm-fade">
    <button
      v-if="hasGlobalTrack && hidden"
      class="mm-gp-handle"
      :style="handleStyle"
      aria-label="显示播放条"
      @click.stop="showPill"
    >
      <UIcon name="i-carbon-music" class="w-3.5 h-3.5" />
      <span v-if="isGlobalPlaying" class="mm-gp-eq" aria-hidden="true">
        <i /><i /><i />
      </span>
    </button>
  </Transition>

  <!--
    v40：播放列表面板。
    数据来自后端 /memo/musicList —— **只包含现存朋友圈里插的歌**，去重后按发布顺序。

    v52：这里的「本机删歌 / 恢复已删」整套去掉了。
    那套东西用一份只增不减的 localStorage 名单过滤后端结果，导致
      · 列表条数比朋友圈里真实存在的歌少（用户看到「只有 1 首」）；
      · 「恢复已删 N」里挂着一堆早就不存在的歌（用户看到「删掉的还在」）。
    现在列表和朋友圈严格一致：要拿掉哪首，就删掉那条朋友圈。
    每次打开面板都会重拉一次，所以删完朋友圈回来立刻就少一首。
  -->
  <Teleport to="body">
    <Transition name="mm-fade">
      <div v-if="listOpen" class="mm-pl-mask" @click="closeList">
        <div class="mm-pl" @click.stop>
          <div class="mm-pl-head">
            <div class="mm-pl-title">
              {{ showHidden ? "已删除" : "播放列表" }}
              <em>{{ showHidden ? hiddenItems.length : playlist.length }}</em>
            </div>
            <button
              v-if="hiddenCount"
              class="mm-pl-restore-all"
              @click="toggleHiddenView"
            >
              {{ showHidden ? "返回列表" : `恢复已删 ${hiddenCount}` }}
            </button>
            <button class="mm-pl-close" aria-label="关闭" @click="closeList">
              <UIcon name="i-carbon-close" class="w-4 h-4" />
            </button>
          </div>

          <div class="mm-pl-body">
            <template v-if="!showHidden">
              <div v-for="(t, i) in playlist" :key="t.key" class="mm-pl-swipe">
                <!-- 这一层只做滑动过程中的反馈，不接受点击：滑到阈值松手就直接删 -->
                <div class="mm-pl-del" :class="{ 'is-armed': armedKey === t.key }" aria-hidden="true">
                  {{ armedKey === t.key ? "松手删除" : "删除" }}
                </div>
                <div
                  class="mm-pl-row"
                  :class="{ 'is-playing': t.key === playingKey }"
                  :style="rowStyle(t)"
                  @click="onRowClick(t)"
                  @touchstart.passive="onTouchStart($event, t)"
                  @touchmove.passive="onTouchMove($event, t)"
                  @touchend="onTouchEnd(t)"
                  @touchcancel="onTouchCancel"
                >
                  <span class="mm-pl-idx">
                    <UIcon
                      v-if="t.key === playingKey && isGlobalPlaying"
                      name="i-carbon-volume-up"
                      class="w-3.5 h-3.5"
                    />
                    <template v-else>{{ i + 1 }}</template>
                  </span>
                  <div class="mm-pl-meta">
                    <div class="mm-pl-name">{{ nameOf(t) }}</div>
                    <div class="mm-pl-sub">{{ subOf(t) }}</div>
                  </div>
                </div>
              </div>
              <div v-if="!playlist.length" class="mm-pl-empty">
                播放列表是空的，去朋友圈发一首歌吧
              </div>
              <div v-else class="mm-pl-tip">
                不想听的那首，往左一滑就移除，不用再点确认
              </div>
            </template>

            <template v-else>
              <div v-for="t in hiddenItems" :key="t.key" class="mm-pl-row is-hidden">
                <span class="mm-pl-idx">
                  <UIcon name="i-carbon-undo" class="w-3.5 h-3.5" />
                </span>
                <div class="mm-pl-meta">
                  <div class="mm-pl-name">{{ nameOf(t) }}</div>
                  <div class="mm-pl-sub">{{ subOf(t) }}</div>
                </div>
                <button class="mm-pl-restore" @click="onRestore(t.key)">恢复</button>
              </div>
              <div v-if="!hiddenItems.length" class="mm-pl-empty">
                没有已删除的歌曲
              </div>
              <div v-else class="mm-pl-tip">
                这些是你左滑移除的，朋友圈本身还在；下次打开列表不会被加回来
              </div>
            </template>
          </div>
        </div>
      </div>
    </Transition>
  </Teleport>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from "vue";
import { toast } from "vue-sonner";
import {
  hasGlobalTrack,
  isGlobalPlaying,
  nowPlaying,
  playMode,
  playModeLabel,
  cyclePlayMode,
  playNext,
  playTrack,
  ensureQueue,
  refreshQueue,
  stopGlobalPlay,
  toggleGlobalPlay,
  // v40：播放列表
  playlist,
  hiddenItems,
  hiddenCount,
  removeFromQueue,
  restoreHidden,
  playingKey,
  trackNames,
  resolveQueueNames,
} from "~/utils/globalmedia";
import { registerBackHandler } from "~/utils/backnav";
import { memoReloadEvent } from "~/event";

// 状态直接来自全局 <audio> 的 playing/pause 事件，不用额外维护
const iconName = computed(() =>
  isGlobalPlaying.value ? "i-carbon-pause" : "i-carbon-play",
);
const iconLabel = computed(() => (isGlobalPlaying.value ? "暂停" : "继续播放"));

const title = computed(() => nowPlaying.value.name || "音乐播放中");
const subtitle = computed(() => nowPlaying.value.artist || "");

const modeIcon = computed(() =>
  playMode.value === "one"
    ? "i-carbon-repeat-one"
    : playMode.value === "random"
      ? "i-carbon-shuffle"
      : "i-carbon-repeat",
);
const modeLabel = computed(() => `播放模式：${playModeLabel()}（点击切换）`);

const onCycleMode = () => {
  const m = cyclePlayMode();
  toast.success(`已切换为${playModeLabel(m)}`);
};

const onNext = () => {
  // 下一首是异步解析地址的，点太快也没关系：后一次会覆盖前一次的 src
  void playNext();
};

/* ---------------- v40：播放列表面板 ---------------- */

const listOpen = ref(false);
let unregisterBack: (() => void) | null = null;

const serverLabel = (s: string) =>
  ({
    netease: "网易云",
    tencent: "QQ 音乐",
    kugou: "酷狗",
    kuwo: "酷我",
    baidu: "百度",
  })[s] || s || "音乐";

/** 有解析结果就显示「歌名」，没有就先占位（后台会一首首补） */
const nameOf = (t: any) => {
  const meta = trackNames.value[t.key];
  return meta?.name || `${serverLabel(t.server)}歌曲 ${String(t.id).slice(-6)}`;
};

const subOf = (t: any) => {
  const meta = trackNames.value[t.key];
  const bits = [meta?.artist, t.nickname, t.createdAt].filter(Boolean);
  return bits.join(" · ");
};

const toggleList = () => {
  if (listOpen.value) {
    listOpen.value = false;
    return;
  }
  listOpen.value = true;
  // 每次重新打开都回到主列表，别停在上次看的「已删除」页
  showHidden.value = false;
  resetGesture();
  // v52：每次打开都**强制重拉**。以前用的是内存缓存，
  // 删掉一条带歌的朋友圈后，列表里那首歌会一直挂着，直到 App 重启。
  // v54：重拉之后依然套用本机「已删」名单 —— 拉的是服务端现状，删的是本机偏好，两者不冲突。
  void ensureQueue(true).then(() => resolveQueueNames(6));
};

const closeList = () => {
  listOpen.value = false;
};

const onPick = (t: any) => {
  if (!t?.key) return;
  void playTrack(t.key);
};

/* ---------------- v55：左滑即删 ----------------
 *
 * 用户要求：不想要的那首，往左一滑就删掉，
 * 不要「先滑出删除按钮、再点一下确认」这两步。
 *
 * 判定规则：
 *   · 手指横向位移超过 DEL_TRIGGER 松手 → 直接移除，进「恢复已删」；
 *   · 没到阈值 → 弹回去，什么也不做（防止误删）；
 *   · 竖向为主的滑动一律不拦，交给列表自己滚动。
 */

/** 松手时超过这个距离就删 */
const DEL_TRIGGER = 64;
/** 滑出屏幕的动画时长 */
const LEAVE_MS = 180;
/** 小于这个位移不判定方向（手抖） */
const AXIS_LOCK = 8;
/** 滑动结束后压掉紧随其后的 click，避免顺手把这首播了 */
const CLICK_GUARD = 320;

const showHidden = ref(false);
const dragKey = ref(""); // 正在被手指拖的那一行
const dragX = ref(0);
const leavingKey = ref(""); // 已经判定删除、正在滑出屏幕的那一行
/** 位移过了阈值 —— 红色块换成「松手删除」 */
const armedKey = computed(() =>
  dragKey.value && dragX.value <= -DEL_TRIGGER ? dragKey.value : "",
);

let pendingKey = "";
let swipeX0 = 0;
let swipeY0 = 0;
let axis: "" | "x" | "y" = "";
let guardUntil = 0;

const rowStyle = (t: any) => {
  let transform = "translateX(0px)";
  if (leavingKey.value === t.key) transform = "translateX(-110%)";
  else if (dragKey.value === t.key) transform = `translateX(${Math.min(0, dragX.value)}px)`;
  return {
    transform,
    // 手指还没松的时候不能加过渡，否则跟手感全没了
    transition: dragKey.value === t.key ? "none" : `transform ${LEAVE_MS}ms ease`,
  };
};

const resetGesture = () => {
  pendingKey = "";
  dragKey.value = "";
  dragX.value = 0;
  axis = "";
};

const onTouchStart = (e: TouchEvent, t: any) => {
  if (!e.touches.length || leavingKey.value) return;
  pendingKey = t.key;
  swipeX0 = e.touches[0].clientX;
  swipeY0 = e.touches[0].clientY;
  axis = "";
  dragKey.value = "";
  dragX.value = 0;
};

const onTouchMove = (e: TouchEvent, t: any) => {
  if (pendingKey !== t.key || !e.touches.length || leavingKey.value) return;
  const dx = e.touches[0].clientX - swipeX0;
  const dy = e.touches[0].clientY - swipeY0;

  if (!axis) {
    if (Math.abs(dx) < AXIS_LOCK && Math.abs(dy) < AXIS_LOCK) return;
    // 竖向为主就别抢手势，否则列表滚不动
    axis = Math.abs(dx) > Math.abs(dy) * 1.3 ? "x" : "y";
    if (axis === "x") dragKey.value = t.key;
    else pendingKey = "";
    return;
  }
  if (axis !== "x") return;
  // 只认左滑，往右拖不动
  dragX.value = Math.min(0, dx);
};

const onTouchEnd = (t: any) => {
  if (pendingKey !== t.key) return;
  const dx = dragX.value;
  const horizontal = axis === "x";
  resetGesture();
  if (!horizontal) return;

  // 滑动之后浏览器还会补一个 click，压掉它
  if (Math.abs(dx) > 6) guardUntil = Date.now() + CLICK_GUARD;
  if (dx > -DEL_TRIGGER) return;

  // 过阈值：先滑出屏幕，动画结束再真正移除，观感上才像"甩掉"
  leavingKey.value = t.key;
  window.setTimeout(() => {
    onDelete(t.key);
    leavingKey.value = "";
  }, LEAVE_MS);
};

const onTouchCancel = () => resetGesture();

const onRowClick = (t: any) => {
  if (Date.now() < guardUntil) return;
  onPick(t);
};

const onDelete = (key: string) => {
  const t = playlist.value.find((x) => x.key === key);
  removeFromQueue(key);
  toast.success(t ? `已移除《${nameOf(t)}》` : "已从列表移除", { duration: 1800 });
};

const toggleHiddenView = () => {
  showHidden.value = !showHidden.value;
  resetGesture();
};

const onRestore = (key: string) => {
  restoreHidden(key);
  toast.success("已恢复到播放列表", { duration: 1600 });
  if (!hiddenCount.value) showHidden.value = false;
};

/* ---------------- v34：拖动 / 吸边 / 自动隐藏 ---------------- */

const MARGIN = 8;
const HIDE_DELAY = 2600;

const pillEl = ref<HTMLElement | null>(null);
const x = ref(0);
const y = ref(0);
const dock = ref<"left" | "right" | null>(null);
const hidden = ref(false);
const dragging = ref(false);

let moved = false;
let startX = 0;
let startY = 0;
let baseX = 0;
let baseY = 0;
let hideTimer: ReturnType<typeof setTimeout> | undefined;

const vw = () => (typeof window === "undefined" ? 375 : window.innerWidth);
const vh = () => (typeof window === "undefined" ? 667 : window.innerHeight);
const pillSize = () => ({
  w: pillEl.value?.offsetWidth || 200,
  h: pillEl.value?.offsetHeight || 34,
});
const clamp = (v: number, lo: number, hi: number) => Math.min(Math.max(v, lo), hi);

/** 初始位置：右下角，浮在 tab 栏之上 */
const placeInitial = () => {
  const { w, h } = pillSize();
  const safe = 0;
  x.value = vw() - w - 12;
  y.value = vh() - h - 76 - safe;
  dock.value = "right";
};

const pillStyle = computed(() => {
  const { w } = pillSize();
  // 隐藏时整条推到屏幕外，只留边缘把手（is-free 时不做隐藏）
  const tx = hidden.value && dock.value ? (dock.value === "right" ? vw() + 4 : -w - 4) : x.value;
  return {
    transform: `translate3d(${tx}px, ${y.value}px, 0)`,
    opacity: hidden.value ? 0 : 1,
    pointerEvents: hidden.value ? ("none" as const) : ("auto" as const),
  };
});

const handleStyle = computed(() => {
  const { h } = pillSize();
  const top = clamp(y.value + h / 2 - 13, 60, vh() - 120);
  const side = dock.value === "left" ? { left: "0px", right: "auto" } : { right: "0px", left: "auto" };
  return { top: `${top}px`, ...side };
});

const clearHideTimer = () => {
  if (hideTimer) clearTimeout(hideTimer);
  hideTimer = undefined;
};

const scheduleHide = () => {
  clearHideTimer();
  hideTimer = setTimeout(() => {
    // 正在拖 / 已经没在播（用户手动暂停）就别藏，反而需要它显眼
    if (dragging.value || !dock.value || !isGlobalPlaying.value) return;
    hidden.value = true;
  }, HIDE_DELAY);
};

const showPill = () => {
  hidden.value = false;
  scheduleHide();
};

/** 松手/单击后吸附到最近的左右边缘 */
const snapToEdge = () => {
  const { w } = pillSize();
  const center = x.value + w / 2;
  if (center < vw() / 2) {
    dock.value = "left";
    x.value = MARGIN;
  } else {
    dock.value = "right";
    x.value = vw() - w - MARGIN;
  }
  y.value = clamp(y.value, MARGIN, vh() - pillSize().h - MARGIN);
  scheduleHide();
};

const onDown = (e: PointerEvent) => {
  if (e.button > 0) return;
  dragging.value = true;
  moved = false;
  startX = e.clientX;
  startY = e.clientY;
  baseX = x.value;
  baseY = y.value;
  clearHideTimer();
  try {
    (e.currentTarget as HTMLElement).setPointerCapture(e.pointerId);
  } catch {
    /* 老 WebView 不支持就算了，pointermove 照样能收到 */
  }
};

const onMove = (e: PointerEvent) => {
  if (!dragging.value) return;
  const dx = e.clientX - startX;
  const dy = e.clientY - startY;
  if (!moved && Math.hypot(dx, dy) > 6) moved = true;
  if (!moved) return;
  const { w, h } = pillSize();
  x.value = clamp(baseX + dx, MARGIN, vw() - w - MARGIN);
  y.value = clamp(baseY + dy, MARGIN, vh() - h - MARGIN);
  // 一拖就脱离贴边状态，松手再重新吸
  dock.value = null;
  hidden.value = false;
};

const onUp = () => {
  if (!dragging.value) return;
  dragging.value = false;
  if (!moved) return; // 只是点了一下，交给 click 处理
  snapToEdge();
};

const onPillClick = () => {
  if (moved) {
    moved = false;
    return; // 拖动结束的那次 click 不算点击
  }
  // 点一下：已贴边就收起来，还浮在中间就先吸到最近的边
  if (dock.value) {
    clearHideTimer();
    hidden.value = true;
  } else {
    snapToEdge();
  }
};

const onResize = () => {
  const { w, h } = pillSize();
  x.value = clamp(x.value, MARGIN, Math.max(MARGIN, vw() - w - MARGIN));
  y.value = clamp(y.value, MARGIN, Math.max(MARGIN, vh() - h - MARGIN));
};

// 提前把队列拉好，切歌时才不用等一次接口往返
onMounted(() => {
  placeInitial();
  // 布局稳定后再量一次，胶囊宽度是按歌名算的
  requestAnimationFrame(placeInitial);
  window.addEventListener("resize", onResize);
  void ensureQueue();

  /*
   * v52：发/删朋友圈之后立刻重拉播放列表。
   *
   * 以前只在 onMounted 拉一次，之后靠内存缓存 —— 删掉一条带歌的朋友圈，
   * 列表里那首歌会一直挂到 App 重启，用起来就像"删了还在"。
   * 这里跟随 memoReloadEvent（发帖、删帖、改可见范围都会触发）走一遍。
   */
  memoReloadEvent.on(() => {
    void refreshQueue();
  });

  // 播放列表面板打开时，返回键先关面板
  unregisterBack = registerBackHandler(() => {
    if (!listOpen.value) return false;
    listOpen.value = false;
    return true;
  });
});

onBeforeUnmount(() => {
  clearHideTimer();
  window.removeEventListener("resize", onResize);
  unregisterBack?.();
  unregisterBack = null;
});
</script>

<style scoped>
.mm-global-pill {
  position: fixed;
  left: 0;
  top: 0;
  z-index: 40;
  display: flex;
  align-items: center;
  gap: 6px;
  padding: 6px 10px;
  border-radius: 999px;
  background: rgba(24, 24, 27, 0.82);
  color: #fff;
  box-shadow: 0 4px 14px rgba(0, 0, 0, 0.25);
  backdrop-filter: blur(6px);
  font-size: 12px;
  line-height: 1;
  max-width: calc(100vw - 16px);
  touch-action: none;
  will-change: transform;
  transition:
    transform 0.22s cubic-bezier(0.22, 0.61, 0.36, 1),
    opacity 0.22s ease;
}
/* 拖的时候跟手，不要缓动 */
.mm-global-pill.is-dragging {
  transition: none;
}
.mm-gp-info {
  display: flex;
  flex-direction: column;
  gap: 2px;
  min-width: 0;
  max-width: 42vw;
  margin-right: 2px;
  pointer-events: none;
}
.mm-gp-title {
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
  font-weight: 600;
}
.mm-gp-sub {
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
  opacity: 0.62;
  font-size: 11px;
}
.mm-gp-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 22px;
  height: 22px;
  border-radius: 999px;
  background: rgba(255, 255, 255, 0.16);
  color: #fff;
  border: 0;
  flex: 0 0 auto;
}
.mm-gp-mode {
  background: rgba(255, 255, 255, 0.28);
}
/* 贴边的时候把那一侧磨平，看起来像从头条里滑出去 */
.mm-global-pill.is-free {
  border-radius: 999px;
}

.mm-gp-handle {
  position: fixed;
  z-index: 40;
  display: inline-flex;
  align-items: center;
  gap: 2px;
  padding: 8px 5px;
  border-radius: 12px;
  background: rgba(24, 24, 27, 0.78);
  color: #fff;
  border: 0;
  box-shadow: 0 3px 10px rgba(0, 0, 0, 0.22);
  backdrop-filter: blur(6px);
}
.mm-gp-eq {
  display: inline-flex;
  align-items: flex-end;
  gap: 1px;
  height: 9px;
}
.mm-gp-eq i {
  display: block;
  width: 2px;
  background: #4ade80;
  border-radius: 1px;
  animation: mm-eq 0.9s ease-in-out infinite;
}
.mm-gp-eq i:nth-child(1) {
  height: 40%;
  animation-delay: -0.2s;
}
.mm-gp-eq i:nth-child(2) {
  height: 100%;
}
.mm-gp-eq i:nth-child(3) {
  height: 65%;
  animation-delay: -0.5s;
}
@keyframes mm-eq {
  0%,
  100% {
    transform: scaleY(0.4);
  }
  50% {
    transform: scaleY(1);
  }
}
.mm-fade-enter-active,
.mm-fade-leave-active {
  transition: opacity 0.16s ease;
}
.mm-fade-enter-from,
.mm-fade-leave-to {
  opacity: 0;
}

/* ---------------- v40：播放列表面板 ---------------- */

.mm-pl-mask {
  position: fixed;
  inset: 0;
  /* 压过底部 tab 栏和胶囊，但低于 Fancybox(9999) —— 大图不会被面板挡住 */
  z-index: 1100;
  display: flex;
  align-items: flex-end;
  background: rgba(0, 0, 0, 0.42);
}

.mm-pl {
  width: 100%;
  max-height: 64vh;
  display: flex;
  flex-direction: column;
  background: #fff;
  border-radius: 18px 18px 0 0;
  padding-bottom: var(--mm-safe-bottom, 0px);
  box-shadow: 0 -10px 40px rgba(0, 0, 0, 0.26);
  animation: mm-pl-up 0.2s ease;
}

@keyframes mm-pl-up {
  from {
    transform: translateY(12%);
  }
}

.mm-pl-head {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 14px 16px 10px;
  border-bottom: 1px solid #eef0f2;
}

.mm-pl-title {
  font-size: 14px;
  font-weight: 700;
  color: #111827;
  flex: 1;
}

.mm-pl-title em {
  font-style: normal;
  font-weight: 500;
  font-size: 12px;
  color: #9ca3af;
  margin-left: 4px;
}

.mm-pl-restore {
  border: 0;
  background: #f1f5ee;
  color: #5b7f2b;
  font-size: 11.5px;
  padding: 5px 9px;
  border-radius: 999px;
}

.mm-pl-close {
  border: 0;
  background: #f3f4f6;
  color: #6b7280;
  width: 26px;
  height: 26px;
  border-radius: 999px;
  display: inline-flex;
  align-items: center;
  justify-content: center;
}

.mm-pl-body {
  overflow-y: auto;
  -webkit-overflow-scrolling: touch;
  padding: 4px 4px 8px;
}

/* v55：左滑即删。红色块垫在行下面，只做反馈，不接受点击 */
.mm-pl-swipe {
  position: relative;
  overflow: hidden;
  border-radius: 10px;
}

.mm-pl-swipe .mm-pl-row {
  position: relative;
  z-index: 1;
  background: #fff;
  will-change: transform;
}

.mm-pl-del {
  position: absolute;
  inset: 0;
  display: flex;
  align-items: center;
  justify-content: flex-end;
  padding-right: 16px;
  background: #ef4444;
  color: #fff;
  font-size: 12px;
  font-weight: 600;
  letter-spacing: 0.5px;
  pointer-events: none;
  transition: background 0.12s ease;
}

/* 过了阈值：颜色加深，文字变「松手删除」 */
.mm-pl-del.is-armed {
  background: #dc2626;
}

/* 「恢复已删」入口 */
.mm-pl-restore-all {
  flex: 0 0 auto;
  margin-right: 6px;
  padding: 5px 10px;
  border: none;
  border-radius: 999px;
  background: #f1f5f9;
  color: #475569;
  font-size: 12px;
  font-weight: 600;
}

.mm-pl-restore-all:active {
  background: #e2e8f0;
}

/* 已删列表里每一行右侧的「恢复」 */
.mm-pl-restore {
  flex: 0 0 auto;
  margin-left: auto;
  padding: 5px 12px;
  border: none;
  border-radius: 999px;
  background: #ecfccb;
  color: #4d7c0f;
  font-size: 12px;
  font-weight: 600;
}

.mm-pl-restore:active {
  background: #d9f99d;
}

.mm-pl-row.is-hidden .mm-pl-name {
  color: #94a3b8;
}

.mm-pl-row.is-hidden .mm-pl-idx {
  color: #cbd5e1;
}

.mm-pl-row {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 9px 12px;
  border-radius: 10px;
}

.mm-pl-row:active {
  background: #f6f7f8;
}

.mm-pl-row.is-playing .mm-pl-name {
  color: #4d7c0f;
  font-weight: 650;
}

.mm-pl-row.is-playing .mm-pl-idx {
  color: #65a30d;
}

.mm-pl-idx {
  width: 20px;
  flex: 0 0 auto;
  text-align: center;
  font-size: 11.5px;
  color: #b6bcc4;
  font-variant-numeric: tabular-nums;
}

.mm-pl-meta {
  flex: 1;
  min-width: 0;
}

.mm-pl-name {
  font-size: 13px;
  color: #1f2937;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.mm-pl-sub {
  font-size: 11px;
  color: #9ca3af;
  margin-top: 2px;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.mm-pl-empty {
  padding: 28px 16px 34px;
  text-align: center;
  font-size: 12.5px;
  color: #9ca3af;
}

/* 列表底部那句「只统计现存的朋友圈」的说明 */
.mm-pl-tip {
  padding: 10px 14px 14px;
  text-align: center;
  font-size: 11px;
  line-height: 1.5;
  color: #b0b4bb;
}

html.dark .mm-pl {
  background: #1c1c1f;
}

html.dark .mm-pl-swipe .mm-pl-row {
  background: #1c1c1f;
}

html.dark .mm-pl-restore-all {
  background: #2a2a2e;
  color: #cbd5e1;
}

html.dark .mm-pl-restore {
  background: #1f2d10;
  color: #a3e635;
}

html.dark .mm-pl-head {
  border-bottom-color: #2a2a2e;
}

html.dark .mm-pl-title {
  color: #f3f4f6;
}

html.dark .mm-pl-row:active {
  background: #24242a;
}

html.dark .mm-pl-name {
  color: #e5e7eb;
}

html.dark .mm-pl-close,
html.dark .mm-pl-restore {
  background: #2a2a30;
  color: #d1d5db;
}

</style>
