package handler

// 音乐搜索的多音源实现 + 抗限流保护。
//
// 起因：连续点击搜索十几次之后，网易云会直接返回 code=406（反爬），
// 用户看到的就是"搜索失败：网易云返回 code=406"；偶尔还会因为上游拖太久，
// 前端等到超时，报 Failed to fetch。
//
// 这里的策略分三层：
//   1. 结果缓存 —— 同一个关键词 10 分钟内不再打上游，重复点击直接命中；
//   2. 单飞 —— 同一个关键词并发请求只发一次，其它请求等同一份结果；
//   3. 多端点回退 —— 每个平台都写多套搜索接口，一套被限流就换下一套。
// 另外每个用户有最小搜索间隔，太快就直接回"操作太快"，不把无效请求打到上游。

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ---------- 平台定义 ----------

// mediaPlatform 描述一个可搜索的音源。
type mediaPlatform struct {
	Key   string // 前端传的 platform
	Label string // 界面显示名
	// Server 是 Meting 协议里的 server 名，播放时要用它
	Server string
	// Search 依次尝试，前一个失败换下一个
	Search []func(keyword string) ([]mediaSearchItem, error)
}

// mediaPlatforms 顺序即界面上音源标签的排列顺序。
var mediaPlatforms = []*mediaPlatform{
	{
		Key:    "netease",
		Label:  "网易云",
		Server: "netease",
		// 8 条冗余：6 组域名×路径（限流按域名算，换域名就能绕开）
		// + 2 个公共 Meting 实例的搜索
		Search: []func(string) ([]mediaSearchItem, error){
			searchNeteaseEndpoints,
			searchNeteaseMeting,
		},
	},
	{
		Key:    "tencent",
		Label:  "QQ音乐",
		Server: "tencent",
		// 8 条冗余：musicu.fcg 官方桌面端 + 3 条 soso 老接口
		// + smartbox 输入提示接口 + 公共 Meting 实例
		Search: []func(string) ([]mediaSearchItem, error){
			searchTencentMusic,    // u.y.qq.com musicu.fcg
			searchTencentSoso,     // c.y.qq.com / shc.y.qq.com 的 soso 三域名
			searchTencentSmartbox, // splcloud smartbox
			searchTencentMeting,   // 公共实例
		},
	},
	{
		Key:    "gds",
		Label:  "聚合",
		Server: "gds",
		// 聚合音源：一个接口背后对接多家曲库，VIP 歌曲也能出 320k 直链。
		// 它自己挂了就退回网易云直连（id 是通用的，可以无缝换）
		Search: []func(string) ([]mediaSearchItem, error){
			searchGdsMusic,
			searchNeteaseEndpoints,
		},
	},
	// 酷我（searchKuwoMusic / kuwoPlayURL）的搜索和播放地址都是通的，
	// 唯一的问题是它自己的歌曲信息接口（songinfoandlrc）现在一律返回 301，
	// 导致播放器拿不到歌名封面。元数据现在由"搜索时缓存 + 播放时回读"补上了，
	// 但酷我的 id（MUSIC_xxx）和网易云不通用，封面补不了，暂时不进列表。
}

func mediaPlatformByKey(key string) *mediaPlatform {
	for _, p := range mediaPlatforms {
		if p.Key == key {
			return p
		}
	}
	return nil
}

// MediaPlatformVO 给前端列音源用
type MediaPlatformVO struct {
	Key   string `json:"key"`
	Label string `json:"label"`
}

// MediaPlatforms 返回可用音源列表
func MediaPlatforms() []MediaPlatformVO {
	out := make([]MediaPlatformVO, 0, len(mediaPlatforms))
	for _, p := range mediaPlatforms {
		out = append(out, MediaPlatformVO{Key: p.Key, Label: p.Label})
	}
	return out
}

// ---------- 缓存 + 单飞 + 限流 ----------

type mediaCacheEntry struct {
	items   []mediaSearchItem
	expires time.Time
}

var (
	mediaCacheMu sync.Mutex
	mediaCache   = map[string]mediaCacheEntry{}
	mediaCacheTTL = 10 * time.Minute

	// inflight：同一个 key 的并发请求只真正打上游一次
	mediaInflightMu sync.Mutex
	mediaInflight   = map[string]*mediaCall{}
)

