<script setup>
import { Fancybox } from '@fancyapps/ui/dist/index.esm.js';
import { isOnWifi } from '~/utils/net';
import {
  cacheSetMedia,
  cacheWriteTick,
  peekMediaSrc,
  readCachedMediaSrc,
  warmMedia,
} from '~/utils/cache';

const props = defineProps({
  options: Object,
});
const container = ref(null);

/*
 * 关键：模板里有两个根节点（容器的 div + Teleport 出去的按钮），
 * Vue 3 在「多根节点」时会**关闭**自动属性透传 —— 父组件写在
 * <MyFancyBox :style="gridStyle"> 上的 style/class 会被直接丢掉。
 * v40 加 Teleport 时踩过这个坑：宫格样式整段失效，图片变成一行一张。
 * 手动 inheritAttrs:false + v-bind="$attrs" 把它接回来。
 */
defineOptions({ inheritAttrs: false });

const randomId = randomHexStr();

/**
 * 视频相关的默认参数。
 *
 * 之前直接用 Fancybox 的默认值，videoAutoplay=true —— 点开大图后
 * 本地视频会立刻开始下载并播放。WiFi 下挺好，4G 下就是"顺手烧流量"。
 * 现在按网络分流：
 *   · WiFi  ：照旧自动播、预取元数据；
 *   · 移动网络：不自动播、preload=none，等用户点播放键才开始拉。
 *
 * 另外把原生全屏按钮去掉（nofullscreen）：
 * Android 原生全屏是 WebView 之外的一个 View，会把「返回键」和
 * 「长按保存」一起吃掉。改成页面内全屏（见 utils/videofs.ts），
 * 双击视频即可进出。
 */
const videoOpts = () => {
  const wifi = isOnWifi();
  return {
    videoAutoplay: wifi,
    preload: wifi,
    videoTpl:
      `<video class="fancybox__html5video" playsinline controls ` +
      `controlsList="nodownload nofullscreen" preload="${wifi ? 'metadata' : 'none'}" poster="{{poster}}">` +
      `<source src="{{src}}" type="{{format}}" />` +
      `您的浏览器不支持内嵌视频。</video>`,
  };
};

const defaultOptions = () => ({
  Thumbs: {
    type: 'modern',
  },
  Carousel: {
    // 移动网络下不要提前下载相邻的图/视频
    preload: isOnWifi() ? 1 : 0,
  },
  Video: videoOpts(),
  ...(props.options || {}),
});

const galleryAttr = `gallery-${randomId}`;
/** 本实例独占的选择器：只用来绑/解绑自己这一组，绝不碰别人的 */
const ownSelector = `[data-fancybox="${galleryAttr}"]`;

const bind = () => {
  Fancybox.bind(ownSelector, defaultOptions());
};

/**
 * 取「当前打开的大图」——但只在它确实属于本组时才返回。
 *
 * Fancybox 的 close() / destroy() 都是**全局**的：
 *   · close()   关掉当前打开的任意一个 instance；
 *   · destroy() 清掉**所有**实例和**所有**绑定。
 * 所以每次调用前都得先确认这个实例是不是自己的，否则会误伤别的宫格。
 */
const ownInstance = () => {
  try {
    const inst = Fancybox.getInstance();
    if (!inst) return null;
    const slides = (inst.carousel && inst.carousel.slides) || [];
    const mine = slides.some(
      (s) => s && s.triggerEl && container.value && container.value.contains(s.triggerEl),
    );
    return mine ? inst : null;
  } catch {
    return null;
  }
};

const unbindOwn = () => {
  try {
    Fancybox.unbind(ownSelector);
  } catch {
    /* 已经解绑过就算了 */
  }
};

/* ------------------------------------------------------------------
 * v41：「查看原图」按钮
 *
 * 大图默认加载后端 /preview 出的压缩版（原分辨率 + JPEG q20，几百 KB）。
 * 想看细节时点左下角这颗按钮：
 *   · 用 XHR 下原图，按 Content-Length 算百分比，直接显示在按钮里；
 *   · 下完才把 <img> 的 src 换成原图地址 —— 此时浏览器缓存里已经有这份
 *     数据，换 src 不会再走一次网络；
 *   · 为什么不直接把 img.src 换成 blob: —— MediaSaveDialog 长按保存会把
 *     currentSrc 交给原生 DownloadManager，原生不认 blob:，存下来是坏文件。
 *     所以必须保持真实 URL。
 *
 * 「看过原图」会记在 localStorage（mm-orig-seen）：
 * 下次再打开同一张图，直接就是原图，按钮不再出现。
 * —— 用户明确要求这个行为：点过一次，说明他在意这张图的画质。
 * ------------------------------------------------------------------ */
