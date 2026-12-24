package handler

import (
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strings"
	"time"
)

const (
	// fallbackTitle 正文里提取不出任何可读内容时使用的目录名
	fallbackTitle = "无标题"
	// fallbackEmoji 正文只有表情、且表情不在内置词表里时使用
	fallbackEmoji = "表情"
	// memoNameMaxLen 正文语义名的最大字符数。
	// 用户明确要求「有正文时，末级目录就是正文前 10 个字」，别改回去。
	memoNameMaxLen = 10
	// titleFetchBytes 抓取网页标题时最多读取的字节数
	titleFetchBytes = 64 << 10
	// titleFetchLimit 抓取网页标题的超时时间，宁可退化也不能卡住上传
	titleFetchLimit = 2 * time.Second
)

var (
	titleRe = regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`)
	// urlRe 匹配正文里的 http/https 链接，遇到常见中英文标点即截断
	urlRe = regexp.MustCompile(`https?://[^\s"'<>()\[\]（）【】，。；！？、]+`)
)

// emojiNames 常见表情的中文名。上传目录名里不能直接放表情（多数文件系统允许，
// 但在 File Station / SMB / 各种同步工具里显示和排序都会出问题），所以翻译成中文。
var emojiNames = func() map[rune]string {
	pairs := [][2]string{
		// 笑脸情绪
		{"😀", "笑脸"}, {"😃", "笑脸"}, {"😄", "开心"}, {"😁", "咧嘴笑"},
		{"😆", "大笑"}, {"😅", "苦笑"}, {"😂", "笑哭"}, {"🤣", "笑翻"},
		{"😊", "微笑"}, {"😇", "天使"}, {"🙂", "微笑"}, {"🙃", "倒脸"},
		{"😉", "眨眼"}, {"😌", "安心"}, {"😍", "花痴"}, {"🥰", "恋爱"},
		{"😘", "飞吻"}, {"😗", "亲吻"}, {"😙", "亲吻"}, {"😚", "亲吻"},
		{"😋", "好吃"}, {"😛", "吐舌"}, {"😝", "吐舌"}, {"😜", "调皮"},
		{"🤪", "搞怪"}, {"🤨", "疑惑"}, {"🧐", "审视"}, {"🤓", "书呆子"},
		{"😎", "酷"}, {"🥳", "庆祝"}, {"😏", "得意"}, {"😒", "不爽"},
		{"😞", "失望"}, {"😔", "低落"}, {"😟", "担心"}, {"😕", "困惑"},
		{"🙁", "皱眉"}, {"😣", "难受"}, {"😖", "纠结"}, {"😫", "疲惫"},
		{"😩", "累"}, {"🥺", "可怜"}, {"😢", "流泪"}, {"😭", "大哭"},
		{"😤", "生气"}, {"😠", "愤怒"}, {"😡", "暴怒"}, {"🤬", "骂人"},
		{"🤯", "炸裂"}, {"😳", "脸红"}, {"🥵", "热"}, {"🥶", "冷"},
		{"😱", "惊恐"}, {"😨", "害怕"}, {"😰", "冷汗"}, {"😥", "遗憾"},
		{"😓", "汗"}, {"🤗", "拥抱"}, {"🤔", "思考"}, {"🤭", "偷笑"},
		{"🤫", "嘘"}, {"🤥", "说谎"}, {"😶", "无语"}, {"😐", "平静"},
		{"😑", "无表情"}, {"😬", "尴尬"}, {"🙄", "翻白眼"}, {"😯", "惊讶"},
		{"😦", "张嘴"}, {"😧", "痛苦"}, {"😮", "惊讶"}, {"😲", "震惊"},
		{"🥱", "打哈欠"}, {"😴", "睡觉"}, {"🤤", "流口水"}, {"😪", "困"},
		{"😵", "晕"}, {"🤐", "闭嘴"}, {"🥴", "醉"}, {"🤢", "恶心"},
		{"🤮", "呕吐"}, {"🤧", "打喷嚏"}, {"😷", "口罩"}, {"🤒", "生病"},
		{"🤕", "受伤"}, {"🤑", "发财"}, {"🤠", "牛仔"}, {"😈", "恶魔"},
		{"👿", "小恶魔"}, {"👻", "幽灵"}, {"💀", "骷髅"}, {"☠️", "危险"},
		{"👽", "外星人"}, {"🤖", "机器人"}, {"💩", "大便"}, {"🤡", "小丑"},
		{"😺", "猫"}, {"😸", "猫笑"}, {"😹", "猫哭"}, {"😻", "猫花痴"},
		{"😼", "猫得意"}, {"😽", "猫亲吻"}, {"🙀", "猫惊"}, {"😿", "猫流泪"},
		{"😾", "猫生气"},

		// 手势与身体
		{"👍", "赞"}, {"👎", "踩"}, {"👌", "好的"}, {"🤌", "捏手"},
		{"✌️", "胜利"}, {"🤞", "祈祷"}, {"🤟", "爱你"}, {"🤘", "摇滚"},
		{"🤙", "打电话"}, {"👈", "左指"}, {"👉", "右指"}, {"👆", "上指"},
		{"👇", "下指"}, {"☝️", "食指"}, {"✋", "举手"}, {"🤚", "手背"},
		{"🖐️", "手掌"}, {"🖖", "瓦肯"}, {"👋", "挥手"}, {"🤝", "握手"},
		{"🙏", "合十"}, {"✍️", "写字"}, {"💅", "美甲"}, {"💪", "肌肉"},
		{"🦾", "机械臂"}, {"🦵", "腿"}, {"🦶", "脚"}, {"👂", "耳朵"},
		{"👀", "眼睛"}, {"👁️", "眼睛"}, {"👅", "舌头"}, {"👄", "嘴"},
		{"🧠", "大脑"}, {"🫀", "心脏"}, {"🦷", "牙齿"}, {"🦴", "骨头"},

		// 心与符号
		{"❤️", "爱心"}, {"🧡", "橙心"}, {"💛", "黄心"}, {"💚", "绿心"},
		{"💙", "蓝心"}, {"💜", "紫心"}, {"🖤", "黑心"}, {"🤍", "白心"},
		{"🤎", "棕心"}, {"💔", "心碎"}, {"❣️", "心叹"}, {"💕", "双心"},
		{"💞", "转心"}, {"💓", "心跳"}, {"💗", "心动"}, {"💖", "闪心"},
		{"💘", "箭心"}, {"💝", "礼物心"}, {"💟", "心饰"}, {"☮️", "和平"},
		{"✨", "闪光"}, {"⭐", "星星"}, {"🌟", "亮星"}, {"💫", "眩晕"},
		{"⚡", "闪电"}, {"🔥", "火"}, {"💥", "爆炸"}, {"💦", "汗滴"},
		{"💨", "风"}, {"🎉", "庆祝"}, {"🎊", "彩球"}, {"🎈", "气球"},
		{"🎁", "礼物"}, {"🎂", "蛋糕"}, {"🍰", "蛋糕"}, {"🧁", "纸杯蛋糕"},
		{"✅", "完成"}, {"❌", "错误"}, {"❗", "感叹"}, {"❓", "疑问"},
		{"⚠️", "警告"}, {"💯", "满分"}, {"🔔", "铃铛"}, {"🎵", "音乐"},
		{"🎶", "音符"}, {"🎤", "麦克风"}, {"🎧", "耳机"}, {"🎸", "吉他"},

		// 自然与动物
		{"🌈", "彩虹"}, {"☀️", "太阳"}, {"🌞", "太阳"}, {"🌙", "月亮"},
		{"🌛", "月亮"}, {"☁️", "云"}, {"🌧️", "下雨"}, {"⛈️", "雷雨"},
		{"❄️", "雪花"}, {"⛄", "雪人"}, {"🌊", "海浪"},
		{"🌸", "樱花"}, {"🌺", "花"}, {"🌻", "向日葵"}, {"🌹", "玫瑰"},
		{"🌷", "郁金香"}, {"💐", "花束"}, {"🍀", "四叶草"}, {"🌿", "叶子"},
		{"🍁", "枫叶"}, {"🌳", "树"}, {"🌴", "棕榈"}, {"🌵", "仙人掌"},
		{"🐶", "狗"}, {"🐱", "猫"}, {"🐭", "鼠"}, {"🐹", "仓鼠"},
		{"🐰", "兔子"}, {"🦊", "狐狸"}, {"🐻", "熊"}, {"🐼", "熊猫"},
		{"🐨", "考拉"}, {"🐯", "老虎"}, {"🦁", "狮子"}, {"🐮", "牛"},
		{"🐷", "猪"}, {"🐸", "青蛙"}, {"🐵", "猴子"}, {"🐔", "鸡"},
		{"🐧", "企鹅"}, {"🐦", "鸟"}, {"🦆", "鸭子"}, {"🦅", "鹰"},
		{"🦉", "猫头鹰"}, {"🦄", "独角兽"}, {"🐝", "蜜蜂"}, {"🦋", "蝴蝶"},
		{"🐌", "蜗牛"}, {"🐞", "瓢虫"}, {"🐢", "乌龟"}, {"🐍", "蛇"},
		{"🐟", "鱼"}, {"🐠", "热带鱼"}, {"🐳", "鲸鱼"}, {"🐬", "海豚"},
		{"🦈", "鲨鱼"}, {"🐙", "章鱼"}, {"🦀", "螃蟹"}, {"🦐", "虾"},

		// 食物
		{"🍎", "苹果"}, {"🍊", "橘子"}, {"🍋", "柠檬"}, {"🍌", "香蕉"},
		{"🍉", "西瓜"}, {"🍇", "葡萄"}, {"🍓", "草莓"}, {"🫐", "蓝莓"},
		{"🍒", "樱桃"}, {"🍑", "桃子"}, {"🥭", "芒果"}, {"🍍", "菠萝"},
		{"🥥", "椰子"}, {"🥝", "猕猴桃"}, {"🍅", "番茄"}, {"🥑", "牛油果"},
		{"🥦", "西兰花"}, {"🥕", "胡萝卜"}, {"🌽", "玉米"}, {"🍞", "面包"},
		{"🥐", "可颂"}, {"🍔", "汉堡"}, {"🍟", "薯条"}, {"🍕", "披萨"},
		{"🌭", "热狗"}, {"🥪", "三明治"}, {"🍜", "面条"}, {"🍲", "汤"},
		{"🍚", "米饭"}, {"🍣", "寿司"}, {"🍱", "便当"}, {"🥟", "饺子"},
		{"🍦", "冰淇淋"}, {"🍩", "甜甜圈"}, {"🍪", "饼干"}, {"🍫", "巧克力"},
		{"🍬", "糖"}, {"🍭", "棒棒糖"}, {"☕", "咖啡"}, {"🍵", "茶"},
		{"🥤", "饮料"}, {"🍺", "啤酒"}, {"🍷", "红酒"}, {"🥂", "干杯"},
		{"🍻", "干杯"}, {"🥃", "威士忌"},

		// 出行与物品
		{"🚗", "汽车"}, {"🚕", "出租车"}, {"🚌", "公交"}, {"🚓", "警车"},
		{"🚑", "救护车"}, {"🚒", "消防车"}, {"🚚", "卡车"}, {"🚲", "自行车"},
		{"🛵", "摩托"}, {"🏍️", "机车"}, {"✈️", "飞机"}, {"🚀", "火箭"},
		{"🚁", "直升机"}, {"⛵", "帆船"}, {"🚢", "船"}, {"🚄", "高铁"},
		{"🚇", "地铁"}, {"🏠", "房子"}, {"🏡", "家"}, {"🏢", "写字楼"},
		{"🏫", "学校"}, {"🏥", "医院"}, {"🏖️", "海滩"}, {"⛰️", "山"},
		{"🏔️", "雪山"}, {"🌋", "火山"}, {"🗻", "富士山"}, {"🏕️", "露营"},
		{"📱", "手机"}, {"💻", "电脑"}, {"⌨️", "键盘"}, {"🖥️", "显示器"},
		{"📷", "相机"}, {"📹", "摄像机"}, {"🎮", "游戏"}, {"🕹️", "手柄"},
		{"📚", "书"}, {"📖", "看书"}, {"✏️", "铅笔"}, {"📝", "记录"},
		{"📅", "日历"}, {"⏰", "闹钟"}, {"⌚", "手表"}, {"💰", "钱"},
		{"💳", "银行卡"}, {"💊", "药"}, {"🔑", "钥匙"}, {"🔨", "锤子"},
		{"🔧", "扳手"}, {"⚙️", "齿轮"}, {"🧲", "磁铁"}, {"🔬", "显微镜"},
		{"🏆", "奖杯"}, {"🥇", "金牌"}, {"🥈", "银牌"}, {"🥉", "铜牌"},
		{"⚽", "足球"}, {"🏀", "篮球"}, {"🏈", "橄榄球"}, {"⚾", "棒球"},
		{"🎾", "网球"}, {"🏐", "排球"}, {"🏓", "乒乓"}, {"🏸", "羽毛球"},
		{"🎯", "靶心"}, {"🎨", "画画"}, {"🖌️", "画笔"}, {"🧩", "拼图"},
	}
	m := make(map[rune]string, len(pairs))
	for _, p := range pairs {
		rs := []rune(p[0])
		if len(rs) > 0 {
			if _, exists := m[rs[0]]; !exists {
				m[rs[0]] = p[1]
			}
		}
	}
	return m
}()

