# 朋友圈

> 一个部署在自己服务器上的私密朋友圈：多用户、有权限、可备份，还带一个支持多线路自动切换的 Android 客户端。

本项目基于开源项目 [kingwrcy/moments](https://github.com/kingwrcy/moments)（GPLv3）深度定制，保留并强化了原版的相册/Markdown 朋友圈能力，同时补齐了自用场景下真正需要的功能。

## 功能特性

**服务端（Go + SQLite，单二进制）**

- 多用户与角色：`admin`（管理员）/ `user`（普通用户）/ `readonly`（只读），写操作在中间件层拦截
- 登录门禁：除登录、站点配置等少量白名单接口外，所有接口（包括 RSS）都需要登录 Token
- 朋友圈发布：Markdown 正文、标签、图片/视频上传；桌面与移动端两套布局
- 图片处理：自动生成缩略图 / 预览图；支持大图查看原图；服务端会缓存原图到本地存储
- 实况照片（Motion Photo）：上传安卓动态照片后自动抽取尾部视频，前端在原图位置原地播放
- 上传归档：按「账号 / 年 / 月 / 日 / 标题」自动归档，并支持清理无引用的媒体文件
- 备份与恢复：支持手动备份/恢复与定时备份，备份文件落到独立挂载的 `backup/` 目录
- 点赞、评论、友链、RSS（登录后可用）等原版能力

**Android 客户端（Capacitor）**

- 网页资源内置在 APK 中，断网也能打开界面
- 多线路自动切换：内网直连 → 局域网域名 → IPv6 → FRP/公网 IPv4，严格按优先级而非测速结果选择
- 蜂窝网络下会识别 VPN 状态：裸 4G/5G 自动跳过内网直连，挂着 VPN（ZeroTier / WireGuard / Tailscale）时仍优先内网
- 线路地址全部通过构建期环境变量注入，**源码中不包含任何真实服务器地址**
- 原图查看后写入本地缓存；实况播放采用原地叠加淡入，避免切窗闪烁

## 快速开始

前置条件：一台装有 Docker 与 Docker Compose v2 的服务器（Linux / NAS / 个人电脑均可）。

```bash
git clone https://github.com/hyw520sj/pengyouquan.git
cd pengyouquan
cp .env.example .env
# 编辑 .env：至少修改 JWT_KEY（openssl rand -hex 32）与 MOMENTS_DATA_DIR
vi .env
docker compose up -d --build
```

启动后访问 `http://<服务器IP>:<HOST_PORT>`。

- 全新数据库会自动创建管理员：`admin` / `a123456`
- **登录后第一件事：修改管理员密码，并关闭「允许注册」**

更完整的部署说明（环境变量、反向代理 + HTTPS、数据迁移、备份恢复、故障排查）见 [docs/DEPLOYMENT.md](docs/DEPLOYMENT.md)。

## 配置项

服务端（宿主机 `.env`，详见 `.env.example`）：

| 变量 | 默认值 | 说明 |
|---|---|---|
| `HOST_PORT` | `3000` | 宿主机映射端口（容器内固定 3000） |
| `JWT_KEY` | 无（必填） | JWT 签名密钥，`openssl rand -hex 32` 生成 |
| `MOMENTS_DATA_DIR` | `./data` | 数据目录，挂到容器 `/app/data`：`db.sqlite`、`upload/`、`preview/` |
| `MOMENTS_BACKUP_DIR` | `./backup` | 备份目录，挂到容器 `/app/backup` |
| `NODE_IMAGE` / `GO_IMAGE` / `RUNTIME_IMAGE` | 官方 Alpine 镜像 | 可替换为国内镜像站 |
| `NPM_REGISTRY` / `GOPROXY_URL` / `ALPINE_MIRROR` | 国内加速源 | 构建期使用 |

后端还支持直接通过环境变量覆盖：`DB`（默认 `<工作目录>/db.sqlite`）、`UPLOAD_DIR`、`BACKUP_DIR`、`CORS_ORIGIN`、`LOG_LEVEL`、`ENABLE_SWAGGER`。

Android 客户端（`front/.env`，详见 `front/.env.example` 与 [docs/ANDROID_APP.md](docs/ANDROID_APP.md)）：

| 变量 | 说明 |
|---|---|
| `VITE_LOCAL_BASE` | 内网直连，如 `http://192.168.1.10:8080` |
| `VITE_LAN_BASE` | 局域网域名，如 `https://lan.example.com:8443` |
| `VITE_V6_BASE` | 公网 IPv6 线路 |
| `VITE_FRP_BASE` | 公网 IPv4 / FRP 兜底线路 |
| `VITE_DEFAULT_SERVER` | 首次启动默认尝试的地址 |
| `VITE_MIRROR_PORT` | 对外入口端口（旧地址自动迁移用） |
| `VITE_LEGACY_MIRROR_PORTS` | 已废弃端口，逗号分隔 |

> 只部署网页端（浏览器同源访问）时，`front/.env` 可以完全不管；线路配置只影响独立客户端。

## 目录结构

```
.
├── backend/            Go 后端（Echo + GORM + SQLite，前端产物通过 go:embed 打入二进制）
├── front/              Nuxt 3 前端（ssr: false 静态输出）
│   ├── android/        Capacitor Android 工程（不含签名密钥）
│   └── .env.example    App 多线路构建配置模板
├── deploy/             反向代理配置示例（Caddy / nginx）
├── docs/               部署与客户端构建文档
├── scripts/            辅助脚本
├── Dockerfile          多阶段构建（前端静态生成 → 后端编译 → Alpine 运行）
├── docker-compose.yml
└── .env.example
```

## 安全建议

- 不要提交 `.env`、`front/.env`、`*.keystore`、`keystore.properties`、数据库与上传目录；仓库的 `.gitignore` 已默认排除这些路径。
- 公网访问请通过反向代理启用 HTTPS，不要把后端端口直接裸露在公网。
- 内网明文直连仅用于家庭局域网或自己的 VPN，不要在不可信网络中使用。
- 默认管理员密码只用于首次启动，务必立刻修改。

## 从上游同步

本仓库保留了上游的主要结构。与上游差异集中在：

- `backend/handler/live_photo*.go`、`memo_upload*.go`、`scheduled_backup.go` 等自研模块
- `front/utils/mirror.ts`、`utils/conn.ts`、`components/ServerGate.vue` 等客户端连接层
- `front/components/MyFancyBox.vue` 等大图/实况播放组件

## 许可

GPLv3，继承自上游项目。详见 [LICENSE.txt](LICENSE.txt)。
