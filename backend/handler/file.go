package handler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	fs_util "github.com/kingwrcy/moments/util"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/google/uuid"
	"github.com/kingwrcy/moments/db"
	"github.com/kingwrcy/moments/vo"
	"github.com/labstack/echo/v4"
	"github.com/samber/do/v2"
	"gorm.io/gorm"
)

type FileHandler struct {
	base BaseHandler
}

func NewFileHandler(injector do.Injector) *FileHandler {
	return &FileHandler{do.MustInvoke[BaseHandler](injector)}
}

// htmlTagRe 用于剥离正文里的 HTML 标签，避免富文本污染目录名
var htmlTagRe = regexp.MustCompile(`<[^>]*>`)

// stripHTMLTags 剥离正文里的 HTML 标签，避免富文本污染目录名
func stripHTMLTags(s string) string {
	if strings.Contains(s, "<") {
		return htmlTagRe.ReplaceAllString(s, " ")
	}
	return s
}

// plainSegment 把任意文本压成安全、可读的目录名，提不出内容时返回空串：
//   - 只保留字母、数字、汉字（含各语种文字）与空格/连字符
//   - 空格连字符统一折叠成单个下划线
//   - 截断到 maxRunes 个字符，避免路径过长
//
// 这一步是防止路径穿越（/ 、..）、非法字符（NTFS/SMB 不允许 : * ? " < > |）的关键。
func plainSegment(s string, maxRunes int) string {
	s = stripHTMLTags(s)
	var b strings.Builder
	for _, r := range s {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			b.WriteRune(r)
		case r == ' ' || r == '-' || r == '_' || r == '\n' || r == '\r' || r == '\t':
			b.WriteRune('_')
		}
	}
	out := b.String()
	for strings.Contains(out, "__") {
		out = strings.ReplaceAll(out, "__", "_")
	}
	out = strings.Trim(out, "_")
	rs := []rune(out)
	if len(rs) > maxRunes {
		rs = rs[:maxRunes]
	}
	out = strings.Trim(string(rs), "_")
	if out == "" || out == "." || out == ".." {
		return ""
	}
	return out
}

// sanitizePathSegment 同 plainSegment，但提不出内容时给一个「无标题」兜底，
// 用于账号名、场景名这类不允许为空的目录段。
func sanitizePathSegment(s string, maxRunes int) string {
	if out := plainSegment(s, maxRunes); out != "" {
		return out
	}
	return fallbackTitle
}

// buildUploadRelDir 生成相对上传根目录的子路径。
//
//	朋友圈图片/视频：<账号>/<YYYY>/<MM>/<DD>/<正文语义名>
//	头像/封面/站点图标等：<账号>/_avatar | _cover | _favicon | _misc/
//
// 正文语义名的生成规则见 uploadRelDirFor：优先用正文文字，纯链接取网页标题，
// 纯表情翻译成中文；正文为空时用「无标题_<draft>」区分不同草稿。
// 上传后若再修改正文，目录名不会自动跟着变——它只作为整理线索，不影响文件访问
// （真正的引用关系仍记录在 memo 的 imgs/ext 字段里）。
func (f FileHandler) buildUploadRelDir(c echo.Context) string {
	scene := c.QueryParam("scene")
	content := c.QueryParam("content")

	username := "unknown"
	if ctx, ok := c.(CustomContext); ok {
		if u := ctx.CurrentUser(); u != nil && u.Username != "" {
			username = u.Username
		}
	}

	if content != "" || scene == "memo" {
		// 用朋友圈的发布时间（前端通过 at 传入），而不是上传那一刻的时间。
		// 补发过去的朋友圈、预发布未来时间的朋友圈，都应该落到对应年月的目录里。
		at := parseUploadTime(c.QueryParam("at"))
		return uploadRelDirFor(username, at, content, 0, c.QueryParam("draft"))
	}

	if scene == "" {
		scene = "misc"
	}
	return path.Join(sanitizePathSegment(username, 40), "_"+sanitizePathSegment(scene, 20))
}

