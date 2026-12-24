<template>
  <!--
    App 启动的连接门。
    规则（v18）：
      · 第一次装 App（没 booted 标记，也没有服务器地址）→ 阻塞，转圈等探活结果。
      · 之后每次启动 → **立刻放行**，用缓存先把界面铺出来，
        探活在后台跑，连不上也不拦人，只在顶部挂个提示条。
    以前是每次启动都阻塞 20 秒，这就是"每次进 App 都像重新连接"的原因。
  -->
  <template v-if="ready">
    <slot />
  </template>

  <div v-else class="gate">
    <div class="gate-card">
      <div class="gate-logo">
        <UIcon name="i-carbon-camera" class="w-9 h-9" />
      </div>

      <!-- 首次连接：正在探测 -->
      <template v-if="probing">
        <div class="gate-spinner" aria-hidden="true"></div>
        <h1 class="gate-title">正在连接…</h1>
        <p class="gate-sub">{{ stage }}</p>
        <p class="gate-target">{{ probingTarget }}</p>
        <p class="gate-note">
          只有第一次需要等：会按「内网直连 → 局域网 → IPv6 → FRP」依次尝试，<br />
          在家 / 开着 ZeroTier 时第一条就通了，全部失败才让你手动填地址。
        </p>
      </template>

      <!-- 手动填地址（首次 / 主动改） -->
      <template v-else>
        <h1 class="gate-title">{{ error ? "连不上服务器" : "连接到你的朋友圈" }}</h1>
        <p class="gate-sub">
          {{ error ? "地址可能失效了，改一下再试" : "首次使用，请填写朋友圈服务器的地址" }}
        </p>

        <input
          v-model="input"
          class="gate-input"
          type="url"
          inputmode="url"
          autocapitalize="off"
          autocorrect="off"
          spellcheck="false"
          :placeholder="defaultPlaceholder"
          @keyup.enter="connect"
        />

        <p class="gate-hint">
          外网填服务器地址 <code>{{ defaultPlaceholder }}</code>（域名自动走 HTTPS，<strong>端口按实际入口填写</strong>）<br />
          <template v-if="localHint">
            在家连自己的 WiFi / 开着 VPN 时，会自动优先直连
            <code>{{ localHint }}</code>，不用手填<br />
          </template>
          <template v-if="lanHint">
            其次是 <code>{{ lanHint }}</code>（要路由器配本地 DNS）<template v-if="v6Hint">，
            再来 <code>{{ v6Hint }}</code>（IPv6）</template><br />
          </template>
          其它内网地址填 <code>192.168.x.x:端口</code>（走 HTTP）。协议可以不写。
        </p>

        <button class="gate-btn" :disabled="busy" @click="connect">
          {{ busy ? "连接中…" : "连接" }}
        </button>

        <!-- 两条都不通时补一句可执行的动作，别只说"失败" -->
        <p v-if="error" class="gate-error">
          {{ error }}
        </p>
        <p v-if="error" class="gate-tip">
          再试之前：关掉 App 重新打开，或者先切到另一张网（WiFi ↔ 移动数据）再点连接。
        </p>
      </template>
    </div>
  </div>
</template>

<script setup lang="ts">
import { getServerBase, normalizeServer } from "~/utils";
import {
  bootstrapServerBase,
  ensureMirrorPort,
  isBooted,
  markBooted,
  resetBooted,
  setServerBase,
} from "~/utils/server";
import {
  PROBE_RETRY_DELAY,
  PROBE_ROUNDS,
  PROBE_ROUNDS_OF,
  PROBE_TIMEOUT,
  canAutoSwitch,
  lineOf,
  mirrorCandidates,
  shouldSkipCandidate,
} from "~/utils/mirror";

/** 去重：当前地址可能已经在候选列表里 */
const uniqueBases = (list: string[]) => {
  const out: string[] = [];
  for (const b of list) {
    if (b && !out.includes(b)) out.push(b);
  }
  return out;
};
import { BOOT_STEP_TIMEOUT, probeNow, startConnWatch } from "~/utils/conn";
import { initCache } from "~/utils/cache";
import {
  DEFAULT_SERVER_BASE,
  IPV6_BASE,
  LAN_BASE,
  LOCAL_BASE,
  isLocalBase,
  isCellularNetwork,
  mirrorCandidates,
} from "~/utils/mirror";
import { isOnVpn } from "~/utils/net";

