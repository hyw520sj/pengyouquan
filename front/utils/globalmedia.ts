/**
 * 跨页面媒体保活 + 单一声音仲裁（v30 重写）。
 *
 * 之前的版本（v23~v29）一直没能真正解决「切页面音乐停」的问题，
 * 根子在**朋友圈的音乐不是普通 DOM 里的 <audio>**：
 *
 *   MetingJS 内部是 APlayer，而 APlayer 的 audio 是这么来的：
 *       this.audio = document.createElement("audio");   // 创建
 *       ...                                             // 从来没人 appendChild
 *   也就是说它是一个**游离在文档之外**的元素。
 *   页面一卸载 → <meting-js> 触发 disconnectedCallback → aplayer.destroy() →
 *   pause() + audio.src = "" → 声音必停。
 *
 * 所以 document.querySelectorAll("audio") 永远找不到它，
 * 以前那套「把元素搬进 body 容器」的保活对它完全无效。
 *
 * v30 的做法：
 *   1. 劫持 HTMLMediaElement.prototype.play —— 任何媒体一开播就把元素记进注册表，
 *      游离元素也能抓到（我们持有强引用）。
 *   2. 换页前 handoff：把正在播的流重新挂到 body 上一个永久的 <audio>，
 *      从当前进度续播，再把原元素 pause 掉。页面怎么销毁都不影响声音。
 *   3. 单一声音仲裁也改用注册表 —— 之前用 DOM 查询，APlayer 的歌和视频能同时响。
 */
import { ref } from "vue";
import { useMyFetch, resolveMetingApi } from "~/utils";

/** 全局接管用的音频元素（永远挂在 body 上，不随页面销毁） */
let globalEl: HTMLAudioElement | null = null;
/** 兜底：handoff 被浏览器拦掉时，把元素搬进这个隐藏容器 */
let host: HTMLElement | null = null;
let stashed: { el: HTMLElement; parent: Node; next: Node | null } | null = null;

/** 最近开播过的媒体元素（持有强引用，游离元素也不会被 GC） */
const registry = new Set<HTMLMediaElement>();
const MAX_REGISTRY = 24;

/** 正在播放（全局接管中） */
export const isGlobalPlaying = ref(false);
/** 全局播放器里有没有挂着曲子（暂停了也算，胶囊要留着让用户能继续） */
export const hasGlobalTrack = ref(false);
/** 接管过来的曲目地址 */
export const globalSrc = ref("");

/**
 * v32：用户"想不想让它响"的意图标记。
 *
 * 不能拿 isGlobalPlaying 当意图用 —— 那个是实际状态：切到后台时
 * 系统（或页面隐藏）可能把元素 pause 掉，isGlobalPlaying 就变 false 了，
 * 这时候再想后台续播就没有依据。意图和状态必须分开记。
 */
let wantPlaying = false;

/** 最近一次真正开播的元素（后台续播时用它兜底，页面销毁后可能是游离元素） */
let lastActive: HTMLMediaElement | null = null;

const ensureHost = () => {
  if (!host || !host.isConnected) {
    host = document.createElement("div");
    host.id = "mm-global-media";
    host.style.cssText =
      "position:fixed;left:0;top:0;width:0;height:0;overflow:hidden;opacity:0;pointer-events:none;";
    document.body.appendChild(host);
  }
  return host;
};

const ensureEl = () => {
  if (!globalEl || !globalEl.isConnected) {
    globalEl = document.createElement("audio");
    globalEl.id = "mm-global-audio";
    globalEl.preload = "auto";
    globalEl.addEventListener("playing", () => {
      isGlobalPlaying.value = true;
    });
    globalEl.addEventListener("pause", () => {
      if (globalEl?.paused) isGlobalPlaying.value = false;
    });
    globalEl.addEventListener("ended", () => {
      isGlobalPlaying.value = false;
    });
    // v33：全局播放器自己播完也要续下一首
    hookEnded(globalEl);
    document.body.appendChild(globalEl);
  }
  return globalEl;
};

