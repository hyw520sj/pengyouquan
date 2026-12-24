import type { ResultVO, SysConfigVO } from "~/types"
import CryptoJS from "crypto-js"
import { toast } from "vue-sonner"
import { useGlobalState } from "~/store"
import { canAutoSwitch, mirrorCandidates } from "~/utils/mirror"
import {
  connReportFailure,
  connReportSuccess,
} from "~/utils/conn"
import { cacheGet, cacheSetText } from "~/utils/cache"
import markdownit from "markdown-it"
import { fromHighlighter } from "@shikijs/markdown-it/core"
import { createHighlighterCore } from "shiki/core"

const global = useGlobalState()

/* ------------------------------------------------------------------
 * 提示条默认时长
 * ------------------------------------------------------------------ */

/**
 * 报错 / 警告类提示统一停 4 秒，其余（成功、普通信息）用 Toaster 上的 1 秒。
 *
 * 为什么不在 app.vue 的 <Toaster> 上配：
 *   vue-sonner 1.3 的 toastOptions 只接受**单个**对象，没有「按类型分别设时长」
 *   的入口，最终只认调用点传进来的 duration。而 toast.error 的调用点有二十几处，
 *   逐个补参数既啰嗦又一定会漏。
 *   这里在启动时把 error / warning 各包一层，只补「调用方没显式给时长」的情况，
 *   显式传了 duration 的（比如上传成功的 1.5 秒）保持原样。
 */
export const installToastDurations = () => {
  for (const type of ["error", "warning"] as const) {
    const orig = (toast as any)[type]
    if (typeof orig !== "function" || orig.__mmDuration) continue
    const wrapped = (msg: any, opts?: any) =>
      orig(msg, { duration: 4000, ...(opts || {}) })
    ;(wrapped as any).__mmDuration = true
    try {
      ;(toast as any)[type] = wrapped
    } catch {
      /* 对象被冻住就维持 1 秒，不至于坏掉 */
    }
  }
}

/* ------------------------------------------------------------------
 * 跳到某个用户的朋友圈
 * ------------------------------------------------------------------ */

/**
 * 点赞昵称 / 评论作者 / 回复对象 点一下进对方的朋友圈。
 *
 * 为什么统一收在这里：
 *   · 三处调用都要做同样的几个判断（id 合不合法、是不是已经在对方页面），
 *     散在组件里容易漏；
 *   · 一定走 router.push（navigateTo 底层就是它），**不要**用 location.href ——
 *     那样会整页刷新，返回时列表和滚动位置全丢，和用户要的
 *     「先退回之前浏览朋友圈的位置」冲突。
 */
export const goUserMoments = async (uid: number | string | undefined | null) => {
  if (typeof window === "undefined") return
  const id = Number(uid)
  if (!id || id <= 0 || !Number.isFinite(id)) return

  const path = `/user/${id}`
  // 已经在对方页面（比如点作者名）就别再压一层历史，否则要连按两次返回
  if (window.location.pathname === path) return

  try {
    await navigateTo(path)
  } catch {
    /* 极端情况下 navigateTo 抛错，退回最笨但一定生效的办法 */
    window.location.assign(path)
  }
}

/* ------------------------------------------------------------------
 * 服务器地址（让 App / 独立部署的前端能连到任意一台 moments 服务端）
 *
 * 实现搬到 utils/server.ts 了（为了断开与 conn.ts 的循环依赖），
 * 这里原样再导出一次，外面 40 多处 `import { getServerBase } from "~/utils"`
 * 一行都不用改。
 * ------------------------------------------------------------------ */
export {
  SERVER_KEY,
  getServerBase,
  setServerBase,
  normalizeServer,
  bootstrapServerBase,
  isBooted,
  markBooted,
  resetBooted,
} from "~/utils/server"

import { getServerBase, setServerBase } from "~/utils/server"

/** 接口地址：/api/xxx */
export const apiUrl = (path: string) => getServerBase() + path

