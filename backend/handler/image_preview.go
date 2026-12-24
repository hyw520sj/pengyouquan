package handler

// 「大图默认加载压缩版」的预览图端点。
//
// 背景：走 frp 中转 + 家宽上行时，一张 5MB 的原图要传十几秒，
// 而国内手机屏根本用不上原始分辨率以上的像素密度 —— 用户只要
// 「看着差不多、别卡」。所以点开大图时默认加载这里产出的预览图：
//
//   · 分辨率保持原图不变（用户 2026-10-31 明确要求，不要缩小）
//   · JPEG 质量压到 20，体积通常是原图的 8%~20%
//   · 第一次访问时按需生成并落盘，之后直接吐文件，不再解码
//
// 原始文件一个字节都不动 —— 用户点「查看原图」时前端换成原图地址，
// 保存也就自然存的是原图（MediaSaveDialog 取的是 img.currentSrc）。
//
// 缓存目录刻意放在 upload 目录的**同级** `preview/`：
// memo_clean.go 的孤儿文件清理是扫 upload 目录的，放里面会被当成垃圾删掉。
//
// 只处理 JPEG / WEBP / BMP / TIFF 这类照片格式。PNG、GIF 不生成预览：
// PNG 多是截图和带透明的图，压到 q20 文字会糊，GIF 动图转 JPEG 直接变静图。

import (
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"

	fs_util "github.com/kingwrcy/moments/util"

	"github.com/disintegration/imaging"
	"github.com/labstack/echo/v4"

	// 注册 WebP 解码器：imaging 自己没挂 webp，不引这一行
	// .webp 会直接 image: unknown format（v40 第一次自测就是这么翻的）
	_ "golang.org/x/image/webp"
)

// previewJPEGQuality 预览图质量。用户要的是「1M 左右、看着不糊」，
// q20 基本能把 5MB 的直出照片压到 600KB~1.2MB。
const previewJPEGQuality = 20

// previewSem 限制同时解码的图片数。一张 1200 万像素的照片解码后
// 光 RGBA 就要 ~48MB，NAS 是四核 Celeron，并发放开容易直接 OOM。
var previewSem = make(chan struct{}, 2)

// maxPreviewPixels 超过这个像素数（约 3000 万，全景图/扫描件级别）就不生成预览，
// 直接把原图给出去 —— 解码一次要几百 MB，宁可慢一点也不要让服务被 OOM 杀掉。
const maxPreviewPixels = 30_000_000

var errPreviewTooLarge = errors.New("image too large for preview")

// previewableExt 允许生成预览的扩展名（小写，含点）
var previewableExt = map[string]bool{
	".jpg":  true,
	".jpeg": true,
	".webp": true,
	".bmp":  true,
	".tif":  true,
	".tiff": true,
}

// previewCacheDir 预览图缓存目录：<上传目录的父目录>/preview
func (m MemoHandler) previewCacheDir() string {
	return filepath.Join(filepath.Dir(m.base.cfg.UploadDir), "preview")
}