// memoFolderName 从朋友圈正文里提炼一个可读的目录名。
//
// 优先级：
//  1. 正文里的可读文字（剥离 HTML 标签与链接之后）—— "今天去公园散步了 #周末"
//  2. 正文里只有一个链接 —— 抓取该网页的 <title>，失败则退化为域名
//  3. 正文里只有表情 —— 翻译成中文，如 "😄🎉" -> "开心_庆祝"
//  4. 什么都没有 —— "无标题"
func memoFolderName(content string) string {
	// 先把链接抠掉，避免 URL 里的字母被当成正文
	text := stripHTMLTags(urlRe.ReplaceAllString(content, " "))
	if seg := plainSegment(text, memoNameMaxLen); seg != "" {
		return seg
	}

	// 只有链接：取网页标题，取不到就用域名
	if raw := urlRe.FindString(content); raw != "" {
		if title := fetchPageTitle(raw); title != "" {
			return title
		}
		if host := hostFolderName(raw); host != "" {
			return host
		}
	}

	// 只有表情：翻译成中文
	if name := emojiFolderName(content); name != "" {
		return name
	}

	return fallbackTitle
}

// emojiFolderName 把一串表情翻译成中文目录名，去重后按出现顺序拼接。
func emojiFolderName(s string) string {
	var (
		names    []string
		seen     = make(map[string]bool)
		hasEmoji bool
	)
	for _, r := range s {
		if !isEmojiRune(r) {
			continue
		}
		hasEmoji = true
		if n, ok := emojiNames[r]; ok && !seen[n] {
			seen[n] = true
			names = append(names, n)
		}
	}
	if len(names) == 0 {
		if hasEmoji {
			return fallbackEmoji
		}
		return ""
	}
	return plainSegment(strings.Join(names, "_"), memoNameMaxLen)
}