/** 静态资源地址：上传的图片/视频、站点图标等 */
export const assetUrl = (path?: string) => {
  if (!path) return ""
  // 已经是绝对地址 / data: / blob: 就原样返回
  if (/^(https?:)?\/\//i.test(path) || /^(data|blob):/i.test(path)) return path
  const base = getServerBase()
  if (!base) return path
  return base + (path.startsWith("/") ? path : "/" + path)
}

/* ------------------------------------------------------------------
 * 第三方封面 / 音乐地址
 * ------------------------------------------------------------------ */

/**
 * 第三方封面统一走服务端代理。
 * B 站（i*.hdslb.com）和网易云（p*.music.126.net）都按 Referer 防盗链，
 * App 里页面来源是 http://localhost，直连一律 403，列表里只剩灰块。
 */
export const mediaImageUrl = (raw?: string) => {
  if (!raw) return ""
  if (/^(data|blob):/i.test(raw)) return raw

  // 站内相对路径：必须补成绝对地址。
  // 这里踩过和豆瓣封面一样的坑——后端返回 `/mm-image?url=...`，
  // App 里相对路径会打到 http://localhost 变 404。
  if (raw.startsWith("//")) return raw
  if (raw.startsWith("/")) return apiUrl(raw)

  // 站内资源（自己上传的图）本来就是同源，不需要绕
  const base = getServerBase()
  if (base && raw.startsWith(base + "/upload/")) return raw
  return apiUrl(`/mm-image?url=${encodeURIComponent(raw)}`)
}

/** Meting 协议路径：音乐播放统一指向本服务，由后端挑可用的公共实例 */
export const METING_ENDPOINT = "/meting?server=:server&type=:type&id=:id"

/** 当前服务器对应的音乐接口地址 */
export const metingApi = () => getServerBase() + METING_ENDPOINT

/**
 * 校正朋友圈里存下来的音乐接口地址。
 * 历史数据里存的是公共实例（默认 api.i-meto.com），这些实例会挂——
 * 实测 i-meto 的 TLS 握手已经被阻断，一播就报 audio error。
 * 只要不是用户自己填的地址，统一换回本服务的 /meting，
 * 这样换实例不用去改每一条老朋友圈。
 */
export const resolveMetingApi = (raw?: string) => {
  const v = (raw || "").trim()
  if (!v) return metingApi()
  if (v.startsWith("/meting")) return metingApi()
  if (/i-meto\.com|injahow|qijieya|gdstudio/i.test(v)) return metingApi()
  return v
}

/**
 * 发一次原始请求。拆出来是为了让 useMyFetch 能在网络层失败时换镜像重试，
 * 又不会把「业务 code != 0」也当成网络故障重试一遍。
 */
const rawApiFetch = async <T>(path: string, data: any, base: string) => {
  const headers: Record<string, string> = {};

  const userinfo = global.value.userinfo;
  if (userinfo.token) {
    headers["x-api-token"] = userinfo.token;
  }

  return $fetch<ResultVO<T>>(base + `/api${path}`, {
    method: "post",
    body: data ? JSON.stringify(data) : null,
    headers: headers,
  });
};

/* 网络层失败（断网、DNS 解析不到、证书错）时 $fetch 抛的是 TypeError，
 * 没有 response/status；服务端返回的业务错误一定有 response。
 * 只有前者才值得换域名重试。 */
const isNetworkFailure = (e: any) => !e?.response && !e?.status;

/**
 * 把底层错误翻成人话。
 *
 * 红字报错绝大多数是「网络不稳」：WebView 抛的是
 * "Failed to fetch" / "NetworkError when attempting to fetch resource."
 * 这种纯英文原文，直接 toast 出来用户只会看到一堆天书。
 * 后端返回的业务错误本身是中文，原样透出即可。
 */
export const friendlyErrorMessage = (e: any, fallback = "操作失败"): string => {
  const raw = String(e?.message ?? e ?? "").trim();
  if (!raw) return fallback;
  if (
    /failed to fetch|networkerror|load failed|network request failed|network error|timeout|timed out|aborted|err_[a-z_]+|econnrefused|econnreset/i.test(
      raw,
    )
  ) {
    return "网络不太稳定，请稍后再试";
  }
  return raw;
};

/** 网络类错误重试一次（换线路已在 useMyFetch 里做过，这里补一层同线路重试） */
const withRetry = async <T>(fn: () => Promise<T>, times = 2): Promise<T> => {
  let last: any;
  for (let i = 0; i < times; i++) {
    try {
      return await fn();
    } catch (e: any) {
      last = e;
      // 只有网络类错误值得重试，业务错误重试也没用
      if (!isNetworkFailure(e)) throw e;
      if (i < times - 1) await new Promise((r) => setTimeout(r, 350));
    }
  }
  throw last;
};

export const useMyFetch = async <T>(url: string, data?: any): Promise<T> => {
  let res: ResultVO<T> | undefined;

  try {
    res = await withRetry(() => rawApiFetch<T>(url, data, getServerBase()));
  } catch (e: any) {
    // 业务错误（后端明确回了非 0）换线路也没用，直接抛。
    if (!isNetworkFailure(e)) throw e;

    // 当前线路不通 → 顺着优先级把**其余线路全试一遍**，不是只跳下一条。
    // 只跳一条的话，WiFi 下 lan→v6 都挂就永远试不到 frp，
    // 而 frp 恰恰是「IPv6 挂了」时唯一还能用的那条。
    // 每条线路内部 withRetry 还会再打两次，所以一次网络抖动不会被当成断网。
    const current = getServerBase();
    if (!canAutoSwitch(current)) {
      // 用户手填的其它内网 IP / 第三方地址：没有备选可切
      connReportFailure();
      throw new Error(friendlyErrorMessage(e, "网络不太稳定，请稍后再试"));
    }

    const tried = new Set<string>([current]);
    let lastErr: any = e;
    let recovered = false;

    for (const alt of mirrorCandidates()) {
      if (tried.has(alt)) continue;
      tried.add(alt);
      try {
        res = await withRetry(() => rawApiFetch<T>(url, data, alt));
        // 真的通了才改地址：中途抛异常说明这条也不行
        setServerBase(alt);
        recovered = true;
        break;
      } catch (e2: any) {
        lastErr = e2;
        // 能拿到业务响应说明网络是通的，别再无谓地往后试了
        if (!isNetworkFailure(e2)) throw e2;
      }
    }

    if (!recovered) {
      // 全部线路都不通 = 真的断网 / 线路全挂，交给连接守护去探测和提示
      connReportFailure();
      throw new Error(friendlyErrorMessage(lastErr, "网络不太稳定，请稍后再试"));
    }
  }

  if (!res) {
    throw new Error("请求失败");
  }

  if (res.code !== 0) {
    // token 缺失（4）或失效（3）：清空本地登录信息并跳登录页。
    // 关键：已经在登录页时不能再跳转，否则 window.location.href 造成整页重载，
    // 布局组件重新发起请求 -> 再次进入此分支 -> 无限自动刷新。
    if (res.code === 3 || res.code === 4) {
      global.value.userinfo = {};
      if (!window.location.pathname.startsWith("/user/login")) {
        window.location.href = "/user/login";
      }
      throw new Error(res.message || "请求失败");
    }

    throw new Error(res.message);
  }

  // 请求通了（业务码 0）说明连接是好的
  connReportSuccess();
  return res.data;
};

/**
 * 缓存优先 + 后台刷新（stale-while-revalidate）。
 *
 * 这是「首次从 NAS 拉、之后读本地」的核心：
 *   有缓存 → 立刻把缓存交给 onData 渲染（首屏 0 等待），同时后台再拉一次，
 *            拉到新数据再覆盖并再次 onData；
 *   没缓存 → 老老实实等网络（第一次装 App 就这一次）。
 *
 * 失败策略：有缓存就不抛异常（用户继续看缓存），只在从没缓存过时才抛。
 * 这样断网时列表页不会变成空白 + 报错弹窗。
 */
export const useCachedFetch = async <T>(
  cacheKey: string,
  url: string,
  data: any,
  onData: (value: T, fromCache: boolean) => void,
  opts?: { skipCache?: boolean },
): Promise<{ fromCache: boolean; ok: boolean }> => {
  let hit: T | undefined;
  if (!opts?.skipCache) {
    try {
      hit = await cacheGet<T>(cacheKey);
    } catch {
      hit = undefined;
    }
  }

  if (hit !== undefined) onData(hit, true);

  try {
    const fresh = await useMyFetch<T>(url, data);
    onData(fresh, false);
    void cacheSetText(cacheKey, fresh);
    return { fromCache: false, ok: true };
  } catch (e) {
    if (hit !== undefined) return { fromCache: true, ok: false };
    throw e;
  }
};

/** 只读缓存，不发请求。给"先渲染出来再说"的场景用。 */
export const peekCache = async <T>(cacheKey: string): Promise<T | undefined> => {
  try {
    return await cacheGet<T>(cacheKey);
  } catch {
    return undefined;
  }
};

/** 写缓存（业务侧主动更新时用，比如发完朋友圈把新列表写回去） */
export const writeCache = async (cacheKey: string, value: any) => {
  try {
    await cacheSetText(cacheKey, value);
  } catch {
    /* 缓存失败不影响主流程 */
  }
};


export const sha256 = async (file: File) => {
  return new Promise((resolve, reject) => {
    const reader = new FileReader()
    reader.readAsArrayBuffer(file)
    reader.onload = () => {
      if (!reader.result) {
        reject(new Error("File read failed"))
        return
      }

      if (typeof reader.result === "string") {
        resolve(CryptoJS.SHA256(reader.result).toString(CryptoJS.enc.Hex))
        return
      }

      const wordArray = CryptoJS.lib.WordArray.create(reader.result)
      resolve(CryptoJS.SHA256(wordArray).toString(CryptoJS.enc.Hex))
    }
  })
}

type OnProgressCallback = (progress: number) => void

// 上传时的归类参数：后端据此把文件放进「账号/年/月/日/正文摘要」目录
export type UploadOptions = {
  /** 当前正在编辑的朋友圈正文，用于生成目录名 */
  content?: string
  /** 场景：memo 朋友圈 / avatar 头像 / cover 封面 / favicon 站点图标 / misc 其他 */
  scene?: string
  /**
   * 朋友圈的发布时间（不是上传时刻）。补发过去的内容、预发布未来时间的内容，
   * 都应该按这个时间归档，否则会全部堆到"今天"里。
   * 传 ISO 字符串即可，例如 dayjs().format()
   */
  at?: string
  /**
   * 草稿标识。
   *
   * 正文为空的朋友圈（只发图片 / 只发音乐 / 只发视频）以前全部落进同一个
   * 「无标题」目录，几百个文件混成一锅。这里给一条草稿一个固定的短标识，
   * 后端拼成「无标题_<draft>」，同一条草稿的多次上传还在同一个目录，
   * 不同草稿互不干扰。
   */
  draft?: string
}

const buildUploadUrl = (url: string, opts?: UploadOptions) => {
  if (!opts) return url
  const q = new URLSearchParams()
  if (opts.content) q.set("content", opts.content)
  if (opts.scene) q.set("scene", opts.scene)
  if (opts.at) q.set("at", opts.at)
  if (opts.draft) q.set("draft", opts.draft)
  const s = q.toString()
  return s ? `${url}?${s}` : url
}

/**
 * 生成一个草稿标识 —— 用上传时的「时点」，24 小时制。
 *
 * 以前是 6 位 base36 随机串（如 k3f9a2），落到目录里是
 * 「无标题_k3f9a2」，回头根本看不出是几点传的。
 * 现在变成「14点30分05秒」，和后端 plainSegment 的字符规则兼容
 * （冒号会被过滤掉，所以直接用中文单位）。
 *
 * 只用于上传目录命名，不进业务数据。
 */
let lastUploadDraft = ""
export const newUploadDraft = () => {
  const d = new Date()
  const p = (n: number) => String(n).padStart(2, "0")
  const base = `${p(d.getHours())}点${p(d.getMinutes())}分${p(d.getSeconds())}秒`
  // 极端情况：同一秒内开了两条草稿，加序号避免撞目录
  let out = base
  let n = 2
  while (out === lastUploadDraft) out = `${base}${n++}`
  lastUploadDraft = out
  return out
}

type OnTotalProgressCallback = (
  totalCount: number,
  currentCount: number,
  name: string,
  progress: number,
) => void

const upload2S3WithProgress = async (
  preSignedUrl: string,
  file: File,
  onProgress: OnProgressCallback,
): Promise<void> =>
  new Promise<void>((resolve, reject) => {
    const xhr = new XMLHttpRequest()

    xhr.addEventListener("load", () => {
      resolve()
    })
    xhr.addEventListener("error", () => reject(new Error("File upload failed")))
    xhr.addEventListener("abort", () =>
      reject(new Error("File upload aborted")),
    )
    xhr.upload.addEventListener("progress", e => onProgress(e.loaded / e.total))

    xhr.open("PUT", preSignedUrl, true)
    xhr.send(file)
  })

/** 文件集合。上传封面帧时会传普通数组，所以不能只收 FileList */
type FileCollection = FileList | File[]

const upload2S3 = async (
  files: FileCollection,
  onProgress?: OnTotalProgressCallback,
): Promise<string[]> => {
  const result: string[] = []

  for (let i = 0; i < files.length; i++) {
    try {
      const res = await useMyFetch<{
        preSignedUrl: string
        imageUrl: string
      }>("/file/s3PreSigned", {
        contentType: files[0].type,
      })

      if (!res || !res.preSignedUrl) {
        toast.error("获取 S3 上传地址失败")
        continue
      }

      const file = files[i]
      await upload2S3WithProgress(res.preSignedUrl, file, progress => {
        if (onProgress) {
          onProgress(files.length, i + 1, file.name, progress)
        }
      })
      result.push(res.imageUrl)
    } catch (err) {
      toast.error(`上传文件到 S3 失败, ${err}`)
    }
  }

  return result
}

const uploadFile2ServerWithProgress = (
  url: string,
  file: File,
  onProgress: OnProgressCallback,
): Promise<string[]> =>
  new Promise<string[]>((resolve, reject) => {
    const xhr = new XMLHttpRequest()

    xhr.addEventListener("load", () => {
      const res = JSON.parse(xhr.responseText)
      if (!res || res.code !== 0) {
        return reject(new Error(`${res?.message || "请求失败"}`))
      }

      resolve(res.data || [])
    })
    xhr.addEventListener("error", () => reject(new Error("File upload failed")))
    xhr.addEventListener("abort", () =>
      reject(new Error("File upload aborted")),
    )
    xhr.upload.addEventListener("progress", e => onProgress(e.loaded / e.total))

    xhr.open("POST", url, true)

    const userinfo = global.value.userinfo
    if (userinfo.token) {
      xhr.setRequestHeader("x-api-token", userinfo.token)
    }

    const formData = new FormData()
    formData.append("files", file)

    xhr.send(formData)
  })

const uploadFile2Server = async (
  files: FileCollection,
  onProgress?: OnTotalProgressCallback,
  opts?: UploadOptions,
): Promise<string[]> => {
  const result: string[] = []
  const uploadUrl = apiUrl(buildUploadUrl("/api/file/upload", opts))

  for (let i = 0; i < files.length; i++) {
    try {
      const file = files[i]
      if (onProgress) {
        onProgress(files.length, i + 1, file.name, 0)
      }

      // const hash = await sha256(file)
      // const ext = file.name.split(".").pop()
      // const filename = `${hash}.${ext}`
      // const res = await useMyFetch<{ exist: boolean, path: string }>(`/file/exist?filename=${filename}`)
      // if (res.exist) {
      //   result.push(res.path)
      //   if (onProgress) {
      //     onProgress(files.length, i + 1, file.name, 1)
      //   }

      //   continue
      // }

      const urlList = await uploadFile2ServerWithProgress(
        uploadUrl,
        file,
        progress => {
          if (onProgress) {
            onProgress(files.length, i + 1, file.name, progress)
          }
        },
      )

      if (!urlList.length) {
        toast.error(`上传文件到服务器失败`)
        continue
      }

      result.push(...urlList)
    } catch (e) {
      toast.error(`上传文件到服务器失败, ${e}`)
    }
  }

  return result
}

export const useUpload = async (
  files: FileCollection,
  onProgress?: OnTotalProgressCallback,
  opts?: UploadOptions,
): Promise<string[]> => {
  if (files.length === 0) {
    toast.error("没有选择文件")
    return []
  }

  const sysConfig = useState<SysConfigVO>("sysConfig")
  if (sysConfig.value.enableS3) {
    return upload2S3(files, onProgress)
  }

  return uploadFile2Server(files, onProgress, opts)
}

/**
 * 豆瓣图片地址转换。
 *
 * 豆瓣（doubanio.com）有防盗链：非豆瓣 Referer 一律 403，直接放进 <img> 会裂图，
 * 所以凡是豆瓣域名的图，统一走本站 /douban-image 代理。
 *
 * 三种输入都要能处理（历史数据里全都有）：
 *   1. 原始豆瓣地址   https://img3.doubanio.com/...  → 包一层代理
 *   2. 已经是代理路径 /douban-image?url=...          → 补服务器前缀
 *   3. 站内相对路径   /upload/xxx.jpg                → 补服务器前缀
 *
 * 第 2 种是之前埋的坑：后端 `/memo/doubanBook` 这类接口直接返回
 * `/douban-image?url=...`（相对路径），前端又原样存进了 ext.doubanBook.image。
 * 浏览器同源访问时相对路径没毛病，但 **App 的页面来源是 http://localhost**，
 * 相对路径会打到 WebView 自己身上（404），封面就整块黑掉——
 * 这就是「豆瓣图书/电影插入朋友圈后不显示封面」的根因。
 */
export const doubanImageUrl = (raw?: string) => {
  if (!raw) return ""
  if (/^(data|blob):/i.test(raw)) return raw
  // 协议相对地址（//host/path）原样返回，交给浏览器按当前协议解析
  if (raw.startsWith("//")) return raw

  // 站内路径（含已代理的 /douban-image?、/upload/）：必须补成绝对地址，
  // 否则 App 里必定 404。base 为空（浏览器同源）时 apiUrl 原样返回，行为不变。
  if (raw.startsWith("/")) return apiUrl(raw)

  if (!/^https?:\/\//i.test(raw)) return raw

  let host = ""
  try {
    host = new URL(raw).hostname.toLowerCase()
  } catch {
    return raw
  }
  if (host.endsWith("doubanio.com") || host.endsWith("douban.com")) {
    return apiUrl(`/douban-image?url=${encodeURIComponent(raw)}`)
  }
  return raw
}

/**
 * 把后端返回的「已代理」图片地址还原成原始豆瓣地址。
 *
 * 存进 ext.doubanBook.image 的应该是**原始地址**，渲染时再加前缀/代理——
 * 跟上传图片存相对路径是同一个道理。存代理路径的话，
 * 换服务器、改代理实现都会让老数据永久裂图。
 */
export const unwrapDoubanImage = (raw?: string) => {
  if (!raw) return raw || ""
  if (!raw.startsWith("/douban-image?")) return raw
  try {
    const q = raw.slice(raw.indexOf("?") + 1)
    return new URLSearchParams(q).get("url") || raw
  } catch {
    return raw
  }
}

export const md = markdownit({
  // 安全：正文最终是用 v-html 渲染的，如果这里放开 html，
  // 任何登录用户都能在朋友圈里塞 <script> / <img onerror>，
  // 盗走别人的 x-api-token（存在 localStorage 里）。
  // 编辑器本身就是 markdown 源码文本域，关掉 HTML 不影响正常写作。
  html: false,
  linkify: true,
  typographer: true,
  breaks: true,
})

// 外链统一新标签打开，并加 rel 防止被反向利用
const defaultLinkOpen =
  md.renderer.rules.link_open ||
  ((tokens, idx, options, _env, self) => self.renderToken(tokens, idx, options))

md.renderer.rules.link_open = (tokens, idx, options, env, self) => {
  tokens[idx].attrSet("target", "_blank")
  tokens[idx].attrSet("rel", "noopener noreferrer")
  return defaultLinkOpen(tokens, idx, options, env, self)
}

createHighlighterCore({
  themes: [import("shiki/themes/github-dark.mjs")],
  langs: [
    import("shiki/langs/c.mjs"),
    import("shiki/langs/css.mjs"),
    import("shiki/langs/html.mjs"),
    import("shiki/langs/javascript.mjs"),
    import("shiki/langs/json.mjs"),
    import("shiki/langs/python.mjs"),
    import("shiki/langs/shellscript.mjs"),
    import("shiki/langs/sql.mjs"),
    import("shiki/langs/tsx.mjs"),
    import("shiki/langs/xml.mjs"),
    import("shiki/langs/yaml.mjs"),
    import("shiki/langs/go.mjs"),
  ],
  loadWasm: import("shiki/wasm"),
}).then(highlighter => {
  md.use(
    //@ts-ignore
    fromHighlighter(highlighter, {
      themes: {
        light: "github-dark",
        dark: "github-dark",
      },
    }),
  )
})
