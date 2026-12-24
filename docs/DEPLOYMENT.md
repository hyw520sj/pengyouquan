# 部署文档

本文档面向从零开始部署「朋友圈」的用户。所有示例中的域名、IP、端口、路径都只是占位，请替换成你自己的值。

## 1. 前置条件

- Docker 20.10+ 与 Docker Compose v2
- 建议至少 1GB 内存、2GB 磁盘（上传内容多时按需扩容）
- 一个可访问的宿主机端口（默认 `3000`）
- 如需公网 HTTPS：一个域名 + 反向代理（Caddy / nginx）以及证书

## 2. 使用源码构建并启动（推荐）

```bash
git clone https://github.com/hyw520sj/pengyouquan.git
cd pengyouquan
cp .env.example .env
```

编辑 `.env`，最少填好这几项：

```ini
HOST_PORT=3000
JWT_KEY=<openssl rand -hex 32 的输出>
MOMENTS_DATA_DIR=/srv/pengyouquan/data
MOMENTS_BACKUP_DIR=/srv/pengyouquan/backup
```

然后：

```bash
docker compose up -d --build
docker compose logs -f moments
```

看到 `version = ...` 之类的启动日志且无报错即启动成功。浏览器访问 `http://<服务器IP>:3000`。

> 国内服务器如果拉取基础镜像或构建依赖超时，可在 `.env` 里把 `NODE_IMAGE`、`GO_IMAGE`、`RUNTIME_IMAGE` 换成镜像站前缀，或调整 `NPM_REGISTRY`、`GOPROXY_URL`、`ALPINE_MIRROR`。

## 3. 使用现成镜像（离线 / 低配服务器）

在任意有 Docker 的机器上构建：

```bash
docker compose build
docker tag moments-mod:latest moments-mod:v1
docker save moments-mod:latest moments-mod:v1 | gzip -1 > moments-mod-v1.tar.gz
```

传到服务器后导入并启动：

```bash
gunzip -c moments-mod-v1.tar.gz | docker load
cp .env.example .env && vi .env
docker compose -f docker-compose.image.yml up -d
```

## 4. 首次登录

- 全新的空数据库会自动创建默认管理员：`admin` / `a123456`
- 如果 `MOMENTS_DATA_DIR` 中已有 `db.sqlite`，则不会重建管理员，请用原账号登录
- 登录后立刻修改密码；不需要开放注册时，在系统设置里关闭「允许注册」
- 只有登录、站点配置等白名单接口允许匿名访问，其余接口（包括 RSS）都要求 Token

## 5. 数据目录与备份

容器工作目录为 `/app/data`，默认布局：

```
<MOMENTS_DATA_DIR>/
├── db.sqlite            数据库
├── upload/              用户上传的原始文件（按 账号/年/月/日/标题 归档）
└── preview/             预览图缓存
```

`<MOMENTS_BACKUP_DIR>` 挂载到容器的 `/app/backup`，用于存放备份 zip。备份/恢复可在管理界面操作，也可定时执行；备份包应同时包含数据库与 `upload/`（取决于备份选项）。

建议：

- 给数据目录和备份目录分别挂载到不同的磁盘或定期同步到异地
- 升级前先手动备份一次
- 迁移服务器时，停止容器后整体拷贝 `MOMENTS_DATA_DIR` 与 `MOMENTS_BACKUP_DIR` 即可

## 6. 反向代理与 HTTPS

公网访问时请让后端只监听本机回环，由反向代理统一终止 TLS。

### 6.1 让应用只绑定回环地址

把 `docker-compose.yml` 的端口映射改为：

```yaml
    ports:
      - "127.0.0.1:${HOST_PORT:-3000}:3000"
```

> 如果客户端还需要在局域网内走明文 `http://192.168.x.x:端口`，则保留原来的 `"${HOST_PORT}:3000"`，并额外用防火墙限制公网入站。

### 6.2 Caddy 示例