// isEmojiRune 粗判一个字符是否属于表情符号区段。
func isEmojiRune(r rune) bool {
	switch {
	case r >= 0x1F000 && r <= 0x1FAFF: // 表情主体（含补充符号）
		return true
	case r >= 0x2600 && r <= 0x27BF: // 杂项符号与装饰符号
		return true
	case r >= 0x2B00 && r <= 0x2BFF: // 箭头与星形
		return true
	case r >= 0x2190 && r <= 0x21FF: // 箭头
		return true
	case r == 0xFE0F, r == 0x200D, r == 0x20E3: // 变体选择符 / 零宽连接符 / 键帽
		return true
	}
	return false
}

// hostFolderName 从链接里取一个不含点的目录名，如 https://www.example.com/a -> example_com
func hostFolderName(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" {
		return ""
	}
	h := strings.ToLower(u.Hostname())
	h = strings.TrimPrefix(h, "www.")
	h = strings.ReplaceAll(h, ".", "_")
	return plainSegment(h, memoNameMaxLen)
}

// fetchPageTitle 抓取网页的 <title>，任何异常都返回空串，绝不影响上传主流程。
func fetchPageTitle(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return ""
	}
	host := u.Hostname()
	if host == "" || isBlockedHost(host) {
		return ""
	}

	client := &http.Client{
		Timeout: titleFetchLimit,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 3 {
				return http.ErrUseLastResponse
			}
			return nil
		},
	}
	req, err := http.NewRequest(http.MethodGet, u.String(), nil)
	if err != nil {
		return ""
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; moments-bot/1.0)")
	req.Header.Set("Accept", "text/html,application/xhtml+xml")

	resp, err := client.Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return ""
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, titleFetchBytes))
	if err != nil {
		return ""
	}
	m := titleRe.FindSubmatch(body)
	if len(m) < 2 {
		return ""
	}
	title := html.UnescapeString(string(m[1]))
	title = strings.Join(strings.Fields(title), " ")
	return plainSegment(title, memoNameMaxLen)
}

