<template>
  <div>
    <Header :user="currentUser"/>

    <div class="p-4 space-y-4">
      <UFormGroup label="日期范围" name="contentContains" :ui="{label:{base:'font-bold'}}">
        <UPopover :popper="{ placement: 'bottom-start' }">
          <UButton icon="i-heroicons-calendar-days-20-solid" color="white" variant="solid" class="w-full">
            从 {{ format(state.range.start, 'yyy-MM-dd') }} 到 {{ format(state.range.end, 'yyy-MM-dd') }}
          </UButton>

          <template #panel="{ close }">
            <div class="flex flex-col items-center sm:divide-x divide-gray-200 dark:divide-gray-800">
              <div class="hidden sm:flex flex-row py-4">
                <UButton
                    v-for="(range, index) in ranges"
                    :key="index"
                    :label="range.label"
                    color="gray"
                    variant="ghost"
                    class="rounded-none px-6"
                    :class="[isRangeSelected(range.duration) ? 'bg-gray-100 dark:bg-gray-800' : 'hover:bg-gray-50 dark:hover:bg-gray-800/50']"
                    truncate
                    @click="selectRange(range.duration)"
                />
              </div>
              <DatePicker v-model="state.range" @close="close"/>
            </div>
          </template>
        </UPopover>
      </UFormGroup>

      <UFormGroup label="包含内容" name="contentContains" :ui="{label:{base:'font-bold'}}">
        <!--
          微信输入法在 WebView 里长按退格做不到连续删除，只能一个字一个字点。
          给一个 ✕ 一键清空，比让人连按 10 次退格实在。
          enterkeyhint=search 让软键盘右下角显示「搜索」，配合 @keyup.enter。
        -->
        <UInput
          ref="contentInput"
          v-model="state.contentContains"
          placeholder="比如：南通"
          enterkeyhint="search"
          autocapitalize="off"
          autocorrect="off"
          spellcheck="false"
          @keyup.enter="reload"
        >
          <template #trailing>
            <UButton
              v-if="keyword"
              color="gray"
              variant="ghost"
              icon="i-heroicons-x-mark-20-solid"
              size="2xs"
              :padded="false"
              tabindex="-1"
              title="清空"
              @click="clearKeyword"
            />
          </template>
        </UInput>
      </UFormGroup>
      <UFormGroup label="包含标签" name="tagContains" :ui="{label:{base:'font-bold'}}">
        <USelectMenu multiple v-model="state.tags" searchable :options="tags">
          <template #label>
            <span v-if="state.tags && state.tags.length" class="truncate">{{ state.tags.join(', ') }}</span>
            <span v-else>选择标签</span>
          </template>
        </USelectMenu>
      </UFormGroup>
      <UFormGroup label="可见性" name="showType" :ui="{label:{base:'font-bold'}}">
        <USelectMenu v-model="state.showType"
                     :options="[{value:-1,label:'所有的'},{value:1,label:'公开的'},{value:0,label:'自己可见'}]"
                     option-attribute="label" value-attribute="value"/>
      </UFormGroup>
      <UButton class="my-2" :loading="searching" @click="reload">搜索</UButton>
    </div>

    <!--
      搜索结果为空时要说清楚"是按什么搜的、范围多大"。
      以前空结果和"还没搜"长得一样，用户会以为搜索没生效。
    -->
    <div
      v-if="!searching && memos.length === 0"
      class="px-4 py-6 text-center text-sm text-gray-400"
    >
      没有符合条件的朋友圈
      <template v-if="keyword">
        （关键字「{{ keyword }}」，
        {{ format(state.range.start, 'yyyy-MM-dd') }} 至 {{ format(state.range.end, 'yyyy-MM-dd') }}）
      </template>
      <div class="mt-3">
        <!-- variant 只认 solid/outline/ghost/link，写 soft 拿不到样式 -->
        <UButton size="xs" variant="outline" @click="searchAllTime">不限时间再搜一次</UButton>
      </div>
    </div>

    <div class="flex flex-col divide-y divide-[#C0BEBF]/20 ">
      <Memo v-bind:memo="m" v-for="m in memos" :key="m.id"/>
    </div>
    <div ref="loadMoreEle" class="text-xs text-center text-gray-500 py-2" @click="loadMore" v-if="hasNext">
      点击加载更多
    </div>
    <div class="text-xs text-center text-gray-500 py-2" @click="loadMore" v-else>
      已经到底啦
    </div>
  </div>
