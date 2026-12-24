<template>
  <Header v-bind:user="currentUser"/>
  <!-- 缓存提示：只在"先渲染缓存、还没拿到新数据"的这一小段时间出现 -->
  <div v-if="fromCache" class="cache-hint">
    <UIcon name="i-carbon-data-base" class="w-3.5 h-3.5" />
    <span>正在显示本地缓存，后台更新中…</span>
  </div>
  <div class="flex flex-col divide-y divide-[#C0BEBF]/20 ">
    <Memo v-bind:memo="m" v-for="m in memos" :key="m.id" />
  </div>
  <div ref="loadMoreEle" class="text-xs text-center text-gray-500 py-2 cursor-pointer" @click="loadMore" v-if="hasNext">点击加载更多</div>
  <div class="text-xs text-center text-gray-500 py-2" v-else>已经到底啦</div>
</template>

<script setup lang="ts">
// keepalive：切到设置/发朋友圈等页面时首页不卸载。
// ① 音乐/视频继续播（否则 SPA 换页组件销毁、正在响的 aplayer 直接停）；
// ② 回来时列表原样，浏览位置天然保留。
// 代价：回来不重新拉列表，新朋友圈靠 memoReloadEvent（发帖后触发）刷新。
definePageMeta({ keepalive: true })

import type {MemoVO, SysConfigVO, UserVO} from "~/types";
import Memo from "~/components/Memo.vue";
import {memoChangedEvent, memoReloadEvent} from "~/event";
import {useElementVisibility} from '@vueuse/core'
import {useGlobalState} from "~/store";
import {toast} from "vue-sonner";
import { connSwitchEvent } from "~/utils/conn";

const global = useGlobalState()

const currentUser = useState<UserVO>('userinfo')
const sysConfig = useState<SysConfigVO>('sysConfig')

const loadMoreEle = ref(null)
const targetIsVisible = useElementVisibility(loadMoreEle)
watch(targetIsVisible, async (visible) => {
  if (visible && sysConfig.value.enableAutoLoadNextPage) {
    await loadMore()
  }
})
const hasNext = ref(false)
const state = reactive({
  page: 1,
  size: 10,
})

const memos = ref<Array<MemoVO>>([])

/**
 * 列表缓存键。
 * 只缓存第一页：翻到第三页的内容基本不会再看，
 * 缓存它纯属占地方（还挤占 1GB 预算里本该留给图片的部分）。
 */
const listCacheKey = (page: number, size: number) => `memo:list:${page}:${size}`

/** 这一屏是不是"缓存内容"（顶部给个小提示，让用户知道可能不是最新） */
const fromCache = ref(false)

// 记住首页的滚动位置：从别的页面切回来时停在原位，不再跳回第一条
useScrollMemory('/')

// 已翻到第几页也一起记：恢复时先把页数补齐，位置才够得着
watch(() => state.page, (p) => saveScrollMeta('/', { page: p }))

onMounted(async () => {
  // 登录门禁：本地没有 token 直接跳转登录页，不发起任何列表请求
  if (!global.value.userinfo?.token) {
    await navigateTo('/user/login')
    return
  }

  // ① 先把缓存铺出来（有的话），首屏 0 等待
  const hit = await peekCache<any>(listCacheKey(state.page, state.size))
  if (hit?.list?.length) {
    memos.value = hit.list
    hasNext.value = !!hit.hasNext
    fromCache.value = true
  }

  // ② 再后台刷新。失败时保留缓存内容，不清空、不报错打断浏览。
  try {
    await reload()
    fromCache.value = false
  } catch (e) {
    // 从没缓存过 + 网络又挂 → 这才是真的没内容可看
    if (!memos.value.length) {
      toast.error('加载失败，检查一下网络')
    }
  }

  // ③ 内容齐了再还原滚动位置：先补齐记录时的页数，再一次性跳过去
  await nextTick()
  void restoreScroll('/', { loadPages: loadUpTo })
})

/** 把列表补齐到第 n 页（不管"自动加载下一页"开没开都能回到原位的关键） */
const loadUpTo = async (n: number) => {
  let guard = 0
  while (state.page < n && hasNext.value && guard++ < 20) {
    await loadMore()
  }
}

// keepalive 页面再次进入不触发 onMounted，滚动还原要在 activated 里做
onActivated(() => {
  void restoreScroll('/', { loadPages: loadUpTo })

  // 两个「首页空白」的兜底：
  // ① 首次挂载时正好断网（既没缓存也没列表），keepalive 下永远不会再走
  //    onMounted —— 网络恢复回到首页时列表还是空的；
  // ② 网络不稳时用户切走了线路，列表需要按新线路重拉。
  if (!memos.value.length) {
    void reload()
  }
})

// 连接守护切了线路 → 重拉列表（无论当前有没有内容，旧线路的数据可能已过期）
connSwitchEvent.on(() => {
  void reload()
})

// 系统网络恢复（WiFi 重连、移动数据打开）→ 自动重拉，不用用户点重试
if (typeof window !== "undefined") {
  window.addEventListener("online", () => {
    if (!memos.value.length) void reload()
  })
}

const reload = async () => {
  state.page = 1
  const res = await useMyFetch<{
    list: Array<MemoVO>,
    total: number,
    hasNext: boolean
  }>('/memo/list', state)
  memos.value = res.list
  hasNext.value = res.hasNext
  // 落盘（异步，不阻塞渲染）
  void writeCache(listCacheKey(1, state.size), res)
}

const loadMore = async () => {
  state.page = state.page + 1
  const res = await useMyFetch<{
    list: Array<MemoVO>,
    total: number,
    hasNext: boolean
  }>('/memo/list', state)
  memos.value = [...memos.value, ...res.list]
  hasNext.value = res.hasNext
  // 翻到后面的页就把第一页缓存刷成"最新的整体"，
  // 保证下次进 App 看到的是最新内容而不是拼接结果
  void writeCache(listCacheKey(1, state.size), {
    list: memos.value,
    total: res.total,
    hasNext: res.hasNext,
  })
}

memoReloadEvent.on(async () => {
  await reload()
})

memoChangedEvent.on(async (id: number) => {
  const res = await useMyFetch<MemoVO>('/memo/get?latest=1&id=' + id)
  const index = memos.value.findIndex(r => r.id === id)
  if (index >= 0) {
    memos.value[index] = res
  }
})
</script>

<style scoped>
.cache-hint {
  display: flex;
  align-items: center;
  gap: 6px;
  padding: 6px 12px;
  font-size: 11.5px;
  color: #6b7280;
  background: #f9fafb;
  border-bottom: 1px solid rgba(192, 190, 191, 0.2);
}
</style>
