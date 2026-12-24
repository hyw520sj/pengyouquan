/**
 * 连接守护：让 App「进来看得见、后台自己连」。
 *
 * 以前的问题：ServerGate 在启动时**阻塞**探活，两条线路各等 10 秒，
 * 连上才渲染；连不上就整页 reload 重来。
 * 于是每次冷启动都像"重新连接一次"，前台切换、锁屏回来也一样卡。
 *
 * 现在的模型是三条独立的机制，互不干扰：
 *
 *  ① 启动连接（ServerGate）
 *     只有「第一次装 App / 手动改了地址」才阻塞等结果。
 *     之后启动立刻渲染缓存内容，探活在后台偷偷跑，结果只影响状态标记。
 *
 *  ② 后台连接（这里）
 *     触发条件（任一满足就探一次，且有冷却时间防抖）：
 *       - App 回到前台（visibilitychange → visible）
 *       - 路由切换（进入/退出某条朋友圈）
 *       - 心跳：前台每 90 秒一次
 *       - 浏览器 online 事件（系统认为网络恢复了）
 *       - 连续 2 次请求网络层失败
 *     探测只打 /api/sysConfig/get，返回体几十字节，几乎不耗流量。
 *
 *  ③ 自动切换
 *     探测时两条线路**并发**测速，谁快用谁；切换只改 localStorage 里的 base，
 *     **不整页 reload**（reload 才是"每次都重新连接"的元凶）。
 *     切完发 connSwitchEvent，页面自己重新拉数据即可。
 *     两条都挂 → offline，由 ConnBanner 提示用户切 WiFi / 用 4G。
 */

import { ref } from "vue";
import { useEventBus } from "@vueuse/core";
// 注意：这里绝不能 import "~/utils"，否则和 useMyFetch 形成循环依赖。
import { getServerBase, setServerBase } from "~/utils/server";
import {
  MIRROR_PROBE_TIMEOUT,
  canAutoSwitch,
  probeBase,
  resolveMirrorBase,
} from "~/utils/mirror";

export type ConnState = "ok" | "probing" | "degraded" | "offline";

/** 状态变化（ok / degraded / offline），UI 据此显示提示条 */
export const connStateEvent = useEventBus<{ state: ConnState; reason: string }>(
  "conn-state",
);
/** 自动切换到了新地址，页面应重新拉一次数据 */
export const connSwitchEvent = useEventBus<string>("conn-switch");
/** 需要用户动手（切 WiFi / 开 4G）——比 offline 更强调"该你了" */
export const connNeedUserEvent = useEventBus<void>("conn-need-user");

/* ------------------------------------------------------------------
 * 触发阈值（改这里就能调手感，别散落在各处）
 * ------------------------------------------------------------------ */

/** 前台心跳间隔：活着的时候多久摸一次底 */
export const HEARTBEAT_MS = 90_000;
/** 任意两次探测之间的最小间隔，防止来回切页面把探测打成风暴 */
export const PROBE_COOLDOWN_MS = 15_000;
/** 连续几次网络层请求失败就主动探一次 */
export const FAIL_TRIGGER = 2;
/** 连续几次探测全挂才判定 offline（一次失败可能只是抖动） */
export const OFFLINE_AFTER_FAILS = 2;
/** 首次启动的每条线路等待上限 */
export const BOOT_STEP_TIMEOUT = 10_000;

/* ------------------------------------------------------------------
 * 内部状态
 * ------------------------------------------------------------------ */

/**
 * 对外暴露的响应式状态。
 * 用模块级 ref（单例）而不是每个组件各建一个：
 * 连接状态全局只有一份，多个组件监听也不会打架。
 */
export const connState = ref<ConnState>("ok");
/** 最近一次触发探测的原因，排错时看这个就知道是谁在探 */
export const connReason = ref<string>("");

let failRequests = 0;
let failProbes = 0;
let lastProbeAt = 0;
let lastOkAt = 0;
let probing = false;
let started = false;
let heartbeatTimer: any = null;

const now = () => Date.now();

const setState = (next: ConnState, reason: string) => {
  connReason.value = reason;
  if (connState.value === next) return;
  connState.value = next;
  connStateEvent.emit({ state: next, reason });
  if (next === "offline") connNeedUserEvent.emit();
};

export const getConnState = () => connState.value;
export const getConnSnapshot = () => ({
  state: connState.value,
  failRequests,
  failProbes,
  lastProbeAt,
  lastOkAt,
  /** 距上次成功过去多久（ms）；0 表示还没成功过 */
  staleFor: lastOkAt ? now() - lastOkAt : 0,
});

/* ------------------------------------------------------------------
 * 上报：由 useMyFetch 调用
 * ------------------------------------------------------------------ */

/** 任一 API 请求成功 → 连接肯定是好的，直接复位状态 */
export const connReportSuccess = () => {
  failRequests = 0;
  failProbes = 0;
  lastOkAt = now();
  setState("ok", "request-ok");
};

/**
 * 网络层失败（不是业务错误）。
 * 只看"网络层"：断网、DNS 挂了、TLS 挂了、超时。
 * 业务报错（比如"朋友圈不能为空"）绝不能算连接问题。
 */