type mediaCall struct {
	done  chan struct{}
	items []mediaSearchItem
	err   error
}

func mediaCacheGet(key string) ([]mediaSearchItem, bool) {
	mediaCacheMu.Lock()
	defer mediaCacheMu.Unlock()
	e, ok := mediaCache[key]
	if !ok || time.Now().After(e.expires) {
		return nil, false
	}
	return e.items, true
}

func mediaCacheSet(key string, items []mediaSearchItem) {
	mediaCacheMu.Lock()
	defer mediaCacheMu.Unlock()
	if len(mediaCache) > 400 {
		mediaCache = map[string]mediaCacheEntry{}
	}
	mediaCache[key] = mediaCacheEntry{items: items, expires: time.Now().Add(mediaCacheTTL)}
}

// mediaSearchOnce 单飞：同一 key 的并发调用共享一次上游请求
func mediaSearchOnce(key string, fn func() ([]mediaSearchItem, error)) ([]mediaSearchItem, error) {
	mediaInflightMu.Lock()
	if c, ok := mediaInflight[key]; ok {
		mediaInflightMu.Unlock()
		<-c.done
		return c.items, c.err
	}
	c := &mediaCall{done: make(chan struct{})}
	mediaInflight[key] = c
	mediaInflightMu.Unlock()

	defer func() {
		mediaInflightMu.Lock()
		delete(mediaInflight, key)
		mediaInflightMu.Unlock()
		close(c.done)
	}()

	c.items, c.err = fn()
	return c.items, c.err
}

// 每个用户的最小搜索间隔。设成 1.2s：连点也不会把上游打爆，
// 正常使用（换个词再搜）几乎无感。
const mediaSearchMinInterval = 1200 * time.Millisecond

var (
	mediaLastMu sync.Mutex
	mediaLast   = map[string]time.Time{}
)

// mediaRateLimited 返回还需要等多久（0 表示可以搜）
func mediaRateLimited(who string) time.Duration {
	if who == "" {
		return 0
	}
	mediaLastMu.Lock()
	defer mediaLastMu.Unlock()
	now := time.Now()
	if last, ok := mediaLast[who]; ok {
		if wait := mediaSearchMinInterval - now.Sub(last); wait > 0 {
			return wait
		}
	}
	// 简单防膨胀
	if len(mediaLast) > 2000 {
		mediaLast = map[string]time.Time{}
	}
	mediaLast[who] = now
	return 0
}

// ---------- 网易云：域名 × 路径 多组合 ----------
//
// 网易云的搜索接口不是"一条会挂"，而是"某条会被限流"。同一个接口挂在不同域名
// 下（music.163.com / interface.music.163.com / interface3.music.163.com），
// 限流是分域名算的，所以这里把域名×路径的 6 种组合依次试一遍，
// 再加上公共 Meting 实例的搜索，一共 8 条冗余。任一条通就不往下走。

type neteaseEndpoint struct {
	host string
	path string
}

var neteaseSearchEndpoints = []neteaseEndpoint{
	{"https://music.163.com", "/api/search/get/web"},
	{"https://music.163.com", "/api/cloudsearch/pc"},
	{"https://interface.music.163.com", "/api/search/get/web"},
	{"https://interface.music.163.com", "/api/cloudsearch/pc"},
	{"https://interface3.music.163.com", "/api/search/get/web"},
	{"https://interface3.music.163.com", "/api/cloudsearch/pc"},
}

// neteaseSearchAt 打一条网易云搜索接口。/api/search/get/web 和
// /api/cloudsearch/pc 的表单参数与返回结构完全一致，所以共用一份实现。
func neteaseSearchAt(host, path, keyword string) ([]mediaSearchItem, error) {
	form := url.Values{}
	form.Set("s", keyword)
	form.Set("type", "1") // 1=单曲
	form.Set("offset", "0")
	form.Set("limit", strconv.Itoa(mediaMaxResult))
	form.Set("total", "true")

	req, err := http.NewRequest(http.MethodPost, host+path, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", mediaUA)
	req.Header.Set("Referer", "https://music.163.com/")
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	// appver 是网易云 Web 端要求的必备 cookie，缺了会返回 400/空结果
	req.Header.Set("Cookie", "appver=8.7.01; os=pc")

	resp, err := mediaClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	var parsed neteaseSearchResp
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, fmt.Errorf("网易云返回格式异常")
	}
	if parsed.Code != 200 {
		return nil, fmt.Errorf("网易云返回 code=%d", parsed.Code)
	}
	items := neteaseItemsFromSongs(parsed.Result.Songs)
	if len(items) == 0 {
		return nil, fmt.Errorf("网易云没有结果")
	}
	return items, nil
}

