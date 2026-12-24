<template>
  <div>
    <!--
      评论人昵称：点一下进对方的朋友圈（v47）。
      原来这里只是个装饰性的 span，唯一的可点元素是「个人网站」外链；
      用户要求「单击名字直接跳对方朋友圈」，所以主点击让给跳转，
      网站改成名字后面的一个小图标，两个动作互不影响。
    -->
    <span
      class="comment-nick text-[#576b95] text-nowrap"
      :class="authorId > 0 ? 'cursor-pointer active:opacity-60' : ''"
      @click.stop="goUserMoments(authorId)"
    >{{ props.comment.username }}</span>
    <a
      v-if="props.comment.website"
      :href="formatWebsite(props.comment.website)"
      target="_blank"
      class="comment-nick text-gray-400"
      title="打开个人网站"
      @click.stop
    >
      <UIcon name="i-carbon-link" class="w-3 h-3 inline align-[-2px]" />
    </a>
    <UBadge
      v-if="props.comment.author == props.memoUserId"
      color="gray"
      variant="solid"
      size="xs"
    >作者</UBadge>

   <template v-if="props.comment.replyTo">
     <span class="mx-1">回复</span>
     <span
       class="comment-nick text-[#576b95] text-nowrap"
       :class="replyAuthorId > 0 ? 'cursor-pointer active:opacity-60' : ''"
       @click.stop="goUserMoments(replyAuthorId)"
     >{{ props.comment.replyTo }}</span>
   </template>
    <span class="mx-0.5">:</span>
    <span class="comment-body inline break-all cursor-pointer" @click="toggle">{{ props.comment.content }}</span>
    <span class="text-xs text-gray-400 ml-2 hidden sm:inline-block">{{$dayjs(props.comment.createdAt).fromNow()}}</span>
    <span class="text-xs text-gray-400 ml-2 inline-flex" v-if="canDelete">
      <Confirm @ok="removeComment">
        <UIcon name="i-carbon-trash-can" class="cursor-pointer text-red-400"/>
      </Confirm>
    </span>
    
  </div>
  <CommentBox v-if="!isReadonly" :memo-id="props.memoId" :reply-to="props.comment.username" :comment-id="props.comment.id" :reply-email="props.comment.email" :reply-to-id="props.comment.id"/>
</template>

<script setup lang="ts">
import type {CommentVO, UserVO} from "~/types";
import CommentBox from "~/components/CommentBox.vue";
import { toast } from "vue-sonner";
import { memoChangedEvent } from "~/event";
import { useGlobalState } from "~/store";
import { goUserMoments } from "~/utils";

const global = useGlobalState()
const currentCommentBox = useState('currentCommentBox')
const toggle = () => {
  const value = props.memoId + '#' + props.comment.id
  if (currentCommentBox.value === value) {
    currentCommentBox.value = ''
    return
  }
  currentCommentBox.value = value
}
const props = defineProps<{
  comment: CommentVO
  memoId: number
  memoUserId: number
}>()

const isReadonly = computed(
  () => global.value.userinfo?.role === "readonly"
)

/** 评论人 id（匿名评论是空串，算 0，不做跳转） */
const authorId = computed(() => Number(props.comment.author) || 0)
/** 被回复人 id，后端按 replyToId 反查后给；老数据没有就是 0 */
const replyAuthorId = computed(() => Number(props.comment.replyToAuthor) || 0)

// 可删除评论的两种人：管理员 / 评论作者本人。
// 注意：朋友圈作者不能删别人在自己朋友圈下的评论，只能删掉整条朋友圈。
const canDelete = computed(() => {
  const uid = global.value.userinfo?.id
  if (!uid) return false
  if (uid === 1 || global.value.userinfo?.role === "admin") return true
  return (
    props.comment.author != null &&
    String(props.comment.author) === String(uid)
  )
})
const removeComment = async () => {
  await useMyFetch('/comment/remove?id=' + props.comment.id)
  toast.success("删除成功!")
  memoChangedEvent.emit(props.memoId)
}
const formatWebsite = (website: string) => {
  if (/^https?:\/\//i.test(website)) {
    return website;
  }
  return `http://${website}`
}
</script>

<style scoped>

</style>