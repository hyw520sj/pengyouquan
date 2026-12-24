<template>
  <!--
    通知面板。全局只在 layouts/default.vue 挂一次：
    - 只在这里做未读数轮询，铃铛组件只读共享状态
    - 面板本身是 fixed 浮层，不参与页面布局，不会影响滚动
  -->
  <Teleport to="body">
    <template v-if="loggedIn && open">
      <!-- 透明遮罩：点空白处收起，不做暗化，避免遮挡页面内容 -->
      <div class="np-mask" @click="close" />

      <div class="np" role="dialog" aria-label="通知" :style="npStyle">
        <div class="np-head">
          <div class="np-head-left">
            <span class="np-title">通知</span>
            <span v-if="unread > 0" class="np-sub">{{ unread }} 条未读</span>
          </div>
          <div class="np-head-right">
            <button v-if="unread > 0" class="np-all" @click="markAll">
              全部已读
            </button>
            <!-- 一键清除：两段式确认，比弹窗轻，误触也还有回头路 -->
            <button
              v-if="items.length"
              class="np-all np-clear"
              @click="clearAll"
            >
              {{ clearArmed ? "再点一次清空" : "清空" }}
            </button>
          </div>
        </div>

        <div class="np-body">
          <div v-if="loading && !items.length" class="np-tip">加载中…</div>
          <div v-else-if="!items.length" class="np-tip">
            暂时没有新消息，有人评论或回复你时会出现在这里
          </div>

          <div
            v-for="item in items"
            :key="item.id"
            class="np-row"
            :class="{ 'np-row-open': swipedId === item.id }"
          >
            <!-- 左滑后露出来的删除层 -->
            <button class="np-del" @click.stop="removeOne(item)">删除</button>

            <div
              class="np-item"
              :class="{ 'np-item-unread': !item.isRead }"
              :style="rowStyle(item)"
              @touchstart.passive="onTouchStart($event, item)"
              @touchmove="onTouchMove($event)"
              @touchend="onTouchEnd"
              @click="onRowClick(item)"
            >
              <div class="np-avatar">{{ firstChar(item.actorName) }}</div>
              <div class="np-main">
                <div class="np-line1">
                  <span class="np-actor">{{ item.actorName || "匿名用户" }}</span>
                  <span class="np-act">{{ actionText(item.type) }}</span>
                  <span class="np-time">{{ fromNow(item.createdAt) }}</span>
                </div>
                <div class="np-content">{{ item.content }}</div>
                <div v-if="item.memoText" class="np-memo">
                  原文：{{ item.memoText }}
                </div>
              </div>
              <span v-if="!item.isRead" class="np-dot" />
            </div>
          </div>

          <div v-if="items.length" class="np-tip-swipe">
            向左滑动单条可删除
          </div>

          <div v-if="hasNext" class="np-more" @click="loadMore">
            {{ loadingMore ? "加载中…" : "加载更多" }}
          </div>
        </div>
      </div>
    </template>
  </Teleport>
</template>

<script setup lang="ts">
import type { NotificationVO } from "~/types";
import { toast } from "vue-sonner";
import { useGlobalState, useNotificationState } from "~/store";

const global = useGlobalState();
const { unread, open, items, loading, loadingMore, hasNext, page } =
  useNotificationState();

const loggedIn = computed(() => !!global.value.userinfo?.token);

const nuxtApp = useNuxtApp() as any;

const firstChar = (name?: string) => {
  const s = (name || "").trim();
  return s ? Array.from(s)[0] : "?";
};

const actionText = (type: string) =>
  type === "comment_reply" ? "回复了你的评论" : "评论了你的朋友圈";

const fromNow = (t?: string) => {
  if (!t) return "";
  try {
    return nuxtApp.$dayjs(t).fromNow();
  } catch {
    return "";
  }
};

const close = () => {
  open.value = false;
};

