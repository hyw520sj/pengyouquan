package handler

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/kingwrcy/moments/vo"
	"github.com/labstack/echo/v4"
)

// 豆瓣的门面接口：
//   - 搜索用 /j/subject_suggest（无需鉴权，但必须带浏览器 UA，否则 403）
//   - 详情用 m.douban.com 的 rexxar 接口（需要移动端 UA + Referer）
//
// 原来那套「抓 movie.douban.com/subject/xxx/ 的 og: 标签」的做法已经不能用了：
// 该页面现在对非浏览器请求直接 302，抓不到任何内容，这正是"豆瓣卡片字段全空"的原因。
const (
	doubanSuggestUA  = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/124.0.0.0 Safari/537.36"
	doubanRexxarUA   = "Mozilla/5.0 (iPhone; CPU iPhone OS 17_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.0 Mobile/15E148 Safari/604.1"
	doubanRexxarRef  = "https://m.douban.com/"
	doubanTimeout    = 10 * time.Second
	doubanMaxResults = 12
)

var doubanIDRe = regexp.MustCompile(`^\d{1,12}$`)

// doubanSuggestItem 搜索结果条目，直接返回给前端列表
type doubanSuggestItem struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	SubTitle string `json:"subTitle,omitempty"` // 电影：又名 / 图书：作者
	Year     string `json:"year,omitempty"`
	Image    string `json:"image,omitempty"`
}

// doubanRawSuggest 两个 suggest 接口字段名不一样：电影用 img，图书用 pic
type doubanRawSuggest struct {
	ID         string `json:"id"`
	Title      string `json:"title"`
	Img        string `json:"img"`
	Pic        string `json:"pic"`
	Year       string `json:"year"`
	SubTitle   string `json:"sub_title"`
	AuthorName string `json:"author_name"`
}

type rexxarRating struct {
	Value float64 `json:"value"`
}

type rexxarPerson struct {
	Name string `json:"name"`
}

type rexxarMovie struct {
	Title     string         `json:"title"`
	Year      string         `json:"year"`
	Intro     string         `json:"intro"`
	CoverURL  string         `json:"cover_url"`
	Rating    *rexxarRating  `json:"rating"`
	Durations []string       `json:"durations"`
	Pubdate   []string       `json:"pubdate"`
	Directors []rexxarPerson `json:"directors"`
	Actors    []rexxarPerson `json:"actors"`
}

type rexxarBook struct {
	Title     string        `json:"title"`
	Intro     string        `json:"intro"`
	CoverURL  string        `json:"cover_url"`
	Rating    *rexxarRating `json:"rating"`
	Pubdate   []string      `json:"pubdate"`
	Author    []string      `json:"author"`
	Pages     []string      `json:"pages"`
	Price     []string      `json:"price"`
	Publisher string        `json:"publisher"`
}

