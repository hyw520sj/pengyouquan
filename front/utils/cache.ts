/**
 * 本地缓存层（IndexedDB）。
 *
 * 为什么不是 localStorage：
 *   localStorage 各浏览器配额只有 5MB 左右，连一个月的文字朋友圈都装不下，
 *   更别说图片。IndexedDB 在 Android WebView 里可以按站点配额用几百 MB 到几 GB，
 *   而且能直接存 Blob（图片/视频），不用 base64（base64 会膨胀 33%）。
 *
 * 三条硬规则（对应需求里的「上限 5G / 只留最新 / 文字优先」）：
 *   1. 总占用硬上限 CACHE_LIMIT_BYTES = 5GB，超了就淘汰。
 *      2026-11-04 从 1GB 提到 5GB：用户明确要求视频也进缓存，
 *      一段朋友圈视频动辄 20~100MB，1GB 连一天都撑不住。
 *   2. 淘汰顺序：**先删媒体（图片/视频），再删文字**。
 *      文字极小（一条朋友圈几百字节），删了体验损失大；
 *      媒体大，删了下次滑动还能重新下。
 *      这就是「优先缓存文字内容」的落地方式。
 *   3. 同类里先删「最久没被访问」的（LRU 用 hit 字段记，不是创建时间）。
 *      这样「只保留最新数据」= 保留最近真正看过的，而不是最近下载过的。
 *
 * 单文件上限 SINGLE_MEDIA_LIMIT = 300MB：
 *   再大的东西进来一次就能把预算吃掉一大块，直接不落盘
 *   （只在内存里 objectURL 播放，用完就释放）。
 */

export type CacheKind = "text" | "media";

/** 总容量硬上限：5GB */
export const CACHE_LIMIT_BYTES = 5 * 1024 * 1024 * 1024;

/* ==================================================================
 * 媒体分档（v50）
 *
 * 一张朋友圈图片在服务端有三种规格，视频是第四种。它们的体积差两个数量级，
 * 所以不能再用一个「300MB 以内都落盘」的粗暴规则：
 *
 *   thumb   缩略图   10~80KB   宫格用，命中率最高，必须缓存
 *   preview 预览图   0.1~1MB   点开大图时显示的那张（服务端 /preview，原分辨率 JPEG q20）
 *   orig    原图     1~8MB     点「查看原图」才拉
 *   video   视频     5~300MB   点播放才拉
 *
 * 每档各自有单文件上限 + 有效期；超上限的不落盘（只在内存里用 objectURL），
 * 过期条目在读取时惰性删除（用户下次访问会自动重新下载一份新的）。
 *
 * 有效期定 30 天而不是永久：
 *   上传路径带日期和内容 hash，URL 变了就是新条目，旧条目自然被 LRU 淘汰；
 *   给一个上限是为了兜住「文件被人工替换但路径没变」这种边缘情况，
 *   也避免用户几个月不清理时缓存无限膨胀。
 * ================================================================== */

export type MediaKind = "thumb" | "preview" | "orig" | "video";

export const MEDIA_POLICY: Record<
  MediaKind,
  { maxBytes: number; ttlMs: number; label: string }
> = {
  thumb: { maxBytes: 2 * 1024 * 1024, ttlMs: 30 * 864e5, label: "缩略图" },
  preview: { maxBytes: 8 * 1024 * 1024, ttlMs: 30 * 864e5, label: "预览图" },
  orig: { maxBytes: 32 * 1024 * 1024, ttlMs: 30 * 864e5, label: "原图" },
  video: { maxBytes: 300 * 1024 * 1024, ttlMs: 30 * 864e5, label: "视频" },
};

/** 兼容旧常量：视频的上限就是最宽的那一档 */
export const SINGLE_MEDIA_LIMIT = MEDIA_POLICY.video.maxBytes;

/**
 * 从地址猜资源类型。调用方知道类型时**应该显式传**，
 * 这个函数只是兜底（比如 MyFancyBox 从 DOM 属性里捞到的地址）。
 */
