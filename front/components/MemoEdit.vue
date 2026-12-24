<template>
  <div class="px-4 space-y-2 mm-safe-pad">
    <div class="flex justify-between items-center pt-4 text-gray-600">
      <NuxtLink class="flex items-center" title="返回主页">
        <UIcon @click="onBack" name="i-carbon-chevron-left" class="w-5 h-5 cursor-pointer mr-4"/>
        <span v-if="$route.path==='/new'">新增内容</span>
        <span v-else>修改内容</span>
      </NuxtLink>
      <UButton @click="saveMemo" :class="isEmpty ? 'opacity-60' : ''">发表</UButton>
    </div>
    <div class="flex gap-2 text-lg text-gray-600 pt-4 ">
      <ExternalUrl v-model:favicon="state.externalFavicon" v-model:title="state.externalTitle"
                   v-model:url="state.externalUrl"/>

      <upload-image v-model:imgs="state.imgs" :content="state.content" :memo-at="state.createdAt" :draft="uploadDraft"/>
      <music v-bind="state.music" @confirm="updateMusic"/>
      <upload-video @confirm="handleVideo" v-bind="state.video" :memo-content="state.content" :memo-at="state.createdAt" :draft="uploadDraft"/>
      <douban-edit v-model:type="doubanType" v-model:data="doubanData"/>
      <UPopover :popper="{ arrow: true }" mode="click">
        <UIcon name="i-carbon-calendar" class="w-6 h-6" title="自定义时间"/>
        <template #panel="{close}">
          <DatePicker
            v-model="state.createdAt"
            mode="datetime"
            is24hr
            :time-accuracy="2"
            :rules="{ seconds: 0 }"
            @close="close"
          />
        </template>
      </UPopover>
      <UIcon name="i-carbon-text-clear-format" @click="reset" class="w-6 h-6 cursor-pointer" title="清空"></UIcon>
    </div>

    <div class="w-full" @contextmenu.prevent="onContextMenu">
      <div class="relative">
        <UTextarea ref="contentRef" v-model="state.content" :rows="8" autoresize padded autofocus/>
        <UIcon class="text-[#9fc84a] w-6 h-6 animate-bounce absolute right-2 bottom-1 cursor-pointer select-none" name="i-carbon-face-satisfied" @click="toggleEmoji"/>
      </div>

      <Emoji v-if="emojiShow" @selected="emojiSelected" @close="emojiShow=false"/>

      <!--
        标签输入（v48）。
        原来用的是 USelectMenu 的 creatable 模式：在 App 的 WebView 里下拉里
        只有一行「No options.」，新建项根本点不到，也没有任何"确定"，
        于是标签永远存不进去，下次自然也选不到。
        改成最朴素也最不会出错的形式：输入框 + 添加按钮 + 已选 chips。
      -->
      <div class="flex items-center gap-2 my-2">
        <UInput
          ref="tagInputRef"
          v-model="tagDraft"
          class="flex-1"
          placeholder="输入标签名，点「添加」或回车"
          maxlength="20"
          @keyup.enter="addTag"
        />
        <UButton size="sm" color="gray" variant="soft" @click="addTag">添加</UButton>
      </div>

      <!-- 已选标签：点 × 去掉 -->
      <div v-if="selectedLabel.length" class="flex flex-wrap items-center gap-1 mb-1">
        <span class="text-xs text-gray-400 mr-1">已选</span>
        <UBadge
          v-for="t in selectedLabel"
          :key="'sel-' + t"
          size="xs"
          color="primary"
          variant="solid"
          class="cursor-pointer"
          @click="removeTag(t)"
        >{{ t }} ×</UBadge>
      </div>

      <!--
        历史标签一览（v47）。
        原来只能长按（桌面右键）唤出一个小菜单来点标签 —— 手机上没有右键，
        等于这个功能在 App 里是死的。这里直接平铺出来，点一下就加上/去掉。
      -->
      <div v-if="existTags.length" class="flex flex-wrap items-center gap-1">
        <span class="text-xs text-gray-400 mr-1">历史标签</span>
        <UBadge
          v-for="t in existTags.slice(0, 15)"
          :key="t"
          size="xs"
          :color="selectedLabel.includes(t) ? 'primary' : 'gray'"
          variant="solid"
          class="cursor-pointer"
          @click="toggleTag(t)"
        >{{ t }}</UBadge>
      </div>

      <UContextMenu v-model="isOpen" :virtual-element="virtualElement">
        <div class="px-2 py-1 flex flex-col gap-2 text-xs">
          <div class="mb-2 text-gray-300">点击标签插入</div>
          <div v-for="(tag,index) in existTags" :key="index" class="cursor-pointer">
            <UBadge size="xs" color="gray" variant="solid" @click="clickTag(tag)">{{ tag }}</UBadge>
          </div>
        </div>
      </UContextMenu>
    </div>

    <div class="flex justify-between items-center">
      <div class="flex flex-row gap-1 items-center text-[#576b95] text-sm cursor-pointer">
        <UPopover :popper="{ arrow: true }" mode="click">
          <div class="flex items-center gap-1">
            <UIcon name="i-carbon-location"/>
            <span>{{ state.location ? locationLabel : '自定义位置' }}</span>
          </div>
          <template #panel="{close}">
            <div class="p-4">
              <UButtonGroup>
                <UInput v-model="state.location" placeholder="自定义位置,空格分隔"/>
                <UButton @click="close" color="white" variant="solid">关闭</UButton>
              </UButtonGroup>
            </div>
          </template>
        </UPopover>
      </div>

      <!--
        v48：公开 / 私密 竖排两个开关，**互斥**（永远有一个是开的）。
        以前只有一个「公开」开关：关掉之后这一行显示「私密 开」，
        用户看不出"现在到底是私密还是公开"，而且公开开着时中间又插了个
        「所有人可见」，看着像三个并列状态。
        现在：私密在上、公开在下，默认公开打开。
        两个开关绑的是同一个布尔值的正反两面，点哪个都会把另一个翻过去。
      -->
      <div class="flex flex-col items-end gap-1 text-gray-500 text-sm">
        <div class="flex items-center gap-2">
          <span>私密</span>
          <UToggle
            :model-value="!state.showType"
            @update:model-value="onPrivateToggle"
          />
        </div>
        <div class="flex items-center gap-2">
          <span>公开</span>
          <UToggle
            :model-value="state.showType"
            @update:model-value="onPublicToggle"
          />
        </div>

      <!--
        v47 可见范围：默认「所有人」，勾了分组就只给这些分组里的人看。
        只有「公开」时才有意义 —— 私密本身就是谁都不能看，再选分组没有交集。
        自己永远能看见自己发的，不用勾。
      -->
      <UPopover v-if="state.showType" mode="click" :popper="{ placement: 'bottom-end' }">
        <UButton
          size="xs"
          color="gray"
          variant="ghost"
          icon="i-carbon-user-multiple"
          :label="visibleLabel"
        />
        <template #panel>
          <div class="p-3 w-64 max-h-80 overflow-auto space-y-2">
            <div class="text-xs text-gray-400">谁可以看到这条朋友圈</div>

            <label class="flex items-center gap-2 text-sm cursor-pointer">
              <UCheckbox
                :model-value="state.visibleGroups.length === 0"
                @update:model-value="state.visibleGroups = []"
              />
              <span>所有人可见（默认）</span>
            </label>

            <label
              v-for="g in groups"
              :key="g.id"
              class="flex items-center gap-2 text-sm cursor-pointer"
            >
              <UCheckbox
                :model-value="state.visibleGroups.includes(g.id)"
                @update:model-value="toggleGroup(g.id)"
              />
              <span class="truncate">{{ g.name }}</span>
              <span class="text-xs text-gray-400 shrink-0">{{ g.detail.length }}人</span>
            </label>

            <div v-if="!groups.length" class="text-xs text-gray-400 leading-5">
              还没有分组。去「我的 → 设置 → 好友分组」先建一个，回来就能选了。
            </div>
          </div>
        </template>
      </UPopover>
      </div>
    </div>

    <div class="flex flex-col gap-2">
      <external-url-preview :favicon="state.externalFavicon" :title="state.externalTitle" :url="state.externalUrl"/>
      <upload-image-preview :imgs="state.imgs" @remove-image="handleRemoveImage" @drag-image="handleDragImage"/>
      <music-preview v-if="state.music && state.music.id && state.music.type && state.music.server"
                     v-bind="state.music"/>
      <douban-book-preview :book="doubanData" v-if="(doubanType === 'book' || doubanType === 'weread') && doubanData && doubanData.title"/>
      <douban-movie-preview :movie="doubanData" v-if="doubanType === 'movie' && doubanData&& doubanData.title"/>
      <video-preview-iframe v-if="['bilibili', 'youtube'].includes(state.video.type) && state.video.value" :url="state.video.value"/>
      <video-preview v-if="state.video.type === 'online' && state.video.value"
                     :url="state.video.value" :poster="state.video.poster"/>
    </div>
  </div>


