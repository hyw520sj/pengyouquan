<template>
  <UPopover :ui="{base:'w-[350px] min-h-[350px]'}" :popper="{ arrow: true }" mode="click">
    <UIcon name="i-carbon-music" class="cursor-pointer w-6 h-6"/>
    <template #panel="{close}">
      <!--
        结构：外层固定高度 + 内部滚动区 + 底部常驻按钮。
        之前是一整块 max-h/overflow-auto，滚动歌曲列表时
        「预览 / 确定 / 清空」会被一起滚出可视区，手机上根本点不到。
        现在按钮在滚动区之外，永远贴着面板底部。
      -->
      <div class="p-4 flex flex-col gap-2 h-[540px] max-h-[72vh]">
        <div class="flex-1 min-h-0 overflow-y-auto flex flex-col gap-2 pr-1">
          <UTabs :items="items" class="w-full">
          <template #musicSearch="{ item }">
            <!--
              音源切换。列表来自后端 /memo/mediaPlatforms，
              新增/下线音源只改后端，前端不用跟着发版。
            -->
            <div v-if="platforms.length > 1" class="flex flex-wrap gap-1 mb-2">
              <button
                v-for="p in platforms"
                :key="p.key"
                type="button"
                class="text-xs px-2.5 py-1 rounded-full border transition-colors"
                :class="
                  p.key === platform
                    ? 'bg-indigo-500 text-white border-indigo-500'
                    : 'border-gray-300 text-gray-600 dark:text-gray-300 dark:border-gray-600'
                "
                @click="switchPlatform(p.key)"
              >
                {{ p.label }}
              </button>
            </div>

            <UFormGroup :label="`搜索${currentPlatformLabel}歌曲`" :ui="{label:{base:'font-bold'}}">
              <template #hint>
                <div class="text-xs text-gray-400">搜到后自动填好 ID</div>
              </template>
              <form class="flex gap-2" @submit.prevent="doSearch">
                <UInput
                  ref="keywordInput"
                  v-model="keyword"
                  placeholder="歌名 / 歌手"
                  class="flex-1"
                  @compositionstart="onCompositionStart"
                  @compositionend="onCompositionEnd"
                />
                <UButton type="submit" color="indigo" :loading="searching">搜索</UButton>
              </form>
            </UFormGroup>

            <div v-if="searched && !results.length" class="text-xs text-gray-400 py-2">
              没搜到结果，换个关键词试试
            </div>

            <div v-if="results.length" class="flex flex-col gap-1 max-h-[300px] overflow-auto">
              <div v-for="r in results" :key="r.id"
                   class="flex items-center gap-2 p-1.5 rounded cursor-pointer hover:bg-gray-100 dark:hover:bg-gray-800"
                   :class="String(r.id) === String(id) ? 'ring-1 ring-indigo-400' : ''"
                   @click="pick(r)">
                <img v-if="r.cover" :src="mediaImageUrl(r.cover)" alt="" loading="lazy"
                     class="w-9 h-9 rounded object-cover bg-gray-100 shrink-0"/>
                <div v-else class="w-9 h-9 rounded bg-gray-100 shrink-0"></div>
                <div class="min-w-0 flex-1">
                  <div class="text-sm truncate">
                    {{ r.title }}
                    <!-- VIP / 付费 / 已下架：能搜到但第三方音源多半取不到流，先提示一下 -->
                    <span v-if="r.vip"
                          class="ml-1 align-middle text-[10px] px-1 py-0.5 rounded bg-amber-100 text-amber-700 shrink-0">
                      付费
                    </span>
                  </div>
                  <div class="text-xs text-gray-400 truncate">{{ r.sub }} · {{ r.note }}</div>
                </div>
              </div>
            </div>

            <div v-if="results.length" class="text-[11px] text-gray-400">
              标「付费」的歌可能无法播放（第三方音源无版权），换一首免费版试试
            </div>

            <div v-if="id" class="text-xs text-gray-400">
              已选：{{ server }} / {{ type }} / {{ id }}
            </div>
          </template>

          <template #musicID="{ item }">
            <UFormGroup label="选择平台" :ui="{label:{base:'font-bold'}}">
              <template #hint>
                <div class="text-xs text-gray-400">
                  <ULink class="underline" target="_blank" to="https://github.com/metowolf/MetingJS">MetingJS文档</ULink>
                </div>
              </template>
              <USelectMenu v-model="server" :options="servers" value-attribute="value" option-attribute="label"
                          placeholder="选择平台"></USelectMenu>
            </UFormGroup>

            <UFormGroup label="选择类型" :ui="{label:{base:'font-bold'}}">
              <USelectMenu v-model="type" :options="types" value-attribute="value" option-attribute="label"
                          placeholder="选择平台"></USelectMenu>
            </UFormGroup>

            <UFormGroup label="ID" :ui="{label:{base:'font-bold'}}">
              <UInput v-model="id" placeholder="输入歌曲ID/播放列表ID/专辑ID"/>
            </UFormGroup>
          </template>
          <template #musicAPI="{ item }">
            <UFormGroup label="API接口地址" :ui="{label:{base:'font-bold'}}">
              <UInput v-model="api"/>
            </UFormGroup>
          </template>
        </UTabs>
        <MusicPreview v-if="previewing" :id="id" :server="server" :type="type" :api="api"/>
        </div>

        <!-- 常驻底栏：固定在滚动区外，滚歌不滚它 -->
        <div
          class="shrink-0 flex gap-2 pt-2 border-t border-gray-200 dark:border-gray-700"
        >
          <UButton color="indigo" variant="solid" @click="preview(close)" :disabled="previewLoading"
                   :loading="previewLoading">预览
          </UButton>
          <UButton @click="confirm(close)">确定</UButton>
          <UButton color="white" @click="reset(close)">清空</UButton>
        </div>
      </div>
    </template>
  </UPopover>