const isNative =
  typeof window !== "undefined" &&
  !!(window as any).Capacitor?.isNativePlatform?.();

/* 引导页里展示的地址全部来自构建期配置（front/.env），不再写死。 */
const stripScheme = (b: string) => (b || "").replace(/^https?:\/\//i, "");
const defaultPlaceholder = computed(
  () => stripScheme(DEFAULT_SERVER_BASE) || "your-domain.com:8443"
);
const localHint = computed(() => stripScheme(LOCAL_BASE));
const lanHint = computed(() => stripScheme(LAN_BASE));
const v6Hint = computed(() => stripScheme(IPV6_BASE));

// 保留完整地址（含协议），否则用户改完再保存时协议会被重新推断，
// https + IP 这种组合就会被错判成 http
const input = ref(getServerBase());
const busy = ref(false);
const error = ref("");
const probing = ref(false);
const probingTarget = ref("");
// 给用户看的进度文案：正在连哪条、为什么在等
const stage = ref("");
// 浏览器同源访问首帧直接放行，避免闪一下引导页；App 内先拦住，等探活结果
const ready = ref(!isNative);

/**
 * 单次探活，只返回成/败。
 * 走 /api/sysConfig/get：免 token、返回体极小，测出来基本就是纯网络往返。
 * 用 AbortController 而不是 AbortSignal.timeout，兼容旧版 Android WebView。
 */
const probeOnce = async (base: string, timeoutMs = BOOT_STEP_TIMEOUT) => {
  const ctrl = new AbortController();
  const timer = setTimeout(() => ctrl.abort(), timeoutMs);
  try {
    const res = await fetch(`${base}/api/sysConfig/get`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: "{}",
      signal: ctrl.signal,
      cache: "no-store",
    });
    const json = await res.json();
    return !!json && json.code === 0;
  } catch {
    return false;
  } finally {
    clearTimeout(timer);
  }
};

/**
 * 单条线路的探测（v49：轮数按线路取）。
 *
 * 为什么必须多轮：手刚连上 WiFi、刚切到数据、运营商刚下发 IPv6 的那几秒，
 * 第一次请求失败是常态（DNS 还没起来、路由还没收敛）。
 * 只探一次就判死，用户会看到「明明有网却说连不上」。
 * 两轮之间退避 PROBE_RETRY_DELAY，0 延迟连打两次大概率还是同一个瞬时故障。
 *
 * 但 lan 只跑 1 轮：局域网真通就是几毫秒，不通时再给一次机会只是多等 1 秒。
 *
 * 超时按线路给：lan 600 / v6 1800 / frp 1600，
 * 三条全挂最坏 ≈ 8 秒，正好卡在「8 秒内必须有反馈」以内。
 */
const probeTwice = async (target: string, timeoutMs: number) => {
  const line = lineOf(target);
  const rounds = (line && PROBE_ROUNDS_OF[line]) || PROBE_ROUNDS;
  for (let round = 0; round < rounds; round++) {
    if (round > 0) await new Promise((r) => setTimeout(r, PROBE_RETRY_DELAY));
    if (await probeOnce(target, timeoutMs)) return true;
  }
  return false;
};

const timeoutOf = (target: string) => {
  const line = lineOf(target);
  return line ? PROBE_TIMEOUT[line] : BOOT_STEP_TIMEOUT;
};

