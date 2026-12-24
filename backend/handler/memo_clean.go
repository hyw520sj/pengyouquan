package handler

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/kingwrcy/moments/db"
	"github.com/labstack/echo/v4"
	"github.com/rs/zerolog"
	"gorm.io/gorm"
)

/**
 * 清理朋友圈（v26）。
 *
 * 与旧版「清理已上传的文件」（/file/clean，只回收没人引用的文件）不同，
 * 这个接口删的是完整的朋友圈：数据库记录（memo/评论/点赞/站内通知）
 * **连同 data/upload 里对应的上传文件一起删**，删完不可恢复。
 *
 * 三种日期模式（用户明确要求闭区间，即含指定日期当天）：
 *   · date    清理指定用户在指定日期当天的朋友圈
 *   · before  清理指定用户在指定日期之前的朋友圈（含当天）
 *   · between 清理指定用户在 [d1, d2] 两段日期之间的朋友圈（含两端）
 *
 * 两步操作：action=preview 只统计并返回样例，前端弹确认框；
 * action=run 才真删。防止手一抖把三年的回忆清没。
 *
 * v26 修的两个问题：
 *   1. 同一张图被多条朋友圈引用时（编辑转发、重复选图很常见），
 *      删掉其中一条会把别人还在用的图一起删了 —— 现在删文件前先查引用，
 *      还有人在用的文件留着。
 *   2. 历史遗留的孤儿文件（以前删朋友圈从来不删文件）没人管，
 *      现在 run 时可选 sweep=1 顺带扫掉，头像/封面目录和 24 小时内
 *      新传的文件一律不动（避免把正在编辑的草稿图删了）。
 */

type cleanMemoReq struct {
	UserId int    `query:"userId"`
	Mode   string `query:"mode"`   // date / before / between
	D1     string `query:"d1"`     // YYYY-MM-DD
	D2     string `query:"d2"`     // YYYY-MM-DD（between 用）
	Action string `query:"action"` // preview / run
	Sweep  bool   `query:"sweep"`  // run 时是否顺带清理无人引用的历史残留
}

func atoiOrZero(s string) int {
	n, _ := strconv.Atoi(strings.TrimSpace(s))
	return n
}

/** 把 YYYY-MM-DD 解析成本地时区的当天 0 点；非法输入报错 */
func parseDay(s string) (time.Time, error) {
	return time.ParseInLocation("2006-01-02", strings.TrimSpace(s), time.Local)
}

/** 按模式算出 [start, end) 的删除区间。所有模式对用户都是"闭区间" */
func cleanRange(req cleanMemoReq) (time.Time, time.Time, error) {
	switch req.Mode {
	case "date":
		d, err := parseDay(req.D1)
		if err != nil {
			return time.Time{}, time.Time{}, fmt.Errorf("日期格式不对")
		}
		return d, d.AddDate(0, 0, 1), nil
	case "before":
		d, err := parseDay(req.D1)
		if err != nil {
			return time.Time{}, time.Time{}, fmt.Errorf("日期格式不对")
		}
		// 含当天：上界推到次日 0 点
		return time.Time{}, d.AddDate(0, 0, 1), nil
	case "between":
		d1, err := parseDay(req.D1)
		if err != nil {
			return time.Time{}, time.Time{}, fmt.Errorf("开始日期格式不对")
		}
		d2, err := parseDay(req.D2)
		if err != nil {
			return time.Time{}, time.Time{}, fmt.Errorf("结束日期格式不对")
		}
		if d2.Before(d1) {
			return time.Time{}, time.Time{}, fmt.Errorf("结束日期不能早于开始日期")
		}
		// 两端都含：上界推到 d2 次日 0 点
		return d1, d2.AddDate(0, 0, 1), nil
	default:
		return time.Time{}, time.Time{}, fmt.Errorf("清理模式不对")
	}
}

