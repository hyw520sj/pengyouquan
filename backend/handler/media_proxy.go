package handler

// 音乐播放与图片封面的服务端中继。
//
// 两个老问题都出在"直连第三方"上：
//
//   1. 音乐：朋友圈里存的是 Meting 公共实例的地址（原来默认 api.i-meto.com）。
//      这类公共实例随时会挂——实测 api.i-meto.com 现在 TLS 握手直接被阻断，
//      于是一打开就报 "an audio error has occurred"。就算实例活着，它也可能
//      对 VIP / 无版权歌曲返回 403。
//
//   2. 封面：B 站（i*.hdslb.com）和网易云（p*.music.126.net）都做了防盗链，
//      App 的页面来源是 http://localhost，直连取图会被 403 掉，列表里就只剩灰块。
//
// 这里补两个不鉴权的公开端点（<audio>/<img> 没法带 x-api-token）：
//
//   GET /meting?server=&type=&id=   Meting 协议代理，多实例按序回退
//   GET /mm-image?url=              图片代理，域名白名单 + 按图源补 Referer
//
// 安全性靠参数白名单 + 主机白名单保证，不做成通用代理。

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/labstack/echo/v4"
)

const metingPath = "/meting"

// metingInstances 公共 Meting 实例，按可用性排序，前面的挂了自动用后面的。
// 只放 Meting 协议格式（?server=&type=&id=）的实例，参数形状不同的一律不收。
var metingInstances = []string{
	"https://api.injahow.cn/meting/",
	"https://api.qijieya.cn/meting/",
}