export const connReportFailure = () => {
  failRequests++;
  if (failRequests < FAIL_TRIGGER) return;

  // 连续失败：状态先降级（UI 不弹东西，只是准备后台探测）
  if (connState.value === "ok") setState("degraded", "request-fail");

  // 立刻探一次，不满足冷却就跳过——失败多了自然会轮到
  void probeNow("fail-trigger", { ignoreCooldown: false });
};

/* ------------------------------------------------------------------
 * 探测与切换
 * ------------------------------------------------------------------ */

/**
 * 探一次当前线路（镜像域名会并发比两条），需要时切换 base。
 * 返回是否至少有一条线路活着。
 */
export const probeNow = async (
  reason: string,
  opts?: { ignoreCooldown?: boolean; timeout?: number },
): Promise<boolean> => {
  const timeout = opts?.timeout ?? MIRROR_PROBE_TIMEOUT;
  const base = getServerBase();

  // 没配地址（浏览器同源访问）/ 自定义内网地址：不参与镜像切换
  const t = now();
  if (!opts?.ignoreCooldown && t - lastProbeAt < PROBE_COOLDOWN_MS) {
    return connState.value === "ok";
  }
  if (probing) return connState.value === "ok";

  probing = true;
  lastProbeAt = t;
  const prevState = connState.value;
  setState("probing", reason);

  try {
    if (!base) {
      // 同源部署：探一下自身，只用于提示，不做切换
      const ok = await probeBase("", timeout).catch(() => false);
      if (ok) {
        lastOkAt = now();
        failProbes = 0;
        setState("ok", reason);
        return true;
      }
      failProbes++;
      setState(failProbes >= OFFLINE_AFTER_FAILS ? "offline" : "degraded", reason);
      return false;
    }

    if (!canAutoSwitch(base)) {
      // 用户手填的其它内网 IP / 第三方地址：只能单点探活，没有备选可切
      const ok = await probeBase(base, timeout).catch(() => false);
      if (ok) {
        lastOkAt = now();
        failProbes = 0;
        setState("ok", reason);
        return true;
      }
      failProbes++;
      setState(failProbes >= OFFLINE_AFTER_FAILS ? "offline" : "degraded", reason);
      return false;
    }

    const r = await resolveMirrorBase(base, timeout);
    if (!r.ok) {
      failProbes++;
      setState(failProbes >= OFFLINE_AFTER_FAILS ? "offline" : "degraded", reason);
      return false;
    }

    failProbes = 0;
    lastOkAt = now();

    if (r.switched) {
      // 只换 base，不 reload。页面收到事件后自己重新拉数据。
      setServerBase(r.base);
      connSwitchEvent.emit(r.base);
    }
    setState("ok", reason);
    return true;
  } catch {
    failProbes++;
    setState(failProbes >= OFFLINE_AFTER_FAILS ? "offline" : "degraded", reason);
    return false;
  } finally {
    probing = false;
    // 探测期间如果被并发调用改了状态，兜一下：探测完不该停在 probing
    if (connState.value === "probing") connState.value = prevState;
  }
};

/** 用户点了「重试」：无视冷却，给足 6 秒 */
export const retryNow = async () => {
  failProbes = 0;
  return probeNow("user-retry", { ignoreCooldown: true, timeout: 6000 });
};

/* ------------------------------------------------------------------
 * 触发源
 * ------------------------------------------------------------------ */

/** 路由切换时调用。真正探不探由冷却决定，频繁切页面不会打爆。 */
export const connOnNavigate = () => {
  if (!started) return;
  void probeNow("route-change");
};

/** App 回到前台 */
const onVisibility = () => {
  if (typeof document === "undefined") return;
  if (document.visibilityState !== "visible") return;
  void probeNow("foreground", { ignoreCooldown: true });
};

/** 系统报告网络恢复 */
const onOnline = () => {
  void probeNow("system-online", { ignoreCooldown: true });
};

const onOffline = () => {
  setState("offline", "system-offline");
};

/**
 * 启动守护。幂等——重复调用不会挂多份监听。
 * 由 plugins/conn.client.ts 在应用启动时调一次。
 */
export const startConnWatch = () => {
  if (started) return;
  if (typeof window === "undefined") return;
  started = true;

  document.addEventListener("visibilitychange", onVisibility);
  window.addEventListener("online", onOnline);
  window.addEventListener("offline", onOffline);

  heartbeatTimer = setInterval(() => {
    // 只在看得见的时候心跳：后台还在跑的话纯属浪费电和流量
    if (typeof document !== "undefined" && document.visibilityState !== "visible") {
      return;
    }
    if (now() - lastProbeAt < HEARTBEAT_MS) return;
    void probeNow("heartbeat");
  }, 30_000);
};

export const stopConnWatch = () => {
  if (!started) return;
  started = false;
  if (typeof document !== "undefined") {
    document.removeEventListener("visibilitychange", onVisibility);
  }
  if (typeof window !== "undefined") {
    window.removeEventListener("online", onOnline);
    window.removeEventListener("offline", onOffline);
  }
  if (heartbeatTimer) {
    clearInterval(heartbeatTimer);
    heartbeatTimer = null;
  }
};
