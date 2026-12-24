<template>
  <Header :user="currentUser" />
  <div class="p-4 my-4 space-y-4 dark:bg-neutral-800 min-h-[60vh]">
    <div class="flex items-center justify-between">
      <div class="text-lg font-bold dark:text-white">用户管理</div>
      <UButton size="xs" color="gray" :loading="loading" @click="load">刷新</UButton>
    </div>

    <div v-if="!isAdmin" class="text-sm text-red-500">
      只有管理员可以访问此页面。
    </div>

    <div v-else-if="loading && users.length === 0" class="text-sm text-gray-500">
      加载中...
    </div>

    <div v-else-if="users.length === 0" class="text-sm text-gray-500">
      还没有任何用户。
    </div>

    <div v-else class="overflow-x-auto">
      <table class="w-full text-sm dark:text-white">
        <thead>
          <tr class="text-left text-gray-500 border-b border-gray-200 dark:border-gray-700">
            <th class="py-2 pr-2 font-normal">ID</th>
            <th class="py-2 pr-2 font-normal">用户名</th>
            <th class="py-2 pr-2 font-normal">昵称</th>
            <th class="py-2 pr-2 font-normal">角色</th>
            <th class="py-2 pr-2 font-normal">内容数</th>
            <th class="py-2 pr-2 font-normal">注册时间</th>
            <th class="py-2 pr-2 font-normal">操作</th>
          </tr>
        </thead>
        <tbody>
          <tr
            v-for="u in users"
            :key="u.id"
            class="border-b border-gray-100 dark:border-gray-800 last:border-0"
          >
            <td class="py-2 pr-2">{{ u.id }}</td>
            <td class="py-2 pr-2">{{ u.username }}</td>
            <td class="py-2 pr-2">{{ u.nickname }}</td>
            <td class="py-2 pr-2">
              <UBadge :color="roleColor(u.role)" variant="solid" size="xs">
                {{ roleLabel(u.role) }}
              </UBadge>
            </td>
            <td class="py-2 pr-2">{{ u.memoCount }}</td>
            <td class="py-2 pr-2 text-xs text-gray-400">
              {{ u.createdAt ? $dayjs(u.createdAt).format("YYYY-MM-DD HH:mm") : "-" }}
            </td>
            <td class="py-2 pr-2">
              <div class="flex items-center gap-2">
                <UButton size="2xs" color="gray" @click="openReset(u)">重置密码</UButton>

                <select
                  :value="u.role || 'user'"
                  :disabled="u.id === myId"
                  class="text-xs border border-gray-300 dark:border-gray-600 rounded px-1 py-1 bg-white dark:bg-neutral-900 disabled:opacity-50"
                  @change="changeRole(u, $event)"
                >
                  <option v-for="o in roleOptions" :key="o.value" :value="o.value">
                    {{ o.label }}
                  </option>
                </select>

                <UButton
                  v-if="u.id !== myId"
                  size="2xs"
                  color="red"
                  @click="openDelete(u)"
                >
                  删除
                </UButton>
              </div>
            </td>
          </tr>
        </tbody>
      </table>
    </div>

    <div class="text-xs text-gray-400 leading-5 pt-2 border-t border-gray-200 dark:border-gray-700">
      角色说明：<b>管理员</b> 可管理用户、删除任何人的内容、修改系统设置；
      <b>普通用户</b> 可发布内容并删除自己的内容；
      <b>只读</b> 只能浏览，不能发布、评论、点赞。<br />
      注意：只有管理员可以删除他人发布的朋友圈和评论。
    </div>

    <!-- 重置密码 -->
    <UModal v-model="resetOpen">
      <div class="p-4 space-y-3">
        <div class="font-bold dark:text-white">
          重置密码：{{ target?.username }}
        </div>
        <UInput
          v-model="newPassword"
          type="password"
          placeholder="新密码，至少 6 位"
          class="w-full"
        />
        <div class="flex gap-2 justify-end">
          <UButton color="white" @click="resetOpen = false">取消</UButton>
          <UButton :loading="submitting" @click="doReset">确定</UButton>
        </div>
      </div>
    </UModal>

    <!-- 删除用户 -->
    <UModal v-model="deleteOpen">
      <div class="p-4 space-y-3">
        <div class="font-bold text-red-500">
          删除用户：{{ target?.username }}
        </div>
        <p class="text-sm text-gray-500">
          该用户发表过的评论和点赞记录会被一并清除，此操作不可撤销。
        </p>
        <label class="flex items-center gap-2 text-sm dark:text-white">
          <input type="checkbox" v-model="deleteContent" />
          同时删除 TA 发布的全部朋友圈（{{ target?.memoCount ?? 0 }} 条）
        </label>
        <div class="flex gap-2 justify-end">
          <UButton color="white" @click="deleteOpen = false">取消</UButton>
          <UButton color="red" :loading="submitting" @click="doDelete">
            确认删除
          </UButton>
        </div>
      </div>
    </UModal>
  </div>