// searchNeteaseEndpoints 把 6 种域名×路径组合依次试一遍
func searchNeteaseEndpoints(keyword string) ([]mediaSearchItem, error) {
	var lastErr error
	for _, ep := range neteaseSearchEndpoints {
		items, err := neteaseSearchAt(ep.host, ep.path, keyword)
		if err == nil && len(items) > 0 {
			return items, nil
		}
		if err != nil {
			lastErr = err
		}
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("网易云所有域名都没有结果")
	}
	return nil, lastErr
}

// parseMetingSearch 解析 Meting 协议 type=search 返回的数组。
// 条目形如 {"name","artist","url","pic","lrc"}，歌曲 id 藏在 url 的 id 参数里。
func parseMetingSearch(body []byte, server string) ([]mediaSearchItem, error) {
	var list []struct {
		Name   string `json:"name"`
		Artist string `json:"artist"`
		URL    string `json:"url"`
		Pic    string `json:"pic"`
	}
	if err := json.Unmarshal(body, &list); err != nil {
		return nil, fmt.Errorf("音乐实例搜索返回格式异常")
	}
	items := make([]mediaSearchItem, 0, len(list))
	for _, it := range list {
		if it.Name == "" {
			continue
		}
		id := ""
		if u, err := url.Parse(it.URL); err == nil {
			id = u.Query().Get("id")
		}
		if id == "" {
			continue
		}
		// 实例给的 pic 是它自己域名下的中转地址，我们的图片代理白名单不收，
		// 留着只会显示裂图，统一丢掉，后面用网易云 id 批量换真封面
		items = append(items, mediaSearchItem{
			ID:     id,
			Title:  it.Name,
			Sub:    strings.ReplaceAll(it.Artist, "/", " / "),
			Server: server,
		})
	}
	if len(items) == 0 {
		return nil, fmt.Errorf("音乐实例没有结果")
	}
	if server == "netease" {
		fillNeteaseCovers(items)
	}
	return items, nil
}

// searchNeteaseMeting 用公共 Meting 实例搜索（第 7、8 条冗余）。
// 不是所有实例都开了 type=search，不支持的会回 {"error":"unknown type"}，
// 这里靠"解析不出数组就算失败"自动跳过。
func searchNeteaseMeting(keyword string) ([]mediaSearchItem, error) {
	return searchViaMetingInstances("netease", keyword)
}

// searchViaMetingInstances 依次问各公共实例，谁能搜就用谁的结果
func searchViaMetingInstances(server, keyword string) ([]mediaSearchItem, error) {
	var lastErr error
	for _, inst := range metingInstances {
		u := inst + "?server=" + url.QueryEscape(server) +
			"&type=search&id=" + url.QueryEscape(keyword)
		req, err := http.NewRequest(http.MethodGet, u, nil)
		if err != nil {
			lastErr = err
			continue
		}
		req.Header.Set("User-Agent", mediaUA)
		resp, err := mediaClient.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		resp.Body.Close()
		if err != nil {
			lastErr = err
			continue
		}
		items, err := parseMetingSearch(body, server)
		if err == nil && len(items) > 0 {
			return items, nil
		}
		if err != nil {
			lastErr = err
		}
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("音乐实例不支持搜索")
	}
	return nil, lastErr
}

// ---------- QQ 音乐 ----------

type tencentSearchResp struct {
	Req1 struct {
		Code int `json:"code"`
		Data struct {
			Body struct {
				Song struct {
					List []tencentSong `json:"list"`
				} `json:"song"`
			} `json:"body"`
		} `json:"data"`
	} `json:"req_1"`
}

