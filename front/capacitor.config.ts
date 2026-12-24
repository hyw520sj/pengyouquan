import type { CapacitorConfig } from "@capacitor/cli";

/**
 * Android 壳配置
 *
 * 关键点：
 * 1) webDir 指向 nuxt generate 的静态产物，前端代码是内置在 APK 里的，
 *    所以 App 不需要联网也能打开界面，只是没数据。
 * 2) androidScheme 用 http（不是默认的 https）。
 *    因为用户的服务端大概率是明文 http（内网 IP / IPv6 直连），
 *    如果 WebView origin 是 https://localhost，请求 http 后端会被浏览器
 *    当成混合内容直接拦截。改成 http://localhost 就绕开了这个限制。
 * 3) 服务器地址由用户在首次启动时填写，存在 localStorage，
 *    前端所有请求通过 utils 里的 apiUrl/assetUrl 拼上前缀。
 */
const config: CapacitorConfig = {
  appId: "com.hyw.moments",
  appName: "朋友圈",
  webDir: ".output/public",
  android: {
    // 后端是 http，允许 WebView 加载非 https 资源
    allowMixedContent: true,
    // 防止长按选中整个页面，更像原生
    captureInput: true,
  },
  server: {
    androidScheme: "http",
    cleartext: true,
  },
};

export default config;
