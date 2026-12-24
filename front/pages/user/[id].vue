<template>
  <Header v-if="memos.length > 0" v-bind:user="memos[0].user" />

  <!--
    v49 标签筛选。
    用户要求：浏览界面**不再平铺标签名**，只保留一颗「所有朋友圈」按钮，
    点开是下拉菜单，里面有「所有朋友圈」(默认选中) + 该用户用过的标签。
    这里手写下拉而不用 USelectMenu —— v48 已验证过它在 Android WebView 里
    下拉面板渲染不出来，只剩一行 "No options."。
  -->
  <div class="mm-tagbar">
    <button type="button" class="mm-trigger" @click="menuOpen = !menuOpen">
      <span class="mm-trigger-txt">{{ activeTag === "" ? "所有朋友圈" : activeTag }}</span>
      <svg
        class="mm-caret"
        :class="{ open: menuOpen }"
        viewBox="0 0 24 24"
        width="14"
        height="14"
        aria-hidden="true"
      >
        <path
          d="M6 9l6 6 6-6"
          fill="none"
          stroke="currentColor"
          stroke-width="2"
          stroke-linecap="round"
          stroke-linejoin="round"
        />
      </svg>
    </button>

    <!-- 透明遮罩：点菜单外面收起，避免菜单挂在那儿挡住朋友圈 -->
    <div v-if="menuOpen" class="mm-mask" @click="menuOpen = false"></div>

    <div v-if="menuOpen" class="mm-menu">
      <button
        type="button"
        class="mm-item"
        :class="{ on: activeTag === '' }"
        @click="pickTag('')"
      >
        所有朋友圈
      </button>
      <button
        v-for="t in tags"
        :key="t"
        type="button"
        class="mm-item"
        :class="{ on: activeTag === t }"
        @click="pickTag(t)"
      >
        {{ t }}
      </button>
      <div v-if="tags.length === 0" class="mm-empty">还没有标签</div>
    </div>
  </div>

  <div class="flex flex-col divide-y divide-[#C0BEBF]/20">
    <Memo v-bind:memo="memo" v-for="memo in memos" :key="memo.id" />
  </div>

  <div
    v-if="!loading && memos.length === 0"
    class="text-xs text-center text-gray-400 py-8"
  >
    {{ activeTag === "" ? "还没有朋友圈" : "这个标签下还没有内容" }}
  </div>

  <div
    v-if="hasNext"
    ref="loadMoreEle"
    class="text-xs text-center text-gray-500 py-2"
    @click="loadMore"
  >
    点击加载更多
  </div>
  <div class="text-xs text-center text-gray-500 py-2" @click="loadMore" v-else>
    已经到底啦
  </div>
</template>

<script setup lang="ts">
import type { MemoVO } from "~/types";
import Memo from "~/components/Memo.vue";
import { memoChangedEvent, memoReloadEvent } from "~/event";
import { useElementVisibility } from "@vueuse/core";
const loadMoreEle = ref(null);
const targetIsVisible = useElementVisibility(loadMoreEle);
watch(targetIsVisible, async (visible) => {
  if (visible) {
    await loadMore();
  }
});
const hasNext = ref(false);
const route = useRoute();
const userId = route.params.id as any as string;
const state = reactive({
  page: 1,
  size: 10,
});

const memos = ref<Array<MemoVO>>([]);
const tags = ref<string[]>([]);
const activeTag = ref("");
const loading = ref(false);

/**
 * 查询条件统一在这里出。
 *
 * 以前 reload 带了 userId、loadMore 却漏了 —— 结果「点击加载更多」
 * 把**所有人**的朋友圈都追加进来了，看起来像"这个人的朋友圈里混进了别人的内容"。
 */
const buildQuery = () => ({
  page: state.page,
  size: state.size,
  userId: parseInt(userId),
  tag: activeTag.value,
});

const reload = async () => {
  state.page = 1;
  loading.value = true;
  try {
    const res = await useMyFetch<{
      list: Array<MemoVO>;
      total: number;
      hasNext: boolean;
    }>("/memo/list", buildQuery());
    memos.value = res.list;
    hasNext.value = res.hasNext;
  } catch {
    /* 出错时保留原列表，用户还能继续看已经加载出来的内容 */
  } finally {
    loading.value = false;
  }
};

