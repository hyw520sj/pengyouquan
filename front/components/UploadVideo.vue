<template>
  <UPopover :ui="{base:'w-[340px]'}" :popper="{ arrow: true }" mode="click">
    <UIcon name="i-carbon-video-player" class="cursor-pointer w-6 h-6"/>
    <template #panel="{close}">
      <!--
        面板必须「内部滚动 + 底部按钮常驻」。
        以前整块 p-4 一起撑高，B 站搜索框 + 结果列表 + 两个地址输入框
        在手机上早就超过一屏，确定按钮直接落在屏幕外面点不到 ——
        用户以为视频加进去了，其实一次都没提交，发出来的卡片里自然没有视频。
      -->
      <div class="p-4 flex flex-col gap-2 max-h-[72vh]">
        <div class="flex-1 min-h-0 overflow-y-auto pr-1 flex flex-col gap-2">
          <div v-if="props.value" class="text-[11px] rounded bg-green-50 dark:bg-green-900/30 text-green-700 dark:text-green-300 px-2 py-1 truncate">
            已添加{{ props.type === 'online' ? '视频' : props.type === 'bilibili' ? 'B站视频' : '视频' }}
          </div>
          <UTabs :items="items" class="w-full">
          <template #onlineUrl="{ item }">
            <div class="text-xs text-gray-400">搜索B站视频</div>
            <div class="flex gap-1">
              <UInput ref="keywordInput" type="text" size="sm" v-model="keyword" placeholder="关键词" class="flex-1"
                      @keydown.enter="doSearch"
                      @compositionstart="onCompositionStart"
                      @compositionend="onCompositionEnd"/>
              <UButton size="2xs" color="indigo" :loading="searching" @click="doSearch">搜索</UButton>
            </div>
            <div v-if="searched && !results.length" class="text-xs text-gray-400">没搜到结果</div>
            <div v-if="results.length" class="flex flex-col gap-1 max-h-[180px] overflow-auto">
              <div v-for="r in results" :key="r.id"
                   class="flex items-center gap-2 p-1 rounded cursor-pointer hover:bg-gray-100 dark:hover:bg-gray-800"
                   @click="pickVideo(r)">
                <img v-if="r.cover" :src="mediaImageUrl(r.cover)" alt="" loading="lazy"
                     class="w-10 h-7 rounded object-cover bg-gray-100 shrink-0"/>
                <div v-else class="w-10 h-7 rounded bg-gray-100 shrink-0"></div>
                <div class="min-w-0 flex-1">
                  <div class="text-xs truncate">{{ r.title }}</div>
                  <div class="text-[11px] text-gray-400 truncate">{{ r.sub }} · {{ r.note }}</div>
                </div>
              </div>
            </div>

            <div class="text-xs text-gray-400">嵌入b站视频</div>
            <UInput type="text" size="sm" v-model="bilibiliUrl">
              <template #leading>
                <svg xmlns="http://www.w3.org/2000/svg" x="0px" y="0px" width="24" height="24" viewBox="0 0 48 48">
                  <path fill="#1e88e5"
                        d="M36.5,12h-7.086l3.793-3.793c0.391-0.391,0.391-1.023,0-1.414s-1.023-0.391-1.414,0L26.586,12 h-5.172l-5.207-5.207c-0.391-0.391-1.023-0.391-1.414,0s-0.391,1.023,0,1.414L18.586,12H12.5C9.467,12,7,14.467,7,17.5v15 c0,3.033,2.467,5.5,5.5,5.5h2c0,0.829,0.671,1.5,1.5,1.5s1.5-0.671,1.5-1.5h14c0,0.829,0.671,1.5,1.5,1.5s1.5-0.671,1.5-1.5h2 c3.033,0,5.5-2.467,5.5-5.5v-15C42,14.467,39.533,12,36.5,12z M39,32.5c0,1.378-1.122,2.5-2.5,2.5h-24c-1.378,0-2.5-1.122-2.5-2.5 v-15c0-1.378,1.122-2.5,2.5-2.5h24c1.378,0,2.5,1.122,2.5,2.5V32.5z"></path>
                  <rect width="2.75" height="7.075" x="30.625" y="18.463" fill="#1e88e5"
                        transform="rotate(-71.567 32.001 22)"></rect>
                  <rect width="7.075" height="2.75" x="14.463" y="20.625" fill="#1e88e5"
                        transform="rotate(-18.432 17.998 21.997)"></rect>
                  <path fill="#1e88e5"
                        d="M28.033,27.526c-0.189,0.593-0.644,0.896-1.326,0.896c-0.076-0.013-0.139-0.013-0.24-0.025 c-0.013,0-0.05-0.013-0.063,0c-0.341-0.05-0.745-0.177-1.061-0.467c-0.366-0.265-0.808-0.745-0.947-1.477 c0,0-0.29,1.174-0.896,1.49c-0.076,0.05-0.164,0.114-0.253,0.164l-0.038,0.025c-0.303,0.164-0.682,0.265-1.086,0.278 c-0.568-0.051-0.947-0.328-1.136-0.821l-0.063-0.164l-1.427,0.656l0.05,0.139c0.467,1.124,1.465,1.768,2.74,1.768 c0.922,0,1.667-0.303,2.209-0.909c0.556,0.606,1.288,0.909,2.209,0.909c1.856,0,2.55-1.288,2.765-1.843l0.051-0.126l-1.427-0.657 L28.033,27.526z"></path>
                </svg>
              </template>
            </UInput>
            <div class="text-xs text-gray-400">嵌入Youtube站视频</div>
            <UInput type="text" size="sm" icon="i-carbon-video-player" v-model="youtubeUrl">
              <template #leading>
                <svg xmlns="http://www.w3.org/2000/svg" x="0px" y="0px" width="24" height="24" viewBox="0 0 48 48">
                  <path fill="#FF3D00"
                        d="M43.2,33.9c-0.4,2.1-2.1,3.7-4.2,4c-3.3,0.5-8.8,1.1-15,1.1c-6.1,0-11.6-0.6-15-1.1c-2.1-0.3-3.8-1.9-4.2-4C4.4,31.6,4,28.2,4,24c0-4.2,0.4-7.6,0.8-9.9c0.4-2.1,2.1-3.7,4.2-4C12.3,9.6,17.8,9,24,9c6.2,0,11.6,0.6,15,1.1c2.1,0.3,3.8,1.9,4.2,4c0.4,2.3,0.9,5.7,0.9,9.9C44,28.2,43.6,31.6,43.2,33.9z"></path>
                  <path fill="#FFF" d="M20 31L20 17 32 24z"></path>
                </svg>
              </template>
            </UInput>
          </template>
          
          <template #uploadVideo="{ item }">
            <div class="text-xs text-gray-400">上传视频</div>
            <UInput type="file" accept="video/*" size="sm" icon="i-heroicons-folder" @change="handleUploadVideo"/>
            <div class="text-xs text-gray-400">视频地址</div>
            <UInput type="text" size="sm" v-model="onlineUrl">
              <template #leading>
                <UIcon name="i-carbon-video-player" class="w-6 h-6"/>
              </template>
            </UInput>

            <!-- 封面帧：抓成功就地给个缩略图，用户能立刻确认"封面就是这一帧" -->
            <div v-if="posterUrl" class="flex items-center gap-2 pt-1">
              <img :src="mediaImageUrl(posterUrl)" alt="视频封面"
                   class="w-[72px] h-[44px] rounded object-cover bg-gray-100 dark:bg-gray-800 shrink-0"/>
              <span class="text-[11px] text-gray-400">已生成封面</span>
            </div>
            <p v-else-if="posterBusy" class="text-[11px] text-gray-400">正在生成封面…</p>

            <p v-if="filename" class="text-xs text-gray-400">正在上传({{ current }}/{{ total }})</p>
            <p v-if="filename" class="text-xs text-gray-400">{{ filename }}</p>
            <UProgress :value="progress" v-if="progress > 0" indicator/>
          </template>
        </UTabs>
        </div>

        <!-- 底栏：和滚动区分开，滚列表时它不会跟着走 -->
        <div class="shrink-0 pt-2 border-t border-gray-100 dark:border-gray-800">
          <UButtonGroup>
            <UButton @click="confirm(close)">确定</UButton>
            <UButton color="white" @click="reset()">清空</UButton>
          </UButtonGroup>
        </div>
      </div>
    </template>
  </UPopover>