onMounted(async () => {
  // 浏览器同源访问：直接放行，和以前表现一致
  if (!isNative) {
    ready.value = true;
    void initCache();
    startConnWatch();
    return;
  }

  // 清一遍超限缓存（1GB 上限），不阻塞渲染
  void initCache();

  // saved 为空 = 用户从没配过地址，此时的 base 只是兜底的 frp 地址。
  // 不能因为「它就是当前地址」而把它排到第一顺位 ——
  // v51：第一次启动也必须先试内网直连，否则在家装完 App 第一次要白等两轮外网探测。
  const saved = getServerBase();
  let base = saved || bootstrapServerBase();

  // ---------- 情况 A：不是第一次，直接放行 ----------
  // 这是"不再每次都重新连接"的关键分支：
  // 不探活、不转圈、不 reload，先把缓存内容画出来，探活交给后台。
  if (base && isBooted()) {
    // 地址可能是老版本留下的（没带端口或还带着已废弃的旧端口），就地纠正一次，避免一直连不上
    const fixed = ensureMirrorPort(normalizeServer(base));
    if (fixed !== base) {
      base = fixed;
      setServerBase(base);
    }

    /*
     * v65：上一轮存的是内网直连（local），但现在是**没挂 VPN 的蜂窝网络**。
     *
     * 那个地址必然不通 —— 以前要等界面先打一轮 HTTP、失败之后后台探活
     * 才切到 v6，用户看到的就是「移动网络下启动慢、而且优先选的不是 IPv6」。
     * 与其白等，不如当场换成按优先级算出来的第一条（裸 4G 下就是 v6），
     * 再由后面的 probeNow 在后台复核。
     *
     * 只改这一个方向：WiFi 下不动，挂着 ZeroTier 也不动，那边 local 仍是首选。
     */
    if (isLocalBase(base) && isCellularNetwork() && !isOnVpn()) {
      const next = mirrorCandidates()[0];
      if (next && next !== base) {
        base = next;
        setServerBase(base);
      }
    }

    ready.value = true;
    startConnWatch();
    // 后台静默探一次，连不上会自动切线路，UI 只靠 ConnBanner 提示
    void probeNow("app-boot", { ignoreCooldown: true });
    return;
  }

  // ---------- 情况 B：第一次（或手动改过地址）→ 阻塞探活 ----------
  if (!base) {
    // 连地址都没有：停在引导页让人填
    input.value = "";
    return;
  }

  input.value = base;
  probing.value = true;
  error.value = "";

  // 老地址没带端口的话这里也纠正一次，否则首次连接必然失败
  base = ensureMirrorPort(normalizeServer(base));
  setServerBase(base);

  // 按「内网直连 → 局域网 → IPv6 → FRP」的优先级依次试。
  // 首次启动要能看见进度，所以是串行；但每条线路内部要跑满各自的轮数，
  // 不能一次失败就换下一条。
  //
  // v49：lan 刚被证实不通（ZT / 路由器没配本地 DNS）时直接跳过它，
  //      否则每次冷启动都要先白等一轮 lan 探测才轮到 v6。
  // v51：内网直连（local）同理，并且它排在 lan 前面。
  const all = canAutoSwitch(base)
    ? saved
      ? uniqueBases([base, ...mirrorCandidates()])
      : mirrorCandidates()
    : [base];
  const filtered = all.filter((b) => !shouldSkipCandidate(b));
  const candidates = filtered.length ? filtered : all;

  for (let i = 0; i < candidates.length; i++) {
    const target = candidates[i];
    probingTarget.value = target;
    stage.value =
      i === 0
        ? "正在连接当前线路…"
        : `当前线路没有响应，正在尝试第 ${i + 1} 条线路…`;

    const ok = await probeTwice(target, timeoutOf(target));
    if (!ok) continue;

    setServerBase(target);
    input.value = target;
    probing.value = false;
    ready.value = true;
    markBooted();
    startConnWatch();
    return;
  }

  // 每条线路都跑满两轮仍然不通：这才是真的没网/线路全挂，交给用户处理
  probing.value = false;
  error.value = `全部 ${candidates.length} 条线路都没有响应（每条都试满了各自的重试次数）`;
});