// AdminCleanMemos godoc
//
//	@Tags		Memo
//	@Summary	管理员按用户+日期范围清理朋友圈（含上传文件）
//	@Router		/api/memo/adminClean [post]
func (m MemoHandler) AdminCleanMemos(c echo.Context) error {
	ctx := c.(CustomContext)
	if !ctx.IsAdmin() {
		return FailRespWithMsg(c, Fail, "没有权限")
	}

	var req cleanMemoReq
	req.UserId = atoiOrZero(c.QueryParam("userId"))
	req.Mode = c.QueryParam("mode")
	req.D1 = c.QueryParam("d1")
	req.D2 = c.QueryParam("d2")
	req.Action = c.QueryParam("action")
	req.Sweep = c.QueryParam("sweep") == "1" || c.QueryParam("sweep") == "true"
	if req.UserId <= 0 {
		return FailRespWithMsg(c, ParamError, "请选择用户")
	}

	start, end, err := cleanRange(req)
	if err != nil {
		return FailRespWithMsg(c, ParamError, err.Error())
	}

	query := m.base.db.Model(&db.Memo{}).Where("userId = ?", req.UserId)
	if !start.IsZero() {
		query = query.Where("createdAt >= ?", start)
	}
	query = query.Where("createdAt < ?", end)

	var memos []db.Memo
	if err := query.Order("id asc").Find(&memos).Error; err != nil {
		return FailRespWithMsg(c, Fail, "查询失败")
	}

	if req.Action != "run" {
		// 预览：数量 + 最近 20 条的样子，让用户确认要删的是这个
		type previewItem struct {
			Id      int32  `json:"id"`
			Time    string `json:"time"`
			Content string `json:"content"`
		}
		items := make([]previewItem, 0, 20)
		begin := 0
		if len(memos) > 20 {
			begin = len(memos) - 20
		}
		for _, x := range memos[begin:] {
			content := strings.TrimSpace(x.Content)
			if len([]rune(content)) > 50 {
				content = string([]rune(content)[:50]) + "…"
			}
			t := ""
			if x.CreatedAt != nil {
				t = x.CreatedAt.Format("2006-01-02 15:04")
			}
			items = append(items, previewItem{Id: x.Id, Time: t, Content: content})
		}
		// 顺带告诉前端「还剩多少孤儿文件」，前端好提示要不要勾 sweep
		orphans := 0
		if req.Sweep {
			orphans = countOrphanFiles(m.base.cfg.UploadDir, allReferencedFiles(m.base.db))
		}
		return SuccessResp(c, h{"count": len(memos), "items": items, "orphans": orphans})
	}

	// ===== 真删：先算好文件清单，事务里删记录，最后删文件 =====
	files := collectMemoFiles(m.base.cfg.UploadDir, memos)

	err = m.base.db.Transaction(func(tx *gorm.DB) error {
		ids := make([]int32, 0, len(memos))
		for _, x := range memos {
			ids = append(ids, x.Id)
		}
		if len(ids) == 0 {
			return nil
		}
		if err := tx.Where("memoId in ?", ids).Delete(&db.Comment{}).Error; err != nil {
			return err
		}
		if err := tx.Where("memoId in ?", ids).Delete(&db.MemoLike{}).Error; err != nil {
			return err
		}
		if err := tx.Where("memoId in ?", ids).Delete(&db.Notification{}).Error; err != nil {
			return err
		}
		return tx.Where("id in ?", ids).Delete(&db.Memo{}).Error
	})
	if err != nil {
		return FailRespWithMsg(c, Fail, "删除记录失败: "+err.Error())
	}

	// 记录删掉了，文件跟着删 —— 但只删「没有别人还在引用」的。
	// 同一张图被多条朋友圈共用很常见，鲁莽删会让别人那条变成裂图。
	ref := allReferencedFiles(m.base.db)
	removed, skipped := purgeFiles(m.base.log, m.base.cfg.UploadDir, files, ref)

	swept := 0
	if req.Sweep {
		swept = sweepOrphanFiles(m.base.log, m.base.cfg.UploadDir, ref)
	}
	// 文件删完了，把空掉的目录也收掉，别留一堆空壳文件夹
	pruneEmptyDirs(m.base.log, m.base.cfg.UploadDir)

	m.base.log.Info().Msgf("清理朋友圈完成: userId=%d mode=%s 删除 %d 条, 文件 %d 删/%d 保留(仍被引用), 残留清扫 %d",
		req.UserId, req.Mode, len(memos), removed, skipped, swept)
	return SuccessResp(c, h{"count": len(memos), "files": removed, "skipped": skipped, "swept": swept})
}

