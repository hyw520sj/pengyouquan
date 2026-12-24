package handler

import (
	"io/fs"
	"path/filepath"
	"strings"

	"github.com/labstack/echo/v4"

	fs_util "github.com/kingwrcy/moments/util"
)

/*
 * 补抽实况短片（v62）。
 *
 * 为什么需要：短片只在**上传那一刻**被抽出来。v60 的判定算法有 bug
 * （用「最后一个 FF D9」当 JPEG 结尾，真机 mdat 里的伪 EOI 会把它带偏），
 * 所以 v60/v61 期间上传的实况照片一个短片都没抽出来，库里 .live.mp4 数量为 0。
 * 算法修好之后，老图还需要一次性的重扫。
 *
 * 只扫 .jpg/.jpeg；已有 <同名>.live.mp4 的跳过，所以重复调用是安全的（幂等）。
 * 抽不出来不算失败 —— 绝大多数图本来就是普通照片。
 */
func (b BackupHandler) RebuildLivePhotos(c echo.Context) error {
	ctx := c.(CustomContext)
	if !ctx.IsAdmin() {
		return FailRespWithMsg(c, Fail, "没有权限")
	}

	root := b.base.cfg.UploadDir
	if root == "" {
		return FailRespWithMsg(c, Fail, "上传目录未配置")
	}

	var (
		scanned   int
		extracted int
		skipped   int
		failed    int
		addedByte int64
		errList   []string
	)

	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil // 单个目录读不了不影响整体
		}
		if d.IsDir() {
			return nil
		}
		switch strings.ToLower(filepath.Ext(p)) {
		case ".jpg", ".jpeg":
		default:
			return nil
		}
		scanned++

		if fs_util.Exists(liveVideoPathOf(p)) {
			skipped++
			return nil
		}

		n, err := extractLivePhoto(p)
		if err != nil {
			failed++
			if len(errList) < 20 {
				errList = append(errList, filepath.Base(p)+": "+err.Error())
			}
			return nil
		}
		if n > 0 {
			extracted++
			addedByte += n
		}
		return nil
	})
	if err != nil {
		return FailRespWithMsg(c, Fail, "扫描失败: "+err.Error())
	}

	return SuccessResp(c, map[string]any{
		"dir":       root,
		"scanned":   scanned,
		"extracted": extracted,
		"skipped":   skipped,
		"failed":    failed,
		"bytes":     addedByte,
		"errors":    errList,
	})
}
