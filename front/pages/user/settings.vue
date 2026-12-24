<template>
  <Header :user="currentUser"/>

  <div class="space-y-4  flex flex-col p-4 my-4 dark:bg-neutral-800">
    <UFormGroup label="头像" name="avatarUrl" :ui="{label:{base:'font-bold'}}">
      <UInput type="file" size="sm" icon="i-heroicons-folder" accept="image/*" @change="uploadAvatarUrl"/>
      <div class="text-gray-500 text-sm my-2">或者输入在线地址</div>
      <UInput v-model="state.avatarUrl" class="mb-2"/>
      <UAvatar :src="assetUrl(state.avatarUrl)" size="lg"/>
    </UFormGroup>
    <UFormGroup label="顶部图片" name="coverUrl" :ui="{label:{base:'font-bold'}}">
      <UInput type="file" size="sm" icon="i-heroicons-folder" accept="image/*" @change="uploadCoverUrl"/>
      <div class="text-gray-500 text-sm my-2">或者输入在线地址</div>
      <UInput v-model="state.coverUrl" class="mb-2"/>
      <img :src="assetUrl(state.coverUrl)" class="w-full rounded object-cover" alt="" />
    </UFormGroup>
    <UFormGroup label="登录名" name="username" :ui="{label:{base:'font-bold'}}">
      <UInput v-model="state.username" disabled />
    </UFormGroup>
    <UFormGroup label="昵称" name="nickname" :ui="{label:{base:'font-bold'}}">
      <UInput ref="nickInput" v-model="state.nickname"/>
    </UFormGroup>
    <UFormGroup label="心情状态" name="slogan" :ui="{label:{base:'font-bold'}}">
      <UInput
        ref="sloganInput"
        v-model="state.slogan"
        placeholder="一句话介绍现在的状态，会显示在头像旁边"
        @compositionstart="composing = true"
        @compositionend="composing = false"
      />
    </UFormGroup>
    <UFormGroup label="密码" name="password" :ui="{label:{base:'font-bold'}}">
      <UInput v-model="state.password" type="password" placeholder="留空则不修改密码"/>
    </UFormGroup>
    <UFormGroup label="邮箱" name="email" :ui="{label:{base:'font-bold'}}">
      <UInput ref="emailInput" v-model="state.email" type="email" placeholder="若管理员启用了邮件通知，将在收到评论时发送邮件通知"/>
    </UFormGroup>
    <UButton class="justify-center" :loading="saving" @click="save">保存</UButton>
  </div>

  <!-- 更多操作：原来藏在手机端浮层菜单里的功能，改成列表项更好点 -->
  <div class="mx-4 mb-6 rounded-xl overflow-hidden bg-white dark:bg-neutral-800 border border-gray-100 dark:border-neutral-700 divide-y divide-gray-100 dark:divide-neutral-700">
    <div class="setting-row" @click="toggleMode">
      <span>显示模式</span>
      <span class="setting-val">{{ modeLabel }}</span>
    </div>

    <!--
      字体大小：只影响「要读的文字」（正文、评论），
      按钮和导航这类界面元素保持固定尺寸，免得一调就变形。
      存在本机 localStorage，不同设备可以不一样。
    -->
    <div class="setting-row" @click="showFont = !showFont">
      <span>字体大小</span>
      <span class="setting-val">{{ fontLabel }}</span>
    </div>

    <div v-if="showFont" class="p-3 bg-gray-50 dark:bg-neutral-900">
      <!--
        滑动选择：档位从 14px 到 26px 共 9 级。
        下面那行示例字用当前字号实时渲染，选之前就知道有多大。
      -->
      <div class="flex items-center gap-3">
        <span class="text-xs text-gray-400 shrink-0">小</span>
        <input
          class="font-slider"
          type="range"
          :min="0"
          :max="FONT_SIZES.length - 1"
          step="1"
          :value="fontLevel"
          @input="onFontSlide"
          @change="onFontSlide"
        />
        <span class="text-gray-400 shrink-0 font-bold" style="font-size: 20px">大</span>
      </div>

      <!-- 示例字：正文 / 评论 两行，用当前档位的真实像素 -->
      <div
        class="font-preview mt-3 rounded-lg p-3 bg-white dark:bg-neutral-800 border border-gray-200 dark:border-neutral-700"
      >
        <div class="text-[11px] text-gray-400 mb-1">
          示例（{{ fontPx }}px）· 滑动试试
        </div>
        <div :style="{ fontSize: fontPx + 'px', lineHeight: 1.7 }">
          今天天气不错，出门走了走。
        </div>
        <div
          class="mt-1 text-[#576b95]"
          :style="{ fontSize: Math.max(14, fontPx - 1) + 'px', lineHeight: 1.7 }"
        >
          评论：这条朋友圈写得真好，字也看得清楚了。
        </div>
      </div>

      <p class="text-[11px] text-gray-400 mt-2">
        立即生效，只影响这台设备 · 长辈看不清就往右拖到底
      </p>
    </div>

    <!--
      后台播放（v28）：改成纯文字说明，不再给开关。
      原因：这个开关关掉之后用户只会觉得"音乐莫名其妙停了"，
      而真正需要的是"切页面/进编辑页也别停"——那部分已经在代码里做死了，
      没有关掉的必要，留个开关只会让人误点。
    -->
    <div v-if="isNative" class="px-3 py-2 text-xs text-gray-400 leading-relaxed">
      后台播放：切到别的应用、熄屏、切页面或进编辑页，音乐都会继续播（默认开启，无需设置）。
      同一时刻只会有一路声音——开视频时音乐自动停。
    </div>

    <NuxtLink v-if="isAdmin" to="/sys/settings" class="setting-row">
      <span>系统设置</span>
      <span class="setting-arrow">›</span>
    </NuxtLink>

    <NuxtLink v-if="isAdmin" to="/sys/users" class="setting-row">
      <span>用户管理</span>
      <span class="setting-arrow">›</span>
    </NuxtLink>

    <!--
      v47 好友分组：勾人分组、改组名。
      发布朋友圈时按分组限定可见范围（默认所有人可见）。
    -->
    <div class="setting-row" @click="openGroups">
      <span>好友分组</span>
      <span class="setting-val">{{ groups.length ? groups.length + ' 个分组' : '未设置' }}</span>
    </div>

    <!--
      v49 标签管理：删除已经新增过的标签。
      删除只摘标签，不动朋友圈 —— 文案里必须说清楚，否则没人敢点。
    -->
    <div class="setting-row" @click="openTags">
      <span>标签管理</span>
      <span class="setting-val">{{ tagList.length ? tagList.length + ' 个标签' : '未设置' }}</span>
    </div>

    <div class="setting-row" @click="showServer = !showServer">
      <span>服务器地址</span>
      <span class="setting-val truncate max-w-[55%]">{{ serverLabel }}</span>
    </div>

    <div v-if="showServer" class="p-3 space-y-2 bg-gray-50 dark:bg-neutral-900">
      <UInput v-model="serverInput" size="sm" placeholder="192.168.1.100:8080" inputmode="url" />
      <div class="flex gap-2">
        <UButton size="xs" @click="saveServer">保存并重新加载</UButton>
        <UButton size="xs" color="gray" variant="soft" @click="resetServer">恢复默认</UButton>
      </div>
    </div>

    <!--
      v50 本地缓存自查。
      用户怀疑「缓存优先没生效」，但界面上一直看不到任何数字，
      只能靠猜。这里把真实占用摆出来：看过一张图之后再进来，数字必须涨。
    -->
    <div class="setting-row" @click="openCache">
      <span>本地缓存</span>
      <span class="setting-val">{{ cacheLabel }}</span>
    </div>

    <div class="setting-row text-red-500" @click="logout">
      <span>退出登录</span>
    </div>
  </div>

  <!-- 好友分组管理 -->
  <UModal v-model="showGroups">
    <div class="p-4 space-y-3 max-h-[75vh] overflow-auto">
      <div class="flex items-center justify-between">
        <h3 class="font-bold">好友分组</h3>
        <UButton size="xs" icon="i-carbon-add" @click="startNew">新建分组</UButton>
      </div>

      <div v-if="editing" class="rounded-lg border border-gray-200 dark:border-neutral-700 p-3 space-y-2">
        <div class="text-xs text-gray-400">分组名称</div>
        <UInput ref="nameInputRef" v-model="draftName" size="sm" maxlength="20" placeholder="比如：家人、同事、老同学"/>

        <div class="text-xs text-gray-400 pt-1">
          勾选成员（已选 {{ draftMembers.length }} 人）
        </div>
        <div class="max-h-56 overflow-auto rounded border border-gray-100 dark:border-neutral-700 divide-y divide-gray-100 dark:divide-neutral-700">
          <label
            v-for="u in users"
            :key="u.id"
            class="flex items-center gap-2 px-2 py-1.5 text-sm cursor-pointer"
          >
            <UCheckbox
              :model-value="draftMembers.includes(u.id)"
              @update:model-value="toggleMember(u.id)"
            />
            <span class="truncate">{{ u.nickname }}</span>
            <span class="text-xs text-gray-400 shrink-0">@{{ u.username }}</span>
          </label>
          <div v-if="!users.length" class="p-3 text-xs text-gray-400">站点里还没有其他用户</div>
        </div>

        <div class="flex gap-2 pt-1">
          <UButton size="xs" :loading="savingGroup" @click="saveGroup">保存</UButton>
          <UButton size="xs" color="gray" variant="soft" @click="editing = false">取消</UButton>
        </div>
      </div>

      <div class="divide-y divide-gray-100 dark:divide-neutral-700">
        <div v-for="g in groups" :key="g.id" class="py-2 flex items-center gap-2">
          <div class="flex-1 min-w-0">
            <div class="text-sm font-medium truncate">{{ g.name }}</div>
            <div class="text-xs text-gray-400 truncate">
              {{ g.detail.map((d) => d.nickname).join('、') || '暂无成员' }}
            </div>
          </div>
          <UButton
            size="2xs"
            color="gray"
            variant="ghost"
            icon="i-carbon-edit"
            @click="editGroup(g)"
          />
          <Confirm @ok="removeGroup(g.id)">
            <UIcon name="i-carbon-trash-can" class="text-red-400 cursor-pointer" />
          </Confirm>
        </div>
        <div v-if="!groups.length" class="py-3 text-xs text-gray-400">
          还没有分组。建一个之后，发朋友圈时就能选「只给这个分组看」。
        </div>
      </div>

      <p class="text-[11px] text-gray-400 leading-relaxed">
        分组的用途：发朋友圈时把可见范围限定成某几个分组。默认还是所有人可见。
        自己发的内容自己永远看得到。
      </p>
    </div>
  </UModal>

  <!-- 标签管理（v49） -->
  <UModal v-model="showTags">
    <div class="p-4 space-y-3 max-h-[75vh] overflow-auto">
      <div class="flex items-center justify-between">
        <h3 class="font-bold">标签管理</h3>
      </div>

      <p class="text-[11px] text-gray-400 leading-relaxed">
        删除标签后，相应标签页面下的朋友圈将自动归类到「无标签」状态，
        且相应朋友圈不会被删除。（正文、图片、视频都不受影响）
      </p>

      <div class="divide-y divide-gray-100 dark:divide-neutral-700">
        <div v-for="t in tagList" :key="t" class="py-2 flex items-center gap-2">
          <span class="flex-1 min-w-0 text-sm truncate">#{{ t }}</span>
          <span v-if="removingTag === t" class="text-xs text-gray-400">删除中…</span>
          <Confirm
            v-else
            :message="`删除标签「${t}」？相应标签页面下的朋友圈将自动归类到「无标签」状态，且相应朋友圈不会被删除。`"
            @ok="removeTag(t)"
          >
            <UButton size="2xs" color="gray" variant="ghost" icon="i-carbon-trash-can" />
          </Confirm>
        </div>
        <div v-if="!tagList.length" class="py-3 text-xs text-gray-400">
          还没有标签。发朋友圈时输入标签名就能新建。
        </div>
      </div>
    </div>
  </UModal>

  <!-- 本地缓存（v50） -->
  <UModal v-model="showCache">
    <div class="p-4 space-y-3">
      <div class="flex items-center justify-between">
        <h3 class="font-bold">本地缓存</h3>
        <span class="text-xs text-gray-400">{{ pct }}% 已用</span>
      </div>

      <div class="text-sm space-y-1.5">
        <div class="flex justify-between">
          <span class="text-gray-500">占用</span>
          <span>{{ fmtBytes(cacheInfo.bytes) }} / {{ fmtBytes(cacheInfo.limit) }}</span>
        </div>
        <div class="flex justify-between">
          <span class="text-gray-500">文字条目</span>
          <span>{{ cacheInfo.textCount }}</span>
        </div>
        <div class="flex justify-between">
          <span class="text-gray-500">图片 / 视频</span>
          <span>{{ cacheInfo.mediaCount }}</span>
        </div>
      </div>

      <!-- 分档明细：能一眼看出到底是哪一档没进缓存 -->
      <div class="rounded-lg bg-gray-50 dark:bg-neutral-800 p-2.5 space-y-1 text-xs">
        <div class="flex justify-between text-gray-400">
          <span>资源类型</span>
          <span>条数 · 占用</span>
        </div>
        <div
          v-for="row in cacheKindRows"
          :key="row.key"
          class="flex justify-between"
        >
          <span class="text-gray-600 dark:text-gray-300">{{ row.label }}</span>
          <span :class="row.count ? '' : 'text-gray-300 dark:text-neutral-600'">
            {{ row.count }} 条 · {{ fmtBytes(row.bytes) }}
          </span>
        </div>
      </div>

      <!--
        v52：本次启动的命中统计。
        用户怀疑「缓存没生效」，光看占用是看不出来的 —— 占用可能都是上一次留下的。
        这里直接给「命中几次 / 真联网几次 / 下载了多少字节」，
        刷一遍首页之后再进来：联网次数应该很小，命中次数应该很大。
      -->
      <div class="rounded-lg bg-gray-50 dark:bg-neutral-800 p-2.5 space-y-1 text-xs">
        <div class="flex justify-between text-gray-400">
          <span>本次启动</span>
          <span>命中 · 联网</span>
        </div>
        <div class="flex justify-between">
          <span class="text-gray-600 dark:text-gray-300">内存命中</span>
          <span>{{ hitStats.memHit }} 次</span>
        </div>
        <div class="flex justify-between">
          <span class="text-gray-600 dark:text-gray-300">磁盘命中</span>
          <span :class="hitStats.diskHit ? 'text-[#7cb342]' : ''">
            {{ hitStats.diskHit }} 次
          </span>
        </div>
        <div class="flex justify-between">
          <span class="text-gray-600 dark:text-gray-300">联网下载</span>
          <span :class="hitStats.network ? 'text-amber-500' : 'text-gray-400'">
            {{ hitStats.network }} 次 · {{ fmtBytes(hitStats.bytesIn) }}
          </span>
        </div>
        <div v-if="hitStats.failed" class="flex justify-between">
          <span class="text-gray-600 dark:text-gray-300">下载失败</span>
          <span class="text-rose-500">{{ hitStats.failed }} 次</span>
        </div>
      </div>

      <div class="h-2 rounded overflow-hidden bg-gray-100 dark:bg-neutral-700">
        <div class="h-full bg-[#7cb342]" :style="{ width: pct + '%' }"></div>
      </div>

      <p class="text-[11px] text-gray-400 leading-relaxed">
        看过一次的图片和视频会存在手机本地，之后再看不再走网络、也不用转圈。
        占用达到上限时，先删最久没看过的媒体，文字朋友圈尽量保留。
      </p>

      <p v-if="cacheInfo.bytes === 0" class="text-[11px] text-amber-500 leading-relaxed">
        占用是 0 说明一张图都还没落盘。先回首页刷几张图，再进来看看数字有没有涨。
      </p>

      <div class="flex gap-2 pt-1">
        <UButton size="xs" color="gray" variant="soft" @click="refreshCache">
          刷新
        </UButton>
        <Confirm
          message="清空本地缓存？不会删除服务器上的任何数据，只是下次打开要重新下载一遍。"
          @ok="doClearCache"
        >
          <UButton size="xs" color="red" variant="soft">清空缓存</UButton>
        </Confirm>
      </div>
    </div>
  </UModal>