// Upload godoc
//
//	@Tags		File
//	@Summary	上传文件
//	@Accept		json
//	@Produce	json
//	@Param		x-api-token	header	string	true	"登录TOKEN"
//	@Success	200
//	@Router		/api/file/upload [post]
func (f FileHandler) Upload(c echo.Context) error {
	var (
		result []string
	)

	form, err := c.MultipartForm()
	if err != nil {
		f.base.log.Error().Msgf("读取上传文件异常: %v", err)
		return FailRespWithMsg(c, Fail, "上传文件异常")
	}

	if err := os.MkdirAll(f.base.cfg.UploadDir, 0755); err != nil {
		f.base.log.Error().Msgf("创建父级目录异常: %v", err)
		return FailRespWithMsg(c, Fail, "上传文件异常")
	}

	// 按「账号/时间/正文摘要」组织目录，便于在文件管理器或 NAS 上直接整理
	relDir := f.buildUploadRelDir(c)
	targetDir := filepath.Join(f.base.cfg.UploadDir, relDir)
	if err := os.MkdirAll(targetDir, 0755); err != nil {
		f.base.log.Error().Msgf("创建目标目录异常: %v", err)
		return FailRespWithMsg(c, Fail, "上传文件异常")
	}

	files := form.File["files"]
	for _, file := range files {
		// 原始文件数据
		reader, err := file.Open()
		if err != nil {
			f.base.log.Error().Msgf("打开上传文件异常: %v", err)
			return FailRespWithMsg(c, Fail, "上传文件异常")
		}
		defer reader.Close()

		// 计算文件 hash
		sha256, err := fs_util.Sha256(reader)
		if err != nil {
			f.base.log.Error().Msgf("计算文件 hash 异常: %v", err)
			return FailRespWithMsg(c, Fail, "上传文件异常")
		}

		// 计算文件后缀
		ext := filepath.Ext(file.Filename)

		// 计算文件本地路径
		filename := fmt.Sprintf("%s%s", sha256, ext)
		filePath := filepath.Join(targetDir, filename)

		// 添加到结果中（URL 必须用 / 分隔，不能跟随操作系统的路径分隔符）
		result = append(result, "/upload/"+path.Join(relDir, filename))

		// 如果文件存在，则跳过保存操作
		if fs_util.Exists(filePath) {
			// v60：图已经在（同名 = 同一个 sha256），但实况短片可能是上个版本留下的缺口，
			// 补抽一次，补不出来就是普通图，不影响任何东西。
			if !fs_util.Exists(liveVideoPathOf(filePath)) {
				if _, lerr := extractLivePhoto(filePath); lerr != nil {
					f.base.log.Warn().Msgf("补抽实况短片失败: %v, 文件: %s", lerr, filePath)
				}
			}
			continue
		}

		// 创建原始文件
		dst, err := os.Create(filePath)
		if err != nil {
			f.base.log.Error().Msgf("打开目标文件异常: %v", err)
			return FailRespWithMsg(c, Fail, "上传文件异常")
		}
		defer dst.Close()

		// 重置文件指针到开头
		if seeker, ok := reader.(io.Seeker); ok {
			if _, err := seeker.Seek(0, io.SeekStart); err != nil {
				f.base.log.Error().Msgf("重置文件指针异常: %v", err)
				return FailRespWithMsg(c, Fail, "上传文件异常")
			}
		}

		// 保存文件数据
		if _, err = io.Copy(dst, reader); err != nil {
			f.base.log.Error().Msgf("复制文件异常: %v", err)
			return FailRespWithMsg(c, Fail, "上传文件异常")
		}

		// 生成并保存缩略图文件
		if SupportCompress(filename) {
			thumb_filename := fmt.Sprintf("%s_thumb%s", sha256, ext)
			thumb_filepath := filepath.Join(targetDir, thumb_filename)
			if err := CompressImage(f, filePath, thumb_filepath, 30); err != nil {
				f.base.log.Error().Msgf("压缩文件异常: %v", err)
			}
		}

		/*
		 * v60：实况照片 / 动态照片。
		 * 安卓这类照片是「完整 JPEG + 追加 MP4」，这里把后半段抽成
		 * <同名>.live.mp4 放在原图旁边。原图保持不动，所以缩略图、
		 * 预览图、长按保存全都不受影响；前端看图时再决定要不要叠一个播放按钮。
		 */
		if n, lerr := extractLivePhoto(filePath); lerr != nil {
			f.base.log.Warn().Msgf("解析实况照片失败: %v, 文件: %s", lerr, filePath)
		} else if n > 0 {
			f.base.log.Info().Msgf("检测到实况照片，已抽出短片 %.1f MB: %s",
				float64(n)/1024/1024, filePath)
		}
	}

	return SuccessResp(c, result)
}

