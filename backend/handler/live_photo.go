package handler

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

/*
 * 实况照片（Live Photo / 动态照片）支持（v60）。
 *
 * 背景：现在国产安卓（小米、OPPO、vivo、华为、荣耀）和 Google 相机拍出来的
 * "实况照片 / 动态照片"，本质上是**一张完整的 JPEG 后面直接追加一段 MP4**。
 * 文件在相册里能点开动，但一上传到网站就只剩一张静态图 —— 因为浏览器和
 * 我们后端都只把前半段的 JPEG 当图片，尾部那段视频被当成"多余的字节"。
 *
 * 做法：上传落盘之后，扫一遍文件尾部把那段 MP4 抽出来，另存成
 * `<原文件名去后缀>.live.mp4`，和原图同目录。原图一个字节都不改，
 * 所以老流程（缩略图、预览图、长按保存）全都不受影响。
 *
 * 为什么不转码 / 不用 ffmpeg：镜像里没有 ffmpeg，塞一个进去要多 80MB，
 * 而我们只是把现成的 MP4 切出来，用不着转码。
 *
 * 为什么不支持 iOS 的 HEIC+MOV：iOS 的实况照片是**两个独立文件**，
 * 通过网页 <input type="file"> 选图时系统只给静帧，拿不到那个 .MOV，
 * 前端无从得知存在配对视频。安卓的"单文件承载"才是可解析的形态。
 */

// liveVideoSuffix 实况短片的固定后缀。命名规则必须稳定：
// handleImgConfigs 靠它反查、归档靠它跟着搬家、清理靠它认亲。
const liveVideoSuffix = ".live.mp4"

// liveVideoSuffixFor /upload/a/b/xxx.jpg -> /upload/a/b/xxx.live.mp4
func liveVideoSuffixFor(rel string) string {
	ext := filepath.Ext(rel)
	return strings.TrimSuffix(rel, ext) + liveVideoSuffix
}

// liveVideoPathOf 本地绝对路径版：a/b/xxx.jpg -> a/b/xxx.live.mp4
func liveVideoPathOf(localPath string) string {
	ext := filepath.Ext(localPath)
	return strings.TrimSuffix(localPath, ext) + liveVideoSuffix
}

/*
 * motionPhotoOffset 在一段「JPEG + 追加 MP4」的字节里找出 MP4 的起点。
 *
 * 【v62 重写】v60 的判定是「从最后一个 FF D9 之后找 ftyp」，这在真机上必挂：
 *
 *   1) mdat 是压缩视频数据，里面出现 FF D9 字节对是家常便饭 —— 于是「最后一个
 *      EOI」落在 mdat 内部，往后永远找不到 ftyp。
 *   2) 三星 / OPPO 的 Motion Photo 是「主 JPEG + 第二张 JPEG + MP4」：
 *      主图 EOI 后面还跟着一整张 JPEG（样本里有 96 万字节），取「第一个 EOI」也不对。
 *
 * 实测样本（2026-11-23 上传的 7.5MB 实况图）：
 *   主图 EOI 结束于 4732780 → 第二张 JPEG 从 4732780 开始
 *   → ftyp@5696702（盒长 24，品牌 mp42）→ moov → mdat → 文件尾
 *
 * 所以改用 MP4 自身的结构性证据，完全不看 EOI：
 *   - 找到 "ftyp" 且它前面 4 字节的盒长合理（8~1024）
 *   - ftyp 盒之后 4MB 内能看到 "moov" 或 "mdat"，并且那个盒的**结束位置
 *     顶到文件末尾**（mdat 是媒体数据，天然一直铺到文件结尾；JPEG 数据里
 *     偶然出现的四个字母绝不可能满足这条）
 *
 * 返回 (偏移, ok)。
 */
func motionPhotoOffset(buf []byte) (int, bool) {
	if len(buf) < 1024 {
		return 0, false
	}
	// 从 4 开始：offset 0 就是 ftyp 说明这是纯 MP4 / HEIC，不是「图 + 视频」
	for cur := 4; cur+8 <= len(buf); {
		idx := bytes.Index(buf[cur:], []byte("ftyp"))
		if idx < 0 {
			return 0, false
		}
		off := cur + idx - 4
		cur += idx + 4
		if off <= 0 || off+8 > len(buf) {
			continue
		}
		size := int(binary.BigEndian.Uint32(buf[off : off+4]))
		// ftyp 盒本身很小（通常 16~40 字节），上千字节的必然是误匹配
		if size < 8 || size > 1024 {
			continue
		}
		if !mp4BodyReachesEOF(buf, off+size, 4<<20, 4096) {
			continue
		}
		return off, true
	}
	return 0, false
}

