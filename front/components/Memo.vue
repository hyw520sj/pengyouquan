<template>
  <div v-if="$route.path === `/memo/${item.id}`" class="header relative mb-14">
    <div
      :class="{ 'bg-[#4c4c4c]/80 z-10': y > 100 }"
      class="flex fixed justify-between items-center p-4 w-full md:w-[567px] text-white top-0"
    >
      <NuxtLink class="flex items-center" title="返回主页">
        <UIcon
          @click="navigateTo('/')"
          name="i-carbon-chevron-left"
          class="w-5 h-5 cursor-pointer mr-4"
        />
        <span>详情</span>
      </NuxtLink>
      <!--
        右侧操作区。
        铃铛放这里（只在手机上显示）：详情页右上角本来就有 ⋮ 菜单，
        之前那颗 fixed 悬浮铃铛正好压在上面，管理员点不到「删除」。
      -->
      <div class="flex items-center gap-4">
        <span class="sm:hidden inline-flex items-center">
          <NotificationBell />
        </span>
        <UIcon
          v-if="isAdmin || global.userinfo.id === item.userId"
          name="i-solar-menu-dots-bold"
          class="w-5 h-5 cursor-pointer"
          @click="moreToolbar = true"
        />
      </div>
    </div>
  </div>
  <div>
    <div
      class="relative flex gap-4 text-sm dark:bg-neutral-800 p-4"
      :class="[item.pinned ? 'bg-slate-100 dark:bg-neutral-700' : '']"
    >
      <div class="avatar">
        <NuxtLink :to="`/user/${item.user.id}`">
          <UAvatar :src="assetUrl(item.user.avatarUrl)" alt="Avatar" />
        </NuxtLink>
      </div>
      <!--
        v36：这里的 min-w-0 不能省。
        flex 子项默认 min-width:auto，而 APlayer 播放卡片的「最小内容宽度」
        （封面 + 按钮 + 时间）在手机屏上约 340px，比正文可用宽度还宽。
        少了 min-w-0，这一列会被播放器顶宽 → 图片九宫格按 100% 跟着变宽
        → 整块超出屏幕，被 .app-shell 的 overflow-x:clip 裁掉，
        表现就是"照片右边和音乐右边都显示不全，还不能左右滑"。
      -->
      <div class="flex flex-col gap-1 flex-1 min-w-0">
        <div
          class="username memo-author text-[#576b95] mb-1 dark:text-white flex justify-between"
        >
          <NuxtLink class="cursor-pointer" :to="`/user/${item.user.id}`">
            {{ item.user.nickname }}
          </NuxtLink>
          <div>
            <UIcon v-if="item.pinned" name="i-carbon-pin" />
            <UIcon
              v-if="item.showType === 0"
              name="i-carbon-locked"
              class="text-red-500 ml-2 dark:text-white"
            />
          </div>
        </div>
        <div class="mb-2">
          <div :style="getMemoMaxHeightStyle()" class="overflow-hidden">
            <div
              class="markdown-content"
              ref="contentRef"
              v-html="content"
            ></div>
          </div>
          <div
            v-if="showMore"
            class="text-[#576b95] text-sm my-1 cursor-pointer"
            @click="doShowMore"
          >
            {{ getMemoMaxHeightStyle() === "" ? "收起" : "全文" }}
          </div>
          <!--
            v49：朋友圈正文下方不再展示标签名。
            标签只在「所有朋友圈」按钮的下拉菜单里出现（pages/user/[id].vue）。
          -->
        </div>

        <!--
          data-memo-text 是给「长按保存」用的：保存的文件名要跟正文走
          （正文前 10 个字 + 图片N / 视频N）。挂在媒体区的祖先上，
          MediaSaveDialog 从被长按的元素往上找就能取到。
        -->
        <div class="flex flex-col gap-2" :data-memo-text="item.content || ''">
          <external-url-preview
            v-if="
              item.externalTitle && item.externalUrl
            "
            :favicon="item.externalFavicon"
            :title="item.externalTitle"
            :url="item.externalUrl"
          />
          <upload-image-preview
            :imgs="item.imgs"
            :imgConfigs="item.imgConfigs"
            :memo-id="item.id"
          />

          <music-preview
            v-if="extJSON.music && extJSON.music.id"
            v-bind="extJSON.music"
          />
          <douban-book-preview
            v-if="extJSON.doubanBook && extJSON.doubanBook.title"
            :book="extJSON.doubanBook"
          />
          <douban-movie-preview
            v-if="extJSON.doubanMovie && extJSON.doubanMovie.title"
            :movie="extJSON.doubanMovie"
          />
          <video-preview-iframe
            v-if="
              extJSON.video &&
              ['bilibili', 'youtube'].includes(extJSON.video.type) &&
              extJSON.video.value
            "
            :url="extJSON.video.value"
          />
          <video-preview
            v-if="
              extJSON.video &&
              extJSON.video.type === 'online' &&
              extJSON.video.value
            "
            :url="extJSON.video.value"
            :poster="extJSON.video.poster"
            :memo-id="item.id"
          />
        </div>

        <div
          v-if="location"
          class="text-[#576b95] font-medium dark:text-white text-xs mt-2 mb-1 select-none flex items-center gap-0.5"
        >
          <UIcon name="i-carbon-location" />
          <span>{{ location }}</span>
        </div>

        <div class="flex justify-between items-center relative">
          <div class="flex items-center text-xs text-[#9DA4B0] min-w-0">
            <span class="shrink-0">
              {{
                sysConfig.timeFormat === "timeAgo"
                  ? $dayjs(item.createdAt).fromNow()
                  : $dayjs(item.createdAt).format("YYYY-MM-DD HH:mm")
              }}
              {{
                $dayjs(item.createdAt).isAfter($dayjs()) ? '，未到发布时间，仅自己可见' : ''
              }}
            </span>
            <!--
              v50：分组情况和日期**并排**显示（无分组则不显示）。
              只对作者本人渲染：分组是他自己的私事，给别人看没意义也泄露隐私。
            -->
            <span
              v-if="visibleGroupNames.length"
              class="ml-2 inline-flex items-center gap-0.5 shrink-0 max-w-[45%] text-[#7cb342]"
              :title="`仅 ${visibleGroupNames.join('、')} 可见`"
            >
              <UIcon name="i-carbon-group" class="w-3 h-3 shrink-0" />
              <span class="truncate">{{ visibleGroupNames.join("、") }}</span>
            </span>
          </div>
          <div
            @click="showToolbar = true"
            class="toolbar-icon px-2 py-1 bg-[#f7f7f7] dark:bg-slate-700 hover:bg-[#dedede] cursor-pointer rounded flex items-center justify-center"
          >
            <img
              class="w-3 h-3"
              src="data:image/svg+xml,%3csvg%20t='1709204592505'%20class='icon'%20viewBox='0%200%201024%201024'%20version='1.1'%20xmlns='http://www.w3.org/2000/svg'%20p-id='16237'%20width='16'%20height='16'%3e%3cpath%20d='M229.2%20512m-140%200a140%20140%200%201%200%20280%200%20140%20140%200%201%200-280%200Z'%20p-id='16238'%20fill='%238a8a8a'%3e%3c/path%3e%3cpath%20d='M794.8%20512m-140%200a140%20140%200%201%200%20280%200%20140%20140%200%201%200-280%200Z'%20p-id='16239'%20fill='%238a8a8a'%3e%3c/path%3e%3c/svg%3e"
            />
          </div>

          <div
            v-if="showToolbar"
            ref="toolbarRef"
            class="absolute top-[-8px] right-[32px] bg-[#4c4c4c] rounded text-white p-2 max-w-[calc(100vw-64px)]"
          >
            <!--
              这一条是绝对定位、宽度受视口限制的（shrink-to-fit），
              原来每个按钮 px-4 + gap-2，三项加起来超过手机宽度，
              浏览器只能把「评论」「详情」两个字压成竖排。
              现在收紧内边距、图标和文字都 shrink-0、整条 whitespace-nowrap。
            -->
            <div class="flex flex-row gap-1 whitespace-nowrap">
              <div
                v-if="!isReadonly"
                class="flex flex-row gap-1 cursor-pointer items-center px-2.5 py-0.5 shrink-0 whitespace-nowrap"
                @click="likeMemo(item.id)"
              >
                <UIcon
                  class="shrink-0"
                  name="i-carbon-favorite"
                  :class="[likedLocal ? 'text-red-400' : '']"
                />
                <span class="whitespace-nowrap">{{ likedLocal ? "取消赞" : "赞" }}</span>
              </div>
              <template v-if="sysConfig.enableComment && !isReadonly">
                <span class="bg-[#6b7280] h-[20px] w-[1px] shrink-0"></span>
                <div
                  class="flex flex-row gap-1 cursor-pointer items-center px-2.5 py-0.5 shrink-0 whitespace-nowrap"
                  @click="doComment"
                >
                  <UIcon class="shrink-0" name="i-octicon-comment" />
                  <span class="whitespace-nowrap">评论</span>
                </div>
              </template>
              <template v-if="$route.path !== `/memo/${item.id}`">
                <span class="bg-[#6b7280] h-[20px] w-[1px] shrink-0"></span>
                <div
                  class="flex flex-row gap-1 cursor-pointer items-center px-2.5 py-0.5 shrink-0 whitespace-nowrap"
                  @click="navigateTo(`/memo/${item.id}`)"
                >
                  <UIcon class="shrink-0" name="i-carbon-view" />
                  <span class="whitespace-nowrap">详情</span>
                </div>
              </template>
            </div>
          </div>
          <template>
            <UModal
              v-model="moreToolbar"
              :ui="{
                container:
                  'fixed top-0 left-0 right-0 bottom-0 flex justify-center items-center backdrop-blur',
              }"
            >
              <div
                class="flex items-center justify-center pt-4 text-gray-500 dark:text-white"
              >
                基本操作
              </div>
              <div
                class="flex items-center justify-center gap-8 p-4 text-gray-500 dark:text-white h-[200px]"
              >
                <template v-if="isAdmin">
                  <div
                    class="flex flex-col gap-1 cursor-pointer items-center"
                    @click="setPinned(item.id)"
                  >
                    <span
                      class="flex items-center bg-gray-200/75 dark:bg-gray-800/75 p-3 rounded-full"
                    >
                      <UIcon class="w-5 h-5" name="i-carbon-pin" />
                    </span>
                    <div class="text-sm mt-1">
                      {{ item.pinned ? "取消" : "" }}置顶
                    </div>
                  </div>
                </template>
                <!--
                  v60：管理员也能编辑别人发的朋友圈。
                  注意条件里加上 isAdmin 之后，**入口位置一个字没动** ——
                  还是这颗「编辑」，还是在同一个「···」菜单里，
                  和用户改自己的朋友圈完全一致（用户要求：不要另开入口）。
                -->
                <template
                  v-if="isAdmin || global?.userinfo?.id === item.userId"
                >
                  <div
                    class="flex flex-col gap-1 cursor-pointer items-center"
                    @click="go2Edit(item.id)"
                  >
                    <span
                      class="flex items-center bg-gray-200/75 dark:bg-gray-800/75 p-3 rounded-full"
                    >
                      <UIcon class="w-5 h-5" name="i-carbon-edit" />
                    </span>
                    <div class="text-sm mt-1">编辑</div>
                  </div>
                </template>
                <template
                  v-if="
                    isAdmin ||
                    global.userinfo.id === item.userId
                  "
                >
                  <Confirm
                    @ok="removeMemo(item.id)"
                    @cancel="moreToolbar = false"
                  >
                    <div
                      class="flex flex-col gap-1 cursor-pointer items-center"
                    >
                      <span
                        class="flex items-center bg-gray-200/75 dark:bg-gray-800/75 p-3 rounded-full"
                      >
                        <UIcon class="w-5 h-5" name="i-carbon-trash-can" />
                      </span>
                      <div class="text-sm mt-1">删除</div>
                    </div>
                  </Confirm>
                </template>
              </div>
            </UModal>
          </template>
        </div>

        <div
          class="rounded bottom-shadow bg-[#f7f7f7] dark:bg-[#202020] flex flex-col gap-1"
        >
          <div
            v-if="favCountLocal > 0"
            class="flex flex-row py-2 px-4 gap-2 items-center text-sm"
          >
            <UIcon name="i-carbon-favorite" class="text-red-500" />
            <div class="like-names text-[#576b95] flex flex-wrap gap-x-1">
              <span
                v-for="(n, i) in likeNamesLocal"
                :key="n + '-' + i"
                class="after:content-[','] last:after:content-['']"
                :class="
                  likeUidsLocal[i]
                    ? 'cursor-pointer active:opacity-60'
                    : ''
                "
                @click.stop="goUserMoments(likeUidsLocal[i])"
                >{{ n }}</span
              >
              <span class="text-gray-400">{{ likeNamesLocal.length > 0 ? "觉得赞" : "" }}</span>
            </div>
          </div>
          <div class="flex flex-col gap-1" v-if="sysConfig.enableComment" ref="commentAreaEl">
            <CommentBox v-if="!isReadonly" :comment-id="0" :memo-id="item.id" />
            <div
              class="space-y-1"
              :class="[item.comments && item.comments.length > 0 ? 'py-2' : '']"
            >
              <div
                v-if="item.comments && item.comments.length > 0"
                v-for="c in item.comments"
                :key="c.id"
                class="px-4 relative flex-col text-sm"
              >
                <Comment
                  :comment="c"
                  :memo-id="item.id"
                  :memo-user-id="item.user.id"
                />
              </div>
            </div>
          </div>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import type { ExtDTO, MemoVO, SysConfigVO } from "~/types";