</template>

<script setup lang="ts">
import {useMouse, useWindowScroll} from '@vueuse/core'
import type {
  DoubanBook,
  DoubanMovie,
  ExtDTO,
  MemoVO,
  MetingMusicServer,
  MetingMusicType,
  MusicDTO,
  Video,
  VideoType
} from "~/types";
import {toast} from "vue-sonner";
import UploadImage from "~/components/UploadImage.vue";
import Emoji from "~/components/Emoji.vue";
import dayjs from "dayjs";
import {metingApi, newUploadDraft} from "~/utils";
import { peekInputValue, readInputValue } from "~/utils/ime";
const doubanType = ref<'book' | 'movie' | 'weread'>('book')
const doubanData = ref<DoubanBook | DoubanMovie>({})
const contentRef = ref(null)
const props = defineProps<{ id?: number }>()

/**
 * 这条草稿的上传目录标识。
 * 正文为空时后端会把最后一级目录拼成「无标题_<draft>」，
 * 让「只发图片/只发音乐」的几条朋友圈不会挤进同一个无标题目录。
 * 一次编辑会话固定一个，多次上传仍落在同一个目录里。
 */
const uploadDraft = newUploadDraft()

/**
 * v34：本次编辑会话里新传上去的文件（图片 + 本地视频）。
 *
 * 为什么需要：上传是"选完立刻就传到服务器"的，文件已经落盘了；
 * 如果用户不发布、直接点返回或者清空，这些文件就没人引用，
 * 在 data/upload 里留下「无标题_14点30分05秒」这种空壳目录，
 * 一天编辑几次就攒一堆。以前完全没人清理。
 *
 * 打开「修改」页时已经在库里、被这条朋友圈引用的文件不算草稿，
 * 不会进这个集合，所以取消编辑不会把线上那条的图删掉。
 */