</template>

<script setup lang="ts">
import { assetUrl, friendlyErrorMessage } from "~/utils";
import type {UserVO} from "~/types";
import {toast} from "vue-sonner";
import {useUpload, getServerBase, setServerBase, normalizeServer} from "~/utils";
import {
  FONT_SIZES,
  clampLevel,
  fontSizeOf,
  getFontLevel,
  levelLabel,
  setFontLevel,
} from "~/utils/fontscale";
import {useGlobalState} from "~/store";
import { isNativeApp } from "~/utils/native";
import { readInputValue } from "~/utils/ime";
import { memoReloadEvent } from "~/event";
import { CACHE_LIMIT_BYTES, cacheClear, cacheHitStats, cacheStats } from "~/utils/cache";
import {
  setBackgroundPlay,
} from "~/utils/singleaudio";
const global = useGlobalState()
const currentUser = useState<UserVO>('userinfo')

// 后台播放：v28 起固定开启（界面只留说明文字，不再给开关）。
// 挂载后推一次给原生层，保证 App 升级后旧设备上残留的 "0" 被覆盖掉。
const isNative = isNativeApp();
onMounted(() => {
  setBackgroundPlay(true);
});

const mode = useColorMode()
const showServer = ref(false)
// 字号：初值给 normal，挂载后再读本地真实值
const showFont = ref(false)
// 字号：初值给默认档，挂载后再读本地真实值
const fontLevel = ref(1)
const fontLabel = computed(() => levelLabel(fontLevel.value))
const fontPx = computed(() => fontSizeOf(fontLevel.value))

