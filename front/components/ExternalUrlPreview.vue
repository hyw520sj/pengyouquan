<template>
  <div v-if="props.url"
       class="flex flex-row gap-2 my-2 bg-[#f7f7f7] dark:bg-[#212121] items-center dark:border-gray-700/50 p-2 border rounded"
  >
    <!-- 没有图标（公众号文章常见）时给一个链接小图标，别留一个裂图方块 -->
    <img v-if="props.favicon" class="w-8 h-8 shrink-0" :src="props.favicon" alt="" />
    <span
      v-else
      class="w-8 h-8 shrink-0 rounded bg-gray-200 dark:bg-neutral-700 flex items-center justify-center"
    >
      <UIcon name="i-carbon-link" class="w-4 h-4 text-gray-500 dark:text-gray-300" />
    </span>
    <a
      :href="props.url" target="_blank" rel="noopener"
      class="text-[#576b95] leading-snug break-all"
    >{{ props.title || props.url }}</a>
  </div>
</template>

<script setup lang="ts">
const props = defineProps<{
  url: string
  title: string
  favicon: string
}>()
</script>

<style scoped>

</style>