const SEEN_KEY = 'mm-orig-seen';
const SEEN_MAX = 400;

const readSeen = () => {
  try {
    const raw = localStorage.getItem(SEEN_KEY);
    const arr = raw ? JSON.parse(raw) : [];
    return new Set(Array.isArray(arr) ? arr : []);
  } catch {
    return new Set();
  }
};

let seenSet = readSeen();

/** 把当前 seenSet 落盘。只保留最近 SEEN_MAX 条，防止 localStorage 无限膨胀。 */
const persistSeen = () => {
  const arr = Array.from(seenSet);
  const keep = arr.length > SEEN_MAX ? arr.slice(arr.length - SEEN_MAX) : arr;
  seenSet = new Set(keep);
  try {
    localStorage.setItem(SEEN_KEY, JSON.stringify(keep));
  } catch {
    /* 配额满就放弃，不影响看图 */
  }
};

const markSeen = (url) => {
  if (!url || seenSet.has(url)) return;
  seenSet.add(url);
  persistSeen();
};

const showOrigBtn = ref(false);
/** idle | loading | done */
const origState = ref('idle');
const pct = ref(0);
let doneAt = 0;
let pollTimer = null;
let xhr = null;

/*
 * v55：本地已经有原图时，不要问用户。
 *
 * 用户反馈的场景：在宫格里长按缩略图保存 —— 存下来的就是原图，字节也进了本地缓存；
 * 可点开大图，左下角还挂着「查看原图」。原因是这颗按钮只认 localStorage 里那份
 * 「手动点过原图」的名单（mm-orig-seen），从来没问过缓存。
 *
 * 现在先问本地，顺序：内存 objectURL → 只读地问一次 IndexedDB（不联网）。
 *   · 命中 → 直接把 <img> 切成原图，并记进 seenSet；
 *   · 未命中 → 记下当时的 cacheWriteTick.v。之后只要缓存有新写入（比如保存了一张图），
 *     数值就变了，会重新问一次 —— 不能一次 miss 就永久认死。
 */
const localSrc = new Map(); // orig -> 本地 blob 地址
const missTick = new Map(); // orig -> 判定「本地没有」时的 cacheWriteTick.v
const probing = new Set(); // orig -> 正在问磁盘

/** 缓存这条路走不通（被清空 / 文件没了）：退回按钮，让用户点一下重新下 */
const revertToButton = orig => {
  localSrc.delete(orig);
  seenSet.delete(orig);
  persistSeen();
  missTick.set(orig, cacheWriteTick.v);
  showOrigBtn.value = true;
  origState.value = 'idle';
};

/** 当前正在显示的那张图（Fancybox 给图片所在的 slide 打 has-image + is-selected） */
const activeImg = () =>
  document.querySelector('.fancybox__slide.is-selected img:not(.f-thumbs__slide__img)');

/** 当前 slide 对应的原始地址：由 UploadImagePreview 写在触发元素上 */
const activeOrig = () => {
  const inst = Fancybox.getInstance();
  const car = inst && inst.carousel;
  if (!car) return '';
  const slide = (car.slides || [])[car.page];
  const trig = slide && slide.triggerEl;
  return (trig && trig.getAttribute('data-orig')) || '';
};

/* ------------------------------------------------------------------
 * v60 / v63：实况照片
 *
 * 安卓的「实况照片 / 动态照片」= 一张完整 JPEG + 尾部追加的 MP4。
 * 上传时后端已经把那段视频抽成 <同名>.live.mp4，并把地址塞进 ImgConfig.liveUrl。
 *
 * 【按钮什么时候出现 —— 用户明确要求的机制】
 *   必须「原图已经显示出来」之后，实况按钮才出现，并且**顶替**
 *   「查看原图」按钮的默认位置 —— 两颗按钮永远不同时出现。
 *   理由：实况是挂在原图上的动作，原图都没看，播实况没有意义；
 *   更实际的是原图一旦显示出来，这份字节就已经在 HTTP 缓存里，
 *   再落一次 IndexedDB 基本不花流量，后面回看/保存都是零请求。
 *
 * 【播放不再切窗口（v63）】
 *   v60 的做法是盖一层全屏黑底 + <video>，点下去先黑一下再出画面，
 *   看起来像「图片关掉了、又弹出了一个视频窗」。
 *   v63 改成原地播放：
 *     · 用当前 <img> 的 getBoundingClientRect() 当舞台，位置和大小与图片完全一致；
 *     · 舞台里先铺一张与屏幕上一模一样的底图（同一个 src，早已解码，不会闪），
 *       视频压在它上面 opacity:0，等 loadeddata/canplay 之后再淡入；
 *     · 用户看到的就是「这张照片开始动了」，没有黑屏、没有缩放跳动。
 *
 * 为什么不直接换 <img> 的 src：Fancybox 的 slide 类型是按 URL 提前判定的
 * （图片就是图片），中途换源会破坏它的缩放/手势逻辑。盖一层最省事也最稳，
 * 且完全不影响「查看原图」「长按保存」「左右滑动」这些既有能力。
 * ------------------------------------------------------------------ */
