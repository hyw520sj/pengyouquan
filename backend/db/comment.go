package db

import (
	"time"
)

type Comment struct {
	Id         int32  `gorm:"column:id;primary_key;NOT NULL" json:"id,omitempty"`
	Content    string `gorm:"column:content" json:"content,omitempty"`
	ReplyTo    string `gorm:"column:replyTo" json:"replyTo,omitempty"`
	ReplyEmail string `gorm:"column:replyEmail" json:"replyEmail,omitempty"`
	// ReplyToId 被回复评论的主键。ReplyTo 只是一个用户名，
	// 同名用户 / 匿名用户改名字都会指错人，站内通知必须靠这个精确找人。
	ReplyToId int32 `gorm:"column:replyToId" json:"replyToId,omitempty"`
	Username   string `gorm:"column:username" json:"username,omitempty"`
	Email      string `gorm:"column:email" json:"email,omitempty"`
	Website    string `gorm:"column:website" json:"website,omitempty"`

	CreatedAt *time.Time `gorm:"column:createdAt;default:CURRENT_TIMESTAMP;NOT NULL" json:"createdAt,omitempty"`
	UpdatedAt *time.Time `gorm:"column:updatedAt;NOT NULL" json:"updatedAt,omitempty"`
	MemoId    int32      `gorm:"column:memoId;NOT NULL" json:"memoId,omitempty"`
	Author    string     `gorm:"column:author" json:"author,omitempty"`
	Memo      *Memo      `json:"memo,omitempty"`

	// ReplyToAuthor 被回复评论的作者 id（ReplyToId → 那条评论的 Author）。
	// 不入库，返回列表时按 replyToId 批量反查填进来，
	// 前端「回复 XXX」里的 XXX 要能点进对方的朋友圈。
	ReplyToAuthor string `gorm:"-" json:"replyToAuthor,omitempty"`
}

func (c *Comment) TableName() string {
	return "Comment"
}
