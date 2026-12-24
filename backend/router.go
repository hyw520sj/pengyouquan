package main

import (
	"github.com/kingwrcy/moments/handler"
	"github.com/kingwrcy/moments/vo"
	"github.com/labstack/echo/v4"
	"github.com/labstack/echo/v4/middleware"
	"github.com/samber/do/v2"
	echoSwagger "github.com/swaggo/echo-swagger"
)

func setupRouter(injector do.Injector) {
	userHandler := handler.NewUserHandler(injector)
	memoHandler := handler.NewMemoHandler(injector)
	commentHandler := handler.NewCommentHandler(injector)
	sycConfigHandler := handler.NewSysConfigHandler(injector)
	fileHandler := handler.NewFileHandler(injector)
	tagHandler := handler.NewTagHandler(injector)
	rssHandler := handler.NewRssHandler(injector)
	e := do.MustInvoke[*echo.Echo](injector)
	cfg := do.MustInvoke[*vo.AppConfig](injector)

	apiGroup := e.Group("/api")

	userGroup := apiGroup.Group("/user")
	userGroup.POST("/login", userHandler.Login)
	userGroup.POST("/reg", userHandler.Reg)
	userGroup.POST("/profile", userHandler.Profile)
	userGroup.POST("/profile/:username", userHandler.ProfileForUser)
	userGroup.POST("/saveProfile", userHandler.SaveProfile)

	// 管理员用户管理（handler 内部校验 admin 角色）
	userGroup.POST("/list", userHandler.AdminListUsers)
	userGroup.POST("/adminUpdate", userHandler.AdminUpdateUser)
	userGroup.POST("/adminDelete", userHandler.AdminDeleteUser)

	memoGroup := apiGroup.Group("/memo")
	memoGroup.POST("/list", memoHandler.ListMemos)
	memoGroup.POST("/save", memoHandler.SaveMemo)
	memoGroup.POST("/remove", memoHandler.RemoveMemo)
	memoGroup.POST("/adminClean", memoHandler.AdminCleanMemos)
	memoGroup.POST("/like", memoHandler.LikeMemo)
	memoGroup.POST("/get", memoHandler.GetMemo)
	memoGroup.POST("/setPinned", memoHandler.SetPinned)
	// v39：给老动态里的本地视频补封面帧（客户端抓帧后回写，幂等）
	memoGroup.POST("/setVideoPoster", memoHandler.SetVideoPoster)
	memoGroup.POST("/getFaviconAndTitle", memoHandler.GetFaviconAndTitle)
	memoGroup.POST("/getDoubanMovieInfo", memoHandler.GetDoubanMovieInfo)
	memoGroup.POST("/getDoubanBookInfo", memoHandler.GetDoubanBookInfo)
	memoGroup.POST("/doubanSearch", memoHandler.SearchDouban)
	memoGroup.POST("/doubanDetail", memoHandler.GetDoubanDetail)
	// 微信读书：图书来源的第二个选项，拿到 bookId 才能拼 App 深链
	memoGroup.POST("/wereadSearch", memoHandler.SearchWeread)
	memoGroup.POST("/wereadDetail", memoHandler.GetWereadDetail)
	// 音乐/视频关键词搜索：编辑器里选 ID 用，省得先去别的站点查
	memoGroup.POST("/mediaSearch", memoHandler.SearchMedia)
	// 可选音乐平台（网易云 / QQ / 酷我…），前端据此渲染音源标签
	memoGroup.POST("/mediaPlatforms", memoHandler.ListMediaPlatforms)
	// v33：朋友圈里所有人发过的歌，给全局播放器当播放列表（跨页面一首接一首）
	memoGroup.POST("/musicList", memoHandler.ListMusic)

	// 豆瓣图片代理：<img> 标签带不了 token，所以注册在 /api 之外，
	// handler 内部用域名白名单限制只能取豆瓣图床。
	e.GET("/douban-image", memoHandler.ProxyDoubanImage)

	// 音乐代理（Meting 协议）。朋友圈里存的音乐地址统一指向这里，
	// 公共 Meting 实例挂了会自动换下一个，不用改历史数据。
	e.GET("/meting", memoHandler.Meting)

	// B 站 / 网易云封面代理：这两家图床按 Referer 防盗链，直连一律 403。
	e.GET("/mm-image", memoHandler.ProxyMediaImage)

	// v40：点开大图时默认加载的「压缩预览图」（原分辨率 + JPEG q20，按需生成并落盘）。
	// 同样在 /api 之外 —— <img> 带不了 token。路径就是原图路径前面加 /preview，
	// 越界/非图片/不认识的格式一律 302 回原图，保证永远有图可看。
	e.GET("/preview/*", memoHandler.PreviewImage)

	commentGroup := apiGroup.Group("/comment")
	commentGroup.POST("/add", commentHandler.AddComment)
	commentGroup.POST("/remove", commentHandler.RemoveComment)

	// 站内通知：铃铛角标 + 通知列表 + 标记已读
	notificationHandler := handler.NewNotificationHandler(injector)
	notificationGroup := apiGroup.Group("/notification")
	notificationGroup.POST("/list", notificationHandler.List)
	notificationGroup.POST("/unreadCount", notificationHandler.UnreadCount)
	notificationGroup.POST("/markRead", notificationHandler.MarkRead)
	notificationGroup.POST("/remove", notificationHandler.Remove)
	notificationGroup.POST("/clear", notificationHandler.Clear)

	sycConfigGroup := apiGroup.Group("/sysConfig")
	backupHandler := handler.NewBackupHandler(injector)
	sycConfigGroup.POST("/backupNow", backupHandler.BackupNow)
	sycConfigGroup.POST("/backupList", backupHandler.BackupList)
	sycConfigGroup.POST("/restore", backupHandler.Restore)
	sycConfigGroup.POST("/undoRestore", backupHandler.UndoRestore)
	// v62：一次性补抽历史实况照片的短片（v60/v61 的判定算法在真机上没抽出来）
	sycConfigGroup.POST("/rebuildLivePhotos", backupHandler.RebuildLivePhotos)
	sycConfigGroup.POST("/save", sycConfigHandler.SaveConfig)
	sycConfigGroup.POST("/get", sycConfigHandler.GetConfig)
	sycConfigGroup.POST("/getFull", sycConfigHandler.GetFullConfig)

	tagGroup := apiGroup.Group("/tag")
	tagGroup.POST("/list", tagHandler.List)
	// v49：标签管理里删除一个标签（只摘标签，不动朋友圈）
	tagGroup.POST("/remove", tagHandler.Remove)

	fileGroup := apiGroup.Group("/file")
	fileGroup.POST("/exist", fileHandler.Exist)
	fileGroup.POST("/upload", fileHandler.Upload)
	fileGroup.POST("/clean", fileHandler.Clean)
	fileGroup.POST("/discard", fileHandler.DiscardDraft)
	fileGroup.POST("/s3PreSigned", fileHandler.S3PreSigned)

	uploadGroup := e.Group("/upload")
	/*
	 * 上传文件必须带长缓存。
	 *
	 * 文件名是内容 sha256（或者是“标题+hash”），内容永不改变；真要改内容时
	 * 会生成新文件名、URL 也跟着变。所以这里给 30 天缓存是安全的。
	 *
	 * 不加这一段会踩两个坑，都是用户实际反馈过的：
	 *   1. 前端「查看原图」是先用 XHR 下载、再把 img.src 换成同一个地址。
	 *      没有缓存指令时浏览器不认为可复用 → **再下一次**，等于双倍流量；
	 *   2. 弱网下第二次请求经常失败，img 变成破图 —— 就是「点查看原图后黑屏」。
	 */
	uploadGroup.Use(func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c echo.Context) error {
			c.Response().Header().Set("Cache-Control", "public, max-age=2592000")
			return next(c)
		}
	})
	uploadGroup.Use(middleware.StaticWithConfig(middleware.StaticConfig{
		Root:       cfg.UploadDir,
		HTML5:      false,
		IgnoreBase: true,
		Browse:     false,
	}))
	/*
	 * 静态中间件找不到文件时会 next()，而全局那个 SPA fallback
	 * （StaticWithConfig{Root:"public", HTML5:true}）会把任何未匹配路径
	 * 变成 **200 + index.html**。
	 *
	 * 后果很隐蔽：`<img src="/upload/xxx.jpg">` 拿到一段 HTML，
	 * 浏览器解码失败 → 破图；前端「查看原图」用 XHR 判断 HTTP 200 认为成功，
	 * 照样把 src 换过去 → 用户看到的就是「黑屏 / 图片损坏」。
	 * 文件被清理、封面被搬目录、老数据都会触发。
	 *
	 * 这里显式兜底成真正的 404，让前端能正确识别失败并退回缩略图。
	 */
	uploadGroup.GET("/*", func(c echo.Context) error {
		return echo.ErrNotFound
	})

	rssGroup := e.Group("/rss")
	rssGroup.GET("", rssHandler.GetRss)

	friendHandler := handler.NewFriendHandler(injector)
	friendGroup := apiGroup.Group("/friend")
	friendGroup.POST("/list", friendHandler.GetFriendList)
	friendGroup.POST("/add", friendHandler.AddFriend)
	friendGroup.POST("/delete", friendHandler.DeleteFriend)

	// v47 好友分组：发布朋友圈时按分组限定可见范围
	groupHandler := handler.NewGroupHandler(injector)
	groupGroup := apiGroup.Group("/group")
	groupGroup.POST("/list", groupHandler.List)
	groupGroup.POST("/save", groupHandler.Save)
	groupGroup.POST("/remove", groupHandler.Remove)
	groupGroup.POST("/users", groupHandler.Users)

	if cfg.EnableSwagger {
		e.GET("/swagger/*", echoSwagger.WrapHandler)
	}

}