/**
 * v34：接管原生前台服务。
 *
 * 「长时间最小化后停止播放」的真因不是页面被 pause（那条 v32 已经治好了），
 * 而是 **Android 会回收处于后台的进程**：WebView 一旦跟着进程一起被干掉，
 * 页面里的 <audio> 自然就没声了。唯一的正规解法是让系统知道"我在放音频"——
 * 起一个 foregroundService(type=mediaPlayback)，进程就有了前台优先级，
 * 配合通知栏常驻，还能让系统别在省电模式里清掉我们。
 *
 * 这里只做"开着声音 → 起服务 / 没声音 → 停服务"的同步，不参与播放逻辑。
 */
const nativePlaybackService = (on: boolean) => {
  try {
    const nat: any = (window as any).MomentNative;
    if (!nat) return;
    const fn = on ? nat.startPlaybackService : nat.stopPlaybackService;
    if (typeof fn === "function") fn.call(nat);
  } catch {
    /* 网页端 / 旧版壳没有这个桥，忽略 */
  }
};

/** 停掉除 except 之外所有在响的媒体（注册表 + DOM 双保险） */
const pauseOthers = (except: HTMLMediaElement) => {
  // handoff 进行中不要顺手把源掐掉：新的全局元素还没播起来就静音，
  // 一旦 handoff 失败就变成"两边都没声"。交接完成后再由调用方自己 pause。
  if (suppressPause) return;
  registry.forEach((m) => {
    if (m !== except && m !== globalEl && !m.paused && !m.ended) {
      try {
        m.pause();
      } catch {
        /* ignore */
      }
    }
  });
  document.querySelectorAll("audio, video").forEach((m) => {
    const el = m as HTMLMediaElement;
    if (el !== except && el !== globalEl && !el.paused && !el.ended) {
      try {
        el.pause();
      } catch {
        /* ignore */
      }
    }
  });
};

/** handoff 期间临时关掉「单一声音仲裁」，避免交接瞬间两头都停 */
let suppressPause = false;

let patched = false;

/**
 * 劫持 play()：所有媒体一开播就进注册表。
 * 只做「登记 + 仲裁」，不改播放行为 —— 出问题影响面最小。
 */
export const installMediaRegistry = () => {
  if (patched || typeof window === "undefined") return;
  patched = true;

  const proto = HTMLMediaElement.prototype;
  const rawPlay = proto.play;

  proto.play = function (this: HTMLMediaElement) {
    try {
      if (this !== globalEl) {
        // 注册表只留最近的一批，避免长期积累
        if (registry.size >= MAX_REGISTRY) {
          const oldest = registry.values().next().value;
          if (oldest && oldest !== this) registry.delete(oldest);
        }
        registry.add(this);
        hookEnded(this);
      }
      lastActive = this;
      pauseOthers(this);
    } catch {
      /* 兜底逻辑出错也不能影响正常播放 */
    }
    return rawPlay.apply(this, arguments as any);
  } as typeof proto.play;
};

/**
 * v33：每一首播完都要能"接着下一首"。
 *
 * 之前只做了 handoff（换页不断声），没人管 ended —— 于是切到别的页面后，
 * 全局播放器放完当前这首就静止了，用户看到的就是"播一首就停"。
 * 这里给所有登记过的音频挂 ended，交给 onMediaEnded 按播放模式决定下一首。
 */
const hookEnded = (el: HTMLMediaElement) => {
  if ((el as any).__mmEndedHooked) return;
  (el as any).__mmEndedHooked = true;
  el.addEventListener("ended", () => onMediaEnded(el));
};

/** 找当前正在响、值得接管的音频（先看注册表，游离元素也能找到） */
const findPlayingAudio = (): HTMLMediaElement | null => {
  const ok = (m: HTMLMediaElement | undefined | null): m is HTMLMediaElement =>
    !!m && m !== globalEl && !m.paused && !m.ended && !!(m.currentSrc || m.src);

  const fromRegistry = Array.from(registry)
    .reverse()
    .find((m) => m.tagName === "AUDIO" && ok(m));
  if (fromRegistry) return fromRegistry;

  const fromDom = Array.from(document.querySelectorAll("audio")).find((m) =>
    ok(m as HTMLMediaElement),
  );
  return (fromDom as HTMLMediaElement) || null;
};

