package handler

import (
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/kingwrcy/moments/db"
	"github.com/labstack/echo/v4"
	"github.com/samber/do/v2"
	"gorm.io/gorm"
)

// GroupHandler 好友分组（v47）。
//
// 分组的归属很明确：**只有创建者本人能用**。
//
//	发布时选「哪些分组可见」用的是自己的分组；
//	判可见性时看的是「我被谁放进了他的分组」。
//
// 所以没有任何一个接口允许操作别人的分组。
type GroupHandler struct {
	base BaseHandler
}

func NewGroupHandler(injector do.Injector) *GroupHandler {
	return &GroupHandler{do.MustInvoke[BaseHandler](injector)}
}

type groupMemberVO struct {
	Id       int32  `json:"id"`
	Username string `json:"username"`
	Nickname string `json:"nickname"`
}

type groupVO struct {
	Id      int32           `json:"id"`
	Name    string          `json:"name"`
	Members []int32         `json:"members"`
	Detail  []groupMemberVO `json:"detail"`
}

type groupListResp struct {
	List []groupVO `json:"list"`
}

// List 我的分组（含成员昵称，前端直接展示，不用再启一次请求）
// @Router /api/group/list [post]
func (g GroupHandler) List(c echo.Context) error {
	ctx := c.(CustomContext)
	me := ctx.CurrentUser()
	if me == nil {
		return FailRespWithMsg(c, Fail, "请先登录")
	}

	var groups []db.UserGroup
	if err := g.base.db.Where("ownerId = ?", me.Id).Order("id asc").Find(&groups).Error; err != nil {
		g.base.log.Error().Msgf("读取好友分组失败: %v", err)
		return FailRespWithMsg(c, Fail, "读取好友分组失败")
	}

	// 一次性把成员信息查出来，避免每个分组一次查询
	uidSet := map[int32]bool{}
	for _, x := range groups {
		for _, uid := range x.MemberIds() {
			uidSet[uid] = true
		}
	}
	uids := make([]int32, 0, len(uidSet))
	for uid := range uidSet {
		uids = append(uids, uid)
	}
	userMap := map[int32]groupMemberVO{}
	if len(uids) > 0 {
		var users []db.User
		g.base.db.Select("id", "username", "nickname").Where("id IN ?", uids).Find(&users)
		for _, u := range users {
			n := u.Nickname
			if n == "" {
				n = u.Username
			}
			userMap[u.Id] = groupMemberVO{Id: u.Id, Username: u.Username, Nickname: n}
		}
	}

	list := make([]groupVO, 0, len(groups))
	for _, x := range groups {
		ids := x.MemberIds()
		detail := make([]groupMemberVO, 0, len(ids))
		for _, uid := range ids {
			if v, ok := userMap[uid]; ok {
				detail = append(detail, v)
			} else {
				// 用户被删了也别让分组显示成空的
				detail = append(detail, groupMemberVO{Id: uid, Nickname: "已注销用户"})
			}
		}
		list = append(list, groupVO{Id: x.Id, Name: x.Name, Members: ids, Detail: detail})
	}

	return SuccessResp(c, groupListResp{List: list})
}

type saveGroupReq struct {
	Id      int32   `json:"id,omitempty"`
	Name    string  `json:"name,omitempty"`
	Members []int32 `json:"members,omitempty"`
}

