package handler

import (
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/labstack/echo/v4"
)

// 音乐 / 视频搜索。
//
// 背景：编辑器里插入音乐只能填「平台 + 类型 + ID」，插入视频只能粘贴 B 站/YouTube 链接，
// 用户得先去别的站点查到 ID 再回来填。这里补一个服务端搜索代理，把 ID 直接选出来。
//
// 为什么要放在后端：
//   1. 网易云和 B 站都对来源（Referer / UA）有校验，浏览器直连会被拦；
//   2. B 站搜索接口要求 WBI 签名（w_rid + wts），必须服务端算；
//   3. 前端直连会暴露第三方接口，也绕不开跨域。
//
// 合规提醒：这两个都是各平台的 Web 端非公开接口，仅供个人自建部署使用。
// 对外提供服务或商用请改走官方开放平台。
const (
	mediaUA        = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/124.0.0.0 Safari/537.36"
	mediaTimeout   = 10 * time.Second
	mediaMaxResult = 20
)

// mediaSearchItem 是给前端列表用的统一结构，音乐和视频共用。
type mediaSearchItem struct {
	ID    string `json:"id"`              // 音乐：网易云歌曲ID；视频：BV号
	Title string `json:"title"`           //
	Sub   string `json:"sub,omitempty"`   // 音乐：歌手；视频：UP主
	Cover string `json:"cover,omitempty"` // 封面图
	Note  string `json:"note,omitempty"`  // 时长 / 播放量等次要信息
	URL   string `json:"url,omitempty"`   // 视频：可直接用于 iframe 的播放地址
	// 音乐专用：VIP / 付费 / 已下架。前端据此打个标记——
	// 这类歌能搜到，但第三方音源多半取不到流，提前告知比让用户点了再报错好。
	Vip bool `json:"vip,omitempty"`
	// Server 是 Meting 协议的 server 名（netease / tencent / kuwo ...），
	// 前端选中后直接用作播放参数，不用再猜是哪家音源。
	Server string `json:"server,omitempty"`
}

// mediaClient 带 Cookie 罐：B 站的搜索接口在没有任何 Cookie 时会返回一张反爬拦截页（HTML），
// 而不是 JSON。先访问一次 www.bilibili.com 拿到 buvid3 之类的 Cookie 再搜索就能过。
var mediaJar, _ = cookiejar.New(nil)
var mediaClient = &http.Client{Timeout: mediaTimeout, Jar: mediaJar}

// SearchMedia 按关键词搜索音乐或视频
//
//	@Tags       Memo
//	@Summary    搜索音乐/视频（网易云/QQ/酷我、B站）
//	@Param      type        query   string  false   "music 或 video，默认 music"
//	@Param      platform    query   string  false   "音乐平台：netease / tencent / kuwo，默认 netease"
//	@Param      q           query   string  true    "关键词"
//	@Param      x-api-token header  string  true    "登录TOKEN"
//	@Router     /api/memo/mediaSearch [post]
func (m MemoHandler) SearchMedia(c echo.Context) error {
	kind := strings.TrimSpace(c.QueryParam("type"))
	keyword := strings.TrimSpace(c.QueryParam("q"))
	if keyword == "" {
		return FailRespWithMsg(c, Fail, "请输入关键词")
	}
	if len([]rune(keyword)) > 60 {
		return FailRespWithMsg(c, Fail, "关键词太长")
	}

	// 每个登录用户 1.2 秒内只允许发一次搜索：
	// 连点十几下正是把网易云触发出 406 的原因，这里直接挡住，不浪费上游配额。
	// 用 token 做标识（同一台手机重复点才会命中），拿不到就退回 IP。
	who := c.Request().Header.Get("x-api-token")
	if who == "" {
		who = c.RealIP()
	}
	if wait := mediaRateLimited(who); wait > 0 {
		return FailRespWithMsg(c, Fail,
			fmt.Sprintf("操作太快了，等 %d 秒再搜", int(wait.Seconds())+1))
	}

	var (
		items []mediaSearchItem
		err   error
	)
	switch kind {
	case "video":
		items, err = searchBilibiliVideo(keyword)
	case "music", "":
		key := strings.TrimSpace(c.QueryParam("platform"))
		if key == "" {
			key = "netease"
		}
		p := mediaPlatformByKey(key)
		if p == nil {
			return FailRespWithMsg(c, Fail, "不支持的音乐平台")
		}
		items, err = searchMediaByPlatform(p, keyword, "music")
		if err != nil {
			m.base.log.Error().Msgf("音乐搜索失败, platform=%s, q=%s, err=%v", key, keyword, err)
			// 上游报错时给一句人话，别把 code=406 这种直接甩给用户
			msg := "搜索失败，" + p.Label + "暂时没响应，稍后再试"
			if strings.Contains(err.Error(), "code=406") ||
				strings.Contains(err.Error(), "code=460") ||
				strings.Contains(err.Error(), "code=-460") {
				msg = p.Label + "触发了访问限制，等半分钟再搜试试"
			}
			return FailRespWithMsg(c, Fail, msg)
		}
		return SuccessResp(c, items)
	default:
		return FailRespWithMsg(c, Fail, "type 仅支持 music 或 video")
	}
	if err != nil {
		m.base.log.Error().Msgf("媒体搜索失败, type=%s, q=%s, err=%v", kind, keyword, err)
		return FailRespWithMsg(c, Fail, "搜索失败："+err.Error())
	}
	return SuccessResp(c, items)
}

