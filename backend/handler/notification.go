package handler

import (
	"regexp"
	"strconv"
	"strings"

	"github.com/kingwrcy/moments/db"
	"github.com/labstack/echo/v4"
	"github.com/samber/do/v2"
)

// NotificationHandler 站内通知。
//
// 现阶段只服务一件事：评论 / 回复提醒。
// 为什么不用邮件而是站内通知：邮件要配 SMTP，而且用户平时根本不会去看；
// 站内通知挂在页面右上角的铃铛上，未读条数一眼能看见，点进去直接跳详情页。
type NotificationHandler struct {
	base BaseHandler
}

func NewNotificationHandler(injector do.Injector) *NotificationHandler {
	return &NotificationHandler{do.MustInvoke[BaseHandler](injector)}
}

type notificationListReq struct {
	Page       int  `json:"page"`
	Size       int  `json:"size"`
	OnlyUnread bool `json:"onlyUnread"`
}

// List godoc
//
//	@Tags		Notification
//	@Summary	通知列表
//	@Router		/api/notification/list [post]
func (n NotificationHandler) List(ctx echo.Context) error {
	context, ok := ctx.(CustomContext)
	if !ok {
		return FailResp(ctx, Fail)
	}
	currentUser := context.CurrentUser()
	if currentUser == nil {
		return FailResp(ctx, TokenMissing)
	}

	var req notificationListReq
	_ = ctx.Bind(&req)
	if req.Page <= 0 {
		req.Page = 1
	}
	if req.Size <= 0 {
		req.Size = 20
	}
	if req.Size > 100 {
		req.Size = 100
	}

	query := n.base.db.Model(&db.Notification{}).Where("userId = ?", currentUser.Id)
	if req.OnlyUnread {
		query = query.Where("isRead = ?", 0)
	}

	var total int64
	query.Count(&total)

	list := make([]db.Notification, 0, req.Size)
	if err := query.Order("id desc").
		Offset((req.Page - 1) * req.Size).
		Limit(req.Size).
		Find(&list).Error; err != nil {
		return FailRespWithMsg(ctx, Fail, "读取通知失败")
	}

	var unread int64
	n.base.db.Model(&db.Notification{}).
		Where("userId = ? AND isRead = ?", currentUser.Id, 0).
		Count(&unread)

	return SuccessResp(ctx, h{
		"list":    list,
		"total":   total,
		"unread":  unread,
		"hasNext": int64((req.Page-1)*req.Size+len(list)) < total,
	})
}

// UnreadCount godoc
//
//	@Tags		Notification
//	@Summary	未读通知条数（铃铛角标）
//	@Router		/api/notification/unreadCount [post]
func (n NotificationHandler) UnreadCount(ctx echo.Context) error {
	context, ok := ctx.(CustomContext)
	if !ok {
		return FailResp(ctx, Fail)
	}
	currentUser := context.CurrentUser()
	if currentUser == nil {
		return FailResp(ctx, TokenMissing)
	}

	var unread int64
	n.base.db.Model(&db.Notification{}).
		Where("userId = ? AND isRead = ?", currentUser.Id, 0).
		Count(&unread)

	return SuccessResp(ctx, h{"count": unread})
}

type markReadReq struct {
	// Ids 为空表示「全部标记已读」
	Ids []int32 `json:"ids"`
}

// MarkRead godoc
//
//	@Tags		Notification
//	@Summary	标记通知已读
//	@Router		/api/notification/markRead [post]
func (n NotificationHandler) MarkRead(ctx echo.Context) error {
	context, ok := ctx.(CustomContext)
	if !ok {
		return FailResp(ctx, Fail)
	}
	currentUser := context.CurrentUser()
	if currentUser == nil {
		return FailResp(ctx, TokenMissing)
	}

	var req markReadReq
	_ = ctx.Bind(&req)

	query := n.base.db.Model(&db.Notification{}).Where("userId = ?", currentUser.Id)
	if len(req.Ids) > 0 {
		query = query.Where("id in ?", req.Ids)
	}
	if err := query.Update("isRead", true).Error; err != nil {
		return FailRespWithMsg(ctx, Fail, "标记失败")
	}
	return SuccessResp(ctx, h{})
}

