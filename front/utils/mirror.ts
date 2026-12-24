/**
 * 多线路自动切换（内网直连 → 局域网域名 → IPv6 → FRP）。
 *
 * 四条线路指向**同一个后端**，数据完全一样，只是物理路径不同：
 *
 *   local 内网 IP 直连（明文，不出公网；可选）
 *   lan   局域网域名（需路由器本地 DNS）
 *   v6    公网 IPv6 直连
 *   frp   公网 IPv4 / frp 隧道（兜底）
 *
 * 所有地址都来自**构建期环境变量**（见 front/.env.example），不在源码里写死。
 * 换服务器、换域名、换端口只改 .env 重新构建，不需要改代码。
 *
 * ⚠️ 如果反向代理没有监听 443，地址里必须写端口；否则整条线路从代码层面就连不上。
 *
 * ⚠️ **绝对不要按响应速度选线路。**
 *    早期版本是「几条并发探，谁先回来用谁」，结果：
 *      1. 两条线速度接近时来回跳，每跳一次都要重拉数据，还可能丢登录态；
 *      2. 局域网通常个位数毫秒、IPv6 有几十毫秒 RTT，但探测有抖动，
 *         偶尔 IPv6 先返回就把最快的顶掉了；
 *      3. 不同子域名是不同的 localStorage 域，跳来跳去登录态会乱。
 *    现在的规则是：**优先级是设计出来的，不是测出来的**。
 *      蜂窝 + 有 VPN：local → v6 → frp      （只有挂 VPN 才走内网直连）
 *      蜂窝 + 无 VPN：v6 → frp              （裸 4G 到不了内网 IP，别白等）
 *      WiFi：local → lan → v6 → frp
 *    并发只是为了让「不在家 / 家里没配 DNS」时不必白等超时，
 *    选谁仍然严格按优先级，不看谁快。
 *
 * 【lan 不再无条件排第一顺位】
 *    VPN 跨地区组网时，手机接的是 WiFi，但那张网的路由器
 *    可能**没有配 lan 域名的本地 DNS**，于是 lan 这条永远解析不出来，
 *    却因为"WiFi 下 lan 第一顺位"被无条件先探，每次启动白等一个探测周期。
 *
 *    处理：
 *      1. lan 只跑 1 轮（局域网本来就该个位数毫秒，通不了就是通不了）；
 *      2. WiFi 下 lan 与 v6 并发，但**只给 lan 一个宽限窗口**，
 *         窗口内没结论就先用 v6，不再等 lan 跑满超时；
 *      3. lan 探不通 → 记一笔冷却，冷却期内直接跳过，下次启动零成本。
 *
 * 【local：内网 IP 明文直连，排在 lan 前面】
 *    为什么排在 lan 前面：
 *      1. 家 / VPN 下**根本不经过 DNS**，省掉一次可能"挂着不返回"的解析；
 *      2. 明文 HTTP，省掉一次 TLS 握手，冷启动更快；
 *      3. VPN 跨地区组网是三层路由过来的，直连 IP 天然通。
 *
 *    为什么它只能走 HTTP、不能走 HTTPS：
 *      服务端证书是签给域名的通配符证书，**没有任何 IP SAN**。
 *      裸 IP 走 HTTPS 在 WebView 里是硬错误，连探活都过不去。
 *      所以用「内网明文 + 公网 HTTPS」两条腿。
 *
 * 【配置方式】
 *    复制 front/.env.example 为 front/.env，填入自己的线路地址后重新构建：
 *      VITE_LOCAL_BASE          内网直连（http://192.168.x.x:端口）
 *      VITE_LAN_BASE            WiFi 下走本地 DNS 的线路
 *      VITE_V6_BASE             IPv6 线路
 *      VITE_FRP_BASE            公网 IPv4 / 兜底线路
 *      VITE_DEFAULT_SERVER      首次安装 App 时默认尝试的地址（不配则用 FRP 线路）
 *      VITE_MIRROR_PORT         对外入口端口（老地址自动迁移用，默认取线路 URL 的端口）
 *      VITE_LEGACY_MIRROR_PORTS 已废弃的端口，逗号分隔（可选）
 *
 *    源码里的默认值只是 `example.com` 占位地址；不配置的话 App 仍可手动填服务器地址。
 *    只在「独立部署 / App」场景生效（浏览器同源访问时 base 为空，不做任何切换）。
 */


import { isOnWifi, isOnVpn } from "~/utils/net";