type tencentSong struct {
	Mid    string `json:"mid"`
	Name   string `json:"name"`
	Title  string `json:"title"`
	Interval int  `json:"interval"`
	Pay struct {
		PayPlay  int `json:"pay_play"`
		PayDownload int `json:"pay_download"`
	} `json:"pay"`
	File struct {
		Size320MP3 int `json:"size_320mp3"`
	} `json:"file"`
	Singer []struct {
		Name string `json:"name"`
	} `json:"singer"`
	Album struct {
		Mid  string `json:"mid"`
		Name string `json:"name"`
	} `json:"album"`
}

// searchTencentMusic 用官方 Web 端的 musicu.fcg，返回字段完整（含 album.mid，能拼封面）
func searchTencentMusic(keyword string) ([]mediaSearchItem, error) {
	payload := map[string]any{
		"req_1": map[string]any{
			"method": "DoSearchForQQMusicDesktop",
			"module": "music.search.SearchCgiService",
			"param": map[string]any{
				"num_per_page": mediaMaxResult,
				"page_num":     1,
				"query":        keyword,
				"search_type":  0,
			},
		},
	}
	buf, _ := json.Marshal(payload)
	req, err := http.NewRequest(http.MethodPost,
		"https://u.y.qq.com/cgi-bin/musicu.fcg", strings.NewReader(string(buf)))
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", mediaUA)
	req.Header.Set("Referer", "https://y.qq.com/")
	req.Header.Set("Content-Type", "application/json")

	resp, err := mediaClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 6<<20))
	if err != nil {
		return nil, err
	}
	var parsed tencentSearchResp
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, fmt.Errorf("QQ音乐返回格式异常")
	}
	if parsed.Req1.Code != 0 {
		return nil, fmt.Errorf("QQ音乐返回 code=%d", parsed.Req1.Code)
	}
	list := parsed.Req1.Data.Body.Song.List
	items := make([]mediaSearchItem, 0, len(list))
	for _, s := range list {
		if s.Mid == "" {
			continue
		}
		name := s.Name
		if name == "" {
			name = s.Title
		}
		names := make([]string, 0, len(s.Singer))
		for _, a := range s.Singer {
			names = append(names, a.Name)
		}
		cover := ""
		if s.Album.Mid != "" {
			// QQ 的封面按专辑 mid 拼，T002 = 专辑图，300x300
			cover = "https://y.gtimg.cn/music/photo_new/T002R300x300M000" + s.Album.Mid + ".jpg"
		}
		note := ""
		if s.Interval > 0 {
			note = fmt.Sprintf("%d:%02d", s.Interval/60, s.Interval%60)
		}
		items = append(items, mediaSearchItem{
			ID:     s.Mid,
			Title:  name,
			Sub:    strings.Join(names, " / "),
			Cover:  cover,
			Note:   note,
			Server: "tencent",
			Vip:    s.Pay.PayPlay != 0,
		})
	}
	if len(items) == 0 {
		return nil, fmt.Errorf("QQ音乐没有结果")
	}
	return items, nil
}

// ---------- QQ 音乐备用端点：soso 系列 ----------
//
// soso 是 QQ 音乐的搜索老接口，三个域名（c.y.qq.com / shc.y.qq.com）都能用，
// 返回 data.song.list[]，字段名是 songmid / songname 那一套（和 musicu.fcg 不同）。
// musicu.fcg 被限流或者改协议时，这几条通常还活着。

var tencentSosoHosts = []string{
	"https://c.y.qq.com/soso/fcgi-bin/client_search_cp",
	"https://c.y.qq.com/soso/fcgi-bin/search_for_qq_cp",
	"https://shc.y.qq.com/soso/fcgi-bin/search_for_qq_cp",
}

type tencentSosoResp struct {
	Code int `json:"code"`
	Data struct {
		Song struct {
			List []struct {
				SongMid  string `json:"songmid"`
				SongName string `json:"songname"`
				Interval int    `json:"interval"`
				AlbumMid string `json:"albummid"`
				AlbumName string `json:"albumname"`
				Singer   []struct {
					Name string `json:"name"`
				} `json:"singer"`
				Pay struct {
					PayPlay int `json:"payplay"`
				} `json:"pay"`
			} `json:"list"`
		} `json:"song"`
	} `json:"data"`
}