func (f FileHandler) Exist(c echo.Context) error {
	filename := c.QueryParam("filename")
	if strings.Contains(filename, "..") || strings.HasPrefix(filename, "/") {
		return FailRespWithMsg(c, Fail, "文件名包含非法字符")
	}

	filePath := filepath.Join(f.base.cfg.UploadDir, filename)
	return SuccessResp(c, h{
		"exist": fs_util.Exists(filePath),
		"path":  "/upload/" + filename,
	})
}

// Clean godoc
//
//	@Tags		File
//	@Summary	将没有关联的文件移动到 {uploadDir}/removed 目录下
//	@Accept		json
//	@Produce	json
//	@Success	200
//	@Router		/api/file/clean [post]
func (f FileHandler) Clean(c echo.Context) error {
	var (
		sysConfig   db.SysConfig
		sysConfigVo vo.FullSysConfigVO
	)

	if err := f.base.db.First(&sysConfig).Error; errors.Is(err, gorm.ErrRecordNotFound) {
		return FailResp(c, Fail)
	}

	if err := json.Unmarshal([]byte(sysConfig.Content), &sysConfigVo); err != nil {
		f.base.log.Error().Msgf("无法反序列化系统配置, %s", err)
		return FailRespWithMsg(c, Fail, err.Error())
	}

	context := c.(CustomContext)
	currentUser := context.CurrentUser()
	if currentUser == nil || currentUser.Id != 1 {
		return FailRespWithMsg(c, Fail, "需要先登录")
	}

	uploadDir := f.base.cfg.UploadDir
	removedDir := filepath.Join(uploadDir, "removed")
	if err := os.MkdirAll(removedDir, 0755); err != nil {
		f.base.log.Error().Msgf("创建删除文件目录异常: %v", err)
		return FailRespWithMsg(c, Fail, "创建删除文件目录异常")
	}

	// uploaded files（递归，跳过回收站目录；上传目录已按 账号/时间/正文 分层）
	uploadedFiles, err := fs_util.GetFileListRecursive(uploadDir, []string{"removed"})
	if err != nil {
		f.base.log.Error().Msgf("获取上传文件列表异常: %v", err)
		return FailRespWithMsg(c, Fail, "获取上传文件列表异常")
	}

	// add prefix /upload/ to uploaded files
	for i, file := range uploadedFiles {
		uploadedFiles[i] = fmt.Sprintf("/upload/%s", file)
	}

	// if no uploaded files, return success
	if len(uploadedFiles) == 0 {
		return SuccessResp(c, h{
			"num": 0,
		})
	}

	// used files
	usedFiles := make([]string, 0)

	// memo imgs
	memoImgFiles := make([]string, 0)
	f.base.db.Model(&db.Memo{}).Where("imgs is not null and imgs != ''").Pluck("imgs", &memoImgFiles)
	for _, file := range memoImgFiles {
		files := strings.Split(file, ",")
		for _, file := range files {
			if strings.HasPrefix(file, "/upload/") {
				usedFiles = append(usedFiles, file)

				// add thumb filename to used files
				ext := filepath.Ext(file)
				filenameWithoutExt := strings.TrimSuffix(file, ext)
				thumbFilename := fmt.Sprintf("%s_thumb%s", filenameWithoutExt, ext)
				usedFiles = append(usedFiles, thumbFilename)

				// v60：实况短片是「图片的附件」，图片还在用就跟着一起留下。
				// 少了这一行，点一次「清理未使用文件」会把所有实况短片搬进 removed，
				// 照片还在、却再也动不了了。
				usedFiles = append(usedFiles, liveVideoSuffixFor(file))
			}
		}
	}

	// memo video
	memoVideoFiles := make([]string, 0)
	f.base.db.Model(&db.Memo{}).Where("ext->>'video.value' is not null and ext->>'video.value' != ''").Pluck("ext->>'video.value'", &memoVideoFiles)
	for _, file := range memoVideoFiles {
		if strings.HasPrefix(file, "/upload/") {
			usedFiles = append(usedFiles, file)
		}
	}

	// sys config favicon
	if sysConfigVo.Favicon != "" && strings.HasPrefix(sysConfigVo.Favicon, "/upload/") {
		usedFiles = append(usedFiles, sysConfigVo.Favicon)
	}

	// user avatar url
	userAvatarFiles := make([]string, 0)
	f.base.db.Model(&db.User{}).Where("avatarUrl is not null and avatarUrl != ''").Pluck("avatarUrl", &userAvatarFiles)
	for _, file := range userAvatarFiles {
		if strings.HasPrefix(file, "/upload/") {
			usedFiles = append(usedFiles, file)
		}
	}

	// user cover url
	userCoverFiles := make([]string, 0)
	f.base.db.Model(&db.User{}).Where("coverUrl is not null and coverUrl != ''").Pluck("coverUrl", &userCoverFiles)
	for _, file := range userCoverFiles {
		if strings.HasPrefix(file, "/upload/") {
			usedFiles = append(usedFiles, file)
		}
	}

	// unused files
	unusedFiles := make([]string, 0)
	for _, file := range uploadedFiles {
		if !slices.Contains(usedFiles, file) {
			unusedFiles = append(unusedFiles, file)
		}
	}

	// move unused files to removed dir
	for _, filePath := range unusedFiles {
		if filePath == "" || !strings.HasPrefix(filePath, "/upload/") {
			continue
		}

		filename := strings.TrimPrefix(filePath, "/upload/")
		dst := filepath.Join(removedDir, filename)
		// 结构化目录后目标是多层路径，必须先建父目录，否则 Rename 会因父目录不存在而失败
		if err := os.MkdirAll(filepath.Dir(dst), 0755); err != nil {
			f.base.log.Error().Msgf("创建回收目录失败: %v, 文件: %s", err, filename)
			continue
		}
		if err := os.Rename(filepath.Join(uploadDir, filepath.FromSlash(filename)), dst); err != nil {
			f.base.log.Error().Msgf("移动无用文件失败: %v, 文件: %s", err, filename)
		}
	}

	return SuccessResp(c, h{
		"num": len(unusedFiles),
	})
}

