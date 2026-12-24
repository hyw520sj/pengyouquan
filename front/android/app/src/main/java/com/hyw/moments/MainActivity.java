package com.hyw.moments;

import android.app.DownloadManager;
import android.content.ContentValues;
import android.content.Context;
import android.content.Intent;
import android.graphics.Color;
import android.net.ConnectivityManager;
import android.net.Network;
import android.net.NetworkCapabilities;
import android.net.Uri;
import android.os.Build;
import android.os.Bundle;
import android.os.Environment;
import android.provider.MediaStore;
import android.util.Base64;
import android.util.Log;
import android.view.View;
import android.view.ViewGroup;
import android.webkit.JavascriptInterface;
import android.webkit.WebView;

import androidx.core.view.WindowCompat;
import androidx.core.view.WindowInsetsControllerCompat;

import com.getcapacitor.BridgeActivity;

import java.io.OutputStream;

/**
 * 朋友圈 Android 壳。
 *
 * 这里只做两件 Capacitor 默认做不到、但网页层又很需要的事：
 *
 * 1) 返回键先问页面
 *    默认行为是直接把 Activity finish 掉（用户感觉是"退出了 App"）。
 *    朋友圈里点开大图、拉起通知面板之后再按返回，期望的是"关掉这一层"。
 *    所以这里先执行页面上的 window.__mmHandleBack()，
 *    它返回 true 就表示"页面自己处理掉了"，我们不退出；
 *    返回 false 才走原来的退出逻辑。
 *
 * 2) 把图片/视频存到手机的「下载 / moment / 年-月」
 *    用系统 DownloadManager：它自带权限、自带通知栏进度，
 *    不需要申请存储权限，Android 10 以上也能直接写公共下载目录。
 */
public class MainActivity extends BridgeActivity {

    private static final String TAG = "Moments";

    @Override
    public void onCreate(Bundle savedInstanceState) {
        super.onCreate(savedInstanceState);

        applyEdgeToEdge();

        WebView webView = getBridge() != null ? getBridge().getWebView() : null;
        if (webView != null) {
            webView.addJavascriptInterface(new NativeBridge(this), "MomentNative");

            /*
             * v30：允许脚本直接触发播放。
             *
             * 为什么必须关掉这个限制：朋友圈的音乐是 APlayer 造的**游离 audio 元素**
             * （createElement 之后从没 appendChild），页面一卸载 APlayer.destroy()
             * 就会把它 pause + src 清空。唯一的保活办法是换页前把这条流重新挂到一个
             * 全局 <audio> 上续播，而这一步是脚本发起的 —— 默认策略会拦掉，
             * 报 NotAllowedError，然后音乐照样断。
             */
            try {
                webView.getSettings().setMediaPlaybackRequiresUserGesture(false);
            } catch (Exception e) {
                Log.w(TAG, "关闭自动播放限制失败: " + e.getMessage());
            }

            applyKeyboardInsets(webView);
        }
        // 页面还没告诉我们主题，先按系统当前的来一次
        applyStatusBarIcons(isSystemInDark());
    }