const showLiveBtn = ref(false);
const livePlaying = ref(false);
/** 视频首帧是否已就绪（控制淡入，避免黑一下） */
const liveReady = ref(false);
const liveSrc = ref('');
/** 播放舞台里的底图地址 = 屏幕上正在显示的那张 */
const livePoster = ref('');
/** 舞台矩形（等于当前大图的屏幕矩形），0 表示拿不到、退回整屏 */
const liveStage = ref({ left: 0, top: 0, width: 0, height: 0 });
const liveVideoEl = ref(null);

/** 量出当前大图的屏幕矩形；量不到就返回全 0（模板里会退回整屏 contain） */
const measureStage = img => {
  try {
    const r = img && img.getBoundingClientRect();
    if (r && r.width > 40 && r.height > 40) {
      return {
        left: Math.round(r.left),
        top: Math.round(r.top),
        width: Math.round(r.width),
        height: Math.round(r.height),
      };
    }
  } catch {
    /* 拿不到就走整屏兜底 */
  }
  return { left: 0, top: 0, width: 0, height: 0 };
};

const stageStyle = computed(() => {
  const s = liveStage.value;
  if (!s.width || !s.height) return { inset: '0' };
  return {
    left: `${s.left}px`,
    top: `${s.top}px`,
    width: `${s.width}px`,
    height: `${s.height}px`,
  };
});

/** 当前 slide 的实况短片地址 */
const activeLive = () => {
  const inst = Fancybox.getInstance();
  const car = inst && inst.carousel;
  if (!car) return '';
  const slide = (car.slides || [])[car.page];
  const trig = slide && slide.triggerEl;
  return (trig && trig.getAttribute('data-live')) || '';
};

const playLive = async () => {
  if (!liveSrc.value) return;

  const img = activeImg();
  const orig = activeOrig();

  /*
   * 底图 + 舞台矩形一起决定「首帧长什么样」。
   * 底图取屏幕上正在显示的那张（此时必然就是原图），已经在内存里解码过，
   * 铺上去和原来的画面逐像素一致 —— 这就是「无缝」的全部秘密。
   */
  livePoster.value = (img && (img.currentSrc || img.src)) || orig || liveSrc.value;
  liveStage.value = measureStage(img);
  liveReady.value = false;
  livePlaying.value = true;

  await nextTick();
  const v = liveVideoEl.value;
  if (v) {
    // 先带声音播；浏览器/WebView 会因为"没有用户手势"拒绝自动播放，
    // 这时退回静音播放（静音永远允许），用户再自己开声音。
    try {
      v.muted = false;
      await v.play();
    } catch {
      try {
        v.muted = true;
        await v.play();
      } catch {
        /*
         * 两次都播不动，通常不是「自动播放被拦」而是真的解不了这枚编码
         * （桌面 Chromium / 未装 HEVC 扩展的浏览器放不了 hvc1）。
         * 不要默默停在底图上，告诉用户一句人话。
         */
        showTip('这段实况在当前设备上播放不了', 2600);
      }
    }
  }

  /*
   * 把原图真正落进 IndexedDB。
   *
   * 走到这里时原图一定已经显示在屏幕上，也就是说这份字节在浏览器 HTTP 缓存里
   * （后端 /upload 给了 30 天 public 缓存），warmMedia 只是把它复制进 IndexedDB，
   * 基本不产生流量。v62 之前这里什么都不做，用户播完实况再点「查看原图」
   * 还得从头下一遍 —— 白白多花一倍流量，就是被吐槽的那条。
   */
  if (orig) {
    markSeen(orig);
    if (!peekMediaSrc(orig)) {
      void readCachedMediaSrc(orig).then(hit => {
        if (hit) {
          localSrc.set(orig, hit);
          return;
        }
        warmMedia(orig, 'orig');
      });
    }
  }
};

