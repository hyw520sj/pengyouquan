package handler

import (
	"database/sql"
	"strings"

	mapset "github.com/deckarep/golang-set/v2"
	"github.com/kingwrcy/moments/db"
	"github.com/labstack/echo/v4"
	"github.com/samber/do/v2"
)

type TagHandler struct {
	base BaseHandler
}

func NewTagHandler(injector do.Injector) *TagHandler {
	return &TagHandler{do.MustInvoke[BaseHandler](injector)}
}

// 同 memoListResp：omitempty 会让「一个标签都没有」时返回 `{}`，
// 前端把 undefined 赋给 options 直接炸。列表字段一律不下省略。
type tagListResp struct {
	Tags []string `json:"tags"` //标签列表
}

// List godoc
//
//	@Tags		Tag
//	@Summary	标签列表
//	@Accept		json
//	@Produce	json
//	@Param		x-api-token	header		string	true	"登录TOKEN"
//	@Success	200			{object}	tagListResp
//	@Router		/api/file/s3PreSigned [post]
func (t TagHandler) List(c echo.Context) error {
	mySet := mapset.NewSet[string]()
	context := c.(CustomContext)
	currentUser := context.CurrentUser()

	// v47：可以指定看谁的标签。
	// 「查看某个人的朋友圈时按标签筛选」要用它：默认查自己的（发布页用），
	// 传 userId 就查那个人的（对方的标签才是他能筛的那些）。
	var req struct {
		UserId *int32 `json:"userId,omitempty"`
	}
	_ = c.Bind(&req)

	var targetId int32
	if currentUser != nil {
		targetId = currentUser.Id
	}
	if req.UserId != nil && *req.UserId > 0 {
		targetId = *req.UserId
	}
	if targetId <= 0 {
		return SuccessResp(c, tagListResp{Tags: []string{}})
	}

	var tags []sql.NullString
	t.base.db.Table("Memo").Select("tags").Where("userId = ?", targetId).Find(&tags)
	for _, tagLine := range tags {
		if tagLine.Valid {
			split := strings.Split(tagLine.String, ",")
			for _, tag := range split {
				if tag != "" {
					mySet.Add(tag)
				}
			}
		}
	}
	return SuccessResp(c, tagListResp{
		Tags: mySet.ToSlice(),
	})
}

// Remove godoc
//
//	@Tags		Tag
//	@Summary	删除一个标签
//	@Accept		json
//	@Produce	json
//	@Param		x-api-token	header		string	true	"登录TOKEN"
//	@Param		object		body		object	true	"{tag:'标签名'}"
//	@Success	200
//	@Router		/api/tag/remove [post]
//
// 只把标签从 Memo.tags 里摘掉，**绝不动朋友圈本身**。
// 摘完这条朋友圈就落到"无标签"里，内容和图片一张不少。
// 这也是设置里那句提示所说的行为，前端必须原样告诉用户。
func (t TagHandler) Remove(c echo.Context) error {
	context := c.(CustomContext)
	currentUser := context.CurrentUser()
	if currentUser == nil {
		return FailRespWithMsg(c, Fail, "请先登录")
	}

	var req struct {
		Tag string `json:"tag,omitempty"`
	}
	if err := c.Bind(&req); err != nil {
		return FailResp(c, ParamError)
	}
	tag := strings.TrimSpace(req.Tag)
	if tag == "" {
		return FailRespWithMsg(c, Fail, "标签名不能为空")
	}

	// 先用 like 粗筛，再在内存里精确比对：
	// like '%a%' 会把 "abc" 也捞进来，直接按字符串切分删除才准确。
	var memos []db.Memo
	t.base.db.Select("id", "tags").Where("userId = ? AND tags like ?", currentUser.Id, "%"+tag+"%").
		Find(&memos)

	updated := 0
	for _, mem := range memos {
		if mem.Tags == nil {
			continue
		}
		parts := strings.Split(*mem.Tags, ",")
		keep := make([]string, 0, len(parts))
		hit := false
		for _, p := range parts {
			p = strings.TrimSpace(p)
			if p == "" {
				continue
			}
			if p == tag {
				hit = true
				continue
			}
			keep = append(keep, p)
		}
		if !hit {
			continue
		}

		var next *string
		if len(keep) > 0 {
			// 保持历史格式：逗号结尾的 CSV，/tag/list 依赖这个格式
			s := strings.Join(keep, ",") + ","
			next = &s
		}
		if err := t.base.db.Model(&db.Memo{}).Where("id = ?", mem.Id).Update("tags", next).Error; err != nil {
			t.base.log.Error().Msgf("删除标签失败 memo=%d tag=%s: %v", mem.Id, tag, err)
			continue
		}
		updated++
	}

	return SuccessResp(c, h{"updated": updated})
}
