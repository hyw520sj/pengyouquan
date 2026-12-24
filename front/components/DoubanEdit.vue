<template>
  <UPopover :ui="{base:'w-[340px]'}" :popper="{ arrow: true }" mode="click">
    <!-- 豆瓣绿底白字，深浅色主题下都清晰可见；原来的透明 SVG 在白底上几乎看不见 -->
    <span
      class="w-6 h-6 rounded-[5px] bg-[#00b51d] text-white text-[13px] font-bold leading-6 text-center select-none cursor-pointer"
      title="添加豆瓣读书 / 豆瓣电影 / 微信读书"
    >豆</span>

    <template #panel="{close}">
      <div class="p-4 flex flex-col gap-2">
        <URadioGroup
            v-model="type"
            :options="[
              { value: 'book', label: '豆瓣读书' },
              { value: 'movie', label: '豆瓣电影' },
              { value: 'weread', label: '微信读书' },
            ]"
        />

        <UButtonGroup>
          <UInput
              ref="keywordInput"
              v-model="keyword"
              size="sm"
              :placeholder="type === 'weread' ? '输入书名，回车搜索' : '输入书名或片名，回车搜索'"
              @compositionstart="onCompositionStart"
              @compositionend="onCompositionEnd"
              @keyup.enter="doSearch"
          />
          <UButton
              color="white"
              variant="solid"
              :loading="searching"
              :disabled="searching"
              @click="doSearch"
          >搜索</UButton>
        </UButtonGroup>

        <!-- 搜索中 -->
        <div v-if="searching" class="text-xs text-gray-400 text-center py-4">正在搜索…</div>

        <!-- 结果列表 -->
        <div
            v-else-if="results.length"
            class="max-h-[240px] overflow-y-auto flex flex-col gap-1 border border-gray-200 dark:border-gray-700 rounded"
        >
          <div
              v-for="item in results"
              :key="item.id"
              class="flex gap-2 items-center p-2 cursor-pointer hover:bg-gray-100 dark:hover:bg-gray-700"
              @click="pick(item)"
          >
            <img
                v-if="item.image"
                :src="doubanImg(item.image)"
                class="w-8 h-11 object-cover rounded shrink-0 bg-gray-200"
                referrerpolicy="no-referrer"
                alt=""
            />
            <div class="flex-1 min-w-0">
              <div class="text-sm truncate">{{ item.title }}</div>
              <div class="text-xs text-gray-400 truncate">
                <span v-if="item.year">{{ item.year }}</span>
                <span v-if="item.subTitle" class="ml-1">{{ item.subTitle }}</span>
              </div>
            </div>
          </div>
        </div>

        <div v-else-if="searched" class="text-xs text-gray-400 text-center py-3">
          没有搜到结果，换个关键词试试
        </div>

        <template v-if="type !== 'weread'">
          <div class="text-[11px] text-gray-400">搜不到时可直接输入豆瓣 ID：</div>
          <UButtonGroup>
            <UInput v-model="manualId" size="sm" placeholder="例如 26266893"/>
            <UButton
                color="white"
                variant="solid"
                :loading="pending"
                :disabled="pending"
                @click="pickById(manualId)"
            >确定</UButton>
          </UButtonGroup>
        </template>
        <div v-else class="text-[11px] text-gray-400">
          选中后卡片上会多一个「微信读书」按钮，手机上点它直接跳到微信读书里这本书
        </div>

        <div class="w-fit pt-1">
          <UButton color="white" variant="solid" @click="reset(close)">清空并关闭</UButton>
        </div>
      </div>
    </template>
  </UPopover>
</template>

<script setup lang="ts">
import {toast} from "vue-sonner";
import type {DoubanBook, DoubanMovie} from "~/types";
// 豆瓣图片有防盗链，必须走服务端代理，直连一定裂图
import {doubanImageUrl as doubanImg} from "~/utils";

type SuggestItem = {
  id: string
  title: string
  subTitle?: string
  year?: string
  image?: string
}

const type = defineModel<'book' | 'movie' | 'weread'>('type')
const data = defineModel<DoubanBook | DoubanMovie>('data', {
  default: {id: ""}
})