/** 只收状态，不重新算按钮（refresh 内部调用，避免自己调自己） */
const closeLive = () => {
  const v = liveVideoEl.value;
  if (v) {
    try {
      v.pause();
      v.currentTime = 0;
    } catch {
      /* ignore */
    }
  }
  livePlaying.value = false;
  liveReady.value = false;
};

const stopLive = () => {
  closeLive();
  // 交给下一轮 refresh 重新判定：它知道此刻原图是不是还在显示
  refresh();
};

const stripQuery = (u) => (u || '').split('#')[0].split('?')[0];

const buttonText = computed(() => {
  if (origState.value === 'done') return '加载完毕';
  if (origState.value === 'loading') return `加载原图 ${pct.value}%`;
  return '查看原图';
});

/**
 * 把一张正在显示的图切成原图。
 *
 * ⚠️ 必须带失败回退：原图地址可能是 404（文件被清理/搬过目录）、
 * 也可能因为弱网拿到半截。切过去失败时 <img> 会变成一张**破图**，
 * 而 Fancybox 的容器是黑底的，用户看到的就是「黑屏 + Image 1 of 1」。
 * 所以这里挂一次性 error 监听，失败就退回缩略图，并把「看过原图」的标记撤掉，
 * 下次还会再问一遍，而不是永久坏掉。
 */
const applyOrig = (img, orig, onFail) => {
  const fallback = img.getAttribute('src') || '';
  const onError = () => {
    img.removeEventListener('error', onError);
    delete img.dataset.origShown;
    if (fallback) img.setAttribute('src', fallback);
    seenSet.delete(orig);
    persistSeen();
    if (typeof onFail === 'function') onFail();
  };
  img.addEventListener('error', onError);
  img.dataset.origShown = '1';
  img.setAttribute('src', orig);
};

/** 只读地问一次磁盘：有就把地址记下来，没有就记下「当时缓存还没写过这张」 */
const probeLocal = async orig => {
  if (probing.has(orig)) return;
  probing.add(orig);
  try {
    const src = await readCachedMediaSrc(orig);
    if (src) localSrc.set(orig, src);
    else missTick.set(orig, cacheWriteTick.v);
  } catch {
    missTick.set(orig, cacheWriteTick.v);
  } finally {
    probing.delete(orig);
    // 这期间用户可能已经翻到别的图了，交给下一轮 refresh 统一判定
    refresh();
  }
};

const refresh = () => {
  if (!document.querySelector('.fancybox__container')) {
    showOrigBtn.value = false;
    origState.value = 'idle';
    showLiveBtn.value = false;
    liveSrc.value = '';
    // 大图关掉了：底图不必再占着解码后的位图，下次打开重新挂
    livePoster.value = '';
    stopPoll();
    if (livePlaying.value) closeLive();
    return;
  }

  /* 当前这张图对应的实况短片；换图/翻页时要把正在播的那层收掉 */
  const lv = activeLive();
  if (lv !== liveSrc.value) {
    liveSrc.value = lv;
    if (livePlaying.value) closeLive();
  }
  if (!lv) showLiveBtn.value = false;

  const img = activeImg();
  const orig = activeOrig();
  if (!img || !orig) {
    showOrigBtn.value = false;
    showLiveBtn.value = false;
    if (origState.value !== 'loading') origState.value = 'idle';
    return;
  }

  const cur = img.currentSrc || img.src || '';
  const showingOrig =
    img.dataset.origShown === '1' || stripQuery(cur) === stripQuery(orig);

  // 播放层的底图跟着「当前显示的这张」走（播放中不要改动，免得视频下面换图）
  // 只对实况照片维护底图：普通图片压根不会进播放层，没必要多解码一张
  if (!livePlaying.value && lv && cur) livePoster.value = cur;

  if (showingOrig) {
    /*
     * 原图已经显示出来了 —— 「查看原图」功成身退。
     *   · 这张是实况照片：实况按钮**顶替**它的位置（两颗按钮不同时出现）；
     *   · 不是：照旧在 1.6 秒内留一下「加载完毕」的反馈，然后收起来。
     */
    if (lv) {
      showOrigBtn.value = false;
      showLiveBtn.value = !livePlaying.value;
      if (origState.value !== 'loading') origState.value = 'idle';
      return;
    }
    if (doneAt && Date.now() - doneAt < 1600) {
      showOrigBtn.value = true;
      showLiveBtn.value = false;
      return;
    }
    showOrigBtn.value = false;
    showLiveBtn.value = false;
    if (origState.value !== 'loading') origState.value = 'idle';
    return;
  }

  /*
   * 原图还没显示 —— 一律不出现实况按钮。
   * 这是用户明确定下的机制：先看原图（字节进了缓存），才谈得上播实况。
   */
  showLiveBtn.value = false;

  // ① 内存里已有 objectURL
  const memSrc = peekMediaSrc(orig);
  if (memSrc) localSrc.set(orig, memSrc);

  // ② 本地已经有这份原图（保存过 / 点过 / 别处下过）→ 直接用，按钮不出现
  const known = localSrc.get(orig);
  if (known) {
    showOrigBtn.value = false;
    applyOrig(img, known, () => revertToButton(orig));
    markSeen(orig);
    if (origState.value !== 'loading') origState.value = 'idle';
    return;
  }

  // ③ 以前手动点过原图，但缓存可能被清过：照旧直接给原图地址（HTTP 缓存还能兜一层）
  if (seenSet.has(orig)) {
    showOrigBtn.value = false;
    applyOrig(img, orig, () => revertToButton(orig));
    warmMedia(orig, 'orig');
    if (origState.value !== 'loading') origState.value = 'idle';
    return;
  }

  // ④ 还没确认过本地有没有：先问一次，问完再决定按钮要不要出现
  if (missTick.get(orig) !== cacheWriteTick.v) {
    showOrigBtn.value = false;
    void probeLocal(orig);
    if (origState.value !== 'loading') origState.value = 'idle';
    return;
  }

  showOrigBtn.value = true;
  if (origState.value !== 'loading') origState.value = 'idle';
};