/** 线路标识 */
export type MirrorLine = "local" | "lan" | "v6" | "frp";

/* ------------------------------------------------------------------
 * 构建期配置（front/.env → Vite 注入 import.meta.env）
 * 默认值只为让示例可运行，必须替换成自己的服务器地址。
 * ------------------------------------------------------------------ */
const ENV = ((import.meta as any).env || {}) as Record<string, string | undefined>;

const trimBase = (v: string) => (v || "").trim().replace(/\/+$/, "");

/** 四条线路的地址 */
export const LOCAL_BASE = trimBase(ENV.VITE_LOCAL_BASE || "http://192.168.1.10:8080");
export const LAN_BASE = trimBase(ENV.VITE_LAN_BASE || "https://lan.example.com:8443");
export const IPV6_BASE = trimBase(ENV.VITE_V6_BASE || "https://v6.example.com:8443");
export const IPV4_BASE = trimBase(ENV.VITE_FRP_BASE || "https://frp.example.com:8443");

const parseBase = (base: string) => {
  try {
    const u = new URL(base);
    return {
      host: u.hostname.toLowerCase(),
      port: u.port || (u.protocol === "https:" ? "443" : "80"),
      origin: u.origin,
    };
  } catch {
    return { host: "", port: "", origin: base };
  }
};

const LOCAL_P = parseBase(LOCAL_BASE);
const LAN_P = parseBase(LAN_BASE);
const V6_P = parseBase(IPV6_BASE);
const FRP_P = parseBase(IPV4_BASE);

/** 内网直连主机与端口 */
export const LOCAL_HOST = LOCAL_P.host;
export const LOCAL_PORT = Number(LOCAL_P.port);

/**
 * 对外入口端口（给「旧地址自动迁移」用）。
 * 优先 VITE_MIRROR_PORT；否则取任一条公网 HTTPS 线路的端口；再不行按 443。
 */
export const MIRROR_PORT = Number(
  ENV.VITE_MIRROR_PORT || LAN_P.port || V6_P.port || FRP_P.port || 443
);

/**
 * 已废弃的端口。老版本把带旧端口的地址存在手机里，升级后需要自动迁移。
 * 例：VITE_LEGACY_MIRROR_PORTS=8572
 */
export const LEGACY_MIRROR_PORTS = String(ENV.VITE_LEGACY_MIRROR_PORTS || "")
  .split(",")
  .map(s => s.trim())
  .filter(Boolean);

/** 线路 → 地址。顺序无意义，优先级看 lineOrder() */
const BASE_OF: Record<MirrorLine, string> = {
  local: LOCAL_BASE,
  lan: LAN_BASE,
  v6: IPV6_BASE,
  frp: IPV4_BASE,
};

/** 参与自动切换的镜像域名（顺序无意义，实际顺序由网络类型决定） */
export const MIRROR_HOSTS = [LAN_P.host, V6_P.host, FRP_P.host].filter(Boolean);

/** 默认首选地址（App 里没配过服务器地址时用它） */
export const DEFAULT_SERVER_BASE = trimBase(ENV.VITE_DEFAULT_SERVER || IPV4_BASE);

/**
 * 单次探测超时（毫秒）。
 *
 * v6 从 1200 提到 1800：移动网络首次访问要走 DNS(AAAA) → TCP → TLS 1.3，
 * 跨运营商再叠加一段 RTT，1.2 秒经常不够，表现为「4G 下永远探不到 IPv6」。
 * frp 同理（多一跳隧道），但它是兜底，别给太久。
 * local 是明文、理论更快，但 ZeroTier 跨地区可能几十毫秒 RTT，给 800 留余量；
 * lan 保持 600（局域网本来就该个位数毫秒）。
 */
export const PROBE_TIMEOUT: Record<MirrorLine, number> = {
  local: 800,
  lan: 600,
  v6: 1800,
  frp: 1600,
};

/** 每条线路最多试几轮。一次失败九成是「网络刚切换、DNS 还没好」，不能一次就判死。 */
export const PROBE_ROUNDS = 2;

/**
 * 单条线路各自的探测轮数。
 *
 * local / lan 只跑 1 轮：内网正常是个位数毫秒，真不通时跑第 2 轮纯粹多等
 * 一个超时 + 一次退避。ZT / 路由器没配本地 DNS 的环境里 lan 永远解析不出来，
 * 这 1 秒就是用户感受到的「WiFi 下反而更慢」。
 */
export const PROBE_ROUNDS_OF: Record<MirrorLine, number> = {
  local: 1,
  lan: 1,
  v6: 2,
  frp: 2,
};