/** 收集一批朋友圈引用的上传文件绝对路径（图片 + 视频 + 缩略图） */
func collectMemoFiles(uploadDir string, memos []db.Memo) []string {
	set := map[string]bool{}
	for _, x := range memos {
		if x.Imgs != "" {
			for _, p := range strings.Split(x.Imgs, ",") {
				addUploadFile(set, uploadDir, p)
			}
		}
		if x.Ext != "" {
			if v := extVideoValue(x.Ext); v != "" {
				addUploadFile(set, uploadDir, v)
			}
			// v39：自动生成的视频封面帧也要算进来，否则清理会把它们当垃圾删掉
			if v := extVideoPoster(x.Ext); v != "" {
				addUploadFile(set, uploadDir, v)
			}
		}
	}
	files := make([]string, 0, len(set))
	for f := range set {
		files = append(files, f)
	}
	return files
}

/**
 * resolveUploadRel 把「朋友圈里记的上传地址」解析成相对 upload/ 的路径（v34）。
 *
 * 为什么要兼容多种写法：
 *   历史数据里同一个文件有三种记法 ——
 *     /upload/a/b.jpg                    现在发布的标准写法（相对路径）
 *     http://192.168.1.10:8080/upload/a/b.jpg   早期版本把 apiUrl() 拼进了记录
 *     //host/upload/a/b.jpg              协议相对地址
 *   旧代码只认第一种，另两种一律 return —— 后果是
 *     · 「清理朋友圈」收集不到这些文件 → 记录删了、文件永远留在磁盘上；
 *     · 「清扫未引用文件」又把它们当成孤儿删掉 → 别处若还引用着就成裂图。
 *   用户反馈的"清理了但文件没删"，根子就在这里。
 */
func resolveUploadRel(raw string) (string, bool) {
	p := strings.TrimSpace(raw)
	if p == "" {
		return "", false
	}
	if strings.HasPrefix(p, uploadURLPrefix) {
		p = strings.TrimPrefix(p, uploadURLPrefix)
	} else if strings.HasPrefix(p, "//") ||
		strings.HasPrefix(p, "http://") || strings.HasPrefix(p, "https://") {
		u, err := url.Parse(p)
		if err != nil || !strings.HasPrefix(u.Path, uploadURLPrefix) {
			return "", false
		}
		p = strings.TrimPrefix(u.Path, uploadURLPrefix)
	} else {
		// 外链、data:、S3 直链 —— 不是本地文件，不归我们管
		return "", false
	}

	// 目录名可能带中文，被转义过（%E5%9B%BE...）要先还原才能对上磁盘路径
	if unescaped, err := url.PathUnescape(p); err == nil {
		p = unescaped
	}
	p = strings.ReplaceAll(p, "\\", "/")
	if p == "" || strings.Contains(p, "..") || strings.HasPrefix(p, "/") {
		return "", false
	}
	return p, true
}

/** /upload/xxx（或带域名的同等地址）→ 绝对路径；拒绝路径穿越 */
func addUploadFile(set map[string]bool, uploadDir, raw string) {
	rel, ok := resolveUploadRel(raw)
	if !ok {
		return
	}
	full := filepath.Join(uploadDir, filepath.FromSlash(rel))
	set[full] = true
	// 同目录的缩略图一起删（有的话）
	ext := filepath.Ext(full)
	thumb := strings.TrimSuffix(full, ext) + "_thumb" + ext
	if _, err := os.Stat(thumb); err == nil {
		set[thumb] = true
	}
	// v60：实况照片抽出的小视频是原图的附属文件，原图被删时它也该一起走，
	// 否则删一条就留一个孤儿 .live.mp4（用户看到的碎片，谁也不会去手删）
	live := strings.TrimSuffix(full, ext) + liveVideoSuffix
	if _, err := os.Stat(live); err == nil {
		set[live] = true
	}
}