/**
 * v50：面板顶部跟着铃铛走。
 *
 * 以前是写死的 top: calc(54px + safe-area)，
 * 首页那颗悬浮铃铛在 10px 处（38px 高，底边约 48px）刚好还行，
 * 但「系统设置」「详情」这类自带顶部条的页面，铃铛在 ~56px 上下，
 * 面板就从它身上盖过去 —— 用户完全点不到第二次。
 *
 * 现在打开时量一次铃铛位置，贴在它下面 8px。
 * 量不到（铃铛滚动淡出 / 不在 DOM）就退回 CSS 里的默认位置。
 */
const anchorTop = ref<number | null>(null);

/**
 * 量出「把面板贴在哪个 y」。
 *
 * ⚠️ 这里踩过一个坑（v52 修）：页面里同时存在**好几个**铃铛 ——
 *   布局的悬浮铃铛、Header 的桌面版和移动版、详情页里那个。
 *   以前 `querySelector("[data-np-anchor]")` 只取**第一个**，而第一个往往是
 *   当前断点下 `display:none` 的那个；隐藏元素的 rect 全是 0，
 *   于是 `r.bottom <= 0` 判成"铃铛不在可视区"，anchorTop 变成 null，
 *   面板退回 CSS 里写死的 `top: 54px` —— 正好盖住铃铛本身。
 *
 * 现在遍历所有候选，挑**第一个真正有尺寸且在屏幕内**的那个。
 */
const measureAnchor = () => {
  if (typeof document === "undefined") return;
  const list = Array.from(
    document.querySelectorAll("[data-np-anchor]"),
  ) as HTMLElement[];

  for (const el of list) {
    const r = el.getBoundingClientRect();
    // display:none 的隐藏铃铛，宽高都是 0，直接跳过
    if (r.width <= 0 || r.height <= 0) continue;
    // 滚出可视区（悬浮铃铛滚动后会淡出）也别硬贴
    if (r.bottom <= 0 || r.bottom >= window.innerHeight) continue;
    anchorTop.value = Math.round(r.bottom + 8);
    return;
  }
  anchorTop.value = null;
};

/**
 * 没有内联 top 时的兜底。
 *
 * 兜底值必须**比铃铛更靠下**，否则一旦量不到就又会盖住铃铛。
 * 铃铛在 header 里，header 高度约 56，再加安全区。
 */
const npStyle = computed(() =>
  anchorTop.value == null
    ? { top: "calc(64px + env(safe-area-inset-top))" }
    : { top: `${anchorTop.value}px` },
);

/** 未读数：铃铛角标用，登录后每 45 秒刷一次，切回页面时立即刷 */
const refreshUnread = async () => {
  if (!loggedIn.value) {
    unread.value = 0;
    return;
  }
  try {
    const res = await useMyFetch<{ count: number }>(
      "/notification/unreadCount",
      {},
    );
    unread.value = Number(res?.count || 0);
  } catch {
    // 静默失败：角标不是关键路径，网络抖动时不应该弹错误提示
  }
};

const loadList = async (reset = true) => {
  if (!loggedIn.value) return;
  if (reset) {
    page.value = 1;
    loading.value = true;
  } else {
    loadingMore.value = true;
  }
  try {
    const res = await useMyFetch<{
      list: NotificationVO[];
      total: number;
      unread: number;
      hasNext: boolean;
    }>("/notification/list", { page: page.value, size: 20 });
    const list = res?.list || [];
    items.value = reset ? list : [...items.value, ...list];
    hasNext.value = !!res?.hasNext;
    unread.value = Number(res?.unread || 0);
  } catch (e: any) {
    if (reset) items.value = [];
    toast.error(e?.message || "读取通知失败");
  } finally {
    loading.value = false;
    loadingMore.value = false;
  }
};

const loadMore = async () => {
  if (loadingMore.value || !hasNext.value) return;
  page.value = page.value + 1;
  await loadList(false);
};

const markAll = async () => {
  try {
    await useMyFetch("/notification/markRead", { ids: [] });
    items.value = items.value.map(i => ({ ...i, isRead: true }));
    unread.value = 0;
  } catch (e: any) {
    toast.error(e?.message || "标记失败");
  }
};