/**
 * 留给「近端线路」（local → lan）的宽限窗口（毫秒）。
 *
 * 真局域网 3~10ms 就回来了，450ms 足够宽；超过这个窗口还没有结论
 * （典型是 DNS 解析挂住，或 ZT 没通时连不通的 IP 一直在等 SYN），
 * 就不再等它，直接用已经在并发探测的 v6。
 */
export const NEAR_GRACE_MS = 450;

/** 兼容旧名（v49 只有 lan 一条近端线路） */
export const LAN_GRACE_MS = NEAR_GRACE_MS;

/** 近端线路被判不通之后的冷却时长：这段时间内直接跳过它 */
export const NEAR_COOLDOWN_MS = 5 * 60 * 1000;

/** 兼容旧名 */
export const LAN_COOLDOWN_MS = NEAR_COOLDOWN_MS;

/**
 * 每条线路的失败冷却 key。
 *
 * 分开存是为了互不牵连：出门在外 local 不通，不该顺带把 lan 也判死；
 * 反过来 lan 的 DNS 没配也不该影响 local 的直连。
 */
const FAIL_UNTIL_KEY: Record<MirrorLine, string> = {
  local: "mm-local-fail-until",
  lan: "mm-lan-fail-until",
  v6: "mm-v6-fail-until",
  frp: "mm-frp-fail-until",
};

const readStore = (k: string) => {
  try {
    return typeof localStorage !== "undefined" ? localStorage.getItem(k) : null;
  } catch {
    return null;
  }
};

const writeStore = (k: string, v: string) => {
  try {
    if (typeof localStorage !== "undefined") localStorage.setItem(k, v);
  } catch {
    /* 隐私模式写不进去：最坏就是每次都探一遍，不影响正确性 */
  }
};

/** 这条线路是否处于「最近被证实连不上」的冷却期 */
export const isLineCoolingDown = (line: MirrorLine) => {
  const until = Number(readStore(FAIL_UNTIL_KEY[line]) || 0) || 0;
  return until > Date.now();
};

/** 标记某条线路不通，进入冷却 */
export const markLineUnreachable = (line: MirrorLine) => {
  writeStore(FAIL_UNTIL_KEY[line], String(Date.now() + NEAR_COOLDOWN_MS));
};

/** 某条线路通了，立刻解除它的冷却（回家 WiFi 要能马上切回内网） */
export const markLineReachable = (line: MirrorLine) => {
  try {
    if (typeof localStorage !== "undefined") {
      localStorage.removeItem(FAIL_UNTIL_KEY[line]);
    }
  } catch {
    /* ignore */
  }
};

/** 兼容旧名：只看 lan */
export const isLanCoolingDown = () => isLineCoolingDown("lan");
export const markLanUnreachable = () => markLineUnreachable("lan");
export const markLanReachable = () => markLineReachable("lan");

/** 轮与轮之间的退避。0 延迟连打两次，第二次大概率还是同一个瞬时故障。 */
export const PROBE_RETRY_DELAY = 400;

/** 兼容旧名（历史上外部按这个名字取过默认超时） */
export const MIRROR_PROBE_TIMEOUT = PROBE_TIMEOUT.v6;

const hostOf = (base: string) => {
  try {
    return new URL(base).hostname.toLowerCase();
  } catch {
    return "";
  }
};

/**
 * base 是不是「内网直连」那条（裸 IP + 明文端口）。
 *
 * 容忍少写协议、带尾斜杠：`192.168.1.10:8080`、`http://192.168.1.10:8080/`
 * 都算同一条线路。端口必须一致 —— 否则那是用户自己填的别的服务，不该被我们接管。
 */
export const isLocalBase = (base: string) => {
  if (!base || !LOCAL_HOST) return false;
  try {
    const s = /^https?:\/\//i.test(base) ? base : `http://${base}`;
    const u = new URL(s);
    return u.hostname === LOCAL_HOST && (u.port || "80") === String(LOCAL_PORT);
  } catch {
    return false;
  }
};

/** base 是不是我们认识的镜像域名（内网 IP、localhost 一律不算） */
export const isMirrorBase = (base: string) => {
  if (!base) return false;
  return MIRROR_HOSTS.includes(hostOf(base));
};