const keyword = ref('')
const manualId = ref('')
const results = ref<SuggestItem[]>([])
const searching = ref(false)
const pending = ref(false)
const searched = ref(false)

// ---------- 中文输入法兜底 ----------
// 和音乐搜索同一个坑：UPopover 弹层里 Android 输入法可能丢 compositionend，
// Vue 认为还在拼字、不把候选词同步进 v-model，
// 输入框里有「三体」但 keyword.value 是空串 → 一点搜索就弹「请输入书名」。
const keywordInput = ref<any>(null)
const composing = ref(false)
const composingSince = ref(0)

const onCompositionStart = () => {
  composing.value = true
  composingSince.value = Date.now()
}

const onCompositionEnd = () => {
  composing.value = false
  composingSince.value = 0
}

/** 取真实关键词：先 blur 逼输入法提交，再读 DOM，最后才用 v-model */
const resolveKeyword = async () => {
  const q = await readInputValue(keywordInput.value, keyword.value)
  composing.value = false
  composingSince.value = 0
  if (q && q !== keyword.value) keyword.value = q
  return q
}

// 微信读书的搜索结果本身就带全了（书名/作者/封面/简介/bookId），
// 选中的时候不用再请求一次详情，这里按 id 存一份完整数据备用
const wereadMap = ref<Record<string, DoubanBook>>({})

const doSearch = async () => {
  // 拼字中按回车只是确认候选词，不发搜索；
  // 但 compositionend 有可能永远收不到，超过 3 秒就当它结束了
  if (composing.value && Date.now() - composingSince.value < 3000) return

  const q = await resolveKeyword()
  if (!q) {
    toast.error(type.value === 'weread' ? '请输入书名' : '请输入书名或片名')
    return
  }
  searching.value = true
  searched.value = false
  results.value = []
  wereadMap.value = {}

  // 微信读书走自己的接口：返回的就是完整的图书卡片数据
  if (type.value === 'weread') {
    try {
      const books = (await useMyFetch<DoubanBook[]>(
          `/memo/wereadSearch?q=${encodeURIComponent(q)}`
      )) || []
      const map: Record<string, DoubanBook> = {}
      results.value = books.map((b) => {
        const id = String(b.wereadId || b.id || '')
        map[id] = b
        return {id, title: b.title || '', subTitle: b.author, image: b.image}
      })
      wereadMap.value = map
      searched.value = true
    } catch (e: any) {
      toast.error(e?.message || '微信读书搜索失败')
    } finally {
      searching.value = false
    }
    return
  }

  try {
    results.value = (await useMyFetch<SuggestItem[]>(
        `/memo/doubanSearch?type=${type.value}&q=${encodeURIComponent(q)}`
    )) || []
    searched.value = true
  } catch (e: any) {
    toast.error(e?.message || '搜索失败')
  } finally {
    searching.value = false
  }
}

const pickById = async (id: string, close?: Function) => {
  const trimmed = String(id || '').trim()
  if (!/^\d{1,12}$/.test(trimmed)) {
    toast.error('豆瓣 ID 只能是数字')
    return
  }
  pending.value = true
  try {
    const res = await useMyFetch<DoubanBook | DoubanMovie>(
        `/memo/doubanDetail?type=${type.value}&id=${trimmed}`
    )
    Object.assign(data.value, res)
    toast.success('已添加')
    close?.()
  } catch (e: any) {
    toast.error(e?.message || '获取失败')
  } finally {
    pending.value = false
  }
}

const pick = async (item: SuggestItem) => {
  // 微信读书：数据已经在手上了，直接填，省一次往返
  if (type.value === 'weread') {
    const book = wereadMap.value[item.id]
    if (book) {
      Object.assign(data.value, book)
      toast.success('已添加')
    }
    return
  }
  await pickById(item.id)
}

const reset = (close: Function) => {
  type.value = 'book'
  data.value = {id: ""}
  keyword.value = ''
  manualId.value = ''
  results.value = []
  wereadMap.value = {}
  searched.value = false
  close()
}
</script>