import { toast } from "vue-sonner";
import { memoChangedEvent, memoReloadEvent } from "~/event";
import Comment from "~/components/Comment.vue";
import NotificationBell from "~/components/NotificationBell.vue";
import { useGlobalState } from "~/store";
import { md, assetUrl, goUserMoments } from "~/utils";

const showMore = ref(false);
const showMoreClicked = ref(false);
const isDetailPage = computed(() => {
  return route.path.startsWith("/memo/");
});
const contentRef = ref<HTMLDivElement | null>(null);
const sysConfig = useState<SysConfigVO>("sysConfig");
const route = useRoute();
const { y } = useWindowScroll();

const getMemoMaxHeightStyle = () => {
  if (isDetailPage.value || showMoreClicked.value) {
    return "";
  }
  if (sysConfig.value.memoMaxHeight) {
    return `max-height:${sysConfig.value.memoMaxHeight}px`;
  }
  return "";
};
const currentCommentBox = useState("currentCommentBox");
const props = defineProps<{
  memo: MemoVO;
}>();
const extJSON = computed(() => {
  return JSON.parse(props.memo.ext || "{}") as ExtDTO;
});
const item = computed(() => {
  return props.memo;
});

const global = useGlobalState();

const moreToolbar = ref(false);

const showToolbar = ref(false);
// 评论输入区：点「评论」后滚到这里，保证不被键盘挡住
const commentAreaEl = ref<HTMLElement | null>(null);
const toolbarRef = ref(null);
onClickOutside(toolbarRef, () => (showToolbar.value = false));

