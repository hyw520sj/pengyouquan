package handler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/PuerkitoBio/goquery"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/google/uuid"
	"github.com/kingwrcy/moments/db"
	fs_util "github.com/kingwrcy/moments/util"
	"github.com/kingwrcy/moments/vo"
	"github.com/labstack/echo/v4"
	"github.com/rs/zerolog"
	"github.com/samber/do/v2"
	"golang.org/x/net/html"
	"gorm.io/gorm"
)

type MemoHandler struct {
	base BaseHandler
	hc   http.Client
}

func NewMemoHandler(injector do.Injector) *MemoHandler {
	return &MemoHandler{
		base: do.MustInvoke[BaseHandler](injector),
		hc:   http.Client{},
	}
}

/*
 * ⚠️ 这三个字段**绝对不能加 omitempty**。
 *
 * 加了之后「一条都没搜到」时序列化出来是 `data: {}` —— 既没有 list，
 * 也没有 total / hasNext。前端拿到 `res.list === undefined` 塞进
 * `memos`，模板里 `memos.length` 直接 TypeError，整个页面组件被卸载，
 * 表现就是「搜一个不存在的词，整页变成背景色，只剩底部 Tab 栏」。
 *
 * 搜索有结果时 list 非空、total > 0，字段都在，所以这个 bug 只在
 * 空结果时炸，很容易被漏掉。
 */
type memoListResp struct {
	List    []db.Memo `json:"list"`    //memo列表
	HasNext bool      `json:"hasNext"` //是否有下一页
	Total   int64     `json:"total"`   //总数
}

/*
这里通过 memo.Imgs 生成 ImgConfigs，ImgConfig 包含图片的原始 Url 和 ThumbUrl
正常情况下这里应该是在上传图片的时候来保存 ImgConfig，而不是在获取 memo 时计算
但是由于历史实现的 memo 模型结构不支持保存额外的图片信息，所以这里先临时实现一个版本，有精力再重构
*/
func (m MemoHandler) handleImgConfigs(sysConfigVO *vo.FullSysConfigVO, memo *db.Memo) {
	var imgConfigs []*vo.ImgConfig

	imgs := strings.Split(memo.Imgs, ",")
	for _, img := range imgs {
		if img == "" {
			continue
		}

		imgConfig := &vo.ImgConfig{
			Url:      &img,
			ThumbUrl: &img,
		}

		if strings.HasPrefix(img, "/upload/") {
			// 缩略图命名规则是 <原名去扩展名>_thumb<扩展名>，且上传目录已按「账号/时间/正文」分层，
			// 所以必须用完整相对路径来找，不能只取文件名。
			ext := path.Ext(img)
			relImg := strings.TrimPrefix(img, "/upload/")
			thumbRel := strings.TrimSuffix(relImg, ext) + "_thumb" + ext
			thumb_filepath := filepath.Join(m.base.cfg.UploadDir, filepath.FromSlash(thumbRel))
			if fs_util.Exists(thumb_filepath) {
				thumbUrl := "/upload/" + thumbRel
				imgConfig.ThumbUrl = &thumbUrl
			}

			// v40：大图默认加载压缩版。只有「照片类」格式才给预览地址，
			// PNG/GIF 由端点 302 回原图（前端据此不显示「查看原图」按钮）。
			if previewableExt[strings.ToLower(ext)] {
				previewUrl := "/preview" + img
				imgConfig.PreviewUrl = &previewUrl
			}

			// v60：实况照片。上传时已经把 JPEG 尾部那段 MP4 抽成 <同名>.live.mp4，
			// 这里只做一次 stat：在就告诉前端「这张图能看实况」，不在就什么都不加。
			liveRel := strings.TrimSuffix(relImg, ext) + liveVideoSuffix
			livePath := filepath.Join(m.base.cfg.UploadDir, filepath.FromSlash(liveRel))
			if fs_util.Exists(livePath) {
				liveUrl := "/upload/" + liveRel
				imgConfig.LiveUrl = &liveUrl
			}
		} else if sysConfigVO.S3.ThumbnailSuffix != "" && strings.HasPrefix(img, sysConfigVO.S3.Domain) {
			thumbnailSuffix := sysConfigVO.S3.ThumbnailSuffix
			if !strings.HasPrefix(thumbnailSuffix, "?") {
				thumbnailSuffix = "?" + thumbnailSuffix
			}

			newThumbUrl := img + thumbnailSuffix
			imgConfig.ThumbUrl = &newThumbUrl
		}

		imgConfigs = append(imgConfigs, imgConfig)
	}

	memo.ImgConfigs = &imgConfigs
}

// allowedGroupIds 当前用户被放进了哪些「别人建的分组」。
//
// 可见范围的判定是反过来的：不是看"我有哪些分组"，
// 而是看"谁把我放进了他的分组"——发布者选的分组才决定谁能看。
func (m MemoHandler) allowedGroupIds(currentUser *db.User) []int32 {
	if currentUser == nil {
		return nil
	}
	uid := strconv.Itoa(int(currentUser.Id))
	var gids []int32
	m.base.db.Model(&db.UserGroup{}).
		Where("(',' || members || ',') LIKE ?", "%,"+uid+",%").
		Pluck("id", &gids)
	return gids
}

// visibleScope 生成「可见范围」的 WHERE 片段与参数。
//
//   - 未登录：只能看 visibleGroups 为空的（公开）内容；
//   - 已登录：自己发的 / 公开的 / 我所在分组可见的。
func (m MemoHandler) visibleScope(currentUser *db.User) (string, []any) {
	if currentUser == nil {
		return "(visibleGroups = '' OR visibleGroups IS NULL)", nil
	}
	conds := []string{"userId = ?", "(visibleGroups = '' OR visibleGroups IS NULL)"}
	args := []any{currentUser.Id}
	for _, gid := range m.allowedGroupIds(currentUser) {
		conds = append(conds, "(',' || visibleGroups || ',') LIKE ?")
		args = append(args, "%,"+strconv.Itoa(int(gid))+",%")
	}
	return "(" + strings.Join(conds, " OR ") + ")", args
}

// memoVisibleTo 单条 memo 的可见性判断（详情页 / 点赞等按 id 操作的接口用）。
func (m MemoHandler) memoVisibleTo(memo db.Memo, currentUser *db.User) bool {
	if memo.VisibleGroups == "" {
		return true
	}
	if currentUser == nil {
		return false
	}
	if currentUser.Id == memo.UserId {
		return true
	}
	want := "," + memo.VisibleGroups + ","
	for _, gid := range m.allowedGroupIds(currentUser) {
		if strings.Contains(want, ","+strconv.Itoa(int(gid))+",") {
			return true
		}
	}
	return false
}