/** 有没有媒体正在响（给原生 onPause 问的） */
export const isAnyMediaPlaying = () =>
  !!findPlayingAudio() || (!!globalEl && !globalEl.paused && !globalEl.ended);

/**
 * 路由离开前调：把正在响的音频交接给全局播放器。
 */
export const handoffToGlobal = () => {
  if (typeof document === "undefined") return;

  const el = ensureEl();
  // 全局已经在响，说明上一轮就交接过了
  if (!el.paused && !el.ended) return;

  const playing = findPlayingAudio();
  if (!playing) return;

  const src = playing.currentSrc || playing.src;
  if (!src) return;

  const at = playing.currentTime || 0;
  el.src = src;
  el.volume = playing.volume;
  el.muted = playing.muted;
  globalSrc.value = src;
  hasGlobalTrack.value = true;

  // v33：顺手记下"现在放的是哪一首"，播完才知道该接哪一首
  const inline = findInlineMusic(playing);
  if (inline) {
    const changed = !!inline.key && inline.key !== currentKey;
    if (inline.key) currentKey = inline.key;
    if (inline.key) playingKey.value = inline.key;
    if (inline.key) rememberName(inline.key, inline.name, inline.artist);
    if (inline.name || inline.artist) {
      nowPlaying.value = { name: inline.name, artist: inline.artist };
    }
    // v34：用户每点一首新歌，列表就要按"当下朋友圈现存的内容"重抓一次。
    // 之前只在进页面时拉一次并长期缓存，被清理掉的歌曲会一直挂在队列里，
    // 播到它就会解析失败、甚至误跳到别的歌。
    if (changed) {
      void ensureQueue(true).then((list) => {
        const idx = list.findIndex((x) => x.key === currentKey);
        // 同步队列游标，保证"下一首"是从这首歌往后接，而不是从第 0 首重新开始
        if (idx >= 0) queueAt = idx;
      });
    } else {
      const idx = queue.findIndex((x) => x.key === currentKey);
      if (idx >= 0) queueAt = idx;
    }
  }

  const seek = () => {
    try {
      el.currentTime = at;
    } catch {
      /* 不支持 seek 就从头播 */
    }
  };
  if (el.readyState >= 1) seek();
  else el.addEventListener("loadedmetadata", seek, { once: true });

  suppressPause = true;
  el.play()
    .then(() => {
      // 接上了才把原来的关掉，避免两路同时响
      try {
        playing.pause();
      } catch {
        /* ignore */
      }
      suppressPause = false;
      isGlobalPlaying.value = true;
      wantPlaying = true;
      nativePlaybackService(true);
    })
    .catch(() => {
      suppressPause = false;
      // 被自动播放策略拦了（NotAllowedError）。分两种情况兜底：
      if (playing.parentNode) {
        // 元素在 DOM 里 —— 搬进隐藏容器就能继续播
        stashPlayingMedia();
        return;
      }
      // 元素是游离的（APlayer 那种）搬不了，只能等用户下一次触摸时再续播。
      // 用户这会儿正在点导航，很快就会有一次触摸，基本无感。
      const resume = () => {
        document.removeEventListener("touchstart", resume, true);
        document.removeEventListener("click", resume, true);
        el.play().catch(() => {
          /* 还是不行就认了，至少没把原来的停了 */
        });
      };
      document.addEventListener("touchstart", resume, true);
      document.addEventListener("click", resume, true);
    });
};

/** 兜底：把正在播的媒体搬进隐形容器（元素始终在文档里，播放不会中断） */
export const stashPlayingMedia = () => {
  if (typeof document === "undefined") return;
  if (stashed) return;

  const playing = findPlayingAudio();
  if (!playing || !playing.parentNode) return;

  ensureHost();
  stashed = {
    el: playing as unknown as HTMLElement,
    parent: playing.parentNode,
    next: playing.nextSibling,
  };
  host!.appendChild(playing as unknown as HTMLElement);
};