const startPoll = () => {
  stopPoll();
  refresh();
  pollTimer = setInterval(refresh, 300);
};

const stopPoll = () => {
  if (pollTimer) {
    clearInterval(pollTimer);
    pollTimer = null;
  }
};

/** 左下角一句话提示（原图失败 / 实况不可播时用），ms 后自己消失 */
let tipTimer = null;
const showTip = (text, ms = 2200) => {
  const tip = document.querySelector('.mm-orig-tip');
  if (!tip) return;
  tip.textContent = text;
  tip.setAttribute('data-show', '1');
  clearTimeout(tipTimer);
  tipTimer = setTimeout(() => tip.removeAttribute('data-show'), ms);
};

const loadOriginal = async () => {
  const img = activeImg();
  const orig = activeOrig();
  if (!img || !orig || origState.value === 'loading') return;

  /*
   * v50：先问本地缓存。
   * 原图是最大的一档（1~8MB），命中就完全不该再走一次网络。
   * 命中时跳过整个 XHR 流程，直接切图并标记「看过」。
   */
  const cached = peekMediaSrc(orig) || (await readCachedMediaSrc(orig));
  if (cached) {
    applyOrig(img, cached, () => {
      origState.value = 'idle';
      pct.value = 0;
      showOrigBtn.value = true;
    });
    markSeen(orig);
    origState.value = 'done';
    pct.value = 100;
    doneAt = Date.now();
    setTimeout(() => {
      doneAt = 0;
      refresh();
    }, 1600);
    return;
  }

  /*
   * 这里**不能**先打 img.dataset.origShown 标记。
   * 打了之后，300ms 一次的 refresh() 会认为「已经在显示原图」，
   * 立刻把按钮收起来，百分比就永远没机会显示出来（v41 第一版踩过）。
   * 标记只在真正换 src 的那一刻打。
   */
  origState.value = 'loading';
  pct.value = 0;

  const finish = (ok) => {
    /*
     * ⚠️ v43 修的关键 bug：以前 onerror / ontimeout 也会走到这里，
     * 结果是「下载失败 → 照样把 img.src 换成原图 → 同时 markSeen」。
     * 现象就是用户反馈的「点查看原图之后图片变成黑屏 / 损坏」，而且
     * 这张图被永久标记成「看过原图」，以后每次打开都直接坏，再也回不去。
     *
     * 现在只有真正拿到 2xx 才换图、才记标记。失败就地恢复按钮，让用户重试。
     */
    if (!ok) {
      origState.value = 'idle';
      pct.value = 0;
      showOrigBtn.value = true;
      showTip('原图没下下来，点一下重试', 2400);
      return;
    }

    applyOrig(img, orig, () => {
      origState.value = 'idle';
      pct.value = 0;
      showOrigBtn.value = true;
    });
    markSeen(orig);
    origState.value = 'done';
    pct.value = 100;
    doneAt = Date.now();
    // 1.6 秒后收起按钮
    setTimeout(() => {
      doneAt = 0;
      refresh();
    }, 1600);
  };

  // XHR 只是为了拿进度条：拿不到 Content-Length 也不影响最终换图
  try {
    xhr = new XMLHttpRequest();
    xhr.open('GET', orig, true);
    xhr.responseType = 'blob';
    // 大图在弱网上可能几十秒，给够，但也别无限挂着
    xhr.timeout = 45_000;
    xhr.onprogress = (e) => {
      if (e.lengthComputable && e.total > 0) {
        const p = Math.floor((e.loaded / e.total) * 100);
        pct.value = p > 99 ? 99 : p;
      }
    };
    xhr.onload = () => {
      /*
       * 不能只看 status：后端（老版本）在文件不存在时会被 SPA fallback
       * 兜成 **200 + index.html**。这时候 status 是 2xx、内容却是 HTML，
       * 换成 img.src 必然黑屏。所以要顺带校验 Content-Type。
       * 服务端没给 Content-Type 时（少数静态服务）退化为只看 status。
       */
      const ct = (xhr.getResponseHeader('Content-Type') || '').toLowerCase();
      const httpOk = xhr.status >= 200 && xhr.status < 300;
      const typeOk = !ct || ct.startsWith('image/');
      const ok = httpOk && typeOk;
      const blob = xhr.response;
      xhr = null;
      /*
       * v50：XHR 已经拿到完整原图了，顺手落盘。
       * 以前这份 blob 用完就丢，于是「查看原图」每次都要重新下一遍 ——
       * 这是最典型的"缓存没生效"。
       */
      if (ok && blob instanceof Blob) {
        void cacheSetMedia(orig, blob, 'orig');
      }
      finish(ok);
    };
    xhr.onerror = () => {
      xhr = null;
      finish(false);
    };
    xhr.ontimeout = () => {
      xhr = null;
      finish(false);
    };
    xhr.onabort = () => {
      xhr = null;
      finish(false);
    };
    xhr.send();
  } catch {
    xhr = null;
    finish(false);
  }
};