// ListMediaPlatforms 返回前端可选的音乐平台
//
//	@Tags     Memo
//	@Summary  可用音乐平台列表
//	@Router   /api/memo/mediaPlatforms [post]
func (m MemoHandler) ListMediaPlatforms(c echo.Context) error {
	return SuccessResp(c, MediaPlatforms())
}

// ---------- 网易云音乐 ----------

type neteaseSong struct {
	ID       int64 `json:"id"`
	Name     string `json:"name"`
	Duration int64 `json:"duration"` // 毫秒
	Fee      int    `json:"fee"`     // 0 免费 / 1 VIP / 4 购买专辑 / 8 部分免费
	Status   int    `json:"status"`  // <0 表示下架或无版权
	Artists  []struct {
		Name string `json:"name"`
	} `json:"artists"`
	// 搜索接口（/api/search/get/web）里 album 只有 picId，没有 picUrl，
	// 所以这里拿到的 PicURL 基本一直是空的，真实封面靠下面 songDetailCovers 补。
	Album struct {
		Name   string `json:"name"`
		PicURL string `json:"picUrl"`
	} `json:"album"`
}

type neteaseSearchResp struct {
	Code   int `json:"code"`
	Result struct {
		Songs []neteaseSong `json:"songs"`
	} `json:"result"`
}

// 网易云的搜索实现统一放在 media_sources.go（neteaseSearchAt），
// 那里会按"域名 × 路径"轮着试 6 条，再加 2 个公共实例兜底。


// neteaseItemsFromSongs 把网易云的 song 列表转成统一的搜索结果。
// /api/search/get/web 和 /api/cloudsearch/pc 两个端点都会走到这里。
func neteaseItemsFromSongs(songs []neteaseSong) []mediaSearchItem {
	if len(songs) == 0 {
		return nil
	}
	items := make([]mediaSearchItem, 0, len(songs))

	// 搜索结果里没有封面，单独批量查一次歌曲详情把 picUrl 补齐。
	// 一次请求覆盖 20 首，比逐首查省 19 次往返。
	ids := make([]int64, 0, len(songs))
	for _, s := range songs {
		ids = append(ids, s.ID)
	}
	covers := neteaseSongCovers(ids)

	for _, s := range songs {
		names := make([]string, 0, len(s.Artists))
		for _, a := range s.Artists {
			names = append(names, a.Name)
		}
		sec := s.Duration / 1000
		cover := s.Album.PicURL
		if cover == "" {
			cover = covers[s.ID]
		}
		items = append(items, mediaSearchItem{
			ID:     strconv.FormatInt(s.ID, 10),
			Title:  s.Name,
			Sub:    strings.Join(names, " / "),
			Cover:  cover,
			Note:   fmt.Sprintf("%d:%02d", sec/60, sec%60),
			Server: "netease",
			// fee=1 VIP、fee=4 付费专辑、status<0 已下架：这三类第三方音源基本取不到流
			Vip: s.Fee == 1 || s.Fee == 4 || s.Status < 0,
		})
	}
	return items
}

