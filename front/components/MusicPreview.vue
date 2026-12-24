<template>
  <!--
    v33：外面这层 wrapper 带 data-mm-music，是"这首歌的身份"。
    APlayer 的 audio 是游离元素，拿不到父节点，只能反过来遍历 meting-js
    再往上找 closest('[data-mm-music]')，才知道播完的是哪一首、该接哪一首。
    键的格式必须和后端 /memo/musicList 返回的 key 一致：server|type|id。
  -->
  <div v-if="id && server && type && api" :data-mm-music="musicKey">
    <meting-js :server="server" :type="type" :id="id" :api="api"/>
  </div>
</template>

<script setup lang="ts">
import type {MetingJSDTO} from "@/types";
import { resolveMetingApi } from "~/utils";

const props = defineProps<MetingJSDTO>()

// 朋友圈里存的音乐接口可能是已经挂掉的公共实例（历史默认值 api.i-meto.com），
// 这里统一校正回本服务的 /meting，老朋友圈也能正常播放。
const api = computed(() => resolveMetingApi(props.api))
const musicKey = computed(() => `${props.server}|${props.type}|${props.id}`)
</script>

<style scoped>

</style>