// 点赞状态以服务端返回为准，不再用 localStorage 做本地去重
const likedLocal = ref(false);
const favCountLocal = ref(0);
const likeNamesLocal = ref<Array<string>>([]);
/** 和 likeNamesLocal 同序的用户 id；点昵称跳对方朋友圈用 */
const likeUidsLocal = ref<Array<number>>([]);
watch(
  () => props.memo,
  (m) => {
    likedLocal.value = !!m?.likedByMe;
    favCountLocal.value = m?.favCount || 0;
    likeNamesLocal.value = m?.likeUsers || [];
    likeUidsLocal.value = m?.likeUids || [];
  },
  { immediate: true }
);

// 角色判断：id=1 作为兼底，兼容 role 尚未初始化的历史账号
const isAdmin = computed(
  () =>
    global.value.userinfo?.id === 1 || global.value.userinfo?.role === "admin"
);
const isReadonly = computed(
  () => global.value.userinfo?.role === "readonly"
);

const location = computed(() => {
  return (item.value.location || "").replaceAll(" ", " · ");
});

/**
 * v50：这条朋友圈限定的分组名（后端已按作者本人过滤并反查好）。
 * 没有分组、或者不是自己发的内容，一律空数组 —— 模板里就不渲染。
 */
const visibleGroupNames = computed<string[]>(() => {
  const names = (item.value as any).visibleGroupNames;
  if (!Array.isArray(names)) return [];
  return names.filter((n: any) => typeof n === "string" && n);
});

