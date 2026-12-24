package db

import (
	"time"

	"github.com/kingwrcy/moments/vo"
)

type Memo struct {
	Id              int32            `gorm:"column:id;primary_key;NOT NULL" json:"id,omitempty"`
	Content         string           `gorm:"column:content" json:"content,omitempty"`
	Imgs            string           `gorm:"column:imgs" json:"imgs,omitempty"`
	FavCount        int32            `gorm:"column:favCount;default:0;NOT NULL" json:"favCount,omitempty"`
	CommentCount    int32            `gorm:"column:commentCount;default:0;NOT NULL" json:"commentCount,omitempty"`
	UserId          int32            `gorm:"column:userId;NOT NULL" json:"userId,omitempty"`
	CreatedAt       *time.Time       `gorm:"column:createdAt;default:CURRENT_TIMESTAMP;NOT NULL" json:"createdAt,omitempty"`
	UpdatedAt       *time.Time       `gorm:"column:updatedAt;NOT NULL" json:"updatedAt,omitempty"`
	Music163Url     string           `gorm:"column:music163Url" json:"music163Url,omitempty"`
	BilibiliUrl     string           `gorm:"column:bilibiliUrl" json:"bilibiliUrl,omitempty"`
	Location        string           `gorm:"column:location" json:"location,omitempty"`
	ExternalUrl     string           `gorm:"column:externalUrl" json:"externalUrl,omitempty"`
	ExternalTitle   string           `gorm:"column:externalTitle" json:"externalTitle,omitempty"`
	ExternalFavicon string           `gorm:"column:externalFavicon;default:/favicon.png;NOT NULL" json:"externalFavicon,omitempty"`
	Pinned          *bool            `gorm:"column:pinned;default:false;NOT NULL" json:"pinned,omitempty"`
	Ext             string           `gorm:"column:ext;default:{};NOT NULL" json:"ext,omitempty"`
	ShowType        *int32           `gorm:"column:showType;default:1;NOT NULL" json:"showType,omitempty"`
	User            *User            `json:"user,omitempty"`
	Comments        []Comment        `json:"comments,omitempty"`
	Tags            *string          `json:"tags,omitempty"`
	ImgConfigs      *[]*vo.ImgConfig `gorm:"-" json:"imgConfigs,omitempty"`
	// VisibleGroups 可见分组（v47）：逗号分隔的 UserGroup.id。
	// 空字符串 = 所有人可见（默认）；非空 = 只有这些分组里的成员 + 作者本人可见。
	// 存 id 而不是成员快照：分组以后加人/减人要立刻生效，快照做不到这一点。
	VisibleGroups string `gorm:"column:visibleGroups;default:'';NOT NULL" json:"visibleGroups,omitempty"`
	// VisibleGroupNames 可见分组的名字（v50），由 handler 反查后填充。
	// 前端在日期右侧并排显示「分组：家人、同事」，没有分组就不显示。
	// 只对作者本人有意义（别人的分组是别人的私事），后端只给作者填充。
	VisibleGroupNames []string `gorm:"-" json:"visibleGroupNames,omitempty"`
	// 以下两个字段不入库，按请求上下文实时计算
	LikedByMe bool     `gorm:"-" json:"likedByMe"`
	LikeUsers []string `gorm:"-" json:"likeUsers,omitempty"`
	// LikeUids 和 LikeUsers 一一对应（同序），前端点昵称跳「对方的朋友圈」要用。
	// 只给名字不行：站内可能有两个同名用户，按名字反查会跳错人。
	LikeUids []int32 `gorm:"-" json:"likeUids,omitempty"`
}

func (m *Memo) TableName() string {
	return "Memo"
}