export const guessMediaKind = (url: string): MediaKind => {
  if (!url) return "orig";
  const p = url.split("#")[0].split("?")[0].toLowerCase();
  if (/\.(mp4|m4v|mov|webm|mkv|avi)$/.test(p)) return "video";
  if (p.startsWith("/preview/")) return "preview";
  if (/_thumb|_preview|thumb\./.test(p)) return "thumb";
  return "orig";
};

/** 每写这么多次触发一次容量检查，避免每次写入都全表扫描 */
const PRUNE_EVERY_N_WRITES = 15;

const DB_NAME = "moments-cache";
const DB_VERSION = 1;
const STORE = "kv";
const IDX_KIND = "by_kind";
const IDX_HIT = "by_hit";

type Rec = {
  /** 业务键，例如 `memo:list:1:10` / `media:/upload/2026-10/x.jpg` */
  k: string;
  kind: CacheKind;
  /** text 存 JSON 字符串；media 存 Blob */
  data: any;
  /** 占用字节数（text 按 UTF-8 实际长度算） */
  size: number;
  /** 写入时间 */
  ts: number;
  /** 最后一次读取时间，LRU 依据 */
  hit: number;
  /** 过期时间点（media 才有），undefined = 永不过期 */
  expireAt?: number;
  /** 媒体分档：thumb / preview / orig / video */
  mk?: MediaKind;
};

type Meta = {
  k: string;
  kind: CacheKind;
  size: number;
  hit: number;
  ts?: number;
  expireAt?: number;
  mk?: MediaKind;
};

/**
 * 本次会话的媒体命中统计（v52）。
 *
 * 为什么要暴露这个：用户反馈「明明缓存过了，打开还在转圈、流量还在跑」，
 * 而这种问题光看代码没法证伪 —— 必须让手机上能直接看到
 * 「这次启动到底命中了几次、真正联网下载了几次」。
 * 设置 → 本地缓存 里展示的就是这几个数。
 *
 *   memHit   内存 objectURL 命中（滚动/切页反复用同一张图）
 *   diskHit  IndexedDB 命中（重启 App 后仍然命中，这条才是"离线可用"的证据）
 *   network  真的发起了一次下载
 *   failed   下载失败 / 落盘失败
 *   bytesIn  本次会话实际下载的字节数（估算流量）
 */
export const cacheHitStats = {
  memHit: 0,
  diskHit: 0,
  network: 0,
  failed: 0,
  bytesIn: 0,
};

/**
 * 缓存写入计数器（v55）。
 *
 * 用途：有些地方需要「先确认本地到底有没有」再决定 UI。比如大图左下角那颗
 * 「查看原图」按钮 —— 只要原图已经在本地，就根本不该出现。
 * 判定一次 miss 之后不能永远认死，否则用户长按保存（把原图落了盘）再打开，
 * 按钮还挂着。比这个计数器：数值变了就说明中间有写入，值得再问一次。
 */
export const cacheWriteTick = { v: 0 };

/** 统计归零（«清空缓存» 之后调用，避免旧数字误导） */
export const resetCacheHitStats = () => {
  cacheHitStats.memHit = 0;
  cacheHitStats.diskHit = 0;
  cacheHitStats.network = 0;
  cacheHitStats.failed = 0;
  cacheHitStats.bytesIn = 0;
};

/* ------------------------------------------------------------------
 * 数据库句柄
 * ------------------------------------------------------------------ */

let dbPromise: Promise<IDBDatabase | null> | null = null;
let writeCount = 0;
/** 内存里记一份总量，省掉每次查表的开销；undefined 表示还没算过 */
let knownBytes: number | undefined;

const hasIDB = () =>
  typeof indexedDB !== "undefined" && indexedDB !== null;

