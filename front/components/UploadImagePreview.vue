<template>
  <!-- 编辑态：可拖拽排序、可删除 -->
  <div
    v-if="isEditing && images.length > 0"
    ref="el"
    class="grid gap-2"
    :style="gridStyle"
  >
    <div
      v-for="(img, i) in images"
      :key="img.id"
      class="relative"
      :class="
        images.length === 1 ? 'full-cover-image-single' : 'full-cover-image-mult'
      "
    >
      <!-- 服务器地址可能是 App 里配置的外网地址，所有资源都要过 assetUrl -->
      <img :src="assetUrl(img.url)" class="cursor-move rounded" alt="" />
      <div
        class="absolute top-0 right-0 px-1 bg-white dark:bg-gray-900 m-2 rounded hover:text-red-500 cursor-pointer"
        @click="removeImage(i)"
      >
        <UIcon name="i-carbon-trash-can" />
      </div>
    </div>
  </div>

  <!-- 展示态：点击看大图 -->
  <template v-else-if="imageConfigs && imageConfigs.length">
    <MyFancyBox :style="gridStyle">
      <div
        v-for="(imageConfig, z) in visibleConfigs"
        :key="z"
        :href="bigHref(imageConfig)"
        :data-orig="imageConfig.previewUrl ? assetUrl(imageConfig.url) : ''"
        :data-save-url="assetUrl(imageConfig.url)"
        :data-preview="imageConfig.previewUrl ? assetUrl(imageConfig.previewUrl) : ''"
        :data-live="imageConfig.liveUrl ? assetUrl(imageConfig.liveUrl) : ''"
        :data-media-index="z + 1"
        class="mm-cell"
        :class="
          cellCount === 1 ? 'full-cover-image-single' : 'full-cover-image-mult'
        "
        @click="warmBig(imageConfig)"
      >
        <!--
          图源走本地缓存：第一次 fetch 下来就落盘（只下一次，不额外耗流量），
          之后离线也能看。还没拿到 blob 时用浅色占位，
          不要先渲染网络地址——那会让同一张图下载两遍。
        -->
        <!--
          data-save-url 是「长按保存」的权威地址：远端原图。
          下面 <img> 的 src 往往是缓存下来的 blob: objectURL，
          DownloadManager 不认识 blob:，拿它去保存必然失败 ——
          这就是「长按小图保存报错」的根因。保存逻辑优先读这个属性。
          data-media-index 用来区分同一条朋友圈里的 图片1 / 图片2。
        -->
        <img
          v-if="displaySrc(imageConfig.thumbUrl)"
          class="cursor-zoom-in rounded"
          :src="displaySrc(imageConfig.thumbUrl)"
          :data-save-url="assetUrl(imageConfig.url)"
          :data-preview="imageConfig.previewUrl ? assetUrl(imageConfig.previewUrl) : ''"
          :data-media-index="z + 1"
          alt=""
          loading="lazy"
          @error="onThumbError($event, imageConfig)"
        />
        <div v-else class="img-placeholder rounded" aria-hidden="true"></div>

        <!-- 超过 16 张时，第 16 格右上角挂个「+N」 -->
        <span v-if="overflowCount > 0 && z === MAX_CELLS - 1" class="img-more">
          +{{ overflowCount }}
        </span>
      </div>
    </MyFancyBox>
  </template>
</template>

<script setup lang="ts">
import { useSortable } from "@vueuse/integrations/useSortable";
import { assetUrl } from "~/utils";
import { cachedMediaSrc, peekMediaSrc, warmMedia } from "~/utils/cache";

interface ImgConfig {
  id: number;
  url: string;
  thumbUrl: string;
  /** 大图默认加载的压缩版（后端 /preview 产出）；没有就该看原图 */
  previewUrl?: string;
  /**
   * 实况照片附带的短片（v60）。
   * 有值 = 这张图能"动"，大图左下角会出现「实况」按钮。
   * 由后端识别（安卓动态照片就是 JPEG 尾部追加的那段 MP4）。
   */
  liveUrl?: string;
}

const route = useRoute();
const el = ref(null);
const props = defineProps<{ imgs?: string; imgConfigs?: ImgConfig[] }>();
const emit = defineEmits(["removeImage", "dragImage"]);

/**
 * 宫格上限：4 × 4 = 16 格。
 * 超过 16 张只展示前 16 张，第 16 格盖一个「+N」角标。
 */