func searchTencentSosoAt(endpoint, keyword string) ([]mediaSearchItem, error) {
	q := url.Values{}
	q.Set("p", "1")
	q.Set("n", strconv.Itoa(mediaMaxResult))
	q.Set("w", keyword)
	q.Set("format", "json")

	req, err := http.NewRequest(http.MethodGet, endpoint+"?"+q.Encode(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", mediaUA)
	req.Header.Set("Referer", "https://y.qq.com/")

	resp, err := mediaClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 6<<20))
	if err != nil {
		return nil, err
	}
	var parsed tencentSosoResp
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, fmt.Errorf("QQ音乐 soso 接口返回格式异常")
	}
	if parsed.Code != 0 {
		return nil, fmt.Errorf("QQ音乐 soso 接口返回 code=%d", parsed.Code)
	}
	list := parsed.Data.Song.List
	items := make([]mediaSearchItem, 0, len(list))
	for _, s := range list {
		if s.SongMid == "" {
			continue
		}
		names := make([]string, 0, len(s.Singer))
		for _, a := range s.Singer {
			names = append(names, a.Name)
		}
		cover := ""
		if s.AlbumMid != "" {
			cover = "https://y.gtimg.cn/music/photo_new/T002R300x300M000" + s.AlbumMid + ".jpg"
		}
		note := ""
		if s.Interval > 0 {
			note = fmt.Sprintf("%d:%02d", s.Interval/60, s.Interval%60)
		}
		items = append(items, mediaSearchItem{
			ID:     s.SongMid,
			Title:  s.SongName,
			Sub:    strings.Join(names, " / "),
			Cover:  cover,
			Note:   note,
			Server: "tencent",
			Vip:    s.Pay.PayPlay != 0,
		})
	}
	if len(items) == 0 {
		return nil, fmt.Errorf("QQ音乐 soso 接口没有结果")
	}
	return items, nil
}

// searchTencentSoso 三条 soso 域名依次试
func searchTencentSoso(keyword string) ([]mediaSearchItem, error) {
	var lastErr error
	for _, ep := range tencentSosoHosts {
		items, err := searchTencentSosoAt(ep, keyword)
		if err == nil && len(items) > 0 {
			return items, nil
		}
		if err != nil {
			lastErr = err
		}
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("QQ音乐 soso 全部没有结果")
	}
	return nil, lastErr
}

// searchTencentMeting QQ 音乐的最后一条冗余：公共实例搜索
func searchTencentMeting(keyword string) ([]mediaSearchItem, error) {
	return searchViaMetingInstances("tencent", keyword)
}

// ---------- 聚合音源（GD Studio）----------
//
// 一个接口背后对接多家曲库，VIP 歌曲经常能直接给 320k 直链，
// 这是八个网易云接口都拿不到 VIP 时的终极手段。
// 它只支持 source=netease / joox，id 与网易云歌曲 id 一致。

type gdsSearchItem struct {
	ID     string   `json:"id"`
	Name   string   `json:"name"`
	Artist []string `json:"artist"`
	Album  string   `json:"album"`
	PicID  string   `json:"pic_id"`
	URLID  string   `json:"url_id"`
}

// fillNeteaseCovers 给条目批量补封面。
//
// 聚合音源和 Meting 实例的搜索结果里，封面要么是别人的中转地址（我们的图片代理
// 白名单不收），要么干脆没有。但它们的 id 就是网易云歌曲 id，直接拿
// /api/song/detail 批量换一次 picUrl 最稳，一次请求覆盖 20 首。
func fillNeteaseCovers(items []mediaSearchItem) {
	ids := make([]int64, 0, len(items))
	for _, it := range items {
		if it.Cover != "" {
			continue
		}
		if n, err := strconv.ParseInt(it.ID, 10, 64); err == nil && n > 0 {
			ids = append(ids, n)
		}
	}
	if len(ids) == 0 {
		return
	}
	covers := neteaseSongCovers(ids)
	for i := range items {
		if items[i].Cover != "" {
			continue
		}
		if n, err := strconv.ParseInt(items[i].ID, 10, 64); err == nil {
			if c, ok := covers[n]; ok {
				items[i].Cover = c
			}
		}
	}
}

