<template>
  <div class="relative w-2/3" :style="holdStyle">
    <video
      ref="videoEl"
      class="rounded object-scale-down w-full"
      :class="waiting ? 'vp-hidden' : ''"
      :controls="activated"
      playsinline
      controlsList="nodownload nofullscreen"
      :src="srcUrl"
      :poster="posterSrc"
      :preload="preload"
      :data-save-url="assetUrl(props.url)"
      :data-media-index="props.mediaIndex || 1"
      @pause="onPauseOrEnd"
      @ended="onPauseOrEnd"
    ></video>

    <!--
      自己的全屏按钮。
      为什么要自己做一个：Android WebView 对 controlsList="nofullscreen"
      支持不完整，绝大多数机型仍然画出那个按钮，而且是**灰色不可点**的
      （用户看到的就是"全屏按钮是灰的"）。原生全屏按钮就算能点，走的也是
      系统全屏，返回键会退出 App、长按保存框浮不上来。
      所以这里给一个自己的按钮，直接进我们页面内的全屏图层。
    -->
    <button type="button" class="vp-fs" title="全屏" @click.stop="goFullscreen">
      <svg viewBox="0 0 24 24" class="w-4 h-4" fill="none" stroke="currentColor" stroke-width="2">
        <path d="M4 9V4h5M20 9V4h-5M4 15v5h5M20 15v5h-5" stroke-linecap="round" />
      </svg>
    </button>

    <!--
      移动网络下的「点一下再加载」。

      ⚠️ 光靠 preload="none" 是不够的：Android WebView（以及不少国产 ROM 的
      WebView）只要 <video> 上**存在 src 属性**，就会自己建连、拉文件头，
      有的还会预取第一段。一屏 4 条视频就是 4 条连接，几十 MB 流量悄悄没掉，
      表现就是「所有视频都在转圈，流量在跑」。

      所以移动网络下**干脆不设 src**（见 srcUrl），这里按有没有封面分两种样子：
        · 有封面（缩略图）→ 角落一个小播放键，不遮住封面；
        · 没封面       → 整块灰底 + 播放键，明确告诉用户要点一下。
    -->
    <button
      v-if="waiting && posterSrc"
      type="button"
      class="vp-play-badge"
      title="点一下播放"
      @click.stop="activate"
    >
      <UIcon name="i-carbon-play-filled-alt" class="w-6 h-6" />
    </button>

    <button
      v-else-if="waiting"
      type="button"
      class="vp-saver"
      @click.stop="activate"
    >
      <UIcon name="i-carbon-play-filled-alt" class="w-9 h-9" />
      <span>点一下播放</span>
      <span class="vp-saver-tip">{{ wifi ? '点一下才开始加载，不占流量' : '当前是移动网络，没有自动加载' }}</span>
    </button>
  </div>
</template>

<script setup lang="ts">
import { assetUrl, useMyFetch, useUpload } from "~/utils";
import { isDefinitelyWifi, isOnWifi } from "~/utils/net";
import { enterVideoFullscreen } from "~/utils/videofs";
import { captureVideoUrl, posterBlobToFile } from "~/utils/videothumb";
import { peekMediaSrc, readCachedMediaSrc, warmMedia } from "~/utils/cache";

const props = defineProps<{
  url: string;
  /** 已生成的封面帧（v39）；为空则走下面的「首次查看时补帧」 */
  poster?: string;
  /** 所属动态 id：补帧成功后要回写，让其他设备也能看到 */
  memoId?: number;
  /** 同一条朋友圈里第几个视频，用于保存命名（视频1 / 视频2） */
  mediaIndex?: number;
}>();

const videoEl = ref<HTMLVideoElement | null>(null);

/** 本地补出来的封面（objectURL 或服务器地址），优先级高于 props.poster */
const localPoster = ref("");

const posterSrc = computed(() => {
  if (localPoster.value) return localPoster.value;
  return props.poster ? assetUrl(props.poster) : undefined;
});

/**
 * 老视频补帧：v39 之前上传的视频没有封面，列表里只有一个播放图标。
 *
 * 这里由**第一个在 WiFi 下看到它的人**抓一帧、当图片传上去、回写 memo.ext。
 * 三个保险：
 *   · 只在 WiFi 下做（抓帧要真的下一段视频流，不能吃用户流量）
 *   · 全局串行 + 每页最多 BACKFILL_MAX 条（一屏好几条视频同时开下会把带宽打满）
 *   · 同一条 url 只试一次（失败就算了，别无限重试）
 */
const BACKFILL_MAX = 4;
const backfillTried = new Set<string>();
let backfillBusy = false;
let backfillDone = 0;