// PreviewImage 输出大图预览（原分辨率 + JPEG q20），未命中时按需生成
//
//	@Tags     Memo
//	@Summary  图片预览（压缩版）
//	@Param    path path string true "以 /preview/upload/ 开头的原始图片路径"
//	@Router   /preview/* [get]
func (m MemoHandler) PreviewImage(c echo.Context) error {
	// /preview/upload/2026/10/31/xxx.jpg → upload/2026/10/31/xxx.jpg
	raw := strings.TrimPrefix(c.Param("*"), "/")
	if !strings.HasPrefix(raw, "upload/") {
		return c.NoContent(http.StatusNotFound)
	}
	// 回跳地址保持原样的百分号编码（文件名里有中文，浏览器只认编码后的形式）
	originURL := "/" + raw

	// Echo 不会帮我们解码路径参数，中文文件名要自己解
	rel, uerr := url.PathUnescape(strings.TrimPrefix(raw, "upload/"))
	if uerr != nil {
		return c.Redirect(http.StatusFound, originURL)
	}
	rel = path.Clean(rel)
	// 路径穿越：Clean 之后还带 .. 一律拒掉
	if rel == "." || rel == ".." || strings.HasPrefix(rel, "../") {
		return c.NoContent(http.StatusBadRequest)
	}

	if !previewableExt[strings.ToLower(path.Ext(rel))] {
		return c.Redirect(http.StatusFound, originURL)
	}

	src := filepath.Join(m.base.cfg.UploadDir, filepath.FromSlash(rel))
	srcInfo, err := os.Stat(src)
	if err != nil || srcInfo.IsDir() {
		return c.Redirect(http.StatusFound, originURL)
	}

	cacheDir := m.previewCacheDir()
	sum := sha1.Sum([]byte(rel))
	base := hex.EncodeToString(sum[:])
	dst := filepath.Join(cacheDir, base+".jpg")
	skipMark := filepath.Join(cacheDir, base+".orig")

	// 压缩后反而更大（本来就是小图/已压过）就记住「用原图」，别每次都白算一遍
	if fs_util.Exists(skipMark) {
		return c.Redirect(http.StatusFound, originURL)
	}

	if fi, err := os.Stat(dst); err == nil && !fi.ModTime().Before(srcInfo.ModTime()) {
		return m.servePreview(c, dst)
	}

	if err := m.buildPreview(src, dst); err != nil {
		m.base.log.Warn().Msgf("生成预览图失败 src=%s err=%v", src, err)
		return c.Redirect(http.StatusFound, originURL)
	}

	if fi, err := os.Stat(dst); err == nil && fi.Size() >= srcInfo.Size() {
		// 预览比原图还大，没意义：清掉缓存并打标记，之后直接给原图
		_ = os.Remove(dst)
		if f, e := os.Create(skipMark); e == nil {
			_ = f.Close()
		}
		return c.Redirect(http.StatusFound, originURL)
	}

	return m.servePreview(c, dst)
}

func (m MemoHandler) servePreview(c echo.Context, file string) error {
	f, err := os.Open(file)
	if err != nil {
		return c.NoContent(http.StatusNotFound)
	}
	defer f.Close()
	// 图片地址带内容摘要（sha1），内容不会变，可以长缓存
	c.Response().Header().Set("Cache-Control", "public, max-age=604800, immutable")
	c.Response().Header().Set("Content-Type", "image/jpeg")
	return c.Stream(http.StatusOK, "image/jpeg", f)
}

func (m MemoHandler) buildPreview(src, dst string) error {
	previewSem <- struct{}{}
	defer func() { <-previewSem }()

	// 先只读文件头拿尺寸：超大图（扫描件/全景）解码一次要几百 MB，
	// NAS 上是四核 Celeron，直接吐原图比把服务搞崩好。
	if f, err := os.Open(src); err == nil {
		cfg, _, e := image.DecodeConfig(f)
		_ = f.Close()
		if e == nil && int64(cfg.Width)*int64(cfg.Height) > maxPreviewPixels {
			return errPreviewTooLarge
		}
	}

	img, err := imaging.Open(src, imaging.AutoOrientation(true))
	if err != nil {
		return err
	}

	// 带 alpha 的图（WebP 常见）压成 JPEG 会变黑底，先铺一层白
	switch img.(type) {
	case *image.RGBA, *image.NRGBA, *image.RGBA64, *image.NRGBA64:
		img = flattenOnWhite(img)
	}

	if err := os.MkdirAll(filepath.Dir(dst), 0755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(dst), ".pv-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)

	if err := imaging.Encode(tmp, img, imaging.JPEG, imaging.JPEGQuality(previewJPEGQuality)); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	// 原子替换，避免并发读到半个文件
	if err := os.Rename(tmpName, dst); err != nil {
		return err
	}
	m.base.log.Info().Msgf("预览图已生成 %s", filepath.Base(dst))
	return nil
}

// flattenOnWhite 把带 alpha 的图铺到白底上，避免压成 JPEG 后透明区变黑
func flattenOnWhite(src image.Image) image.Image {
	b := src.Bounds()
	canvas := image.NewRGBA(b)
	draw.Draw(canvas, b, &image.Uniform{C: color.White}, image.Point{}, draw.Src)
	draw.Draw(canvas, b, src, b.Min, draw.Over)
	return canvas
}