/** 路由进入后调：正在播的不动（送回去下次又要交接，中途任何一次销毁都可能停） */
export const unstashPlayingMedia = () => {
  if (!stashed) return;
  if (!stashed.parent.isConnected) return;
  const el = stashed.el as HTMLMediaElement;
  if (el && !el.paused && !el.ended) return;
  try {
    stashed.parent.insertBefore(stashed.el, stashed.next);
  } catch {
    /* 原位置没了就算了 */
  }
  stashed = null;
};

/** 界面上的胶囊用：暂停 / 继续 */
export const toggleGlobalPlay = () => {
  const el = ensureEl();
  if (el.paused) {
    wantPlaying = true;
    nativePlaybackService(true);
    el.play().catch(() => {
      /* 用户手势触发的，正常不会被拦 */
    });
  } else {
    wantPlaying = false;
    nativePlaybackService(false);
    el.pause();
  }
};

/** 界面上的胶囊用：彻底关掉 */
export const stopGlobalPlay = () => {
  wantPlaying = false;
  currentKey = "";
  playingKey.value = "";
  nowPlaying.value = { name: "", artist: "" };
  nativePlaybackService(false);
  if (!globalEl) {
    hasGlobalTrack.value = false;
    return;
  }
  try {
    globalEl.pause();
    globalEl.removeAttribute("src");
    globalEl.load();
  } catch {
    /* ignore */
  }
  globalSrc.value = "";
  isGlobalPlaying.value = false;
  hasGlobalTrack.value = false;
};

/**
 * v32：原生 onPause 时调（切出去 / 熄屏 / 拉相册）。
 *
 * 为什么需要它：Android 侧的 onPause 现在必须**同步**调用 super.onPause()
 * （异步调用会把 Activity 生命周期搞乱，直接闪退 —— v31 的坑），
 * 于是不能再靠"跳过 onPause"来保活。这里改成：生命周期正常走，
 * 由页面自己在后台把该响的重新拉起来。
 *
 * 只在「用户意图是播放」且「全局播放器确实被系统暂停了」时才动手，
 * 用户自己按过暂停的不会被强行续播。
 */
export const keepPlayingInBackground = () => {
  // v34：页内 APlayer 直接播、还没发生 handoff 的情况同样算"用户想听"，
  // 否则刚点播放就切出去时，既不会起前台服务，也不会把声音拉回来。
  if (!wantPlaying && isAnyMediaPlaying()) wantPlaying = true;
  if (!wantPlaying) return;

  // 有前台服务才有后台优先级，切出去半小时也不会被系统冻掉
  nativePlaybackService(true);

  const el = globalEl;
  if (el && el.src && el.paused && !el.ended) {
    el.play().catch(() => {
      /* 后台被拦就算了，回到前台再点一下就能继续 */
    });
  }

  // 页内元素被系统静掉时也补一次（换页后它可能已经销毁，出错就忽略）
  const inline = lastActive;
  if (inline && inline !== el && inline.paused && !inline.ended && inline.src) {
    try {
      inline.play().catch(() => {
        /* ignore */
      });
    } catch {
      /* ignore */
    }
  }
};

/* ==================================================================
 * v33：播放列表 + 播放模式（单曲循环 / 列表循环 / 随机）
 *
 * 需求原话：「切换的内容是朋友圈里面所有人发的歌曲，它会自动进行切换」。
 * 所以队列不是"当前页面渲染出来的那几个 APlayer"，而是后端 /memo/musicList
 * 返回的**全部歌曲**（按发布时间正序，老的在前，符合顺着听的直觉）。
 *
 * 关键点：歌曲地址是懒解析的。
 * 朋友圈里存的是 meting 的 server/type/id，不是音频直链；要真的播得先请
 * /meting 把 ID 换成 url。一次拉全量列表只为拿到"顺序"，真正要播下一首时
 * 才解析那一首 —— 100 首歌也只花 1 次请求，不至于一进页面就打 100 个接口。
 * ================================================================== */

