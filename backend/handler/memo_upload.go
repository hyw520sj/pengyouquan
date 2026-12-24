package handler

import (
	"encoding/json"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/kingwrcy/moments/db"
	fs_util "github.com/kingwrcy/moments/util"
)

// 上传文件在 URL 里的前缀，和 file.go 里拼接的保持一致
const uploadURLPrefix = "/upload/"

/*
relocateMemoUploads 把这条朋友圈引用到的上传文件，挪到「发布时间」对应的日期目录里。

为什么需要：
	图片是在编辑页上传的，那一刻用户可能还没点日历选发布时间，
	文件就先按「上传当天」落了盘。等点保存时才知道真正的发布时间
	（可能是去年某天，也可能是下周的预发布），这时目录已经错了。
	把文件补挪过去，目录结构和 memo 才对得上 ——
	换容器、导数据、按目录一条一条恢复时才靠得住。

返回值（v28 新增）：
	搬走之后**留在原地的旧副本绝对路径**。以前刻意不删（怕误删别的朋友圈共用的图），
	结果 upload 里同时存在「无标题_xxx」和「正文前10字」两个目录，各放一份同样的图 ——
	用户看到的就是"发一条朋友圈多出两个文件夹"。
	现在把旧路径带回去，等 memo 存好、引用更新完，再查一次引用：
	确实没人用了就删掉，还被人用着就留着（宁多占空间，不裂图）。

保守原则（重要）：
  - 日期这三段一定按发布时间对齐。
  - 最后一级目录名只在「还是占位名（无标题_xxx）」时才升级成正文名。
    已经是正文名的目录不再动，所以用户编辑老朋友圈改个错别字，
    不会把整个目录搬一遍，也不会越改越多副本。
  - 只处理正好五段、且第 2~4 段能解析成日期的目录
    （= 我们自己生成的 <账号>/<年>/<月>/<日>/<名字>），
    _avatar、_cover、_misc、removed 这类一律不碰。
  - 源文件不存在（被清理过）就原样保留引用，不改库。
  - 目标位置已经有同名文件（同一张图，sha256 同名）就不再复制。
*/
func (m MemoHandler) relocateMemoUploads(memo *db.Memo) []string {
	var stale []string
	if memo == nil {
		return stale
	}

	// 注意：这里不能判 memo.Id <= 0 直接返回。
	// 新建朋友圈时 Id 要等 Save 之后才有值，而本函数正是在 Save 之前调的
	// （要先把路径改对再落库）。新建恰恰是最需要归档的场景。

	at := time.Now()
	if memo.CreatedAt != nil {
		at = *memo.CreatedAt
	}

	// 目标末级目录名。有正文就用正文前 10 个字（和上传时 uploadRelDirFor 完全一致）；
	// 没正文就留空，表示「不改名」，保持 无标题_时分秒。
	wantLeaf := ""
	if name := memoFolderName(memo.Content); name != fallbackTitle {
		wantLeaf = name
	}

	// 图片：imgs 是逗号分隔的路径列表
	if memo.Imgs != "" {
		parts := strings.Split(memo.Imgs, ",")
		for i, p := range parts {
			moved, old := m.moveUploadTo(p, at, wantLeaf)
			parts[i] = moved
			if old != "" {
				stale = append(stale, old)
			}
		}
		memo.Imgs = strings.Join(parts, ",")
	}

	// 视频：ext 里的 video.value
	if memo.Ext != "" {
		var old string
		memo.Ext, old = m.moveVideoInExt(memo.Ext, at, wantLeaf)
		if old != "" {
			stale = append(stale, old)
		}

		// 视频封面帧（v39 自动生成的 video.poster）必须跟着视频一起走。
		//
		// 【v42 修】以前只搬 value 不搬 poster：视频被归档到「正文前10字」目录，
		// 封面却留在上传时那个「无标题_xxx」目录里。用户看到的就是
		// 「发一条带视频的朋友圈，多冒出一个未命名文件夹，里面只有一张图」。
		var oldPoster string
		memo.Ext, oldPoster = m.movePosterInExt(memo.Ext, at, wantLeaf)
		if oldPoster != "" {
			stale = append(stale, oldPoster)
		}
	}
	return stale
}