// ListMemos godoc
//
//	@Tags		Memo
//	@Summary	查询memos列表
//	@Accept		json
//	@Produce	json
//	@Param		object	body		vo.ListMemoReq	true	"查询memos列表"
//	@Success	200		{object}	memoListResp
//	@Router		/api/memo/list [post]
func (m MemoHandler) ListMemos(c echo.Context) error {
	var (
		req         vo.ListMemoReq
		list        []db.Memo
		total       int64
		sysConfig   db.SysConfig
		sysConfigVO vo.FullSysConfigVO
	)

	ctx := c.(CustomContext)
	currentUser := ctx.CurrentUser()
	err := c.Bind(&req)
	if err != nil {
		return FailResp(c, ParamError)
	}

	/*
	 * 【v57】关键字双通道兜底。
	 *
	 * 同一个搜索条件，电脑浏览器正常、App 里返回全部朋友圈。
	 * 后端用真实 token 直连验证过：body 里带 contentContains 时 SQL 过滤是对的
	 * （搜「南通」只回一条），所以问题是「App 发的 body 里关键字是空」。
	 * 前端现在同时把关键字写进 query，这里在 body 为空时从 query 捞回来，
	 * 避免再次静默退化成「返回全部」。
	 */
	if req.ContentContains == "" {
		if q := c.QueryParam("contentContains"); q != "" {
			req.ContentContains = q
		}
	}

	// 【v57 诊断】保留一行搜索条件日志，方便下次直接判断是客户端没送还是服务端没滤。
	var uid int32
	if currentUser != nil {
		uid = currentUser.Id
	}
	m.base.log.Info().Msgf(
		"[memo/list] uid=%d keyword=%q page=%d size=%d tag=%q qs=%q ua=%q",
		uid, req.ContentContains, req.Page, req.Size, req.Tag,
		c.Request().URL.RawQuery, c.Request().UserAgent(),
	)

	if req.Page <= 0 {
		req.Page = 1
	}
	if req.Size <= 0 {
		req.Size = 10
	}

	m.base.db.First(&sysConfig)
	_ = json.Unmarshal([]byte(sysConfig.Content), &sysConfigVO)
	offset := (req.Page - 1) * req.Size

	tx := m.base.db.Model(&db.Memo{}).Preload("User", func(x *gorm.DB) *gorm.DB {
		return x.Select("username", "nickname", "slogan", "id", "avatarUrl", "coverUrl")
	})

	/*
	 * v53：作者已被删除的「孤儿朋友圈」不再参与展示。
	 *
	 * AdminDeleteUser 的 deleteContent 不勾选时只删 User 行，memo 会留在表里。
	 * 这些行 Preload 拿不到 User，前端渲染时没有作者信息，
	 * 但计数 total 和分页仍会把它们算进去 —— 表现为「列表莫名少一条 / 翻页看到空行」。
	 * 读取侧先挡掉；库里残留的脏数据另行清理。
	 */
	tx = tx.Where("EXISTS (SELECT 1 FROM User u WHERE u.id = Memo.userId)")

	if req.Start != nil {
		tx = tx.Where("createdAt >= ?", req.Start)
	}
	if req.End != nil {
		tx = tx.Where("createdAt <= ?", req.End)
	}
	if req.ContentContains != "" {
		tx = tx.Where("content like ?", "%"+req.ContentContains+"%")
	}
	if req.ShowType != nil && *req.ShowType >= 0 {
		tx = tx.Where("showType=?", req.ShowType)
	}
	if currentUser == nil {
		tx = tx.Where("showType = 1")
		tx = tx.Where("createdAt <= ?", time.Now())
	} else {
		/*
		 * ⚠️ 这里两行都必须**自己带括号**。
		 *
		 * GORM 的 Where 传字符串时不会替你加括号，几条条件是用 AND 拼起来的：
		 *   ... AND content LIKE '%南通%' AND userId = 1 OR createdAt <= now
		 * AND 优先级高于 OR，于是整句变成：
		 *   (前面的所有过滤 AND userId = 1) OR (createdAt <= now)
		 * 后半句永远为真 → 前面所有过滤全部失效。
		 *
		 * 用户看到的现象就是「关键词搜索没用，搜什么都是全部朋友圈」；
		 * 更严重的是，分组可见性、标签过滤同样被绕过。
		 */
		tx = tx.Where("(userId = ? or (userId <> ? and showType = 1))", currentUser.Id, currentUser.Id)
		tx = tx.Where("(userId = ? or createdAt <= ?)", currentUser.Id, time.Now())
	}
	if req.Tag != "" {
		if strings.Contains(req.Tag, ",") {
			tags := strings.Split(req.Tag, ",")
			for _, tag := range tags {
				tx = tx.Where("tags like ?", fmt.Sprintf("%%%s,%%", tag))
			}
		} else {
			tx = tx.Where("tags like ?", fmt.Sprintf("%%%s,%%", req.Tag))
		}
	}
	if req.Username != "" {
		var target db.User
		if err := m.base.db.Where("username = ?", req.Username).First(&target).Error; errors.Is(err, gorm.ErrRecordNotFound) {
			return FailRespWithMsg(c, Fail, "不存在的用户")
		}
		tx = tx.Where("userId = ?", target.Id)
	}
	if req.UserId != nil {
		tx = tx.Where("userId = ?", req.UserId)
	}
	// v47：可见范围（好友分组）。
	// 必须放在所有业务过滤之后、Find 之前，且不能包在 `if currentUser != nil`
	// 里面 —— 游客也要被限制住，否则分组可见的内容在未登录状态下全漏出去。
	if cond, args := m.visibleScope(currentUser); cond != "" {
		tx = tx.Where(cond, args...)
	}
	tx.Session(&gorm.Session{}).Order("pinned desc, createdAt desc").Limit(req.Size).Offset(offset).Find(&list)
	tx.Session(&gorm.Session{}).Count(&total)

	for i, memo := range list {
		var comments []db.Comment
		m.base.db.Where("memoId = ?", memo.Id).Order(fmt.Sprintf("createdAt %s", sysConfigVO.CommentOrder)).Limit(5).Find(&comments)
		list[i].Comments = comments
	}

	// 「回复 XXX」要能点进对方朋友圈：ReplyTo 只有名字，统一反查一次 author id
	replyRefs := make([]*db.Comment, 0, len(list)*2)
	for i := range list {
		for j := range list[i].Comments {
			replyRefs = append(replyRefs, &list[i].Comments[j])
		}
	}
	m.attachReplyAuthors(replyRefs)

	for i := range list {
		m.handleImgConfigs(&sysConfigVO, &list[i])
	}

	// 填充点赞信息：谁点的、我是否点过
	var currentUserID int32
	if currentUser != nil {
		currentUserID = currentUser.Id
	}
	m.attachLikeInfo(list, currentUserID)

	// Find 在没有任何匹配时不会把 list 改写成空切片，仍是 nil。
	// nil slice 序列化成 JSON 的 `null`，前端 for/遍历一碰就炸 ——
	// 统一收敛成空数组，让「没搜到」和「搜到 0 条」在协议上完全一致。
	if list == nil {
		list = []db.Memo{}
	}

	// v50：把分组 id 翻成名字，前端在日期右侧并排显示（只给作者本人）
	m.attachVisibleGroupNames(list, currentUserID)

	return SuccessResp(c, memoListResp{
		List:    list,
		Total:   total,
		HasNext: int64(req.Page*req.Size) < total,
	})
}