export type PlayMode = "list" | "one" | "random";

export type MusicItem = {
  memoId: number;
  key: string;
  id: string;
  server: string;
  type: string;
  api: string;
  nickname: string;
  createdAt: string;
};

type TrackMeta = { url: string; name: string; artist: string; pic: string };

const MODE_KEY = "mm-play-mode";

const readMode = (): PlayMode => {
  try {
    const v = localStorage.getItem(MODE_KEY);
    if (v === "list" || v === "one" || v === "random") return v;
  } catch {
    /* 无痕模式拿不到 localStorage */
  }
  return "list";
};

/** 当前播放模式（胶囊上那个按钮就是切它） */
export const playMode = ref<PlayMode>(readMode());
/** 正在播的歌名 / 歌手，胶囊上显示 */
export const nowPlaying = ref<{ name: string; artist: string }>({ name: "", artist: "" });
/** 队列长度，胶囊用来判断有没有"下一首"可切 */
export const queueSize = ref(0);
/** v40：播放列表面板直接渲染这一份（和内部 queue 同源，删歌后同步刷新） */
export const playlist = ref<MusicItem[]>([]);
/** v54：被滑掉的那几首（「恢复已删」面板渲染这一份） */
export const hiddenItems = ref<MusicItem[]>([]);
/** v40：当前正在播的那一条的 key（列表里高亮用） */
export const playingKey = ref("");

export const playModeLabel = (m: PlayMode = playMode.value) =>
  m === "one" ? "单曲循环" : m === "random" ? "随机播放" : "列表循环";

/** 列表循环 → 单曲循环 → 随机播放 → 列表循环 */
export const cyclePlayMode = () => {
  const order: PlayMode[] = ["list", "one", "random"];
  const next = order[(order.indexOf(playMode.value) + 1) % order.length];
  playMode.value = next;
  try {
    localStorage.setItem(MODE_KEY, next);
  } catch {
    /* ignore */
  }
  return next;
};

let queue: MusicItem[] = [];
let queueLoading: Promise<MusicItem[]> | null = null;
/** 队列最近一次拉取的时间戳（v34：用来判断缓存是否过期） */
let queueTime = 0;
/** 上一次成功播的条目下标（解析失败要能继续往后走） */
let queueAt = 0;
/** 现在播的是哪一首（server|type|id），空 = 不知道 */
let currentKey = "";

/* ------------------------------------------------------------------
 * 本机「已删」名单
 *
 * 【v52】曾经整套移除过：v40 的实现是**只增不减**，删掉的 key 永远留在手机上，
 * 于是「播放列表 1」和「恢复已删 6」两个怪现象同时出现。
 *
 * 【v54】按用户要求把滑动删除装回来，但改成**可收敛**的：
 *   · 删掉的歌进「恢复已删」，随时能一键恢复或单首恢复；
 *   · 每次拉列表时，把服务端已经不存在（朋友圈被删了/作者没了）的 key
 *     从名单里自动剔除 —— 名单不会再无限膨胀；
 *   · 名单只记「你手动隐藏了哪首」，歌单本身仍以服务端为准，
 *     所以新发的朋友圈里的歌下次打开就会自动出现。
 * ------------------------------------------------------------------ */

const HIDDEN_KEY = "mm-playlist-hidden";
const NAMES_KEY = "mm-track-names";

const readJSON = <T,>(key: string, fallback: T): T => {
  try {
    const raw = localStorage.getItem(key);
    return raw ? (JSON.parse(raw) as T) : fallback;
  } catch {
    return fallback;
  }
};

const writeJSON = (key: string, value: unknown) => {
  try {
    localStorage.setItem(key, JSON.stringify(value));
  } catch {
    /* 无痕模式写不了，本次会话内仍然有效 */
  }
};

/** 被用户滑掉的 key（只存 key，曲名从 nameCache / 服务端补） */
const hiddenKeys = new Set<string>(readJSON<string[]>(HIDDEN_KEY, []).filter(Boolean));