// moveVideoInExt 只对 ext 里的视频路径做替换，返回（新的 ext, 旧的绝对路径）。
//
// 这里刻意用「按引号包裹的字符串替换」而不是反序列化再序列化：
// ext 是一个松散的 JSON 对象，来回 marshal 会把数字精度、字段顺序都改掉，
// 没必要为了改一个路径去动整个结构。路径里的字符都被 plainSegment 收窄过，
// 不会出现需要在 JSON 里转义的 & < >。
func (m MemoHandler) moveVideoInExt(ext string, at time.Time, wantLeaf string) (string, string) {
	got := extVideoValue(ext)
	if got == "" {
		return ext, ""
	}
	moved, old := m.moveUploadTo(got, at, wantLeaf)
	if moved == got {
		return ext, ""
	}
	return strings.ReplaceAll(ext, `"`+got+`"`, `"`+moved+`"`), old
}

// movePosterInExt 只对 ext 里的 video.poster 路径做替换，返回（新的 ext, 旧的绝对路径）。
//
// 和 moveVideoInExt 完全同构，单独拆出来是因为两个字段要各自判断：
// 封面可能压根没生成（旧视频、抓帧失败），也可能已经是外链。
func (m MemoHandler) movePosterInExt(ext string, at time.Time, wantLeaf string) (string, string) {
	got := extVideoPoster(ext)
	if got == "" {
		return ext, ""
	}
	moved, old := m.moveUploadTo(got, at, wantLeaf)
	if moved == got {
		return ext, ""
	}
	return strings.ReplaceAll(ext, `"`+got+`"`, `"`+moved+`"`), old
}

// moveUploadToDir 把一个站内上传文件挪到**指定的相对目录**，返回（新路径, 旧文件绝对路径）。
//
// 和 moveUploadTo 的区别：这里不重新推导日期和正文名，目标目录由调用方直接给。
// 用途是「封面跟着视频走」—— 补封面时前端拿不到正文和发布时间，只能按场景落到
// 「无标题」目录，而视频早已归档在正文名目录里，只能以视频所在目录为准去对齐。
//
// 同目录、非站内路径、源文件不存在，一律返回空串表示「不用改」。
func (m MemoHandler) moveUploadToDir(rel string, targetDirRel string) (string, string) {
	raw := strings.TrimSpace(rel)
	if !strings.HasPrefix(raw, uploadURLPrefix) {
		return "", ""
	}

	relPath := strings.TrimPrefix(raw, uploadURLPrefix)
	dir := path.Dir(relPath)
	if dir == "." || dir == "" {
		return "", ""
	}

	targetDir := strings.Trim(path.Clean("/"+strings.TrimSpace(targetDirRel)), "/")
	if targetDir == "" || targetDir == dir {
		return "", ""
	}

	name := path.Base(relPath)
	if name == "" || name == "." {
		return "", ""
	}

	root := m.base.cfg.UploadDir
	src := filepath.Join(root, filepath.FromSlash(relPath))
	dst := filepath.Join(root, filepath.FromSlash(path.Join(targetDir, name)))

	if !fs_util.Exists(src) {
		return "", ""
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0755); err != nil {
		m.base.log.Error().Msgf("对齐封面目录时创建目录失败: %v, 目标: %s", err, dst)
		return "", ""
	}
	if !fs_util.Exists(dst) {
		if err := copyFile(src, dst); err != nil {
			m.base.log.Error().Msgf("对齐封面目录失败: %v, %s -> %s", err, src, dst)
			return "", ""
		}
	}
	// 缩略图跟着走（存在才处理）
	m.copyThumbToDate(src, dst)

	// v60：实况短片也要跟着走，否则「改名归档」之后图还在、实况没了
	m.copyLiveToDate(src, dst)

	return uploadURLPrefix + path.Join(targetDir, name), src
}