/**
 * base 是否属于「可以由我们自动切换 / 兜底」的地址。
 *
 * 域名和 local 的 IP 都算 —— 否则用户把服务器地址填成
 * `http://192.168.1.10:8080` 之后，一旦这条不通就再也切不到 v6/frp 了。
 * 用户自己填的其它内网 IP / 第三方地址仍然不接管（没有备选可切）。
 */
export const canAutoSwitch = (base: string) =>
  isMirrorBase(base) || isLocalBase(base);

/** base 属于哪条线路，不认识返回 null */
export const lineOf = (base: string): MirrorLine | null => {
  if (isLocalBase(base)) return "local";
  const h = hostOf(base);
  if (h && h === LAN_P.host) return "lan";
  if (h && h === V6_P.host) return "v6";
  if (h && h === FRP_P.host) return "frp";
  return null;
};

/**
 * 是否在移动数据网络上。
 *
 * ⚠️ v43 修的关键 bug：以前读 `navigator.connection.type`。
 * 但 **Android WebView 里 `connection.type` 基本是 undefined**
 * （Chromium 只实现了 effectiveType / downlink / rtt / saveData），
 * 于是这个函数永远返回 false → 移动数据下也被当成 WiFi →
 * 候选顺序变成内网优先，先白等一次局域网探测，
 * 用户看到的观感就是「明明在 4G，一打开就挂在 FRP 上」。
 *
 * 现在直接复用 utils/net 的 isOnWifi()：它优先走原生桥
 * MomentNative.isWifi()（ConnectivityManager，最准），
 * 拿不到才退到 Network Information API，再拿不到按 WiFi 处理。
 */
export const isCellularNetwork = () => !isOnWifi();

/**
 * 「近端」线路：同一块内网的不同入口，按偏好排序。
 *
 *   local  内网 IP 直连（明文，v51）。
 *          蜂窝下**只在挂着 VPN 时**才参与 —— 见下面的 v65 说明。
 *   lan    局域网域名。只有 WiFi 下才有意义（它靠路由器的本地 DNS 解析）。
 *
 * 冷却中的线路直接摘掉，别让每次冷启动都白等它。
 *
 * 【v65：蜂窝下区分有没有 VPN】
 *    v51 把 local 无条件排在蜂窝第一顺位，理由是 ZeroTier 开着时 4G 也能
 *    走到内网 IP。但绝大多数情况下用户是**裸 4G/5G**，
 *    那个地址根本路由不到，于是每次冷启动都要白等一个探测周期
 *    （450ms 宽限窗口，或 800ms 超时），表现为「启动慢半拍、
 *    优先选的不是 IPv6」。
 *
 *    现在的规则：
 *      蜂窝 + 有 VPN  → local 第一（ZT 场景，内网直连照样最快）
 *      蜂窝 + 无 VPN  → 跳过 local，直接 v6
 *      WiFi           → 不变（local → lan）
 *
 *    VPN 判定走原生桥 MomentNative.hasVpn()（TRANSPORT_VPN），
 *    拿不到就当作没有 VPN。
 */
export const nearLines = (): MirrorLine[] => {
  const out: MirrorLine[] = [];
  const cellular = isCellularNetwork();
  // 裸蜂窝（没挂 VPN）到不了内网 IP，别浪费一次探测
  const localUsable = !cellular || isOnVpn();
  if (localUsable && !isLineCoolingDown("local")) out.push("local");
  if (!cellular && !isLineCoolingDown("lan")) out.push("lan");
  return out;
};

/**
 * 按当前网络类型给出**严格优先级**。
 *   蜂窝 + 有 VPN：local → v6 → frp
 *   蜂窝 + 无 VPN：v6 → frp
 *   WiFi：local → lan → v6 → frp
 */
export const lineOrder = (): MirrorLine[] => [...nearLines(), "v6", "frp"];

/**
 * 启动探活时该不该跳过某个候选地址。
 *
 * 只针对近端线路（local / lan）：它们在冷却期内就跳过，别让首次连接白等。
 * v6 / frp 永远不跳；用户手填的其它内网 IP 也不在此列 —— 那是唯一地址，跳了就彻底连不上。
 */
export const shouldSkipCandidate = (base: string) => {
  const line = lineOf(base);
  if (line !== "local" && line !== "lan") return false;
  return isLineCoolingDown(line);
};

/** 某条线路的地址 */
export const baseOfLine = (line: MirrorLine) => BASE_OF[line];

/** 当前网络类型下的候选地址，按优先级排列 */
export const mirrorCandidates = (): string[] => lineOrder().map(l => BASE_OF[l]);