/** 「恢复已删」里有多少首（面板上的角标） */
export const hiddenCount = ref(hiddenKeys.size);

const persistHidden = () => {
  hiddenCount.value = hiddenKeys.size;
  try {
    if (!hiddenKeys.size) localStorage.removeItem(HIDDEN_KEY);
    else localStorage.setItem(HIDDEN_KEY, JSON.stringify([...hiddenKeys]));
  } catch {
    /* 无痕模式：本次会话内仍然生效 */
  }
};

/** key → 曲名/歌手（播过的歌会被记下来，列表面板不用为每首歌打一次接口） */
const nameCache: Record<string, { name: string; artist: string }> = readJSON(NAMES_KEY, {});
export const trackNames = ref<Record<string, { name: string; artist: string }>>({
  ...nameCache,
});

const rememberName = (key: string, name: string, artist: string) => {
  if (!key || !name) return;
  if (nameCache[key] && nameCache[key].name === name) return;
  nameCache[key] = { name, artist };
  trackNames.value = { ...nameCache };
  writeJSON(NAMES_KEY, nameCache);
};

/** 播过的歌顺手记一下曲名，列表面板能直接显示 */
export const rememberTrackName = (key: string, name: string, artist: string) =>
  rememberName(key, name, artist);

/**
 * 把曲名缓存里「已经不在播放列表中的 key」删掉（v52）。
 *
 * 目的和播放列表同一件事：删掉的朋友圈不该再在本地留下任何痕迹。
 * 以前这份缓存只增不减，几千首歌之后既占空间又让人误以为"歌还在"。
 */
const pruneNameCache = (list: MusicItem[]) => {
  const alive = new Set(list.map((x) => x.key));
  let dirty = false;
  for (const k of Object.keys(nameCache)) {
    if (alive.has(k)) continue;
    delete nameCache[k];
    dirty = true;
  }
  if (!dirty) return;
  trackNames.value = { ...nameCache };
  writeJSON(NAMES_KEY, nameCache);
};

/**
 * 从 meting-js 元素反查"这是哪一首"。
 * APlayer 的 audio 是游离元素，拿不到父节点，只能反过来遍历页面上的
 * meting-js：谁身上的 aplayer.audio 就是它，那这个元素外面的 wrapper
 * （data-mm-music）就是这首歌的 key。
 */
const findInlineMusic = (
  el: HTMLMediaElement,
): { key: string; name: string; artist: string } | null => {
  if (typeof document === "undefined") return null;
  try {
    const nodes = document.querySelectorAll("meting-js") as unknown as HTMLElement[];
    for (let i = 0; i < nodes.length; i++) {
      const player = (nodes[i] as any).aplayer;
      if (!player || player.audio !== el) continue;
      const wrap = nodes[i].closest("[data-mm-music]") as HTMLElement | null;
      const key = wrap?.dataset?.mmMusic || "";
      let name = "";
      let artist = "";
      try {
        const audios = player.list?.audios || [];
        const cur = audios[player.list?.index ?? 0] || audios[0];
        name = cur?.name || "";
        artist = cur?.artist || "";
      } catch {
        /* 拿不到标题不影响播放 */
      }
      return { key, name, artist };
    }
  } catch {
    /* 页面结构变了就当不知道 */
  }
  return null;
};

/** 拉全量播放列表（缓存一份；force 才重新拉） */
export const ensureQueue = async (force = false): Promise<MusicItem[]> => {
  if (!force && queue.length) return queue;
  if (!force && queueLoading) return queueLoading;
  queueLoading = (async () => {
    try {
      const list = await useMyFetch<MusicItem[]>("/memo/musicList", {});
      // v52：后端返回的就是「现存朋友圈里插的歌」，这里不再做任何本机过滤 ——
      // 以前那层 hidden 过滤正是「列表比朋友圈少几首」的根源。
      queue = Array.isArray(list) ? list.filter((x) => x && x.key) : [];
      pruneNameCache(queue);
      // v54：服务端已经不存在的歌，从「已删」名单里剔掉，名单不会无限膨胀
      pruneHidden(queue);
    } catch {
      // 拉失败时保留上一次的队列 —— 网络抖一下不该让正在放的歌失去"下一首"
      if (!queue.length) queue = [];
    } finally {
      queueLoading = null;
    }
    queueTime = Date.now();
    rebuildPlaylist();
    if (queueAt >= playlist.value.length) queueAt = 0;
    return queue;
  })();
  return queueLoading;
};