const openDB = (): Promise<IDBDatabase | null> => {
  if (dbPromise) return dbPromise;
  if (!hasIDB()) {
    dbPromise = Promise.resolve(null);
    return dbPromise;
  }

  dbPromise = new Promise<IDBDatabase | null>((resolve) => {
    let req: IDBOpenDBRequest;
    try {
      req = indexedDB.open(DB_NAME, DB_VERSION);
    } catch {
      resolve(null);
      return;
    }

    req.onupgradeneeded = () => {
      const db = req.result;
      if (!db.objectStoreNames.contains(STORE)) {
        const os = db.createObjectStore(STORE, { keyPath: "k" });
        os.createIndex(IDX_KIND, "kind", { unique: false });
        os.createIndex(IDX_HIT, "hit", { unique: false });
      }
    };

    req.onsuccess = () => resolve(req.result);
    // 无痕模式 / 配额被禁用时会走这里，直接降级成"没有缓存"，不能让整页挂掉
    req.onerror = () => resolve(null);
    req.onblocked = () => resolve(null);
  });

  return dbPromise;
};

const tx = async <T>(
  mode: IDBTransactionMode,
  fn: (store: IDBObjectStore) => IDBRequest<T> | void,
): Promise<T | undefined> => {
  const db = await openDB();
  if (!db) return undefined;

  return new Promise<T | undefined>((resolve) => {
    let request: IDBRequest<T> | void;
    let transaction: IDBTransaction;
    try {
      transaction = db.transaction(STORE, mode);
      request = fn(transaction.objectStore(STORE)) as IDBRequest<T> | void;
    } catch {
      resolve(undefined);
      return;
    }

    let result: T | undefined;
    if (request) {
      (request as IDBRequest<T>).onsuccess = () => {
        result = (request as IDBRequest<T>).result;
      };
    }
    transaction.oncomplete = () => resolve(result);
    transaction.onerror = () => resolve(undefined);
    transaction.onabort = () => resolve(undefined);
  });
};

/* ------------------------------------------------------------------
 * 容量管理
 * ------------------------------------------------------------------ */

const listMeta = async (): Promise<Meta[]> => {
  const db = await openDB();
  if (!db) return [];

  return new Promise<Meta[]>((resolve) => {
    const out: Meta[] = [];
    let transaction: IDBTransaction;
    try {
      transaction = db.transaction(STORE, "readonly");
    } catch {
      resolve(out);
      return;
    }
    const req = transaction.objectStore(STORE).openCursor();
    req.onsuccess = () => {
      const cur = req.result as IDBCursorWithValue | null;
      if (!cur) {
        resolve(out);
        return;
      }
      const v = cur.value as Rec;
      out.push({
        k: v.k,
        kind: v.kind,
        size: v.size || 0,
        hit: v.hit || 0,
        ts: v.ts,
        expireAt: v.expireAt,
        mk: v.mk,
      });
      cur.continue();
    };
    req.onerror = () => resolve(out);
  });
};

/**
 * 把总占用压到上限以内。
 * 先删媒体、再删文字；同类里先删最久没访问的。
 * 返回被删掉的字节数和条数，便于日志与自测断言。
 */
export const pruneCache = async (): Promise<{ removed: number; bytes: number; total: number }> => {
  const all = await listMeta();
  if (!all.length) {
    knownBytes = 0;
    return { removed: 0, bytes: 0, total: 0 };
  }

  let total = all.reduce((s, r) => s + r.size, 0);
  const before = total;

  // 先清掉已经过期的媒体（v50）：过期条目本来读不到了，占着空间纯属浪费
  const now = Date.now();
  const expired = all.filter(r => r.expireAt && now > r.expireAt);
  for (const r of expired) {
    await cacheDelete(r.k, { skipPrune: true });
    total -= r.size;
  }

  if (total <= CACHE_LIMIT_BYTES) {
    knownBytes = Math.max(0, total);
    return { removed: expired.length, bytes: before - Math.max(0, total), total: Math.max(0, total) };
  }

  const media = all
    .filter(r => r.kind === "media" && !expired.includes(r))
    .sort((a, b) => a.hit - b.hit);
  const text = all
    .filter(r => r.kind === "text")
    .sort((a, b) => a.hit - b.hit);

  let removed = expired.length;
  for (const r of [...media, ...text]) {
    if (total <= CACHE_LIMIT_BYTES) break;
    await cacheDelete(r.k, { skipPrune: true });
    total -= r.size;
    removed++;
  }

  knownBytes = Math.max(0, total);
  return { removed, bytes: before - Math.max(0, total), total: Math.max(0, total) };
};

