import { useStorage } from '@vueuse/core'
import type {LoginResp} from "~/types";

export type GlobalVO = {
    userinfo:Partial<LoginResp>
}

export const useGlobalState = createGlobalState(
    () => useStorage<GlobalVO>('global',{
        userinfo:{
        },
    }),
)

/**
 * 站内通知的共享状态。
 *
 * 铃铛在三个地方出现（桌面右侧浮栏、移动端顶部条、首页悬浮球），
 * 但真正的数据和轮询只能有一份，否则每个实例各发一次请求，
 * 未读数还会互相打架。
 * 这里只管状态，请求逻辑放在 NotificationPanel.vue（全局只挂一次）。
 */
export const useNotificationState = createGlobalState(() => {
    const unread = ref(0)
    const open = ref(false)
    const items = ref<any[]>([])
    const loading = ref(false)
    const loadingMore = ref(false)
    const hasNext = ref(false)
    const page = ref(1)
    const initialized = ref(false)
    return {
        unread,
        open,
        items,
        loading,
        loadingMore,
        hasNext,
        page,
        initialized,
    }
})

/**
 * 「长按图片/视频 → 是否保存到本地」的弹层状态。
 * 挂在全局是因为触发点很多（缩略图、大图预览、视频），
 * 但弹层只有一份，统一在 app.vue 里渲染。
 */
export const useMediaSaveState = createGlobalState(() => {
    const open = ref(false)
    const url = ref("")
    const kind = ref<"image" | "video">("image")
    return { open, url, kind }
})