/** 当前可见的队列（隐藏的歌不参与播放，免得"下一首"跳到一首看不见的歌上） */
const visibleQueue = () => queue.filter((x) => !hiddenKeys.has(x.key));

/** 按 hidden 名单把「可见列表」和「已删列表」重算一遍 */
const rebuildPlaylist = () => {
  playlist.value = queue.filter((x) => !hiddenKeys.has(x.key));
  hiddenItems.value = queue.filter((x) => hiddenKeys.has(x.key));
  queueSize.value = playlist.value.length;
};

/** 服务端没了的 key 从名单移除 */
const pruneHidden = (list: MusicItem[]) => {
  if (!hiddenKeys.size) return;
  const alive = new Set(list.map((x) => x.key));
  let dirty = false;
  for (const k of [...hiddenKeys]) {
    if (alive.has(k)) continue;
    hiddenKeys.delete(k);
    dirty = true;
  }
  if (dirty) persistHidden();
};

/** 滑动删除：本机把这首收进「恢复已删」，服务端不受影响 */
export const removeFromQueue = (key: string) => {
  if (!key || hiddenKeys.has(key)) return;
  hiddenKeys.add(key);
  persistHidden();
  rebuildPlaylist();
};

/** 恢复：不传 key 就全恢复 */
export const restoreHidden = (key?: string) => {
  if (key) {
    if (!hiddenKeys.delete(key)) return;
  } else {
    if (!hiddenKeys.size) return;
    hiddenKeys.clear();
  }
  persistHidden();
  rebuildPlaylist();
};

/** 缓存超过 60s 就当过期（v34：保证"播的时候抓的是当下现存的歌"） */
const queueStale = () => !queueTime || Date.now() - queueTime > 60_000;

/** 强制立刻重拉一次播放列表（删/发朋友圈后调用，让列表当场对齐） */
export const refreshQueue = () => ensureQueue(true);

/** 把 server/type/id 换成能直接播的音频地址 */
const resolveTrack = async (item: MusicItem): Promise<TrackMeta | null> => {
  try {
    const url = resolveMetingApi(item.api || "")
      .replace(":server", encodeURIComponent(item.server || "netease"))
      .replace(":type", encodeURIComponent(item.type || "song"))
      .replace(":id", encodeURIComponent(item.id))
      .replace(":auth", "")
      .replace(":r", String(Math.random()));
    const res = await fetch(url, { credentials: "omit" });
    const data: any = await res.json();
    const first = Array.isArray(data) ? data[0] : data;
    if (!first || !first.url) return null;
    // v40：解析成功就顺手记住曲名，播放列表面板不用再为它打一次接口
    rememberName(item.key, first.name || "", first.artist || "");
    return {
      url: String(first.url),
      name: first.name || "",
      artist: first.artist || "",
      pic: first.pic || "",
    };
  } catch {
    return null;
  }
};

/** 真正切到某一首：设地址 + 播 + 更新胶囊文案 */
const startTrack = (meta: TrackMeta, key: string) => {
  const el = ensureEl();
  el.src = meta.url;
  globalSrc.value = meta.url;
  hasGlobalTrack.value = true;
  nowPlaying.value = { name: meta.name, artist: meta.artist };
  currentKey = key;
  playingKey.value = key;
  wantPlaying = true;
  el.play()
    .then(() => {
      isGlobalPlaying.value = true;
      nativePlaybackService(true);
    })
    .catch(() => {
      /* 被拦就等用户点一下胶囊上的播放 */
    });
};

/**
 * 播队列里的第 index 首（解析不出来就往后跳，最多绕一圈）。
 * @returns 是否成功播出声音
 */
