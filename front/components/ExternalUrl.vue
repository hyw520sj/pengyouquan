<template>
  <UPopover :popper="{ arrow: true }" mode="click">
    <UIcon name="i-carbon-link" class="w-6 h-6"/>
    <template #panel="{close}">
      <div class="p-4 flex flex-col gap-2">
        <UInput ref="urlRef" v-model="url" placeholder="请输入分享的链接，可省略 https://" />
        <UButtonGroup>
          <UInput v-model="title" placeholder="请输入分享的标题"/>
          <UButton color="white" variant="solid" @click="getFavicon" :disabled="pending"
                   :loading="pending">自动获取标题
          </UButton>
        </UButtonGroup>
        <div class="flex gap-2 ">
          <UInput v-model="favicon" class="flex-1" placeholder="请输入分享的favicon地址"/>
          <UAvatar :src="favicon" size="xs"/>
        </div>

        <div class="w-fit ">
          <UButtonGroup>
            <UButton @click="confirmExternalUrl(close)">确定</UButton>
            <UButton color="white" variant="solid" @click="clear(close)">清空并关闭</UButton>
          </UButtonGroup>
        </div>
      </div>
    </template>
  </UPopover>
</template>

<script setup lang="ts">
import {toast} from "vue-sonner";
import { peekInputValue } from "~/utils/ime";

const url = defineModel<string>("url");
const favicon = defineModel<string>("favicon");
const title = defineModel<string>("title");
const pending = ref(false)
const urlRef = ref()

/**
 * 取一个规范化后的地址：
 *  · 先从输入框真实 DOM 读值 —— Android 输入法在弹层里丢 compositionend，
 *    v-model 会停在旧值，明明输入了 www.yahoo.com 却提示"请先填写地址"；
 *  · 没写协议头就自动补 https:// —— 用户输入裸域名是常态，不该当错误报。
 */
const normalizedUrl = () => {
  const dom = (peekInputValue(urlRef.value) || "").trim()
  const raw = (dom || (url.value || "")).trim()
  if (!raw) return ""
  return /^https?:\/\//i.test(raw) ? raw : "https://" + raw
}

const clear = (close: Function) => {
  favicon.value = ''
  url.value = ''
  title.value = ''
  close()
}

const confirmExternalUrl = async (close: Function) => {
  const u = normalizedUrl()
  if (!u) {
    toast.error("请先填写链接地址");
    return;
  }
  if (u !== url.value) url.value = u;

  // 标题是必填的（卡片上要显示一行字），favicon 可空。
  // 公众号文章 / 需要登录的站点常常拿不到图标，
  // 以前要求 favicon 也非空 → 用户卡在"请完整填写相关内容"，
  // 明明地址和标题都填好了却发不出去。空图标时渲染成一个小链接图标即可。
  const t = (title.value || "").trim();
  if (!t) {
    toast.error("请填写分享的标题（或点「自动获取标题」）");
    return;
  }
  title.value = t;
  favicon.value = (favicon.value || "").trim();
  close();
};
const getFavicon = async () => {
  const u = normalizedUrl()
  if (!u) {
    toast.error("请先填写地址")
    return
  }
  if (u !== url.value) url.value = u
  pending.value = true
  try {
    const res = await useMyFetch<{
      favicon: string,
      title: string
    }>('/memo/getFaviconAndTitle?url=' + encodeURIComponent(u))
    title.value = res.title
    favicon.value = res.favicon
  } finally {
    pending.value = false
  }
}
</script>

<style scoped>

</style>