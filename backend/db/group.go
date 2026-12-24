package db

import (
	"strconv"
	"strings"
	"time"
)

// UserGroup 好友分组（v47）。
//
// 用途：发布朋友圈时把可见范围限定成「这几个分组里的人可见」。
//
// Members 直接存逗号分隔的用户 id，不建关联表：
//   - 一个分组就是「我自己挑的一批人」，量级在几十；
//   - 每次判可见性都要读分组，单独建表就多一次 join，
//     而且查 SQLite 的 `',' || members || ',' LIKE '%,7,%'` 已经够快。
type UserGroup struct {
	Id        int32      `gorm:"column:id;primary_key;NOT NULL" json:"id"`
	OwnerId   int32      `gorm:"column:ownerId;NOT NULL;index" json:"ownerId"`
	Name      string     `gorm:"column:name;NOT NULL" json:"name"`
	Members   string     `gorm:"column:members;default:'';NOT NULL" json:"members"`
	CreatedAt *time.Time `gorm:"column:createdAt;default:CURRENT_TIMESTAMP;NOT NULL" json:"createdAt,omitempty"`
	UpdatedAt *time.Time `gorm:"column:updatedAt;NOT NULL" json:"updatedAt,omitempty"`
}

func (g *UserGroup) TableName() string {
	return "UserGroup"
}

// MemberIds 把 Members 拆成 id 列表，脏数据直接跳过。
func (g *UserGroup) MemberIds() []int32 {
	out := make([]int32, 0, 8)
	for _, s := range strings.Split(g.Members, ",") {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		if n, err := strconv.Atoi(s); err == nil && n > 0 {
			out = append(out, int32(n))
		}
	}
	return out
}

// JoinIds 把 id 列表拼成 Members 的样子（去重 + 去 0）。
func JoinIds(ids []int32) string {
	seen := make(map[int32]bool, len(ids))
	parts := make([]string, 0, len(ids))
	for _, id := range ids {
		if id <= 0 || seen[id] {
			continue
		}
		seen[id] = true
		parts = append(parts, strconv.Itoa(int(id)))
	}
	return strings.Join(parts, ",")
}

// SplitIds 把 JoinIds 存下来的 CSV 拆回 id 列表（v50）。
// 脏数据（空串、非数字、<=0）直接跳过，不报错。
func SplitIds(raw string) []int32 {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	out := make([]int32, 0, 8)
	for _, s := range strings.Split(raw, ",") {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		if n, err := strconv.Atoi(s); err == nil && n > 0 {
			out = append(out, int32(n))
		}
	}
	return out
}