const draftUploads = new Set<string>()
/** 打开页面时就已经存在的上传文件（编辑旧内容），不视为草稿 */
let baselineUploads: string[] = []

const isLocalUpload = (p?: string) => !!p && p.startsWith("/upload/")

const trackUploads = (imgs?: string, videoValue?: string) => {
  for (const p of (imgs || "").split(",")) {
    const v = p.trim()
    if (!isLocalUpload(v)) continue
    if (baselineUploads.includes(v)) continue
    draftUploads.add(v)
  }
  const vv = (videoValue || "").trim()
  if (isLocalUpload(vv) && !baselineUploads.includes(vv)) draftUploads.add(vv)
}

/** 通知后端删掉这些「还没被任何朋友圈引用」的草稿文件 */
const discardDrafts = async () => {
  const paths = Array.from(draftUploads)
  if (!paths.length) return
  draftUploads.clear()
  try {
    await useMyFetch<{ removed: number }>("/file/discard", { paths })
  } catch {
    // 清理失败不该拦住用户离开，下次清理朋友圈时还能兜住
  }
}

/** 返回：先清草稿再走，避免留下空文件夹 */
const onBack = async () => {
  await discardDrafts()
  await navigateTo("/")
}

const defaultState = {
  id: props.id || 0,
  createdAt: '' as string,
  content: "",
  ext: "",
  pinned: false,
  showType: true,
  location: "",
  externalFavicon: "",
  externalTitle: "",
  externalUrl: "",
  imgs: "",
  music: {
    id: '',
    api: metingApi(),
    server: 'netease' as MetingMusicServer,
    type: 'song' as MetingMusicType
  },
  video: {
    type: 'youtube' as VideoType,
    value: "",
    // v39：本地视频的封面帧地址，上传时自动抓一帧
    poster: ""
  },
  doubanBook: {} as DoubanBook,
  doubanMovie: {} as DoubanMovie,
  tags: Array<string>(),
  // v47 可见分组：空数组 = 所有人可见
  visibleGroups: [] as number[],
}
const selectedTags = ref<Array<string>>([])
const selectedLabel = computed({
  get:()=>selectedTags.value,
  set:(labels:Array<string>)=>{
    const tempLabels = Array<string>()
    labels.map(label=>{
      // @ts-ignore
      if(typeof  label !== 'string'){
        // @ts-ignore
        label = label.label
      }
      tempLabels.push(label)
      if(!existTags.value.includes(label)){
        existTags.value.push(label)
      }
    })
    selectedTags.value = [...tempLabels]
    console.log('selectedTags',selectedTags.value)
  }
})
const state = reactive({
  ...defaultState
})
const existTags = ref<string[]>([])