// RemoveMemo godoc
//
//	@Tags		Memo
//	@Summary	删除memos
//	@Accept		json
//	@Produce	json
//	@Param		id			query	int		true	"memoID"
//	@Param		x-api-token	header	string	true	"登录TOKEN"
//	@Success	200
//	@Router		/api/memo/remove [post]
func (m MemoHandler) RemoveMemo(c echo.Context) error {
	ctx := c.(CustomContext)
	currentUser := ctx.CurrentUser()
	id, err := strconv.Atoi(c.QueryParam("id"))
	if err != nil {
		return FailResp(c, ParamError)
	}
	var (
		memo db.Memo
	)
	if err = m.base.db.First(&memo, id).Error; errors.Is(err, gorm.ErrRecordNotFound) {
		return FailResp(c, ParamError)
	}

	if currentUser.Id != memo.UserId && !ctx.IsAdmin() {
		return FailRespWithMsg(c, Fail, "没有权限")
	}
	if m.base.db.Delete(&memo).RowsAffected != 1 {
		return FailRespWithMsg(c, Fail, "删除失败")
	}
	// 朋友圈删掉后，挂在它上面的站内通知不再有意义，一起清理
	m.base.db.Where("memoId = ?", memo.Id).Delete(&db.Notification{})
	// 评论一起删（v26）：以前只删 memo，评论表里的孤儿会一直堆着
	m.base.db.Where("memoId = ?", memo.Id).Delete(&db.Comment{})
	m.base.db.Where("memoId = ?", memo.Id).Delete(&db.MemoLike{})
	// 它独占的上传文件一起删；被别条朋友圈共用的留着
	purgeDeletedMemoFiles(m.base, memo)

	return SuccessResp(c, h{})
}

// LikeMemo godoc
//
//	@Tags		Memo
//	@Summary	点赞memo
//	@Accept		json
//	@Produce	json
//	@Param		id	query	int	true	"memoID"
//	@Success	200
//	@Router		/api/memo/like [post]
func (m MemoHandler) LikeMemo(c echo.Context) error {
	ctx := c.(CustomContext)
	currentUser := ctx.CurrentUser()

	id, err := strconv.Atoi(c.QueryParam("id"))
	if err != nil {
		return FailResp(c, ParamError)
	}

	var memo db.Memo
	if err = m.base.db.First(&memo, id).Error; errors.Is(err, gorm.ErrRecordNotFound) {
		return FailResp(c, ParamError)
	}

	// 同一个用户对同一条 memo 再点一次即为取消点赞（toggle）
	var existed db.MemoLike
	qerr := m.base.db.Where("memoId = ? AND userId = ?", memo.Id, currentUser.Id).First(&existed).Error

	liked := false
	switch {
	case errors.Is(qerr, gorm.ErrRecordNotFound):
		now := time.Now()
		if err := m.base.db.Create(&db.MemoLike{MemoId: memo.Id, UserId: currentUser.Id, CreatedAt: &now}).Error; err != nil {
			// 并发下唯一索引冲突，说明已经点过，按已点赞处理
			m.base.log.Warn().Msgf("点赞写入冲突:%s", err)
			liked = true
		} else {
			liked = true
		}
	case qerr == nil:
		if err := m.base.db.Delete(&db.MemoLike{}, existed.Id).Error; err != nil {
			return FailRespWithMsg(c, Fail, "取消点赞失败")
		}
		liked = false
	default:
		return FailRespWithMsg(c, Fail, "点赞失败")
	}

	// 用真实的点赞记录数回写 favCount，保证列表上的数字与记录一致
	var cnt int64
	m.base.db.Table("MemoLike").Where("memoId = ?", memo.Id).Count(&cnt)
	if err := m.base.db.Table("Memo").Where("id = ?", memo.Id).Update("favCount", cnt).Error; err != nil {
		m.base.log.Error().Msgf("回写点赞数失败:%s", err)
	}

	return SuccessResp(c, map[string]any{
		"liked":    liked,
		"favCount": cnt,
	})
}

// attachLikeInfo 为一批 memo 填充点赞人昵称与「我是否点过」。
// 金额外查两次（点赞表 + 用户表），避免 N+1。
func (m MemoHandler) attachLikeInfo(list []db.Memo, currentUserID int32) {
	if len(list) == 0 {
		return
	}
	ids := make([]int32, 0, len(list))
	for _, x := range list {
		ids = append(ids, x.Id)
	}

	var likes []db.MemoLike
	m.base.db.Where("memoId IN ?", ids).Order("id asc").Find(&likes)

	uidSet := make(map[int32]struct{}, len(likes))
	for _, l := range likes {
		uidSet[l.UserId] = struct{}{}
	}
	nameMap := make(map[int32]string, len(uidSet))
	if len(uidSet) > 0 {
		uids := make([]int32, 0, len(uidSet))
		for u := range uidSet {
			uids = append(uids, u)
		}
		var users []db.User
		m.base.db.Select("id", "username", "nickname").Where("id IN ?", uids).Find(&users)
		for _, u := range users {
			n := u.Nickname
			if n == "" {
				n = u.Username
			}
			nameMap[u.Id] = n
		}
	}

	namesByMemo := make(map[int32][]string, len(list))
	uidsByMemo := make(map[int32][]int32, len(list))
	likedByMe := make(map[int32]bool, len(list))
	for _, l := range likes {
		name, ok := nameMap[l.UserId]
		if !ok {
			name = fmt.Sprintf("用户%d", l.UserId)
		}
		namesByMemo[l.MemoId] = append(namesByMemo[l.MemoId], name)
		uidsByMemo[l.MemoId] = append(uidsByMemo[l.MemoId], l.UserId)
		if currentUserID > 0 && l.UserId == currentUserID {
			likedByMe[l.MemoId] = true
		}
	}

	for i := range list {
		names := namesByMemo[list[i].Id]
		list[i].LikeUsers = names
		list[i].LikeUids = uidsByMemo[list[i].Id]
		list[i].LikedByMe = likedByMe[list[i].Id]
		list[i].FavCount = int32(len(names))
	}
}

// attachReplyAuthors 给「回复 XXX」里的 XXX 补上用户 id。
//
// ReplyTo 只是一段用户名文本（历史字段），前端要跳「对方的朋友圈」必须拿到 id。
// 这里顺着 replyToId 反查被回复那条评论的 author，一次查询覆盖整页，不做 N+1。
//
// 参数收指针：调用方传的是已经挂到 memo.Comments 上的元素地址，
// 直接改原地；否则改的是切片副本，前端拿到的还是空字段。
func (m MemoHandler) attachReplyAuthors(comments []*db.Comment) {
	if len(comments) == 0 {
		return
	}
	ids := make([]int32, 0, len(comments))
	for _, c := range comments {
		if c.ReplyToId > 0 {
			ids = append(ids, c.ReplyToId)
		}
	}
	if len(ids) == 0 {
		return
	}

	var targets []db.Comment
	m.base.db.Select("id", "author").Where("id IN ?", ids).Find(&targets)
	authorOf := make(map[int32]string, len(targets))
	for _, t := range targets {
		authorOf[t.Id] = t.Author
	}

	for _, c := range comments {
		if a, ok := authorOf[c.ReplyToId]; ok {
			c.ReplyToAuthor = a
		}
	}
}