func searchGdsMusic(keyword string) ([]mediaSearchItem, error) {
	q := url.Values{}
	q.Set("types", "search")
	q.Set("source", gdsSource)
	q.Set("name", keyword)
	q.Set("count", strconv.Itoa(mediaMaxResult))
	q.Set("pages", "1")

	body, err := gdsGet(q)
	if err != nil {
		return nil, err
	}
	var list []gdsSearchItem
	if err := json.Unmarshal(body, &list); err != nil {
		return nil, fmt.Errorf("聚合音源返回格式异常")
	}
	items := make([]mediaSearchItem, 0, len(list))
	for _, s := range list {
		if s.ID == "" || s.Name == "" {
			continue
		}
		items = append(items, mediaSearchItem{
			ID:     s.ID,
			Title:  s.Name,
			Sub:    strings.Join(s.Artist, " / "),
			Note:   s.Album,
			Server: "gds",
		})
	}
	if len(items) == 0 {
		return nil, fmt.Errorf("聚合音源没有结果")
	}
	fillNeteaseCovers(items)
	return items, nil
}

type tencentSmartboxResp struct {
	Code int `json:"code"`
	Data struct {
		Song struct {
			ItemList []struct {
				Mid    string `json:"mid"`
				Name   string `json:"name"`
				Singer string `json:"singer"`
			} `json:"itemlist"`
		} `json:"song"`
	} `json:"data"`
}

// searchTencentSmartbox 备用端点：条数少、没有封面，但极稳
func searchTencentSmartbox(keyword string) ([]mediaSearchItem, error) {
	q := url.Values{}
	q.Set("key", keyword)
	q.Set("format", "json")
	q.Set("g_tk", "5381")
	q.Set("loginUin", "0")
	q.Set("hostUin", "0")
	q.Set("inCharset", "utf8")
	q.Set("outCharset", "utf-8")
	q.Set("notice", "0")
	q.Set("platform", "yqq")
	q.Set("needNewCode", "0")

	req, err := http.NewRequest(http.MethodGet,
		"https://c.y.qq.com/splcloud/fcgi-bin/smartbox_new.fcg?"+q.Encode(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", mediaUA)
	req.Header.Set("Referer", "https://y.qq.com/")

	resp, err := mediaClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return nil, err
	}
	var parsed tencentSmartboxResp
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, fmt.Errorf("QQ音乐备用接口返回格式异常")
	}
	items := make([]mediaSearchItem, 0, len(parsed.Data.Song.ItemList))
	for _, s := range parsed.Data.Song.ItemList {
		if s.Mid == "" {
			continue
		}
		items = append(items, mediaSearchItem{
			ID: s.Mid, Title: s.Name, Sub: s.Singer, Server: "tencent",
		})
	}
	if len(items) == 0 {
		return nil, fmt.Errorf("QQ音乐备用接口没有结果")
	}
	return items, nil
}

// ---------- 酷我 ----------

// 酷我搜索返回的是单引号包裹的伪 JSON，得先转成标准 JSON 再解析。
var kuwoSingleQuote = regexp.MustCompile(`'([^']*)'\s*:`)

type kuwoResp struct {
	AbsList []struct {
		MusicRid string `json:"MUSICRID"` // 形如 MUSIC_228908
		Name     string `json:"SONGNAME"`
		Artist   string `json:"ARTIST"`
		Album    string `json:"ALBUM"`
		Duration string `json:"DURATION"` // 秒
		Format   string `json:"FORMATS"`
	} `json:"abslist"`
}

// kuwoFixJSON 把 {'a':'b','c':'d'} 这种转成 {"a":"b","c":"d"}
func kuwoFixJSON(raw string) string {
	s := strings.TrimSpace(raw)
	// 键上的单引号：'KEY':  -> "KEY":
	s = kuwoSingleQuote.ReplaceAllString(s, `"$1":`)
	// 值上的单引号：把 ' 换成 "，但已转义/在双引号内的不动。
	// 酷我返回的值里不会出现双引号，直接全局替换是安全的。
	s = strings.ReplaceAll(s, `"`, "\x00") // 先把已有的双引号占位
	s = strings.ReplaceAll(s, `'`, `"`)
	s = strings.ReplaceAll(s, "\x00", `"`)
	return s
}