type neteaseSongDetailResp struct {
	Songs []struct {
		ID   int64  `json:"id"`
		Name string `json:"name"`
		Album struct {
			PicURL string `json:"picUrl"`
		} `json:"album"`
		Artists []struct {
			Name string `json:"name"`
		} `json:"artists"`
	} `json:"songs"`
}

// neteaseSongInfo 按 id 取单首歌的歌名/歌手/封面。
//
// 用途：聚合音源（gds）的 id 就是网易云歌曲 id，但它自己不给"歌曲详情"接口。
// 播放历史朋友圈时（服务重启后搜索缓存已经清空），靠这个把歌名封面补回来。
func neteaseSongInfo(id string) (name, artist, pic string, ok bool) {
	n, err := strconv.ParseInt(id, 10, 64)
	if err != nil || n <= 0 {
		return "", "", "", false
	}
	target := "https://music.163.com/api/song/detail/?ids=" + url.QueryEscape("["+id+"]")
	req, err := http.NewRequest(http.MethodGet, target, nil)
	if err != nil {
		return "", "", "", false
	}
	req.Header.Set("User-Agent", mediaUA)
	req.Header.Set("Referer", "https://music.163.com/")
	req.Header.Set("Cookie", "appver=8.7.01; os=pc")

	resp, err := mediaClient.Do(req)
	if err != nil {
		return "", "", "", false
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", "", "", false
	}
	var parsed neteaseSongDetailResp
	if err := json.Unmarshal(body, &parsed); err != nil || len(parsed.Songs) == 0 {
		return "", "", "", false
	}
	s := parsed.Songs[0]
	names := make([]string, 0, len(s.Artists))
	for _, a := range s.Artists {
		names = append(names, a.Name)
	}
	return s.Name, strings.Join(names, " / "), s.Album.PicURL, s.Name != ""
}

// neteaseSongCovers 批量取歌曲封面，返回 歌曲ID -> 封面地址。
// 拿不到就返回空 map，让调用方退回无封面状态，不影响搜索本身。
func neteaseSongCovers(ids []int64) map[int64]string {
	out := make(map[int64]string, len(ids))
	if len(ids) == 0 {
		return out
	}
	parts := make([]string, 0, len(ids))
	for _, id := range ids {
		parts = append(parts, strconv.FormatInt(id, 10))
	}
	// ids 参数要求是 JSON 数组字面量，整体转义后就是 %5B1%2C2%2C3%5D
	target := "https://music.163.com/api/song/detail/?ids=" +
		url.QueryEscape("["+strings.Join(parts, ",")+"]")

	req, err := http.NewRequest(http.MethodGet, target, nil)
	if err != nil {
		return out
	}
	req.Header.Set("User-Agent", mediaUA)
	req.Header.Set("Referer", "https://music.163.com/")
	req.Header.Set("Cookie", "appver=8.7.01; os=pc")

	resp, err := mediaClient.Do(req)
	if err != nil {
		return out
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return out
	}
	var parsed neteaseSongDetailResp
	if err := json.Unmarshal(body, &parsed); err != nil {
		return out
	}
	for _, s := range parsed.Songs {
		if s.Album.PicURL != "" {
			out[s.ID] = s.Album.PicURL
		}
	}
	return out
}

// ---------- 哔哩哔哩 ----------

// B 站搜索接口要求 WBI 签名：
// 拿 nav 的 img_key/sub_key → 按固定表重排出 mixinKey → 参数排序拼接 + mixinKey 做 MD5 得到 w_rid。
// 表是 B 站前端写死的，不能改顺序。
var wbiMixinKeyEncTab = []int{
	46, 47, 18, 2, 53, 8, 23, 32, 15, 50, 10, 31, 58, 3, 45, 35, 27, 43, 5, 49,
	33, 9, 42, 19, 29, 28, 14, 39, 12, 38, 41, 13, 37, 48, 7, 16, 24, 55, 40,
	61, 26, 17, 0, 1, 60, 51, 30, 4, 22, 25, 54, 21, 56, 59, 6, 63, 57, 62, 11,
	36, 20, 34, 44, 52,
}

