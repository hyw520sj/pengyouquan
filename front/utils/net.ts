/**
 * 当前网络是不是「不计流量的网络」（WiFi / 以太网）。
 *
 * 用途：本地视频、在线视频默认只在 WiFi 下自动预加载；
 * 移动网络下要用户主动点一下才开始拉流，省得刷朋友圈顺手烧掉几百兆。
 *
 * 判断顺序（越靠前越准）：
 *   1. App 里原生桥 MomentNative.isWifi()（ConnectivityManager，最准）；
 *   2. Network Information API 的 connection.type（Chrome/Android 部分支持）；
 *   3. connection.effectiveType：3g/2g/slow-2g 一定是移动网络；
 *   4. 都没有 → 当作 WiFi（在电脑浏览器、或信息拿不到时不要卡住正常使用）。
 *
 * 注意：「拿不到就当 WiFi」是有意的。宁可多加载一个视频，
 * 也不要让人在 WiFi 下看什么都得点一下。
 */

type NativeNetBridge = { isWifi?: () => boolean; hasVpn?: () => boolean };

export const isNativeNetAvailable = () =>
  typeof window !== "undefined" && !!((window as any).MomentNative as NativeNetBridge)?.isWifi;

/**
 * 当前网络里有没有 VPN 隧道（ZeroTier / WireGuard / Tailscale）。
 *
 * 只认原生桥的明确回答，拿不到就返回 false。这个默认值是刻意选的，
 * 理由见 MainActivity.hasVpn() 的注释：误报 false 只是让 ZeroTier 用户
 * 从「内网直连」降级到 IPv6，仍然能正常用；误报 true 会让裸 4G 用户
 * 每次冷启动都白等一个 local 探测超时。
 */
export const isOnVpn = (): boolean => {
  if (typeof window === "undefined") return false;
  try {
    const bridge = (window as any).MomentNative as NativeNetBridge | undefined;
    if (bridge?.hasVpn) return !!bridge.hasVpn();
  } catch {
    /* 桥坏了就当没有 VPN */
  }
  return false;
};

const readConnection = (): any => {
  if (typeof navigator === "undefined") return null;
  const n: any = navigator;
  return n.connection || n.mozConnection || n.webkitConnection || null;
};

export const isOnWifi = (): boolean => {
  if (typeof window === "undefined") return true;

  // ① 原生桥
  try {
    const bridge = (window as any).MomentNative as NativeNetBridge | undefined;
    if (bridge?.isWifi) return !!bridge.isWifi();
  } catch {
    /* 桥坏了就走后面的判断 */
  }

  // ② 省流量模式：用户明确表态了，按移动网络对待
  const conn = readConnection();
  if (!conn) return true;
  if (conn.saveData) return false;

  const type = String(conn.type || "").toLowerCase();
  if (type) {
    if (type === "wifi" || type === "ethernet" || type === "bluetooth") return true;
    if (["cellular", "4g", "3g", "2g", "slow-2g", "wimax"].includes(type)) return false;
  }

  // ③ 有效连接类型：4g 既可能是 WiFi 也可能是 4G，只有更差的才敢断定
  const et = String(conn.effectiveType || "").toLowerCase();
  if (et === "slow-2g" || et === "2g" || et === "3g") return false;

  // ④ 不知道就当 WiFi
  return true;
};

/** 视频元素该用的 preload 值：WiFi 下取元数据，移动网络下什么都不拉 */
export const videoPreloadAttr = (): "metadata" | "none" => (isOnWifi() ? "metadata" : "none");

/**
 * 严格版判断：只有原生桥**明确回答**「是 WiFi」才返回 true。
 *
 * 和 isOnWifi() 的区别在「拿不到信息时」：
 *   · isOnWifi()  → 当作 WiFi（不能让用户点什么都得点一下）；
 *   · isDefinitelyWifi() → 当作「不是 WiFi」，**不做**任何会自动下载大文件的事。
 *
 * 用于后台任务：视频抓帧补封面（一份视频几十 MB，判断错了就是替用户烧流量）。
 * 宁可少补几个封面，也不能在 4G 上偷偷下视频。
 */
export const isDefinitelyWifi = (): boolean => {
  if (typeof window === "undefined") return false;
  try {
    const bridge = (window as any).MomentNative as NativeNetBridge | undefined;
    if (bridge?.isWifi) return !!bridge.isWifi();
  } catch {
    return false;
  }
  return false;
};