const loadMore = async () => {
  if (!hasNext.value || loading.value) return;
  state.page = state.page + 1;
  try {
    const res = await useMyFetch<{
      list: Array<MemoVO>;
      total: number;
      hasNext: boolean;
    }>("/memo/list", buildQuery());
    memos.value = [...memos.value, ...res.list];
    hasNext.value = res.hasNext;
  } catch {
    state.page = state.page - 1;
  }
};

/** 切换标签：换筛选条件后要回到第 1 页重新拉 */
const selectTag = async (t: string) => {
  if (activeTag.value === t) return;
  activeTag.value = t;
  document.documentElement.scrollTop = 0;
  await reload();
};

/** v49：下拉菜单里选一项 → 收起菜单 + 切筛选 */
const menuOpen = ref(false);
const pickTag = async (t: string) => {
  menuOpen.value = false;
  await selectTag(t);
};

const loadTags = async () => {
  try {
    const res = await useMyFetch<{ tags: string[] }>("/tag/list", {
      userId: parseInt(userId),
    });
    tags.value = res.tags || [];
  } catch {
    tags.value = [];
  }
  // v49：标签可能刚在「标签管理」里被删掉了，
  // 当前选中的标签如果已经不存在，必须退回「所有朋友圈」，
  // 否则页面会停在一个永远查不到内容的筛选上。
  if (activeTag.value && !tags.value.includes(activeTag.value)) {
    activeTag.value = "";
    await reload();
  }
};

onMounted(async () => {
  await loadTags();
  await reload();
});

memoReloadEvent.on(async () => {
  // v49：设置里删过标签也会发这个事件，先把标签列表重新拉一次，
  // 否则下拉菜单里还挂着已经不存在的标签。
  await loadTags();
  await reload();
});

memoChangedEvent.on(async (id: number) => {
  const res = await useMyFetch<MemoVO>("/memo/get?latest=1&id=" + id);
  const index = memos.value.findIndex((r) => r.id === id);
  if (index >= 0) {
    memos.value[index] = res;
  }
});
</script>

<style scoped>
.mm-tagbar {
  position: relative;
  display: flex;
  align-items: center;
  padding: 8px 12px;
}

/* 触发按钮 */
.mm-trigger {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  max-width: 60vw;
  padding: 4px 10px;
  border-radius: 999px;
  font-size: 13px;
  line-height: 20px;
  color: #576b95;
  background: rgba(87, 107, 149, 0.08);
  border: 1px solid rgba(87, 107, 149, 0.16);
  -webkit-tap-highlight-color: transparent;
}
.mm-trigger-txt {
  overflow: hidden;
  white-space: nowrap;
  text-overflow: ellipsis;
}
.mm-caret {
  flex: 0 0 auto;
  transition: transform 0.18s ease;
}
.mm-caret.open {
  transform: rotate(180deg);
}

/* 透明遮罩，必须在菜单下面、内容上面 */
.mm-mask {
  position: fixed;
  inset: 0;
  z-index: 40;
}

/* 下拉菜单 */
.mm-menu {
  position: absolute;
  top: 100%;
  left: 12px;
  z-index: 41;
  min-width: 132px;
  max-width: 70vw;
  max-height: 60vh;
  overflow-y: auto;
  padding: 4px;
  border-radius: 10px;
  background: #fff;
  box-shadow: 0 6px 24px rgba(0, 0, 0, 0.16);
  -webkit-overflow-scrolling: touch;
}
.mm-item {
  display: block;
  width: 100%;
  padding: 9px 10px;
  border-radius: 8px;
  font-size: 14px;
  line-height: 20px;
  text-align: left;
  color: #333;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
  -webkit-tap-highlight-color: transparent;
}
.mm-item:active {
  background: rgba(0, 0, 0, 0.04);
}
.mm-item.on {
  color: #7cb342;
  font-weight: 600;
  background: rgba(124, 179, 66, 0.1);
}
.mm-empty {
  padding: 9px 10px;
  font-size: 13px;
  color: #999;
}

:global(html.dark) .mm-trigger {
  color: #9fb3d9;
  background: rgba(159, 179, 217, 0.12);
  border-color: rgba(159, 179, 217, 0.2);
}
:global(html.dark) .mm-menu {
  background: #1f1f22;
  box-shadow: 0 6px 24px rgba(0, 0, 0, 0.5);
}
:global(html.dark) .mm-item {
  color: #e5e5e5;
}
:global(html.dark) .mm-item.on {
  color: #a5d16b;
  background: rgba(124, 179, 66, 0.18);
}
:global(html.dark) .mm-empty {
  color: #777;
}
</style>

<style scoped></style>
