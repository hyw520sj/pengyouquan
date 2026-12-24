<template>
  <UPopover v-model:open="open">
      <slot  @click="open = true"/>
    <template #panel>
     <div class="px-4 py-2 max-w-[260px]">
       <p class="text-gray-600 dark:text-gray-300 my-2 text-sm leading-relaxed">{{ message || '你确定要删除吗?' }}</p>
       <div class="flex gap-2 items-center">
         <UButton @click="ok()">确定</UButton>
         <UButton color="white" @click="cancel()">取消</UButton>
       </div>
     </div>
    </template>
  </UPopover>
</template>

<script setup lang="ts">
/*
 * v49：加了 message 参数。
 * 删除标签必须告诉用户「朋友圈不会被删除」这种关键信息，
 * 用统一的「你确定要删除吗?」是会被误解成连内容一起删的。
 */
withDefaults(defineProps<{ message?: string }>(), { message: '' })
const open = ref(false)
const emit = defineEmits(['ok','cancel'])
const ok = () => {
  open.value = false
  emit('ok')
}
const cancel = () => {
  emit('cancel')
  open.value = false
}
</script>

<style scoped>

</style>