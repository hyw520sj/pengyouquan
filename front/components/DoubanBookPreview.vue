<template>
  <div class="douban-card-block flex-col">
    <a class="douban-card" :href="book?.url" target="_blank">
      <div class="douban-card-bgimg" :style="`background-image: url('${imgUrl}')`">
      </div>
      <div class="flex gap-2">
        <div class="douban-card-left">
          <div class="douban-card-img" :style="`background-image: url('${imgUrl}')`">
          </div>
        </div>
        <div class="douban-card-right w-fit max-w-[170px] overflow-hidden">
          <div class="douban-card-item"><span>书名: </span><strong>{{ book?.title }}</strong></div>
          <div class="douban-card-item"><span>作者: </span><span>{{ book?.author }}</span></div>
          <div v-if="book?.pubDate" class="douban-card-item"><span>出版年份: </span><span>{{ book?.pubDate }}</span></div>
          <div v-if="book?.rating" class="douban-card-item"><span>评分: </span><span>{{ book?.rating }}</span></div>
        </div>
        <div class="flex-1 z-10 indent-2 text-sm hidden sm:block line-clamp-6">{{ book?.desc }}</div>
      </div>
    </a>

    <!--
      微信读书入口。
      原来只有豆瓣一个来源，点了只能去豆瓣网页；现在不管书是从豆瓣还是
      微信读书加进来的，都能一键到微信读书里接着读。
    -->
    <button class="weread-btn" type="button" @click.stop.prevent="goWeread">
      <span class="weread-dot"></span>
      微信读书
    </button>
  </div>
</template>

<script setup lang="ts">
import type {DoubanBook} from '~/types';
import {doubanImageUrl} from '~/utils';
import {openWereadBook} from '~/utils/native';
import {toast} from 'vue-sonner';

const props = withDefaults(
    defineProps<{
      book: DoubanBook | undefined,
    }>(), {}
)

// 豆瓣海报有防盗链，必须走站内代理，否则显示为空白
const imgUrl = computed(() => doubanImageUrl(props.book?.image))

const goWeread = () => {
  const title = (props.book?.title || '').trim();
  if (!title) return;
  // bookId 有就直接落到这本书，没有就退成"在微信读书里搜书名"
  const mode = openWereadBook(props.book?.wereadId || '', title);
  if (mode === 'web') {
    toast.info('已打开微信读书网页版，装 App 后可以直达这本书');
  }
}
</script>

<style scoped>
.douban-card-block {
  display: flex;
  justify-content: center;
  align-items: center;
  width: 100%;
  max-height: 460px;
}

/* 微信读书按钮：贴着卡片右下角，小一点、不抢卡片的视觉重心 */
.weread-btn {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  margin: 0 10px 6px auto;
  padding: 3px 10px;
  border-radius: 999px;
  font-size: 12px;
  line-height: 18px;
  color: #1a7ee6;
  background: rgba(26, 126, 230, 0.08);
  border: 1px solid rgba(26, 126, 230, 0.28);
  cursor: pointer;
  transition: background-color 0.18s ease, transform 0.18s ease;
}

.weread-btn:hover {
  background: rgba(26, 126, 230, 0.16);
}

.weread-btn:active {
  transform: scale(0.97);
}

.weread-dot {
  width: 6px;
  height: 6px;
  border-radius: 50%;
  background: #1a7ee6;
}

.douban-card {
  display: flex;
  margin: 10px;
  padding: 15px;
  border-radius: 15px;
  position: relative;
  justify-content: center;
  align-items: center;
  overflow: hidden;
  /* 兜底深色：海报没加载、加载失败或本身就是白底封面时，
     米白文字仍然有足够对比度。没有这行，卡片就是白底白字。 */
  background-color: #24242a;
  color: antiquewhite;
  text-decoration: none;
}

.douban-card:hover {
  text-decoration: none;
}

.douban-card-bgimg {
  position: absolute;
  /* 必须给齐四个定位点。原来只有 width/height 没有 top/left，
     绝对定位会落到「静态位置」上，在 flex 容器里位置不可控，
     这是背景图经常整个不显示的根因。负值外扩是留给 blur 吃边缘的。 */
  top: -20px;
  left: -20px;
  right: -20px;
  bottom: -20px;
  /* cover 而不是 100%：卡片是宽的，100% 只锁宽度，矮图会铺不满露白 */
  background-size: cover;
  background-position: center;
  background-repeat: no-repeat;
  /* 压得更暗：白底封面（如《县乡中国》）brightness(0.6) 还是浅灰，
     米白字压不住。再加 opacity 让兜底色透上来一层。 */
  filter: blur(18px) brightness(0.42) saturate(1.15);
  opacity: 0.9;
  pointer-events: none;
}

.douban-card-img {
  position: relative;
  height: 130px;
  width: 80px;
  background-size: 100%;
  background-position: center;
  background-repeat: no-repeat;
}

.douban-card-left:hover .douban-card-img {
  filter: blur(5px) brightness(0.6);
  transform: perspective(800px) rotateX(180deg);
}

.douban-card-left .douban-card-img {
  transition: all 500ms ease;
}

.douban-card-left {
  position: relative;
  display: flex;
  flex-direction: column;
  align-items: center;
}

.douban-card-left .douban-card-status {
  height: 130px;
  width: 80px;
  text-align: center;
  font-weight: bold;
  position: absolute;
  left: 0;
  top: 30%;
  transform: rotateX(180deg);
  backface-visibility: hidden;
  transition: all 500ms ease;
}

.douban-card-left:hover .douban-card-status {
  transform: perspective(800px) rotateX(0deg);
}

.douban-card-right {
  position: relative;
  display: flex;
  flex-direction: column;
  margin-left: 12px;
  font-size: 14px;
  line-height: 1.5;
  color: antiquewhite;
  /* 背景图再暗也可能有亮部，阴影保证任何底图上文字都不糊 */
  text-shadow: 0 1px 3px rgba(0, 0, 0, 0.85);
}

.douban-card-item {
  margin-top: 4px;
  text-shadow: 0 1px 3px rgba(0, 0, 0, 0.85);
}
</style>