// isBlockedHost 阻止服务端去访问内网/回环地址。
// 正文是用户可控内容，不加这层保护的话，任何能发朋友圈的人都能让服务器
// 去请求内网服务（SSRF）。解析失败也按拦截处理。
func isBlockedHost(host string) bool {
	if ip := net.ParseIP(host); ip != nil {
		return isBlockedIP(ip)
	}
	ips, err := net.LookupIP(host)
	if err != nil || len(ips) == 0 {
		return true
	}
	for _, ip := range ips {
		if isBlockedIP(ip) {
			return true
		}
	}
	return false
}

func isBlockedIP(ip net.IP) bool {
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsUnspecified() ||
		ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast()
}

// uploadTimeLayoutsWithZone 带时区偏移的格式，按偏移解析后再转本地时区
var uploadTimeLayoutsWithZone = []string{
	time.RFC3339Nano,
	time.RFC3339,
}

// uploadTimeLayouts 不带时区的格式，**必须按服务器本地时区解析**。
// 用 time.Parse 会当成 UTC，转成本地后小时会多 8 小时，
// 表现为"选了 8 点，目录却是 16 点"。
var uploadTimeLayouts = []string{
	"2006-01-02T15:04:05",
	"2006-01-02T15:04",
	"2006-01-02 15:04:05",
	"2006-01-02 15:04",
	"2006-01-02",
	"2006/01/02 15:04:05",
	"2006/01/02",
}