/* ---------------- 好友分组（可见范围） ---------------- */

type GroupVO = {
  id: number
  name: string
  members: number[]
  detail: { id: number; username: string; nickname: string }[]
}

const groups = ref<GroupVO[]>([])

const visibleLabel = computed(() => {
  const n = state.visibleGroups.length
  if (!n) return '所有人可见'
  const name = groups.value.find((g) => g.id === state.visibleGroups[0])?.name || '分组'
  return n === 1 ? `仅「${name}」` : `仅 ${n} 个分组`
})

const toggleGroup = (id: number) => {
  const arr = state.visibleGroups || []
  state.visibleGroups = arr.includes(id)
    ? arr.filter((x) => x !== id)
    : [...arr, id]
}

/**
 * 公开 / 私密 互斥。
 *
 * 两个开关其实绑的是同一个布尔值（showType）的正反两面，
 * 所以无论点哪一个，另一个一定会跟着翻过去 —— 永远恰好有一个是开的。
 * 关掉「私密」= 打开「公开」，反之亦然。
 */
const onPublicToggle = (v: boolean) => {
  state.showType = !!v
}
const onPrivateToggle = (v: boolean) => {
  state.showType = !v
}

const loadGroups = async () => {
  try {
    const res = await useMyFetch<{ list: GroupVO[] }>('/group/list', {})
    groups.value = res.list || []
  } catch {
    // 分组拿不到不影响发朋友圈，只是选不了范围
    groups.value = []
  }
}

/** 点历史标签：已在选中列表里就去掉，否则加上 */
const toggleTag = (tag: string) => {
  const cur = selectedLabel.value || []
  selectedLabel.value = cur.includes(tag)
    ? cur.filter((x) => x !== tag)
    : [...cur, tag]
}

/* ---------------- 标签输入（v48） ---------------- */

const tagInputRef = ref()
const tagDraft = ref('')

/**
 * 加一个标签。
 *
 * 取值用 peekInputValue 直读 DOM：中文输入法的候选词经常没同步进 v-model，
 * 只信 tagDraft 会出现"输入框里明明写着字，却说没输入"（分组名那个 bug 同源）。
 * 直读拿不到才退回异步版（会 blur，尽量不走）。
 */