const MAX_CELLS = 16;

const images = ref<ImgConfig[]>([]);
const imageConfigs = ref<ImgConfig[]>([]);

const isEditing = computed(
  () =>
    route.path.startsWith("/new") || route.path.startsWith("/edit"),
);

/** 真正铺在格子里的那部分 */
const visibleConfigs = computed(() => imageConfigs.value.slice(0, MAX_CELLS));
const overflowCount = computed(() =>
  Math.max(0, imageConfigs.value.length - MAX_CELLS),
);

/**
 * 决定宫格列数的数量。
 *
 * 这里以前读的是 `images.length`（来自 props.imgs 的逗号串），
 * 而实际渲染的是 `imageConfigs` —— 两者一旦不一致就会算错列数。
 * 现在按「屏幕上真正有多少格」来算。
 */
const cellCount = computed(() => {
  if (isEditing.value) return images.value.length;
  const n = visibleConfigs.value.length;
  return n || images.value.length;
});

// 缩略图 404 时退回「预览图」而不是原图（只退一次，避免死循环）
//
// 为什么不是原图：老数据、以及被搬过目录的视频封面，_thumb 经常缺失。
// 以前直接退原图，一张 5MB 的照片就这么进了宫格 —— 一屏 9 张就是几十兆，
// 用户看到的就是「列表半天出不来、流量莫名其妙少了」。
// 预览图是原分辨率 + JPEG q20，视觉上够用，体积只有原图的 8%~20%。
const onThumbError = (e: Event, config: { previewUrl?: string; url: string }) => {
  const target = e.target as HTMLImageElement;
  if (!target || target.dataset.fallback) return;
  target.dataset.fallback = "1";

  /*
   * v52：回退也要走缓存层。
   *
   * 以前这里直接 `target.src = 远端地址`，等于绕开了整层缓存 ——
   * 每次重新渲染/滚动回来，浏览器都要为这张"没有缩略图的老图"再发一次请求，
   * 而且是**原图**（几 MB）。用户看到的「有流量波动、图片还要等一下」就是它。
   * 现在先问本地，命中就直接用 blob，未命中才联网并且顺手落盘。
   */
  const abs = assetUrl(config.previewUrl || config.url);
  const kind = config.previewUrl ? "preview" : "orig";
  void cachedMediaSrc(abs, kind).then((src) => {
    if (src) target.src = src;
  });
};

/* ------------------------------------------------------------------
 * 图片本地缓存
 *
 * key 用**绝对地址**（assetUrl 之后），因为缓存是按 URL 存的，
 * 换服务器后相对路径会指向另一张图，用相对路径做 key 会串。
 * ------------------------------------------------------------------ */

/** 绝对地址 → 可渲染地址（objectURL 或回退的网络地址） */
const resolved = reactive(new Map<string, string>());
/** 正在解析中的地址，防止同一张图并发触发多次下载 */
const resolving = reactive(new Set<string>());

const displaySrc = (raw?: string) => {
  if (!raw) return "";
  const abs = assetUrl(raw);

  // 内存里已经有 objectURL：最快路径，滚动不闪
  const mem = peekMediaSrc(abs);
  if (mem) return mem;

  const ready = resolved.get(abs);
  if (ready) return ready;

  if (!resolving.has(abs)) {
    resolving.add(abs);
    void cachedMediaSrc(abs, "thumb").then((src) => {
      resolved.set(abs, src || abs);
      resolving.delete(abs);
    });
  }
  // 还没好就先占位。这里刻意不返回网络地址：
  // 返回了 <img> 就会自己下一次，我们的 fetch 又下一次，等于双倍流量。
  return "";
};

/**
 * 点开大图用的地址（v50）。
 *
 * 有本地缓存就返回 blob（零请求、零等待），
 * 没有就先给网络地址 —— 保证点了立刻能看，同时下面 warmBig 会把内容补进缓存，
 * 第二次点就命中本地了。
 *
 * 注意不能反过来「先异步下载再打开」：preview 有几百 KB，
 * 弱网下会变成"点了没反应"。
 */
const bigHref = (config: { previewUrl?: string; url: string }) => {
  const abs = assetUrl(config.previewUrl || config.url);
  return peekMediaSrc(abs) || abs;
};

/**
 * 点开大图时顺手把这张 preview 落盘。
 *
 * 此刻图片已经由 Fancybox 加载过，fetch 会直接命中浏览器 HTTP 缓存，
 * **不额外消耗流量**，只是把那份数据复制进 IndexedDB。
 */