const maybePrune = () => {
  writeCount++;
  if (writeCount % PRUNE_EVERY_N_WRITES !== 0) return;
  // 后台跑，不阻塞写入方
  void pruneCache();
};

/* ------------------------------------------------------------------
 * 读
 * ------------------------------------------------------------------ */

/**
 * 读缓存。命中时顺手把 hit（最近访问时间）刷新成现在——
 * LRU 淘汰靠它，不刷新的话"天天看的老内容"会被当成旧数据删掉。
 */
export const cacheGet = async <T = any>(key: string): Promise<T | undefined> => {
  const rec = await tx<Rec>("readonly", store => store.get(key));
  if (!rec) return undefined;

  // 惰性过期（v50）：读到了但已经超过该档的有效期，直接删掉当没有。
  // 放在这里而不是定时器里 —— 用一个 setTimeout 扫全表既浪费电，
  // 又会跟 App 前后台切换打架；只在真正有人要读的时候判一次最划算。
  if (rec.expireAt && Date.now() > rec.expireAt) {
    void cacheDelete(key, { skipPrune: true });
    return undefined;
  }

  // 刷新访问时间：单独一笔小事务，失败也不影响这次读取
  void tx("readwrite", store => {
    rec.hit = Date.now();
    store.put(rec);
  });

  if (rec.kind === "text") {
    try {
      return JSON.parse(rec.data) as T;
    } catch {
      return undefined;
    }
  }
  return rec.data as T;
};

/** 只判存在，不刷新 LRU（用于"要不要走网络"的快速分支） */
export const cacheHas = async (key: string) => {
  const rec = await tx<Rec>("readonly", store => store.get(key));
  return !!rec;
};

/* ------------------------------------------------------------------
 * 写
 * ------------------------------------------------------------------ */

const put = async (rec: Rec) => {
  const bytes = await tx("readwrite", store => store.put(rec) as IDBRequest<IDBValidKey>);
  if (bytes === undefined) return false;
  knownBytes = (knownBytes ?? 0) + rec.size;
  cacheWriteTick.v++;
  maybePrune();
  return true;
};

/** 写文字类数据。value 会被 JSON 序列化，读取时自动 parse。 */
export const cacheSetText = async (key: string, value: any): Promise<boolean> => {
  let json: string;
  try {
    json = JSON.stringify(value);
  } catch {
    return false;
  }
  if (json === undefined) return false;

  const now = Date.now();
  // 同一 key 覆盖写时先扣掉旧体积，避免 knownBytes 虚高
  const old = await tx<Rec>("readonly", store => store.get(key));
  if (old) knownBytes = Math.max(0, (knownBytes ?? 0) - old.size);

  return put({
    k: key,
    kind: "text",
    data: json,
    size: new Blob([json]).size,
    ts: now,
    hit: now,
  });
};

/**
 * 写媒体（图片三档 / 视频）。
 *
 * @param kind 资源分档。不传就按地址猜（能传就传，猜只是兜底）
 *
 * 超过该档 maxBytes 的直接拒绝落盘 —— 一个超大视频能把整个预算吃光，
 * 而它下次能不能命中还得看用户记不记得自己看过。
 */