func newDoubanRequest(target, ua, referer string) (*http.Request, error) {
	req, err := http.NewRequest(http.MethodGet, target, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", ua)
	req.Header.Set("Accept-Language", "zh-CN,zh;q=0.9,en;q=0.8")
	if referer != "" {
		req.Header.Set("Referer", referer)
	}
	return req, nil
}

func doubanGetJSON(target, ua, referer string, out any) error {
	req, err := newDoubanRequest(target, ua, referer)
	if err != nil {
		return err
	}
	client := &http.Client{Timeout: doubanTimeout}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("豆瓣返回 HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return err
	}
	return json.Unmarshal(body, out)
}

// searchDouban 调 suggest 接口做关键词搜索
func searchDouban(kind, keyword string) ([]doubanSuggestItem, error) {
	var host string
	switch kind {
	case "movie":
		host = "https://movie.douban.com/j/subject_suggest"
	case "book":
		host = "https://book.douban.com/j/subject_suggest"
	default:
		return nil, errors.New("类型只能是 movie 或 book")
	}
	target := host + "?q=" + url.QueryEscape(keyword)

	var raws []doubanRawSuggest
	if err := doubanGetJSON(target, doubanSuggestUA, "", &raws); err != nil {
		return nil, err
	}
	if len(raws) > doubanMaxResults {
		raws = raws[:doubanMaxResults]
	}

	items := make([]doubanSuggestItem, 0, len(raws))
	for _, r := range raws {
		img := r.Img
		if img == "" {
			img = r.Pic
		}
		sub := r.SubTitle
		if sub == "" {
			sub = r.AuthorName
		}
		items = append(items, doubanSuggestItem{
			ID:       r.ID,
			Title:    r.Title,
			SubTitle: sub,
			Year:     r.Year,
			Image:    img,
		})
	}
	return items, nil
}

func formatDoubanRating(r *rexxarRating) string {
	if r == nil || r.Value == 0 {
		return "暂无评分"
	}
	return strconv.FormatFloat(r.Value, 'f', 1, 64)
}

func firstOrEmpty(xs []string) string {
	if len(xs) == 0 {
		return ""
	}
	return xs[0]
}

func joinNames(ps []rexxarPerson, sep string, limit int) string {
	names := make([]string, 0, len(ps))
	for i, p := range ps {
		if limit > 0 && i >= limit {
			break
		}
		names = append(names, p.Name)
	}
	return strings.Join(names, sep)
}

// clampIntro 简介太长会把整张卡片撑爆，截到 120 个字符
func clampIntro(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	rs := []rune(s)
	if len(rs) > 120 {
		return string(rs[:120]) + "…"
	}
	return s
}

// fetchDoubanMovie 取电影详情
func fetchDoubanMovie(id string) (*vo.DoubanMovie, error) {
	var raw rexxarMovie
	target := "https://m.douban.com/rexxar/api/v2/movie/" + id
	if err := doubanGetJSON(target, doubanRexxarUA, doubanRexxarRef, &raw); err != nil {
		return nil, err
	}
	if raw.Title == "" {
		return nil, errors.New("没有取到电影信息，请换一个条目试试")
	}
	runtime := strings.TrimRight(firstOrEmpty(raw.Durations), "分钟")
	runtime = strings.TrimSpace(strings.TrimSuffix(runtime, "分钟"))

	return &vo.DoubanMovie{
		Id:          id,
		Url:         "https://movie.douban.com/subject/" + id + "/",
		Title:       raw.Title,
		Desc:        clampIntro(raw.Intro),
		Image:       doubanImageURL(raw.CoverURL),
		Director:    joinNames(raw.Directors, " / ", 3),
		Actors:      joinNames(raw.Actors, " / ", 6),
		Rating:      formatDoubanRating(raw.Rating),
		ReleaseDate: firstOrEmpty(raw.Pubdate),
		Runtime:     runtime,
	}, nil
}

// fetchDoubanBook 取图书详情
func fetchDoubanBook(id string) (*vo.DoubanBook, error) {
	var raw rexxarBook
	target := "https://m.douban.com/rexxar/api/v2/book/" + id
	if err := doubanGetJSON(target, doubanRexxarUA, doubanRexxarRef, &raw); err != nil {
		return nil, err
	}
	if raw.Title == "" {
		return nil, errors.New("没有取到图书信息，请换一个条目试试")
	}

	return &vo.DoubanBook{
		Id:      id,
		Url:     "https://book.douban.com/subject/" + id + "/",
		Title:   raw.Title,
		Desc:    clampIntro(raw.Intro),
		Image:   doubanImageURL(raw.CoverURL),
		Author:  strings.Join(raw.Author, " / "),
		Rating:  formatDoubanRating(raw.Rating),
		PubDate: firstOrEmpty(raw.Pubdate),
	}, nil
}

// doubanImageURL 把豆瓣图片地址换成站内代理地址。
// 豆瓣的图片有防盗链：Referer 不是豆瓣域一律 403（实测返回 14 字节的占位图），
// 浏览器直连必然裂图，只能由服务端带正确 Referer 去取。
func doubanImageURL(raw string) string {
	if raw == "" {
		return ""
	}
	return "/douban-image?url=" + url.QueryEscape(raw)
}

// isDoubanImageHost 只代理豆瓣自家图床，防止这个公开接口被当成任意代理用
func isDoubanImageHost(host string) bool {
	host = strings.ToLower(host)
	return strings.HasSuffix(host, "doubanio.com") || strings.HasSuffix(host, "douban.com")
}

// ProxyDoubanImage 代理豆瓣图片。
// 注册在 /api 之外，所以不经过鉴权中间件——<img> 标签没法携带 token。
// 安全性靠域名白名单保证。
func (m MemoHandler) ProxyDoubanImage(c echo.Context) error {
	raw := c.QueryParam("url")
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" {
		return c.NoContent(http.StatusBadRequest)
	}
	if !isDoubanImageHost(u.Hostname()) {
		return c.NoContent(http.StatusForbidden)
	}

	req, err := newDoubanRequest(u.String(), doubanSuggestUA, "https://movie.douban.com/")
	if err != nil {
		return c.NoContent(http.StatusBadRequest)
	}
	client := &http.Client{Timeout: doubanTimeout}
	resp, err := client.Do(req)
	if err != nil {
		return c.NoContent(http.StatusBadGateway)
	}
	defer resp.Body.Close()

	ct := resp.Header.Get("Content-Type")
	if resp.StatusCode != http.StatusOK || !strings.HasPrefix(ct, "image/") {
		return c.NoContent(http.StatusBadGateway)
	}
	c.Response().Header().Set("Cache-Control", "public, max-age=604800")
	return c.Stream(http.StatusOK, ct, io.LimitReader(resp.Body, 8<<20))
}