/** 按当前网络类型给出首选顺序（保留旧接口名） */
export const preferredMirrorBases = () => mirrorCandidates();

/**
 * 给出 current 之外的下一优先线路，用于请求失败时兜底重试。
 * 已经是最后一条（frp）时返回空串。
 */
export const altMirrorBase = (current: string) => {
  const cur = lineOf(current);
  if (!cur) return "";
  const order = lineOrder();
  const idx = order.indexOf(cur);
  const next = order[idx + 1];
  return next ? BASE_OF[next] : "";
};

/**
 * 对某个 base 做一次轻量探活。
 * 只打 /api/sysConfig/get（后端鉴权白名单里，不需要 token），
 * 拿到 code=0 就算通。
 */
export const probeBase = async (
  base: string,
  timeout = MIRROR_PROBE_TIMEOUT,
) => {
  const ctrl = new AbortController();
  const timer = setTimeout(() => ctrl.abort(), timeout);
  try {
    const res = await fetch(`${base}/api/sysConfig/get`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: "{}",
      signal: ctrl.signal,
      // 探活绝对不能吃浏览器缓存：缓存命中的"通"是假通
      cache: "no-store",
    });
    if (!res.ok) return false;
    const json = await res.json();
    return !!json && json.code === 0;
  } catch {
    return false;
  } finally {
    clearTimeout(timer);
  }
};

/**
 * 探测并返回耗时（毫秒）。失败的返回 -1。
 */
export const probeBaseTimed = async (
  base: string,
  timeout = MIRROR_PROBE_TIMEOUT,
): Promise<number> => {
  const started =
    typeof performance !== "undefined" ? performance.now() : Date.now();
  const ok = await probeBase(base, timeout);
  const elapsed =
    (typeof performance !== "undefined" ? performance.now() : Date.now()) -
    started;
  return ok ? Math.round(elapsed) : -1;
};

/** 探一条线路一趟（单轮） */
const probeOnce = async (line: MirrorLine, timeout: number) =>
  probeBaseTimed(BASE_OF[line], timeout);

/**
 * 单条线路：跑满该线路的轮数，任一轮成功就返回耗时，全败返回 -1。
 *
 * 为什么要多轮：手刚连上 WiFi、刚切到数据、运营商刚下发 IPv6 的瞬间，
 * 第一次请求失败是常态。一次就判死会出现「明明有网却说连不上」。
 * 但近端线路只跑 1 轮（见 PROBE_ROUNDS_OF），内网不需要给第二次机会。
 */
export const probeLineTimed = async (
  line: MirrorLine,
  timeout = PROBE_TIMEOUT[line],
): Promise<number> => {
  const rounds = PROBE_ROUNDS_OF[line] || PROBE_ROUNDS;
  for (let round = 0; round < rounds; round++) {
    if (round > 0) {
      await new Promise(r => setTimeout(r, PROBE_RETRY_DELAY));
    }
    const ms = await probeOnce(line, timeout);
    if (ms >= 0) return ms;
  }
  return -1;
};

/** 宽限窗口到期的哨兵值（用 Symbol 是为了和「线路名 / null」在类型上彻底分开） */
const GRACE_EXPIRED = Symbol("grace-expired");

/**
 * 按优先级选一条能用的线路。
 *
 * 规则：
 *  1. 近端线路（local → lan）与 v6 **并发启动**，但只给近端一个
 *     NEAR_GRACE_MS 的宽限窗口 ——
 *       · 窗口内 local 通了就用 local（哪怕 v6 更快）；
 *       · local 明确失败（秒回 NXDOMAIN / 连接被拒）就立刻看 lan；
 *       · 窗口到期还没结论，先看 v6，不再等它跑满超时。
 *  2. 近端全失败 → v6 → frp 串行。
 *  3. v6 也不通，才回头认近端线路的最终结果（也许只是连接慢了）。
 *  4. 全都不通 → ok=false，交给上层弹「关掉 App 重开 / 切换网络再试」。
 *
 * v49 之前是「lan 一命中就返回，但 lan 没命中必须等它自己超时」，
 * 在 ZT 那种"WiFi 上但 lan 解析不出来"的环境里，这个等待就是全部延迟来源。
 *
 * @param timeout 外部想放宽时传（比如用户手动点重试给 6 秒）；不传就按线路各自的常量。
 */