    /**
     * 键盘弹出时把 WebView 压短，让输入框、弹窗不被键盘盖住。
     *
     * 为什么需要：edge-to-edge 之后（targetSdk 35 强制，v21 又显式开了），
     * 系统不再自动压缩窗口 —— 「adjustResize」失效，键盘直接浮在网页上面。
     *
     * v22 踩过的坑：用 WebView.setPadding() 压缩 —— **WebView 根本不认 padding**，
     * 网页照旧全尺寸渲染，键盘照样盖住输入框（v24 用户反馈复发的原因）。
     * 现在直接改 WebView 的 layout 高度：这是普通 View 的尺寸约束，
     * Chromium 一定按新高度重排，弹窗（UModal 居中）也能落到键盘上方的可视区。
     *
     * 手势条（navigationBars）的高度不算进去，否则页面底部常年多一条空隙。
     *
     * v38：顺便把底部导航栏的 inset 缓存下来（navBarDp / navTapDp），
     * 给网页的「三大金刚键避让」用 —— JsInterface 跑在桥线程，
     * 那里碰 View 不安全，所以只在主线程这个回调里取值，桥只读缓存。
     */
    private void applyKeyboardInsets(WebView webView) {
        try {
            androidx.core.view.ViewCompat.setOnApplyWindowInsetsListener(webView, (v, insets) -> {
                androidx.core.graphics.Insets ime = insets.getInsets(
                        androidx.core.view.WindowInsetsCompat.Type.ime());
                androidx.core.graphics.Insets nav = insets.getInsets(
                        androidx.core.view.WindowInsetsCompat.Type.navigationBars());
                androidx.core.graphics.Insets tap = insets.getInsets(
                        androidx.core.view.WindowInsetsCompat.Type.tappableElement());
                int keyboard = Math.max(0, ime.bottom - nav.bottom);

                // 缓存底部导航栏尺寸（dp）与"是否可点击"，网页侧据此判断三大金刚键
                float density = getResources().getDisplayMetrics().density;
                if (density <= 0) density = 1f;
                navBarDp = Math.round(nav.bottom / density);
                navTapDp = Math.round(tap.bottom / density);
                Log.d(TAG, "底部导航栏: nav=" + navBarDp + "dp tap=" + navTapDp + "dp");

                ViewGroup.LayoutParams lp = v.getLayoutParams();
                int full = v.getParent() instanceof View
                        ? ((View) v.getParent()).getHeight()
                        : v.getRootView().getHeight();
                if (full <= 0) full = v.getRootView().getHeight();

                int target = keyboard > 0
                        ? Math.max(300, full - keyboard)
                        : ViewGroup.LayoutParams.MATCH_PARENT;
                if (lp.height != target) {
                    lp.height = target;
                    v.setLayoutParams(lp);
                }
                return insets;
            });
        } catch (Exception e) {
            Log.w(TAG, "键盘 inset 监听设置失败: " + e.getMessage());
        }
    }

    /** 底部导航栏占位高度（dp）。0 = 没有（手势条被系统隐藏时也是 0） */
    private volatile int navBarDp = -1;
    /** 底部导航栏里「可点击」区域高度（dp）。三大金刚键 > 0，手势条 = 0 */
    private volatile int navTapDp = -1;

    /**
     * 后台播放开关（网页侧设置里控制）。
     * 打开后切到别的 App / 熄屏时，不做 onPause 暂停，音乐/视频继续响。
     */
    private volatile boolean backgroundPlay = false;

    /**
     * 沉浸式：内容铺到状态栏下面，状态栏本身透明。
     *
     * targetSdk 35（Android 15）已经强制 edge-to-edge，这里显式再做一次，
     * 是为了老系统上表现一致 —— 否则 Android 14 及以下会出现「上面多一条灰带」。
     */
    private void applyEdgeToEdge() {
        try {
            WindowCompat.setDecorFitsSystemWindows(getWindow(), false);
            getWindow().setStatusBarColor(Color.TRANSPARENT);
            getWindow().setNavigationBarColor(Color.TRANSPARENT);
        } catch (Exception e) {
            Log.w(TAG, "edge-to-edge 设置失败: " + e.getMessage());
        }
    }

    /**
     * 状态栏图标颜色：浅色主题用深色图标，深色主题用白色图标。
     *
     * 这一步才是「沉浸式」真正缺的东西 —— 背景透了，但图标还是白的，
     * 到了白色页面上就整个看不见。网页侧切换白天/黑夜时通过
     * MomentNative.setDarkMode() 调这里。
     */
    private void applyStatusBarIcons(boolean dark) {
        try {
            WindowInsetsControllerCompat c =
                    WindowCompat.getInsetsController(getWindow(), getWindow().getDecorView());
            if (c == null) return;
            c.setAppearanceLightStatusBars(!dark);
            c.setAppearanceLightNavigationBars(!dark);
        } catch (Exception e) {
            Log.w(TAG, "状态栏图标颜色设置失败: " + e.getMessage());
        }
    }