const backfillPoster = async () => {
  if (props.poster || localPoster.value) return;
  if (!props.memoId) return;
  // 用严格版：拿不到原生桥的明确答复就不抓帧。
  // 这里是真下载一份视频，判断错了就是替用户在 4G 上烧几十兆。
  if (!isDefinitelyWifi()) return;
  if (backfillTried.has(props.url)) return;
  if (backfillDone >= BACKFILL_MAX) return;
  if (backfillBusy) return;

  backfillTried.add(props.url);
  backfillBusy = true;
  backfillDone++;
  try {
    const blob = await captureVideoUrl(assetUrl(props.url), {
      timeoutMs: 15_000,
      maxWidth: 720,
    });
    if (!blob) return;

    // 先本地显示，用户不用等上传完才看到封面
    try {
      localPoster.value = URL.createObjectURL(blob);
    } catch {
      /* 没 objectURL 就只靠回写后的地址 */
    }

    const up = await useUpload([posterBlobToFile(blob)], undefined, { scene: "memo" });
    if (!up.length) return;
    await useMyFetch("/memo/setVideoPoster", {
      id: props.memoId,
      poster: up[0],
    });
    // 回写成功就用服务器地址，避免 objectURL 泄漏（页面切换会失效）
    localPoster.value = assetUrl(up[0]);
  } catch {
    /* 补帧失败无所谓，保持播放图标 */
  } finally {
    backfillBusy = false;
  }
};

const goFullscreen = () => {
  const v = videoEl.value;
  if (!v) return;
  activate();
  enterVideoFullscreen(v);
};

/** 是不是不计流量的网络；拿不到信息时按 WiFi 处理 */
const wifi = ref(true);
const activated = ref(false);

onMounted(() => {
  wifi.value = isOnWifi();
  // 延后一点再补帧：先让图文把首屏画出来，别和列表请求抢带宽
  setTimeout(() => void backfillPoster(), 1500);
});

const waiting = computed(() => !activated.value);

/**
 * 未激活时把 <video> 整个藏起来（visibility: hidden，仍占位），
 * 封面改由外层 div 的背景图来画。
 *
 * 为什么要这么绕：`<video>` 上**没有 src** 的时候，Chromium 会自己画一个
 * 「媒体已损坏 / 无源」的占位图形（一个带斜杠的播放三角）。
 * 用户看到的「播放键和一个文件损坏标志叠在一起」就是它 ——
 * 不是我们的图标，也压不住（它是原生渲染的 shadow content，
 * 没有选择器能命中）。唯一可靠的办法是让这个元素在那一帧不参与绘制。
 */
const holdStyle = computed(() => {
  if (!waiting.value || !posterSrc.value) return undefined;
  return {
    backgroundColor: "#000",
    backgroundImage: `url("${posterSrc.value}")`,
    backgroundSize: "contain",
    backgroundPosition: "center",
    backgroundRepeat: "no-repeat",
  } as Record<string, string>;
});

/**
 * 点播放后把整段视频落进应用数据目录（IndexedDB，总上限 5GB）。
 *
 * v48 改动：**不再只在 WiFi 下做**（用户在 5G 上看的视频以前一条都没进缓存）。
 * v52 改动：**不再在播放开始后固定 1.2 秒就去抓**，改成等暂停/播完再抓。
 *
 *   为什么改：这段 fetch 会把整段视频重新下一遍（`<video>` 的 range 请求
 *   不进 HTTP 磁盘缓存，所以我们拿不到"顺便复制一份"的机会）。
 *   以前它和流式播放**抢同一条带宽**，表现就是用户看到的
 *   「播着播着转圈、状态栏流量在跑、NAS 上传曲线一阵一阵」——
 *   那不是缓存没命中，而是缓存*正在*下载。
 *
 *   现在挂在 pause / ended 上：看完了或者暂停了才补缓存，
 *   播放期间一个字节都不多要。代价是"看一半就杀掉 App"的视频这次不会进缓存，
 *   下次再看仍然是流式 —— 可以接受，比每看一次卡一次好。
 */
const warmTimer: { t: ReturnType<typeof setTimeout> | null } = { t: null };
/** 这次播放是否还需要补缓存（命中磁盘的老视频不用补） */
const needWarm = ref("");

const scheduleCacheVideo = (abs: string, delay = 600) => {
  if (!abs || !needWarm.value) return;
  if (warmTimer.t) clearTimeout(warmTimer.t);
  warmTimer.t = setTimeout(() => {
    warmTimer.t = null;
    if (peekMediaSrc(abs)) return;
    warmMedia(abs, "video");
  }, delay);
};

/** pause / ended 都会调它；同一段视频只补一次 */
const onPauseOrEnd = () => {
  if (!needWarm.value) return;
  scheduleCacheVideo(needWarm.value);
};

