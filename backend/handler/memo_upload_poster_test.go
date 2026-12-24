package handler

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kingwrcy/moments/vo"
	"github.com/rs/zerolog"
)

// newTestMemoHandler 造一个只带「上传根目录」的最小 handler。
// 这些归档函数只用到 cfg.UploadDir 和 log，不需要 db / injector。
func newTestMemoHandler(t *testing.T) (MemoHandler, string) {
	t.Helper()
	root := t.TempDir()
	base := BaseHandler{
		cfg: &vo.AppConfig{UploadDir: root},
		log: zerolog.Nop(),
	}
	return MemoHandler{base: base}, root
}

// mustWrite 写文件，父目录不存在就建。
func mustWrite(t *testing.T, p string, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
		t.Fatalf("建目录失败: %v", err)
	}
	if err := os.WriteFile(p, []byte(body), 0644); err != nil {
		t.Fatalf("写文件失败: %v", err)
	}
}

func mustExist(t *testing.T, p string) {
	t.Helper()
	if _, err := os.Stat(p); err != nil {
		t.Fatalf("期望文件存在但找不到: %s (%v)", p, err)
	}
}

/*
TestMoveUploadToDir_PosterFollowsVideo 覆盖 v42 的核心修复：

	封面图上传时落到 <账号>/<年>/<月>/<日>/无标题，
	而视频在保存时已经归档到 <账号>/<年>/<月>/<日>/<正文前10字>。
	以前只搬视频不搬封面，NAS 上就多出一个「无标题」文件夹，里面只有一张封面图。
*/
func TestMoveUploadToDir_PosterFollowsVideo(t *testing.T) {
	m, root := newTestMemoHandler(t)

	srcDir := filepath.Join("demo", "2026", "11", "02", "无标题")
	dstDir := filepath.Join("demo", "2026", "11", "02", "示例相册")

	posterName := "efd415e57f0683dca43a2e946c995cb601125c2274f00600ac3180f03459fa31.jpg"
	posterFull := filepath.Join(root, srcDir, posterName)
	thumbFull := filepath.Join(root, srcDir, "efd415e57f0683dca43a2e946c995cb601125c2274f00600ac3180f03459fa31_thumb.jpg")
	mustWrite(t, posterFull, "poster-bytes")
	mustWrite(t, thumbFull, "poster-thumb-bytes")

	moved, old := m.moveUploadToDir("/upload/"+filepath.ToSlash(filepath.Join(srcDir, posterName)), filepath.ToSlash(dstDir))

	want := "/upload/" + filepath.ToSlash(filepath.Join(dstDir, posterName))
	if moved != want {
		t.Fatalf("新路径不对:\n got %s\nwant %s", moved, want)
	}
	if old == "" {
		t.Fatal("应该带回旧文件绝对路径，用于事后清理")
	}
	mustExist(t, filepath.Join(root, dstDir, posterName))
	// 缩略图必须跟着走
	mustExist(t, filepath.Join(root, dstDir, "efd415e57f0683dca43a2e946c995cb601125c2274f00600ac3180f03459fa31_thumb.jpg"))
}

// 同一个目录里就别折腾了，必须原样返回空串（调用方据此跳过写库）。
func TestMoveUploadToDir_SameDirIsNoop(t *testing.T) {
	m, root := newTestMemoHandler(t)
	dir := filepath.Join("demo", "2026", "11", "02", "正文名")
	name := "a.jpg"
	mustWrite(t, filepath.Join(root, dir, name), "x")

	if moved, old := m.moveUploadToDir("/upload/"+filepath.ToSlash(filepath.Join(dir, name)), filepath.ToSlash(dir)); moved != "" || old != "" {
		t.Fatalf("同目录不该搬动, got moved=%q old=%q", moved, old)
	}
}

// 外链 / data: / 空串一律不碰。
func TestMoveUploadToDir_NonUploadPath(t *testing.T) {
	m, _ := newTestMemoHandler(t)
	for _, p := range []string{"", "https://example.com/a.jpg", "data:image/png;base64,xxx"} {
		if moved, old := m.moveUploadToDir(p, "demo/2026/11/02/x"); moved != "" || old != "" {
			t.Fatalf("%q 不该被搬动, got moved=%q old=%q", p, moved, old)
		}
	}
}

/*
TestMovePosterInExt_RelocatesWithVideo 验证保存朋友圈时：
ext 里的 video.poster 会跟着 video.value 一起被归档到正文名目录。
*/
func TestMovePosterInExt_RelocatesWithVideo(t *testing.T) {
	m, root := newTestMemoHandler(t)

	placeHolderDir := filepath.Join("demo", "2026", "11", "01", "无标题_22点06分22秒")
	posterName := "poster123.jpg"
	mustWrite(t, filepath.Join(root, placeHolderDir, posterName), "poster")

	ext := `{"video":{"type":"online","value":"/upload/demo/2026/11/01/无标题_22点06分22秒/video.mp4","poster":"/upload/` +
		filepath.ToSlash(filepath.Join(placeHolderDir, posterName)) + `"}}`

	at := time.Date(2026, 11, 1, 12, 0, 0, 0, time.Local)
	got, old := m.movePosterInExt(ext, at, "示例标题")

	if old == "" {
		t.Fatal("应该带回旧封面路径")
	}

	var parsed struct {
		Video struct {
			Value  string `json:"value"`
			Poster string `json:"poster"`
		} `json:"video"`
	}
	if err := json.Unmarshal([]byte(got), &parsed); err != nil {
		t.Fatalf("替换后的 ext 不是合法 JSON: %v\n%s", err, got)
	}
	wantPoster := "/upload/" + filepath.ToSlash(filepath.Join("demo", "2026", "11", "01", "示例标题", posterName))
	if parsed.Video.Poster != wantPoster {
		t.Fatalf("poster 没搬对:\n got %s\nwant %s", parsed.Video.Poster, wantPoster)
	}
	// video.value 不该被这个函数动
	if parsed.Video.Value != "/upload/demo/2026/11/01/无标题_22点06分22秒/video.mp4" {
		t.Fatalf("video.value 被误改了: %s", parsed.Video.Value)
	}
	mustExist(t, filepath.Join(root, "demo", "2026", "11", "01", "示例标题", posterName))
}