/*
 * 绑定 / 重绑定。
 *
 * v47 之前的写法是「onMounted 里 bind()，再在 nextTick 里
 * unbind(container) + close() + 重新 bind()」，卸载时直接
 * Fancybox.destroy()。这三个动作全是**全局**的，于是出现了一个
 * 很隐蔽的竞态（用户反馈的「浏览中偶发点图片打不开、退出 App 重进才行」）：
 *
 *   A 宫格先卸载 → destroy() 把**所有**绑定清掉
 *   B 宫格已经 onMounted 过、不会重新 bind
 *   → 之后 B 里的图片怎么点都没反应，只有整页重载才能恢复
 *
 * 首页切换「我的 / 标签 / 返回详情」都会让几个 Memo 同时挂上/卸下，
 * 所以这个 bug 是偶发的，看起来像"网络慢"。
 *
 * 现在：只动自己这一组（ownSelector），再用 MutationObserver 兜住
 * 「格子数量变了」的情况（比如 +N 展开），完全不做全局操作。
 */
let observer = null;
let rebindTimer = 0;

const scheduleRebind = () => {
  clearTimeout(rebindTimer);
  rebindTimer = setTimeout(() => {
    if (!container.value) return;
    unbindOwn();
    bind();
  }, 60);
};

onMounted(() => {
  Array.from(container.value.children).forEach((el) => {
    el.setAttribute('data-fancybox', galleryAttr);
  });
  bind();
  // 看图期间才轮询：点网格里任意一张就开跑，容器没了自动停
  container.value.addEventListener('click', startPoll, true);

  if (typeof MutationObserver !== 'undefined') {
    observer = new MutationObserver(scheduleRebind);
    observer.observe(container.value, { childList: true });
  }
});

function randomHexStr(len = 16, chars = '0123456789abcdefghijklmnopqrstuvwxyz') {
  let str = '';
  let length = chars.length;
  while (len > 0) {
    str += chars[Math.floor(Math.random() * length)];
    len--;
  }
  return str;
}

onUnmounted(() => {
  clearTimeout(rebindTimer);
  clearTimeout(tipTimer);
  // v60：组件卸载时如果实况还在播，必须先停，否则声音会一直响
  if (livePlaying.value) closeLive();
  if (observer) {
    observer.disconnect();
    observer = null;
  }
  stopPoll();
  if (xhr) {
    try {
      xhr.abort();
    } catch {
      /* ignore */
    }
    xhr = null;
  }

  // 先判断「打开的大图是不是我们的」，再解绑、再关。
  // 顺序不能反：unbind 之后 triggerEl 就查不到了。
  const mine = ownInstance();
  unbindOwn();
  if (mine) {
    try {
      Fancybox.close();
    } catch {
      /* ignore */
    }
  }
  // 注意：绝不调用 Fancybox.destroy() —— 那是全局销毁，会连带清掉别的宫格。
});
</script>

