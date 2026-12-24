package middleware

import (
	"net/http"
	"strings"

	"github.com/golang-jwt/jwt/v5"
	model "github.com/kingwrcy/moments/db"
	"github.com/kingwrcy/moments/handler"
	"github.com/kingwrcy/moments/vo"
	"github.com/labstack/echo/v4"
	"github.com/samber/do/v2"
	"gorm.io/gorm"
)

// writePaths 所有会产生数据变更的接口。只读账号（role=readonly）访问这些路径一律拒绝。
// 用精确匹配而非前缀，避免误伤 /api/user/profile 这类读接口。
var writePaths = map[string]bool{
	"/api/memo/save":           true,
	"/api/memo/remove":         true,
	"/api/memo/like":           true,
	"/api/memo/setPinned":      true,
	"/api/comment/add":         true,
	"/api/comment/remove":      true,
	"/api/file/upload":         true,
	"/api/file/clean":          true,
	"/api/file/s3PreSigned":    true,
	"/api/user/saveProfile":    true,
	"/api/user/adminUpdate":    true,
	"/api/user/adminDelete":    true,
	"/api/friend/add":          true,
	"/api/friend/delete":       true,
	"/api/sysConfig/save":      true,
	// 删除标签会改写所有相关朋友圈的 tags 字段，属于写操作
	"/api/tag/remove": true,
	// 好友分组：建组/改组/删组都是写操作
	"/api/group/save":   true,
	"/api/group/remove": true,
}

func isWritePath(path string) bool {
	if writePaths[path] {
		return true
	}
	// 部分写接口把参数放在 query 上，但路径本身是固定的，无需再做前缀判断
	return false
}

func Auth(injector do.Injector) echo.MiddlewareFunc {
	cfg := do.MustInvoke[*vo.AppConfig](injector)
	db := do.MustInvoke[*gorm.DB](injector)

	// 登录门禁：只开放注册、登录、系统配置读取、当前用户公开资料。
	// 其余 /api 接口（朋友圈列表、详情、点赞、评论、友链等）一律要求登录，
	// 未携带有效 x-api-token 直接返回 TokenMissing。
	ignores := []string{
		"/api/user/reg",
		"/api/user/login",
		"/api/sysConfig/get",
		// 布局组件在每个页面（含登录页）都会调用它来渲染封面/昵称，
		// 不放行会导致未登录时返回 code 4 -> 前端跳转 -> 布局再调用 -> 无限刷新。
		// handler 侧已对该匿名分支剔除 email 字段，只暴露公开资料。
		"/api/user/profile",
	}

	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c echo.Context) error {
			path := c.Request().URL.Path

			// 跨域预检请求直接放行：OPTIONS 不会携带 x-api-token，
			// 若在这里拦掉，App / 独立部署的 H5 根本无法发起任何请求。
			// 真正的安全边界是后面的 token 校验，预检本身不触碰数据。
			if c.Request().Method == http.MethodOptions {
				return next(c)
			}

			// /rss 是独立于 /api 的路由组（见 router.go 的 rssGroup），
			// 原本不在 /api 前缀下，会绕过门禁把全部朋友圈内容以 XML 形式公开。
			// 这里单独把它纳入鉴权，未登录一律拒绝。
			isRss := path == "/rss" || strings.HasPrefix(path, "/rss/")

			// 非 /api、非 /rss 路径不受本中间件限制（静态页面、前端资源等）
			if !strings.HasPrefix(path, "/api") && !isRss {
				return next(c)
			}

			tokenStr := c.Request().Header.Get("x-api-token")
			cc := handler.CustomContext{Context: c}

			// 带 token：校验并注入当前用户
			if tokenStr != "" {
				token, err := jwt.Parse(tokenStr, func(token *jwt.Token) (any, error) {
					return []byte(cfg.JwtKey), nil
				})

				if err != nil || !token.Valid {
					return handler.FailResp(c, handler.TokenInvalid)
				}

				claims := token.Claims.(jwt.MapClaims)

				var user model.User
				// 注意必须带上 role，否则后续权限判断拿到的角色永远是空字符串
				db.Select("username", "nickname", "slogan", "id", "avatarUrl", "coverUrl", "email", "role").First(&user, claims["userId"])
				if user.Id == 0 {
					// token 有效但用户已被管理员删除，按 token 失效处理
					return handler.FailResp(c, handler.TokenInvalid)
				}
				// 只读角色：拦截一切写操作，避免前端绕过按钮直接调接口
				if user.Role == "readonly" && isWritePath(c.Request().URL.Path) {
					return handler.FailRespWithMsg(c, handler.Fail, "只读账号无权执行此操作")
				}
				cc.SetUser(&user)
				return next(cc)
			}

			// 无 token：仅白名单与静态资源可见
			for _, url := range ignores {
				if path == url {
					return next(cc)
				}
			}
			// 上传文件与用户头像等静态资源保持公开（否则登录页也加载不出图片）
			if strings.HasPrefix(path, "/upload") || strings.HasPrefix(path, "/api/user/profile/") {
				return next(cc)
			}
			return handler.FailResp(c, handler.TokenMissing)
		}
	}
}