</template>

<script setup lang="ts">
import type { Video, VideoType } from "~/types";
import { toast } from "vue-sonner";
import { useMyFetch, useUpload, mediaImageUrl } from "~/utils";
import { captureVideoFile, posterBlobToFile } from "~/utils/videothumb";

const props = withDefaults(
  defineProps<Video & { memoContent?: string; memoAt?: string; draft?: string }>(),
  {
    type: "youtube",
    value: ""
  }
)
const emit = defineEmits(['confirm'])

const youtubeUrl = ref('')
const bilibiliUrl = ref('')
const onlineUrl = ref('')
const progress = ref(0)
const filename = ref('')
const total = ref(0)
const current = ref(0)
/** 自动抓到的封面帧地址（v39）；抓失败就是空，列表里会退回播放图标 */
const posterUrl = ref('')
const posterBusy = ref(false)

const items = [{
  slot: 'uploadVideo',
  label: '本地'
}, {
  slot: 'onlineUrl',
  label: '在线'
}]

// ---------- B站搜索 ----------
// 搜到结果后直接把 embed 地址填进 bilibiliUrl，走原有 confirm 流程，不新增存储结构
type MediaItem = { id: string; title: string; sub?: string; cover?: string; note?: string; url?: string }
const keyword = ref('')
const results = ref<MediaItem[]>([])
const searching = ref(false)
const searched = ref(false)
const keywordInput = ref<any>(null)
// 中文输入法拼字期间不要发搜索；compositionend 有可能丢，用时间戳兜底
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

