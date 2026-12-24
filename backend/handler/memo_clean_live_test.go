package handler

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/kingwrcy/moments/db"
	"github.com/kingwrcy/moments/vo"
	"github.com/rs/zerolog"
	"gorm.io/gorm"
)

/*
 * v60 回归：实况照片的 .live.mp4 必须被两个「文件收集器」看见。
 *
 * 背景（真实触发路径）：
 *   管理员在「清理朋友圈」里勾上「清扫未引用文件」→ sweepOrphanFiles 是 os.Remove 硬删。
 *   只要 allReferencedFiles 里没有 .live.mp4，这些短片就全部被当成孤儿文件删掉，
 *   而朋友圈里的图、缩略图、liveUrl 都还在 —— 前端「实况」按钮还在，点下去黑屏。
 *   24 小时保护期挡不住，它保护的是「刚传的文件」，积压的实况迟早会被扫到。
 *
 * 另一条：删单条朋友圈时会走 addUploadFile 收集「该删的文件」。
 *   漏掉 .live.mp4 的后果是每次删带实况的朋友圈都留一个孤儿短片，越积越多。
 */

func newCleanTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	g, err := gorm.Open(sqlite.Open("file:" + t.Name() + "?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatalf("打开内存库失败: %v", err)
	}
	if err := g.AutoMigrate(&db.Memo{}, &db.User{}); err != nil {
		t.Fatalf("建表失败: %v", err)
	}
	return g
}

func TestAddUploadFileIncludesLiveClip(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "demo", "2026", "11", "23", "测试")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	img := filepath.Join(dir, "abc.jpg")
	thumb := filepath.Join(dir, "abc_thumb.jpg")
	live := filepath.Join(dir, "abc.live.mp4")
	for _, p := range []string{img, thumb, live} {
		if err := os.WriteFile(p, []byte("x"), 0644); err != nil {
			t.Fatal(err)
		}
	}

	set := map[string]bool{}
	addUploadFile(set, root, "/upload/demo/2026/11/23/测试/abc.jpg")

	for _, p := range []string{img, thumb, live} {
		if !set[p] {
			t.Errorf("期望被收进「要删的文件」里，但漏了: %s", p)
		}
	}
}

func TestAllReferencedFilesIncludesLiveClip(t *testing.T) {
	g := newCleanTestDB(t)
	showType := int32(1)
	if err := g.Create(&db.Memo{
		Imgs:     "/upload/demo/2026/11/23/测试/abc.jpg",
		Content:  "带实况的图",
		UserId:   1,
		ShowType: &showType,
	}).Error; err != nil {
		t.Fatalf("插入朋友圈失败: %v", err)
	}

	ref := allReferencedFiles(g)

	for _, want := range []string{
		"demo/2026/11/23/测试/abc.jpg",
		"demo/2026/11/23/测试/abc_thumb.jpg",
		"demo/2026/11/23/测试/abc.live.mp4", // 这一条就是 v60 漏掉的
	} {
		if !ref[want] {
			t.Errorf("期望算「还在被引用」但漏了: %s", want)
		}
	}
}

func TestSweepOrphanFilesKeepsLiveClip(t *testing.T) {
	g := newCleanTestDB(t)
	root := t.TempDir()
	rel := "demo/2026/11/23/测试"
	dir := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}

	// 三件套：原图、缩略图、实况短片，都做成「很久以前」，越过 24h 保护期
	old := time.Now().Add(-72 * time.Hour)
	paths := map[string]string{
		"img":   filepath.Join(dir, "abc.jpg"),
		"thumb": filepath.Join(dir, "abc_thumb.jpg"),
		"live":  filepath.Join(dir, "abc.live.mp4"),
		"orph":  filepath.Join(dir, "nobody.jpg"), // 真正的孤儿，应该被扫掉
	}
	for _, p := range paths {
		if err := os.WriteFile(p, []byte("x"), 0644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, old, old); err != nil {
			t.Fatal(err)
		}
	}

	showType := int32(1)
	if err := g.Create(&db.Memo{
		Imgs: "/upload/" + rel + "/abc.jpg", Content: "x",
		UserId: 1, ShowType: &showType,
	}).Error; err != nil {
		t.Fatal(err)
	}

	sweepOrphanFiles(zerolog.Nop(), root, allReferencedFiles(g))

	for _, k := range []string{"img", "thumb", "live"} {
		if _, err := os.Stat(paths[k]); err != nil {
			t.Errorf("%s 被误删了: %s", k, paths[k])
		}
	}
	if _, err := os.Stat(paths["orph"]); !os.IsNotExist(err) {
		t.Errorf("真孤儿文件应该被扫掉，但还在: %s", paths["orph"])
	}
}

// 管理员删一条单人朋友圈时，短片要跟着原图一起走（不能只剩 jpg）。
func TestPurgeDeletedMemoFilesRemovesLiveClip(t *testing.T) {
	g := newCleanTestDB(t)
	root := t.TempDir()
	dir := filepath.Join(root, "demo", "2026", "11", "23", "测试")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	img := filepath.Join(dir, "abc.jpg")
	live := filepath.Join(dir, "abc.live.mp4")
	for _, p := range []string{img, live} {
		if err := os.WriteFile(p, []byte("x"), 0644); err != nil {
			t.Fatal(err)
		}
	}

	base := BaseHandler{cfg: &vo.AppConfig{UploadDir: root}, log: zerolog.Nop(), db: g}
	purgeDeletedMemoFiles(base, db.Memo{
		Id:  9,
		Imgs: "/upload/demo/2026/11/23/测试/abc.jpg",
	})

	for _, p := range []string{img, live} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Errorf("删朋友圈时期望一起删掉，但还在: %s", p)
		}
	}
}