const warmBig = (config: { previewUrl?: string; url: string }) => {
  warmMedia(assetUrl(config.previewUrl || config.url), "preview");
};

// 注意：这里必须保存「原始相对路径」，加服务器前缀只在渲染时做，
// 否则会把绝对地址写进 memo.imgs，换服务器后就全废了。
watchEffect(() => {
  images.value = (props.imgs || "")
    .split(",")
    .filter(Boolean)
    .map((img) => ({ id: Math.random(), url: img, thumbUrl: img }));
});

watchEffect(() => {
  imageConfigs.value = (props.imgConfigs || []).map((imgConfig) => ({
    ...imgConfig,
    id: Math.random(),
  }));
});

watchEffect(() => {
  emit(
    "dragImage",
    images.value.map((img) => img.url),
  );
});

const removeImage = async (index: number) => {
  emit("removeImage", index);
};

onMounted(() => {
  if (isEditing.value) {
    setTimeout(() => {
      useSortable(el, images);
    }, 500);
  }
});

/**
 * 宫格布局。
 *
 * 1 张   → 单图大图（限宽 60%）
 * 2 张   → 2 列
 * 3 张   → 3 列
 * 4 张   → 2 × 2
 * 5~9 张 → 3 列
 * ≥10 张 → 4 列（最多 16 格，即 4 × 4）
 *
 * 每格自己保持 1:1，容器不再写死 aspect-ratio ——
 * 写死之后行数一变高度就不对。
 */
const gridStyle = computed(() => {
  const n = cellCount.value;
  let cols = 3;
  let extra = "";
  if (n <= 1) {
    cols = 1;
    extra = "max-width:min(60%, 420px);";
  } else if (n === 2) {
    cols = 2;
  } else if (n === 3) {
    cols = 3;
  } else if (n === 4) {
    cols = 2;
  } else if (n <= 9) {
    cols = 3;
  } else {
    cols = 4;
  }
  return `max-width:100%; display:grid; gap:0.4rem; align-items:start; grid-template-columns:repeat(${cols},1fr); ${extra}`;
});
</script>

<style scoped>
/* 缓存取图期间占位：浅灰底，尺寸跟着父容器的 aspect-ratio 走，不会跳动 */
.img-placeholder {
  width: 100%;
  height: 100%;
  min-height: 80px;
  background: linear-gradient(100deg, #f1f3f5 30%, #e9ecef 50%, #f1f3f5 70%);
  background-size: 200% 100%;
  animation: img-shimmer 1.2s ease-in-out infinite;
}

@keyframes img-shimmer {
  0% {
    background-position: 160% 0;
  }
  100% {
    background-position: -60% 0;
  }
}

.dark .img-placeholder {
  background: linear-gradient(100deg, #2a2a2e 30%, #34343a 50%, #2a2a2e 70%);
  background-size: 200% 100%;
}

/* 宫格里的每一格：正方形，图片铺满裁切 */
.full-cover-image-mult {
  position: relative;
  width: 100%;
  aspect-ratio: 1 / 1;
  overflow: hidden;

  > img {
    width: 100%;
    height: 100%;
    object-fit: cover;
    object-position: center;
    display: block;
  }
}

.full-cover-image-single {
  position: relative;
  width: fit-content;

  > img {
    max-height: 300px;
    max-width: 100%;
    object-fit: cover;
    object-position: center;
    display: block;
  }

  /* 单图时父容器是 fit-content，占位块没有内容会把宽度塌成 0，
     给个固定尺寸兜住，等真图出来再被 img 顶掉 */
  > .img-placeholder {
    width: 200px;
    height: 150px;
    min-height: 150px;
  }
}

/* 「+N」角标 */
.img-more {
  position: absolute;
  inset: 0;
  display: flex;
  align-items: center;
  justify-content: center;
  background: rgba(0, 0, 0, 0.45);
  color: #fff;
  font-size: 18px;
  font-weight: 500;
  letter-spacing: 0.5px;
  pointer-events: none;
  border-radius: 0.25rem;
}

/* 手机上 4 列格子很小，圆角跟着缩一点，否则视觉上糊成一团 */
@media (max-width: 767px) {
  .full-cover-image-single > img {
    max-height: 260px;
  }
  .full-cover-image-mult > img {
    border-radius: 0.2rem !important;
  }
}
</style>