// moveUploadTo 判断单个上传路径要不要挪（日期 / 末级目录名），需要就挪。
// 返回（最终路径, 需要事后清理的旧文件绝对路径；没搬动时为 ""）。
// 任何一步出错都原样返回 rel，绝不把引用改坏。
func (m MemoHandler) moveUploadTo(rel string, at time.Time, wantLeaf string) (string, string) {
	raw := strings.TrimSpace(rel)
	if !strings.HasPrefix(raw, uploadURLPrefix) {
		return rel, "" // 空串 / 外链 / data: 都不管
	}

	relPath := strings.TrimPrefix(raw, uploadURLPrefix)
	dir := path.Dir(relPath)
	if dir == "." || dir == "" {
		return rel, "" // 老数据直接躺在 upload 根目录下，不冒险动
	}

	account, leaf, _, ok := isMemoUploadDir(dir)
	if !ok {
		return rel, "" // 不是我们生成的目录结构
	}

	// 末级目录名：只把「无标题_xxx」这种占位名升级成正文名。
	// 已经是正文名的目录保持不动，避免用户改一个错别字就把整个目录搬一遍。
	targetLeaf := leaf
	if wantLeaf != "" && wantLeaf != leaf && strings.HasPrefix(leaf, fallbackTitle) {
		targetLeaf = wantLeaf
	}

	if dirDateMatches(dir, at) && targetLeaf == leaf {
		return rel, "" // 目录已经对了，一个字节都不碰
	}

	name := path.Base(relPath)
	if name == "" || name == "." {
		return rel, ""
	}

	newDirRel := path.Join(account, at.Format("2006"), at.Format("01"), at.Format("02"), targetLeaf)

	root := m.base.cfg.UploadDir
	src := filepath.Join(root, filepath.FromSlash(relPath))
	dst := filepath.Join(root, filepath.FromSlash(path.Join(newDirRel, name)))

	if !fs_util.Exists(src) {
		// 文件已经不在了（被「清理未使用文件」搬走过），
		// 这时候改库只会让人更困惑，原样保留
		return rel, ""
	}

	if err := os.MkdirAll(filepath.Dir(dst), 0755); err != nil {
		m.base.log.Error().Msgf("归档上传文件时创建目录失败: %v, 目标: %s", err, dst)
		return rel, ""
	}

	if !fs_util.Exists(dst) {
		if err := copyFile(src, dst); err != nil {
			m.base.log.Error().Msgf("归档上传文件失败: %v, %s -> %s", err, src, dst)
			return rel, ""
		}
	}

	// 缩略图跟着走（存在才处理）
	m.copyThumbToDate(src, dst)

	// v60：实况短片也要跟着走（同上）
	m.copyLiveToDate(src, dst)

	// 源文件交给调用方（SaveMemo）在库更新完之后按引用决定删不删。
	return uploadURLPrefix + path.Join(newDirRel, name), src
}

/**
 * purgeStaleUploads 归档搬家之后，清掉留在原地的旧副本（v28）。
 *
 * 时机很关键：必须在 memo 已经 Save 之后调 —— 那时新路径才写进库里，
 * allReferencedFiles 才不会把旧路径当成"还在用"。
 * 同一张图（文件名是内容 sha256）如果还被别的朋友圈引用着，purgeFiles 会跳过它。
 */