    private boolean isSystemInDark() {
        int mode = getResources().getConfiguration().uiMode
                & android.content.res.Configuration.UI_MODE_NIGHT_MASK;
        return mode == android.content.res.Configuration.UI_MODE_NIGHT_YES;
    }

    @Override
    public void onBackPressed() {
        WebView webView = getBridge() != null ? getBridge().getWebView() : null;
        if (webView == null) {
            super.onBackPressed();
            return;
        }

        String js = "(function(){try{"
                + "if(window.__mmHandleBack){return window.__mmHandleBack()?'true':'false';}"
                + "return 'false';"
                + "}catch(e){return 'false';}})()";

        webView.evaluateJavascript(js, value -> {
            // evaluateJavascript 回传的是 JSON 字面量，字符串会带引号
            boolean handled = "true".equals(value) || "\"true\"".equals(value);
            if (!handled) {
                finish();
            }
        });
    }

    /**
     * 后台播放：切出去 / 熄屏时让网页里的音乐继续响。
     *
     * ★ v32 修闪退（用户反馈「只要切出 App 就闪退」）★
     *
     * v30/v31 这里是这么写的：先 evaluateJavascript 问页面「有没有在响」，
     * 把 super.onPause() 挪到回调里 —— 想着「晚一帧没副作用」。错得离谱：
     *
     *   1) evaluateJavascript 的回调是**主线程排队**的，onPause() 早就返回了，
     *      系统紧接着就跑 onStop()。等于 ON_PAUSE 事件永远比 ON_STOP 晚，
     *      或者（在播时）压根不发。
     *   2) androidx 的 LifecycleRegistry 是严格状态机，乱序会直接抛
     *      IllegalStateException，未捕获 → 进程被杀 → 闪退。
     *   3) 拉相机/相册（发朋友圈上传图片）同样触发 onPause，所以一样闪退。
     *
     * 结论：super.onPause() 必须**同步、无条件**调用，这是 Activity 的契约，
     * 不能为了保活音乐去改生命周期。
     *
     * 那音乐为什么还能继续？— Capacitor 的 Bridge.onPause() 只通知插件
     * （App 插件的 appStateChange），**不会**调用 webView.onPause()；
     * Chromium 判断页面可见性看的是 View 的 windowVisibility，
     * 页面变隐藏并不会自动暂停音频。所以只要生命周期正常走，声音就还在。
     * 唯一需要补的是：有些机型在页面隐藏时会把媒体静掉，
     * 这里给网页一次「该响就重新 play()」的机会（__mmKeepPlaying）。
     */
    @Override
    public void onPause() {
        // 先按规矩来，绝不能因为下面任何一段出问题而漏掉
        super.onPause();

        if (!backgroundPlay) return;
        WebView webView = getBridge() != null ? getBridge().getWebView() : null;
        if (webView == null) return;

        // 只做"把该响的重新拉起来"，不碰任何生命周期方法
        try {
            webView.evaluateJavascript(
                    "(function(){try{if(window.__mmKeepPlaying)window.__mmKeepPlaying();}catch(e){}})()",
                    null);
            Log.d(TAG, "onPause 完成，已通知页面保活");
        } catch (Exception e) {
            Log.w(TAG, "保活通知失败: " + e.getMessage());
        }
    }

    @Override
    public void onDestroy() {
        // Activity 真的销毁了，WebView 里的音频也就不存在了，
        // 留着前台服务只会挂一条永远"正在播放"的假通知
        PlaybackService.stop(this);
        super.onDestroy();
    }

