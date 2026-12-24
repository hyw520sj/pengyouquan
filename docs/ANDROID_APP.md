# Android 客户端构建指南

客户端是一个 Capacitor 壳：Nuxt 生成的静态网页被打进 APK 的 `assets/public`，所以：

- 打开 App 不需要联网即可显示界面，数据来自你在引导页填写的服务器
- 网页层的多线路配置在**构建时**注入，构建完成后无法在手机上修改线路表（但可以随时在 App 里手动改服务器地址）

## 1. 环境要求

- Node.js 20+ 与 pnpm 10（`npm install -g pnpm`）
- JDK 17
- Android SDK：`compileSdk 35`、`targetSdk 34`、`minSdk 30`（Android 11+）
- Gradle Wrapper 已随工程提供（`front/android/gradlew`），不需要单独安装 Gradle

## 2. 配置线路（front/.env）

```bash
cd front
cp .env.example .env
```

按你的实际部署填写（示例值仅作占位）：

```ini
# 局域网/内网直连（明文 HTTP）。没有这个场景可保留占位或删除该行
VITE_LOCAL_BASE=http://192.168.1.10:8080

# 局域网域名（路由器配置本地 DNS 时可用）
VITE_LAN_BASE=https://lan.example.com:8443

# 公网 IPv6 线路
VITE_V6_BASE=https://v6.example.com:8443

# 公网 IPv4 / FRP 兜底线路
VITE_FRP_BASE=https://frp.example.com:8443

# 首次安装时默认尝试的地址
VITE_DEFAULT_SERVER=https://frp.example.com:8443

# 对外入口端口
VITE_MIRROR_PORT=8443

# 旧版本使用过、已经废弃的端口（可选）
VITE_LEGACY_MIRROR_PORTS=
```

要点：

- 地址必须带协议（`http://` / `https://`）
- 反向代理没有监听 443 时，地址里必须显式带端口
- 线路地址只影响 App；浏览器同源访问不受影响
- `front/.env` 已被 `.gitignore` 排除，**不要提交**

### 线路选择规则

客户端不是按测速结果选线路，而是严格按网络类型固定优先级：

| 网络环境 | 尝试顺序 |
|---|---|
| WiFi | local → lan → v6 → frp |
| 蜂窝 + 有 VPN | local → v6 → frp |
| 蜂窝 + 无 VPN | v6 → frp |

VPN 判定来自原生桥 `MomentNative.hasVpn()`（`ConnectivityManager` 的 `TRANSPORT_VPN`）。内网直连失败后会进入冷却期，冷却期内不再白等。

## 3. 构建步骤

在仓库根目录执行（脚本会依次生成前端、同步资源、清理旧缓存并构建）：

```bash
# 先确认已复制并填写 front/.env
bash scripts/build-apk.sh release
```

如果不用脚本，也可以手动执行：

```bash
cd front
pnpm install
pnpm run generate            # 生成 front/.output/public
npx cap sync android         # 同步静态资源与插件
cd android
./gradlew clean assembleRelease    # 或 assembleDebug
```

产物位于 `front/android/app/build/outputs/apk/release/app-release.apk`。

> 仓库里的 `scripts/build-apk.sh` 是通用版本：通过环境变量读取 `JAVA_HOME`、`ANDROID_HOME`，不再写死本机路径。也可以直接使用 Android Studio / 自己的 Gradle 命令。

## 4. 签名配置

工程从 `front/android/keystore.properties` 读取签名信息（该文件已被 `.gitignore` 排除，仓库里只有 `.gitignore` 规则，没有密钥）。自行生成：

```bash
keytool -genkey -v -keystore front/android/your-release.keystore \
  -alias youralias -keyalg RSA -keysize 2048 -validity 10000
```

在 `front/android/keystore.properties` 填入：

```properties
storeFile=your-release.keystore
storePassword=你的store密码
keyAlias=youralias
keyPassword=你的key密码
```

说明：

- 没有 `keystore.properties` 时 release 构建不会自动签名，需要自己用 `apksigner` 签
- 覆盖安装同一包名要求签名一致，密钥请自行妥善备份
- `build.gradle` 已配置 v2 + v3 签名（`enableV1Signing false`，`minSdk 30` 无需 v1）
- 每次发版递增 `front/android/app/build.gradle` 里的 `versionCode` 和 `versionName`
- 如需开发调试可用 `assembleDebug`，但不能覆盖已安装的 release 包

## 5. 包名与应用名

- `applicationId` / `namespace`：`com.hyw.moments`（在 `front/android/app/build.gradle`）
- 启动器显示名：`front/android/app/src/main/res/values/strings.xml` 的 `app_name`
- 想改成自己的包名时，同步修改上述文件与 `capacitor.config.ts` 的 `appId`

## 6. App 连接机制

- 首次启动显示引导页：先按线路优先级探测，全部失败才让用户手动填地址
- 地址保存在 `localStorage` 的 `moments_server_base`，可在「我的 → 服务器地址」修改
- 网页资源内置于 APK，因此 App 无法通过重新部署服务器更新前端——升级网页内容后需要重新构建 APK
- WebView 的 origin 是 `http://localhost`，要求后端允许跨域请求（后端默认放开，靠 `x-api-token` 鉴权）
- 允许明文流量（`usesCleartextTraffic`）是为了支持局域网 HTTP 直连

## 7. 常见构建问题

**`JAVA_HOME is not set`**  
确认已安装 JDK 17，并让 `JAVA_HOME` 指向 JDK 根目录（不是 `bin`）。

**Gradle 报缓存锁文件「拒绝访问」**  
上一次 Gradle 守护进程没有退出。结束残留的 java 进程，或使用 `GRADLE_OPTS="-Dorg.gradle.daemon=false"` 重新构建。

**打出的 APK 里还是旧界面**  
`assets/public` 的同步是增量的，旧资源可能残留。先清理 `front/android/app/src/main/assets/public.old*`，再执行 `./gradlew clean` 后重新构建。

**安装时提示签名冲突 / 无法覆盖安装**  
旧包与本包签名不一致。卸载重装会清空 App 本地存储（包括服务器地址与线路冷却记录），请提前知悉。

**4G 下打开 App 先等了很久才连上**  
确认 `front/.env` 中的 `VITE_V6_BASE` 与 `VITE_FRP_BASE` 可达且端口正确；裸蜂窝网络下会跳过内网直连，若仍慢，检查是否误把不可达地址配到了靠前线路。
