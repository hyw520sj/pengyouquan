<template>
  <Header v-bind:user="currentUser" @add-friend="showAddModal = true" />
  <div class="bg-white dark:bg-neutral-800">
    <!--
      v35：页内也放一颗「添加友情链接」按钮。
      原来只有顶栏那颗图标能打开弹窗，图标又跟白色顶栏同色 ——
      用户反馈「加号消失了，找不到」。页内这颗跟着内容滚动，永远看得见。
    -->
    <div v-if="isAdmin" class="flex items-center justify-between px-4 pt-3">
      <span class="text-xs text-gray-400">友情链接</span>
      <UButton size="xs" icon="i-carbon-add" @click="showAddModal = true">
        添加友情链接
      </UButton>
    </div>
    <div class="grid sm:grid-cols-2 grid-cols gap-4 p-4">
      <div
        v-for="friend in friendList"
        :key="friend.id"
        class="bg-neutral-100 dark:bg-neutral-700 rounded-lg shadow-md overflow-hidden transition-transform hover:scale-105 duration-300 relative"
        @mouseenter="onMouseEnter(friend.id)"
        @mouseleave="onMouseLeave(friend.id)"
      >
        <a :href="friend.url" target="_blank" class="block p-4">
          <div class="flex items-center gap-2 mb-2">
            <!-- 图标可以留空：留空时显示名称首字，比一个灰方块好看，也不用逼用户去找图 -->
            <img
              v-if="friend.icon"
              :src="assetUrl(friend.icon)"
              alt="Friend Avatar"
              class="w-8 h-8 rounded-full object-cover shrink-0"
            />
            <span
              v-else
              class="w-8 h-8 rounded-full shrink-0 flex items-center justify-center bg-gray-300 dark:bg-neutral-600 text-xs font-bold text-gray-600 dark:text-gray-200"
            >
              {{ initialOf(friend.name) }}
            </span>
            <span class="text font-semibold">{{ friend.name }}</span>
          </div>
          <p class="text-gray-600 dark:text-gray-300 text-sm">
            {{ friend.desc || "暂无描述" }}
          </p>
        </a>
        <div
          v-if="(globalState.userinfo.role === 'admin' || globalState.userinfo.id === 1) && hoverFriendId === friend.id"
          class="absolute top-0 right-0 px-1 bg-white dark:bg-gray-900 m-2 rounded hover:text-red-500 cursor-pointer"
          @click="showConfirmModal(friend.id)"
        >
          <UIcon name="i-carbon-trash-can" />
        </div>
      </div>
    </div>
    <div
      class="flex justify-center items-center text-sm text-gray-400 pt-4 pb-10"
    >
      <span v-if="friendList && friendList.length">
        共 {{ friendList.length }} 个朋友
      </span>
      <span v-else class="text-gray-600 dark:text-gray-300 font-semibold">
        空空如也{{ isAdmin ? '，点上方「添加友情链接」加一个' : '' }}
      </span>
    </div>
  </div>

  <UModal
    v-model="showAddModal"
    :ui="{
      container:
        'fixed top-0 left-0 right-0 bottom-0 flex justify-center items-center backdrop-blur',
    }"
  >
    <div class="p-4">
      <p class="text-center text-lg font-bold mb-2">添加友情链接</p>
      <UForm class="space-y-4" size="sm" :state="friend">
        <UFormGroup
          label="名称"
          name="name"
          required
          :ui="{ label: { base: 'font-bold' } }"
        >
          <UInput
            ref="nameInput"
            v-model="friend.name"
            class="mb-2"
            required
            @compositionstart="composing = true"
            @compositionend="composing = false"
          />
        </UFormGroup>
        <UFormGroup
          label="图标"
          name="icon"
          :ui="{ label: { base: 'font-bold' } }"
        >
          <div class="flex items-center gap-2 mb-2">
            <img
              v-if="friend.icon"
              :src="assetUrl(friend.icon)"
              class="w-10 h-10 rounded-full object-cover shrink-0 bg-gray-100 dark:bg-neutral-700"
              alt=""
            />
            <span
              v-else
              class="w-10 h-10 rounded-full shrink-0 flex items-center justify-center bg-gray-200 dark:bg-neutral-700 text-gray-500 dark:text-gray-300 font-bold"
            >
              {{ friendInitial }}
            </span>
            <UInput
              type="file"
              size="sm"
              icon="i-heroicons-folder"
              accept="image/*"
              @change="uploadIcon"
              class="flex-1"
            />
            <UButton
              v-if="friend.icon"
              size="xs"
              color="gray"
              variant="soft"
              @click="friend.icon = ''"
            >
              清除
            </UButton>
          </div>
          <div class="text-gray-500 text-xs mb-1">
            可以上传本机图片、填在线地址，或者直接留空（列表里显示名称首字）
          </div>
          <UInput v-model="friend.icon" placeholder="https://... 或留空" />
        </UFormGroup>
        <UFormGroup
          label="网址"
          name="url"
          required
          :ui="{ label: { base: 'font-bold' } }"
        >
          <UInput
            ref="urlInput"
            v-model="friend.url"
            class="mb-2"
            placeholder="必须以 http(s):// 开头"
          />
        </UFormGroup>
        <UFormGroup
          label="描述"
          name="desc"
          :ui="{ label: { base: 'font-bold' } }"
        >
          <UInput v-model="friend.desc" class="mb-2" />
        </UFormGroup>
        <div class="flex justify-end gap-2 mt-4">
          <UButton color="white" @click="showAddModal = false">取消</UButton>
          <UButton @click="addFriend">确认添加</UButton>
        </div>
      </UForm>
    </div>
  </UModal>

  <UModal
    v-model="showDeleteModal"
    :ui="{
      container:
        'fixed top-0 left-0 right-0 bottom-0 flex justify-center items-center',
    }"
  >
    <div class="p-4 bg-white dark:bg-neutral-800 rounded-lg shadow-md">
      <p class="text-center text-lg font-bold mb-2">确认删除</p>
      <p class="text-gray-600 mb-4">你确定要删除这个友情链接吗？</p>
      <div class="flex justify-end gap-2 mt-4">
        <UButton color="white" @click="cancelDelete">取消</UButton>
        <UButton @click="deleteFriend(friendIdToDelete)">确认删除</UButton>
      </div>
    </div>
  </UModal>