// attachVisibleGroupNames 把 visibleGroups（CSV 的 UserGroup.id）翻成分组名（v50）。
//
// 只在**作者本人**看自己发的朋友圈时才填充：
// 分组是作者自己的私事，把它显示给别人等于泄露「他把谁分了组」。
//
// 一次查询覆盖整页，不做 N+1；分组建完又被删掉时那个 id 查不到名字，
// 直接跳过 —— 前端就自然不显示，不会露出一个空标签。
func (m MemoHandler) attachVisibleGroupNames(list []db.Memo, currentUserID int32) {
	if len(list) == 0 || currentUserID <= 0 {
		return
	}

	var ids []int32
	seen := make(map[int32]bool, len(list))
	for _, memo := range list {
		if memo.UserId != currentUserID || memo.VisibleGroups == "" {
			continue
		}
		for _, id := range db.SplitIds(memo.VisibleGroups) {
			if !seen[id] {
				seen[id] = true
				ids = append(ids, id)
			}
		}
	}
	if len(ids) == 0 {
		return
	}

	var groups []db.UserGroup
	m.base.db.Select("id", "name").Where("id IN ? AND ownerId = ?", ids, currentUserID).Find(&groups)
	nameOf := make(map[int32]string, len(groups))
	for _, g := range groups {
		nameOf[g.Id] = g.Name
	}

	for i := range list {
		if list[i].UserId != currentUserID || list[i].VisibleGroups == "" {
			continue
		}
		idsOfMemo := db.SplitIds(list[i].VisibleGroups)
		names := make([]string, 0, len(idsOfMemo))
		for _, id := range idsOfMemo {
			if n, ok := nameOf[id]; ok && n != "" {
				names = append(names, n)
			}
		}
		if len(names) > 0 {
			list[i].VisibleGroupNames = names
		}
	}
}

// FindAndReplaceTags 处理 markdown 文本
func FindAndReplaceTags(content string) (string, []string) {
	// 定义正则表达式来匹配标签
	tagRegex := regexp.MustCompile(`#[^\s#,]+`)
	headingRegex := regexp.MustCompile(`^#{1,6}\s+.+`)

	// 使用正则表达式找到所有标签
	tags := tagRegex.FindAllString(content, -1)

	// 去掉重复的标签，并移除 # 号
	tagMap := make(map[string]bool)
	var uniqueTags []string
	for _, tag := range tags {
		trimmedTag := strings.Trim(tag, "#")
		if trimmedTag != "" && !tagMap[trimmedTag] {
			tagMap[trimmedTag] = true
			uniqueTags = append(uniqueTags, trimmedTag)
		}
	}

	// 替换标签为空，并清理多余的逗号和空格，但不影响标题
	replacedContent := strings.Split(content, "\n")
	for i, line := range replacedContent {
		if !headingRegex.MatchString(line) {
			// 替换标签为空
			line = tagRegex.ReplaceAllString(line, "")
			// 清理多余的逗号和空格
			line = strings.TrimSpace(line)
			line = strings.ReplaceAll(line, ",", "")
			replacedContent[i] = line
		}
	}

	return strings.Join(replacedContent, "\n"), uniqueTags
}

// memoHasContent 判断这条朋友圈是不是"空的"。
// 正文、图片、音乐、豆瓣书影、视频、外链，任意一项有内容才算有效。
// 之所以放在后端兜底：前端按钮可以禁用，但接口是公开的，光拦前端没用。
func memoHasContent(req vo.SaveMemoReq) bool {
	if strings.TrimSpace(req.Content) != "" {
		return true
	}
	for _, img := range req.Imgs {
		if strings.TrimSpace(img) != "" {
			return true
		}
	}
	if strings.TrimSpace(req.Ext.Music.ID) != "" {
		return true
	}
	if strings.TrimSpace(req.Ext.DoubanBook.Title) != "" {
		return true
	}
	if strings.TrimSpace(req.Ext.DoubanMovie.Title) != "" {
		return true
	}
	if strings.TrimSpace(req.Ext.Video.Value) != "" {
		return true
	}
	if strings.TrimSpace(req.ExternalUrl) != "" {
		return true
	}
	return false
}

// SaveMemo godoc
//
//	@Tags		Memo
//	@Summary	保存memos
//	@Accept		json
//	@Produce	json
//	@Param		x-api-token	header	string			true	"登录TOKEN"
//	@Param		object		body	vo.SaveMemoReq	true	"保存memos"
//	@Success	200
//	@Router		/api/memo/save [post]
func (m MemoHandler) SaveMemo(c echo.Context) error {
	var (
		req     vo.SaveMemoReq
		extJson string
	)
	err := c.Bind(&req)
	if err != nil {
		m.base.log.Error().Msgf("保存memo时参数校验失败,原因:%s", err)
		return FailResp(c, ParamError)
	}

	// 空朋友圈没有任何意义，只在列表里占一行。
	// 「有内容」= 正文 / 图片 / 音乐 / 豆瓣书影 / 视频 / 外链，任意一项非空即可。
	if !memoHasContent(req) {
		return FailRespWithMsg(c, Fail, "朋友圈不能为空，写点文字或者配张图再发吧")
	}

	var memo db.Memo
	var now = time.Now()
	ctx := c.(CustomContext)
	currentUser := ctx.CurrentUser()

	if req.ID > 0 {
		if err = m.base.db.First(&memo, req.ID).Error; errors.Is(err, gorm.ErrRecordNotFound) {
			return FailResp(c, ParamError)
		}
		/*
		 * v60：管理员可以代改别人发的朋友圈（前端「···」菜单里就是同一个「编辑」入口，
		 * 位置和作者改自己的完全一致，不放第二个入口）。
		 *
		 * 注意这里只放行「改内容」，绝不改归属：下面 memo.UserId 只在新建分支里赋值，
		 * 走编辑分支时保持原作者不变，所以改完显示的还是对方的名字和头像。
		 */
		if memo.UserId != currentUser.Id && !ctx.IsAdmin() {
			// 这里原本回 ParamError（前端只显示「参数错误」）。越权是最常见的 403 类问题，
			// 给一句能看懂的提示，用户就不会以为是自己正文里写了什么非法字符。
			return FailRespWithMsg(c, Fail, "只能修改自己发布的朋友圈")
		}
		memo.UpdatedAt = &now
	} else {
		memo.CreatedAt = &now
		memo.UserId = currentUser.Id
		memo.FavCount = 0
		memo.CommentCount = 0
	}

	//content, tags := FindAndReplaceTags(req.Content)
	//m.base.log.Info().Msgf("tags is %+v,content is %s", tags, content)
	if len(req.Tags) == 0 {
		memo.Tags = nil
	} else {
		memoTags := strings.Join(req.Tags, ",")
		if memoTags != "" {
			memoTags = fmt.Sprintf("%s,", memoTags)
			memo.Tags = &memoTags
		}
	}
	memo.Content = strings.TrimSpace(req.Content)

	bytes, _ := json.Marshal(req.Ext)
	extJson = string(bytes)

	memo.Imgs = strings.Join(req.Imgs, ",")
	memo.Location = req.Location
	memo.ExternalUrl = req.ExternalUrl
	memo.ExternalTitle = req.ExternalTitle
	memo.ExternalFavicon = req.ExternalFavicon
	memo.Pinned = req.Pinned
	memo.Ext = extJson
	memo.ShowType = req.ShowType
	// v47：可见分组。空 = 所有人可见（默认），这也是老数据的既有含义。
	memo.VisibleGroups = db.JoinIds(req.VisibleGroups)

	// 处理自定义时间
	if req.CreatedAt != nil {
		*memo.CreatedAt = req.CreatedAt.Local()
	}

	// 把这条朋友圈引用到的上传文件，挪到发布时间对应的日期目录里。
	// 图片是编辑页上传的，那会儿用户可能还没选发布时间，文件按"上传当天"落了盘；
	// 到这里才知道真正的发布时间（可能是过去某天，也可能是预发布的将来）。
	// 必须在 Save 之前做，因为它会改写 memo.Imgs / memo.Ext。
	// 返回的是「搬完之后留在原地的旧副本」，Save 之后再按引用决定删不删，
	// 否则 upload 里会同时出现「无标题_xxx」和「正文前10字」两个目录。
	stale := m.relocateMemoUploads(&memo)

	m.base.db.Save(&memo)

	// 库已经指向新路径了，这时候查引用才准
	purgeStaleUploads(m.base, stale)

	return SuccessResp(c, h{})
}

