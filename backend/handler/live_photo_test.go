package handler

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

// fakeJPEG 造一段"看起来像 JPEG"的字节：FF D8 开头，中间塞点数据，FF D9 结尾。
// 解析器只认 FF D9 这个结束标记，不需要真的能解码。
func fakeJPEG(pad int) []byte {
	buf := []byte{0xFF, 0xD8, 0xFF, 0xE0, 0x00, 0x10}
	buf = append(buf, bytes.Repeat([]byte("JFIF-PADDING"), pad)...)
	buf = append(buf, 0xFF, 0xD9)
	return buf
}

// fakeMP4 造一段最小 MP4：ftyp 盒 + moov 盒。
func fakeMP4(payload int) []byte {
	var b bytes.Buffer

	ftyp := []byte("ftypisom\x00\x00\x02\x00isomiso2avc1mp41")
	var sz [4]byte
	binary.BigEndian.PutUint32(sz[:], uint32(len(ftyp)+8))
	b.Write(sz[:])
	b.Write(ftyp)

	moovBody := append([]byte("moov"), bytes.Repeat([]byte{0xAB}, payload)...)
	binary.BigEndian.PutUint32(sz[:], uint32(len(moovBody)+8))
	b.Write(sz[:])
	b.Write(moovBody)

	return b.Bytes()
}

func TestMotionPhotoOffset(t *testing.T) {
	jpg := fakeJPEG(10)
	mp4 := fakeMP4(4096)
	whole := append(append([]byte{}, jpg...), mp4...)

	off, ok := motionPhotoOffset(whole)
	if !ok {
		t.Fatal("应该认出实况照片，实际没认出来")
	}
	if off != len(jpg) {
		t.Fatalf("偏移不对: got %d, want %d", off, len(jpg))
	}
	if !bytes.Equal(whole[off:], mp4) {
		t.Fatal("切出来的视频和原始 MP4 不一致")
	}
}

func TestMotionPhotoOffsetRejectsPlainJPEG(t *testing.T) {
	if _, ok := motionPhotoOffset(fakeJPEG(100)); ok {
		t.Fatal("普通 JPEG 被误判成实况照片")
	}
}

// 照片里恰好出现 "ftyp" 四个字母，但后面没有 moov/mdat，不能当成视频
func TestMotionPhotoOffsetRejectsFalsePositive(t *testing.T) {
	buf := fakeJPEG(3)
	buf = append(buf, []byte("\x00\x00\x00\x18ftypjunkjunkjunkjunk")...)
	if _, ok := motionPhotoOffset(buf); ok {
		t.Fatal("只有 ftyp、没有 moov/mdat 的字节被误判成视频")
	}
}

func TestExtractLivePhoto(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "abc.jpg")
	mp4 := fakeMP4(8192)
	if err := os.WriteFile(src, append(fakeJPEG(50), mp4...), 0644); err != nil {
		t.Fatal(err)
	}

	n, err := extractLivePhoto(src)
	if err != nil {
		t.Fatalf("抽取失败: %v", err)
	}
	if n != int64(len(mp4)) {
		t.Fatalf("写出字节数不对: got %d, want %d", n, len(mp4))
	}

	got, err := os.ReadFile(liveVideoPathOf(src))
	if err != nil {
		t.Fatalf("短片文件没生成: %v", err)
	}
	if !bytes.Equal(got, mp4) {
		t.Fatal("短片内容不一致")
	}
	if filepath.Base(liveVideoPathOf(src)) != "abc.live.mp4" {
		t.Fatalf("命名规则不对: %s", liveVideoPathOf(src))
	}

	// 原图必须一个字节都没被改
	raw, _ := os.ReadFile(src)
	if len(raw) != len(fakeJPEG(50))+len(mp4) {
		t.Fatal("原图被改动了")
	}
}

func TestExtractLivePhotoIgnoresNormalPhoto(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "plain.jpg")
	if err := os.WriteFile(src, fakeJPEG(200), 0644); err != nil {
		t.Fatal(err)
	}
	n, err := extractLivePhoto(src)
	if err != nil || n != 0 {
		t.Fatalf("普通照片不该产出短片: n=%d err=%v", n, err)
	}
	if _, err := os.Stat(liveVideoPathOf(src)); !os.IsNotExist(err) {
		t.Fatal("普通照片却生成了 .live.mp4")
	}
}

func TestLiveVideoSuffixFor(t *testing.T) {
	cases := map[string]string{
		"/upload/a/b/x.jpg":  "/upload/a/b/x.live.mp4",
		"/upload/a/b/x.jpeg": "/upload/a/b/x.live.mp4",
		"/upload/a/b/x.JPG":  "/upload/a/b/x.live.mp4",
		"/upload/a/b/x":      "/upload/a/b/x.live.mp4",
	}
	for in, want := range cases {
		if got := liveVideoSuffixFor(in); got != want {
			t.Errorf("%s -> %s, want %s", in, got, want)
		}
	}
}

/*
 * 复刻真机三星 / OPPO 的 Motion Photo 布局（v62 的回归用例）：
 *
 *   主 JPEG ── EOI ── 第二张 JPEG ── ftyp ── moov ── mdat(内含假 FF D9) ── 尾巴
 *
 * v60 的「从最后一个 FF D9 之后找 ftyp」在这里必挂两处：
 *   - 最后一个 FFD9 落在 mdat 内部；
 *   - 主图 EOI 之后还有整张 JPEG，取第一个 EOI 也不对。
 */
