package main

import (
	"embed"
	"fmt"
	"net/http"
	"strings"

	"github.com/ilyakaznacheev/cleanenv"
	_ "github.com/joho/godotenv/autoload"
	"github.com/kingwrcy/moments/db"
	_ "github.com/kingwrcy/moments/docs"
	"github.com/kingwrcy/moments/handler"
	"github.com/kingwrcy/moments/log"
	myMiddleware "github.com/kingwrcy/moments/middleware"
	"github.com/kingwrcy/moments/vo"
	"github.com/labstack/echo/v4"
	"github.com/labstack/echo/v4/middleware"
	"github.com/rs/zerolog"
	"github.com/samber/do/v2"
	_ "github.com/swaggo/echo-swagger"
	"gorm.io/gorm"
)

var version string
var commitId string

var staticFiles *embed.FS

func newEchoEngine(_ do.Injector) (*echo.Echo, error) {
	e := echo.New()
	return e, nil
}

// @title	Moments API
// @version	0.2.1
func main() {
	injector := do.New()
	var cfg vo.AppConfig

	err := cleanenv.ReadEnv(&cfg)
	if err != nil {
		fmt.Printf("读取配置文件异常:%s", err)
		return
	}

	if version == "" {
		version = "unknown"
	}

	if commitId == "" {
		commitId = "unknown"
	}

	do.ProvideValue(injector, &cfg)
	do.Provide(injector, log.NewLogger)

	myLogger := do.MustInvoke[zerolog.Logger](injector)

	myLogger.Info().Msgf("version = %s", version)
	myLogger.Info().Msgf("commitId = %s", commitId)

	handleEmptyConfig(myLogger, &cfg)
	cfg.Version = version
	cfg.CommitId = commitId

	backupDatabase(myLogger, &cfg)

	do.Provide(injector, db.NewDB)
	do.Provide(injector, newEchoEngine)
	do.Provide(injector, handler.NewBaseHandler)

	tx := do.MustInvoke[*gorm.DB](injector)

	e := do.MustInvoke[*echo.Echo](injector)

	// CORS 必须注册在 Auth 之前。
	// 原因：App（Capacitor WebView，origin 是 http://localhost）和独立部署的 H5
	// 都属于跨域访问，浏览器会先发 OPTIONS 预检，而预检请求不携带 token。
	// 一旦 Auth 先执行，预检就被当成"未登录"打回，跨域请求根本发不出去。
	//
	// 这里默认允许任意 Origin：服务本身靠 x-api-token 鉴权，不靠同源策略；
	// 如果显式配置了 CORS_ORIGIN，则收敛成白名单。
	if cfg.CorsOrigin != "" {
		e.Use(middleware.CORSWithConfig(middleware.CORSConfig{
			AllowCredentials: true,
			AllowOrigins:     strings.Split(cfg.CorsOrigin, ","),
			AllowMethods:     []string{http.MethodGet, http.MethodPost, http.MethodOptions},
			AllowHeaders:     []string{echo.HeaderContentType, echo.HeaderAuthorization, "X-API-TOKEN"},
			MaxAge:           86400,
		}))
	} else {
		e.Use(middleware.CORSWithConfig(middleware.CORSConfig{
			AllowCredentials: true,
			AllowOriginFunc:  func(string) (bool, error) { return true, nil },
			AllowMethods:     []string{http.MethodGet, http.MethodPost, http.MethodOptions},
			AllowHeaders:     []string{echo.HeaderContentType, echo.HeaderAuthorization, "X-API-TOKEN"},
			MaxAge:           86400,
		}))
	}

	e.Use(myMiddleware.Auth(injector))

	setupRouter(injector)

	if staticFiles != nil {
		e.Use(middleware.StaticWithConfig(middleware.StaticConfig{
			Root:       "public",
			HTML5:      true,
			IgnoreBase: false,
			Browse:     false,
			Filesystem: http.FS(staticFiles),
			Skipper: func(c echo.Context) bool {
				p := c.Request().URL.Path
				/*
				 * 这两个前缀必须绕过 SPA fallback。
				 *
				 * 全局这个中间件是 HTML5:true —— 任何找不到的路径都吐
				 * 200 + index.html。对页面路由是对的，但对静态资源是灾难：
				 *
				 *   · /upload/xxx.jpg 不存在时返回一段 HTML，
				 *     <img> 解码失败 → 破图；前端 XHR 看到 200 以为成功，
				 *     照样把 src 换过去 → 「查看原图后黑屏」。
				 *   · /preview/xxx.jpg 同理。
				 *
				 * 放行给各自的 group 处理，它们会正确返回 404。
				 */
				return strings.HasPrefix(p, "/swagger/") ||
					strings.HasPrefix(p, "/upload/")
			},
		}))
	}

	migrateTo3(tx, myLogger)
	handler.StartBackupScheduler(injector)
	migrateIframeVideoUrl(tx, myLogger)
	migrateFriendLink(tx, myLogger)
	migrateUserRole(tx, myLogger)

	e.HideBanner = true
	err = e.Start(fmt.Sprintf(":%d", cfg.Port))
	if err == nil {
		myLogger.Info().Msgf("服务端启动成功,监听:%d端口...", cfg.Port)
	} else {
		myLogger.Fatal().Msgf("服务启动失败,错误原因:%s", err)
	}
}