/**
 * allReferencedFiles 当前「还活着」的全部上传文件引用，
 * 返回值是相对 upload/ 的路径集合（含 _thumb / .live.mp4 变体）。
 * 来源：所有朋友圈的 imgs、ext 里的本地视频、用户头像/封面。
 */
func allReferencedFiles(gdb *gorm.DB) map[string]bool {
	ref := map[string]bool{}
	addRel := func(p string) {
		rel, ok := resolveUploadRel(p)
		if !ok {
			return
		}
		rel = filepath.ToSlash(rel)
		ref[rel] = true
		ext := filepath.Ext(rel)
		ref[strings.TrimSuffix(rel, ext)+"_thumb"+ext] = true
		/*
		 * v60：实况照片的小视频必须算「还在被引用」。
		 *
		 * 这一步不做的话后果很重：sweepOrphanFiles 是 os.Remove 硬删，
		 * 管理员点一次「清理朋友圈 + 清扫残留」，所有 .live.mp4 都会被当成
		 * 孤儿文件删掉 —— 图还在、按钮还在，点播放什么也没有。
		 * 24 小时保护期挡不住，因为它挡的是「新文件」，积压的实况迟早会中。
		 */
		ref[strings.TrimSuffix(rel, ext)+liveVideoSuffix] = true
	}

	var imgs []string
	var exts []string
	gdb.Model(&db.Memo{}).Where("imgs is not null and imgs != ''").Pluck("imgs", &imgs)
	for _, v := range imgs {
		for _, p := range strings.Split(v, ",") {
			addRel(p)
		}
	}
	gdb.Model(&db.Memo{}).Where("ext is not null and ext != ''").Pluck("ext", &exts)
	for _, v := range exts {
		if url := extVideoValue(v); url != "" {
			addRel(url)
		}
		// v39：视频封面帧同样算「还在被引用」
		if url := extVideoPoster(v); url != "" {
			addRel(url)
		}
	}

	var avatars []string
	var covers []string
	gdb.Model(&db.User{}).Where("avatarUrl is not null and avatarUrl != ''").Pluck("avatarUrl", &avatars)
	gdb.Model(&db.User{}).Where("coverUrl is not null and coverUrl != ''").Pluck("coverUrl", &covers)
	for _, v := range append(avatars, covers...) {
		addRel(v)
	}
	return ref
}

/**
 * purgeFiles 删掉 files 里「已经没人引用」的文件，返回 (删掉的, 保留的)。
 * ref 是「还在被引用」的相对路径集合。
 */
func purgeFiles(log zerolog.Logger, uploadDir string, files []string, ref map[string]bool) (int, int) {
	removed, skipped := 0, 0
	for _, f := range files {
		rel, err := filepath.Rel(uploadDir, f)
		if err != nil {
			continue
		}
		rel = filepath.ToSlash(rel)
		if ref[rel] {
			skipped++
			continue // 还有别的朋友圈在用，留着
		}
		if err := os.Remove(f); err == nil {
			removed++
		} else if !os.IsNotExist(err) {
			log.Warn().Msgf("清理朋友圈时删除文件失败: %s, %v", f, err)
		}
	}
	return removed, skipped
}

/**
 * purgeDeletedMemoFiles 单条朋友圈被删后，删掉它独占的上传文件。
 * 同一张图被多条朋友圈引用时不删（否则别人那条会变裂图）。
 */
func purgeDeletedMemoFiles(base BaseHandler, memo db.Memo) {
	files := collectMemoFiles(base.cfg.UploadDir, []db.Memo{memo})
	if len(files) == 0 {
		return
	}
	ref := allReferencedFiles(base.db)
	removed, skipped := purgeFiles(base.log, base.cfg.UploadDir, files, ref)
	pruneEmptyDirs(base.log, base.cfg.UploadDir)
	base.log.Info().Msgf("删除朋友圈 id=%d: 清理文件 %d 个, 保留 %d 个(仍被引用)", memo.Id, removed, skipped)
}

