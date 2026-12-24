/**
 * 连接守护的挂载点。
 *
 * 放在插件里而不是某个页面，是因为触发源（路由切换 / 回到前台 / 心跳）
 * 必须全局只挂一份——挂在首页的话，人一进详情页就没人守了。
 *
 * 只在客户端跑：SSR 时没有 document/navigator，探活也无意义。
 */
import { connOnNavigate, startConnWatch } from "~/utils/conn";

export default defineNuxtPlugin(nuxtApp => {
  if (typeof window === "undefined") return;

  const router = useRouter();

  // 路由切换后探一次（内部有 15 秒冷却，来回切页面不会打成风暴）
  router.afterEach(() => {
    connOnNavigate();
  });

  nuxtApp.hook("app:mounted", () => {
    startConnWatch();

    // 首次探活放到空闲时：别和首屏渲染抢带宽
    const run = () => connOnNavigate();
    if (typeof requestIdleCallback === "function") {
      requestIdleCallback(run, { timeout: 3000 });
    } else {
      setTimeout(run, 1200);
    }
  });
});