const addTag = async () => {
  let raw = peekInputValue(tagInputRef.value) || tagDraft.value || ''
  if (!raw.trim()) {
    raw = (await readInputValue(tagInputRef.value, tagDraft.value)) || ''
  }
  // 去掉用户可能手打的 # 和空白：标签存的是纯名字，不是 markdown
  const t = raw.replace(/^#+/, '').replace(/\s+/g, '').trim()
  if (!t) {
    toast.warning('先输入标签名')
    return
  }
  if (!selectedLabel.value.includes(t)) {
    selectedLabel.value = [...selectedLabel.value, t]
  }
  if (!existTags.value.includes(t)) {
    existTags.value = [...existTags.value, t]
  }
  tagDraft.value = ''
}

const removeTag = (t: string) => {
  selectedLabel.value = (selectedLabel.value || []).filter((x) => x !== t)
}

const reset = () => {
  // 先把手上的图/视频记进草稿清单，再清空，最后让后端回收
  trackUploads(state.imgs, state.video.value)
  Object.assign(state, defaultState)
  void discardDrafts()
}

// 上传是即时的（选完就落盘），所以每次 imgs / 本地视频变了都要记账
watch(
  () => [state.imgs, state.video.value] as const,
  ([imgs, video]) => trackUploads(imgs, video),
  { flush: "post" },
)

// 兜底：系统返回手势 / 直接路由离开也把草稿清掉（fire-and-forget，不阻塞）
onBeforeUnmount(() => {
  if (draftUploads.size) void discardDrafts()
})

const locationLabel = computed(() => {
  return state.location.split(" ").join(" · ")
})

const handleDragImage = (imgs: string[]) => {
  state.imgs = imgs.filter(Boolean).join(",")
}

const updateMusic = (music: MusicDTO) => {
  state.music.id = ""
  setTimeout(() => {
    Object.assign(state.music, music)
  }, 500)
}

const handleVideo = (video: Video) => {
  state.video = video
}

const {x, y} = useMouse()
const {y: windowY} = useWindowScroll()
const isOpen = ref(false)
const virtualElement = ref({getBoundingClientRect: () => ({})})

const handleRemoveImage = (index: number) => {
  const arr = state.imgs.split(",").filter(Boolean)
  arr.splice(index, 1)
  state.imgs = arr.join(",")
}

function onContextMenu() {
  if (existTags.value.length <= 0) {
    return
  }
  const top = unref(y) - unref(windowY)
  const left = unref(x)

  virtualElement.value.getBoundingClientRect = () => ({
    width: 0,
    height: 0,
    top,
    left
  })

  isOpen.value = true
}

const loadTags = async () => {
  const res = await useMyFetch<{
    tags: string[]
  }>("/tag/list")
  existTags.value = res.tags || []
}

const emojiShow = ref(false)

const toggleEmoji = () => {
  emojiShow.value = !emojiShow.value
}
const emojiSelected = (emoji: string) => {
  // 先从输入框真实 DOM 补读一遍：输入法丢 compositionend 时，
  // 正在拼的汉字还没进 state.content，直接拼 emoji 会把汉字整段清掉
  const ta = (contentRef.value as any)?.textarea as HTMLTextAreaElement | undefined
  const v = (ta?.value ?? "").toString()
  if (ta && v !== state.content) state.content = v
  state.content = state.content + emoji
}

const clickTag = (tag: string) => {
  isOpen.value = false;
  if (!selectedLabel.value.includes(tag)){
    if (selectedLabel.value) {
      selectedLabel.value = [...selectedLabel.value , tag]
    } else {
      selectedLabel.value = [tag]
    }
  }

  //@ts-ignore
  (contentRef.value?.textarea as HTMLTextAreaElement).focus()
}
onMounted(async () => {
  if (state.id > 0) {
    const res = await useMyFetch<MemoVO>('/memo/get?id=' + state.id)
    Object.assign(state, res)
    state.showType = res.showType === 1
    const ext = JSON.parse(res.ext) as ExtDTO
    Object.assign(state.music, ext.music)
    Object.assign(state.video, ext.video)
    // 微信读书的书也存进 doubanBook 这个槽位，靠 source 字段区分来源
    doubanType.value = ext.doubanBook && ext.doubanBook.title
        ? (ext.doubanBook.source === 'weread' ? 'weread' : 'book')
        : 'movie'
    doubanData.value = doubanType.value === 'movie' ? ext.doubanMovie : ext.doubanBook
    selectedLabel.value = res.tags ? res.tags.substring(0,res.tags.length-1).split(',') : []
    // 可见分组：后端存的是 "1,3" 这样的字符串，转成数组
    state.visibleGroups = (res.visibleGroups || "")
      .split(",")
      .map((s) => Number(s))
      .filter((n) => !!n)
    state.createdAt = dayjs(res.createdAt).format()
  }
  // 页面打开时就已经在库里的文件属于「线上已有内容」，不是草稿
  baselineUploads = [...state.imgs.split(","), state.video.value]
    .map((s) => (s || "").trim())
    .filter(Boolean)
  draftUploads.clear()
  await loadTags()
  await loadGroups()
  // v49：新建朋友圈时**默认不带任何标签**（用户明确要求"标签默认是去掉的状态"）。
  // 以前这里会 loadLastTags() 把上次的标签预选上，容易被误发出去。
  // 想打标签就自己输，历史标签仍在下方 chips 里点选。
})

// const keydown=(event:KeyboardEvent)=>{
//   if(event.key === '#'){
//     tagPopoverOpen.value = true
//   }
// }

/**
 * 是否是一条「什么都没有」的朋友圈。
 * 正文 / 图片 / 音乐 / 豆瓣书影 / 视频 / 外链，任意一项非空就不算空。
 */
const isEmpty = computed(() => {
  if ((state.content || "").trim()) return false
  if ((state.imgs || "").split(",").filter(Boolean).length > 0) return false
  if (state.music && state.music.id) return false
  if (state.video && state.video.value) return false
  if (doubanData.value && (doubanData.value as any).title) return false
  if ((state.externalUrl || "").trim()) return false
  return true
})

const saveMemo = async () => {
  // 关键修复：正文一定要以输入框真实内容为准。
  // Android 输入法在 WebView 里有概率丢 compositionend，Vue 就认为还在拼字、
  // 不把文字同步进 state.content —— 于是「文字 + 图片/视频」发出去只剩图片，
  // 文字整段丢掉。这里提交前先从 DOM 补读一次。
  // readInputValue 会先 blur（逼输入法把候选词落进 value）再读 DOM。
  const domText = await readInputValue(contentRef.value, state.content)
  if (domText) state.content = domText

  // 空朋友圈拦一下：后端也会拦，这里先给即时反馈
  if (isEmpty.value) {
    toast.error("朋友圈不能为空，写点文字或者配张图再发吧")
    return
  }

  // movie 走 doubanMovie，豆瓣读书和微信读书都走 doubanBook（用 source 区分来源）
  const doubanKey = doubanType.value === 'movie' ? 'doubanMovie' : 'doubanBook'

  // 落库前把封面还原成原始豆瓣地址。
  // 后端接口返回的 image 是 `/douban-image?url=...`（站内相对路径），
  // 直接存下来的话，App 里相对路径会打到 http://localhost 上变成 404，
  // 卡片只剩深色底。存原始地址、渲染时再包代理，换服务器也不会裂图。
  const doubanPayload: any = { ...(doubanData.value as any) }
  if (doubanPayload.image) {
    doubanPayload.image = unwrapDoubanImage(doubanPayload.image)
  }

  await useMyFetch('/memo/save', {
    id: state.id,
    content: state.content,
    ext: {
      music: state.music.id ? state.music : {},
      [doubanKey]: doubanPayload,
      video: state.video.value ? state.video : {},
    },
    pinned: state.pinned,
    showType: state.showType ? 1 : 0,
    externalFavicon: state.externalUrl ? state.externalFavicon : "",
    externalTitle: state.externalTitle,
    externalUrl: state.externalUrl,
    imgs: state.imgs.split(",").filter(Boolean),
    location: state.location,
    tags: selectedLabel.value,
    // 私密内容不需要分组（谁都看不到），统一按「所有人可见」落库，
    // 免得以后改回公开时意外带上一个早就忘了的分组
    visibleGroups: state.showType ? state.visibleGroups : [],
    createdAt: state.createdAt || dayjs().format(),
  })
  toast.success("保存成功!")
  // 新发的朋友圈：回首页应该看到最新一条，所以清掉滚动记忆让它回到顶部；
  // 修改已有内容则保留原位，不然改完一个字就被弹回顶部很难受。
  if (!state.id) clearScrollMemory('/')
  await navigateTo('/')
}

</script>

<style scoped>

</style>