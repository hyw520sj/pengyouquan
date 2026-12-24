package handler

// 第三方图床代理。
//
// 为什么需要：B 站（i*.hdslb.com）和网易云（p*.music.126.net）的封面都按
// Referer 做防盗链。App 里页面来源是 http://localhost（Capacitor 的
// androidScheme），浏览器发出的 Referer 不在白名单里，图直接被 403；
// 就算在网页里，非同源 Referer 也一样被拒。列表里就只剩一片灰块。
//
// 这个端点把图片拉回来再吐给前端，Referer 由服务端按图源补上。
// 注册在 /api 之外（<img> 标签带不了 x-api-token），安全性靠域名白名单保证。

import (
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/labstack/echo/v4"
)

// mmImageSources 允许代理的图床。key 是域名后缀，value 是访问该图床时要带的 Referer。
// 只收确实需要的几家，避免这个公开端点被当成通用代理刷流量。
var mmImageSources = []struct {
	suffix  string
	referer string
}{
	{"hdslb.com", "https://www.bilibili.com/"},
	{"hdslb.net", "https://www.bilibili.com/"},
	{"bilibili.com", "https://www.bilibili.com/"},
	{"126.net", "https://music.163.com/"},
	// QQ 音乐的专辑封面：https://y.gtimg.cn/music/photo_new/T002R300x300M000<albumMid>.jpg
	// 之前漏了这一家，白名单没命中直接 403，QQ 音乐搜索结果里全是裂图
	{"gtimg.cn", "https://y.qq.com/"},
	{"gtimg.com", "https://y.qq.com/"},
	{"qq.com", "https://y.qq.com/"},
	{"doubanio.com", "https://movie.douban.com/"},
	{"douban.com", "https://movie.douban.com/"},
}

func mmImageReferer(host string) (string, bool) {
	host = strings.ToLower(host)
	for _, s := range mmImageSources {
		if host == s.suffix || strings.HasSuffix(host, "."+s.suffix) {
			return s.referer, true
		}
	}
	return "", false
}

// ProxyMediaImage 代理 B 站 / 网易云 / 豆瓣的封面图
//
//	@Tags     Memo
//	@Summary  第三方封面图代理
//	@Param    url query string true "原始图片地址"
//	@Router   /mm-image [get]
func (m MemoHandler) ProxyMediaImage(c echo.Context) error {
	raw := strings.TrimSpace(c.QueryParam("url"))
	// 图床常见 //host/path 这种协议相对写法，补成 https
	if strings.HasPrefix(raw, "//") {
		raw = "https:" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return c.NoContent(http.StatusBadRequest)
	}
	referer, ok := mmImageReferer(u.Hostname())
	if !ok {
		return c.NoContent(http.StatusForbidden)
	}

	req, err := http.NewRequest(http.MethodGet, u.String(), nil)
	if err != nil {
		return c.NoContent(http.StatusBadRequest)
	}
	req.Header.Set("User-Agent", mediaUA)
	req.Header.Set("Referer", referer)
	req.Header.Set("Accept", "image/avif,image/webp,image/apng,image/*,*/*;q=0.8")

	resp, err := metingClient.Do(req)
	if err != nil {
		return c.NoContent(http.StatusBadGateway)
	}
	defer resp.Body.Close()

	ct := resp.Header.Get("Content-Type")
	if resp.StatusCode != http.StatusOK || !strings.HasPrefix(ct, "image/") {
		return c.NoContent(http.StatusBadGateway)
	}

	// 封面地址基本不会变，缓存一周，省得每次刷新都回源
	c.Response().Header().Set("Cache-Control", "public, max-age=604800")
	if cl := resp.Header.Get("Content-Length"); cl != "" {
		c.Response().Header().Set("Content-Length", cl)
	}
	return c.Stream(http.StatusOK, ct, io.LimitReader(resp.Body, 8<<20))
}
