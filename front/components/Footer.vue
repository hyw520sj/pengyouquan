<template>
  <!-- 底部只保留备案号（管理员填了才显示），GitHub 星标徽章已移除 -->
  <div v-if="sysConfig.beiAnNo" class="footer px-4 py-3 flex justify-center items-center text-xs">
    <a
      class="text-gray-500"
      href="https://beian.miit.gov.cn/"
      target="_blank"
      rel="noopener"
    >
      {{ sysConfig.beiAnNo }}
    </a>
  </div>
</template>

<script setup lang="ts">
import type { SysConfigVO } from "~/types";

const sysConfig = useState<SysConfigVO>("sysConfig");
</script>

<style scoped>
/* 移动端底部有 Tab 栏，留出安全区，避免被遮挡 */
.footer {
  padding-bottom: calc(0.75rem + var(--mm-safe-bottom, 0px));
}
@media (min-width: 768px) {
  .footer {
    padding-bottom: 0.75rem;
  }
}
</style>