export const resolveMirrorBase = async (
  current: string,
  timeout?: number,
): Promise<{
  base: string;
  switched: boolean;
  ok: boolean;
  ms: Record<string, number>;
}> => {
  // 不是我们能接管的地址 → 不切换（用户手填的第三方地址没有备选可切）
  if (!canAutoSwitch(current)) {
    return { base: current, switched: false, ok: false, ms: {} };
  }

  const ms: Record<string, number> = {};
  const relaxed = typeof timeout === "number" && timeout > 0 ? timeout : 0;
  const near = nearLines();

  const probeRoundTrip = async (line: MirrorLine) => {
    const rounds = PROBE_ROUNDS_OF[line] || PROBE_ROUNDS;
    for (let round = 0; round < rounds; round++) {
      if (round > 0) await new Promise(r => setTimeout(r, PROBE_RETRY_DELAY));
      const t = await probeOnce(line, relaxed || PROBE_TIMEOUT[line]);
      if (t >= 0) return t;
    }
    return -1;
  };

  const pick = (line: MirrorLine) => ({
    base: BASE_OF[line],
    switched: BASE_OF[line] !== current,
    ok: true,
    ms,
  });

  /** 依次探给定的线路，谁先通用谁 */
  const probeSeries = async (lines: MirrorLine[]) => {
    for (const line of lines) {
      const t = await probeRoundTrip(line);
      ms[BASE_OF[line]] = t;
      if (t >= 0) {
        markLineReachable(line);
        return pick(line);
      }
      markLineUnreachable(line);
    }
    return { base: current, switched: false, ok: false, ms };
  };

  /**
   * 依次探近端线路（local → lan），返回第一条通的线路；全不通返回 null。
   * 每条都顺手记冷却状态，供下次启动直接跳过。
   */
  const probeNear = async (): Promise<MirrorLine | null> => {
    for (const line of near) {
      // 探的过程中冷却状态可能被并发改掉，这里再确认一次
      if (isLineCoolingDown(line)) continue;
      const t = await probeRoundTrip(line);
      ms[BASE_OF[line]] = t;
      if (t >= 0) {
        markLineReachable(line);
        return line;
      }
      markLineUnreachable(line);
    }
    return null;
  };

  // 近端线路全在冷却期：没有可并发的东西，直接 v6 → frp
  if (!near.length) {
    return probeSeries(["v6", "frp"]);
  }

  const nearP = probeNear();
  const v6P = probeRoundTrip("v6");

  const raced = await Promise.race([
    nearP,
    new Promise<typeof GRACE_EXPIRED>(resolve =>
      setTimeout(() => resolve(GRACE_EXPIRED), NEAR_GRACE_MS),
    ),
  ]);

  if (raced !== GRACE_EXPIRED) {
    if (raced) {
      // 近端通了：就是它了。v6 的探测让它在后台跑完，只用于诊断。
      void v6P
        .then(t => {
          ms[BASE_OF.v6] = t;
        })
        .catch(() => {
          /* 后台诊断失败无所谓 */
        });
      return pick(raced);
    }
    // 近端明确全败（多半是秒回 NXDOMAIN / 连接被拒）：改看 v6
    const v6Ms = await v6P;
    ms[BASE_OF.v6] = v6Ms;
    if (v6Ms >= 0) {
      markLineReachable("v6");
      return pick("v6");
    }
    markLineUnreachable("v6");
    const frpMs = await probeRoundTrip("frp");
    ms[BASE_OF.frp] = frpMs;
    if (frpMs >= 0) {
      markLineReachable("frp");
      return pick("frp");
    }
    markLineUnreachable("frp");
    return { base: current, switched: false, ok: false, ms };
  }

  /*
   * 宽限窗口到期，近端还没有结论 —— 这就是 ZT 没通 / 路由器没配 DNS 的场景：
   * 解析或 SYN 挂着不返回。此时**不再等它**，先看已经并发的 v6。
   */
  void nearP.catch(() => {
    /* 后台结果只用于诊断，失败无所谓 */
  });

  const v6Ms = await v6P;
  ms[BASE_OF.v6] = v6Ms;
  if (v6Ms >= 0) {
    markLineReachable("v6");
    return pick("v6");
  }
  markLineUnreachable("v6");

  // v6 也不通，才回头认近端的最终结果（也许只是连接慢了点）
  const lateNear = await nearP;
  if (lateNear) return pick(lateNear);

  const frpMs = await probeRoundTrip("frp");
  ms[BASE_OF.frp] = frpMs;
  if (frpMs >= 0) {
    markLineReachable("frp");
    return pick("frp");
  }
  markLineUnreachable("frp");

  return { base: current, switched: false, ok: false, ms };
};