// Save 新建 / 修改分组
// @Router /api/group/save [post]
func (g GroupHandler) Save(c echo.Context) error {
	ctx := c.(CustomContext)
	me := ctx.CurrentUser()
	if me == nil {
		return FailRespWithMsg(c, Fail, "请先登录")
	}

	var req saveGroupReq
	if err := c.Bind(&req); err != nil {
		return FailResp(c, ParamError)
	}

	name := strings.TrimSpace(req.Name)
	if name == "" {
		return FailRespWithMsg(c, Fail, "分组名称不能为空")
	}
	if len([]rune(name)) > 20 {
		return FailRespWithMsg(c, Fail, "分组名称最多 20 个字")
	}

	now := time.Now()
	members := db.JoinIds(req.Members)

	if req.Id > 0 {
		var group db.UserGroup
		if err := g.base.db.First(&group, req.Id).Error; err != nil {
			return FailRespWithMsg(c, Fail, "分组不存在")
		}
		if group.OwnerId != me.Id {
			return FailRespWithMsg(c, Fail, "不能修改别人的分组")
		}
		group.Name = name
		group.Members = members
		group.UpdatedAt = &now
		if err := g.base.db.Save(&group).Error; err != nil {
			g.base.log.Error().Msgf("保存好友分组失败: %v", err)
			return FailRespWithMsg(c, Fail, "保存失败")
		}
		return SuccessResp(c, h{"id": group.Id})
	}

	group := db.UserGroup{
		OwnerId:   me.Id,
		Name:      name,
		Members:   members,
		CreatedAt: &now,
		UpdatedAt: &now,
	}
	if err := g.base.db.Create(&group).Error; err != nil {
		g.base.log.Error().Msgf("创建好友分组失败: %v", err)
		return FailRespWithMsg(c, Fail, "创建失败")
	}
	return SuccessResp(c, h{"id": group.Id})
}

// Remove 删除分组
// @Router /api/group/remove [post]
func (g GroupHandler) Remove(c echo.Context) error {
	ctx := c.(CustomContext)
	me := ctx.CurrentUser()
	if me == nil {
		return FailRespWithMsg(c, Fail, "请先登录")
	}

	var req struct {
		Id int32 `json:"id"`
	}
	_ = c.Bind(&req)
	if req.Id <= 0 {
		return FailResp(c, ParamError)
	}

	var group db.UserGroup
	if err := g.base.db.First(&group, req.Id).Error; errors.Is(err, gorm.ErrRecordNotFound) {
		return FailRespWithMsg(c, Fail, "分组不存在")
	} else if err != nil {
		return FailRespWithMsg(c, Fail, "删除失败")
	}
	if group.OwnerId != me.Id {
		return FailRespWithMsg(c, Fail, "不能删除别人的分组")
	}

	if err := g.base.db.Delete(&db.UserGroup{}, req.Id).Error; err != nil {
		return FailRespWithMsg(c, Fail, "删除失败")
	}

	// 已经从分组里消失的 id 还挂在某些朋友圈的可见范围上，
	// 那条朋友圈就会变成「谁都不在范围内」。这里把它们从 visibleGroups 里剔掉，
	// 剔完为空就等于回到「所有人可见」—— 宁可放开也不要变成黑洞。
	g.cleanupDanglingGroup(req.Id)

	return SuccessResp(c, h{})
}

func (g GroupHandler) cleanupDanglingGroup(groupId int32) {
	token := "," + strconv.Itoa(int(groupId)) + ","
	var memos []db.Memo
	g.base.db.Select("id", "visibleGroups").Where("visibleGroups <> ''").Find(&memos)
	for _, m := range memos {
		groups := "," + m.VisibleGroups + ","
		if !strings.Contains(groups, token) {
			continue
		}
		next := strings.ReplaceAll(groups, token, ",")
		next = strings.Trim(next, ",")
		g.base.db.Model(&db.Memo{}).Where("id = ?", m.Id).Update("visibleGroups", next)
	}
}

// Users 可供拉进分组的用户列表（id / 用户名 / 昵称）。
//
// 只返回这三项：分组选人只需要"认得出是谁"，
// 邮箱、角色、最后登录时间这些不该给普通用户看到。
// @Router /api/group/users [post]
func (g GroupHandler) Users(c echo.Context) error {
	ctx := c.(CustomContext)
	me := ctx.CurrentUser()
	if me == nil {
		return FailRespWithMsg(c, Fail, "请先登录")
	}

	var users []db.User
	g.base.db.Select("id", "username", "nickname").Order("id asc").Find(&users)

	list := make([]groupMemberVO, 0, len(users))
	for _, u := range users {
		if u.Id == me.Id {
			continue // 自己不用进分组
		}
		n := u.Nickname
		if n == "" {
			n = u.Username
		}
		list = append(list, groupMemberVO{Id: u.Id, Username: u.Username, Nickname: n})
	}
	return SuccessResp(c, h{"list": list})
}
