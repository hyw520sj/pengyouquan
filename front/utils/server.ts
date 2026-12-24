/**
 * 服务器地址的读写。
 *
 * 单独拆一个文件是为了**断开循环依赖**：
 *   utils/index.ts（useMyFetch）→ utils/conn.ts（上报连接状态）
 *   utils/conn.ts → 需要 getServerBase/setServerBase
 * 如果这两件事都放在 utils/index.ts，就会绕成环，Vite 预打包时容易报
 * "Cannot access before initialization"。
 *
 * 所以：地址读写放这里（不依赖任何东西），
 *       apiUrl/assetUrl 这类"拼地址"的工具继续留在 utils/index.ts。
 */

import {
  DEFAULT_SERVER_BASE,
  MIRROR_PORT,
  LEGACY_MIRROR_PORTS,
  canAutoSwitch,
  isMirrorBase,
} from "~/utils/mirror";

export const SERVER_KEY = "moments_server_base";

/**
 * 补全协议并按需去掉尾部斜杠。
 * 规则：
 *   - 域名    → 默认补 https，端口由用户写法决定（例如 `your-domain.com:8443`）
 *   - 纯 IP / localhost → 默认补 http（内网 IP 没有证书，硬走 https 连不上）
 * 用户显式写了 http:// 或 https:// 就按他写的来。
 */
export const normalizeServer = (raw: string) => {
  let s = (raw || "").trim();
  if (!s) return "";
  if (!/^https?:\/\//i.test(s)) {
    const hostPart = s.split("/")[0].replace(/:\d+$/, "");
    const isIpLike =
      /^\d{1,3}(\.\d{1,3}){3}$/.test(hostPart) ||
      hostPart === "localhost" ||
      hostPart.startsWith("[");
    s = (isIpLike ? "http://" : "https://") + s;
  }
  return s.replace(/\/+$/, "");
};

export const getServerBase = () => {
  if (typeof localStorage === "undefined") return "";
  return localStorage.getItem(SERVER_KEY) || "";
};

export const setServerBase = (raw: string) => {
  const s = normalizeServer(raw);
  if (typeof localStorage !== "undefined") {
    if (s) localStorage.setItem(SERVER_KEY, s);
    else localStorage.removeItem(SERVER_KEY);
  }
  return s;
};

/**
 * App 里从没配过地址时用哪个。
 * 取 front/.env 的 VITE_DEFAULT_SERVER（不配则是 FRP 线路），外网通常能通。
 * ⚠️ 它只是**兜底地址**，不是优先级：真正连的时候按 lineOrder() 的顺序试，
 *    WiFi 下会先试内网直连（见 utils/mirror.ts 的 nearLines）。
 */
export const bootstrapServerBase = () => {
  const cur = getServerBase();
  if (cur) return cur;
  return DEFAULT_SERVER_BASE;
};

/**
 * 首次启动是否已经完成过（决定要不要阻塞探活）。
 * 不看缓存有没有内容——缓存可能是空的但已经正常用过了，
 * 所以用一个独立的标记位。
 */
export const BOOTED_KEY = "moments_booted";

export const isBooted = () => {
  if (typeof localStorage === "undefined") return false;
  return localStorage.getItem(BOOTED_KEY) === "1";
};

export const markBooted = () => {
  if (typeof localStorage === "undefined") return;
  localStorage.setItem(BOOTED_KEY, "1");
};

/**
 * 地址变了就把 booted 清掉：
 * 换了服务器等于换了数据源，必须重新走一次完整连接。
 */
export const resetBooted = () => {
  if (typeof localStorage === "undefined") return;
  localStorage.removeItem(BOOTED_KEY);
};

/**
 * 当前 base 是否属于我们能自动切换 / 兜底的地址。
 * 内网直连（VITE_LOCAL_BASE）也算 ——
 * 否则把服务器地址填成内网 IP 之后，它一挂就再也没有备选线路了。
 */
export const usingMirror = () => canAutoSwitch(getServerBase());

/**
 * 镜像域名纠正端口。
 *
 * 两种情况：
 *  1. 老版本存成 `https://xxx.example.com`（没端口，走 443）——补上当前端口。
 *  2. 老版本存成 `https://xxx.example.com:<旧端口>`（端口在 LEGACY_MIRROR_PORTS 里）
 *     ——迁移到当前端口，否则老用户升级后会一直连一个已经关掉的端口。
 * 只动镜像域名，内网 IP 一个字都不改。
 */
export const ensureMirrorPort = (base: string) => {
  if (!base || !isMirrorBase(base)) return base;
  try {
    const u = new URL(base);
    if (u.port && LEGACY_MIRROR_PORTS.includes(u.port)) {
      u.port = String(MIRROR_PORT);
      return u.toString().replace(/\/+$/, "");
    }
    if (u.port) return base;
    u.port = String(MIRROR_PORT);
    return u.toString().replace(/\/+$/, "");
  } catch {
    return base;
  }
};