完整模板见 [`deploy/Caddyfile.example`](../deploy/Caddyfile.example)：

```caddyfile
{
    auto_https off          # 证书由 acme.sh 等工具统一管理时启用；让 Caddy 自动申请则删除
    admin off
}

your-domain.com:8443 {
    tls /path/to/fullchain.cer /path/to/your-domain.com.key
    reverse_proxy 127.0.0.1:3000
}
```

### 6.3 nginx 示例

完整模板见 [`deploy/nginx.example.conf`](../deploy/nginx.example.conf)。要点：

- 上传大图/视频时把 `client_max_body_size` 调大或设为 `0`
- 反向代理要传递 `Host`、`X-Forwarded-For`、`X-Forwarded-Proto`
- 启用 HTTPS 后，公网域名默认走 `https://domain:端口`

### 6.4 为什么内网 HTTP、公网 HTTPS

服务端证书通常签给域名，不包含内网 IP 的 SAN，因此裸 IP 无法直接走 HTTPS。常见做法是：

- 公网（IPv6 / IPv4 / FRP）：域名 + 反向代理 + HTTPS
- 局域网 / 自建 VPN：内网 IP 明文 HTTP 直连
- 客户端按网络环境自动选择线路（见 [ANDROID_APP.md](ANDROID_APP.md)）

## 7. 客户端多线路（可选）

Android 客户端支持四条线路，全部在构建时通过 `front/.env` 注入：

| 变量 | 说明 | 示例 |
|---|---|---|
| `VITE_LOCAL_BASE` | 局域网/内网直连（明文 HTTP） | `http://192.168.1.10:8080` |
| `VITE_LAN_BASE` | 局域网域名（需本地 DNS 解析到内网） | `https://lan.example.com:8443` |
| `VITE_V6_BASE` | 公网 IPv6 线路 | `https://v6.example.com:8443` |
| `VITE_FRP_BASE` | 公网 IPv4 / FRP 兜底 | `https://frp.example.com:8443` |
| `VITE_DEFAULT_SERVER` | 首次启动默认地址 | `https://frp.example.com:8443` |
| `VITE_MIRROR_PORT` | 对外入口端口（旧地址迁移用） | `8443` |

只部署网页端时无需配置。客户端构建步骤见 [ANDROID_APP.md](ANDROID_APP.md)。

如果只用一台服务器、一个域名，也完全可以只配置 `VITE_FRP_BASE` 和 `VITE_DEFAULT_SERVER`，其余线路保留占位即可。

## 8. 升级

```bash
git pull
docker compose up -d --build
```

数据目录不会受影响。新版本首次启动会自动迁移数据库结构；升级前仍建议先做一次备份。

## 9. 常见问题

**启动即退出，日志提示 JWT_KEY**  
`.env` 里的 `JWT_KEY` 未填或仍是占位值。执行 `openssl rand -hex 32` 生成后填入。

**端口被占用**  
修改 `.env` 的 `HOST_PORT`，然后 `docker compose up -d`。

**反向代理后上传大文件失败**  
调大 nginx 的 `client_max_body_size` 或 Caddy 的请求体限制；检查代理超时时间。

**App 首次启动连不上**  
确认 `front/.env` 里的线路地址可被手机访问；外网线路的端口必须与反向代理监听端口一致（非常规端口要在地址中写出来）。首次启动也可以在引导页手动填写服务器地址。

**客户端走 HTTPS 时图片/接口跨域或混合内容被拦**  
App 的 WebView origin 是 `http://localhost`。客户端连接 HTTPS 后端没有问题；连接 HTTP 后端需要保留 `usesCleartextTraffic` 与 `allowMixedContent`（工程已配置）。网页端跨域访问时，后端默认允许任意 Origin（靠 Token 鉴权）；需要收紧可在宿主机环境设置 `CORS_ORIGIN`。

**升级后页面仍是旧版**  
浏览器强制刷新；App 需要重新构建 APK（网页资源内置在包内），并确认 `versionCode` 已递增。