// Remove godoc
//
//	@Tags		Notification
//	@Summary	删除单条通知（左滑删除）
//	@Param		id	query	int	true	"通知ID"
//	@Router		/api/notification/remove [post]
func (n NotificationHandler) Remove(ctx echo.Context) error {
	context, ok := ctx.(CustomContext)
	if !ok {
		return FailResp(ctx, Fail)
	}
	currentUser := context.CurrentUser()
	if currentUser == nil {
		return FailResp(ctx, TokenMissing)
	}

	id, err := strconv.Atoi(ctx.QueryParam("id"))
	if err != nil || id <= 0 {
		return FailResp(ctx, ParamError)
	}

	// 带上 userId 作为条件，避免拿到别人的 id 就能删别人的通知
	res := n.base.db.Where("id = ? AND userId = ?", id, currentUser.Id).Delete(&db.Notification{})
	if res.Error != nil {
		return FailRespWithMsg(ctx, Fail, "删除失败")
	}
	return SuccessResp(ctx, h{"deleted": res.RowsAffected})
}

// Clear godoc
//
//	@Tags		Notification
//	@Summary	清空全部通知
//	@Router		/api/notification/clear [post]
func (n NotificationHandler) Clear(ctx echo.Context) error {
	context, ok := ctx.(CustomContext)
	if !ok {
		return FailResp(ctx, Fail)
	}
	currentUser := context.CurrentUser()
	if currentUser == nil {
		return FailResp(ctx, TokenMissing)
	}

	if err := n.base.db.Where("userId = ?", currentUser.Id).Delete(&db.Notification{}).Error; err != nil {
		return FailRespWithMsg(ctx, Fail, "清空失败")
	}
	return SuccessResp(ctx, h{})
}

/* ------------------------------------------------------------------ *
 * 通知生成（由 AddComment 调用）
 * ------------------------------------------------------------------ */

// 单用户最多保留多少条通知，超出按 id 从旧到新裁掉。
// 站内通知是"看一眼就过"的东西，留太多只是拖慢列表。
const notificationKeepPerUser = 300

var (
	reMarkdownImage = regexp.MustCompile(`!\[[^\]]*\]\([^)]*\)`)
	reMarkdownLink  = regexp.MustCompile(`\[([^\]]*)\]\([^)]*\)`)
	reImageTag      = regexp.MustCompile(`(?i)<img[^>]*>`)
	reTagBracket    = regexp.MustCompile(`<[^>]{1,200}>`)
	reSpaces        = regexp.MustCompile(`\s+`)
)

// plainExcerpt 把 markdown / html 抹平成一句纯文本摘要。
// 通知列表里要的是一眼能读懂的上下文，不是原样的语法符号。
func plainExcerpt(raw string, limit int) string {
	s := raw
	s = reMarkdownImage.ReplaceAllString(s, "")
	s = reImageTag.ReplaceAllString(s, "")
	s = reMarkdownLink.ReplaceAllString(s, "$1")
	s = reTagBracket.ReplaceAllString(s, "")
	s = strings.NewReplacer("\r", " ", "\n", " ", "\t", " ").Replace(s)
	s = reSpaces.ReplaceAllString(s, " ")
	s = strings.TrimSpace(s)

	rs := []rune(s)
	if len(rs) > limit {
		return string(rs[:limit]) + "…"
	}
	return s
}