    /** 暴露给网页的桥。名字固定为 MomentNative，前端在 utils/native.ts 里对接。 */
    public class NativeBridge {

        private final Context ctx;

        NativeBridge(Context ctx) {
            this.ctx = ctx;
        }

        /**
         * 当前是不是 WiFi / 以太网。
         *
         * 网页侧的 navigator.connection 在 Android WebView 里经常只有
         * effectiveType（4g 既可能是 WiFi 也可能是 4G），判断不准。
         * 视频要不要自动预加载取决于这个，判错了就是几百兆流量，
         * 所以走原生 ConnectivityManager 拿确切的传输类型。
         *
         * @return true = WiFi/以太网（可以自动加载）；false = 移动网络或未知
         */
        @JavascriptInterface
        public boolean isWifi() {
            try {
                ConnectivityManager cm =
                        (ConnectivityManager) ctx.getSystemService(Context.CONNECTIVITY_SERVICE);
                if (cm == null) return true;

                if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.M) {
                    Network net = cm.getActiveNetwork();
                    if (net == null) return false;
                    NetworkCapabilities caps = cm.getNetworkCapabilities(net);
                    if (caps == null) return false;
                    return caps.hasTransport(NetworkCapabilities.TRANSPORT_WIFI)
                            || caps.hasTransport(NetworkCapabilities.TRANSPORT_ETHERNET);
                }

                // Android 5.x：用旧 API
                android.net.NetworkInfo info = cm.getActiveNetworkInfo();
                if (info == null || !info.isConnected()) return false;
                int type = info.getType();
                return type == ConnectivityManager.TYPE_WIFI
                        || type == ConnectivityManager.TYPE_ETHERNET;
            } catch (Exception e) {
                // 拿不到就按 WiFi 处理：宁可多加载，也不要让人在 WiFi 下什么都点一下
                return true;
            }
        }