// GetMemo godoc
//
//	@Tags		Memo
//	@Summary	获取单个memo详情
//	@Accept		json
//	@Produce	json
//	@Param		id	query		int	true	"memoID"
//	@Success	200	{object}	db.Memo
//	@Router		/api/memo/get [post]
func (m MemoHandler) GetMemo(c echo.Context) error {
	var (
		memo        db.Memo
		sysConfig   db.SysConfig
		sysConfigVO vo.FullSysConfigVO
	)

	ctx := c.(CustomContext)
	currentUser := ctx.CurrentUser()

	m.base.db.First(&sysConfig)

	id, err := strconv.Atoi(c.QueryParam("id"))
	if err != nil {
		return FailResp(c, ParamError)
	}

	latest := c.QueryParam("latest")

	if err = m.base.db.Preload("User", func(x *gorm.DB) *gorm.DB {
		return x.Select("username", "nickname", "slogan", "id", "avatarUrl", "coverUrl")
	}).First(&memo, id).Error; errors.Is(err, gorm.ErrRecordNotFound) {
		return FailResp(c, ParamError)
	}

	// v60：管理员要能代改别人的朋友圈，编辑页得先把内容取出来，
	// 所以这里对管理员放开私密 / 分组的限制。其余人维持原样。
	if !ctx.IsAdmin() {
		if *memo.ShowType != 1 && (currentUser == nil || currentUser.Id != memo.UserId) {
			return FailRespWithMsg(c, Fail, "暂无权限查看")
		}

		// v47：分组可见的朋友圈，不在范围内的人拿到 id 也不能直接打开
		if !m.memoVisibleTo(memo, currentUser) {
			return FailRespWithMsg(c, Fail, "暂无权限查看")
		}
	}

	var comments []db.Comment
	tx := m.base.db.Where("memoId = ?", memo.Id).Order("createdAt DESC")
	if latest != "" {
		tx.Limit(5)
	}
	tx.Find(&comments)

	memo.Comments = comments
	{
		refs := make([]*db.Comment, 0, len(memo.Comments))
		for j := range memo.Comments {
			refs = append(refs, &memo.Comments[j])
		}
		m.attachReplyAuthors(refs)
	}

	m.handleImgConfigs(&sysConfigVO, &memo)

	// v50：详情页也要显示「分组」，作者本人看得到分组名
	if currentUser != nil {
		one := []db.Memo{memo}
		m.attachVisibleGroupNames(one, currentUser.Id)
		memo = one[0]
	}

	// 单条 memo 也要带上点赞人与「我是否点过」
	one := []db.Memo{memo}
	var cuid int32
	if currentUser != nil {
		cuid = currentUser.Id
	}
	m.attachLikeInfo(one, cuid)
	memo = one[0]

	return SuccessResp(c, memo)
}

// SetPinned godoc
//
//	@Tags		Memo
//	@Summary	置顶单个memo
//	@Accept		json
//	@Produce	json
//	@Param		id			query	int		true	"memoID"
//	@Param		x-api-token	header	string	true	"登录TOKEN"
//	@Success	200
//	@Router		/api/memo/setPinned [post]
func (m MemoHandler) SetPinned(c echo.Context) error {
	ctx := c.(CustomContext)
	id, err := strconv.Atoi(c.QueryParam("id"))
	if err != nil {
		return FailResp(c, ParamError)
	}
	var (
		memo db.Memo
	)
	if err = m.base.db.First(&memo, id).Error; errors.Is(err, gorm.ErrRecordNotFound) {
		return FailResp(c, ParamError)
	}

	if !ctx.IsAdmin() {
		return FailRespWithMsg(c, Fail, "没有权限")
	}

	m.base.db.Table("Memo").Where("pinned = true").Update("pinned", false)
	pinned := *memo.Pinned
	if err = m.base.db.Table("Memo").Where("id=?", id).Update("pinned", !pinned).Error; err != nil {
		return FailRespWithMsg(c, Fail, err.Error())
	}
	return SuccessResp(c, h{})
}

type videoPosterReq struct {
	ID     int32  `json:"id"`     //memo id
	Poster string `json:"poster"` //封面图地址（站内 /upload/... 或 http(s)）
}