/** 点开某条：清零这条未读，然后跳到对应朋友圈详情页 */
const jump = async (item: NotificationVO) => {
  if (!item.isRead) {
    // 先本地置读，界面立刻有反馈；请求失败也不拦着跳转
    item.isRead = true;
    unread.value = Math.max(0, unread.value - 1);
    useMyFetch("/notification/markRead", { ids: [item.id] }).catch(() => {});
  }
  open.value = false;
  if (item.memoId) {
    await navigateTo(`/memo/${item.memoId}`);
  }
};

/* ---------------- 左滑删除 ---------------- */

const swipedId = ref<number | null>(null);
const draggingId = ref<number | null>(null);
const offset = ref(0);

let startX = 0;
let startY = 0;
let horizontal = false;
let tracking = false;
let dragItem: NotificationVO | null = null;

const SWIPE_OPEN = -84;
const SWIPE_TRIGGER = -46;

const onTouchStart = (e: TouchEvent, item: NotificationVO) => {
  const t = e.touches[0];
  startX = t.clientX;
  startY = t.clientY;
  offset.value = 0;
  horizontal = false;
  tracking = true;
  dragItem = item;
  draggingId.value = null;
  // 已经有别的条目处于展开状态就先收起来
  if (swipedId.value && swipedId.value !== item.id) swipedId.value = null;
};

const onTouchMove = (e: TouchEvent) => {
  if (!tracking || !dragItem) return;
  const t = e.touches[0];
  const dx = t.clientX - startX;
  const dy = t.clientY - startY;

  if (!horizontal) {
    // 先判断方向：明显是竖向滑动就放手，让列表正常滚动
    if (Math.abs(dx) > 8 && Math.abs(dx) > Math.abs(dy)) {
      horizontal = true;
      draggingId.value = dragItem.id;
    } else if (Math.abs(dy) > 8) {
      tracking = false;
      return;
    } else {
      return;
    }
  }

  // 只允许往左拉，最多露出一整块删除区
  offset.value = Math.max(SWIPE_OPEN - 20, Math.min(0, dx));
};

const onTouchEnd = () => {
  if (!tracking) {
    draggingId.value = null;
    return;
  }
  const id = dragItem?.id ?? null;
  if (horizontal && id != null && offset.value < SWIPE_TRIGGER) {
    swipedId.value = id;
  } else if (horizontal) {
    swipedId.value = null;
  }
  tracking = false;
  horizontal = false;
  draggingId.value = null;
  offset.value = 0;
  dragItem = null;
};

const rowStyle = (item: NotificationVO) => {
  if (draggingId.value === item.id) {
    // 拖动过程中不要过渡，跟手
    return { transform: `translateX(${offset.value}px)`, transition: "none" };
  }
  return {};
};

const onRowClick = (item: NotificationVO) => {
  // 已经滑开的行，点一下先收起，不跳转
  if (swipedId.value) {
    swipedId.value = null;
    return;
  }
  jump(item);
};

const removeOne = async (item: NotificationVO) => {
  const idx = items.value.findIndex(i => i.id === item.id);
  if (idx >= 0) items.value.splice(idx, 1);
  if (swipedId.value === item.id) swipedId.value = null;
  if (!item.isRead) unread.value = Math.max(0, unread.value - 1);

  try {
    await useMyFetch(`/notification/remove?id=${item.id}`, {});
  } catch {
    // 删失败就把列表拉回真实状态，别让界面骗人
    loadList(true);
  }
};

/* ---------------- 一键清空（两段式确认）---------------- */

const clearArmed = ref(false);
let clearTimer: ReturnType<typeof setTimeout> | null = null;