</template>

<script setup lang="ts">
import type { Friend, UserVO } from "~/types";
import { toast } from "vue-sonner";
import { useGlobalState } from "~/store";
import { assetUrl, useUpload } from "~/utils";

const DEFAULT_FRIEND = {
  name: "",
  icon: "",
  url: "",
  desc: "",
};

const globalState = useGlobalState();
const currentUser = useState<UserVO>("userinfo");
// 和 User 中心保持一致：id=1 兼容 role 尚未初始化的历史账号
const isAdmin = computed(
  () =>
    globalState.value.userinfo?.id === 1 ||
    globalState.value.userinfo?.role === "admin",
);

const friendList = ref<Friend[]>([]);

const showAddModal = ref(false);
const friend = ref({ ...DEFAULT_FRIEND });

// 中文输入法兜底：UModal 里 Android 输入法会丢 compositionend，
// 框里有「某某的博客」但 friend.name 还是空串，一点「确认添加」就弹
// 「名称不能为空」。提交前从真实 DOM 补读一次。
const nameInput = ref<any>(null);
const urlInput = ref<any>(null);
const composing = ref(false);

/** 没有图标时列表里显示名称首字（中文取第一个字，英文取首字母大写） */
const initialOf = (name?: string) => {
  const s = (name || "").trim();
  return s ? s.slice(0, 1).toUpperCase() : "链";
};
const friendInitial = computed(() => initialOf(friend.value.name));

const hoverFriendId = ref<number>(0);
const showDeleteModal = ref(false);
const friendIdToDelete = ref<number>(0);

const uploadIcon = async (files: FileList) => {
  if (!files || !files.length) return;
  if (!files[0].type.startsWith("image/")) {
    toast.error("只能上传图片");
    return;
  }
  // scene=friend -> 后端落到 <账号>/_friend/ 下
  const result = await useUpload(files, undefined, { scene: "friend" });
  if (result.length) {
    toast.success("上传成功");
    friend.value.icon = result[0];
  }
};

const addFriend = async () => {
  // 拼字中就先别提交，否则拿到的是半截词
  if (composing.value) {
    composing.value = false;
    await nextTick();
  }

  // 提交前把 v-model 补同步一次（详见 utils/ime.ts 的说明）
  const name = await readInputValue(nameInput.value, friend.value.name);
  const url = await readInputValue(urlInput.value, friend.value.url);
  if (name) friend.value.name = name;
  if (url) friend.value.url = url;

  if (!name) {
    toast.warning("名称不能为空");
    return;
  }

  if (!url) {
    toast.warning("网址不能为空");
    return;
  }

  if (!/^https?:\/\//.test(url)) {
    toast.warning("网址必须以 http 或 https 开头");
    return;
  }

  // 图标是可选项：留空就显示首字母。
  // 填了的话允许两种——在线地址，或本站上传后返回的 /upload/... 相对路径。
  const icon = (friend.value.icon || "").trim();
  if (icon && !icon.startsWith("/") && !/^https?:\/\//.test(icon)) {
    toast.warning("图标请填 http(s) 开头的地址，或留空");
    return;
  }

  try {
    await useMyFetch("/friend/add", { ...friend.value, icon });
    toast.success("友情链接添加成功");
    await getFriendList();
    showAddModal.value = false;
    friend.value = { ...DEFAULT_FRIEND };
  } catch (error: any) {
    toast.error(error?.message || "添加友情链接失败");
  }
};

const getFriendList = async () => {
  try {
    const response = await useMyFetch("/friend/list");
    friendList.value = response.list as Friend[];
  } catch (error) {
    friendList.value = [];
  }
};

const onMouseEnter = (id: number) => {
  hoverFriendId.value = id;
};

const onMouseLeave = (id: number) => {
  hoverFriendId.value = 0;
};

const showConfirmModal = (id: number) => {
  friendIdToDelete.value = id;
  showDeleteModal.value = true;
};

const cancelDelete = () => {
  showDeleteModal.value = false;
};

const deleteFriend = async (id: number) => {
  try {
    await useMyFetch(`/friend/delete?id=${id}`);
    toast.success("友情链接删除成功");

    await getFriendList();
    showDeleteModal.value = false;
  } catch (error: any) {
    toast.error(error?.message || "删除友情链接失败");
  }
};

onMounted(() => {
  getFriendList();
});
</script>

<style scoped></style>
