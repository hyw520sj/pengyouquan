package handler

// 联网自测：验证各音源的搜索链路和播放地址是否真的通。
//
// 默认跳过（要连外网，不适合放进 CI）。需要时这样跑：
//
//	docker run --rm -v "<backend>:/src" -w /src -e MM_NET_TEST=1 \
//	  golang:1.23.3-alpine go test ./handler -run TestMediaChain -v
//
// 这个测试的意义：八个接口的冗余链只要有一条是死的，就应该在这里暴露出来，
// 而不是等用户点了播放才发现没声音。

import (
	"os"
	"testing"
)

func TestMediaChain(t *testing.T) {
	if os.Getenv("MM_NET_TEST") == "" {
		t.Skip("需要联网，设置 MM_NET_TEST=1 才跑")
	}

	const keyword = "周杰伦"

	for _, p := range mediaPlatforms {
		items, err := searchMediaByPlatform(p, keyword, "music")
		if err != nil {
			t.Errorf("[%s/%s] 搜索失败: %v", p.Label, p.Key, err)
			continue
		}
		if len(items) == 0 {
			t.Errorf("[%s/%s] 没搜到结果", p.Label, p.Key)
			continue
		}
		first := items[0]
		t.Logf("[%s/%s] %d 条, 首条: %s - %s (id=%s server=%s cover=%v)",
			p.Label, p.Key, len(items), first.Title, first.Sub, first.ID, first.Server, first.Cover != "")

		// 每条链路都验一下播放地址，这才是"能播"的最终判据
		u, err := metingResolve(first.Server, "url", first.ID)
		if err != nil {
			t.Errorf("[%s/%s] 播放地址解析失败 (id=%s): %v", p.Label, p.Key, first.ID, err)
			continue
		}
		t.Logf("[%s/%s] 播放地址: %.120s", p.Label, p.Key, u)

		// gds / kuwo 走自建 song 信息，要确认歌名没丢
		if first.Server == "gds" || first.Server == "kuwo" {
			song := buildLocalSong("https://example.com", first.Server, first.ID)
			if song["name"] == "" {
				t.Errorf("[%s/%s] 自建 song 信息没有歌名 (id=%s)", p.Label, p.Key, first.ID)
			}
			t.Logf("[%s/%s] 自建 song: name=%v artist=%v", p.Label, p.Key, song["name"], song["artist"])
		}
	}
}

// TestGdsVipPlayable 专门验聚合音源能不能出 VIP 歌曲的直链。
// 这是"八个网易云接口都拿不到 VIP 时的终极手段"，必须能跑。
func TestGdsVipPlayable(t *testing.T) {
	if os.Getenv("MM_NET_TEST") == "" {
		t.Skip("需要联网，设置 MM_NET_TEST=1 才跑")
	}
	// 随便挑一条搜索结果的 url 看看
	items, err := searchGdsMusic("周杰伦")
	if err != nil || len(items) == 0 {
		t.Fatalf("聚合音源搜索失败: %v", err)
	}
	ok := 0
	for _, it := range items {
		if u, err := gdsResolve("url", it.ID); err == nil && u != "" {
			ok++
		}
	}
	t.Logf("聚合音源 %d 条结果里有 %d 条能给播放地址", len(items), ok)
	if ok == 0 {
		t.Errorf("聚合音源一条播放地址都给不出来")
	}
}

// TestTencentPlayable QQ 音乐的播放链路：
// 免费歌走官方 vkey，VIP 歌走聚合音源跨库兜底，两条都不能空
func TestTencentPlayable(t *testing.T) {
	if os.Getenv("MM_NET_TEST") == "" {
		t.Skip("需要联网，设置 MM_NET_TEST=1 才跑")
	}
	// 免费歌（实测 payplay=0）
	if u, ok := tencentPlayURL("003joRpF3wA7e8"); !ok {
		t.Errorf("QQ 免费歌 vkey 取不到播放地址")
	} else {
		t.Logf("QQ 免费歌直链: %.110s", u)
	}
	// VIP 歌（周杰伦 晴天）：vkey 必然失败，必须靠聚合音源兜底
	items, err := searchMediaByPlatform(mediaPlatformByKey("tencent"), "周杰伦 晴天", "music")
	if err != nil || len(items) == 0 {
		t.Fatalf("QQ 搜索失败: %v", err)
	}
	vip := items[0]
	for _, it := range items {
		if it.Vip {
			vip = it
			break
		}
	}
	t.Logf("挑中: %s - %s vip=%v id=%s", vip.Title, vip.Sub, vip.Vip, vip.ID)
	u, err := metingResolve("tencent", "url", vip.ID)
	if err != nil {
		t.Errorf("QQ VIP 歌跨音源兜底也失败 (id=%s): %v", vip.ID, err)
	} else {
		t.Logf("QQ VIP 兜底直链: %.110s", u)
	}
}

// TestBilibiliChain 视频搜索的四条冗余，至少第一条要通
func TestBilibiliChain(t *testing.T) {
	if os.Getenv("MM_NET_TEST") == "" {
		t.Skip("需要联网，设置 MM_NET_TEST=1 才跑")
	}
	items, err := searchBilibiliVideo("周杰伦")
	if err != nil {
		t.Fatalf("B站搜索失败: %v", err)
	}
	if len(items) == 0 {
		t.Fatal("B站没搜到视频")
	}
	t.Logf("B站 %d 条, 首条: %s (%s)", len(items), items[0].Title, items[0].ID)
}