/**
 * 滑动选择字号。
 * input[type=range] 在 iOS/Android 上都能手指拖动，
 * 拖动过程中就实时预览，松手才算"确定"也不影响——反正存的是同一个值。
 */
const onFontSlide = (e: Event) => {
  const v = clampLevel(Number((e.target as HTMLInputElement).value))
  fontLevel.value = v
  setFontLevel(v)
}
const serverInput = ref(getServerBase().replace(/^https?:\/\//, ""))
const serverLabel = computed(() => getServerBase() || "当前站点（同源）")
const isAdmin = computed(
  () => global.value.userinfo?.id === 1 || global.value.userinfo?.role === "admin",
)
const modeLabel = computed(() =>
  mode.preference === "system" ? "跟随系统" : mode.preference === "light" ? "亮色" : "暗色",
)

const toggleMode = () => {
  if (mode.preference === "system") mode.preference = "dark"
  else if (mode.preference === "dark") mode.preference = "light"
  else mode.preference = "system"
}

const saveServer = () => {
  const s = normalizeServer(serverInput.value)
  if (!s) {
    toast.error("请填写服务器地址")
    return
  }
  setServerBase(s)
  location.reload()
}

const resetServer = () => {
  setServerBase("")
  location.reload()
}

const state = reactive({
  password: "",
  username: "",
  nickname: "",
  slogan: "",
  avatarUrl: "",
  coverUrl: "",
  email: "",
  css: "",
  js: "",
})
const logout = async () => {
  global.value.userinfo = {}
  await navigateTo('/')
}

/* ---------------- 好友分组（v47） ---------------- */

type GroupVO = {
  id: number
  name: string
  members: number[]
  detail: { id: number; username: string; nickname: string }[]
}
type GroupUser = { id: number; username: string; nickname: string }

const showGroups = ref(false)
const groups = ref<GroupVO[]>([])
const users = ref<GroupUser[]>([])
const editing = ref(false)
const savingGroup = ref(false)
const draftId = ref(0)
const draftName = ref('')
const draftMembers = ref<number[]>([])
const nameInputRef = ref()

const loadGroups = async () => {
  try {
    const res = await useMyFetch<{ list: GroupVO[] }>('/group/list', {})
    groups.value = res.list || []
  } catch (e: any) {
    toast.error(friendlyErrorMessage(e, '读取分组失败'))
  }
}

const loadUsers = async () => {
  try {
    const res = await useMyFetch<{ list: GroupUser[] }>('/group/users', {})
    users.value = res.list || []
  } catch {
    users.value = []
  }
}

const openGroups = async () => {
  showGroups.value = true
  editing.value = false
  await Promise.all([loadGroups(), loadUsers()])
}

const startNew = () => {
  draftId.value = 0
  draftName.value = ''
  draftMembers.value = []
  editing.value = true
}

const editGroup = (g: GroupVO) => {
  draftId.value = g.id
  draftName.value = g.name
  draftMembers.value = [...(g.members || [])]
  editing.value = true
}

const toggleMember = (id: number) => {
  const arr = draftMembers.value || []
  draftMembers.value = arr.includes(id) ? arr.filter((x) => x !== id) : [...arr, id]
}

const saveGroup = async () => {
  /*
   * v48：分组名不能只信 draftName。
   *
   * 现象就是用户遇到的：输入框里明明写着「宝宝」，点保存却弹「先给分组起个名字」。
   * 原因是弹层里的输入框在 Android 输入法下偶尔丢 compositionend，
   * Vue 的 v-model 还停在空串上，而屏幕上的 DOM 已经有字了。
   * readInputValue 会先 blur 一次、等一拍、再直接读 DOM —— 以屏幕上的内容为准。
   */
  const name = ((await readInputValue(nameInputRef.value, draftName.value)) || '').trim()
  if (!name) {
    toast.warning('先给分组起个名字')
    return
  }
  draftName.value = name
  savingGroup.value = true
  try {
    await useMyFetch('/group/save', {
      id: draftId.value || undefined,
      name,
      members: draftMembers.value,
    })
    toast.success('已保存')
    editing.value = false
    await loadGroups()
  } catch (e: any) {
    toast.error(friendlyErrorMessage(e, '保存失败'))
  } finally {
    savingGroup.value = false
  }
}

const removeGroup = async (id: number) => {
  try {
    await useMyFetch('/group/remove', { id })
    toast.success('已删除')
    if (draftId.value === id) editing.value = false
    await loadGroups()
  } catch (e: any) {
    toast.error(friendlyErrorMessage(e, '删除失败'))
  }
}

/* ---------------- 标签管理（v49） ---------------- */

const showTags = ref(false)
const tagList = ref<string[]>([])
const removingTag = ref('')

const loadTags = async () => {
  try {
    // 不带 userId：后端默认返回「当前登录用户」自己的标签
    const res = await useMyFetch<{ tags: string[] }>('/tag/list', {})
    tagList.value = res.tags || []
  } catch {
    tagList.value = []
  }
}

const openTags = async () => {
  showTags.value = true
  await loadTags()
}

/**
 * 删除标签。
 *
 * 后端只把标签名从每条 Memo.tags 里摘掉，**不会删朋友圈**；
 * 摘空的就置 NULL，于是这些内容自然落回「无标签」。
 */
const removeTag = async (t: string) => {
  if (removingTag.value) return
  removingTag.value = t
  try {
    await useMyFetch('/tag/remove', { tag: t })
    toast.success('已删除')
    await loadTags()
    // 首页 / 用户页可能还挂着旧的筛选条件，发个重载事件让它们重新拉
    memoReloadEvent.emit('tag')
  } catch (e: any) {
    toast.error(friendlyErrorMessage(e, '删除失败'))
  } finally {
    removingTag.value = ''
  }
}

/* ---------------- 本地缓存（v50） ---------------- */

const showCache = ref(false)
const cacheInfo = reactive({
  bytes: 0,
  limit: CACHE_LIMIT_BYTES,
  textCount: 0,
  mediaCount: 0,
  byKind: {
    thumb: { count: 0, bytes: 0 },
    preview: { count: 0, bytes: 0 },
    orig: { count: 0, bytes: 0 },
    video: { count: 0, bytes: 0 },
  } as Record<string, { count: number; bytes: number }>,
})

/** 缓存面板里的分档明细，顺序固定：缩略图 → 预览图 → 原图 → 视频 */
const cacheKindRows = computed(() =>
  [
    { key: 'thumb', label: '缩略图' },
    { key: 'preview', label: '预览图' },
    { key: 'orig', label: '原图' },
    { key: 'video', label: '视频' },
  ].map(r => ({ ...r, ...(cacheInfo.byKind?.[r.key] || { count: 0, bytes: 0 }) })),
)

const pct = computed(() =>
  Math.min(100, Math.round((cacheInfo.bytes / (cacheInfo.limit || 1)) * 100)),
)

const fmtBytes = (n: number) => {
  if (!n || n <= 0) return '0 B'
  const unit = ['B', 'KB', 'MB', 'GB']
  let i = 0
  let v = n
  while (v >= 1024 && i < unit.length - 1) {
    v = v / 1024
    i++
  }
  return `${v >= 100 || i === 0 ? Math.round(v) : v.toFixed(1)} ${unit[i]}`
}

const cacheLabel = computed(() =>
  cacheInfo.bytes > 0 ? fmtBytes(cacheInfo.bytes) : '空',
)

/**
 * 本次启动的命中统计（v52）。
 *
 * cacheHitStats 是个普通对象（不是 ref），这里做一份响应式快照，
 * 在 refreshCache 时同步一次 —— 打开面板就是"看当前快照"，不需要实时刷新。
 */
const hitStats = reactive({
  memHit: 0,
  diskHit: 0,
  network: 0,
  failed: 0,
  bytesIn: 0,
})

const syncHitStats = () => {
  hitStats.memHit = cacheHitStats.memHit
  hitStats.diskHit = cacheHitStats.diskHit
  hitStats.network = cacheHitStats.network
  hitStats.failed = cacheHitStats.failed
  hitStats.bytesIn = cacheHitStats.bytesIn
}

const refreshCache = async () => {
  syncHitStats()
  try {
    const s = await cacheStats()
    cacheInfo.bytes = s.bytes
    cacheInfo.limit = s.limit
    cacheInfo.textCount = s.textCount
    cacheInfo.mediaCount = s.mediaCount
    cacheInfo.byKind = s.byKind
  } catch {
    /* 读不出来就保持原样，不要因为统计失败把设置页搞挂 */
  }
}

const openCache = async () => {
  showCache.value = true
  await refreshCache()
}

const doClearCache = async () => {
  await cacheClear()
  await refreshCache()
  toast.success('缓存已清空')
  // 让列表重新拉一次，避免界面还挂着已失效的 blob 地址
  memoReloadEvent.emit('cache')
}

onMounted(() => {
  // 进设置页就把分组读出来，行上的「N 个分组」才不会是空的
  void loadGroups()
  // v49：标签同理，行上要显示「N 个标签」
  void loadTags()
  // v50：缓存占用也要有个初值，否则那一行永远显示「空」
  void refreshCache()
})
const reload = async () => {
  const res = await useMyFetch<UserVO>('/user/profile')
  if (res) {
    Object.assign(state, res)
    state.password = ""
    currentUser.value = res
  }
}

const saving = ref(false)
/**
 * 中文输入法兜底（v35）。
 * 这是「心情状态保存不了」最可能的那一层：App 的 WebView 里，
 * Android 输入法偶尔丢掉 compositionend，Vue 就认为还在拼字，
 * 不肯把候选词同步进 v-model —— 输入框里明明写着「今天也要好好吃饭」，
 * state.slogan 还是空串，一点保存就把空串发上去，界面刷新后自然又变空。
 * 正文编辑页、友链弹窗早就加了这层保护，设置页一直漏着。
 */
const nickInput = ref<any>(null)
const sloganInput = ref<any>(null)
const emailInput = ref<any>(null)
const composing = ref(false)

/**
 * 保存资料（v35 重写）。
 *
 * 「心情状态保存不了」的三个原因，一次都堵掉：
 *  1. 以前直接把整个 state 回传。state 是用 `Object.assign(state, currentUser)`
 *     填的，只要某次 profile 没取全（离线缓存兜底、字段缺失），对应字段就是空串，
 *     一点保存就把它覆盖成空 —— 看起来就是"改了也没用"。
 *     现在只提交用户真正能编辑的那几个字段。
 *  2. 以前没有 try/catch：接口报错时既不提示也不刷新，用户只看到"没反应"。
 *     现在失败一定弹错。
 *  3. 以前保存完就 location.reload()，中间没有任何回读校验。
 *     现在保存后立刻重新拉一次 /user/profile，逐字段比对，
 *     心情状态没落库就直接告诉用户，而不是假装成功。
 */
const save = async () => {
  if (saving.value) return
  saving.value = true

  // 提交前先把三个输入框的真实 DOM 值读回来（详见上面 IME 兜底说明）
  try {
    if (composing.value) {
      composing.value = false
      await nextTick()
    }
    const nick = await readInputValue(nickInput.value, state.nickname)
    const slogan = await readInputValue(sloganInput.value, state.slogan)
    const mail = await readInputValue(emailInput.value, state.email)
    if (nick !== state.nickname) state.nickname = nick
    if (slogan !== state.slogan) state.slogan = slogan
    if (mail !== state.email) state.email = mail
  } catch {
    /* 读 DOM 失败就用现有值，不阻断保存 */
  }

  const payload = {
    nickname: (state.nickname || "").trim(),
    slogan: (state.slogan || "").trim(),
    avatarUrl: state.avatarUrl || "",
    coverUrl: state.coverUrl || "",
    email: (state.email || "").trim(),
    // 留空表示不改密码
    password: state.password || "",
  }
  try {
    await useMyFetch('/user/saveProfile', payload)

    // 回读：以服务端返回的值为准
    const fresh = await useMyFetch<UserVO>('/user/profile')
    if (fresh) {
      Object.assign(state, fresh)
      state.password = ""
      currentUser.value = fresh
      global.value.userinfo = {
        ...global.value.userinfo,
        nickname: fresh.nickname,
        avatarUrl: fresh.avatarUrl,
        ...(fresh.role ? { role: fresh.role } : {}),
      }
    }
    if ((fresh?.slogan ?? "") !== payload.slogan) {
      toast.error("心情状态没能保存，请再试一次")
      return
    }
    toast.success("保存成功")
  } catch (e: any) {
    toast.error(e?.message || "保存失败")
  } finally {
    saving.value = false
  }
}

const uploadAvatarUrl = async (files: FileList) => {
  for (let i = 0; i < files.length; i++) {
    if (files[i].type.indexOf("image") < 0){
      toast.error("只能上传图片");
      return
    }
  }
  const result = await useUpload(files, undefined, { scene: "avatar" })
  if (result.length) {
    toast.success("上传成功")
    state.avatarUrl = result[0]
  }
}

const uploadCoverUrl = async (files: FileList) => {
  for (let i = 0; i < files.length; i++) {
    if (files[i].type.indexOf("image") < 0){
      toast.error("只能上传图片");
      return
    }
  }
  const result = await useUpload(files, undefined, { scene: "cover" })
  if (result.length) {
    toast.success("上传成功")
    state.coverUrl = result[0]
  }
}

onMounted(async () => {
  Object.assign(state,currentUser.value)
  fontLevel.value = getFontLevel()
  // 内存里的 userinfo 可能是上一次会话的缓存，进来先拉一次最新的
  try {
    await reload()
  } catch {
    /* 拉不到就先用缓存渲染，用户照样能改 */
  }
})

</script>

<style scoped>

</style>
<style scoped>
.setting-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 14px 16px;
  font-size: 14px;
  cursor: pointer;
  -webkit-tap-highlight-color: transparent;
}
.setting-row:active {
  background: rgba(0, 0, 0, 0.04);
}
html.dark .setting-row:active {
  background: rgba(255, 255, 255, 0.05);
}
.setting-val {
  color: #9ca3af;
  font-size: 13px;
}
.setting-arrow {
  color: #d1d5db;
  font-size: 18px;
  line-height: 1;
}

/* 字体大小滑块 */
.font-slider {
  flex: 1;
  -webkit-appearance: none;
  appearance: none;
  height: 28px;
  background: transparent;
  cursor: pointer;
}
.font-slider::-webkit-slider-runnable-track {
  height: 4px;
  border-radius: 999px;
  background: #e5e7eb;
}
html.dark .font-slider::-webkit-slider-runnable-track {
  background: #404040;
}
.font-slider::-webkit-slider-thumb {
  -webkit-appearance: none;
  appearance: none;
  width: 22px;
  height: 22px;
  margin-top: -9px;
  border-radius: 50%;
  background: #9fc84a;
  border: 2px solid #fff;
  box-shadow: 0 1px 4px rgba(0, 0, 0, 0.25);
}
.font-slider::-moz-range-track {
  height: 4px;
  border-radius: 999px;
  background: #e5e7eb;
}
.font-slider::-moz-range-thumb {
  width: 20px;
  height: 20px;
  border-radius: 50%;
  background: #9fc84a;
  border: 2px solid #fff;
}
.font-preview {
  transition: none;
}
</style>