func fakeMP4WithFakeEOI(payload int) []byte {
	var b bytes.Buffer
	var sz [4]byte

	ftyp := []byte("ftypmp42\x00\x00\x00\x00mp42isom")
	binary.BigEndian.PutUint32(sz[:], uint32(len(ftyp)+8))
	b.Write(sz[:])
	b.Write(ftyp)

	moovBody := append([]byte("moov"), bytes.Repeat([]byte{0x11}, 32)...)
	binary.BigEndian.PutUint32(sz[:], uint32(len(moovBody)+8))
	b.Write(sz[:])
	b.Write(moovBody)

	// mdat 里刻意埋 FF D9，模拟压缩数据里偶然出现的伪 EOI
	mdatBody := append([]byte("mdat"), bytes.Repeat([]byte{0x22}, payload/2)...)
	mdatBody = append(mdatBody, 0xFF, 0xD9)
	mdatBody = append(mdatBody, bytes.Repeat([]byte{0x33}, payload/2)...)
	binary.BigEndian.PutUint32(sz[:], uint32(len(mdatBody)+8))
	b.Write(sz[:])
	b.Write(mdatBody)

	// 真机尾部常有几个字节的哨兵
	b.Write([]byte{0, 0, 0, 0, 0, 0, 0, 7})
	return b.Bytes()
}

func TestMotionPhotoOffsetSamsungStyle(t *testing.T) {
	main := fakeJPEG(400)
	second := fakeJPEG(300)
	mp4 := fakeMP4WithFakeEOI(8192)
	whole := append(append(append([]byte{}, main...), second...), mp4...)

	off, ok := motionPhotoOffset(whole)
	if !ok {
		t.Fatal("真机结构的实况照片没认出来（v60 的 EOI 定位就是这个症状）")
	}
	want := len(main) + len(second)
	if off != want {
		t.Fatalf("偏移不对: got %d, want %d（应跳过主图和第二张图）", off, want)
	}
	if !bytes.Equal(whole[off:], mp4) {
		t.Fatal("切出来的视频和原始 MP4 不一致")
	}
}

// 纯 MP4 文件（offset 0 就是 ftyp）不能当实况照片的"图 + 视频"
func TestMotionPhotoOffsetRejectsBareMP4(t *testing.T) {
	if _, ok := motionPhotoOffset(fakeMP4WithFakeEOI(8192)); ok {
		t.Fatal("纯 MP4 被误判成实况照片")
	}
}

// JPEG 数据里偶然出现 "ftyp" 但盒链没铺到文件尾 → 不算
func TestMotionPhotoOffsetRejectsShortBoxChain(t *testing.T) {
	buf := fakeJPEG(200)
	var sz [4]byte
	head := []byte("ftypmp42\x00\x00\x00\x00mp42isom")
	binary.BigEndian.PutUint32(sz[:], uint32(len(head)+8))
	buf = append(buf, sz[:]...)
	buf = append(buf, head...)
	// 一个只有 200 字节的 moov，明显没到文件尾
	moov := append([]byte("moov"), bytes.Repeat([]byte{0x55}, 192)...)
	binary.BigEndian.PutUint32(sz[:], uint32(len(moov)+8))
	buf = append(buf, sz[:]...)
	buf = append(buf, moov...)
	buf = append(buf, bytes.Repeat([]byte{0x66}, 50000)...)
	if _, ok := motionPhotoOffset(buf); ok {
		t.Fatal("盒链没到文件尾却被当成视频")
	}
}

// 真机样本里 mdat 用的是 64 位扩展长度（size 字段=1，真实长度在后面 8 字节）。
// v62 第一版漏了这条，导致一张实况照片都认不出来。
func fakeMP4LargeSize(payload int) []byte {
	var b bytes.Buffer
	var sz [4]byte

	ftyp := []byte("ftypmp42\x00\x00\x00\x00mp42isom")
	binary.BigEndian.PutUint32(sz[:], uint32(len(ftyp)+8))
	b.Write(sz[:])
	b.Write(ftyp)

	moovBody := append([]byte("moov"), bytes.Repeat([]byte{0x11}, 64)...)
	binary.BigEndian.PutUint32(sz[:], uint32(len(moovBody)+8))
	b.Write(sz[:])
	b.Write(moovBody)

	// free 盒夹在中间，模拟真机（mdat 前有 890 字节 free）
	freeBody := append([]byte("free"), bytes.Repeat([]byte{0x00}, 120)...)
	binary.BigEndian.PutUint32(sz[:], uint32(len(freeBody)+8))
	b.Write(sz[:])
	b.Write(freeBody)

	// mdat：size=1 + "mdat" + largesize(8) + 数据
	b.Write([]byte{0, 0, 0, 1})
	b.Write([]byte("mdat"))
	var large [8]byte
	body := append(bytes.Repeat([]byte{0x22}, payload/2), 0xFF, 0xD9)
	body = append(body, bytes.Repeat([]byte{0x33}, payload/2)...)
	binary.BigEndian.PutUint64(large[:], uint64(16+len(body)))
	b.Write(large[:])
	b.Write(body)

	return b.Bytes()
}

func TestMotionPhotoOffsetLargeMdat(t *testing.T) {
	main := fakeJPEG(500)
	mp4 := fakeMP4LargeSize(8192)
	whole := append(append([]byte{}, main...), mp4...)

	off, ok := motionPhotoOffset(whole)
	if !ok {
		t.Fatal("64 位 largesize 的 mdat 没认出来（v62 第一版的 bug）")
	}
	if off != len(main) {
		t.Fatalf("偏移不对: got %d, want %d", off, len(main))
	}
	if !bytes.Equal(whole[off:], mp4) {
		t.Fatal("切出来的视频和原始 MP4 不一致")
	}
}