// createCommentNotifications 评论落库后生成站内通知。
//
// 规则：
//  1. 直接评论朋友圈 → 通知「朋友圈作者」+「这条朋友圈下所有留过言的人」
//     （都排除评论者自己；同一人只发一条，避免作者又是留言者时收到两遍）
//  2. 回复某条评论 → 只通知被回复的那个人（跟微信一致，不打扰其他人）；
//     被回复的是匿名游客（没有账号）时，回落到朋友圈作者
//  3. 自己评论自己不发通知
func (c CommentHandler) createCommentNotifications(comment db.Comment, actorId int32, actorName string) {
	var memo db.Memo
	if err := c.base.db.First(&memo, comment.MemoId).Error; err != nil {
		return
	}

	// targetId → 通知类型
	targets := make(map[int32]string, 4)

	if comment.ReplyToId > 0 {
		// 回复某条评论
		var target db.Comment
		if err := c.base.db.First(&target, comment.ReplyToId).Error; err == nil {
			if uid, convErr := strconv.Atoi(strings.TrimSpace(target.Author)); convErr == nil && uid > 0 {
				targets[int32(uid)] = db.NotifTypeCommentReply
			}
		}
		// 被回复的人没有账号（匿名留言）：退回通知朋友圈作者
		if len(targets) == 0 && memo.UserId > 0 {
			targets[memo.UserId] = db.NotifTypeMemoComment
		}
	} else {
		// 直接评论：作者 + 全部留言过的人
		if memo.UserId > 0 {
			targets[memo.UserId] = db.NotifTypeMemoComment
		}
		var authors []string
		if err := c.base.db.Model(&db.Comment{}).
			Where("memoId = ? AND author <> ''", comment.MemoId).
			Distinct().
			Pluck("author", &authors).Error; err == nil {
			for _, a := range authors {
				uid, convErr := strconv.Atoi(strings.TrimSpace(a))
				if convErr != nil || uid <= 0 {
					continue
				}
				if _, exists := targets[int32(uid)]; !exists {
					targets[int32(uid)] = db.NotifTypeMemoComment
				}
			}
		}
	}

	if len(targets) == 0 {
		return
	}

	memoText := plainExcerpt(memo.Content, 40)
	content := plainExcerpt(comment.Content, 80)
	createdAt := comment.CreatedAt

	for userId, notifType := range targets {
		// 自己给自己不打扰
		if userId <= 0 || userId == actorId {
			continue
		}

		item := db.Notification{
			UserId:    userId,
			ActorId:   actorId,
			ActorName: actorName,
			MemoId:    comment.MemoId,
			CommentId: comment.Id,
			Type:      notifType,
			Content:   content,
			MemoText:  memoText,
			IsRead:    false,
			CreatedAt: createdAt,
		}
		if err := c.base.db.Create(&item).Error; err != nil {
			c.base.log.Error().Msgf("生成站内通知失败,userId=%d,err=%s", userId, err)
			continue
		}
		c.trimNotifications(userId)
	}
}

// trimNotifications 把单个用户的通知数量裁到上限以内。
func (c CommentHandler) trimNotifications(userId int32) {
	var count int64
	c.base.db.Model(&db.Notification{}).Where("userId = ?", userId).Count(&count)
	if count <= notificationKeepPerUser {
		return
	}
	keep := make([]int32, 0, notificationKeepPerUser)
	if err := c.base.db.Model(&db.Notification{}).
		Where("userId = ?", userId).
		Order("id desc").
		Limit(notificationKeepPerUser).
		Pluck("id", &keep).Error; err != nil {
		return
	}
	if len(keep) == 0 {
		return
	}
	c.base.db.Where("userId = ? AND id NOT IN ?", userId, keep).Delete(&db.Notification{})
}

// deleteNotificationsByComment 评论被删时，删掉指向这条评论的通知。
// 不删的话铃铛里会留下一条点进去 404 的僵尸记录。
func (c CommentHandler) deleteNotificationsByComment(commentId int32) {
	if commentId <= 0 {
		return
	}
	c.base.db.Where("commentId = ?", commentId).Delete(&db.Notification{})
}
