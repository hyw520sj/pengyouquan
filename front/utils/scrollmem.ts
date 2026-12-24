/**
 * 滚动位置记忆。
 *
 * 现象：从「我的 / 标签 / 设置」切回首页，列表总是跳回最上面一条。
 * 原因：首页每次进入都是重新挂载，数据一到 memos 整体替换，
 * 滚动位置自然归零；Nuxt 默认的 scrollBehavior 对新路由也是回顶。
 *
 * 做法：按路由保存 scrollY + 当时已加载到的页码。还原时先把页码补齐
 * （内容够长），再一次性跳到目标位置 —— 中途不做任何过渡滚动，
 * 否则在"自动加载下一页"开启时会看见先弹到上一页再闪回的抖动。
 */

import { onBeforeUnmount, onMounted } from "vue"
import { useRouter } from "vue-router"

const PREFIX = "mm_scroll:"
const META_PREFIX = "mm_scrollmeta:"

const readSaved = (key: string): number => {
  if (typeof window === "undefined") return 0
  try {
    return Math.max(0, Number(window.sessionStorage.getItem(PREFIX + key) || 0) || 0)
  } catch {
    return 0
  }
}

const writeSaved = (key: string, y: number) => {
  if (typeof window === "undefined") return
  try {
    window.sessionStorage.setItem(PREFIX + key, String(Math.max(0, Math.round(y))))
  } catch {
    /* 隐私模式写不进去就算了 */
  }
}

/** 位置之外再存一点业务状态（比如已加载到第几页） */
export const saveScrollMeta = (key: string, meta: Record<string, unknown>) => {
  if (typeof window === "undefined") return
  try {
    window.sessionStorage.setItem(META_PREFIX + key, JSON.stringify(meta))
  } catch {
    /* ignore */
  }
}

export const readScrollMeta = (key: string): Record<string, any> => {
  if (typeof window === "undefined") return {}
  try {
    return JSON.parse(window.sessionStorage.getItem(META_PREFIX + key) || "{}") || {}
  } catch {
    return {}
  }
}

export const clearScrollMeta = (key: string) => {
  if (typeof window === "undefined") return
  try {
    window.sessionStorage.removeItem(META_PREFIX + key)
  } catch {
    /* ignore */
  }
}

export const currentScrollY = () =>
  typeof window === "undefined"
    ? 0
    : window.scrollY || document.documentElement.scrollTop || 0

/** 在页面里调用：自动记录/保存该路由的滚动位置 */
export const useScrollMemory = (key: string) => {
  const router = useRouter()
  let timer: any = 0

  const save = () => writeSaved(key, currentScrollY())

  const onScroll = () => {
    clearTimeout(timer)
    // 150ms 防抖：滚动过程中不要疯狂写 sessionStorage
    timer = setTimeout(save, 150)
  }

  // 路由离开前存一次：beforeEach 里 DOM 还没拆，scrollY 是准确的
  const offGuard = router.beforeEach((_to, from) => {
    if (from.path === key) {
      clearTimeout(timer)
      save()
    }
    return true
  })

  onMounted(() => {
    window.addEventListener("scroll", onScroll, { passive: true })
  })

  // 注意：keepalive 页面离开时不触发 onBeforeUnmount（只 deactivated），
  // 所以保存靠上面的路由守卫，这里保留卸载兜底
  onBeforeUnmount(() => {
    clearTimeout(timer)
    save()
    offGuard()
    window.removeEventListener("scroll", onScroll)
  })
}

/**
 * 还原滚动位置。
 *
 * @param key     路由 key（和 useScrollMemory 一致）
 * @param opts.loadPages  传「把列表加载到第 n 页」的函数。记录位置时
 *                        已经翻到了第 3 页，就先补齐 2、3 页再滚动，
 *                        不管"自动加载下一页"开没开都能回到原位。
 * @param opts.maxWait    最多等多久（ms）。列表异步渲染，高度不够时会一直等
 */
export const restoreScroll = async (
  key: string,
  opts: { loadPages?: (n: number) => Promise<void>; maxWait?: number } = {},
) => {
  if (typeof window === "undefined") return
  const target = readSaved(key)
  if (target < 4) return

  // ① 先把历史页数补齐（内容够长才滚得到）
  const meta = readScrollMeta(key)
  const needPage = Math.max(1, Number(meta.page || 1) || 1)
  if (opts.loadPages && needPage > 1) {
    try {
      await opts.loadPages(needPage)
    } catch {
      /* 网络不行就退回当前位置 */
    }
  }

  // ② 静静等高度够 —— 绝不做中途滚动，那是"回弹一下再闪现"的来源
  const maxWait = opts.maxWait ?? 2500
  const started = Date.now()
  while (Date.now() - started < maxWait) {
    const max = document.documentElement.scrollHeight - window.innerHeight
    if (max >= target - 2) {
      window.scrollTo({ top: target, behavior: "auto" as ScrollBehavior })
      return
    }
    await new Promise<void>((r) => requestAnimationFrame(() => r()))
    await new Promise<void>((r) => setTimeout(r, 50))
  }
  // 超时也没凑够高度（比如服务端翻页翻不动了）：停在能到的最底下
  const max = document.documentElement.scrollHeight - window.innerHeight
  if (max > 0) window.scrollTo({ top: Math.min(target, max), behavior: "auto" as ScrollBehavior })
}

export const clearScrollMemory = (key?: string) => {
  if (typeof window === "undefined") return
  try {
    if (key) {
      window.sessionStorage.removeItem(PREFIX + key)
      window.sessionStorage.removeItem(META_PREFIX + key)
    } else {
      Object.keys(window.sessionStorage)
        .filter((k) => k.startsWith(PREFIX) || k.startsWith(META_PREFIX))
        .forEach((k) => window.sessionStorage.removeItem(k))
    }
  } catch {
    /* ignore */
  }
}
