package handler

import (
	"encoding/json"
	"sort"
	"strings"
	"time"

	"github.com/kingwrcy/moments/db"
	"github.com/labstack/echo/v4"
)

/*
ListMusic 返回朋友圈里所有人发过的歌曲，给「全局播放器」当播放列表用。

为什么要后端出：前端的动态是分页拉的，只加载了第一页；
用户要的是「切到别的页面之后，一首一首往下放」，那必须拿到全量列表，
不能靠当前页面已经渲染出来的那几个 APlayer。

去重按 server|type|id：同一首歌被两个人发过，列表里只留一条（保留更早的那条）。
按 memo id 正序返回（老的在前），符合"从头顺着听"的直觉。
*/
type musicListItem struct {
	MemoId    int32  `json:"memoId"`
	Key       string `json:"key"` // server|type|id，前端用它对齐"现在播的是哪一首"
	Id        string `json:"id"`
	Server    string `json:"server"`
	Type      string `json:"type"`
	Api       string `json:"api"`
	Nickname  string `json:"nickname"`
	CreatedAt string `json:"createdAt"`
}

//	@Tags		Memo
//	@Summary	朋友圈里的全部歌曲（播放列表）
//	@Router		/api/memo/musicList [post]
func (m MemoHandler) ListMusic(c echo.Context) error {
	ctx := c.(CustomContext)
	currentUser := ctx.CurrentUser()

	/*
	 * v52：只统计**当前用户真正能看到的那部分现存朋友圈**。
	 *
	 * 以前这里只写了 `ext LIKE '%"music"%'`，没有可见性条件，于是：
	 *   · 分组可见（visibleGroups）的私密朋友圈里插的歌，会出现在别人（甚至未登录）的播放列表里；
	 *   · 别人的「仅自己可见」朋友圈同理。
	 * 歌曲信息本身也是内容，必须和朋友圈列表用同一套可见性规则。
	 *
	 * 顺带说明「删掉的朋友圈还在列表里」这个问题：Memo 是**硬删除**
	 * （RemoveMemo 里 db.Delete，没有 DeletedAt 软删），歌曲是存在 memo.ext 里的，
	 * 所以行一删歌就跟着没了 —— 后端不存在需要额外清理的歌曲表。
	 * 那个现象来自前端的本机删歌名单和内存队列缓存，已在 v52 前端修掉。
	 */
	tx := m.base.db.Model(&db.Memo{}).
		Preload("User").
		Where("ext LIKE ?", "%\"music\"%")

	/*
	 * v53：排除「作者已不存在」的孤儿朋友圈。
	 *
	 * 管理员删用户时 AdminDeleteUser 有个 deleteContent 开关，
	 * 不勾选就只删 User 行、把 memo 全留在表里。这些孤儿帖在主页
	 * 因为拿不到作者信息基本不显示，但 musicList 是直接扫 Memo 表的，
	 * 于是「早就删掉的那批朋友圈里的歌」会一直混在播放列表最前面
	 * —— 用户看到的现象就是「列表里有 10 月 26 日的歌，但我最早的朋友圈是 10 月 28 日」。
	 *
	 * 这里只做读取侧防御；库里那批脏数据仍需单独清理。
	 */
	tx = tx.Where("EXISTS (SELECT 1 FROM User u WHERE u.id = Memo.userId)")

	if currentUser == nil {
		tx = tx.Where("showType = 1").Where("createdAt <= ?", time.Now())
	} else {
		// 自己发的（含未到发布时间、仅自己可见）+ 别人的公开内容
		// ⚠️ 括号不能省：GORM 用 AND 拼接条件，裸的 `a or b` 会让
		// 前面的 `ext LIKE '%"music"%'` 被 OR 短路掉（见 memo.go 里同款注释）。
		tx = tx.Where("(userId = ? or (userId <> ? and showType = 1))", currentUser.Id, currentUser.Id)
	}
	if scope, args := m.visibleScope(currentUser); scope != "" {
		tx = tx.Where(scope, args...)
	}

	var memos []db.Memo
	if err := tx.Order("id asc").Limit(2000).Find(&memos).Error; err != nil {
		m.base.log.Error().Msgf("读取歌曲列表失败: %v", err)
		return FailRespWithMsg(c, Fail, "读取歌曲列表失败")
	}

	seen := make(map[string]bool, len(memos))
	out := make([]musicListItem, 0, len(memos))
	for i := range memos {
		memo := &memos[i]
		var ext struct {
			Music struct {
				Id     string `json:"id"`
				Server string `json:"server"`
				Type   string `json:"type"`
				Api    string `json:"api"`
			} `json:"music"`
		}
		if strings.TrimSpace(memo.Ext) == "" {
			continue
		}
		if err := json.Unmarshal([]byte(memo.Ext), &ext); err != nil {
			continue
		}
		id := strings.TrimSpace(ext.Music.Id)
		if id == "" {
			continue
		}
		server := strings.TrimSpace(ext.Music.Server)
		if server == "" {
			server = "netease"
		}
		typ := strings.TrimSpace(ext.Music.Type)
		if typ == "" {
			typ = "song"
		}
		key := server + "|" + typ + "|" + id
		if seen[key] {
			continue
		}
		seen[key] = true

		nick := ""
		if memo.User != nil {
			nick = memo.User.Nickname
			if nick == "" {
				nick = memo.User.Username
			}
		}
		created := ""
		if memo.CreatedAt != nil {
			created = memo.CreatedAt.Format("2006-01-02")
		}
		out = append(out, musicListItem{
			MemoId:    memo.Id,
			Key:       key,
			Id:        id,
			Server:    server,
			Type:      typ,
			Api:       strings.TrimSpace(ext.Music.Api),
			Nickname:  nick,
			CreatedAt: created,
		})
	}

	// Find 已经按 id asc 了，这里再排一次纯属兜底（换个数据库排序规则也不会乱）
	sort.SliceStable(out, func(i, j int) bool { return out[i].MemoId < out[j].MemoId })
	return SuccessResp(c, out)
}