export const cacheSetMedia = async (
  url: string,
  blob: Blob,
  kind?: MediaKind,
): Promise<boolean> => {
  if (!blob || !blob.size) return false;

  const mk = kind || guessMediaKind(url);
  const policy = MEDIA_POLICY[mk];
  if (blob.size > policy.maxBytes) return false;

  const key = mediaKeyOf(url);
  const old = await tx<Rec>("readonly", store => store.get(key));
  if (old) knownBytes = Math.max(0, (knownBytes ?? 0) - old.size);

  const now = Date.now();
  return put({
    k: key,
    kind: "media",
    data: blob,
    size: blob.size,
    ts: now,
    hit: now,
    expireAt: now + policy.ttlMs,
    mk,
  });
};

/* ------------------------------------------------------------------
 * 删 / 清空 / 统计
 * ------------------------------------------------------------------ */

export const cacheDelete = async (
  key: string,
  opts?: { skipPrune?: boolean },
): Promise<void> => {
  const old = await tx<Rec>("readonly", store => store.get(key));
  if (!old) return;
  await tx("readwrite", store => store.delete(key) as unknown as IDBRequest<undefined>);
  knownBytes = Math.max(0, (knownBytes ?? 0) - old.size);
  if (!opts?.skipPrune) maybePrune();
};

export const cacheClear = async (): Promise<void> => {
  await tx("readwrite", store => store.clear() as unknown as IDBRequest<undefined>);
  knownBytes = 0;
  writeCount = 0;
  // 内存里的 objectURL 也要一起放掉，否则图片还占着内存
  for (const url of objectUrlMemo.values()) URL.revokeObjectURL(url);
  objectUrlMemo.clear();
  // 命中统计一起归零：清空之后旧的命中数会误导人
  resetCacheHitStats();
};

export const cacheStats = async () => {
  const all = await listMeta();
  const total = all.reduce((s, r) => s + r.size, 0);
  knownBytes = total;

  // 分档统计（v50）：缩略图 / 预览图 / 原图 / 视频各占多少，
  // 出问题时一眼能看出「到底哪一档没进缓存」
  const byKind: Record<MediaKind, { count: number; bytes: number }> = {
    thumb: { count: 0, bytes: 0 },
    preview: { count: 0, bytes: 0 },
    orig: { count: 0, bytes: 0 },
    video: { count: 0, bytes: 0 },
  };
  for (const r of all) {
    if (r.kind !== "media") continue;
    const k = r.mk || guessMediaKind(r.k);
    byKind[k].count++;
    byKind[k].bytes += r.size;
  }

  return {
    count: all.length,
    textCount: all.filter(r => r.kind === "text").length,
    mediaCount: all.filter(r => r.kind === "media").length,
    bytes: total,
    limit: CACHE_LIMIT_BYTES,
    /** 0~1，给设置页画进度条用 */
    usage: total / CACHE_LIMIT_BYTES,
    byKind,
  };
};

/* ------------------------------------------------------------------
 * 媒体 src：一次下载即落盘，之后离线也能看
 * ------------------------------------------------------------------ */

/** url → objectURL 的内存表。同一条朋友圈反复进出不用反复读 IndexedDB。 */
const objectUrlMemo = new Map<string, string>();
/** 正在下载中的 url，避免同一个地址并发下载多次（九宫格同时出现同一张图时会发生） */
const inflight = new Map<string, Promise<string>>();

const MEMO_MAX = 150;

const memoSet = (key: string, url: string) => {
  if (objectUrlMemo.has(key)) return;
  objectUrlMemo.set(key, url);
  if (objectUrlMemo.size > MEMO_MAX) {
    // Map 迭代顺序就是插入顺序，删最早的
    const first = objectUrlMemo.keys().next().value;
    if (first !== undefined) {
      URL.revokeObjectURL(objectUrlMemo.get(first)!);
      objectUrlMemo.delete(first);
    }
  }
};