<template>
  <!-- v-bind="$attrs" 必须有：多根节点下 Vue 不会自动透传 style/class -->
  <div ref="container" v-bind="$attrs">
    <slot></slot>
  </div>
  <!--
    放在 Fancybox 容器外面：mobile.scss 把 .fancybox__container 抬到了
    z-index:9999，所以这里要更高。bottom 留出工具栏（info bar）的高度，
    避免和「1 / 3」那行字叠在一起。
  -->
  <Teleport to="body">
    <!--
      「实况」按钮：只有「原图已经显示出来」的实况照片才会出现（v63 用户定的机制），
      并且**顶替**「查看原图」按钮的位置 —— 两颗按钮永远不同时出现。
    -->
    <button
      v-if="showLiveBtn"
      class="mm-live-btn"
      @click.stop="playLive"
    >
      <span class="mm-live-ring" aria-hidden="true"></span>
      实况
    </button>

    <button
      v-if="showOrigBtn"
      class="mm-orig-btn"
      :class="{ 'is-loading': origState === 'loading', 'is-done': origState === 'done' }"
      :disabled="origState === 'loading'"
      @click.stop="loadOriginal"
    >
      <span v-if="origState === 'loading'" class="mm-orig-spin" aria-hidden="true"></span>
      <span v-else-if="origState === 'done'" class="mm-orig-check" aria-hidden="true">✓</span>
      {{ buttonText }}
    </button>

    <!--
      实况播放层（v63）：不再切全屏黑底，而是在图片原地把它“演”成视频。
        · 舞台 = 当前 <img> 的屏幕矩形，位置大小一模一样；
        · 底图 = 屏幕上正在显示的那张（已解码），铺上去看不出一丝变化；
        · 视频先 opacity:0，等 loadeddata/canplay 后再淡入，彻底没有黑一下；
        · 层本身永远在（不 v-if），避免每次重建元素又触发一次加载/布局闪动。
    -->
    <div class="mm-live-layer" :class="{ 'is-on': livePlaying }" @click.self="stopLive">
      <div class="mm-live-stage" :style="stageStyle">
        <img v-if="livePoster" class="mm-live-poster" :src="livePoster" alt="" />
        <video
          ref="liveVideoEl"
          class="mm-live-video"
          :class="{ 'is-ready': liveReady }"
          :src="livePlaying ? liveSrc : undefined"
          playsinline
          controls
          preload="auto"
          @loadeddata="liveReady = true"
          @canplay="liveReady = true"
          @ended="stopLive"
        ></video>
      </div>
      <button v-if="livePlaying" class="mm-live-close" @click.stop="stopLive">关闭</button>
    </div>

    <!-- 原图加载失败 / 实况不可播时的一句话提示，几秒后自己消失 -->
    <div class="mm-orig-tip" aria-live="polite"></div>
  </Teleport>
</template>

<style scoped>
/* 原图下载失败提示：贴在「查看原图」按钮上方，平时不可见 */
.mm-orig-tip {
  position: fixed;
  left: 12px;
  bottom: calc(96px + var(--mm-safe-bottom, 0px));
  z-index: 10051;
  max-width: 220px;
  padding: 6px 11px;
  border-radius: 10px;
  background: rgba(0, 0, 0, 0.72);
  color: #fff;
  font-size: 12px;
  line-height: 1.4;
  opacity: 0;
  transform: translateY(4px);
  pointer-events: none;
  transition: opacity 0.18s ease, transform 0.18s ease;
}

.mm-orig-tip[data-show='1'] {
  opacity: 1;
  transform: translateY(0);
}

.mm-orig-btn {
  position: fixed;
  left: 12px;
  /* 60px 之上是 Fancybox 底部工具栏；再叠加虚拟键高度，避免被三大金刚压住 */
  bottom: calc(60px + var(--mm-safe-bottom, 0px));
  z-index: 10050;
  display: inline-flex;
  align-items: center;
  gap: 6px;
  padding: 7px 13px;
  border: 0;
  border-radius: 999px;
  background: rgba(0, 0, 0, 0.62);
  color: #fff;
  font-size: 12.5px;
  line-height: 1;
  letter-spacing: 0.2px;
  cursor: pointer;
  -webkit-tap-highlight-color: transparent;
  backdrop-filter: blur(6px);
  box-shadow: 0 2px 10px rgba(0, 0, 0, 0.28);
  /* 百分比会跳动，定个最小宽度免得按钮一会儿宽一会儿窄 */
  min-width: 84px;
  justify-content: center;
  transition: background 0.2s ease;
}