</template>

<script setup lang="ts">
import { toast } from "vue-sonner";
import type { UserVO } from "~/types";
import { useGlobalState } from "~/store";

const global = useGlobalState();
const currentUser = useState<UserVO>("userinfo");

type AdminUser = {
  id: number;
  username: string;
  nickname: string;
  role: string;
  createdAt?: string;
  memoCount: number;
};

const users = ref<Array<AdminUser>>([]);
const loading = ref(false);
const submitting = ref(false);

const myId = computed(() => global.value.userinfo?.id);
const isAdmin = computed(
  () => myId.value === 1 || global.value.userinfo?.role === "admin"
);

const roleOptions = [
  { label: "管理员", value: "admin" },
  { label: "普通用户", value: "user" },
  { label: "只读", value: "readonly" },
];

const roleLabel = (r: string) =>
  roleOptions.find((o) => o.value === r)?.label || "普通用户";
const roleColor = (r: string) =>
  r === "admin" ? "red" : r === "readonly" ? "gray" : "blue";

const load = async () => {
  if (!isAdmin.value) return;
  loading.value = true;
  try {
    const res = await useMyFetch<Array<AdminUser>>("/user/list");
    users.value = res || [];
  } catch (e) {
    // useMyFetch 已弹出错误，这里只做兜底
  } finally {
    loading.value = false;
  }
};

onMounted(load);

// ---- 重置密码 ----
const resetOpen = ref(false);
const target = ref<AdminUser | null>(null);
const newPassword = ref("");

const openReset = (u: AdminUser) => {
  target.value = u;
  newPassword.value = "";
  resetOpen.value = true;
};

const doReset = async () => {
  if (!target.value) return;
  if (newPassword.value.length < 6) {
    toast.error("密码至少 6 位");
    return;
  }
  submitting.value = true;
  try {
    await useMyFetch("/user/adminUpdate", {
      id: target.value.id,
      password: newPassword.value,
    });
    toast.success(`已重置 ${target.value.username} 的密码`);
    resetOpen.value = false;
  } catch (e) {
    // 错误提示已由 useMyFetch 处理
  } finally {
    submitting.value = false;
  }
};

// ---- 修改角色 ----
const changeRole = async (u: AdminUser, evt: Event) => {
  const role = (evt.target as HTMLSelectElement).value;
  if (role === u.role) return;
  try {
    await useMyFetch("/user/adminUpdate", { id: u.id, role });
    toast.success(`已将 ${u.username} 设为 ${roleLabel(role)}`);
    await load();
  } catch (e) {
    // 失败时恢复下拉框显示
    (evt.target as HTMLSelectElement).value = u.role || "user";
  }
};

// ---- 删除用户 ----
const deleteOpen = ref(false);
const deleteContent = ref(false);

const openDelete = (u: AdminUser) => {
  target.value = u;
  deleteContent.value = false;
  deleteOpen.value = true;
};

const doDelete = async () => {
  if (!target.value) return;
  submitting.value = true;
  try {
    await useMyFetch("/user/adminDelete", {
      id: target.value.id,
      deleteContent: deleteContent.value,
    });
    toast.success(`已删除用户 ${target.value.username}`);
    deleteOpen.value = false;
    await load();
  } catch (e) {
    // 错误提示已由 useMyFetch 处理
  } finally {
    submitting.value = false;
  }
};
</script>