var (
	wbiCacheMu  sync.Mutex
	wbiCacheKey string
	wbiCacheExp time.Time
)

type bilibiliNavResp struct {
	Code int `json:"code"`
	Data struct {
		WbiImg struct {
			ImgURL string `json:"img_url"`
			SubURL string `json:"sub_url"`
		} `json:"wbi_img"`
	} `json:"data"`
}

var (
	biliWarmupOnce sync.Once
	biliWarmupErr  error
)

// bilibiliWarmup 首次调用时先拿一遍首页 Cookie（buvid3 等），进程内只做一次
func bilibiliWarmup() error {
	biliWarmupOnce.Do(func() {
		req, err := http.NewRequest(http.MethodGet, "https://www.bilibili.com/", nil)
		if err != nil {
			biliWarmupErr = err
			return
		}
		req.Header.Set("User-Agent", mediaUA)
		resp, err := mediaClient.Do(req)
		if err != nil {
			biliWarmupErr = err
			return
		}
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
		resp.Body.Close()
	})
	return biliWarmupErr
}

func bilibiliGet(rawURL string) ([]byte, error) {
	if err := bilibiliWarmup(); err != nil {
		return nil, err
	}
	req, err := http.NewRequest(http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", mediaUA)
	req.Header.Set("Referer", "https://search.bilibili.com/")
	req.Header.Set("Origin", "https://search.bilibili.com")
	req.Header.Set("Accept", "application/json, text/plain, */*")
	req.Header.Set("Accept-Language", "zh-CN,zh;q=0.9")
	resp, err := mediaClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	return io.ReadAll(io.LimitReader(resp.Body, 4<<20))
}

func bilibiliMixinKey() (string, error) {
	wbiCacheMu.Lock()
	defer wbiCacheMu.Unlock()
	if wbiCacheKey != "" && time.Now().Before(wbiCacheExp) {
		return wbiCacheKey, nil
	}

	body, err := bilibiliGet("https://api.bilibili.com/x/web-interface/nav")
	if err != nil {
		return "", err
	}
	var nav bilibiliNavResp
	if err := json.Unmarshal(body, &nav); err != nil {
		return "", fmt.Errorf("B站 nav 返回格式异常")
	}
	fileName := func(u string) string {
		part := u
		if i := strings.LastIndex(part, "/"); i >= 0 {
			part = part[i+1:]
		}
		if i := strings.Index(part, "."); i >= 0 {
			part = part[:i]
		}
		return part
	}
	raw := fileName(nav.Data.WbiImg.ImgURL) + fileName(nav.Data.WbiImg.SubURL)
	if len(raw) < 64 {
		return "", fmt.Errorf("B站 WBI 密钥获取失败")
	}
	var b strings.Builder
	for _, idx := range wbiMixinKeyEncTab {
		b.WriteByte(raw[idx])
	}
	key := b.String()
	if len(key) > 32 {
		key = key[:32]
	}
	wbiCacheKey, wbiCacheExp = key, time.Now().Add(time.Hour)
	return key, nil
}

func bilibiliSign(params map[string]string, mixinKey string) string {
	params["wts"] = strconv.FormatInt(time.Now().Unix(), 10)
	keys := make([]string, 0, len(params))
	for k := range params {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	pairs := make([]string, 0, len(keys))
	for _, k := range keys {
		// 值里的 !'()* 必须过滤掉，否则签名对不上
		v := strings.NewReplacer("!", "", "'", "", "(", "", ")", "", "*", "").Replace(params[k])
		pairs = append(pairs, k+"="+url.QueryEscape(v))
	}
	query := strings.Join(pairs, "&")
	sum := md5.Sum([]byte(query + mixinKey))
	return query + "&w_rid=" + hex.EncodeToString(sum[:])
}

type bilibiliSearchResp struct {
	Code int `json:"code"`
	Data struct {
		Result []struct {
			Bvid     string `json:"bvid"`
			Title    string `json:"title"`
			Author   string `json:"author"`
			Pic      string `json:"pic"`
			Duration string `json:"duration"`
			Play     int64  `json:"play"`
		} `json:"result"`
	} `json:"data"`
}

// searchBilibiliVideo 视频搜索，四条接口互为冗余，依次降级：
//
//  1. /x/web-interface/search/type        —— wbi 签名版，结果最全，风控最严
//  2. /x/web-interface/search/type        —— 不带签名的同一条，签名算法变了也还能跑
//  3. /x/web-interface/search/all/v2      —— 不需要签名，返回"分组"结构
//  4. /x/web-interface/wbi/search/all/v2  —— 分组结构 + wbi 前缀，风控口径和上面两条不同
//
// 前一条报错或返回空就退到下一条，前端只看到一个结果。
func searchBilibiliVideo(keyword string) ([]mediaSearchItem, error) {
	chain := []func(string) ([]mediaSearchItem, error){
		searchBilibiliVideoSigned,
		searchBilibiliVideoType,
		searchBilibiliVideoAll,
		searchBilibiliVideoWbiAll,
	}
	var firstErr error
	for _, fn := range chain {
		items, err := fn(keyword)
		if err == nil && len(items) > 0 {
			return items, nil
		}
		if err != nil && firstErr == nil {
			firstErr = err
		}
	}
	if firstErr != nil {
		return nil, firstErr
	}
	return nil, fmt.Errorf("B站没有搜到视频")
}

// searchBilibiliVideoType 不签名直接打 search/type。
// 实测不带 w_rid 也能返回 code=0，只是风控触发概率比签名版高一点，
// 所以放在签名版后面当第二条。
func searchBilibiliVideoType(keyword string) ([]mediaSearchItem, error) {
	q := url.Values{}
	q.Set("search_type", "video")
	q.Set("keyword", keyword)
	q.Set("page", "1")
	q.Set("page_size", strconv.Itoa(mediaMaxResult))

	body, err := bilibiliGet("https://api.bilibili.com/x/web-interface/search/type?" + q.Encode())
	if err != nil {
		return nil, err
	}
	var parsed bilibiliSearchResp
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, fmt.Errorf("B站免签名接口返回格式异常")
	}
	if parsed.Code != 0 {
		return nil, fmt.Errorf("B站免签名接口 code=%d", parsed.Code)
	}
	items := make([]mediaSearchItem, 0, len(parsed.Data.Result))
	for _, v := range parsed.Data.Result {
		if v.Bvid == "" {
			continue
		}
		items = append(items, bilibiliVideoToItem(v.Bvid, v.Title, v.Author, v.Pic, v.Duration, v.Play))
	}
	if len(items) == 0 {
		return nil, fmt.Errorf("B站免签名接口没有结果")
	}
	return items, nil
}

// searchBilibiliVideoWbiAll 分组结构 + wbi 路径前缀，和 all/v2 走的是不同风控桶
func searchBilibiliVideoWbiAll(keyword string) ([]mediaSearchItem, error) {
	q := url.Values{}
	q.Set("keyword", keyword)
	q.Set("page", "1")

	body, err := bilibiliGet("https://api.bilibili.com/x/web-interface/wbi/search/all/v2?" + q.Encode())
	if err != nil {
		return nil, err
	}
	return bilibiliParseAllV2(body, "B站 wbi 分组接口")
}

func searchBilibiliVideoSigned(keyword string) ([]mediaSearchItem, error) {
	mixinKey, err := bilibiliMixinKey()
	if err != nil {
		return nil, err
	}
	query := bilibiliSign(map[string]string{
		"search_type": "video",
		"keyword":     keyword,
		"page":        "1",
		"page_size":   strconv.Itoa(mediaMaxResult),
	}, mixinKey)

	body, err := bilibiliGet("https://api.bilibili.com/x/web-interface/search/type?" + query)
	if err != nil {
		return nil, err
	}
	var parsed bilibiliSearchResp
	if err := json.Unmarshal(body, &parsed); err != nil {
		// 把响应的身份信息带出来，方便判断是被风控（返回 HTML）还是字段类型变了
		snippet := strings.TrimSpace(string(body))
		if len([]rune(snippet)) > 160 {
			snippet = string([]rune(snippet)[:160])
		}
		return nil, fmt.Errorf("B站返回格式异常(%.160s)", snippet)
	}
	if parsed.Code != 0 {
		return nil, fmt.Errorf("B站返回 code=%d（可能是触发风控，稍后再试）", parsed.Code)
	}

	items := make([]mediaSearchItem, 0, len(parsed.Data.Result))
	for _, v := range parsed.Data.Result {
		if v.Bvid == "" {
			continue
		}
		items = append(items, bilibiliVideoToItem(v.Bvid, v.Title, v.Author, v.Pic, v.Duration, v.Play))
	}
	return items, nil
}

// bilibiliVideoToItem 把 B 站搜索结果统一转成前端要的结构。
// search/type 和 search/all/v2 两条链路的字段名一致，只有外层包装不同。
func bilibiliVideoToItem(bvid, title, author, pic, duration string, play int64) mediaSearchItem {
	if strings.HasPrefix(pic, "//") {
		pic = "https:" + pic
	}
	note := duration
	if play > 0 {
		note = strings.TrimSpace(note + " · " + humanCount(play) + "播放")
	}
	return mediaSearchItem{
		ID:    bvid,
		Title: stripSearchHTML(title),
		Sub:   author,
		Cover: pic,
		Note:  note,
		URL: "https://player.bilibili.com/player.html?bvid=" + bvid +
			"&page=1&high_quality=1&danmaku=0&autoplay=0",
	}
}

// searchBilibiliVideoAll 备用视频搜索：不需要 wbi 签名，风控更宽松。
// 返回是「分组」结构（video / media_bangumi / bili_user …），只取 video 那一组。
func searchBilibiliVideoAll(keyword string) ([]mediaSearchItem, error) {
	q := url.Values{}
	q.Set("keyword", keyword)
	q.Set("page", "1")

	body, err := bilibiliGet("https://api.bilibili.com/x/web-interface/search/all/v2?" + q.Encode())
	if err != nil {
		return nil, err
	}
	return bilibiliParseAllV2(body, "B站备用接口")
}

// bilibiliParseAllV2 解析 search/all/v2 那种分组结构（all/v2 和 wbi/all/v2 共用）
func bilibiliParseAllV2(body []byte, who string) ([]mediaSearchItem, error) {
	var parsed struct {
		Code int `json:"code"`
		Data struct {
			Result []struct {
				ResultType string `json:"result_type"`
				Data       []struct {
					Bvid     string `json:"bvid"`
					Title    string `json:"title"`
					Author   string `json:"author"`
					Pic      string `json:"pic"`
					Duration string `json:"duration"`
					Play     int64  `json:"play"`
				} `json:"data"`
			} `json:"result"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, fmt.Errorf("%s返回格式异常", who)
	}
	if parsed.Code != 0 {
		return nil, fmt.Errorf("%s code=%d", who, parsed.Code)
	}

	for _, group := range parsed.Data.Result {
		if group.ResultType != "video" {
			continue
		}
		items := make([]mediaSearchItem, 0, len(group.Data))
		for _, v := range group.Data {
			if v.Bvid == "" {
				continue
			}
			items = append(items, bilibiliVideoToItem(v.Bvid, v.Title, v.Author, v.Pic, v.Duration, v.Play))
		}
		if len(items) > 0 {
			return items, nil
		}
	}
	return nil, fmt.Errorf("%s没有返回视频", who)
}

// stripSearchHTML 搜索结果标题里带 <em class="keyword">高亮</em>，要剥掉
func stripSearchHTML(s string) string {
	var b strings.Builder
	depth := 0
	for _, r := range s {
		switch {
		case r == '<':
			depth++
		case r == '>':
			if depth > 0 {
				depth--
			}
		case depth == 0:
			b.WriteRune(r)
		}
	}
	return strings.TrimSpace(b.String())
}

func humanCount(n int64) string {
	switch {
	case n >= 100000000:
		return fmt.Sprintf("%.1f亿", float64(n)/100000000)
	case n >= 10000:
		return fmt.Sprintf("%.1f万", float64(n)/10000)
	default:
		return strconv.FormatInt(n, 10)
	}
}