/**
 * 取真正要搜的关键词。
 * 和 Music.vue 同一个坑：弹层里的输入法可能丢 compositionend，
 * v-model 停在空串，输入框里却已经写着「拉拉」，一点搜索就报「请输入关键词」。
 * 所以先 blur 逼输入法提交，再用真实 DOM 值兜底。
 */
const keywordEl = () => {
  const inst: any = keywordInput.value
  return (inst?.inputRef ??
    inst?.$el?.querySelector?.('input') ??
    inst?.$el) as HTMLInputElement | undefined
}

const resolveKeyword = async () => {
  try {
    keywordEl()?.blur?.()
  } catch {
    /* 拿不到就走 DOM 兜底 */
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

const doSearch = async () => {
  if (composing.value && Date.now() - composingSince.value < 3000) return

  const q = await resolveKeyword()
  if (!q) {
    toast.error('请输入关键词')
    return
  }
  searching.value = true
  searched.value = false
  results.value = []
  try {
    results.value = (await useMyFetch<MediaItem[]>(
        `/memo/mediaSearch?type=video&q=${encodeURIComponent(q)}`
    )) || []
    searched.value = true
  } catch (e: any) {
    toast.error(e?.message || '搜索失败')
  } finally {
    searching.value = false
  }
}

const pickVideo = (item: MediaItem) => {
  bilibiliUrl.value = item.url || `https://player.bilibili.com/player.html?bvid=${item.id}`
  youtubeUrl.value = ''
  onlineUrl.value = ''
}

const youtubeUrlTemplateList = [
  {
    reg: /src=['"](?:https?:)?(?:\/)*([^'"]+)['"]/,
    template: 'https://@{placeholder}',
  },
  {
    reg: /v=([^&#]+)/,
    template: 'https://www.youtube.com/embed/@{placeholder}',
  },
  {
    reg: /youtu\.be\/([^\/\?]+)/,
    template: 'https://www.youtube.com/embed/@{placeholder}',
  },
]
const bilibiliUrlTemplateList = [
  {
    reg: /src=['"](?:https?:)?(?:\/)*([^'"]+)['"]/,
    template: 'https://@{placeholder}',
  },
  {
    reg: /av(\d+)/i,
    template: 'https://player.bilibili.com/player.html?aid=@{placeholder}',
  },
  {
    reg: /(bv[\w]+)/i,
    template: 'https://player.bilibili.com/player.html?bvid=@{placeholder}',
  },
]

watch(props, () => {
  if (props.type === 'youtube') {
    youtubeUrl.value = props.value
  } else if (props.type === 'bilibili') {
    bilibiliUrl.value = props.value
  } else if (props.type === 'online') {
    onlineUrl.value = props.value
  }
  // 编辑已有动态时把已经抓好的封面带出来，不要让它看起来像没生成过
  posterUrl.value = props.poster || ''
})

/**
 * v34：单个本地视频最大 500MB。
 *
 * 为什么不靠后端拦：手机上传是先把整个文件塞进 multipart 再发出去，
 * 等到服务端返回 413 时，用户已经白等了十几分钟流量，
 * 而且失败提示会落在"上传失败"这种看不出原因的地方。
 * 所以必须在选完文件、**发请求之前**就量一下 size（这一步是本地读取，0 延迟）。
 */
const MAX_VIDEO_BYTES = 500 * 1024 * 1024

const fmtSize = (bytes: number) => {
  if (bytes >= 1024 * 1024 * 1024) return `${(bytes / 1024 / 1024 / 1024).toFixed(1)}GB`
  if (bytes >= 1024 * 1024) return `${Math.round(bytes / 1024 / 1024)}MB`
  return `${Math.max(1, Math.round(bytes / 1024))}KB`
}

const handleUploadVideo = async (files: FileList) => {
  for (let i = 0; i < files.length; i++) {
    if (files[i].type.indexOf("video") < 0) {
      toast.error("只能上传视频文件");
      return
    }
  }

  // 体积预检：超限直接拦下，一个字节都不发
  const oversized: string[] = []
  for (let i = 0; i < files.length; i++) {
    if (files[i].size > MAX_VIDEO_BYTES) {
      oversized.push(`${files[i].name}（${fmtSize(files[i].size)}）`)
    }
  }
  if (oversized.length) {
    toast.error(`单个视频不能超过 500MB，以下文件已取消上传：${oversized.join("、")}`, {
      duration: 6000,
    })
    return
  }

  const uploadOpts = {
    content: props.memoContent,
    scene: "memo",
    at: props.memoAt,
    draft: props.draft,
  }

  // 抓封面帧是纯本地解码，和上传并行跑：视频大、传得久，封面早就等在一边了。
  // 只抓第一个文件 —— 一次选多个视频时，只有第一个会被采用（见上面的 onlineUrl）。
  posterUrl.value = ""
  const posterTask = files.length === 1
      ? captureVideoFile(files[0])
      : Promise.resolve(null as Blob | null)

  const result = await useUpload(files, (totalSize: number, index: number, name: string, p: number) => {
    progress.value = Math.round(p * 100)
    filename.value = name
    total.value = totalSize
    current.value = index
  }, uploadOpts)
  if (result.length) {
    toast.success("上传成功", { duration: 1500, id: "upload-ok" })
    onlineUrl.value = result[0]

    // 封面当普通图片再传一次。失败不影响视频本身 ——
    // 列表里会由 VideoPreview 首次查看时补帧。
    posterBusy.value = true
    try {
      const blob = await posterTask
      if (blob) {
        const up = await useUpload([posterBlobToFile(blob)], undefined, uploadOpts)
        if (up.length) posterUrl.value = up[0]
      }
    } catch {
      /* 静默：封面只是锦上添花 */
    } finally {
      posterBusy.value = false
    }
  } else {
    posterTask.catch(() => {})
  }
}

const emitUrl = (type: VideoType, value: string) => {
  if (type !== 'youtube') {
    youtubeUrl.value = ''
  }

  if (type !== 'bilibili') {
    bilibiliUrl.value = ''
  }

  if (type !== 'online') {
    onlineUrl.value = ''
  }

  emit('confirm', {
    type,
    value,
    // 封面帧只对本地视频有意义；B站/YouTube 用它们自己的封面
    poster: type === 'online' ? posterUrl.value : '',
  })
}

const confirm = (close: Function) => {
  if (bilibiliUrl.value.trim() && youtubeUrl.value.trim()) {
    toast.warning("请勿同时填写两个地址")
    return
  }

  if (bilibiliUrl.value.trim()) {
    if (bilibiliUrl.value.startsWith('https://player.bilibili.com/player.html')) {
      emitUrl('bilibili', bilibiliUrl.value)
      close()
      return
    }

    for (const bilibiliUrlTemplate of bilibiliUrlTemplateList) {
      const { reg, template } = bilibiliUrlTemplate
      const [_, matchedValue] = bilibiliUrl.value.match(reg) || []
      if (matchedValue) {
        const url = template.replace('@{placeholder}', matchedValue)
        emitUrl('bilibili', url)
        close()
        return
      }
    }

    toast.warning("无效的B站视频地址")
    return
  }

  if (youtubeUrl.value.trim()) {
    if (youtubeUrl.value.startsWith('https://www.youtube.com/embed')) {
      emitUrl('youtube', youtubeUrl.value)
      close()
      return
    }

    for (const youtubeUrlTemplate of youtubeUrlTemplateList) {
      const { reg, template } = youtubeUrlTemplate
      const [_, matchedValue] = youtubeUrl.value.match(reg) || []
      if (matchedValue) {
        const url = template.replace('@{placeholder}', matchedValue)
        emitUrl('youtube', url)
        close()
        return
      }
    }

    toast.warning("无效的Youtube视频地址")
    return
  }

  if (onlineUrl.value.trim()) {
    emitUrl('online', onlineUrl.value.trim())
    close()
    return
  }
}

const reset = () => {
  youtubeUrl.value = ''
  bilibiliUrl.value = ''
  onlineUrl.value = ''
  keyword.value = ''
  results.value = []
  searched.value = false
  posterUrl.value = ''
  posterBusy.value = false

  emit('confirm', {
    type: 'youtube',
    value: ""
  })
}


</script>

<style scoped></style>
