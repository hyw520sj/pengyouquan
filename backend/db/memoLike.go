package db

import "time"

// MemoLike 记录「谁点了赞」，替代原来只加 favCount 的匿名计数方式。
// (MemoId, UserId) 建唯一索引，保证同一用户对同一条 memo 只有一条记录，可反复 toggle。
type MemoLike struct {
	Id        int32      `gorm:"column:id;primary_key;NOT NULL" json:"id,omitempty"`
	MemoId    int32      `gorm:"column:memoId;NOT NULL;uniqueIndex:idx_memo_user" json:"memoId,omitempty"`
	UserId    int32      `gorm:"column:userId;NOT NULL;uniqueIndex:idx_memo_user" json:"userId,omitempty"`
	CreatedAt *time.Time `gorm:"column:createdAt;default:CURRENT_TIMESTAMP;NOT NULL" json:"createdAt,omitempty"`
}

func (m *MemoLike) TableName() string {
	return "MemoLike"
}