// SearchDouban 关键词搜索豆瓣电影/图书，供编辑器里的选择列表使用
//
//	@Tags       Memo
//	@Summary    搜索豆瓣
//	@Param      type        query   string  true    "movie 或 book"
//	@Param      q           query   string  true    "关键词"
//	@Param      x-api-token header  string  true    "登录TOKEN"
//	@Router     /api/memo/doubanSearch [post]
func (m MemoHandler) SearchDouban(c echo.Context) error {
	kind := strings.TrimSpace(c.QueryParam("type"))
	keyword := strings.TrimSpace(c.QueryParam("q"))
	if keyword == "" {
		return FailRespWithMsg(c, Fail, "请输入关键词")
	}
	items, err := searchDouban(kind, keyword)
	if err != nil {
		m.base.log.Error().Msgf("豆瓣搜索失败, type=%s, q=%s, err=%v", kind, keyword, err)
		return FailRespWithMsg(c, Fail, "豆瓣搜索失败："+err.Error())
	}
	return SuccessResp(c, items)
}

// GetDoubanDetail 按 ID 取豆瓣电影/图书详情（使用可用的移动端接口）
//
//	@Tags       Memo
//	@Summary    获取豆瓣详情
//	@Param      type        query   string  true    "movie 或 book"
//	@Param      id          query   string  true    "豆瓣ID"
//	@Param      x-api-token header  string  true    "登录TOKEN"
//	@Router     /api/memo/doubanDetail [post]
func (m MemoHandler) GetDoubanDetail(c echo.Context) error {
	kind := strings.TrimSpace(c.QueryParam("type"))
	id := strings.TrimSpace(c.QueryParam("id"))
	if !doubanIDRe.MatchString(id) {
		return FailRespWithMsg(c, Fail, "豆瓣ID不合法")
	}

	switch kind {
	case "movie":
		info, err := fetchDoubanMovie(id)
		if err != nil {
			m.base.log.Error().Msgf("获取豆瓣电影失败, id=%s, err=%v", id, err)
			return FailRespWithMsg(c, Fail, "获取失败："+err.Error())
		}
		return SuccessResp(c, info)
	case "book":
		info, err := fetchDoubanBook(id)
		if err != nil {
			m.base.log.Error().Msgf("获取豆瓣图书失败, id=%s, err=%v", id, err)
			return FailRespWithMsg(c, Fail, "获取失败："+err.Error())
		}
		return SuccessResp(c, info)
	}
	return FailRespWithMsg(c, Fail, "类型只能是 movie 或 book")
}
