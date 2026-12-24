/**
 * 视频封面帧（略缩图）。
 *
 * 问题：本地视频在朋友圈列表里只有黑底 + 播放图标，看不出这条视频讲什么。
 *
 * 为什么在客户端抓帧，而不是服务端：
 *   容器镜像里没有 ffmpeg，塞一个进去要多 ~80MB，而且每个视频都要占 CPU 去转码；
 *   而上传时视频文件本来就在手机本地，用一个 <video> 元素 seek 到 10% 位置、
 *   画到 canvas 上，几十毫秒就拿到一张 720px 的 JPEG，还不用解码整段视频。
 *
 * 两个入口：
 *   - captureVideoFile()  上传时用，源是本地 File
 *   - captureVideoUrl()   老视频补帧用，源是服务器地址（会真下几秒视频流量，
 *                         所以调用方要先确认在 WiFi）
 *
 * 失败一律返回 null，绝不抛错 —— 抓不到封面只是不好看，不能连累上传/播放。
 */

export type PosterOptions = {
  /** 输出最大宽度，默认 720：列表里 150px 宽显示，720 已经够 2x 屏 */
  maxWidth?: number
  /** 输出最大高度，默认 720 */
  maxHeight?: number
  /** JPEG 质量 */
  quality?: number
  /** 整段抓帧的超时（毫秒），超时就放弃 */
  timeoutMs?: number
  /** 抓第几秒。不传则取「时长 × 10%，夹在 0.1s ~ 3s 之间」 */
  at?: number
}

/** 生成 JPEG 用的画布宽高，按原比例缩到上限以内 */
const fitSize = (
  vw: number,
  vh: number,
  maxWidth: number,
  maxHeight: number,
): { w: number; h: number } => {
  if (!vw || !vh) return { w: 0, h: 0 }
  let w = vw
  let h = vh
  const scale = Math.min(1, maxWidth / w, maxHeight / h)
  w = Math.round(w * scale)
  h = Math.round(h * scale)
  return { w: Math.max(1, w), h: Math.max(1, h) }
}

/**
 * 从任意视频源抓一帧，返回 JPEG Blob。
 * src 可以是 blob URL，也可以是 http(s) 地址。
 */
const captureFrame = (
  src: string,
  opts: PosterOptions = {},
): Promise<Blob | null> => {
  if (typeof document === "undefined") return Promise.resolve(null)

  const maxWidth = opts.maxWidth ?? 720
  const maxHeight = opts.maxHeight ?? 720
  const quality = opts.quality ?? 0.82
  const timeoutMs = opts.timeoutMs ?? 10_000

  return new Promise<Blob | null>((resolve) => {
    let video: HTMLVideoElement | null = null
    let settled = false
    let timer: any = null

    const finish = (blob: Blob | null) => {
      if (settled) return
      settled = true
      if (timer) clearTimeout(timer)
      try {
        if (video) {
          video.removeAttribute("src")
          // load() 一下才会真正释放解码器，否则 Android WebView 里
          // 连续抓几张就报「too many decoders」
          video.load()
          video.remove()
        }
      } catch {
        /* 清理失败无所谓 */
      }
      video = null
      resolve(blob)
    }

    timer = setTimeout(() => finish(null), timeoutMs)

    try {
      video = document.createElement("video")
      // muted + playsinline 是自动解码的前提；不 mute 的话
      // Android WebView 会因为「需要用户手势」直接不给首帧
      video.muted = true
      video.defaultMuted = true
      video.playsInline = true
      ;(video as any).webkitPlaysInline = true
      video.preload = "auto"
      video.setAttribute("playsinline", "")
      video.setAttribute("muted", "")
      // 挂进 DOM 才能保证解码器真的启动；用 fixed 挪出可视区，不影响布局
      video.style.position = "fixed"
      video.style.left = "-9999px"
      video.style.top = "0"
      video.style.width = "1px"
      video.style.height = "1px"
      video.style.opacity = "0"
      video.style.pointerEvents = "none"

      const draw = () => {
        try {
          if (!video) return finish(null)
          const { w, h } = fitSize(
            video.videoWidth,
            video.videoHeight,
            maxWidth,
            maxHeight,
          )
          if (!w || !h) return finish(null)

          const canvas = document.createElement("canvas")
          canvas.width = w
          canvas.height = h
          const g = canvas.getContext("2d")
          if (!g) return finish(null)
          g.drawImage(video, 0, 0, w, h)

          if (typeof canvas.toBlob !== "function") return finish(null)
          canvas.toBlob(
            (blob) => finish(blob && blob.size > 0 ? blob : null),
            "image/jpeg",
            quality,
          )
        } catch {
          // 跨域视频会把 canvas 污染掉，toBlob 抛 SecurityError —— 直接放弃
          finish(null)
        }
      }

      const seekToFrame = () => {
        if (!video) return finish(null)
        let target = opts.at
        if (target == null) {
          const d = video.duration
          target = Number.isFinite(d) && d > 0 ? Math.min(Math.max(d * 0.1, 0.1), 3) : 0.1
        }
        try {
          if (typeof target === "number" && Number.isFinite(target) && target > 0) {
            video.currentTime = target
          } else {
            draw()
          }
        } catch {
          draw()
        }
      }

      // 有些机型 seek 完不派发 seeked，靠 timeupdate + 兜底定时器一起保命
      let drawTry = 0
      const tryDraw = () => {
        drawTry++
        if (!video) return
        // 首帧可能还没解码出来，硬画会得到全黑，隔一帧再试一次
        if (video.readyState >= 2 || drawTry > 6) draw()
        else setTimeout(tryDraw, 120)
      }

      video.addEventListener("seeked", tryDraw, { once: true })
      video.addEventListener("loadeddata", () => {
        // 已经 seek 过的就不用再管
        if (video && video.currentTime > 0) tryDraw()
      })
      video.addEventListener("loadedmetadata", seekToFrame, { once: true })
      video.addEventListener("error", () => finish(null), { once: true })

      video.src = src
      document.body.appendChild(video)
      video.load()
    } catch {
      finish(null)
    }
  })
}

/** 从本地选中的视频文件抓一帧（上传时用） */
export const captureVideoFile = (
  file: File,
  opts?: PosterOptions,
): Promise<Blob | null> => {
  let url = ""
  try {
    url = URL.createObjectURL(file)
  } catch {
    return Promise.resolve(null)
  }
  return captureFrame(url, opts).finally(() => {
    try {
      URL.revokeObjectURL(url)
    } catch {
      /* ignore */
    }
  })
}

/** 从服务器地址抓一帧（老视频补封面用，会消耗视频流量） */
export const captureVideoUrl = (
  url: string,
  opts?: PosterOptions,
): Promise<Blob | null> => {
  if (!url) return Promise.resolve(null)
  return captureFrame(url, opts)
}

/** Blob 转成可以直接塞进 useUpload 的 File */
export const posterBlobToFile = (
  blob: Blob,
  name = `poster-${Date.now()}.jpg`,
): File => {
  try {
    return new File([blob], name, { type: "image/jpeg" })
  } catch {
    // 极老的 WebView 没有 File 构造器，退化成 Blob 加名字（上传用不到名字）
    const b: any = blob
    b.name = name
    return b as File
  }
}