</template>

<script setup lang="ts">
import type {MemoVO, UserVO} from "~/types";
import {add, format, isSameDay, sub} from "date-fns";
import Memo from "~/components/Memo.vue";
import { memoChangedEvent, memoReloadEvent} from "~/event";
import {useElementVisibility} from '@vueuse/core'
import { toast } from "vue-sonner"
import { friendlyErrorMessage } from "~/utils"

const ranges = [
  {label: '一周内', duration: {days: 7}},
  {label: '一月内', duration: {days: 31}},
  {label: '三月内', duration: {days: 90}},
  {label: '本年', duration: {months: 12}},
  {label: '近三年', duration: {years: 3}},
]
const tags = ref<string[]>([])
const currentUser = useState<UserVO>('userinfo')
const searching = ref(false)
const contentInput = ref<any>(null)
const state = reactive({
  page: 1,
  size: 10,
  contentContains: "",
  tags: [] as string[],
  showType: -1,
  range: {
    start: sub(new Date(), {days: 31}),
    end: add(new Date(), {days: 1})
  }
})

/*
 * 关键字一律过这里再渲染 / 再发请求。
 *
 * 输入框清空时 UInput 有可能把 v-model 置成 null（不同版本行为不一致），
 * 模板里直接写 state.contentContains.trim() 就是一颗定时炸弹 ——
 * null.trim() 抛 TypeError，整个页面组件被卸载，只剩一片背景色。
 */
const keyword = computed(() => String(state.contentContains ?? "").trim())

/*
 * USelectMenu(multiple) 在「清空选择」时会把 v-model 置成 undefined，
 * 之后 state.tags.join(',') 直接抛 TypeError —— reload() 整个中断，
 * 界面上还留着上一次（未过滤）的列表，看起来就是「搜索没生效」。
 * 这里统一兜住，永远保持数组。
 */
watch(
  () => state.tags,
  (v) => {
    if (!Array.isArray(v)) state.tags = []
  },
  { deep: true },
)

function isRangeSelected(duration: Duration) {
  return isSameDay(state.range.start, sub(new Date(), duration)) && isSameDay(state.range.end, new Date())
}

function selectRange(duration: Duration) {
  state.range = {start: sub(new Date(), duration), end: new Date()}
}

const loadTags = async () => {
  const res = await useMyFetch<{
    tags: string[]
  }>("/tag/list")
  tags.value = res.tags
}


const loadMoreEle = ref(null)
const targetIsVisible = useElementVisibility(loadMoreEle)
watch(targetIsVisible, async (visible) => {
  if (visible) {
    await loadMore()
  }
})
const hasNext = ref(false)


const memos = ref<Array<MemoVO>>([])

/**
 * 从输入框 DOM 里再取一次值。
 *
 * 【v57 起因】同一组搜索条件，电脑浏览器正常，App 里却把全部朋友圈列出来。
 * 后端已用真实 token 直连验证：body 里带 contentContains 时 SQL 过滤是对的
 * （搜「南通」只回 id=43 一条），所以问题只可能出在「App 发出去的 body 里
 * 关键字是空字符串」。
 *
 * Android WebView + 中文输入法有一条已知路径：候选词「直接上屏」时只改了
 * input 的 value，没有派发 input 事件，v-model 收不到 —— 界面上明明写着
 * 「南通」，发给后端的却是空。每次搜索前从 DOM 补一次，绕开这个坑。
 */
const syncKeyword = () => {
  const root = contentInput.value?.$el as HTMLElement | undefined
  const el = (root?.querySelector?.("input") || null) as HTMLInputElement | null
  if (!el) return
  const v = (el.value || "").trim()
  if (v !== keyword.value) state.contentContains = v
}

/** 一键清空：微信输入法长按退格不连续，靠退格清词太受罪 */
const clearKeyword = async () => {
  state.contentContains = ""
  const root = contentInput.value?.$el as HTMLElement | undefined
  const el = root?.querySelector?.("input") as HTMLInputElement | null
  if (el) {
    el.value = ""
    el.focus()
  }
  await reload()
}