type PreSignedReq struct {
	ContentType string `json:"contentType,omitempty"` //图片mime类型
}

type s3PresignedResp struct {
	PreSignedUrl string `json:"preSignedUrl,omitempty"` //S3预签名上传地址
	ImageUrl     string `json:"imageUrl,omitempty"`     //实际的图片地址
}

// S3PreSigned godoc
//
//	@Tags		File
//	@Summary	S3预签名
//	@Accept		json
//	@Produce	json
//	@Param		object		body		PreSignedReq	true	"S3预签名"
//	@Param		x-api-token	header		string			true	"登录TOKEN"
//	@Success	200			{object}	s3PresignedResp
//	@Router		/api/file/s3PreSigned [post]
func (f FileHandler) S3PreSigned(c echo.Context) error {
	var (
		req         PreSignedReq
		sysConfig   db.SysConfig
		sysConfigVo vo.FullSysConfigVO
	)
	if err := c.Bind(&req); err != nil {
		return FailResp(c, ParamError)
	}

	if err := f.base.db.First(&sysConfig).Error; errors.Is(err, gorm.ErrRecordNotFound) {
		return FailResp(c, Fail)
	}

	if err := json.Unmarshal([]byte(sysConfig.Content), &sysConfigVo); err != nil {
		f.base.log.Error().Msgf("无法反序列化系统配置, %s", err)
		return FailRespWithMsg(c, Fail, err.Error())
	}

	cfg, err := config.LoadDefaultConfig(
		context.TODO(),
		config.WithRegion(sysConfigVo.S3.Region),
		config.WithEndpointResolver(
			aws.EndpointResolverFunc(
				func(service, region string) (aws.Endpoint, error) {
					return aws.Endpoint{URL: sysConfigVo.S3.Endpoint}, nil
				},
			),
		),
		config.WithCredentialsProvider(
			credentials.NewStaticCredentialsProvider(
				sysConfigVo.S3.AccessKey,
				sysConfigVo.S3.SecretKey,
				"",
			),
		),
	)
	if err != nil {
		f.base.log.Error().Msgf("无法加载SDK配置, %s", err)
		return FailRespWithMsg(c, Fail, err.Error())
	}

	client := s3.NewFromConfig(cfg)
	presignedClient := s3.NewPresignClient(client)

	key := fmt.Sprintf(
		"moments/%s/%s",
		time.Now().Format("2006/01/02"),
		strings.ReplaceAll(uuid.NewString(), "-", ""),
	)
	presignedResult, err := presignedClient.PresignPutObject(
		context.TODO(),
		&s3.PutObjectInput{
			Bucket:      aws.String(sysConfigVo.S3.Bucket),
			Key:         aws.String(key),
			ContentType: aws.String(req.ContentType),
		},
		func(opts *s3.PresignOptions) {
			opts.Expires = time.Minute * 5
		},
	)

	if err != nil {
		f.base.log.Error().Msgf("无法获取预签名URL, %s", err)
		return FailRespWithMsg(c, Fail, fmt.Sprintf("无法获取预签名URL, %s", err))
	}

	return SuccessResp(
		c,
		s3PresignedResp{
			PreSignedUrl: presignedResult.URL,
			ImageUrl:     fmt.Sprintf("%s/%s", sysConfigVo.S3.Domain, key),
		},
	)
}