</template>

<script setup lang="ts">
import type {MetingMusicServer, MetingMusicType, MusicDTO} from "@/types"
import {toast} from "vue-sonner";
import {mediaImageUrl, metingApi, resolveMetingApi, useMyFetch, friendlyErrorMessage} from "~/utils";

const props = withDefaults(defineProps<MusicDTO>(), {
  id: "",
  server: "netease" as MetingMusicServer,
  type: "song" as MetingMusicType,
  // 实际值在 setup 里由 resolveMetingApi 按当前服务器补全，
  // 这里留空表示"用本服务的 /meting 代理"
  api: ""
})

const id = ref<string>(props.id)
const server = ref<MetingMusicServer>(props.server)
const type = ref<MetingMusicType>(props.type)
const api = ref<string>(resolveMetingApi(props.api))
const emit = defineEmits(['confirm'])
const items = [{
  slot: 'musicSearch',
  label: '搜索'
}, {
  slot: 'musicID',
  label: '在线音乐'
}, {
  slot: 'musicAPI',
  label: 'API接口'
}]

// ---------- 搜索 ----------
// 支持多音源：后端 /memo/mediaPlatforms 返回当前可用的平台，
// 搜到的结果直接带回 server，选中时按它填 Meting 的 server 参数。
// 音源之间是"互补"关系：某个平台限流 / 没版权时，换一个再搜。
type MediaItem = { id: string; title: string; sub?: string; cover?: string; note?: string; vip?: boolean; server?: string }
type MediaPlatform = { key: string; label: string }

const platforms = ref<MediaPlatform[]>([])
const platform = ref<string>('netease')
const keyword = ref('')
const results = ref<MediaItem[]>([])
const searching = ref(false)
const searched = ref(false)
// 中文输入法拼字过程中不要触发搜索
const composing = ref(false)
// compositionstart 的时间点：用来识别"compositionend 丢了"的输入法
const composingSince = ref(0)
const keywordInput = ref<any>(null)

const onCompositionStart = () => {
  composing.value = true
  composingSince.value = Date.now()
}

const onCompositionEnd = () => {
  composing.value = false
  composingSince.value = 0
}

/**
 * 取真正要搜的关键词。
 *
 * 坑：在 UPopover 的弹层里（尤其是 App 的 WebView），
 * Android 输入法偶尔会丢掉 compositionend 事件，Vue 就一直认为还在拼字、
 * 不肯把新文字同步到 v-model —— 输入框里明明写着「王力宏」，
 * keyword.value 却还是空串，一点搜索就弹「请输入歌名或歌手」。
 *
 * 兜底分三步：
 *   1. 先 blur，逼输入法把候选词提交掉；
 *   2. 等一拍让 v-model 落定；
 *   3. 还不行就直接读输入框的真实 DOM 值。
 */
const keywordEl = () => {
  const inst: any = keywordInput.value
  return (inst?.inputRef ??
    inst?.$el?.querySelector?.('input') ??
    inst?.$el) as HTMLInputElement | undefined
}

