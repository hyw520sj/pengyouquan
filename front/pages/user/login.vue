<template>
  <Header v-if="currentUser" v-bind:user="currentUser" />

  <div class="pb-24 px-4">
    <UCard :ui="{ base: 'w-full max-w-sm mx-auto mt-14 md:mt-20' }">
      <p class="text-center text-2xl font-sans mb-4">登录</p>

      <UForm class="space-y-4" size="sm" :state="state" @keyup.enter="doLogin">
        <UFormGroup label="用户名" name="email">
          <UInput v-model="state.username" autocomplete="username" />
        </UFormGroup>

        <UFormGroup label="密码" name="password">
          <UInput
            type="password"
            v-model="state.password"
            autocomplete="current-password"
          />
        </UFormGroup>

        <UButtonGroup size="sm">
          <UButton @click="doLogin" :disabled="pending" :loading="pending">
            登录
          </UButton>
          <UButton
            color="gray"
            v-if="sysConfig.enableRegister"
            variant="solid"
            to="/user/reg"
          >
            去注册
          </UButton>
        </UButtonGroup>
      </UForm>

      <!-- 服务器地址：App 里换服务器，或者浏览器访问时想连另一台 -->
      <div class="mt-6 pt-4 border-t border-gray-100 dark:border-gray-700 text-center">
        <button
          class="text-xs text-gray-400 underline underline-offset-2"
          @click="showServer = !showServer"
        >
          当前服务器：{{ serverLabel }}
        </button>

        <div v-if="showServer" class="mt-3 space-y-2 text-left">
          <UInput
            v-model="serverInput"
            size="sm"
            placeholder="your-domain.com:8443"
            inputmode="url"
          />
          <div class="flex gap-2">
            <UButton size="xs" @click="saveServer">保存并重新加载</UButton>
            <UButton size="xs" color="gray" variant="soft" @click="resetServer">
              恢复默认
            </UButton>
          </div>
          <p class="text-[11px] text-gray-400 leading-relaxed">
            域名自动走 HTTPS，IP 自动走 HTTP，协议可不写。填错会导致页面打不开，可用「恢复默认」还原。
          </p>
        </div>
      </div>
    </UCard>
  </div>
</template>

<script setup lang="ts">
import type { LoginResp, SysConfigVO, UserVO } from "~/types";
import { useGlobalState } from "~/store";
import { toast } from "vue-sonner";
import { getServerBase, setServerBase, normalizeServer } from "~/utils";

const sysConfig = useState<SysConfigVO>("sysConfig");
const currentUser = useState<UserVO>("userinfo");
const global = useGlobalState();

const state = reactive({
  username: "",
  password: "",
});
const pending = ref(false);
const showServer = ref(false);
const serverInput = ref(getServerBase().replace(/^https?:\/\//, ""));

const serverLabel = computed(() => getServerBase() || "当前站点（同源）");

const saveServer = () => {
  const s = normalizeServer(serverInput.value);
  if (!s) {
    toast.error("请填写服务器地址");
    return;
  }
  setServerBase(s);
  location.reload();
};

const resetServer = () => {
  setServerBase("");
  location.reload();
};

// 已登录用户访问登录页时直接回首页
onMounted(() => {
  if (global.value.userinfo?.token) {
    navigateTo("/");
  }
});

const doLogin = async () => {
  pending.value = true;
  let success = false;
  try {
    global.value.userinfo = await useMyFetch<LoginResp>("/user/login", state);
    toast.success("登录成功,跳转到首页...");
    success = true;
  } finally {
    pending.value = false;
  }
  if (success) {
    location.href = "/";
  }
};
</script>

<style scoped></style>