onBeforeUnmount(() => {
  if (warmTimer.t) {
    clearTimeout(warmTimer.t);
    warmTimer.t = null;
  }
});

/** 点播放时确定的地址：优先本地缓存（上次看过），否则走远端流式播放 */
const playSrc = ref("");

/**
 * 视频地址。
 *
 * **任何网络下，用户点播放之前都不给 src** —— <video> 上根本没有这个属性。
 *
 * 为什么连 WiFi 也不预加载：
 *   用户 2026-11-04 明确要求「除非点击播放才开始加载，否则只显示缩略图」。
 *   而且 preload="none" 在 Android WebView 里不可靠 —— 只要 src 在，
 *   部分机型仍会建连拉文件头，一屏 4 条就是 4 条连接，
 *   表现就是「打开 App 所有视频都在转圈」。
 *   最干净的做法是让 src 根本不存在，点播放才挂上去。
 */
const srcUrl = computed<string | undefined>(() =>
  activated.value ? playSrc.value || assetUrl(props.url) : undefined,
);

/** 没激活时就是静态封面，不拉任何数据 */
const preload = computed<"metadata" | "none">(() =>
  activated.value ? "metadata" : "none",
);

const activate = async () => {
  if (!activated.value) {
    /*
     * 地址选择：
     *   · 上次看过 → 磁盘里有整段视频，直接用 objectURL，秒开、不耗流量；
     *   · 没看过   → 先挂远端地址走流式播放（首帧最快），
     *                同时后台把它整段下进缓存，下次就不用再走网络。
     *
     * ⚠️ 这里必须**先 await 查一次磁盘**。
     * 以前只查内存表 peekMediaSrc()，而内存表在 App 重启后是空的 ——
     * 于是「看过一次的视频，下次打开还要重新加载」。查 IDB 只要几毫秒，
     * 拿到的却是一整段已经躺在手机里的视频。
     */
    const abs = assetUrl(props.url);
    // v50：只读本地（不联网），命中就用 blob 秒播，未命中才走远端流式
    const hit = peekMediaSrc(abs) || (await readCachedMediaSrc(abs));
    playSrc.value = hit || abs;
    activated.value = true;
    // v52：没命中也不立刻下载，等这次看完/暂停再补（见 scheduleCacheVideo）
    needWarm.value = hit ? "" : abs;
  }

  nextTick(() => {
    const v = videoEl.value;
    if (!v) return;
    // 千万别调 v.load() —— 它会清掉已缓冲的数据、从头再拉一遍，
    // 表现就是「点一下不播，要等缓冲完毕」。play() 自带渐进式加载：
    // 拉到第一帧就开始播，一边播一边缓冲。
    // src 是这一帧才挂上去的，play() 会顺带触发加载。
    const p = v.play();
    if (p && typeof p.catch === "function") p.catch(() => {});
  });
};

// 双击进全屏由 utils/videofs.ts 在 document 上统一处理，
// 这里不再重复绑定，否则一次双击会"进去又出来"。
</script>

<style scoped>
/*
  未激活时藏掉原生 video 自己画的「无源 / 文件损坏」占位图形。
  用 visibility 而不是 display:none —— 后者会让元素失去尺寸，
  外层容器会塌成 0 高，封面和播放键就没地方放了。
*/
.vp-hidden {
  visibility: hidden;
}

/* 全屏按钮：放在右上角，避开底部原生控制条 */
.vp-fs {
  position: absolute;
  top: 6px;
  right: 6px;
  z-index: 2;
  display: flex;
  align-items: center;
  justify-content: center;
  width: 28px;
  height: 28px;
  border: 0;
  border-radius: 6px;
  background: rgba(0, 0, 0, 0.45);
  color: #fff;
  cursor: pointer;
  -webkit-tap-highlight-color: transparent;
}

.vp-saver {
  position: absolute;
  inset: 0;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 4px;
  border: 0;
  border-radius: 8px;
  background: rgba(0, 0, 0, 0.45);
  color: #fff;
  font-size: 13px;
  cursor: pointer;
}

/* 有封面时的播放键：不遮住缩略图，只压一个小圆在中间 */
.vp-play-badge {
  position: absolute;
  top: 50%;
  left: 50%;
  z-index: 2;
  display: flex;
  align-items: center;
  justify-content: center;
  width: 44px;
  height: 44px;
  margin: -22px 0 0 -22px;
  border: 0;
  border-radius: 999px;
  background: rgba(0, 0, 0, 0.5);
  color: #fff;
  cursor: pointer;
  -webkit-tap-highlight-color: transparent;
}

.vp-saver-tip {
  font-size: 11px;
  color: rgba(255, 255, 255, 0.72);
}
</style>