// SetVideoPoster godoc
//
//	@Tags		Memo
//	@Summary	给已有动态里的本地视频补一张封面帧
//	@Accept		json
//	@Produce	json
//	@Param		object		body	videoPosterReq	true	"memo id + 封面地址"
//	@Param		x-api-token	header	string			true	"登录TOKEN"
//	@Router		/api/memo/setVideoPoster [post]
//
// 为什么需要这个接口：v39 之前的视频没有封面帧，列表里只能显示播放图标。
// 补帧要真正解码视频首帧，只有客户端做得到（服务端没有 ffmpeg），
// 所以由**第一次查看这条动态的人**抓一帧、当图片上传、再回写到这里。
// 写回是幂等的：已经有人补过就原样返回，避免多台设备互相覆盖。
func (m MemoHandler) SetVideoPoster(c echo.Context) error {
	var req videoPosterReq
	if err := c.Bind(&req); err != nil || req.ID <= 0 {
		return FailResp(c, ParamError)
	}

	poster := strings.TrimSpace(req.Poster)
	// 只收站内路径或 http(s)，别让人往 ext 里塞任意字符串
	if poster == "" ||
		!(strings.HasPrefix(poster, "/") ||
			strings.HasPrefix(poster, "http://") ||
			strings.HasPrefix(poster, "https://")) {
		return FailResp(c, ParamError)
	}

	var memo db.Memo
	if err := m.base.db.First(&memo, req.ID).Error; err != nil {
		return FailResp(c, ParamError)
	}

	// 作者本人或管理员才能补封面
	ctx := c.(CustomContext)
	cur := ctx.CurrentUser()
	if cur == nil || (!ctx.IsAdmin() && cur.Id != memo.UserId) {
		return FailRespWithMsg(c, Fail, "没有权限")
	}

	var ext vo.MemoExt
	if strings.TrimSpace(memo.Ext) != "" {
		if err := json.Unmarshal([]byte(memo.Ext), &ext); err != nil {
			return FailRespWithMsg(c, Fail, "这条动态的扩展信息解析失败")
		}
	}
	if strings.TrimSpace(ext.Video.Value) == "" {
		return FailRespWithMsg(c, Fail, "这条动态没有本地视频")
	}
	// 同一个地址就不用再写一次
	//
	// 注意：**不能**在「已有封面」时直接返回。
	// 试过那样子，结果一旦封面文件被删掉（比如误清磁盘、换了数据目录），
	// ext 里还留着旧地址，接口就永远拒绝重写，封面再也补不回来了。
	// 现在允许覆盖 —— 只有作者本人/管理员能调，写坏的风险远小于修不回来的风险。
	if strings.TrimSpace(ext.Video.Poster) == poster {
		return SuccessResp(c, h{})
	}

	// 【v42】封面必须和视频待在同一个文件夹里。
	//
	// 补帧是「第一次查看这条动态的人」触发的，那一刻前端只有场景、没有正文和发布时间，
	// 上传接口就把它落到 <账号>/<年>/<月>/<日>/无标题 里；而视频早就在正文名目录了。
	// 结果就是用户看到「多出一个未命名文件夹，里面只有一张封面图」。
	// 这里直接以视频所在目录为准把封面挪过去 —— 比让前端猜目录可靠得多。
	stalePoster := make([]string, 0, 1)
	if strings.HasPrefix(ext.Video.Value, uploadURLPrefix) && strings.HasPrefix(poster, uploadURLPrefix) {
		videoRel := strings.TrimPrefix(ext.Video.Value, uploadURLPrefix)
		if moved, old := m.moveUploadToDir(poster, path.Dir(videoRel)); moved != "" {
			poster = moved
			stalePoster = append(stalePoster, old)
		}
	}

	ext.Video.Poster = poster
	raw, err := json.Marshal(ext)
	if err != nil {
		return FailRespWithMsg(c, Fail, err.Error())
	}
	if err := m.base.db.Table("Memo").Where("id = ?", req.ID).
		Update("ext", string(raw)).Error; err != nil {
		return FailRespWithMsg(c, Fail, err.Error())
	}

	// 新地址已经写进库了，原目录里那份封面（连同它的 _thumb）如果没人再引用就清掉，
	// 免得「未命名」目录删了文件还在。
	purgeStaleUploads(m.base, stalePoster)

	return SuccessResp(c, h{})
}

type externalWebsite struct {
	Favicon string `json:"favicon,omitempty"` //favicon
	Title   string `json:"title,omitempty"`   //标题
}

// GetFaviconAndTitle godoc
//
//	@Tags		Memo
//	@Summary	获取外部链接的相关信息
//	@Accept		json
//	@Produce	json
//	@Param		url			query		string	true	"memoID"
//	@Param		x-api-token	header		string	true	"登录TOKEN"
//	@Success	200			{object}	externalWebsite
//	@Router		/api/memo/getFaviconAndTitle [post]
func (m MemoHandler) GetFaviconAndTitle(c echo.Context) error {
	websiteURL := c.QueryParam("url")
	favicon, title, err := getFaviconAndTitle(websiteURL)
	if err != nil {
		return FailResp(c, ParamError)
	}
	return SuccessResp(c, externalWebsite{
		Favicon: favicon,
		Title:   title,
	})
}

