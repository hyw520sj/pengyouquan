package handler

import (
	"github.com/kingwrcy/moments/db"
	"github.com/kingwrcy/moments/vo"
	"github.com/labstack/echo/v4"
	"github.com/rs/zerolog"
	"github.com/samber/do/v2"
	"gorm.io/gorm"
)

type BizError = int
type h = map[string]any

const (
	SUCCESS      BizError = 0
	Fail         BizError = 1
	ParamError   BizError = 2
	TokenInvalid BizError = 3
	TokenMissing BizError = 4
)

var errorMessageMap = map[BizError]string{
	SUCCESS:      "成功",
	Fail:         "失败",
	ParamError:   "参数错误",
	TokenInvalid: "Token无效",
	TokenMissing: "Token缺失",
}

type BaseHandler struct {
	injector do.Injector
	cfg      *vo.AppConfig
	db       *gorm.DB
	log      zerolog.Logger
}

func NewBaseHandler(injector do.Injector) (BaseHandler, error) {
	return BaseHandler{
		injector: injector,
		cfg:      do.MustInvoke[*vo.AppConfig](injector),
		db:       do.MustInvoke[*gorm.DB](injector),
		log:      do.MustInvoke[zerolog.Logger](injector),
	}, nil
}

type Resp[T any] struct {
	Code    BizError `json:"code"`
	Message string   `json:"message,omitempty"`
	Data    T        `json:"data,omitempty"`
}

func SuccessResp[T any](c echo.Context, data T) error {
	resp := Resp[T]{
		Code:    SUCCESS,
		Message: "",
		Data:    data,
	}
	return c.JSON(200, resp)
}

func FailResp(c echo.Context, code BizError) error {
	resp := Resp[any]{
		Code:    code,
		Message: errorMessageMap[code],
		Data:    nil,
	}
	return c.JSON(200, resp)
}

func FailRespWithMsg(c echo.Context, code BizError, message string) error {
	resp := Resp[any]{
		Code:    code,
		Message: message,
		Data:    nil,
	}
	return c.JSON(200, resp)
}

type CustomContext struct {
	echo.Context
	current *db.User
}

func (c *CustomContext) SetUser(user *db.User) {
	c.current = user
}
func (c *CustomContext) CurrentUser() *db.User {
	return c.current
}

// IsAdmin 判断当前登录者是否为管理员。
// 兼容历史数据：role 尚未初始化时，id=1 依旧视为管理员。
func (c *CustomContext) IsAdmin() bool {
	if c.current == nil {
		return false
	}
	return c.current.Role == "admin" || c.current.Id == 1
}

// IsReadonly 判断当前登录者是否为只读账号
func (c *CustomContext) IsReadonly() bool {
	if c.current == nil {
		return false
	}
	return c.current.Role == "readonly"
}