func searchKuwoMusic(keyword string) ([]mediaSearchItem, error) {
	q := url.Values{}
	q.Set("all", keyword)
	q.Set("ft", "music")
	q.Set("itemset", "web_2013")
	q.Set("client", "kt")
	q.Set("pn", "0")
	q.Set("rn", strconv.Itoa(mediaMaxResult))
	q.Set("rformat", "json")
	q.Set("encoding", "utf8")

	req, err := http.NewRequest(http.MethodGet, "http://search.kuwo.cn/r.s?"+q.Encode(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", mediaUA)
	req.Header.Set("Referer", "http://www.kuwo.cn/")

	resp, err := mediaClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	var parsed kuwoResp
	if err := json.Unmarshal([]byte(kuwoFixJSON(string(body))), &parsed); err != nil {
		return nil, fmt.Errorf("酷我返回格式异常")
	}
	items := make([]mediaSearchItem, 0, len(parsed.AbsList))
	for _, s := range parsed.AbsList {
		rid := s.MusicRid
		if rid == "" {
			continue
		}
		name := stripSearchHTML(s.Name)
		if name == "" {
			continue
		}
		note := ""
		if sec, e := strconv.Atoi(strings.TrimSpace(s.Duration)); e == nil && sec > 0 {
			note = fmt.Sprintf("%d:%02d", sec/60, sec%60)
		}
		items = append(items, mediaSearchItem{
			ID:     rid,
			Title:  name,
			Sub:    stripSearchHTML(s.Artist),
			Note:   note,
			Server: "kuwo",
		})
	}
	if len(items) == 0 {
		return nil, fmt.Errorf("酷我没有结果")
	}
	return items, nil
}

// ---------- 统一入口 ----------

// searchMediaByPlatform 带缓存和单飞的搜索
func searchMediaByPlatform(platform *mediaPlatform, keyword string, kind string) ([]mediaSearchItem, error) {
	cacheKey := kind + "|" + platform.Key + "|" + strings.ToLower(keyword)
	if items, ok := mediaCacheGet(cacheKey); ok {
		return items, nil
	}
	return mediaSearchOnce(cacheKey, func() ([]mediaSearchItem, error) {
		var lastErr error
		for _, fn := range platform.Search {
			items, err := fn(keyword)
			if err == nil && len(items) > 0 {
				// 统一补上 server，前端选中后直接拿去播放
				for i := range items {
					if items[i].Server == "" {
						items[i].Server = platform.Server
					}
					// 记下歌名/歌手/封面：有些音源（聚合、酷我）的播放接口
					// 只认 ID，拿不到元数据，播放器就会显示一条空白。
					// 搜索时顺手存一份，播放时按 ID 找回来。
					mediaMetaSet(items[i].Server, items[i].ID, mediaMeta{
						Name:   items[i].Title,
						Artist: items[i].Sub,
						Pic:    items[i].Cover,
					})
				}
				mediaCacheSet(cacheKey, items)
				return items, nil
			}
			if err != nil {
				lastErr = err
			}
		}
		if lastErr == nil {
			lastErr = fmt.Errorf("没有搜到结果")
		}
		return nil, lastErr
	})
}

/* ------------------------------------------------------------------ *
 * 元数据缓存：搜索时写入，播放时兜底
 * ------------------------------------------------------------------ */

type mediaMeta struct {
	Name   string
	Artist string
	Pic    string
}

var (
	mediaMetaMu  sync.RWMutex
	mediaMetaMap = map[string]mediaMeta{}
)

func mediaMetaKey(server, id string) string {
	return server + "|" + id
}

func mediaMetaSet(server, id string, meta mediaMeta) {
	if server == "" || id == "" {
		return
	}
	mediaMetaMu.Lock()
	defer mediaMetaMu.Unlock()
	// 简单封顶，避免长时间运行后无限增长
	if len(mediaMetaMap) > 5000 {
		mediaMetaMap = map[string]mediaMeta{}
	}
	mediaMetaMap[mediaMetaKey(server, id)] = meta
}

func mediaMetaGet(server, id string) (mediaMeta, bool) {
	mediaMetaMu.RLock()
	defer mediaMetaMu.RUnlock()
	m, ok := mediaMetaMap[mediaMetaKey(server, id)]
	return m, ok
}