export const playQueueAt = async (index: number): Promise<boolean> => {
  await ensureQueue(queueStale());
  // v54：只在「看得见的歌」里走，否则删掉的歌还会被播到
  const list = visibleQueue();
  if (!list.length) return false;

  let i = Number.isFinite(index) ? index : 0;
  // 最多试 5 首：断网时 /meting 全都会失败，不能一口气打上百个请求
  const maxTries = Math.min(list.length, 5);
  for (let tried = 0; tried < maxTries; tried++) {
    if (i >= list.length) i = 0;
    if (i < 0) i = list.length - 1;
    const meta = await resolveTrack(list[i]);
    if (meta) {
      queueAt = i;
      startTrack(meta, list[i].key);
      return true;
    }
    i += 1;
  }
  return false;
};

/** 列表里"下一首"的下标（单曲循环也返回下一首，手动切歌时不该卡住） */
const nextIndex = (): number => {
  const list = visibleQueue();
  if (!list.length) return 0;
  if (playMode.value === "random" && list.length > 1) {
    let r = queueAt;
    while (r === queueAt) r = Math.floor(Math.random() * list.length);
    return r;
  }
  const found = currentKey ? list.findIndex((x) => x.key === currentKey) : -1;
  const base = found >= 0 ? found : queueAt;
  return (base + 1) % list.length;
};

/** 手动切下一首（胶囊上的 ⏭），不受"单曲循环"限制 */
export const playNext = async () => {
  await ensureQueue();
  return playQueueAt(nextIndex());
};

/** v40：按 key 播放（播放列表面板点某一行） */
export const playTrack = async (key: string) => {
  if (!key) return false;
  await ensureQueue();
  const idx = visibleQueue().findIndex((x) => x.key === key);
  return playQueueAt(idx >= 0 ? idx : 0);
};

/** v40：给播放列表面板补曲名。
 *
 * 列表里的歌来自朋友圈的 ext.music，只存了 server/type/id，没有歌名。
 * 想在面板上显示"歌名 - 歌手"就得挨个请 /meting 解析，100 首就是 100 次请求，
 * 走 frp 的中转线上这是不可接受的。所以：只补**前 limit 首还没名字的**，
 * 一首一首来（不并发），解析到就存 localStorage，下次打开直接有名字。
 */
export const resolveQueueNames = async (limit = 8) => {
  let done = 0;
  for (const item of queue) {
    if (done >= limit) break;
    if (!item?.key || trackNames.value[item.key]) continue;
    done += 1;
    await resolveTrack(item);
  }
};

/**
 * 一首播完时被调用。
 * 这是「切到别的页面后放完一首就停」的修复点：以前根本没人监听 ended。
 */
const onMediaEnded = (el: HTMLMediaElement) => {
  // 只管音频；视频播完不自动跳歌
  if (el.tagName !== "AUDIO") return;

  if (el !== globalEl) {
    // 页内 APlayer 自己播完：先记下是哪一首，再把声音接到全局播放器上继续。
    // 认不出来（比如 meting-js 已经不在页面上）就什么都不做，免得乱放歌。
    const inline = findInlineMusic(el);
    if (!inline || !inline.key) return;
    currentKey = inline.key;
    playingKey.value = inline.key;
    rememberName(inline.key, inline.name, inline.artist);
    if (inline.name || inline.artist) {
      nowPlaying.value = { name: inline.name, artist: inline.artist };
    }
    const idx = queue.findIndex((x) => x.key === currentKey);
    if (idx >= 0) queueAt = idx;
  } else if (!currentKey) {
    // 全局播放器在不认识这首歌的情况下播完了 —— 从列表第一首接着放，
    // 总比彻底没声音强（用户是冲着"一直播下去"来的）
    void playQueueAt(0);
    return;
  }

  if (playMode.value === "one") {
    // 单曲循环：原地重播
    try {
      el.currentTime = 0;
      wantPlaying = true;
      el.play().catch(() => {
        /* ignore */
      });
      return;
    } catch {
      /* 重播失败就落下去走下一首 */
    }
  }

  void playNext();
};