const resolveKeyword = async () => {
  // 先 blur 真实 DOM 元素：UInput 组件本身不一定暴露 blur，
  // 但输入法只认焦点元素，blur 掉它才会把候选词提交进 value。
  try {
    keywordEl()?.blur?.()
  } catch {
    /* 拿不到就跳过，下面还有 DOM 兜底 */
  }
  composing.value = false
  composingSince.value = 0
  await nextTick()

  const domVal = (keywordEl()?.value || '').trim()
  const modelVal = (keyword.value || '').trim()

  const q = domVal || modelVal
  if (q && q !== keyword.value) keyword.value = q
  return q
}

const currentPlatformLabel = computed(
  () => platforms.value.find(p => p.key === platform.value)?.label || '音乐',
)

const loadPlatforms = async () => {
  try {
    const list = await useMyFetch<MediaPlatform[]>('/memo/mediaPlatforms', {})
    if (Array.isArray(list) && list.length) {
      platforms.value = list
      // 默认平台如果不在列表里（后端换了默认值），落到第一个
      if (!list.some(p => p.key === platform.value)) {
        platform.value = list[0].key
      }
    }
  } catch {
    // 拿不到列表就退回网易云单平台，不影响搜索
  }
}

const switchPlatform = (key: string) => {
  if (platform.value === key) return
  platform.value = key
  // 换音源后旧结果没有意义，直接清空，避免误选到别的平台的 ID
  results.value = []
  searched.value = false
}

onMounted(loadPlatforms)

const doSearch = async () => {
  // 输入法拼字时按回车只是「确认候选词」，这时候不该发搜索。
  // 但 compositionend 有可能永远收不到（部分输入法 + WebView），
  // 超过 3 秒就当它已经结束，不要把用户永久卡在这一步。
  if (composing.value && Date.now() - composingSince.value < 3000) return

  const q = await resolveKeyword()
  if (!q) {
    toast.error('请输入歌名或歌手')
    return
  }
  searching.value = true
  searched.value = false
  results.value = []
  try {
    results.value = (await useMyFetch<MediaItem[]>(
        `/memo/mediaSearch?type=music&platform=${encodeURIComponent(platform.value)}&q=${encodeURIComponent(q)}`
    )) || []
    searched.value = true
  } catch (e: any) {
    toast.error(friendlyErrorMessage(e, '搜索失败，换个音源试试'))
  } finally {
    searching.value = false
  }
}

// 选中结果后把平台/类型/ID 一并填好，用户直接点「预览」或「确定」
const pick = (item: MediaItem) => {
  // server 以结果自带的为准（不同平台的 ID 不能混用）
  server.value = (item.server || platform.value) as MetingMusicServer
  type.value = 'song' as MetingMusicType
  id.value = String(item.id)
  // 老数据里可能还是失效的公共实例地址，选歌时顺手校正
  api.value = resolveMetingApi(api.value)
  previewing.value = false
}

watch(props, () => {
  id.value = props.id
  server.value = props.server
  type.value = props.type
  api.value = resolveMetingApi(props.api)
})

const previewing = ref(false)
const previewLoading = ref(false)
const preview = (close: Function) => {
  if (!server.value || !api.value || !id.value || !type.value) {
    toast.error("请完整填写所需信息")
    return
  }
  previewing.value = false
  previewLoading.value = true
  setTimeout(() => {
    previewing.value = true
    previewLoading.value = false
  }, 500)
}
const confirm = (close: Function) => {
  emit('confirm', {
    id: id.value,
    server: server.value,
    type: type.value,
    api: api.value
  })
  close()
}
const reset = (close: Function) => {
  previewing.value = false
  keyword.value = ''
  results.value = []
  searched.value = false
  id.value = ""
  server.value = "netease" as MetingMusicServer
  type.value = "song" as MetingMusicType
  api.value = metingApi()
  emit('confirm', {
    id: id.value,
    server: server.value,
    type: type.value,
    api: api.value
  })
  close()
}
const servers = ref([{
  value: "netease",
  label: "网易云音乐",
}, {
  value: "tencent",
  label: "QQ音乐",
}, {
  value: "kugou",
  label: "酷狗音乐",
}, {
  value: "xiami",
  label: "虾米音乐",
}, {
  value: "baidu",
  label: "百度音乐",
},])

const types = ref([{
  value: "song",
  label: "歌曲",
}, {
  value: "playlist",
  label: "播放列表",
}, {
  value: "album",
  label: "专辑",
}, {
  value: "search",
  label: "搜索",
}, {
  value: "artist",
  label: "艺术家",
},])
</script>

<style scoped>

</style>