        /**
         * 当前活动网络里有没有 VPN 隧道（ZeroTier / WireGuard / Tailscale 都算）。
         *
         * 用途：只有挂着 VPN 时，蜂窝网络下才值得先试内网 IP 直连
         * （例如 http://192.168.1.10:8080，见 front/.env 的 VITE_LOCAL_BASE）。
         * 裸 4G/5G 根本路由不到那个地址，
         * 先试只会白等一个探测超时，然后在界面上表现为「启动慢半拍、优先选的不是 IPv6」。
         *
         * 网页侧 utils/mirror.ts 的 nearLines() 靠这个决定要不要把 local 摆第一顺位。
         * 判错的代价不对称：误报 true 只是多等 450ms 宽限窗口，
         * 误报 false 会让 ZeroTier 用户从内网直连掉到 frp 绕公网。
         * 所以拿不到信息时返回 false（保守，走 v6）。
         *
         * @return true = 活动网络带 TRANSPORT_VPN；false = 没有 VPN 或拿不到信息
         */
        @JavascriptInterface
        public boolean hasVpn() {
            try {
                ConnectivityManager cm =
                        (ConnectivityManager) ctx.getSystemService(Context.CONNECTIVITY_SERVICE);
                if (cm == null) return false;

                if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.M) {
                    Network net = cm.getActiveNetwork();
                    if (net == null) return false;
                    NetworkCapabilities caps = cm.getNetworkCapabilities(net);
                    if (caps == null) return false;
                    return caps.hasTransport(NetworkCapabilities.TRANSPORT_VPN);
                }

                // Android 5.x：TYPE_VPN
                android.net.NetworkInfo info = cm.getActiveNetworkInfo();
                return info != null && info.getType() == ConnectivityManager.TYPE_VPN;
            } catch (Exception e) {
                return false;
            }
        }

        /**
         * 网页侧切主题时调一下，让状态栏图标跟着变深/变浅。
         * @param dark true = 深色主题（白色图标）
         */
        @JavascriptInterface
        public void setDarkMode(final boolean dark) {
            runOnUiThread(() -> applyStatusBarIcons(dark));
        }

        /**
         * 状态栏高度，单位 dp（不是物理像素！）。
         *
         * v21 踩过的坑：这里原来返回 getDimensionPixelSize（物理像素），
         * 而 CSS 的 px 是 dp。密度 3 的手机上 padding 直接放大 3 倍，
         * 固定顶栏的标题被推到屏幕中间 —— 就是「最上面的文字跳到中间」的根因。
         * 拿不到就返回 0，网页侧会退回 env(safe-area-inset-top)。
         */
        @JavascriptInterface
        public int statusBarHeight() {
            try {
                int id = getResources().getIdentifier("status_bar_height", "dimen", "android");
                int px = id > 0
                        ? getResources().getDimensionPixelSize(id)
                        : Math.round(24 * getResources().getDisplayMetrics().density);
                float density = getResources().getDisplayMetrics().density;
                if (density <= 0) density = 1f;
                return Math.round(px / density);
            } catch (Exception e) {
                return 0;
            }
        }

        /**
         * 底部导航栏高度，单位 dp。
         *
         * v38：老机型（以及把导航方式设成「三大金刚键」的机器）底部会有一条
         * 48dp 左右的系统栏。App 是 edge-to-edge，WebView 铺到了它下面，
         * 于是底部 Tab 栏（首页/友链/+/日历/我的）正好被那三个键压住。
         * 网页侧拿这个值给 Tab 栏和页面加 padding-bottom，整体上抬。
         *
         * @return dp；0 = 没有可见导航栏
         */
        @JavascriptInterface
        public int navigationBarHeight() {
            if (navBarDp >= 0) return navBarDp;
            // inset 回调还没来（极早期）时退回系统资源
            try {
                int id = getResources().getIdentifier("navigation_bar_height", "dimen", "android");
                if (id > 0) {
                    float d = getResources().getDisplayMetrics().density;
                    if (d <= 0) d = 1f;
                    return Math.round(getResources().getDimensionPixelSize(id) / d);
                }
            } catch (Exception ignored) {
            }
            return 0;
        }

        /**
         * 底部导航方式：three-button / gesture / none / unknown。
         *
         * 判据：三大金刚键是**可点击**的系统栏（tappableElement > 0）；
         * 手势条不可点，tappable 为 0。个别 ROM 两者都给不出，
         * 就用高度兜底：>= 32dp 基本可以认定是三大金刚键（48dp），
         * 手势条一般只有 20~24dp。
         */
        @JavascriptInterface
        public String navigationBarMode() {
            if (navBarDp < 0) return "unknown";
            if (navBarDp <= 0) return "none";
            if (navTapDp > 0) return "three-button";
            return navBarDp >= 32 ? "three-button" : "gesture";
        }

        /**
         * 后台播放开关。网页设置页里打开后调一次。
         * @param enabled true = 退到后台时音乐/视频继续播
         */
        @JavascriptInterface
        public void setBackgroundPlay(final boolean enabled) {
            backgroundPlay = enabled;
        }

        /**
         * v34：起/停保活前台服务。
         *
         * 网页侧开始播放时调 startPlaybackService()，暂停或关闭时调 stop。
         * 服务本身不播音频（音频还在 WebView 里），只负责让系统把我们的进程
         * 当成"正在前台干活"，从而不在锁屏/切后台几分钟后把它冻掉。
         */
        @JavascriptInterface
        public void startPlaybackService() {
            if (!backgroundPlay) return;
            PlaybackService.start(MainActivity.this);
        }

        @JavascriptInterface
        public void stopPlaybackService() {
            PlaybackService.stop(MainActivity.this);
        }

        /**
         * @param url      要下载的绝对地址
         * @param fileName 保存的文件名（含扩展名）
         * @param subDir   相对「下载」目录的子目录，例如 moment/2026-10
         * @return 是否成功入队（网页侧据此提示"已保存"还是"保存失败"）
         */
        @JavascriptInterface
        public boolean saveMedia(String url, String fileName, String subDir) {
            return enqueueMedia(url, fileName, subDir) >= 0;
        }

        /**
         * 带进度的保存。
         *
         * 为什么不能自己用 HttpURLConnection 下载：targetSdk 35 下公共
         * Download 目录必须走 MediaStore，自己 openOutputStream 会直接失败。
         * 所以仍然交给 DownloadManager，只是**另外起一个轮询线程**去查它的
         * 下载进度，再通过 evaluateJavascript 回传给网页。
         *
         * 网页侧需要先挂好两个全局函数：
         *   window.__mmSaveProgress(percent: number)
         *   window.__mmSaveDone(ok: boolean)
         */
        @JavascriptInterface
        public boolean saveMediaWithProgress(String url, String fileName, String subDir) {
            long id = enqueueMedia(url, fileName, subDir);
            if (id < 0) return false;
            pollDownloadProgress(id);
            return true;
        }

        /**
         * 从网页已经缓存的字节直接写盘（v52）。
         *
         * 为什么需要它：`saveMediaWithProgress` 把地址交给 DownloadManager，
         * 它会**重新走一遍网络**。而用户长按的那张图，网页这边其实已经从
         * IndexedDB 里读过、正在界面上显示着 —— 于是「保存一张已经看过的图」
         * 又要跑一次流量，5G 下尤其明显。
         *
         * 现在网页先查本地缓存，命中就把 Blob 转成 base64 传进来，这里直接写盘，
         * 一次网络请求都不发。base64 有 33% 膨胀，所以网页侧对超过 24MB 的
         * 内容不会走这条路（会退回 DownloadManager）。
         *
         * 约定和 saveMediaWithProgress 一致：网页先挂好
         * `window.__mmSaveDone(ok)`，写盘在后台线程做，完成后回调。
         * @return 是否已受理（不代表写成功了，最终看 __mmSaveDone）
         */
        @JavascriptInterface
        public boolean saveMediaBase64(final String base64, final String fileName, final String subDir) {
            final WebView wv = getBridge() != null ? getBridge().getWebView() : null;
            if (wv == null || base64 == null || base64.isEmpty()) return false;

            new Thread(() -> {
                boolean ok = false;
                try {
                    ok = writeBase64ToDownloads(base64, fileName, subDir);
                } catch (Exception e) {
                    Log.w(TAG, "saveMediaBase64 失败: " + e);
                }
                emitSaveDone(wv, ok);
            }).start();
            return true;
        }

        /**
         * 把 base64 写进「下载 / subDir / fileName」。
         *
         * targetSdk 35 + minSdk 30，所以只用 MediaStore 这一条路：
         * 直接 openOutputStream 到公共下载目录在 Android 10 以后是被禁止的。
         * IS_PENDING 是必须的 —— 不置 1 的话文件会在写一半时就被相册/文件管理器看到。
         */
        private boolean writeBase64ToDownloads(String base64, String fileName, String subDir) throws Exception {
            String dir = (subDir == null || subDir.trim().isEmpty()) ? "moment" : subDir.trim();
            String name = (fileName == null || fileName.trim().isEmpty())
                    ? "moment-" + System.currentTimeMillis() + ".jpg"
                    : fileName.trim();

            byte[] bytes = Base64.decode(base64, Base64.DEFAULT);
            if (bytes == null || bytes.length == 0) return false;

            ContentValues cv = new ContentValues();
            cv.put(MediaStore.MediaColumns.DISPLAY_NAME, name);
            cv.put(MediaStore.MediaColumns.MIME_TYPE, guessMime(name));
            cv.put(MediaStore.MediaColumns.RELATIVE_PATH, Environment.DIRECTORY_DOWNLOADS + "/" + dir);
            cv.put(MediaStore.MediaColumns.IS_PENDING, 1);

            Uri uri = getContentResolver().insert(MediaStore.Downloads.EXTERNAL_CONTENT_URI, cv);
            if (uri == null) return false;

            // 用最保守的 try-with-resources 写法（单参数形式要 Java 9+，这里不赌构建链）
            try (OutputStream os = getContentResolver().openOutputStream(uri)) {
                if (os == null) return false;
                os.write(bytes);
                os.flush();
            } catch (Exception e) {
                // 写失败要把这条挂起的记录删掉，否则下载目录里会留一个 0 字节的幽灵文件
                try {
                    getContentResolver().delete(uri, null, null);
                } catch (Exception ignored) {
                    /* 删不掉也不影响主流程 */
                }
                throw e;
            }

            ContentValues done = new ContentValues();
            done.put(MediaStore.MediaColumns.IS_PENDING, 0);
            getContentResolver().update(uri, done, null, null);
            return true;
        }

        /**
         * 真正入队。返回 DownloadManager 的下载 id，失败返回 -1。
         *
         * @param url      要下载的绝对地址
         * @param fileName 保存的文件名（含扩展名）
         * @param subDir   相对「下载」目录的子目录，例如 moment/2026-10
         */
        private long enqueueMedia(String url, String fileName, String subDir) {
            try {
                String dir = (subDir == null || subDir.trim().isEmpty()) ? "moment" : subDir.trim();
                String name = (fileName == null || fileName.trim().isEmpty())
                        ? "moment-" + System.currentTimeMillis() + ".jpg"
                        : fileName.trim();

                /*
                 * 关键：URL 里可能带中文。
                 * 上传目录就是「无标题_18点00分32秒」这种中文名，网页里浏览器
                 * 会自动转义，所以播放正常；但 DownloadManager 拿到的是原始串，
                 * 中文直接进 HTTP 请求行 → 服务端 400 / 只回半截 →
                 * 落到本地就是一个打不开的 .mp4。这就是"下载了但不能播放"。
                 */
                String safe = Uri.encode(url, ":/?#[]@!$&'()*+,;=%~");

                DownloadManager.Request req = new DownloadManager.Request(Uri.parse(safe));
                req.setTitle(name);
                req.setDescription("朋友圈");
                req.setMimeType(guessMime(name));
                req.setNotificationVisibility(
                        DownloadManager.Request.VISIBILITY_VISIBLE_NOTIFY_COMPLETED);
                req.setDestinationInExternalPublicDir(
                        Environment.DIRECTORY_DOWNLOADS, dir + "/" + name);
                req.setAllowedOverRoaming(true);
                req.setAllowedOverMetered(true);
                req.allowScanningByMediaScanner();

                DownloadManager dm = (DownloadManager) ctx.getSystemService(Context.DOWNLOAD_SERVICE);
                if (dm == null) return -1;
                return dm.enqueue(req);
            } catch (Exception e) {
                Log.w(TAG, "enqueueMedia 失败: " + e);
                return -1;
            }
        }

        /** 每 400ms 查一次进度，成功/失败/超时都会回调网页 */
        private void pollDownloadProgress(final long id) {
            final WebView wv = getBridge() != null ? getBridge().getWebView() : null;
            if (wv == null) return;

            new Thread(() -> {
                DownloadManager dm = (DownloadManager) getSystemService(Context.DOWNLOAD_SERVICE);
                if (dm == null) {
                    emitSaveDone(wv, false);
                    return;
                }
                DownloadManager.Query q = new DownloadManager.Query().setFilterById(id);
                int last = -1;
                long deadline = System.currentTimeMillis() + 10 * 60 * 1000L;
                while (System.currentTimeMillis() < deadline) {
                    android.database.Cursor c = null;
                    try {
                        c = dm.query(q);
                        if (c != null && c.moveToFirst()) {
                            int status = c.getInt(c.getColumnIndexOrThrow(DownloadManager.COLUMN_STATUS));
                            long done = c.getLong(c.getColumnIndexOrThrow(
                                    DownloadManager.COLUMN_BYTES_DOWNLOADED_SO_FAR));
                            long total = c.getLong(c.getColumnIndexOrThrow(
                                    DownloadManager.COLUMN_TOTAL_SIZE_BYTES));
                            if (total > 0) {
                                int pct = (int) (done * 100 / total);
                                if (pct != last) {
                                    last = pct;
                                    emitSaveProgress(wv, pct);
                                }
                            }
                            if (status == DownloadManager.STATUS_SUCCESSFUL) {
                                emitSaveDone(wv, true);
                                return;
                            }
                            if (status == DownloadManager.STATUS_FAILED) {
                                emitSaveDone(wv, false);
                                return;
                            }
                        }
                    } catch (Exception ignored) {
                        /* 查询失败就等下一轮 */
                    } finally {
                        if (c != null) c.close();
                    }
                    try {
                        Thread.sleep(400);
                    } catch (InterruptedException e) {
                        return;
                    }
                }
                // 十分钟还没结束：按失败处理，别让网页一直转圈
                emitSaveDone(wv, false);
            }).start();
        }

        private void emitSaveProgress(final WebView wv, final int pct) {
            runOnUiThread(() -> {
                try {
                    wv.evaluateJavascript(
                            "window.__mmSaveProgress&&window.__mmSaveProgress(" + pct + ")", null);
                } catch (Exception ignored) {
                }
            });
        }

        private void emitSaveDone(final WebView wv, final boolean ok) {
            runOnUiThread(() -> {
                try {
                    wv.evaluateJavascript(
                            "window.__mmSaveDone&&window.__mmSaveDone(" + ok + ")", null);
                } catch (Exception ignored) {
                }
            });
        }

        /** 按扩展名给个 MIME，相册/播放器才不会把它当二进制文件 */
        private String guessMime(String name) {
            String n = name.toLowerCase();
            if (n.endsWith(".mp4") || n.endsWith(".m4v")) return "video/mp4";
            if (n.endsWith(".webm")) return "video/webm";
            if (n.endsWith(".mov")) return "video/quicktime";
            if (n.endsWith(".png")) return "image/png";
            if (n.endsWith(".gif")) return "image/gif";
            if (n.endsWith(".webp")) return "image/webp";
            return "image/jpeg";
        }

        /**
         * 用系统 Intent 打开一个非 http 协议的链接（weread:// 之类）。
         *
         * 为什么不用 window.location：WebView 对未知 scheme 一律
         * ERR_UNKNOWN_URL_SCHEME，页面只会白一下，不会真的去唤起 App。
         * 手机上「跳微信读书」必须走原生 Intent。
         *
         * @return 有 App 认领这个链接返回 true；没装对应 App 返回 false，
         *         由网页侧退回 https 版本，避免用户点了没反应。
         */
        @JavascriptInterface
        public boolean openApp(String uri) {
            if (uri == null || uri.trim().isEmpty()) return false;
            try {
                Intent intent;
                if (uri.startsWith("intent:")) {
                    intent = Intent.parseUri(uri, Intent.URI_INTENT_SCHEME);
                } else {
                    intent = new Intent(Intent.ACTION_VIEW, Uri.parse(uri.trim()));
                }
                intent.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK);

                // 直接 startActivity 然后接异常判断，不用 resolveActivity：
                // Android 11+ 的包可见性限制会让 resolveActivity 在没声明
                // <queries> 时一律返回 null，反而把"装了 App"误判成没装。
                try {
                    startActivity(intent);
                    return true;
                } catch (android.content.ActivityNotFoundException e) {
                    return false;
                }
            } catch (Exception e) {
                return false;
            }
        }
    }
}