/**
 * pruneEmptyDirs 删掉 upload 里已经空掉的目录（v28）。
 *
 * 为什么需要：删文件只删文件，目录会留下来 ——
 * 还原之后、删朋友圈之后，data/upload/<账号>/<年>/<月>/<日>/<正文前10字>/
 * 这些空壳目录会越积越多。用户在文件管理器里看到的就是一堆
 * 「内容已经没了、文件夹名字还在」的残留。
 *
 * 只删空目录；upload 根目录、头像/封面/好友背景目录一律不碰。
 * filepath.Walk 是自顶向下，边遍历边删会乱，所以先收集、按层深倒序删。
 */
func pruneEmptyDirs(log zerolog.Logger, uploadDir string) int {
	if !fs_utilExists(uploadDir) {
		return 0
	}
	var dirs []string
	_ = filepath.Walk(uploadDir, func(p string, info os.FileInfo, err error) error {
		if err != nil || !info.IsDir() || p == uploadDir {
			return nil
		}
		rel, rerr := filepath.Rel(uploadDir, p)
		if rerr != nil {
			return nil
		}
		if isProtectedUploadDir(filepath.ToSlash(rel) + "/") {
			return filepath.SkipDir
		}
		dirs = append(dirs, p)
		return nil
	})
	// 深层优先：/a/b/c 一定比 /a/b 先处理，否则父目录永远非空
	sort.Slice(dirs, func(i, j int) bool { return len(dirs[i]) > len(dirs[j]) })

	removed := 0
	for _, d := range dirs {
		entries, err := os.ReadDir(d)
		if err != nil || len(entries) > 0 {
			continue
		}
		if err := os.Remove(d); err == nil {
			removed++
		}
	}
	if removed > 0 {
		log.Info().Msgf("清理空目录 %d 个", removed)
	}
	return removed
}

/** 头像/封面/好友背景目录：属于用户资料，不参与任何清扫 */func isProtectedUploadDir(rel string) bool {
	for _, p := range []string{"_avatar/", "_cover/", "_friend/"} {
		if strings.HasPrefix(rel, p) {
			return true
		}
	}
	return false
}

/** 统计孤儿文件数量（给前端预览用） */
func countOrphanFiles(uploadDir string, ref map[string]bool) int {
	if !fs_utilExists(uploadDir) {
		return 0
	}
	n := 0
	cutoff := time.Now().Add(-24 * time.Hour)
	_ = filepath.Walk(uploadDir, func(p string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return nil
		}
		rel, rerr := filepath.Rel(uploadDir, p)
		if rerr != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)
		if isProtectedUploadDir(rel) || ref[rel] || info.ModTime().After(cutoff) {
			return nil
		}
		n++
		return nil
	})
	return n
}

/**
 * sweepOrphanFiles 扫掉 upload 里没人引用的历史残留。
 * 排除：头像/封面/好友背景目录、24 小时内新传的文件（可能是正在编辑的草稿）。
 */
func sweepOrphanFiles(log zerolog.Logger, uploadDir string, ref map[string]bool) int {
	if !fs_utilExists(uploadDir) {
		return 0
	}
	n := 0
	cutoff := time.Now().Add(-24 * time.Hour)
	_ = filepath.Walk(uploadDir, func(p string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return nil
		}
		rel, rerr := filepath.Rel(uploadDir, p)
		if rerr != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)
		if isProtectedUploadDir(rel) || ref[rel] || info.ModTime().After(cutoff) {
			return nil
		}
		if err := os.Remove(p); err == nil {
			n++
		} else if !os.IsNotExist(err) {
			log.Warn().Msgf("清扫残留文件失败: %s, %v", p, err)
		}
		return nil
	})
	if n > 0 {
		log.Info().Msgf("清扫未引用文件 %d 个", n)
	}
	return n
}
