/**
 * 单一声音仲裁 + 后台播放标志。
 *
 * v30 起，仲裁逻辑挪到 utils/globalmedia.ts 的「媒体注册表」里了 ——
 * 因为朋友圈的音乐是 APlayer 造的**游离 audio 元素**（不在 DOM 里），
 * 老的 document.querySelectorAll("audio,video") 根本抓不到它，
 * 结果音乐和视频能同时响。
 *
 * 这里保留 installSingleAudio 这个入口（app.vue 在用），
 * 内部改成安装那个注册表，避免两处逻辑各写一套。
 */
import { installMediaRegistry } from "./globalmedia";

/**
 * 装一次就够：劫持 HTMLMediaElement.prototype.play，
 * 任何媒体一开播就登记，并把其它在响的按停。
 * SPA 换页不用重装（改的是原型）。
 */
export const installSingleAudio = () => {
  installMediaRegistry();
  return () => {
    /* 原型补丁不撤：撤了会让正在播的元素失去仲裁，反而更容易出双声道 */
  };
};

/** 后台播放开关的本地存储键（v28 起固定开启，只作为原生层的备用标志） */
export const BG_PLAY_KEY = "mm_bg_play";

export const getBackgroundPlay = () => {
  try {
    return localStorage.getItem(BG_PLAY_KEY) === "1";
  } catch {
    return false;
  }
};

export const setBackgroundPlay = (on: boolean) => {
  try {
    localStorage.setItem(BG_PLAY_KEY, on ? "1" : "0");
  } catch {
    /* ignore */
  }
  // 原生层同步：App 退后台时据此决定要不要暂停 WebView
  try {
    window.MomentNative?.setBackgroundPlay?.(on);
  } catch {
    /* 浏览器里没有桥，静默 */
  }
};