/* 请求序号：只认最后一次搜索的结果。
 * 以前用 `if (searching.value) return` 挡并发，结果是上一次请求还没回来时
 * 点「搜索」直接被吞掉，界面继续摆着全量列表 —— 看起来就是「搜索没生效」。 */
let reqSeq = 0

/** 没有超时的请求在弱网下会一直挂着，页面上就是「点了没反应」。 */
const withTimeout = <T>(p: Promise<T>, ms = 15000): Promise<T> =>
  Promise.race([
    p,
    new Promise<T>((_, reject) =>
      setTimeout(() => reject(new Error("搜索超时，请检查网络后重试")), ms),
    ),
  ])

onMounted(async () => {
  await loadTags()
  await reload()
})

/**
 * 组装查询参数。
 *
 * contentContains 一定要 trim：手机上长按/输入法很容易多带一个空格，
 * 后端是 `content like '% xx%'`，多一个空格就一条也搜不到 ——
 * 这也是「搜关键字失效」的常见来源之一。
 */
const buildQuery = () => ({
  page: state.page,
  size: state.size,
  start: state.range.start,
  end: state.range.end,
  contentContains: keyword.value,
  showType: state.showType,
  tag: (Array.isArray(state.tags) ? state.tags : []).join(','),
})

/**
 * 搜索接口地址。
 *
 * 关键字**同时**放进 query：body 走 JSON 是主通道，如果某台 WebView 的
 * body 没被后端解析出来，后端还能从 query 里捞回来，不至于静默退化成
 * 「返回全部朋友圈」。两条通道同一个值，不会互相打架。
 */
const listPath = (q: Record<string, any>) =>
  q.contentContains
    ? `/memo/list?contentContains=${encodeURIComponent(q.contentContains)}`
    : "/memo/list"

const reload = async () => {
  // 必须在组装 query 之前补一次 DOM 值（见 syncKeyword 的注释）
  syncKeyword()
  const seq = ++reqSeq
  state.page = 1
  searching.value = true

  // 先清空：请求失败时宁可看到「没有结果」，也不要继续摆着上一次的旧列表，
  // 那会让人以为搜索根本没生效。
  memos.value = []
  hasNext.value = false

  const q = buildQuery()
  try {
    const res = await withTimeout(
      useMyFetch<{
        list: Array<MemoVO>,
        total: number,
        hasNext: boolean
      }>(listPath(q), q),
    )
    if (seq !== reqSeq) return
    // 服务端已经保证 list 恒为数组，这里再兜一层：
    // 老版本后端在「零结果」时会把 list/total/hasNext 全部 omitempty 掉，
    // 返回 `data: {}`，直接把 undefined 塞进 memos 会让模板 `memos.length` 抛错，
    // 整页白掉。宁可显示 0 条，也不能崩。
    memos.value = Array.isArray(res.list) ? res.list : []
    hasNext.value = !!res.hasNext
  } catch (e: any) {
    if (seq !== reqSeq) return
    toast.error(friendlyErrorMessage(e, '搜索失败'))
  } finally {
    if (seq === reqSeq) searching.value = false
  }
}

/** 空结果时的兜底：把时间范围放到最大再搜一次（老朋友圈常常在 31 天以外） */
const searchAllTime = async () => {
  state.range = { start: new Date(2000, 0, 1), end: add(new Date(), { days: 1 }) }
  await reload()
}

const loadMore = async () => {
  // 正在搜索时翻页只会把新旧结果混在一起
  if (searching.value) return
  const seq = reqSeq
  state.page = state.page + 1
  const q = buildQuery()
  try {
    const res = await withTimeout(
      useMyFetch<{
        list: Array<MemoVO>,
        total: number,
        hasNext: boolean
      }>(listPath(q), q),
    )
    // 翻页途中又发起了一次搜索 —— 这批结果已经不属于当前条件了
    if (seq !== reqSeq) return
    memos.value = [...memos.value, ...(Array.isArray(res.list) ? res.list : [])]
    hasNext.value = !!res.hasNext
  } catch (e: any) {
    if (seq !== reqSeq) return
    state.page = state.page - 1
    toast.error(friendlyErrorMessage(e, '加载失败'))
  }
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

</style>