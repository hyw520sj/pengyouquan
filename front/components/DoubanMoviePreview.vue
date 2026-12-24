<template>
  <div class="douban-card-block">
    <a class="douban-card" :href="movie?.url" target="_blank">
      <div class="douban-card-bgimg" :style="`background-image: url('${imgUrl}')`">
      </div>
      <div class="douban-card-left">
        <div class="douban-card-img" :style="`background-image: url('${imgUrl}')`">
        </div>
      </div>
      <div class="douban-card-right">
        <div class="douban-card-item"><span>电影名: </span><strong>{{ movie?.title }}</strong></div>
        <div class="douban-card-item line-clamp-1"><span>主演: </span><span>{{ movie?.actors }}</span></div>
        <div class="douban-card-item"><span>导演: </span><span>{{ movie?.director }}</span></div>
        <div class="douban-card-item"><span>上映时间: </span><span>{{ movie?.releaseDate }}</span></div>
        <div class="douban-card-item">
          <span>评分: </span><span>{{ movie?.rating }}</span>
          <span v-if="movie?.runtime" class="ml-4">时长: </span><span v-if="movie?.runtime">{{ movie?.runtime }}分钟</span>
        </div>
      </div>
    </a>
  </div>
</template>

<script setup lang="ts">
import type {DoubanMovie} from '~/types';
import {doubanImageUrl} from '~/utils';

const props = withDefaults(
    defineProps<{
      movie: DoubanMovie | undefined,
    }>(), {}
)

// 豆瓣海报有防盗链，必须走站内代理，否则显示为空白
const imgUrl = computed(() => doubanImageUrl(props.movie?.image))
</script>

<style scoped>
.douban-card-block {
  display: flex;
  /* justify-content: center; */
  align-items: center;
  width: 100%;
  max-height: 400px;
}

.douban-card {
  display: flex;
  margin: 10px;
  padding: 15px;
  border-radius: 15px;
  position: relative;
  max-width: 400px;
  justify-content: center;
  align-items: center;
  overflow: hidden;
  /* 兜底深色：海报没加载或加载失败时，米白文字仍然可读 */
  background-color: #24242a;
  color: antiquewhite;
  text-decoration: none;
}

.douban-card:hover {
  text-decoration: none;
}

.douban-card-bgimg {
  position: absolute;
  /* 四个定位点必须给齐，否则绝对定位落到静态位置上，
     在 flex 容器里可能整个跑出可视区，表现就是背景图不显示 */
  top: -20px;
  left: -20px;
  right: -20px;
  bottom: -20px;
  background-size: cover;
  background-position: center;
  background-repeat: no-repeat;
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
  width: 100px;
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
  text-shadow: 0 1px 3px rgba(0, 0, 0, 0.85);
}

.douban-card-item {
  margin-top: 4px;
  text-shadow: 0 1px 3px rgba(0, 0, 0, 0.85);
}
</style>