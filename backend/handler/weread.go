package handler

// 微信读书的图书搜索。
//
// 为什么能做：weread.qq.com 的 Web 搜索接口不需要登录、不需要签名，
// 直接 GET /web/search/global?keyword= 就能拿到书单，字段里有 bookId、
// 封面、简介、评分，还有可直接打开的 readerLink。
//
// 拿到 bookId 之后就能拼 App 深链 weread://reading?bId={bookId}，
// 手机上点一下直接落到微信读书的这本书（有 App 时），没装就退回网页版。
//
// 封面在 cdn.weread.qq.com，实测不做 Referer 校验，所以不用走图片代理。

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/labstack/echo/v4"

	"github.com/kingwrcy/moments/vo"
)

const wereadSearchAPI = "https://weread.qq.com/web/search/global"

var wereadClient = &http.Client{Timeout: 10 * time.Second}

type wereadBookInfo struct {
	BookID      string `json:"bookId"`
	DeepLink    string `json:"deepLink"`
	ReaderLink  string `json:"readerLink"`
	Title       string `json:"title"`
	Author      string `json:"author"`
	Cover       string `json:"cover"`
	Intro       string `json:"intro"`
	Publisher   string `json:"publisher"`
	NewRating   int    `json:"newRating"`      // 920 表示 92.0 分
	RatingCount int    `json:"newRatingCount"` // 评分人数
	RatingTitle string `json:"ratingTitle"`    // 神作 / 推荐 等
}

// wereadToBook 把微信读书的字段套进朋友圈图书卡片用的结构。
// 没有的字段（isbn / 出版日期）留空，卡片会自动跳过。
func wereadToBook(b wereadBookInfo) vo.DoubanBook {
	rating := ""
	if b.NewRating > 0 {
		rating = fmt.Sprintf("%.1f", float64(b.NewRating)/10)
		if b.RatingTitle != "" {
			rating += " · " + b.RatingTitle
		}
	}
	desc := strings.TrimSpace(b.Intro)
	if b.Publisher != "" {
		// 出版社信息塞进描述开头，卡片上没有单独的出版社字段
		desc = b.Publisher + "\n" + desc
	}
	return vo.DoubanBook{
		Id:       b.BookID,
		WeReadID: b.BookID,
		Source:   "weread",
		Title:    b.Title,
		Author:   b.Author,
		Image:    b.Cover,
		Desc:     desc,
		Rating:   rating,
		Url:      b.ReaderLink,
	}
}

// searchWeread 按关键词搜微信读书的书
func searchWeread(keyword string) ([]vo.DoubanBook, error) {
	q := url.Values{}
	q.Set("keyword", keyword)

	req, err := http.NewRequest(http.MethodGet, wereadSearchAPI+"?"+q.Encode(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", mediaUA)
	req.Header.Set("Referer", "https://weread.qq.com/")
	req.Header.Set("Accept", "application/json")

	resp, err := wereadClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}

	var parsed struct {
		Books []struct {
			BookInfo wereadBookInfo `json:"bookInfo"`
		} `json:"books"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, fmt.Errorf("微信读书返回格式异常")
	}
	// 搜索接口偶尔夹带"电子书之外"的条目（公众号文章等），没有 bookId 的直接丢
	out := make([]vo.DoubanBook, 0, len(parsed.Books))
	for _, it := range parsed.Books {
		if it.BookInfo.BookID == "" || it.BookInfo.Title == "" {
			continue
		}
		out = append(out, wereadToBook(it.BookInfo))
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("微信读书没有搜到这本书")
	}
	return out, nil
}

// SearchWeread 搜索微信读书里的书
//
//	@Tags       Memo
//	@Summary    搜索微信读书图书
//	@Param      q           query   string  true    "书名或作者"
//	@Param      x-api-token header  string  true    "登录TOKEN"
//	@Router     /api/memo/wereadSearch [post]
func (m MemoHandler) SearchWeread(c echo.Context) error {
	keyword := strings.TrimSpace(c.QueryParam("q"))
	if keyword == "" {
		return FailRespWithMsg(c, Fail, "请输入书名")
	}
	if len([]rune(keyword)) > 60 {
		return FailRespWithMsg(c, Fail, "关键词太长")
	}
	items, err := searchWeread(keyword)
	if err != nil {
		m.base.log.Error().Msgf("微信读书搜索失败, q=%s, err=%v", keyword, err)
		return FailRespWithMsg(c, Fail, "微信读书搜索失败："+err.Error())
	}
	return SuccessResp(c, items)
}

// GetWereadDetail 按 bookId 取单本详情
//
//	@Tags       Memo
//	@Summary    获取微信读书图书详情
//	@Param      id          query   string  true    "微信读书 bookId"
//	@Param      x-api-token header  string  true    "登录TOKEN"
//	@Router     /api/memo/wereadDetail [post]
func (m MemoHandler) GetWereadDetail(c echo.Context) error {
	id := strings.TrimSpace(c.QueryParam("id"))
	if id == "" || len(id) > 32 {
		return FailRespWithMsg(c, Fail, "bookId 不合法")
	}
	// 没有"按 id 查详情"的公开接口，用搜索接口反查一次再按 id 匹配
	items, err := searchWeread(id)
	if err == nil {
		for _, it := range items {
			if it.WeReadID == id {
				return SuccessResp(c, it)
			}
		}
	}
	// 搜不到就退化成"只带 bookId 的卡片"，至少深链还能用
	return SuccessResp(c, vo.DoubanBook{
		Id:       id,
		WeReadID: id,
		Source:   "weread",
		Url:      "https://weread.qq.com/web/search/books?keyword=" + url.QueryEscape(id),
	})
}
