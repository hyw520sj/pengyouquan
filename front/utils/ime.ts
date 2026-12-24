/**
 * 中文输入法（IME）取值兜底。
 *
 * 背景 —— 这是同一个 bug 在四个地方的不同表现：
 *   App 的 WebView（尤其是 UPopover / Modal 这类浮层里），
 *   Android 输入法偶尔会丢掉 compositionend 事件。
 *   Vue 于是认定"还在拼字"，不肯把候选词同步进 v-model：
 *
 *     · 输入框里明明写着「王力宏」，keyword.value 却是 ""
 *         → 搜索弹「请输入歌名 / 请输入书名」
 *     · 友情链接名字框里明明有字，friend.name 却是 ""
 *         → 弹「名字不能为空」
 *     · 朋友圈正文写满了字，state.content 却是 ""
 *         → 只发出了图片/视频，文字全丢
 *
 * 兜底思路（三步，越往后越硬）：
 *   1. blur 掉真实的 DOM 输入元素 —— 输入法只认焦点元素，
 *      失焦时会把未提交的候选词落进 value；
 *   2. 等一拍（nextTick + 一个微/宏任务）让 Vue 把 v-model 更新完；
 *   3. 还不行就直接读 DOM 的 value / textContent，以它为准。
 *
 * 注意：只读不写。调用方拿到返回值自己决定要不要回写 ref，
 * 避免多个组件共享同一份状态时互相覆盖。
 */

/** 从 UInput / UTextarea / 原生元素里挖出真正的 DOM 输入节点 */
import { nextTick } from "vue";

export const resolveInputElement = (inst: any): HTMLInputElement | HTMLTextAreaElement | undefined => {
  if (!inst) return undefined
  // 1) 原生元素直接返回
  if (typeof inst === 'object' && 'value' in inst && 'tagName' in inst) {
    return inst as HTMLInputElement
  }
  // 2) 组件实例：优先用库暴露的 inputRef / textareaRef
  //    UTextarea 暴露的是 .textarea，UInput 暴露的是 .inputRef，都兼容
  const direct = inst.inputRef ?? inst.textareaRef ?? inst.textarea ?? inst.$refs?.input
  if (direct) return direct as HTMLInputElement
  // 3) 兜底 querySelector
  const el = inst.$el
  if (!el) return undefined
  if (el.tagName === 'INPUT' || el.tagName === 'TEXTAREA') return el as HTMLInputElement
  return (el.querySelector?.('input, textarea') ?? undefined) as HTMLInputElement | undefined
}

const settle = async () => {
  await nextTick()
  // 有些输入法会在 blur 后隔一个宏任务才提交，再让一拍
  await new Promise((r) => setTimeout(r, 0))
}

/**
 * 取输入框当前的真实值。
 *
 * @param inst   组件 ref（UInput / UTextarea 实例，或原生元素）
 * @param model  组件里 v-model 绑定的 ref 之值，作为最后兜底
 * @returns      去掉首尾空白后的字符串，取不到就是空串
 */
export const readInputValue = async (
  inst: any,
  model?: string | null,
): Promise<string> => {
  const el = resolveInputElement(inst)
  try {
    el?.blur?.()
  } catch {
    /* blur 失败无所谓，下面还有 DOM 直读 */
  }
  await settle()

  const domVal = (el?.value ?? '').trim()
  if (domVal) return domVal
  return (model ?? '').trim()
}

/**
 * 同步版本：不 blur、不等，只读 DOM 当前值。
 * 用在"已经失焦、只想确认一下"的场景（比如提交表单前扫一遍）。
 */
export const peekInputValue = (inst: any): string => {
  const el = resolveInputElement(inst)
  return (el?.value ?? '').trim()
}

/**
 * 给 v-model 加"丢失保护"。
 *
 * 用法：在组件里 `const keyword = ref('')` 换成
 *   `const { value: keyword, ... } = useImeModel()` 太重了，
 * 实际更简单的做法是由调用方在提交前调 readInputValue()。
 *
 * 这个函数提供另一种轻量用法：拿到 ref 之后，把 DOM 的 input 事件
 * 直接手动同步一次（用于用户点击按钮、而 v-model 恰好没跟上时）。
 */
export const syncInputToModel = (inst: any, setter: (v: string) => void): string => {
  const v = peekInputValue(inst)
  if (v) setter(v)
  return v
}