// parseUploadTime 解析发布时间；解析不出来就退回当前时间。
func parseUploadTime(s string) time.Time {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Now()
	}
	for _, layout := range uploadTimeLayoutsWithZone {
		if t, err := time.Parse(layout, s); err == nil {
			return t.Local()
		}
	}
	for _, layout := range uploadTimeLayouts {
		if t, err := time.ParseInLocation(layout, s, time.Local); err == nil {
			return t
		}
	}
	return time.Now()
}

// uploadRelDirFor 生成上传文件的相对目录（不含文件名本身）：
//
//	<账号>/<YYYY>/<MM>/<DD>/<最后一级名字>
//
// 最后一级名字的优先级：
//  1. 正文提炼出的语义名（memoFolderName）—— 正常情况都是这个；
//  2. 正文为空、但已经有 memoID（保存后回填）—— 「无标题_<ID>」；
//  3. 正文为空、还没保存（上传阶段）—— 「无标题_<draft>」，draft 由前端给一个
//     草稿标识，同一条草稿的多次上传共用一个目录；
//  4. 什么都没有 —— 「无标题」。
//
// 第 2、3 条是这次补的：以前所有「只发图片 / 只发音乐 / 只发视频」的朋友圈
// 正文都是空的，于是全部塞进同一个「无标题」目录，几百个文件混在一起。
// 后期换容器、导入数据时根本分不清哪几个文件属于哪一条。
func uploadRelDirFor(username string, at time.Time, content string, memoID int32, draft string) string {
	name := memoFolderName(content)
	if name == fallbackTitle {
		switch {
		case memoID > 0:
			name = fmt.Sprintf("%s_%d", fallbackTitle, memoID)
		case strings.TrimSpace(draft) != "":
			if d := plainSegment(draft, 12); d != "" {
				name = fmt.Sprintf("%s_%s", fallbackTitle, d)
			}
		}
	}
	return path.Join(
		sanitizePathSegment(username, 40),
		at.Format("2006"),
		at.Format("01"),
		at.Format("02"),
		name,
	)
}

// isMemoUploadDir 判断一个相对目录是否是我们生成的「账号/年/月/日/名字」结构。
// 只有正好五段才认，避免把 _avatar、_cover、removed 这类目录误当成可搬的东西。
func isMemoUploadDir(dir string) (account, name string, at time.Time, ok bool) {
	parts := strings.Split(strings.Trim(dir, "/"), "/")
	if len(parts) != 5 {
		return "", "", time.Time{}, false
	}
	t, err := time.ParseInLocation("2006-01-02", parts[1]+"-"+parts[2]+"-"+parts[3], time.Local)
	if err != nil {
		return "", "", time.Time{}, false
	}
	return parts[0], parts[4], t, true
}

// dirDateMatches 目录里的日期段是否正好是 at 那天。
func dirDateMatches(dir string, at time.Time) bool {
	_, _, dirDate, ok := isMemoUploadDir(dir)
	if !ok {
		return false
	}
	y1, m1, d1 := dirDate.Date()
	y2, m2, d2 := at.Date()
	return y1 == y2 && m1 == m2 && d1 == d2
}