const clearAll = async () => {
  if (!clearArmed.value) {
    clearArmed.value = true;
    if (clearTimer) clearTimeout(clearTimer);
    clearTimer = setTimeout(() => {
      clearArmed.value = false;
    }, 3000);
    return;
  }
  if (clearTimer) clearTimeout(clearTimer);
  clearArmed.value = false;

  try {
    await useMyFetch("/notification/clear", {});
    items.value = [];
    unread.value = 0;
    hasNext.value = false;
    swipedId.value = null;
    toast.success("已清空通知");
  } catch (e: any) {
    toast.error(e?.message || "清空失败");
  }
};

const onVisible = () => {
  if (document.visibilityState === "visible") refreshUnread();
};

let timer: ReturnType<typeof setInterval> | null = null;

onMounted(() => {
  refreshUnread();
  timer = setInterval(refreshUnread, 45000);
  document.addEventListener("visibilitychange", onVisible);
});

onBeforeUnmount(() => {
  if (timer) clearInterval(timer);
  if (clearTimer) clearTimeout(clearTimer);
  document.removeEventListener("visibilitychange", onVisible);
});

// 登录状态变化（登录/登出）时重新对齐一次
watch(loggedIn, v => {
  if (v) refreshUnread();
  else {
    unread.value = 0;
    items.value = [];
    open.value = false;
  }
});

/*
 * 打开面板时拉最新一页；关掉时把展开的行、两段式清空状态都复位。
 *
 * 定位要量两次：
 *   1. 立刻量一次（watch 默认 flush:pre，此时 DOM 还是打开前的样子，够用）；
 *   2. nextTick 再量一次 —— 铃铛的显隐（浮动铃铛随滚动淡出、断点切换）
 *      可能在这一帧之后才生效，晚一帧量到的才是最终位置。
 */
watch(open, v => {
  if (v) {
    measureAnchor();
    requestAnimationFrame(measureAnchor);
    window.addEventListener("resize", measureAnchor);
    window.addEventListener("scroll", measureAnchor, { passive: true });
    loadList(true);
  } else {
    swipedId.value = null;
    clearArmed.value = false;
    window.removeEventListener("resize", measureAnchor);
    window.removeEventListener("scroll", measureAnchor);
  }
});

onBeforeUnmount(() => {
  window.removeEventListener("resize", measureAnchor);
  window.removeEventListener("scroll", measureAnchor);
});
</script>

<style scoped>
.np-mask {
  position: fixed;
  inset: 0;
  z-index: 58;
  background: transparent;
}

.np {
  position: fixed;
  z-index: 60;
  display: flex;
  flex-direction: column;
  overflow: hidden;
  border-radius: 14px;
  background: #fff;
  box-shadow: 0 12px 40px rgba(0, 0, 0, 0.22);
  border: 1px solid rgba(0, 0, 0, 0.06);
}

/* 移动端：贴顶，左右留 8px，最高占七成视口 */
@media (max-width: 767px) {
  .np {
    top: calc(54px + env(safe-area-inset-top));
    left: 8px;
    right: 8px;
    max-height: min(72vh, 560px);
  }
}

/* 桌面端：挂在 567px 窄栏的右上角，宽度固定 */
@media (min-width: 768px) {
  .np {
    top: 52px;
    right: max(16px, calc(50% - 284px));
    width: 348px;
    max-height: min(70vh, 560px);
  }
}

.np-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  padding: 12px 14px;
  border-bottom: 1px solid rgba(0, 0, 0, 0.06);
}

.np-head-left {
  display: flex;
  align-items: baseline;
  gap: 8px;
}

.np-title {
  font-size: 15px;
  font-weight: 600;
  color: #111827;
}

.np-sub {
  font-size: 11px;
  color: #f43f5e;
}

.np-all {
  font-size: 12px;
  color: #7cb342;
  background: transparent;
  border: 0;
  padding: 2px 4px;
  cursor: pointer;
}

.np-head-right {
  display: flex;
  align-items: center;
  gap: 10px;
}

.np-clear {
  color: #9ca3af;
}

.np-body {
  overflow-y: auto;
  -webkit-overflow-scrolling: touch;
  overscroll-behavior: contain;
}