.mm-orig-btn:disabled {
  opacity: 0.9;
  cursor: default;
}

.mm-orig-btn.is-done {
  background: rgba(22, 163, 74, 0.85);
}

.mm-orig-spin {
  width: 11px;
  height: 11px;
  border-radius: 50%;
  border: 1.6px solid rgba(255, 255, 255, 0.35);
  border-top-color: #fff;
  animation: mm-orig-spin 0.8s linear infinite;
}

.mm-orig-check {
  font-size: 11px;
  line-height: 1;
}

@keyframes mm-orig-spin {
  to {
    transform: rotate(360deg);
  }
}

/* ---------- v60：实况照片 ---------- */

/* 左下角「实况」按钮：和「查看原图」同一行、同一套视觉 */
.mm-live-btn {
  position: fixed;
  left: 12px;
  bottom: calc(60px + var(--mm-safe-bottom, 0px));
  z-index: 10050;
  display: inline-flex;
  align-items: center;
  gap: 6px;
  padding: 7px 13px;
  border: 0;
  border-radius: 999px;
  background: rgba(0, 0, 0, 0.62);
  color: #fff;
  font-size: 12.5px;
  line-height: 1;
  letter-spacing: 0.2px;
  cursor: pointer;
  -webkit-tap-highlight-color: transparent;
  backdrop-filter: blur(6px);
  box-shadow: 0 2px 10px rgba(0, 0, 0, 0.28);
}

/* 一个带播放三角的小圆环，模仿系统相册的实况标记 */
.mm-live-ring {
  position: relative;
  width: 13px;
  height: 13px;
  border-radius: 50%;
  border: 1.6px solid #fff;
}

.mm-live-ring::after {
  content: '';
  position: absolute;
  left: 50%;
  top: 50%;
  width: 0;
  height: 0;
  transform: translate(-40%, -50%);
  border-left: 5px solid #fff;
  border-top: 3.4px solid transparent;
  border-bottom: 3.4px solid transparent;
}

/*
 * 播放层（v63）：不再铺全屏黑底。
 *
 * 旧版是一层 #000 + 居中的 <video>，点下去先整屏变黑、再等视频出画，
 * 用户看到的就是「图片没了 → 弹出一个视频窗」，也就是那个闪烁。
 * 新版让层保持透明，只在图片原来的矩形上原地播；层本身全屏是为了
 * 接住「点空白处关闭」，同时用 pointer-events 开关，不播的时候完全不挡手势。
 */
.mm-live-layer {
  position: fixed;
  inset: 0;
  z-index: 10060;
  background: transparent;
  pointer-events: none;
  /*
   * 不播的时候整层隐身。刻意**不加过渡**：
   * 底图与静态图逐像素相同，瞬间显隐等于什么都没发生；
   * 加个 fade 反而会让两张图短暂叠加、看着发灰。
   */
  opacity: 0;
  visibility: hidden;
}

.mm-live-layer.is-on {
  opacity: 1;
  visibility: visible;
  pointer-events: auto;
}

/* 舞台：位置/大小由 JS 按当前大图的 getBoundingClientRect() 写行内样式 */
.mm-live-stage {
  position: fixed;
  overflow: hidden;
}

/* 底图与视频严格同格、同 object-fit，首帧才能与静态图逐像素重合 */
.mm-live-poster,
.mm-live-video {
  position: absolute;
  inset: 0;
  width: 100%;
  height: 100%;
  object-fit: contain;
}

.mm-live-poster {
  pointer-events: none;
}

/*
 * 视频默认透明：等第一帧解码出来（loadeddata/canplay）再淡入。
 * 这一层透明期里用户看到的是下面那张底图，所以完全没有黑屏/空窗。
 */
.mm-live-video {
  opacity: 0;
  background: transparent;
  transition: opacity 0.22s ease;
}

.mm-live-video.is-ready {
  opacity: 1;
}

.mm-live-close {
  position: absolute;
  top: calc(12px + var(--mm-safe-top, 0px));
  right: 12px;
  padding: 6px 13px;
  border: 0;
  border-radius: 999px;
  background: rgba(255, 255, 255, 0.18);
  color: #fff;
  font-size: 12.5px;
  line-height: 1;
  cursor: pointer;
  -webkit-tap-highlight-color: transparent;
  backdrop-filter: blur(6px);
}
</style>
