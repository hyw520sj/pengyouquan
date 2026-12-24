/**
 * 字号档位（滑动选择）。
 *
 * 为什么不用 tailwind 的 text-sm/text-base：
 *   整站的字号散在几十个组件里，改一个档位就要动几十个文件。
 *   这里统一落成一个 CSS 变量 --mm-text-base，
 *   正文、评论这类「要读的文字」都用它，改一档全站生效。
 *
 * 为什么改成「按像素分级的滑动条」：
 *   原来是 4 个按钮（14/15/17/19），一来档位太粗，
 *   二来最大的 19px 对长辈还是偏小。现在换成 9 级连续滑动，
 *   最大到 26px，滑动时下面有一行示例字实时跟着变，选之前就知道多大。
 *
 * 为什么存 localStorage 而不是存后端：
 *   字号是「这台设备上看着舒不舒服」的问题，
 *   同一个人手机用小字、平板用大字是合理的，跟着账号同步反而别扭。
 */

/** 可选的字号（px），从小到大。索引就是档位。 */
export const FONT_SIZES = [14, 15, 16, 17, 18, 20, 22, 24, 26] as const;

/** 默认档位：15px，和旧版本的「标准」一致 */
export const DEFAULT_FONT_LEVEL = 1;

const STORAGE_KEY = "mm_font_level";
/** 旧版本按 key 存（small/normal/large/xlarge），这里做一次迁移 */
const LEGACY_KEY = "mm_font_scale";
const LEGACY_MAP: Record<string, number> = {
  small: 0,
  normal: 1,
  large: 3,
  xlarge: 5,
};

export const clampLevel = (n: number) => {
  if (!Number.isFinite(n)) return DEFAULT_FONT_LEVEL;
  return Math.min(FONT_SIZES.length - 1, Math.max(0, Math.round(n)));
};

export const fontSizeOf = (level: number) => FONT_SIZES[clampLevel(level)];

/** 档位的文字描述，给设置页右上角显示 */
export const levelLabel = (level: number) => {
  const l = clampLevel(level);
  if (l <= 0) return "最小";
  if (l <= 2) return "标准";
  if (l <= 4) return "偏大";
  if (l <= 6) return "大";
  return "特大";
};

/**
 * 首次使用的默认档位：按屏幕宽度猜。
 *
 * 6.7 寸以上的大屏手机（CSS 宽度 430+）用 15px 会显得很小，
 * 4.7 寸的老机型（340 以下）用 17px 又会挤，所以两头各偏一档。
 * 只要用户手动选过一次，就永远以用户的选择为准。
 */
export const guessFontLevel = (): number => {
  if (typeof window === "undefined") return DEFAULT_FONT_LEVEL;
  const w = window.innerWidth || 375;
  if (w >= 430) return 3; // 17px
  if (w <= 340) return 1;
  return DEFAULT_FONT_LEVEL;
};

export const getFontLevel = (): number => {
  if (typeof window === "undefined") return DEFAULT_FONT_LEVEL;
  try {
    const saved = window.localStorage.getItem(STORAGE_KEY);
    if (saved != null && saved !== "") {
      const n = Number(saved);
      if (Number.isFinite(n)) return clampLevel(n);
    }
    // 迁移旧档位
    const legacy = window.localStorage.getItem(LEGACY_KEY);
    if (legacy && LEGACY_MAP[legacy] != null) {
      const n = LEGACY_MAP[legacy];
      window.localStorage.setItem(STORAGE_KEY, String(n));
      return n;
    }
  } catch {
    /* 隐私模式里 localStorage 会抛，忽略 */
  }
  return guessFontLevel();
};

export const applyFontLevel = (level: number) => {
  if (typeof document === "undefined") return;
  const l = clampLevel(level);
  const px = FONT_SIZES[l];
  const root = document.documentElement;
  root.dataset.fontLevel = String(l);
  root.style.setProperty("--mm-text-base", `${px}px`);
  // 评论比正文小 1px，但不能比 14px 还小（太小的字放大反而看不清）
  root.style.setProperty("--mm-comment-base", `${Math.max(14, px - 1)}px`);
  // 次要信息（时间、地点、提示）跟着按比例走，但封顶 15px，别喧宾夺主
  root.style.setProperty("--mm-text-muted", `${Math.min(15, Math.round(px * 0.82))}px`);
};

export const setFontLevel = (level: number) => {
  const l = clampLevel(level);
  try {
    window.localStorage.setItem(STORAGE_KEY, String(l));
  } catch {
    /* 存不了就只在本次生效 */
  }
  applyFontLevel(l);
};

/** 启动时调用（app.vue） */
export const initFontScale = () => applyFontLevel(getFontLevel());
