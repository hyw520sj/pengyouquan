package db

import "time"

// Notification 站内通知（目前只用于评论 / 回复提醒）。
//
// 设计要点：
//   - UserId 是「收到通知的人」，ActorId/ActorName 是「触发通知的人」。
//     两者相等时不生成通知，自己回复自己不打扰。
//   - 通知只存快照（ActorName / Content / MemoText），
//     评论或朋友圈被删掉后仍能显示一条可读的历史，不必做级联 join。
//   - IsRead 用布尔，前端铃铛角标统计 IsRead=false 的条数。
type Notification struct {
	Id        int32      `gorm:"column:id;primary_key;NOT NULL" json:"id,omitempty"`
	UserId    int32      `gorm:"column:userId;index:idx_notification_user;NOT NULL" json:"userId,omitempty"`
	ActorId   int32      `gorm:"column:actorId" json:"actorId,omitempty"`
	ActorName string     `gorm:"column:actorName" json:"actorName,omitempty"`
	MemoId    int32      `gorm:"column:memoId;index:idx_notification_memo;NOT NULL" json:"memoId,omitempty"`
	CommentId int32      `gorm:"column:commentId" json:"commentId,omitempty"`
	Type      string     `gorm:"column:type" json:"type,omitempty"`         // memo_comment | comment_reply
	Content   string     `gorm:"column:content" json:"content,omitempty"`   // 评论正文快照（截断）
	MemoText  string     `gorm:"column:memoText" json:"memoText,omitempty"` // 朋友圈正文摘要
	IsRead    bool       `gorm:"column:isRead;default:false;NOT NULL" json:"isRead"`
	CreatedAt *time.Time `gorm:"column:createdAt;default:CURRENT_TIMESTAMP;NOT NULL" json:"createdAt,omitempty"`
}

func (n *Notification) TableName() string {
	return "Notification"
}

const (
	// NotifTypeMemoComment 别人评论了我的朋友圈
	NotifTypeMemoComment = "memo_comment"
	// NotifTypeCommentReply 别人回复了我的评论
	NotifTypeCommentReply = "comment_reply"
)