.np-tip {
  padding: 28px 18px;
  text-align: center;
  font-size: 12px;
  color: #9ca3af;
  line-height: 1.6;
}

.np-tip-swipe {
  padding: 10px 0 14px;
  text-align: center;
  font-size: 11px;
  color: #c3c7ce;
}

/* 每一行：底下压着红色的删除层，上面那层可以左滑 */
.np-row {
  position: relative;
  overflow: hidden;
}

.np-del {
  position: absolute;
  top: 0;
  right: 0;
  bottom: 0;
  width: 84px;
  padding: 0;
  border: 0;
  background: #ef4444;
  color: #fff;
  font-size: 13px;
  cursor: pointer;
}

.np-item {
  position: relative;
  display: flex;
  gap: 10px;
  padding: 12px 14px;
  border-bottom: 1px solid rgba(0, 0, 0, 0.04);
  cursor: pointer;
  /* 必须是不透明底色，否则左滑时会透出底下的红色 */
  background: #fff;
  transition: background 0.12s ease, transform 0.18s ease;
  will-change: transform;
}

.np-row-open .np-item {
  transform: translateX(-84px);
}

.np-item:active {
  background: #f7f7f7;
}

.np-item-unread {
  background: #f6faf0;
}

.np-avatar {
  flex: 0 0 auto;
  width: 32px;
  height: 32px;
  border-radius: 999px;
  display: flex;
  align-items: center;
  justify-content: center;
  font-size: 13px;
  font-weight: 600;
  color: #fff;
  background: linear-gradient(135deg, #9fc84a, #7cb342);
}

.np-main {
  flex: 1 1 auto;
  min-width: 0;
}

.np-line1 {
  display: flex;
  align-items: baseline;
  gap: 5px;
  flex-wrap: wrap;
}

.np-actor {
  font-size: 13px;
  color: #576b95;
  font-weight: 500;
  max-width: 40%;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.np-act {
  font-size: 12px;
  color: #6b7280;
}

.np-time {
  font-size: 11px;
  color: #b0b0b0;
  margin-left: auto;
  white-space: nowrap;
}

.np-content {
  margin-top: 3px;
  font-size: 13px;
  color: #111827;
  line-height: 1.45;
  word-break: break-all;
  display: -webkit-box;
  -webkit-line-clamp: 2;
  line-clamp: 2;
  -webkit-box-orient: vertical;
  overflow: hidden;
}

.np-memo {
  margin-top: 4px;
  font-size: 11px;
  color: #9ca3af;
  background: rgba(0, 0, 0, 0.035);
  border-radius: 4px;
  padding: 4px 6px;
  line-height: 1.4;
  word-break: break-all;
  display: -webkit-box;
  -webkit-line-clamp: 2;
  line-clamp: 2;
  -webkit-box-orient: vertical;
  overflow: hidden;
}

.np-dot {
  flex: 0 0 auto;
  align-self: center;
  width: 7px;
  height: 7px;
  border-radius: 999px;
  background: #f43f5e;
}

.np-more {
  padding: 12px;
  text-align: center;
  font-size: 12px;
  color: #7cb342;
  cursor: pointer;
}

/* 暗色模式 */
html.dark .np {
  background: #1f1f1f;
  border-color: rgba(255, 255, 255, 0.08);
}

html.dark .np-head {
  border-bottom-color: rgba(255, 255, 255, 0.08);
}

html.dark .np-title {
  color: #f3f4f6;
}

html.dark .np-item {
  background: #1f1f1f;
  border-bottom-color: rgba(255, 255, 255, 0.06);
}

html.dark .np-item:active {
  background: #262626;
}

html.dark .np-item-unread {
  background: #232a1c;
}

html.dark .np-actor {
  color: #8ab4f8;
}

html.dark .np-act {
  color: #9ca3af;
}

html.dark .np-content {
  color: #e5e7eb;
}

html.dark .np-memo {
  background: rgba(255, 255, 255, 0.06);
  color: #9ca3af;
}
</style>