// metingClient 不跟重定向：302 的 Location 就是我们要的音频/图片真实地址，
// 跟过去反而会把 NAS 的出口带宽吃掉（音频几百 KB ~ 几 MB）。
var metingClient = &http.Client{
	Timeout: 12 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

// ---------- 解析结果缓存 ----------
//
// 音频 CDN 地址带签名且约 20 分钟过期，缓存 8 分钟既能省掉重复请求，
// 又不会把过期地址发给前端。

type metingCacheEntry struct {
	value   string
	expires time.Time
}

var (
	metingCacheMu sync.Mutex
	metingCache   = map[string]metingCacheEntry{}
	metingCacheOK = 8 * time.Minute
)

func metingCacheGet(key string) (string, bool) {
	metingCacheMu.Lock()
	defer metingCacheMu.Unlock()
	e, ok := metingCache[key]
	if !ok || time.Now().After(e.expires) {
		return "", false
	}
	return e.value, true
}

func metingCacheSet(key, value string) {
	metingCacheMu.Lock()
	defer metingCacheMu.Unlock()
	// 简单防膨胀：超过 512 条就整体丢掉重建，个人站点量级足够
	if len(metingCache) > 512 {
		metingCache = map[string]metingCacheEntry{}
	}
	metingCache[key] = metingCacheEntry{value: value, expires: time.Now().Add(metingCacheOK)}
}

// ---------- 工具 ----------

// absoluteOrigin 还原前端访问本服务时用的协议+主机。
// Caddy 在 8572 终止 TLS 后再转 8573 明文，所以 c.Scheme() 拿到的会是 http，
// 必须优先看 X-Forwarded-Proto，否则回给前端的地址会退化成 http。
func absoluteOrigin(c echo.Context) string {
	scheme := c.Request().Header.Get("X-Forwarded-Proto")
	if scheme == "" {
		if c.Request().TLS != nil {
			scheme = "https"
		} else {
			scheme = c.Scheme()
		}
	}
	host := c.Request().Header.Get("X-Forwarded-Host")
	if host == "" {
		host = c.Request().Host
	}
	if host == "" {
		return ""
	}
	return scheme + "://" + host
}

// rewriteToSelf 把实例返回的 url/pic/lrc 换成本服务的 /meting 地址。
// 这样浏览器后续取音频、歌词也走同一条多实例回退链，实例换了不用改历史数据。
func rewriteToSelf(origin, raw string) string {
	if origin == "" || raw == "" {
		return raw
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return raw
	}
	// 只改写 Meting 协议形态的地址，其它（网易云直链等）原样保留
	if !strings.Contains(u.RawQuery, "server=") || !strings.Contains(u.RawQuery, "type=") {
		return raw
	}
	return origin + metingPath + "?" + u.RawQuery
}

// metingRequest 向实例发一次请求，不跟重定向
func metingRequest(instance, server, typ, id string) (*http.Response, error) {
	u := instance + "?server=" + url.QueryEscape(server) +
		"&type=" + url.QueryEscape(typ) +
		"&id=" + url.QueryEscape(id)
	req, err := http.NewRequest(http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", mediaUA)
	req.Header.Set("Accept", "*/*")
	return metingClient.Do(req)
}

// metingFetchJSON 依次尝试各实例，返回第一份合法 JSON
func metingFetchJSON(server, typ, id string) ([]byte, error) {
	var lastErr error
	for _, inst := range metingInstances {
		resp, err := metingRequest(inst, server, typ, id)
		if err != nil {
			lastErr = err
			continue
		}
		body, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
		resp.Body.Close()
		if err != nil {
			lastErr = err
			continue
		}
		if resp.StatusCode != http.StatusOK || !json.Valid(body) {
			lastErr = errors.New("实例返回非 JSON")
			continue
		}
		return body, nil
	}
	if lastErr == nil {
		lastErr = errors.New("没有可用的音乐实例")
	}
	return nil, lastErr
}

// metingResolve 拿 type=url / type=pic 的真实地址：先看 302 的 Location，
// 再看 200 的 JSON 里有没有 url 字段。全部实例失败后返回错误。
func metingResolve(server, typ, id string) (string, error) {
	// 酷我有官方的免登录转换接口，直连比过公共实例可靠得多，优先用
	if server == "kuwo" && typ == "url" {
		if u, ok := kuwoPlayURL(id); ok {
			return u, nil
		}
	}

	// QQ 音乐：公共实例对 tencent 已经彻底失效（回 200 + HTML），
	// 直接走官方 vkey。失败说明是 VIP / 付费歌，交给下面的跨音源兜底。
	if server == "tencent" && typ == "url" {
		if u, ok := tencentPlayURL(id); ok {
			return u, nil
		}
		if u, ok := gdsFallbackForVIP(server, id); ok {
			return u, nil
		}
	}

	// 聚合音源（GD Studio）：一个接口背后换了多家曲库，VIP 歌曲也能出直链。
	// 它的 id 就是网易云的歌曲 id，所以播放地址、封面都直接从它这里换。
	if server == "gds" {
		if u, err := gdsResolve(typ, id); err == nil && u != "" {
			return u, nil
		}
		// 聚合挂了还能退回公共实例，至少不至於整条链路断掉
	}

	var lastErr error
	for _, inst := range metingInstances {
		resp, err := metingRequest(inst, server, typ, id)
		if err != nil {
			lastErr = err
			continue
		}
		switch resp.StatusCode {
		case http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther,
			http.StatusTemporaryRedirect, http.StatusPermanentRedirect:
			loc := resp.Header.Get("Location")
			resp.Body.Close()
			if loc != "" {
				return loc, nil
			}
			lastErr = errors.New("实例返回空重定向")
		case http.StatusOK:
			body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
			resp.Body.Close()
			// 有的实例返回 200 + JSON {"url": "..."}
			var j struct {
				URL string `json:"url"`
			}
			if json.Unmarshal(body, &j) == nil && j.URL != "" {
				return j.URL, nil
			}
			// 也有的直接 200 + 音频字节流，交给调用方回源
			if len(body) > 0 && strings.HasPrefix(resp.Header.Get("Content-Type"), "audio/") {
				return inst + "?server=" + url.QueryEscape(server) +
					"&type=" + url.QueryEscape(typ) +
					"&id=" + url.QueryEscape(id), nil
			}
			lastErr = errors.New("实例未返回音频地址")
		default:
			resp.Body.Close()
			lastErr = errors.New("实例返回 " + resp.Status)
		}
	}
	// 最后兜底：公共实例全挂（或这歌是 VIP，实例一律 403）时，
	// 用聚合音源按同一个 id 再换一次——gds 的 id 就是网易云 id，可以直接通用。
	if typ == "url" && server == "netease" {
		if u, err := gdsResolve("url", id); err == nil && u != "" {
			return u, nil
		}
	}
	if lastErr == nil {
		lastErr = errors.New("没有可用的音乐实例")
	}
	return "", lastErr
}

// kuwoPlayURL 酷我自家的转换接口，返回一个可直接播放的 mp3 地址。
// id 形如 MUSIC_228908；传纯数字也行，这里统一补前缀。
func kuwoPlayURL(id string) (string, bool) {
	rid := id
	if !strings.HasPrefix(rid, "MUSIC_") {
		rid = "MUSIC_" + rid
	}
	u := "https://antiserver.kuwo.cn/anti.s?type=convert_url&format=mp3&response=url&rid=" +
		url.QueryEscape(rid)
	req, err := http.NewRequest(http.MethodGet, u, nil)
	if err != nil {
		return "", false
	}
	req.Header.Set("User-Agent", mediaUA)
	req.Header.Set("Referer", "https://www.kuwo.cn/")
	resp, err := metingClient.Do(req)
	if err != nil {
		return "", false
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
	text := strings.TrimSpace(string(body))
	// 成功时就是一行纯地址；失败会返回错误文案
	if strings.HasPrefix(text, "http://") || strings.HasPrefix(text, "https://") {
		return text, true
	}
	return "", false
}

// tencentPlayURL QQ 音乐的官方 vkey 接口，免登录能拿免费歌的直链。
//
// 为什么不能靠公共 Meting 实例：实测它们对 tencent 的 type=url 已经一律回 200 +
// 一页 HTML（既不是 302 也不是 JSON），等于彻底废了。官方 vkey 反而一直稳定。
//
// 返回的 purl 是相对路径，要拼到 sip 的 CDN 域名上；实测 ws.stream.qqmusic.qq.com
// 支持 https 且接受 Range，所以统一走它，避免网页端混合内容被拦。
// 付费 / VIP 歌曲会返回 result=104003 + 空 purl，这时只能靠跨音源兜底。
func tencentPlayURL(id string) (string, bool) {
	payload := map[string]any{
		"req_0": map[string]any{
			"module": "vkey.GetVkeyServer",
			"method": "CgiGetVkey",
			"param": map[string]any{
				"guid":       "10000",
				"songmid":    []string{id},
				"songtype":   []int{0},
				"uin":        "0",
				"loginflag":  1,
				"platform":   "20",
			},
		},
	}
	buf, _ := json.Marshal(payload)
	req, err := http.NewRequest(http.MethodPost,
		"https://u.y.qq.com/cgi-bin/musicu.fcg", strings.NewReader(string(buf)))
	if err != nil {
		return "", false
	}
	req.Header.Set("User-Agent", mediaUA)
	req.Header.Set("Referer", "https://y.qq.com/")
	req.Header.Set("Content-Type", "application/json")

	resp, err := metingClient.Do(req)
	if err != nil {
		return "", false
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", false
	}
	var parsed struct {
		Req0 struct {
			Code int `json:"code"`
			Data struct {
				MidURLInfo []struct {
					Purl   string `json:"purl"`
					Result int    `json:"result"`
				} `json:"midurlinfo"`
			} `json:"data"`
		} `json:"req_0"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return "", false
	}
	for _, m := range parsed.Req0.Data.MidURLInfo {
		if m.Purl == "" {
			continue
		}
		return "https://ws.stream.qqmusic.qq.com/" + m.Purl, true
	}
	return "", false
}

// gdsPlayByKeyword 跨音源兜底：拿歌名+歌手去聚合音源另找一条能播的。
//
// 场景是 QQ 音乐的 VIP 歌——官方接口明确回"无权限"。但同一首歌在聚合音源
// （背后是网易云曲库）往往能出 320k 直链，所以搜一次换过去播。
// 只在原音源确定放不了时才调用，不会拖慢正常播放。
func gdsPlayByKeyword(name, artist string) (string, bool) {
	name = strings.TrimSpace(name)
	artist = strings.TrimSpace(artist)
	if name == "" {
		return "", false
	}

	// 先按歌名搜，不行再把歌手拼进去搜一次（歌名太普通时第一次会全是翻唱）
	trySearch := func(keyword string) (string, bool) {
		q := url.Values{}
		q.Set("types", "search")
		q.Set("source", gdsSource)
		q.Set("name", keyword)
		q.Set("count", "5")
		q.Set("pages", "1")
		body, err := gdsGet(q)
		if err != nil {
			return "", false
		}
		var list []struct {
			ID     string   `json:"id"`
			Name   string   `json:"name"`
			Artist []string `json:"artist"`
		}
		if err := json.Unmarshal(body, &list); err != nil {
			return "", false
		}

		// 歌手对得上的排前面，其余的按原顺序跟在后面。
		// 只挑一条很容易踩到翻唱 / DJ 版（它可能没版权，换不出地址），
		// 所以列一串候选，挨个试到能播为止。
		want := strings.ToLower(artist)
		matched := make([]string, 0, len(list))
		rest := make([]string, 0, len(list))
		byID := make(map[string]string, len(list))
		for _, s := range list {
			if s.ID == "" {
				continue
			}
			byID[s.ID] = s.Name
			joined := strings.ToLower(strings.Join(s.Artist, " / "))
			if want != "" && strings.Contains(joined, want) {
				matched = append(matched, s.ID)
			} else {
				rest = append(rest, s.ID)
			}
		}
		for _, id := range append(matched, rest...) {
			u, err := gdsResolve("url", id)
			if err == nil && u != "" {
				mediaMetaSet("gds", id, mediaMeta{Name: byID[id]})
				return u, true
			}
		}
		return "", false
	}

	if u, ok := trySearch(name); ok {
		return u, true
	}
	if artist != "" {
		return trySearch(name + " " + artist)
	}
	return "", false
}

// tencentSongInfo 按 songmid 取歌名/歌手/封面，用于重启后补元数据。
// （元数据缓存只在内存里，朋友圈里存的是老歌，冷启动时得能查回来）
func tencentSongInfo(id string) (name, artist, pic string, ok bool) {
	q := url.Values{}
	q.Set("songmid", id)
	q.Set("format", "json")

	req, err := http.NewRequest(http.MethodGet,
		"https://c.y.qq.com/v8/fcg-bin/fcg_play_single_song.fcg?"+q.Encode(), nil)
	if err != nil {
		return "", "", "", false
	}
	req.Header.Set("User-Agent", mediaUA)
	req.Header.Set("Referer", "https://y.qq.com/")

	resp, err := metingClient.Do(req)
	if err != nil {
		return "", "", "", false
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", "", "", false
	}
	var parsed struct {
		Data []struct {
			Name   string `json:"name"`
			Singer []struct {
				Name string `json:"name"`
			} `json:"singer"`
			Album struct {
				Mid string `json:"mid"`
			} `json:"album"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil || len(parsed.Data) == 0 {
		return "", "", "", false
	}
	s := parsed.Data[0]
	names := make([]string, 0, len(s.Singer))
	for _, a := range s.Singer {
		names = append(names, a.Name)
	}
	p := ""
	if s.Album.Mid != "" {
		p = "https://y.gtimg.cn/music/photo_new/T002R300x300M000" + s.Album.Mid + ".jpg"
	}
	return s.Name, strings.Join(names, " / "), p, s.Name != ""
}

// gdsFallbackForVIP 原音源确定放不了（VIP / 付费 / 版权）时，
// 用歌名+歌手去聚合音源另找一条能播的。
func gdsFallbackForVIP(server, id string) (string, bool) {
	meta, ok := mediaMetaGet(server, id)
	if !ok || meta.Name == "" {
		// 冷启动：缓存是空的，按音源各自的详情接口补一次
		var name, artist, pic string
		var found bool
		switch server {
		case "tencent":
			name, artist, pic, found = tencentSongInfo(id)
		default:
			name, artist, pic, found = neteaseSongInfo(id)
		}
		if !found {
			return "", false
		}
		meta = mediaMeta{Name: name, Artist: artist, Pic: pic}
		mediaMetaSet(server, id, meta)
	}
	return gdsPlayByKeyword(meta.Name, meta.Artist)
}

// neteaseOuterURL 网易云免登录直链，作为所有实例都失败后的最后一手。
// 免费歌返回 302 到 mp3 CDN；VIP / 无版权会 302 到 /404，要识别出来当失败。
func neteaseOuterURL(id string) (string, bool) {
	u := "https://music.163.com/song/media/outer/url?id=" + url.QueryEscape(id) + ".mp3"
	req, err := http.NewRequest(http.MethodGet, u, nil)
	if err != nil {
		return "", false
	}
	req.Header.Set("User-Agent", mediaUA)
	req.Header.Set("Referer", "https://music.163.com/")
	resp, err := metingClient.Do(req)
	if err != nil {
		return "", false
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
	loc := resp.Header.Get("Location")
	if loc == "" || strings.Contains(loc, "/404") {
		return "", false
	}
	return loc, true
}

// Meting Meting 协议代理：多实例按序回退，返回的地址全部改写成走本服务
//
//	@Tags     Memo
//	@Summary  音乐代理（Meting 协议）
//	@Param    server query string true  "netease / tencent / kugou ..."
//	@Param    type   query string true  "song / url / pic / lrc"
//	@Param    id     query string true  "歌曲ID / 歌单ID"
//	@Router   /meting [get]
/* ------------------------------------------------------------------ *
 * 聚合音源（GD Studio Music API）
 * 一个接口背后对接多家曲库，搜索/播放/封面/歌词都能给，
 * 而且 VIP 歌曲经常能直接拿到 320k 直链。
 * ------------------------------------------------------------------ */

const gdsAPIBase = "https://music-api.gdstudio.xyz/api.php"

// gdsSource 聚合音源默认走网易云曲库：它的 id 与网易云歌曲 id 一致，
// 出问题时还能顺手退回公共 Meting 实例。
const gdsSource = "netease"

func gdsGet(params url.Values) ([]byte, error) {
	if params.Get("source") == "" {
		params.Set("source", gdsSource)
	}
	req, err := http.NewRequest(http.MethodGet, gdsAPIBase+"?"+params.Encode(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", mediaUA)
	req.Header.Set("Accept", "application/json")
	resp, err := metingClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("聚合接口返回 %s", resp.Status)
	}
	return body, nil
}

// gdsResolve 取播放地址或封面地址
func gdsResolve(typ, id string) (string, error) {
	q := url.Values{}
	switch typ {
	case "url":
		q.Set("types", "url")
		q.Set("id", id)
		q.Set("br", "320")
	case "pic":
		q.Set("types", "pic")
		q.Set("id", id)
		q.Set("size", "300")
	default:
		return "", fmt.Errorf("聚合接口不支持 type=%s", typ)
	}

	body, err := gdsGet(q)
	if err != nil {
		return "", err
	}
	var j struct {
		URL    string `json:"url"`
		Detail string `json:"detail"`
	}
	if err := json.Unmarshal(body, &j); err != nil {
		return "", fmt.Errorf("聚合接口返回格式异常")
	}
	if j.URL == "" {
		if j.Detail != "" {
			return "", fmt.Errorf("聚合接口: %s", j.Detail)
		}
		return "", fmt.Errorf("聚合接口没有返回地址")
	}
	return j.URL, nil
}

// gdsLyric 取歌词正文
func gdsLyric(id string) (string, error) {
	q := url.Values{}
	q.Set("types", "lyric")
	q.Set("id", id)
	body, err := gdsGet(q)
	if err != nil {
		return "", err
	}
	var j struct {
		Lyric string `json:"lyric"`
	}
	if err := json.Unmarshal(body, &j); err != nil {
		return "", fmt.Errorf("聚合接口歌词格式异常")
	}
	return j.Lyric, nil
}

// buildLocalSong 自己拼一条 Meting 格式的播放信息。
//
// 为什么要自己拼：公共 Meting 实例不认识 gds / kuwo，给不出歌名和封面。
// 但用户刚在搜索列表里看到过这些信息，搜的时候已经存进 mediaMetaMap 了，
// 这里按 id 取回来即可。取不到就留空——至少歌能放。
func buildLocalSong(origin, server, id string) map[string]any {
	meta, ok := mediaMetaGet(server, id)
	if !ok || meta.Name == "" {
		// 缓存只在内存里，服务一重启就空了。老年份朋友圈里的歌还得能显示歌名，
		// 所以这里退回网易云歌曲详情（gds 的 id 和网易云通用）。
		if name, artist, pic, found := neteaseSongInfo(id); found {
			meta = mediaMeta{Name: name, Artist: artist, Pic: pic}
			mediaMetaSet(server, id, meta)
		}
	}

	pic := meta.Pic
	switch {
	case pic != "" && strings.HasPrefix(pic, "/"):
		pic = origin + pic
	case pic != "" && !strings.HasPrefix(pic, "http"):
		pic = origin + "/" + pic
	case pic == "" && server == "gds":
		// 聚合音源能按歌曲 id 现换封面，交给 /meting 的 pic 分支即可
		pic = origin + metingPath + "?server=gds&type=pic&id=" + url.QueryEscape(id)
	}

	esc := url.QueryEscape(server)
	escID := url.QueryEscape(id)
	return map[string]any{
		"name":   meta.Name,
		"artist": meta.Artist,
		"url":    origin + metingPath + "?server=" + esc + "&type=url&id=" + escID,
		"pic":    pic,
		"lrc":    origin + metingPath + "?server=" + esc + "&type=lrc&id=" + escID,
	}
}

func (m MemoHandler) Meting(c echo.Context) error {
	server := strings.ToLower(strings.TrimSpace(c.QueryParam("server")))
	typ := strings.ToLower(strings.TrimSpace(c.QueryParam("type")))
	id := strings.TrimSpace(c.QueryParam("id"))

	if server == "" || typ == "" || id == "" || len(id) > 128 || len(server) > 32 {
		return c.String(http.StatusBadRequest, "参数不完整")
	}
	// 平台白名单：这个端点不鉴权，不能让它变成任意网站的请求器
	switch server {
	case "netease", "tencent", "kugou", "kuwo", "xiami", "baidu", "migu", "gds":
	default:
		return c.String(http.StatusBadRequest, "不支持的音乐平台")
	}

	origin := absoluteOrigin(c)

	// 列表类：返回 JSON 数组，把里面的 url/pic/lrc 全部换成本服务地址
	switch typ {
	case "song":
		// 聚合音源 / 酷我公共实例不认识，元数据由搜索时缓存下来，这里自己拼
		if server == "gds" || server == "kuwo" {
			return c.JSON(http.StatusOK, []any{buildLocalSong(origin, server, id)})
		}
		fallthrough
	case "playlist", "album", "artist", "search", "name":
		body, err := metingFetchJSON(server, typ, id)
		if err != nil {
			m.base.log.Error().Msgf("音乐列表获取失败, server=%s type=%s id=%s err=%v", server, typ, id, err)
			return c.JSON(http.StatusBadGateway, []any{})
		}
		var list []map[string]any
		if err := json.Unmarshal(body, &list); err != nil {
			return c.JSON(http.StatusBadGateway, []any{})
		}
		for _, item := range list {
			for _, k := range []string{"url", "pic", "lrc"} {
				if s, ok := item[k].(string); ok {
					item[k] = rewriteToSelf(origin, s)
				}
			}
		}
		return c.JSON(http.StatusOK, list)

	case "url", "pic", "lrc":
		// 落到下面的解析逻辑

	default:
		return c.String(http.StatusBadRequest, "不支持的 type")
	}

	cacheKey := server + "|" + typ + "|" + id
	if v, ok := metingCacheGet(cacheKey); ok {
		// 歌词缓存的是正文本身，音频/图片缓存的是要跳转的地址，分开处理
		if typ == "lrc" {
			return c.String(http.StatusOK, v)
		}
		return redirectOrFetch(c, typ, v)
	}

	// 歌词是纯文本，走单独的取法：实例可能直接 200 返回正文，也可能 302 到别处
	if typ == "lrc" {
		text, err := metingFetchLRC(server, id)
		if err != nil {
			// 聚合音源的歌词接口不吃 Meting 实例那套，单独要一次
			if server == "gds" {
				if t, e := gdsLyric(id); e == nil && t != "" {
					metingCacheSet(cacheKey, t)
					return c.String(http.StatusOK, t)
				}
			}
			m.base.log.Error().Msgf("歌词获取失败, server=%s id=%s err=%v", server, id, err)
			// 没歌词不影响播放，返回空正文让播放器照常跑
			return c.String(http.StatusOK, "")
		}
		metingCacheSet(cacheKey, text)
		return c.String(http.StatusOK, text)
	}

	target, err := metingResolve(server, typ, id)
	if err != nil && typ == "url" {
		// 兜底一：聚合音源的 id 就是网易云歌曲 id，聚合挂了直接换网易云链路
		if server == "gds" {
			if t, e := metingResolve("netease", typ, id); e == nil && t != "" {
				target, err = t, nil
			}
		}
		// 兜底二：实例全挂时用网易云免登录直链
		if err != nil && (server == "netease" || server == "gds") {
			if loc, ok := neteaseOuterURL(id); ok {
				target, err = loc, nil
			}
		}
	}
	if err != nil {
		m.base.log.Error().Msgf("音乐地址解析失败, server=%s type=%s id=%s err=%v", server, typ, id, err)
		return c.String(http.StatusNotFound, "音源不可用")
	}

	// CDN 地址会过期，缓存窗口见 metingCacheOK
	metingCacheSet(cacheKey, target)
	return redirectOrFetch(c, typ, target)
}

// metingFetchLRC 取歌词正文：实例要么直接返回文本，要么 302 到 txt 地址
func metingFetchLRC(server, id string) (string, error) {
	var lastErr error
	for _, inst := range metingInstances {
		resp, err := metingRequest(inst, server, "lrc", id)
		if err != nil {
			lastErr = err
			continue
		}
		switch resp.StatusCode {
		case http.StatusOK:
			body, _ := io.ReadAll(io.LimitReader(resp.Body, 512<<10))
			resp.Body.Close()
			if len(body) > 0 {
				return string(body), nil
			}
			lastErr = errors.New("歌词为空")
		case http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther,
			http.StatusTemporaryRedirect, http.StatusPermanentRedirect:
			loc := resp.Header.Get("Location")
			resp.Body.Close()
			if loc == "" {
				lastErr = errors.New("歌词跳转为空")
				continue
			}
			text, err := metingReadText(loc)
			if err == nil && text != "" {
				return text, nil
			}
			lastErr = err
		default:
			resp.Body.Close()
			lastErr = errors.New("实例返回 " + resp.Status)
		}
	}
	if lastErr == nil {
		lastErr = errors.New("没有可用的音乐实例")
	}
	return "", lastErr
}

// redirectOrFetch 音频/图片用 302 交给浏览器直连 CDN，省掉 NAS 的出口流量。
// 少数图床不吃 302（需要带 Referer），这时回源取字节流。
func redirectOrFetch(c echo.Context, typ, target string) error {
	if typ == "url" {
		return c.Redirect(http.StatusFound, upgradeToHTTPS(target))
	}
	// 图片：先试着让浏览器直连，但 B 站/网易云图床有防盗链，
	// 直接 302 过去大概率 403，所以图片统一回源
	return c.Redirect(http.StatusFound, mmImagePath(target))
}

// upgradeToHTTPS 把网易云 CDN 的 http 地址升成 https。
// 网页端是 https 的，音频要是走 http 会被浏览器按混合内容拦掉（表现为 audio error），
// App 里虽然开了 allowMixedContent，但没有理由不用 https。
func upgradeToHTTPS(raw string) string {
	if !strings.HasPrefix(raw, "http://") {
		return raw
	}
	host := raw[len("http://"):]
	if i := strings.IndexAny(host, "/?#"); i >= 0 {
		host = host[:i]
	}
	switch {
	case strings.HasSuffix(host, "music.126.net"),
		strings.HasSuffix(host, "126.net"),
		strings.HasSuffix(host, "hdslb.com"):
		return "https://" + raw[len("http://"):]
	}
	return raw
}

func metingReadText(raw string) (string, error) {
	req, err := http.NewRequest(http.MethodGet, raw, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", mediaUA)
	resp, err := metingClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", err
	}
	return string(body), nil
}

// mmImagePath 拼一个走本服务图片代理的地址
func mmImagePath(raw string) string {
	return mmImagePathPrefix + url.QueryEscape(raw)
}

const mmImagePathPrefix = "/mm-image?url="