/**
 * discardDraftReq 丢弃草稿上传的请求体。
 *
 * Paths 里放的是上传接口返回的 /upload/... 地址（也可能是一整个目录下的文件）。
 * 只删「没有任何朋友圈引用」的那些 —— 编辑已有朋友圈时，state.imgs 里同时混着
 * 已经发布的旧图和这次新传的图，一刀切会把线上那条变成裂图。
 */
type discardDraftReq struct {
	Paths []string `json:"paths"`
}

// DiscardDraft godoc
//
//	@Tags		File
//	@Summary	丢弃编辑中尚未发布的上传文件（取消编辑 / 清空时调用）
//	@Accept		json
//	@Produce	json
//	@Success	200
//	@Router		/api/file/discard [post]
func (f FileHandler) DiscardDraft(c echo.Context) error {
	if ctx, ok := c.(CustomContext); ok && ctx.CurrentUser() == nil {
		return FailRespWithMsg(c, Fail, "需要先登录")
	}

	var req discardDraftReq
	if err := json.NewDecoder(c.Request().Body).Decode(&req); err != nil || len(req.Paths) == 0 {
		// 没有要删的就当成功：前端是"顺手通知一声"，不该弹错误
		return SuccessResp(c, h{"removed": 0})
	}

	// v34：上传完就取消的图/视频，目录名是「无标题_时分秒」。
	// 以前没人管，用户点取消之后文件永远留在 data/upload 里，
	// 文件管理器里就是一串「未命名 + 时间」的空壳文件夹。
	// 现在由前端在「返回 / 清空」时把这次选过的路径发过来，这里按引用判断后删掉。
	ref := allReferencedFiles(f.base.db)
	removed := 0
	for _, p := range req.Paths {
		rel, ok := resolveUploadRel(p)
		if !ok {
			continue
		}
		rel = filepath.ToSlash(rel)
		if ref[rel] {
			continue // 已被某条朋友圈引用（编辑旧内容），保留
		}
		full := filepath.Join(f.base.cfg.UploadDir, filepath.FromSlash(rel))
		if !fs_util.Exists(full) {
			continue
		}
		if err := os.Remove(full); err == nil {
			removed++
		} else {
			f.base.log.Warn().Msgf("丢弃草稿文件失败: %s, %v", full, err)
		}
		// 缩略图跟着一起删
		if thumb := thumbPathOf(full); fs_util.Exists(thumb) {
			_ = os.Remove(thumb)
		}
	}
	if removed > 0 {
		// 空掉的「无标题_时分秒」目录顺手收掉
		pruneEmptyDirs(f.base.log, f.base.cfg.UploadDir)
		f.base.log.Info().Msgf("丢弃草稿上传文件 %d 个", removed)
	}
	return SuccessResp(c, h{"removed": removed})
}