// getFaviconAndTitle tries to get the favicon URL and title from the given website URL.
func getFaviconAndTitle(websiteURL string) (string, string, error) {
	// 补全协议：用户经常只填 baidu.com
	if !strings.HasPrefix(websiteURL, "http://") && !strings.HasPrefix(websiteURL, "https://") {
		websiteURL = "https://" + websiteURL
	}
	parsedURL, err := url.Parse(websiteURL)
	if err != nil || parsedURL.Host == "" {
		return "", "", errors.New("链接格式不正确")
	}
	baseURL := fmt.Sprintf("%s://%s", parsedURL.Scheme, parsedURL.Host)

	// 必须带 User-Agent：豆瓣这类站点对空 UA 直接返回 403，
	// 表现就是"自动获取标题没反应""favicon 拿不到"。
	//
	// v35：微信公众号文章（mp.weixin.qq.com）对桌面 UA 会返回一个被裁剪的
	// 提示页（"请在微信客户端打开链接"），底下没有 og:title，取到的标题是空的。
	// 换成 iPhone + MicroMessenger 的 UA 才会返回带 og 标签的正常文章页。
	ua := "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/124.0.0.0 Safari/537.36"
	if strings.Contains(parsedURL.Host, "weixin.qq.com") {
		ua = "Mozilla/5.0 (iPhone; CPU iPhone OS 16_6 like Mac OS X) AppleWebKit/605.1.15 " +
			"(KHTML, like Gecko) Mobile/15E148 MicroMessenger/8.0.42(0x18002a2f) NetType/WIFI Language/zh_CN"
	}
	req, err := http.NewRequest(http.MethodGet, websiteURL, nil)
	if err != nil {
		return "", "", err
	}
	req.Header.Set("User-Agent", ua)
	req.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8")
	req.Header.Set("Accept-Language", "zh-CN,zh;q=0.9,en;q=0.8")

	client := &http.Client{Timeout: 8 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return "", "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", "", fmt.Errorf("对方站点返回 HTTP %d", resp.StatusCode)
	}

	// 只读前 512KB，避免为了一个标题下载整页大文件
	doc, err := html.Parse(io.LimitReader(resp.Body, 512<<10))
	if err != nil {
		return "", "", err
	}

	var favicon, title string
	// v35：og:/twitter: 元信息。
	// 微信公众号文章、小红书、知乎这类页面的 <title> 常年是空或被脚本改写，
	// 真正靠谱的标题在 <meta property="og:title">，封面图在 og:image。
	var ogTitle, ogImage, ogDesc string
	var parseHTML func(*html.Node)
	parseHTML = func(n *html.Node) {
		if n.Type == html.ElementNode {
			if n.Data == "link" {
				isIcon := false
				href := ""
				for _, attr := range n.Attr {
					// 有些站点写成 rel="shortcut icon"、"apple-touch-icon"、"icon shortcut"，
					// 统一用包含判断，避免漏掉
					if attr.Key == "rel" && strings.Contains(strings.ToLower(attr.Val), "icon") {
						isIcon = true
					}
					if attr.Key == "href" {
						href = attr.Val
					}
				}
				if isIcon && href != "" {
					favicon = href
				}
			} else if n.Data == "title" && n.FirstChild != nil {
				title = n.FirstChild.Data
			} else if n.Data == "meta" {
				key, content := "", ""
				for _, attr := range n.Attr {
					switch strings.ToLower(attr.Key) {
					case "property", "name":
						if key == "" {
							key = strings.ToLower(strings.TrimSpace(attr.Val))
						}
					case "content":
						content = strings.TrimSpace(attr.Val)
					}
				}
				if content != "" {
					switch key {
					case "og:title", "twitter:title":
						if ogTitle == "" {
							ogTitle = content
						}
					case "og:image", "twitter:image", "twitter:image:src":
						if ogImage == "" {
							ogImage = content
						}
					case "description", "og:description":
						if ogDesc == "" {
							ogDesc = content
						}
					}
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			parseHTML(c)
		}
	}
	parseHTML(doc)

	// favicon 必须是绝对地址，否则前端 <img> 会指向本站路径，直接裂图
	// data: URI 不是真正的图片地址，浏览器里渲染为空，一律改用站点的 /favicon.ico
	if strings.HasPrefix(strings.ToLower(favicon), "data:") {
		favicon = ""
	}
	if favicon == "" {
		// 没有 <link rel=icon> 时优先用 og:image（公众号文章的封面图），
		// 最后才猜 /favicon.ico —— 猜的那个在公众号域名下必然 404。
		favicon = ogImage
	}
	if favicon != "" {
		if u, err := url.Parse(favicon); err == nil {
			favicon = parsedURL.ResolveReference(u).String()
		}
	}
	if favicon == "" && ogImage == "" && !strings.Contains(parsedURL.Host, "weixin.qq.com") {
		favicon = baseURL + "/favicon.ico"
	}

	title = strings.TrimSpace(title)
	if title == "" {
		title = strings.TrimSpace(ogTitle)
	}
	if title == "" {
		// 实在没有标题：用描述的前 40 个字，总比让用户自己编一个强
		title = strings.TrimSpace(ogDesc)
		if r := []rune(title); len(r) > 40 {
			title = string(r[:40])
		}
	}
	if favicon == "" && title == "" {
		return "", "", errors.New("没有解析到标题和图标")
	}
	return favicon, title, nil
}

// GetDoubanMovieInfo godoc
//
//	@Tags       Memo
//	@Summary    获取豆瓣电影详情
//	@Accept     json
//	@Produce    json
//	@Param      id          query       int     true    "豆瓣电影ID"
//	@Param      x-api-token header      string  true    "登录TOKEN"
//	@Success    200         {object}    vo.DoubanMovie
//	@Router     /api/memo/getDoubanMovieInfo [post]
func (m MemoHandler) GetDoubanMovieInfo(c echo.Context) error {

	var (
		book        vo.DoubanMovie
		sysConfigVo vo.FullSysConfigVO
		sysConfig   db.SysConfig
		userAgent   = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/58.0.3029.110 Safari/537.3"
	)

	if err := m.base.db.First(&sysConfig).Error; errors.Is(err, gorm.ErrRecordNotFound) {
		return FailRespWithMsg(c, Fail, "系统配置为空")
	}
	err := json.Unmarshal([]byte(sysConfig.Content), &sysConfigVo)
	if err != nil {
		return FailRespWithMsg(c, Fail, "读取系统配置异常")
	}

	id := c.QueryParam("id")
	target := fmt.Sprintf("https://movie.douban.com/subject/%s/", id)

	req, _ := http.NewRequest("GET", target, nil)
	req.Header.Set("User-Agent", userAgent)
	start := time.Now()
	res, err := m.hc.Do(req)
	m.base.log.Info().Str("豆瓣读书ID", id).Str("URL", target).Str("耗时", fmt.Sprintf("%f秒", time.Since(start).Seconds())).Msgf("获取豆瓣读书")
	if err != nil {
		m.base.log.Error().Msgf("获取豆瓣电影异常:%s", err.Error())
		return FailRespWithMsg(c, Fail, err.Error())
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		m.base.log.Error().Msgf("豆瓣电影API返回码不是200,而是:%d", res.StatusCode)
		return FailRespWithMsg(c, Fail, fmt.Sprintf("豆瓣读书API返回码不是200,而是:%d,URL:%s", res.StatusCode, target))
	}

	// Load the HTML document
	doc, err := goquery.NewDocumentFromReader(res.Body)
	if err != nil {
		m.base.log.Error().Msgf("初始化html错误,%s", err.Error())
		return FailRespWithMsg(c, Fail, fmt.Sprintf("初始化html错误,%s", err.Error()))
	}

	doc.Find("meta[property]").Each(func(i int, s *goquery.Selection) {
		if properties, exists := s.Attr("property"); exists {
			value := s.AttrOr("content", "")
			if properties == "og:title" {
				book.Title = value
			} else if properties == "og:description" {
				book.Desc = value
			} else if properties == "og:image" {
				book.Image = value
			} else if properties == "video:director" {
				book.Director = value
			} else if properties == "video:actor" {
				book.Actors = value + "/"
			}
		}
	})
	book.Url = target
	book.ReleaseDate = doc.Find("span[property='v:initialReleaseDate']").AttrOr("content", "")
	book.Runtime = doc.Find("span[property='v:runtime']").AttrOr("content", "")
	book.Rating = doc.Find("strong.rating_num").Text()
	if book.Rating == "" {
		book.Rating = "未知评分"
	}

	if !strings.HasPrefix(book.Image, "http") {
		return FailRespWithMsg(c, Fail, "无法获取电影封面")
	}
	if sysConfigVo.EnableS3 {
		cfg, err := config.LoadDefaultConfig(context.TODO(), config.WithRegion(sysConfigVo.S3.Region),
			config.WithEndpointResolver(aws.EndpointResolverFunc(func(service, region string) (aws.Endpoint, error) {
				return aws.Endpoint{URL: sysConfigVo.S3.Endpoint}, nil
			})),
			config.WithCredentialsProvider(credentials.NewStaticCredentialsProvider(sysConfigVo.S3.AccessKey, sysConfigVo.S3.SecretKey, "")))
		if err != nil {
			m.base.log.Error().Msgf("无法加载S3 SDK配置, %s", err)
			return FailRespWithMsg(c, Fail, err.Error())
		}
		imageReq, _ := http.NewRequest("GET", book.Image, nil)
		imageReq.Header.Set("User-Agent", userAgent)
		imageResponse, err := m.hc.Do(imageReq)
		if err != nil {
			return FailRespWithMsg(c, Fail, fmt.Sprintf("下载豆瓣电影图片异常:%s", err.Error()))
		}
		defer imageResponse.Body.Close()
		client := s3.NewFromConfig(cfg)
		key := fmt.Sprintf("moments/%s/%s", time.Now().Format("2006/01/02"), strings.ReplaceAll(uuid.NewString(), "-", ""))
		_, err = client.PutObject(context.TODO(), &s3.PutObjectInput{
			Bucket: aws.String(sysConfigVo.S3.Bucket),
			Key:    aws.String(key),
			Body:   imageResponse.Body,
		})
		if err != nil {
			return FailRespWithMsg(c, Fail, fmt.Sprintf("上传图片到s3异常:%s", err.Error()))
		}
		book.Image = fmt.Sprintf("%s/%s", sysConfigVo.S3.Domain, key)
	} else {
		image, err := downloadImage(book.Image, m.base.log, m.base.cfg)
		if err != nil {
			return FailRespWithMsg(c, Fail, fmt.Sprintf("下载豆瓣电影图片异常:%s", err.Error()))
		}
		book.Image = image
	}
	return SuccessResp(c, book)
}

func downloadImage(src string, log zerolog.Logger, conf *vo.AppConfig) (string, error) {
	start := time.Now()
	client := &http.Client{}
	req, _ := http.NewRequest("GET", src, nil)
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/58.0.3029.110 Safari/537.3")
	response, err := client.Do(req)
	log.Info().Msgf("下载图片完成:%s,耗时:%f", src, time.Since(start).Seconds())
	if err != nil {
		return "", err
	}
	defer response.Body.Close()

	key := strings.ReplaceAll(uuid.NewString(), "-", "")
	filepath := fmt.Sprintf("%s/%s.jpg", conf.UploadDir, key)
	dst, err := os.Create(filepath)
	log.Info().Msgf("保存图片到本地完成:%s,耗时:%f", src, time.Since(start).Seconds())
	if err != nil {
		log.Error().Msgf("打开目标图片异常:%s", err)
		return "", err
	}
	defer dst.Close()

	_, err = io.Copy(dst, response.Body)
	log.Info().Msgf("保存图片到本地完成:%s,耗时:%f", src, time.Since(start).Seconds())
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("/upload/%s.jpg", key), err
}

// GetDoubanBookInfo godoc
//
//	@Tags       Memo
//	@Summary    获取豆瓣读书详情
//	@Accept     json
//	@Produce    json
//	@Param      id          query       int     true    "豆瓣读书ID"
//	@Param      x-api-token header      string  true    "登录TOKEN"
//	@Success    200         {object}    vo.DoubanBook
//	@Router     /api/memo/getDoubanBookInfo [post]
func (m MemoHandler) GetDoubanBookInfo(c echo.Context) error {

	var (
		book        vo.DoubanBook
		sysConfigVo vo.FullSysConfigVO
		sysConfig   db.SysConfig
		re          = regexp.MustCompile(`\d{4}-\d{1,2}(-\d{1,2})?`)
		userAgent   = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/58.0.3029.110 Safari/537.3"
	)
	if err := m.base.db.First(&sysConfig).Error; errors.Is(err, gorm.ErrRecordNotFound) {
		return FailRespWithMsg(c, Fail, "系统配置为空")
	}
	err := json.Unmarshal([]byte(sysConfig.Content), &sysConfigVo)
	if err != nil {
		return FailRespWithMsg(c, Fail, "读取系统配置异常")
	}

	id := c.QueryParam("id")
	m.base.log.Info().Msgf("开始分析豆瓣图书,id:%s", id)

	target := fmt.Sprintf("https://book.douban.com/subject/%s/", id)
	// Request the HTML page.
	client := &http.Client{}
	start := time.Now()
	req, _ := http.NewRequest("GET", target, nil)
	m.base.log.Info().Msgf("请求豆瓣读书地址:%s,耗时:%f秒", target, time.Since(start).Seconds())
	req.Header.Set("User-Agent", userAgent)
	res, err := client.Do(req)
	if err != nil {
		m.base.log.Error().Msgf("获取豆瓣读书异常:%s", err.Error())
		return FailRespWithMsg(c, Fail, err.Error())
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		m.base.log.Error().Msgf("豆瓣读书API返回码不是200,而是:%d", res.StatusCode)
		return FailRespWithMsg(c, Fail, fmt.Sprintf("豆瓣读书API返回码不是200,而是:%d,URL:%s", res.StatusCode, target))
	}

	// Load the HTML document
	doc, err := goquery.NewDocumentFromReader(res.Body)
	if err != nil {
		m.base.log.Error().Msgf("初始化html错误,%s", err.Error())
		return FailRespWithMsg(c, Fail, fmt.Sprintf("初始化html错误,%s", err.Error()))
	}

	doc.Find("meta[property]").Each(func(i int, s *goquery.Selection) {
		if properties, exists := s.Attr("property"); exists {
			value := s.AttrOr("content", "")
			if properties == "og:title" {
				book.Title = value
			} else if properties == "og:description" {
				book.Desc = value
			} else if properties == "og:image" {
				book.Image = value
			} else if properties == "book:author" {
				book.Author = value
			} else if properties == "book:isbn" {
				book.Isbn = value
			}
		}
	})
	book.Url = target
	book.Keywords = doc.Find("meta[name='keywords']").AttrOr("content", "")
	date := re.FindString(book.Keywords)
	if date != "" {
		book.PubDate = date
	}
	book.Rating = doc.Find("strong.rating_num").Text()
	if strings.TrimSpace(book.Rating) == "" {
		book.Rating = "暂无"
	}

	if !strings.HasPrefix(book.Image, "http") {
		return FailRespWithMsg(c, Fail, "无法获取图书封面")
	}
	if sysConfigVo.EnableS3 {
		cfg, err := config.LoadDefaultConfig(context.TODO(), config.WithRegion(sysConfigVo.S3.Region),
			config.WithEndpointResolver(aws.EndpointResolverFunc(func(service, region string) (aws.Endpoint, error) {
				return aws.Endpoint{URL: sysConfigVo.S3.Endpoint}, nil
			})),
			config.WithCredentialsProvider(credentials.NewStaticCredentialsProvider(sysConfigVo.S3.AccessKey, sysConfigVo.S3.SecretKey, "")))
		if err != nil {
			m.base.log.Error().Msgf("无法加载S3 SDK配置, %s", err)
			return FailRespWithMsg(c, Fail, err.Error())
		}
		imageReq, _ := http.NewRequest("GET", book.Image, nil)
		imageReq.Header.Set("User-Agent", userAgent)
		imageResponse, err := client.Do(imageReq)
		if err != nil {
			return FailRespWithMsg(c, Fail, fmt.Sprintf("下载豆瓣图片异常:%s", err.Error()))
		}
		defer imageResponse.Body.Close()
		s3Client := s3.NewFromConfig(cfg)
		key := fmt.Sprintf("moments/%s/%s", time.Now().Format("2006/01/02"), strings.ReplaceAll(uuid.NewString(), "-", ""))
		_, err = s3Client.PutObject(context.TODO(), &s3.PutObjectInput{
			Bucket: aws.String(sysConfigVo.S3.Bucket),
			Key:    aws.String(key),
			Body:   imageResponse.Body,
		})
		if err != nil {
			return FailRespWithMsg(c, Fail, fmt.Sprintf("上传图片到s3异常:%s", err.Error()))
		}
		book.Image = fmt.Sprintf("%s/%s", sysConfigVo.S3.Domain, key)
	} else {
		image, err := downloadImage(book.Image, m.base.log, m.base.cfg)
		if err != nil {
			return FailRespWithMsg(c, Fail, fmt.Sprintf("下载豆瓣图片异常:%s", err.Error()))
		}
		book.Image = image
	}
	return SuccessResp(c, book)
}