func purgeStaleUploads(base BaseHandler, stale []string) {
	if len(stale) == 0 {
		return
	}
	ref := allReferencedFiles(base.db)
	files := make([]string, 0, len(stale)*3)
	for _, f := range stale {
		files = append(files, f)
		if t := thumbPathOf(f); fs_util.Exists(t) {
			files = append(files, t)
		}
		// v60：实况短片是同名附件，原图没人用了它也没人用。
		// 这里只把路径交上去，真正删不删仍由 purgeFiles 查引用决定。
		if lv := liveVideoPathOf(f); fs_util.Exists(lv) {
			files = append(files, lv)
		}
	}
	removed, skipped := purgeFiles(base.log, base.cfg.UploadDir, files, ref)
	pruneEmptyDirs(base.log, base.cfg.UploadDir)
	if removed > 0 || skipped > 0 {
		base.log.Info().Msgf("归档搬家后清理旧副本 %d 个, 保留 %d 个(仍被引用)", removed, skipped)
	}
}

// copyThumbToDate 把 <名字>_thumb<后缀> 一起复制过去。
func (m MemoHandler) copyThumbToDate(srcFull, dstFull string) {
	srcThumb := thumbPathOf(srcFull)
	if !fs_util.Exists(srcThumb) {
		return
	}
	dstThumb := thumbPathOf(dstFull)
	if fs_util.Exists(dstThumb) {
		return
	}
	if err := copyFile(srcThumb, dstThumb); err != nil {
		m.base.log.Error().Msgf("归档缩略图失败: %v, %s -> %s", err, srcThumb, dstThumb)
	}
}

// copyLiveToDate 把实况短片 <名字>.live.mp4 一起复制过去（v60）。
//
// 和缩略图同一个道理：归档时只搬原图，短片会留在旧目录，
// 前端按「新图旁边有没有 .live.mp4」判断，找不到就当普通图 ——
// 用户看到的就是"编辑过一次，实况就没了"。
func (m MemoHandler) copyLiveToDate(srcFull, dstFull string) {
	srcLive := liveVideoPathOf(srcFull)
	if !fs_util.Exists(srcLive) {
		return
	}
	dstLive := liveVideoPathOf(dstFull)
	if fs_util.Exists(dstLive) {
		return
	}
	if err := copyFile(srcLive, dstLive); err != nil {
		m.base.log.Error().Msgf("归档实况短片失败: %v, %s -> %s", err, srcLive, dstLive)
	}
}

// thumbPathOf a/b/xxx.jpg -> a/b/xxx_thumb.jpg（和 file.go 生成缩略图的规则一致）
func thumbPathOf(p string) string {
	ext := filepath.Ext(p)
	return strings.TrimSuffix(p, ext) + "_thumb" + ext
}

// copyFile 复制文件（src 保留）。
// 之前用过 os.Rename，但跨设备会失败，而且我们本来就不打算删源，复制更直白。
func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	out, err := os.Create(dst)
	if err != nil {
		return err
	}

	if _, err = io.Copy(out, in); err != nil {
		out.Close()
		_ = os.Remove(dst)
		return err
	}
	if err = out.Close(); err != nil {
		_ = os.Remove(dst)
		return err
	}
	return nil
}

// extVideoPoster 从 ext JSON 里挖出 video.poster（v39 自动生成的封面帧）。
//
// 单独一个函数是为了「清理朋友圈」时能把封面图也算作被引用 ——
// 否则封面只存在 ext 里、不在 imgs 里，清理会把它当孤儿文件删掉，
// 表现就是清理一次之后所有视频封面全裂。
func extVideoPoster(ext string) string {
	if ext == "" {
		return ""
	}
	var parsed struct {
		Video struct {
			Poster string `json:"poster"`
		} `json:"video"`
	}
	if err := json.Unmarshal([]byte(ext), &parsed); err != nil {
		return ""
	}
	return strings.TrimSpace(parsed.Video.Poster)
}

// extVideoValue 从 ext JSON 里挖出 video.value，解析不出来就返回空串。
func extVideoValue(ext string) string {
	if ext == "" {
		return ""
	}
	var parsed struct {
		Video struct {
			Value string `json:"value"`
		} `json:"video"`
	}
	if err := json.Unmarshal([]byte(ext), &parsed); err != nil {
		return ""
	}
	return strings.TrimSpace(parsed.Video.Value)
}