const connect = async () => {
  const raw = input.value.trim();
  if (!raw) {
    error.value = "请填写服务器地址";
    return;
  }
  error.value = "";
  busy.value = true;

  const prev = getServerBase();
  const base = normalizeServer(raw);

  // 手填的地址可能是镜像域名，也可能是内网 IP，统一给 10 秒
  const ok = await probeOnce(base, BOOT_STEP_TIMEOUT);
  if (ok) {
    setServerBase(base);
    markBooted();
    // 换服务器 = 换数据源，缓存必然对不上，清掉重新来。
    // 注意这里必须整页重载：不同服务器的 localStorage / IndexedDB 语义不同，
    // 只改 base 会让内存态和磁盘缓存互相矛盾。
    try {
      const { cacheClear } = await import("~/utils/cache");
      await cacheClear();
    } catch {
      /* 清不掉也要继续 */
    }
    window.location.reload();
    return;
  }

  setServerBase(prev);
  resetBooted();
  error.value = `连接失败：${base} 10 秒内没有响应，检查一下地址、端口和网络`;
  busy.value = false;
};
</script>

<style scoped>
.gate {
  position: fixed;
  inset: 0;
  display: flex;
  align-items: center;
  justify-content: center;
  padding: 24px;
  background: linear-gradient(160deg, #f7fbf1 0%, #eef6e3 45%, #e3f0d3 100%);
  z-index: 9999;
}

.gate-card {
  width: 100%;
  max-width: 360px;
  background: #fff;
  border-radius: 20px;
  padding: 28px 22px 24px;
  box-shadow: 0 18px 48px rgba(90, 130, 40, 0.16);
  text-align: center;
}

.gate-logo {
  width: 62px;
  height: 62px;
  margin: 0 auto 14px;
  border-radius: 18px;
  display: flex;
  align-items: center;
  justify-content: center;
  color: #fff;
  background: linear-gradient(135deg, #9fc84a, #7cb342);
  box-shadow: 0 8px 20px rgba(124, 179, 66, 0.35);
}

.gate-title {
  font-size: 19px;
  font-weight: 700;
  color: #1f2937;
  margin: 0 0 6px;
}

/* 连接中的转圈：让用户知道不是在卡死，而是在等网络 */
.gate-spinner {
  width: 34px;
  height: 34px;
  margin: 2px auto 14px;
  border-radius: 50%;
  border: 3px solid rgba(124, 179, 66, 0.22);
  border-top-color: #7cb342;
  animation: gate-spin 0.9s linear infinite;
}

@keyframes gate-spin {
  to {
    transform: rotate(360deg);
  }
}

.gate-target {
  margin: 2px 0 10px;
  font-size: 12px;
  color: #7cb342;
  word-break: break-all;
}

.gate-note {
  margin: 0;
  font-size: 11.5px;
  line-height: 1.6;
  color: #9ca3af;
}

.gate-sub {
  font-size: 13px;
  color: #6b7280;
  margin: 0 0 18px;
}

.gate-input {
  width: 100%;
  box-sizing: border-box;
  padding: 13px 14px;
  font-size: 16px;
  color: #111827;
  background: #f9fafb;
  border: 1.5px solid #e5e7eb;
  border-radius: 12px;
  outline: none;
  transition: border-color 0.15s ease;
}

.gate-input:focus {
  border-color: #9fc84a;
  background: #fff;
}

.gate-hint {
  font-size: 11.5px;
  line-height: 1.6;
  color: #9ca3af;
  margin: 10px 2px 18px;
  text-align: left;
}

.gate-hint code {
  background: #f3f4f6;
  padding: 1px 4px;
  border-radius: 4px;
  color: #4b5563;
}

.gate-btn {
  width: 100%;
  padding: 13px;
  font-size: 15px;
  font-weight: 600;
  color: #fff;
  background: linear-gradient(135deg, #9fc84a, #7cb342);
  border: none;
  border-radius: 12px;
  cursor: pointer;
}

.gate-btn:active {
  transform: scale(0.985);
}

.gate-btn:disabled {
  opacity: 0.7;
}

.gate-error {
  margin: 12px 0 0;
  font-size: 12.5px;
  color: #ef4444;
  line-height: 1.5;
}

/* 失败后的可执行建议：告诉用户下一步能动什么，而不是只报错 */
.gate-tip {
  margin: 8px 0 0;
  padding: 8px 10px;
  font-size: 12px;
  line-height: 1.6;
  color: #92400e;
  background: #fffbeb;
  border: 1px solid #fde68a;
  border-radius: 10px;
  text-align: left;
}
</style>