const doComment = () => {
  const value = item.value.id + "#0";
  if (currentCommentBox.value === value) {
    currentCommentBox.value = "";
  } else {
    currentCommentBox.value = value;
    // WebView 里键盘弹出不会自动把聚焦的输入框滚到可见区
    //（尤其 edge-to-edge 之后），这里主动滚一下，保证输入框在键盘上方
    nextTick(() => {
      commentAreaEl.value?.scrollIntoView({
        behavior: "smooth",
        block: "center",
      });
    });
  }
  showToolbar.value = false;
};

const doShowMore = () => {
  showMoreClicked.value = !showMoreClicked.value;
};

const go2Edit = async (id: number) => {
  await navigateTo("/edit/" + id);
};

const removeMemo = async (id: number) => {
  await useMyFetch("/memo/remove?id=" + id);
  toast.success("删除成功!");
  if (isDetailPage.value) {
    await navigateTo("/");
  } else {
    memoReloadEvent.emit();
  }
  moreToolbar.value = false;
};
const setPinned = async (id: number) => {
  await useMyFetch("/memo/setPinned?id=" + id);
  toast.success("操作成功!");
  if (isDetailPage.value) {
    await navigateTo("/");
  } else {
    memoReloadEvent.emit();
  }
  moreToolbar.value = false;
};

const likeMemo = async (id: number) => {
  showToolbar.value = false;
  try {
    const res = await useMyFetch<{ liked: boolean; favCount: number }>(
      `/memo/like?id=${id}`
    );
    likedLocal.value = !!res.liked;
    favCountLocal.value = res.favCount || 0;
    toast.success(res.liked ? "已点赞" : "已取消点赞");
    // 重新拉取列表以刷新点赞人昵称
    memoChangedEvent.emit(id);
  } catch (e) {
    toast.error("操作失败");
  }
};

onMounted(() => {
  if (!isDetailPage.value) {
    setTimeout(() => {
      const { height } = useElementSize(contentRef.value);
      if (height.value > sysConfig.value.memoMaxHeight) {
        showMore.value = true;
      }
    }, 20);
  }
});

const content = computed(() => {
  if (item.value.content && item.value.content.length > 0) {
    try {
      return md.render(item.value.content);
    } catch (e) {
      console.log("内容渲染错误,请重新编辑", e);
      return "内容渲染错误,请重新编辑";
    }
  }
  return "";
});
</script>

<style lang="scss" scoped></style>