/**
 * 媒体缓存的 key（v50）。
 *
 * ⚠️ 以前直接用**绝对地址**（`https://your-domain.com:8443/upload/xxx.jpg`）当 key。
 * 但 App 有三条线路（lan / v6 / frp），同一张图在不同线路下的绝对地址不同 ——
 * 换一次线路，所有 key 全部变样，缓存**整体失效**，用户感受到的就是
 * 「明明看过，重新打开 App 又要转圈下载」。
 *
 * 现在只取 path（+ query）：
 *   `https://your-domain.com:8443/upload/x.jpg` → `/upload/x.jpg`
 * 相对路径、blob:、data: 原样返回。
 *
 * 之所以敢去掉域名：切换服务器地址时 `ServerGate` 会 `cacheClear()`，
 * 不会出现「两台服务器同名路径串图」。
 */
export const mediaKeyOf = (url: string) => {
  if (!url) return url;
  if (!/^https?:\/\//i.test(url)) return url;
  try {
    const u = new URL(url);
    return (u.pathname || "/") + (u.search || "");
  } catch {
    return url;
  }
};

/**
 * 把一个**同源**的图片地址变成可直接放进 <img src> 的地址，并顺手落盘。
 *
 * 行为：
 *   1. 内存里有 → 直接返回 objectURL（最快，滚动不闪）
 *   2. IndexedDB 里有 → 建 objectURL 返回（离线可用）
 *   3. 都没有 → fetch 一次拿 Blob（**只下这一次**，不会重复消耗流量），
 *      落盘并返回 objectURL
 *   4. 任何一步失败 → 返回原地址，让 <img> 自己走网络（不因为缓存坏了看不了图）
 *
 * 注意：必须同源。跨域图（豆瓣、B 站封面）没有 CORS 头，fetch 会失败，
 * 所以那些地址由调用方直接用 mediaImageUrl 走服务端代理，不要进这个函数。
 */
export const cachedMediaSrc = async (
  url: string,
  kind?: MediaKind,
): Promise<string> => {
  if (!url) return url;

  // 缓存一律按 path 存，换线路不影响命中；fetch 仍然用原始地址
  const key = mediaKeyOf(url);

  const mem = objectUrlMemo.get(key);
  if (mem) {
    memoSet(key, mem); // 刷新顺序，避免热点图被挤掉
    cacheHitStats.memHit++;
    return mem;
  }

  const pending = inflight.get(key);
  if (pending) return pending;

  const task = (async () => {
    // 先看磁盘
    const blob = await cacheGet<Blob>(key);
    if (blob instanceof Blob) {
      cacheHitStats.diskHit++;
      const obj = URL.createObjectURL(blob);
      memoSet(key, obj);
      return obj;
    }

    // 磁盘没有：只下载一次
    try {
      cacheHitStats.network++;
      const res = await fetch(url, { credentials: "omit" });
      if (!res.ok) {
        cacheHitStats.failed++;
        return url;
      }
      const fresh = await res.blob();
      if (!fresh.size) {
        cacheHitStats.failed++;
        return url;
      }
      cacheHitStats.bytesIn += fresh.size;

      // 超过该档上限的不落盘，但这次仍然用 objectURL 显示
      void cacheSetMedia(url, fresh, kind);
      const obj = URL.createObjectURL(fresh);
      memoSet(key, obj);
      return obj;
    } catch {
      cacheHitStats.failed++;
      return url;
    }
  })().finally(() => inflight.delete(key));

  inflight.set(key, task);
  return task;
};

/** 同步取已缓存的 src（拿不到就返回空串），给 SSR 首帧以外的地方用 */
export const peekMediaSrc = (url: string) => {
  if (!url) return "";
  return objectUrlMemo.get(mediaKeyOf(url)) || "";
};

/**
 * 只查本地、**绝不联网**地拿一个可播放地址（v48）。
 *
 * 和 cachedMediaSrc 的区别：
 *   cachedMediaSrc 在磁盘没命中时会去 fetch —— 用来"顺便把东西下下来"；
 *   这个函数只回答"本机到底有没有"，没有就返回空串。
 *
 * 为什么需要它：App 重启后 objectUrlMemo 是空的，而视频是用
 * `peekMediaSrc() || 远端地址` 决定播放源的 —— 于是明明磁盘里躺着整段视频，
 * 用户每次点播放还是走网络重新拉。表现就是「看过一次的视频，下次打开还要转圈」。
 * 点播放时先用它问一句，命中就直接用本地 blob，不耗流量也没有等待。
 *
 * 只读一次 Blob 句柄，不会把整段视频读进 JS 内存（浏览器里 Blob 是磁盘句柄）。
 */
export const readCachedMediaSrc = async (url: string): Promise<string> => {
  if (!url) return "";

  const key = mediaKeyOf(url);
  const mem = objectUrlMemo.get(key);
  if (mem) {
    cacheHitStats.memHit++;
    return mem;
  }

  try {
    const blob = await cacheGet<Blob>(key);
    if (blob instanceof Blob && blob.size > 0) {
      cacheHitStats.diskHit++;
      const obj = URL.createObjectURL(blob);
      memoSet(key, obj);
      return obj;
    }
  } catch {
    /* 读盘失败就当没有缓存，退回网络 */
  }
  return "";
};

/**
 * 只读本地、**绝不联网**地拿一份 Blob（v52）。
 *
 * 给「长按保存」用：命中就直接把字节交给原生写盘，一次网络请求都不发。
 * 没命中返回 null，调用方自己决定要不要走网络。
 *
 * 不复用 readCachedMediaSrc 是因为那里会顺带建 objectURL（保存根本不需要渲染），
 * 白白占一个 blob: 名额，还会把热门图挤掉。
 */
export const getCachedBlob = async (url: string): Promise<Blob | null> => {
  if (!url) return null;
  try {
    const blob = await cacheGet<Blob>(mediaKeyOf(url));
    if (blob instanceof Blob && blob.size > 0) {
      cacheHitStats.diskHit++;
      return blob;
    }
  } catch {
    /* 读盘失败就当没有 */
  }
  return null;
};

/** 启动时调用一次：清掉超过上限的历史数据 */
export const initCache = async () => {
  try {
    await pruneCache();
  } catch {
    /* 缓存坏了不能影响启动 */
  }
};

/* ------------------------------------------------------------------
 * v50：统一的「先本地、后网络」入口
 *
 * 三条规格（thumb / preview / orig）+ 视频都走这一组函数，
 * 不再各自实现一套"先查内存再查盘"的逻辑，避免某一路忘了落盘。
 * ------------------------------------------------------------------ */

/**
 * 后台预热：把资源抓进缓存，失败静默。
 *
 * 注意 fetch 默认会走浏览器 HTTP 缓存，所以对**刚在页面上显示过的**资源
 * 调用它基本不产生网络流量，只是把 HTTP 缓存里的那份复制进 IndexedDB，
 * 换来"下次打开完全离线、零请求"。
 */
export const warmMedia = (url: string, kind?: MediaKind) => {
  if (!url) return;
  void cachedMediaSrc(url, kind).catch(() => {
    /* 预热失败不影响当前显示 */
  });
};

/**
 * 命中缓存就用本地，未命中返回原地址并顺手后台落盘。
 *
 * 给 `<video src>` / Fancybox 的 href 这种"必须立刻给出一个地址"的场景用：
 * 不能像 cachedMediaSrc 那样 await 一次下载，否则用户点了要等圈。
 */
export const mediaSrcPreferCache = async (
  url: string,
  kind?: MediaKind,
): Promise<string> => {
  if (!url) return url;

  const hit = peekMediaSrc(url) || (await readCachedMediaSrc(url));
  if (hit) return hit;

  warmMedia(url, kind);
  return url;
};

/**
 * 一次性把一条朋友圈里的图片三档 / 视频登记进缓存（只做本地整理，不额外联网）。
 *
 * 用途：列表渲染时对**当前可见**的缩略图调用一次；
 * 大图（preview）和原图（orig）不在这里预热 —— 没点开就下载会白烧流量，
 * 它们走"点开时命中就用本地、未命中就后台补"的路子。
 */
export const warmThumb = (thumbUrl: string) => warmMedia(thumbUrl, "thumb");