/*
 * mp4BodyReachesEOF 判断从 from 开始的一段里，是否存在一个 moov/mdat 盒
 * 一直铺到文件末尾（容差 tolerance 字节，留出尾部哨兵）。
 *
 * size==0 的盒在 MP4 规范里表示「一直到文件结束」，同样算命中。
 */
func mp4BodyReachesEOF(buf []byte, from, window, tolerance int) bool {
	if from >= len(buf) {
		return false
	}
	end := from + window
	if end > len(buf) {
		end = len(buf)
	}
	seg := buf[from:end]
	for _, kind := range []string{"moov", "mdat"} {
		p := 0
		for p < len(seg) {
			i := bytes.Index(seg[p:], []byte(kind))
			if i < 0 {
				break
			}
			boxOff := from + p + i - 4
			p += i + 4
			if boxOff < 0 || boxOff+8 > len(buf) {
				continue
			}
			bs := int(binary.BigEndian.Uint32(buf[boxOff : boxOff+4]))
			if bs == 0 {
				return true // 直到文件结束
			}
			/*
			 * size==1 表示「64 位扩展长度」，真实长度在 type 之后的 8 字节。
			 * 真机样本里 mdat 用的就是这个形式（实测 mdat size=1，
			 * largesize=1817931 正好铺到文件末尾）。漏掉这条会把整段
			 * 视频判成"盒链不到底"，症状就是一张实况照片都认不出来。
			 */
			size := bs
			if bs == 1 {
				if boxOff+16 > len(buf) {
					continue
				}
				size = int(binary.BigEndian.Uint64(buf[boxOff+8 : boxOff+16]))
				if size < 16 {
					continue
				}
			} else if bs < 8 {
				continue
			}
			if boxOff+size >= len(buf)-tolerance {
				return true
			}
		}
	}
	return false
}

/*
 * extractLivePhoto 把实况照片里的短片抽出来，返回写出的字节数。
 * 不是实况照片就返回 (0, nil)，调用方据此决定要不要记日志。
 *
 * 只处理 .jpg/.jpeg：其它格式（PNG/GIF/HEIC）没有这种"追加 MP4"的约定，
 * 硬扫容易误判。HEIC 里也有 ftyp，offset 0 就是，会直接被 eoi 条件挡住。
 */
func extractLivePhoto(localPath string) (int64, error) {
	ext := strings.ToLower(filepath.Ext(localPath))
	if ext != ".jpg" && ext != ".jpeg" {
		return 0, nil
	}

	info, err := os.Stat(localPath)
	if err != nil || info.Size() < 4096 {
		return 0, nil // 太小，装不下视频
	}

	f, err := os.Open(localPath)
	if err != nil {
		return 0, err
	}
	defer f.Close()

	/*
	 * 读策略：64MB 以内整个读进内存（普通照片 + 3 秒短片撑死十几 MB）；
	 * 更大的只读尾部 24MB —— 再大就不是手机直出的实况照片了，
	 * 没必要为它把内存打满。
	 */
	const wholeLimit = 64 << 20
	const tailWindow = 24 << 20

	var (
		buf     []byte
		baseOff int64
	)
	if info.Size() <= wholeLimit {
		buf = make([]byte, info.Size())
		baseOff = 0
	} else {
		baseOff = info.Size() - tailWindow
		if _, err = f.Seek(baseOff, io.SeekStart); err != nil {
			return 0, err
		}
		buf = make([]byte, tailWindow)
	}

	n, err := io.ReadFull(f, buf)
	if err != nil && err != io.ErrUnexpectedEOF && err != io.EOF {
		return 0, err
	}
	buf = buf[:n]

	off, ok := motionPhotoOffset(buf)
	if !ok {
		return 0, nil
	}

	absOff := baseOff + int64(off)
	videoLen := info.Size() - absOff
	if videoLen < 1024 {
		return 0, nil // 不到 1KB，不可能是视频
	}

	dst := liveVideoPathOf(localPath)
	out, err := os.Create(dst)
	if err != nil {
		return 0, fmt.Errorf("创建实况短片文件失败: %w", err)
	}
	defer out.Close()

	if _, err = f.Seek(absOff, io.SeekStart); err != nil {
		return 0, err
	}
	written, err := io.Copy(out, f)
	if err != nil {
		// 写坏了就别留个半截文件，否则前端会一直播不动
		_ = os.Remove(dst)
		return 0, fmt.Errorf("写出实况短片失败: %w", err)
	}
	return written, nil
}
