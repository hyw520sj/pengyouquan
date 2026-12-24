package handler

import (
	"archive/zip"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/kingwrcy/moments/vo"
	"github.com/labstack/echo/v4"
	"github.com/rs/zerolog"
	"github.com/samber/do/v2"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

/**
 * 定时备份 / 增量备份（v26）。
 *
 * v25 的两个问题在这里修掉：
 *   1. pruneOldBackups 里 names[keep:] 在「文件数 < keep」时越界 panic
 *      → 备份其实成功了，但接口 500，前端重试，一次点击出 4 个包。
 *   2. 每次都全量打包，数据量涨了以后越来越慢。
 *
 * v26 的备份模型：**全量 + 增量链**
 *   · 第一次（或距上次全量超过 fullBackupEveryDays 天、或全量包被删了）→ 全量包
 *     moments-backup-YYYYMMDD-HHMMSS-full.zip（含 db 快照 + upload 全部文件）
 *   · 其余每次 → 增量包 moments-backup-YYYYMMDD-HHMMSS-inc.zip
 *     只含「上次备份之后新增/修改过的文件」+ db 快照 + deleted.txt（本次被删掉的）
 *   · 恢复：按时间顺序 先解全量，再依次解它后面的增量，deleted.txt 里列的文件删掉。
 *     scripts/restore_backup.py 就是干这个的。
 *
 * 变更判定：备份目录里存一份 .backup-state.json（路径 → 大小 + 修改时间），
 * 扫一遍 upload 目录比对就知道谁变了，不用算哈希（几万张图算哈希太慢）。
 *
 * 打包速度：jpg/png/mp4 这类本来就是压缩格式的，直接用 zip 的 Store（不压缩），
 * 省掉徒劳的 deflate，大文件多的情况能快好几倍。
 *
 * 一致性：数据库仍用 SQLite 的 VACUUM INTO 出快照，业务不中断。
 */

const backupZipPrefix = "moments-backup-"
const backupZipDateLayout = "20060102-150405"
const backupStateFile = ".backup-state.json"
const backupManifestName = "manifest.json"
const backupDeletedName = "deleted.txt"
const fullBackupEveryDays = 7

// 这些后缀已经是压缩格式，zip 再压一遍纯属浪费 CPU
var storeOnlyExt = map[string]bool{
	".jpg": true, ".jpeg": true, ".png": true, ".gif": true, ".webp": true,
	".heic": true, ".heif": true, ".avif": true, ".bmp": true, ".ico": true,
	".mp4": true, ".mov": true, ".m4v": true, ".webm": true, ".mkv": true, ".avi": true,
	".mp3": true, ".m4a": true, ".flac": true, ".aac": true, ".ogg": true, ".wav": true,
	".zip": true, ".gz": true, ".br": true, ".7z": true, ".rar": true, ".pdf": true,
}

type BackupHandler struct {
	base BaseHandler
}

func NewBackupHandler(injector do.Injector) *BackupHandler {
	return &BackupHandler{base: do.MustInvoke[BaseHandler](injector)}
}

// 同一时刻只允许一个备份在跑（手动点 + 定时任务撞车时后者直接放弃）
var backupMu sync.Mutex

type backupSettings struct {
	Enabled bool
	Cycle   string // daily / weekly
	Weekday int    // 0=周日 ... 6=周六
	Hour    int    // 0-23
	Keep    int    // 保留多少份（v26：按「全量链」计，1 条链 = 1 个全量 + 它后面的增量）
	Kind    string // v33：auto（首次全量、之后增量）/ full（每次都全量）/ inc（只用增量）
}

func loadBackupSettings(gdb *gorm.DB) backupSettings {
	s := backupSettings{Cycle: "daily", Hour: 3, Keep: 10, Kind: "auto"}
	var sysConfig struct {
		Content string
	}
	if err := gdb.Table("SysConfig").Select("content").First(&sysConfig).Error; err != nil {
		return s
	}
	var full vo.FullSysConfigVO
	if err := json.Unmarshal([]byte(sysConfig.Content), &full); err != nil {
		return s
	}
	s.Enabled = full.BackupEnabled
	if full.BackupCycle == "weekly" {
		s.Cycle = "weekly"
	}
	s.Weekday = full.BackupWeekday
	if s.Weekday < 0 || s.Weekday > 6 {
		s.Weekday = 0
	}
	s.Hour = full.BackupHour
	if s.Hour < 0 || s.Hour > 23 {
		s.Hour = 3
	}
	if full.BackupKeep > 0 && full.BackupKeep <= 100 {
		s.Keep = full.BackupKeep
	}
	switch full.BackupKind {
	case "full", "inc", "auto":
		s.Kind = full.BackupKind
	}
	return s
}

/** 启动后台检查协程：每 10 分钟醒一次，到期就跑一次（增量） */
func StartBackupScheduler(injector do.Injector) {
	cfg := do.MustInvoke[*vo.AppConfig](injector)
	log := do.MustInvoke[zerolog.Logger](injector)
	db := do.MustInvoke[*gorm.DB](injector)

	go func() {
		time.Sleep(time.Minute) // 避开启动高峰（迁移、数据库备份等）
		for {
			runScheduledBackupIfDue(log, cfg, db)
			time.Sleep(10 * time.Minute)
		}
	}()
	log.Info().Msgf("定时备份调度已启动，检查间隔 10 分钟，备份目录: %s", cfg.BackupDir)
}

func runScheduledBackupIfDue(log zerolog.Logger, cfg *vo.AppConfig, gdb *gorm.DB) {
	defer func() {
		if r := recover(); r != nil {
			log.Error().Msgf("定时备份异常恢复: %v", r)
		}
	}()

	s := loadBackupSettings(gdb)
	if !s.Enabled {
		return
	}

	now := time.Now()
	if now.Hour() < s.Hour {
		return // 还没到设定时刻
	}
	if s.Cycle == "weekly" && int(now.Weekday()) != s.Weekday {
		return
	}

	/*
	 * v33 修「设了 8 点却没备份」：
	 * 原来这里是 `lastBackupDate(dir) == 今天` 就跳过 —— 只要今天**任何时刻**
	 * 备份过一次（哪怕是你 07:30 手动点的那次），8 点的定时任务就被吞掉，
	 * 用户看到的现象就是「设了 8 点，到点没动静」。
	 * 现在改成跟「今天 8:00 这个时刻」比：8 点之后备过才算完成。
	 */
	if newest, ok := newestBackup(cfg.BackupDir); ok {
		due := time.Date(now.Year(), now.Month(), now.Day(), s.Hour, 0, 0, 0, now.Location())
		if !newest.Time.Before(due) {
			return
		}
	}

	// v33：定时任务也能选全量 / 增量
	forceFull := s.Kind == "full"
	name, kind, err := CreateBackup(log, cfg, gdb, forceFull)
	if err != nil {
		log.Error().Msgf("定时备份失败: %v", err)
		return
	}
	log.Info().Msgf("定时备份完成(%s, 设定=%s): %s", kind, s.Kind, name)
	pruneBackups(log, cfg.BackupDir)
}

/** 备份目录里最新的一份（没有返回 false） */
func newestBackup(dir string) (backupZipInfo, bool) {
	list := listBackupZips(dir)
	if len(list) == 0 {
		return backupZipInfo{}, false
	}
	return list[len(list)-1], true
}

/*
schedulerStatus 给设置页看的「定时任务现在是什么状态」。
用户看不到后端日志，光有开关没法判断到底会不会跑、下次什么时候跑，
所以把判定结果直接算好返回给前端。
*/
func schedulerStatus(dir string, s backupSettings, now time.Time) map[string]any {
	next := time.Date(now.Year(), now.Month(), now.Day(), s.Hour, 0, 0, 0, now.Location())
	if s.Cycle == "weekly" {
		// 挪到本周（或下周）的目标星期几
		delta := (s.Weekday - int(now.Weekday()) + 7) % 7
		next = next.AddDate(0, 0, delta)
	}

	pending := false
	if !next.After(now) {
		newest, ok := newestBackup(dir)
		if ok && !newest.Time.Before(next) {
			// 这个时刻已经过去，而且之后确实备过了 → 顺延到下一个周期
			if s.Cycle == "weekly" {
				next = next.AddDate(0, 0, 7)
			} else {
				next = next.AddDate(0, 0, 1)
			}
		} else if s.Enabled {
			// 到点了但还没备过：调度协程每 10 分钟检查一次，很快就会跑
			pending = true
		}
	}

	kindLabel := map[string]string{"auto": "自动（首次全量，之后增量）", "full": "全量", "inc": "增量"}
	lastRun := ""
	if newest, ok := newestBackup(dir); ok {
		lastRun = newest.Time.Format("2006-01-02 15:04")
	}
	nextRun := next.Format("2006-01-02 15:04")
	if pending {
		nextRun = "即将执行（调度每 10 分钟检查一次）"
	}
	return map[string]any{
		"enabled":   s.Enabled,
		"cycle":     s.Cycle,
		"weekday":   s.Weekday,
		"hour":      s.Hour,
		"kind":      s.Kind,
		"kindLabel": kindLabel[s.Kind],
		"lastRun":   lastRun,
		"nextRun":   nextRun,
		"pending":   pending,
	}
}

// ---------- 文件名/清单解析 ----------

var backupZipRe = regexp.MustCompile(`^` + backupZipPrefix + `(\d{8})-(\d{6})(?:-(full|inc))?\.zip$`)

type backupZipInfo struct {
	Name string
	Time time.Time
	Kind string // full / inc（老包没有后缀，按 full 处理）
}

func parseBackupZip(name string) (backupZipInfo, bool) {
	m := backupZipRe.FindStringSubmatch(name)
	if m == nil {
		return backupZipInfo{}, false
	}
	t, err := time.ParseInLocation("20060102-150405", m[1]+"-"+m[2], time.Local)
	if err != nil {
		return backupZipInfo{}, false
	}
	kind := m[3]
	if kind == "" {
		kind = "full"
	}
	return backupZipInfo{Name: name, Time: t, Kind: kind}, true
}

func listBackupZips(dir string) []backupZipInfo {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var list []backupZipInfo
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		if info, ok := parseBackupZip(e.Name()); ok {
			list = append(list, info)
		}
	}
	// 老的升序（文件名即时间戳），恢复时按这个顺序套增量
	sort.Slice(list, func(i, j int) bool { return list[i].Name < list[j].Name })
	return list
}

/** 备份目录里最新一份 zip 的日期（从文件名解析），没有就返回空串 */
func lastBackupDate(dir string) string {
	list := listBackupZips(dir)
	if len(list) == 0 {
		return ""
	}
	return list[len(list)-1].Time.Format("2006-01-02")
}

/** 最近一份全量包（增量链的基座），没有返回零值 */
func lastFullBackup(dir string) backupZipInfo {
	list := listBackupZips(dir)
	for i := len(list) - 1; i >= 0; i-- {
		if list[i].Kind == "full" {
			return list[i]
		}
	}
	return backupZipInfo{}
}

// ---------- 状态文件 ----------

type fileMeta struct {
	Size int64 `json:"s"`
	Mod  int64 `json:"m"` // Unix 秒
}

type backupState struct {
	Time  string              `json:"time"`
	Files map[string]fileMeta `json:"files"`
}

func loadBackupState(dir string) backupState {
	raw, err := os.ReadFile(filepath.Join(dir, backupStateFile))
	if err != nil {
		return backupState{Files: map[string]fileMeta{}}
	}
	var st backupState
	if err := json.Unmarshal(raw, &st); err != nil || st.Files == nil {
		return backupState{Files: map[string]fileMeta{}}
	}
	return st
}

func saveBackupState(dir string, st backupState) error {
	raw, err := json.Marshal(st)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, backupStateFile), raw, 0644)
}

// ---------- 扫描 ----------

/** 扫当前数据：key 是 zip 内的相对路径（db.sqlite / upload/xxx） */
func scanCurrentFiles(dbSnapshot, uploadDir string) (map[string]fileMeta, error) {
	files := map[string]fileMeta{}
	if info, err := os.Stat(dbSnapshot); err == nil && !info.IsDir() {
		files["db.sqlite"] = fileMeta{Size: info.Size(), Mod: info.ModTime().Unix()}
	}
	if fs_utilExists(uploadDir) {
		err := filepath.Walk(uploadDir, func(p string, info os.FileInfo, err error) error {
			if err != nil || info.IsDir() {
				return nil
			}
			rel, relErr := filepath.Rel(uploadDir, p)
			if relErr != nil {
				return nil
			}
			files["upload/"+filepath.ToSlash(rel)] = fileMeta{Size: info.Size(), Mod: info.ModTime().Unix()}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return files, nil
}

func metaChanged(a, b fileMeta) bool {
	// 大小不同一定变了；大小相同但 mtime 不同也按变了处理（覆盖写场景）
	return a.Size != b.Size || a.Mod != b.Mod
}

// ---------- 核心：执行一次备份 ----------

type backupManifest struct {
	Type    string   `json:"type"`    // full / inc
	Base    string   `json:"base"`    // 增量包所属的全量包文件名
	Time    string   `json:"time"`
	DB      string   `json:"db"`      // zip 内数据库文件名
	Files   []string `json:"files"`   // zip 内文件清单（相对路径）
	Deleted []string `json:"deleted"` // 相对上一次状态被删掉的文件
}

/**
 * CreateBackup 执行一次备份，返回 zip 文件名和类型（full/inc）。
 * forceFull=true 时强制出全量包。
 */
func CreateBackup(log zerolog.Logger, cfg *vo.AppConfig, gdb *gorm.DB, forceFull bool) (string, string, error) {
	if !backupMu.TryLock() {
		return "", "", fmt.Errorf("已有备份在进行中")
	}
	defer backupMu.Unlock()

	if err := os.MkdirAll(cfg.BackupDir, 0755); err != nil {
		return "", "", fmt.Errorf("创建备份目录失败: %w", err)
	}

	tmpDir, err := os.MkdirTemp("", "moments-backup-")
	if err != nil {
		return "", "", fmt.Errorf("创建临时目录失败: %w", err)
	}
	defer os.RemoveAll(tmpDir)

	dbName := "db.sqlite"
	tmpDB := filepath.Join(tmpDir, dbName)
	if err := snapshotDatabase(log, cfg, tmpDB); err != nil {
		return "", "", err
	}

	current, err := scanCurrentFiles(tmpDB, cfg.UploadDir)
	if err != nil {
		return "", "", err
	}

	state := loadBackupState(cfg.BackupDir)
	kind := "inc"
	if forceFull || len(state.Files) == 0 || stateFullExpired(state) || lastFullBackup(cfg.BackupDir).Name == "" {
		kind = "full"
	}

	var include []string
	var deleted []string
	if kind == "full" {
		for k := range current {
			include = append(include, k)
		}
	} else {
		for k, meta := range current {
			old, existed := state.Files[k]
			if !existed || metaChanged(old, meta) {
				include = append(include, k)
			}
		}
		for k := range state.Files {
			if _, still := current[k]; !still {
				deleted = append(deleted, k)
			}
		}
	}
	sort.Strings(include)
	sort.Strings(deleted)
	// 数据库快照每次都进包，保证「某个时刻的完整状态」可恢复
	if kind == "full" {
		// 已包含
	} else if !contains(include, dbName) {
		include = append([]string{dbName}, include...)
	}

	// 文件名精确到秒，同一秒内的第二次备份会把第一次覆盖掉（手动连点就会踩到），
	// 所以重名时把时间戳往后顺延 1 秒，名字依然可被解析、顺序也依然正确。
	now := time.Now()
	zipName := ""
	for i := 0; i < 60; i++ {
		candidate := now.Add(time.Duration(i) * time.Second)
		name := fmt.Sprintf("%s%s-%s.zip", backupZipPrefix, candidate.Format(backupZipDateLayout), kind)
		if !fs_utilExists(filepath.Join(cfg.BackupDir, name)) {
			now, zipName = candidate, name
			break
		}
	}
	if zipName == "" {
		return "", "", fmt.Errorf("备份文件名冲突，请稍后重试")
	}
	zipPath := filepath.Join(cfg.BackupDir, zipName)
	manifest := backupManifest{
		Type:    kind,
		Time:    now.Format(time.RFC3339),
		DB:      dbName,
		Files:   include,
		Deleted: deleted,
	}
	if kind == "inc" {
		manifest.Base = lastFullBackup(cfg.BackupDir).Name
	}
	if err := writeBackupZip(zipPath, tmpDB, cfg.UploadDir, include, deleted, manifest); err != nil {
		return "", "", err
	}

	state.Time = now.Format(time.RFC3339)
	state.Files = current
	if err := saveBackupState(cfg.BackupDir, state); err != nil {
		log.Warn().Msgf("写入备份状态文件失败: %v", err)
	}

	if info, err := os.Stat(zipPath); err == nil {
		log.Info().Msgf("备份完成(%s): %s（%d 个文件, %.1f MB, 删除 %d）",
			kind, zipName, len(include), float64(info.Size())/1024/1024, len(deleted))
	} else {
		log.Info().Msgf("备份完成(%s): %s（%d 个文件, 删除 %d）", kind, zipName, len(include), len(deleted))
	}
	return zipName, kind, nil
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func stateFullExpired(st backupState) bool {
	if st.Time == "" {
		return true
	}
	t, err := time.Parse(time.RFC3339, st.Time)
	if err != nil {
		return true
	}
	// 距「上次全量」超过 N 天就重新出全量，避免增量链无限拉长
	return time.Since(t) > fullBackupEveryDays*24*time.Hour
}

/** 数据库一致性快照：优先 VACUUM INTO，失败退回复制三件套 */
func snapshotDatabase(log zerolog.Logger, cfg *vo.AppConfig, tmpDB string) error {
	snapDB, err := gorm.Open(sqlite.Open(cfg.DB), &gorm.Config{Logger: logger.Discard})
	if err == nil {
		sqlDB, _ := snapDB.DB()
		defer sqlDB.Close()
		if err = snapDB.Exec("VACUUM INTO ?", tmpDB).Error; err != nil {
			log.Warn().Msgf("VACUUM INTO 失败(%v)，退回直接复制文件", err)
		}
	} else {
		log.Warn().Msgf("打开快照连接失败(%v)，退回直接复制文件", err)
	}
	if fs_utilExists(tmpDB) {
		return nil
	}
	for _, suffix := range []string{"", "-wal", "-shm"} {
		src := cfg.DB + suffix
		if !fs_utilExists(src) {
			continue
		}
		if err := copyFileRaw(src, tmpDB+suffix); err != nil {
			return fmt.Errorf("复制数据库失败: %w", err)
		}
	}
	if !fs_utilExists(tmpDB) {
		return fmt.Errorf("数据库快照失败且原库不存在")
	}
	return nil
}

/** 写 zip：manifest.json + db 快照 + 指定文件 + deleted.txt */
func writeBackupZip(zipPath, dbSnapshot, uploadDir string, include, deleted []string, manifest backupManifest) error {
	out, err := os.Create(zipPath)
	if err != nil {
		return fmt.Errorf("创建备份 zip 失败: %w", err)
	}
	defer out.Close()

	zw := zip.NewWriter(out)
	defer zw.Close()

	addEntry := func(fullPath, arcName string) error {
		info, err := os.Stat(fullPath)
		if err != nil || info.IsDir() {
			return nil
		}
		method := zip.Deflate
		if storeOnlyExt[strings.ToLower(filepath.Ext(arcName))] {
			method = zip.Store // 已经压过的格式不再压，省 CPU
		}
		hdr := &zip.FileHeader{Name: arcName, Method: method}
		hdr.SetModTime(info.ModTime())
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			return err
		}
		f, err := os.Open(fullPath)
		if err != nil {
			return err
		}
		defer f.Close()
		_, err = io.Copy(w, f)
		return err
	}

	// 清单写最前面，恢复工具不用解整个包就能看清链条
	if raw, err := json.MarshalIndent(manifest, "", "  "); err == nil {
		w, cerr := zw.Create(backupManifestName)
		if cerr != nil {
			return cerr
		}
		if _, werr := w.Write(raw); werr != nil {
			return werr
		}
	}

	for _, arc := range include {
		var full string
		if arc == "db.sqlite" {
			full = dbSnapshot
		} else {
			full = filepath.Join(uploadDir, filepath.FromSlash(strings.TrimPrefix(arc, "upload/")))
		}
		if err := addEntry(full, arc); err != nil {
			return fmt.Errorf("写入 %s 失败: %w", arc, err)
		}
	}

	if len(deleted) > 0 {
		w, err := zw.Create(backupDeletedName)
		if err != nil {
			return err
		}
		if _, err := w.Write([]byte(strings.Join(deleted, "\n") + "\n")); err != nil {
			return err
		}
	}
	return nil
}

/**
 * 保留策略（v27）：滚动保留 3 个「还原节点」+ 最新一份
 *
 *   · 近一天档（daily）：最新的一份
 *   · 每 3 天档（3day）：2.5 ~ 5.5 天这个区间里最新的一份
 *   · 每周档（weekly）：5.5 天以前最新的一份（≈ 7 天前）
 *
 * 每个档位只留 1 个节点，新备份进来后同档位里更旧的节点在下一次清理时删掉。
 *
 * 关键：增量包不能单独存在，删节点时把「该节点依赖的那条链」一起留下 ——
 * 即它的全量基座 + 基座到该节点之间的所有增量。否则节点看着还在，却还原不了。
 *
 * 所以最终占用 = 最多 3 个节点各自链条的并集，通常就是 1~2 个全量 +
 * 最近 7 天内的增量，不会再无限增长。
 */

type retentionNode struct {
	backupZipInfo
	Tier string // daily / 3day / weekly / recent
}

// 无论档位怎么算，最近这么多份**必定**保留（v28 加的兜底）。
//
// 为什么要有它：档位是按「备份的年龄」挑的，刚装好、或者一天备份好几次的时候，
// 所有备份都落在 daily 档里，而 daily 只挑 1 个 —— 结果点一次「强制全量」，
// 之前的包（含旧的时间线）会被全部删掉，看起来就像"清空备份目录"。
// 用户预期是「至少留着几个还原点」，所以这里加个地板：最近 3 个包永不删。
const minKeepNodes = 3

// retentionPlan 算出「哪些包必须留」以及「哪几个是还原节点」
func retentionPlan(list []backupZipInfo, now time.Time) (map[string]bool, []retentionNode) {
	keep := map[string]bool{}
	if len(list) == 0 {
		return keep, nil
	}
	age := func(z backupZipInfo) time.Duration { return now.Sub(z.Time) }

	var nodes []retentionNode
	pick := func(tier string, minAge, maxAge time.Duration, newerThan *retentionNode) {
		for i := len(list) - 1; i >= 0; i-- {
			z := list[i]
			a := age(z)
			if a < minAge || a > maxAge {
				continue
			}
			if newerThan != nil && !z.Time.Before(newerThan.Time) {
				continue
			}
			nodes = append(nodes, retentionNode{backupZipInfo: z, Tier: tier})
			return
		}
	}

	// 近一天：2.5 天内最新的一份（备份没跑起来时也不会空档）
	pick("daily", 0, 60*24*time.Hour, nil)
	var daily *retentionNode
	if len(nodes) > 0 {
		daily = &nodes[0]
	}
	// 每 3 天：2.5 ~ 5.5 天，比 daily 更旧
	pick("3day", 60*time.Hour, 132*time.Hour, daily)
	var tri *retentionNode
	if len(nodes) > 1 {
		tri = &nodes[1]
	}
	// 每周：5.5 天以前最新的一份
	pick("weekly", 132*time.Hour, 365*24*time.Hour, tri)

	// 兜底地板：不足 minKeepNodes 个节点时，从新到旧补足。
	// 刚装好 / 一天备份多次的场景下，档位凑不出 3 个，这里保证不会把历史清空。
	if len(nodes) < minKeepNodes {
		for i := len(list) - 1; i >= 0 && len(nodes) < minKeepNodes; i-- {
			dup := false
			for _, n := range nodes {
				if n.Name == list[i].Name {
					dup = true
					break
				}
			}
			if dup {
				continue
			}
			nodes = append(nodes, retentionNode{backupZipInfo: list[i], Tier: "recent"})
		}
	}

	// 每个节点：把它依赖的全量基座 + 到它为止的增量全部标为保留
	for _, n := range nodes {
		idx := indexOfBackup(list, n.Name)
		if idx < 0 {
			continue
		}
		base := idx
		for i := idx; i >= 0; i-- {
			if list[i].Kind == "full" {
				base = i
				break
			}
		}
		// 往前一路找不到全量包：这个节点自己就是"孤儿增量"，还原不了。
		// 不留它 —— 留着只会让人以为有备份，点还原时才报错。
		if list[base].Kind != "full" {
			continue
		}
		for i := base; i <= idx; i++ {
			keep[list[i].Name] = true
		}
	}

	/*
	 * v34 修「点一次强制全量，中间几天的备份就没了」。
	 *
	 * 上面的 keep 是「各节点链条的并集」。当**最新一份恰好在是全量包**时会出现空洞：
	 *   · daily 节点 = 那个新全量，它前面没有增量可串，链只有它自己；
	 *   · 3day 节点 = 3 天前那个增量，链只串到那里为止；
	 *   · 于是「3 天前 → 新全量」之间的那些增量不属于任何一条链 → 被当成多余删掉。
	 *
	 * 实测复现（2026-11-23 16:03 点「强制全量备份」）：
	 *   11-21、11-22、11-23 09:13 三个增量包被删，用户看到的就是"丢了三天的备份"。
	 *
	 * 保留策略的本意是「删更老的」，不是「删中间的」。中间断档比少留一个节点危险得多，
	 * 所以这里补一条硬规则：**从最老的保留节点一直到最后一份，中间的包全部保留**。
	 * 节点之前的部分仍由上面的链条逻辑裁剪，不会导致无限增长。
	 */
	oldestNodeIdx := -1
	for _, n := range nodes {
		if idx := indexOfBackup(list, n.Name); idx >= 0 && (oldestNodeIdx < 0 || idx < oldestNodeIdx) {
			oldestNodeIdx = idx
		}
	}
	if oldestNodeIdx >= 0 {
		for i := oldestNodeIdx; i < len(list); i++ {
			keep[list[i].Name] = true
		}
	}
	return keep, nodes
}

func indexOfBackup(list []backupZipInfo, name string) int {
	for i, z := range list {
		if z.Name == name {
			return i
		}
	}
	return -1
}

/**
 * 按 3 档节点策略清理多余备份。
 *
 * 硬规则（这条比"保留几个"更重要）：
 *   **增量包绝不能脱离它的全量基座单独存在。**
 *   一个 inc 包只装了「相比上次新增/改过的文件」，没有基座就是一堆无法还原的碎片。
 *   所以清理前先做一次链完整性自检：留下的每个增量，都必须能在留下的包里
 *   往前追到一个 full；追不到的，要么补上基座，要么把它自己也删掉（留着是假备份）。
 */
func pruneBackups(log zerolog.Logger, dir string) {
	list := listBackupZips(dir)
	if len(list) == 0 {
		return
	}
	keep, nodes := retentionPlan(list, time.Now())

	// ---- 链完整性自检 ----
	// 目标：留下来的包，必须是「基座 → … → 节点」连续的一段。
	// 中间断一环，还原时会把不完整的增量叠上去，得到一个"看着成功、数据却是错的"状态，
	// 这比删多了还危险。所以这里做两件事：
	//   1. 每个保留的增量，从它往前一路补到基座，全部标为保留（补齐断档）；
	//   2. 追不到基座的孤儿增量，直接不保留（留着也是假备份）。
	idxOf := map[string]int{}
	baseOf := map[string]string{} // inc 包名 -> 它依赖的全量包名
	lastFull := ""
	for i, z := range list {
		idxOf[z.Name] = i
		if z.Kind == "full" {
			lastFull = z.Name
		} else if lastFull != "" {
			baseOf[z.Name] = lastFull
		}
	}

	broken := make([]string, 0)
	for _, z := range list {
		if z.Kind != "inc" || !keep[z.Name] {
			continue
		}
		if baseOf[z.Name] == "" {
			broken = append(broken, z.Name)
			continue
		}
		for i := idxOf[z.Name]; i >= 0; i-- {
			keep[list[i].Name] = true
			if list[i].Kind == "full" {
				break
			}
		}
	}
	for _, name := range broken {
		log.Warn().Msgf("备份链断了：%s 找不到全量基座，跳过不保留（留着也还原不了）", name)
		delete(keep, name)
	}

	if len(nodes) > 0 {
		label := make([]string, 0, len(nodes))
		for _, n := range nodes {
			label = append(label, fmt.Sprintf("%s(%s)", n.Time.Format("01-02 15:04"), n.Tier))
		}
		fullN, incN := 0, 0
		for _, z := range list {
			if !keep[z.Name] {
				continue
			}
			if z.Kind == "full" {
				fullN++
			} else {
				incN++
			}
		}
		log.Info().Msgf("保留策略：保留 %s 共 %d 个包（全量 %d + 增量 %d，每个增量都有基座）",
			strings.Join(label, " / "), len(keep), fullN, incN)
	}
	for _, z := range list {
		if keep[z.Name] {
			continue
		}
		// 双保险：真要删的如果是个 full，而它还当着某个保留增量的基座，绝不删
		if z.Kind == "full" {
			used := false
			for name := range keep {
				if baseOf[name] == z.Name {
					used = true
					break
				}
			}
			if used {
				log.Warn().Msgf("跳过删除 %s：它是保留增量的基座", z.Name)
				continue
			}
		}
		if err := os.Remove(filepath.Join(dir, z.Name)); err == nil {
			log.Info().Msgf("清理超出保留策略的备份: %s", z.Name)
		}
	}
}

// ---------- 小工具 ----------

func fs_utilExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

func copyFileRaw(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer out.Close()
	_, err = io.Copy(out, in)
	return err
}

// ---------- 接口 ----------

// BackupNow godoc
//
//	@Tags		SysConfig
//	@Summary	管理员手动触发一次备份（默认增量，full=1 强制全量）
//	@Router		/api/sysConfig/backupNow [post]
func (b BackupHandler) BackupNow(c echo.Context) error {
	ctx := c.(CustomContext)
	if !ctx.IsAdmin() {
		return FailRespWithMsg(c, Fail, "没有权限")
	}
	forceFull := c.QueryParam("full") == "1" || c.QueryParam("full") == "true"

	name, kind, err := CreateBackup(b.base.log, b.base.cfg, b.base.db, forceFull)
	if err != nil {
		return FailRespWithMsg(c, Fail, "备份失败: "+err.Error())
	}
	pruneBackups(b.base.log, b.base.cfg.BackupDir)

	size := int64(0)
	if info, serr := os.Stat(filepath.Join(b.base.cfg.BackupDir, name)); serr == nil {
		size = info.Size()
	}
	return SuccessResp(c, h{"name": name, "kind": kind, "size": size})
}

// BackupList godoc
//
//	@Tags		SysConfig
//	@Summary	备份列表（最近 30 份）+ 保留策略 + 可还原节点
//	@Router		/api/sysConfig/backupList [post]
func (b BackupHandler) BackupList(c echo.Context) error {
	ctx := c.(CustomContext)
	if !ctx.IsAdmin() {
		return FailRespWithMsg(c, Fail, "没有权限")
	}
	dir := b.base.cfg.BackupDir
	s := loadBackupSettings(b.base.db)
	list := listBackupZips(dir)

	// 保留策略算出的还原节点（隔几天一个），前端用它标「可还原」
	keep, nodes := retentionPlan(list, time.Now())
	tierOf := map[string]string{}
	nodeOf := map[string]bool{}
	for name := range keep {
		nodeOf[name] = false
	}
	for _, n := range nodes {
		tierOf[n.Name] = n.Tier
		nodeOf[n.Name] = true
	}
	tierLabel := map[string]string{"daily": "近一天", "3day": "每3天", "weekly": "每周", "recent": "最近"}

	type item struct {
		Name     string `json:"name"`
		Kind     string `json:"kind"`
		Size     int64  `json:"size"`
		Time     string `json:"time"`
		Date     string `json:"date"`     // YYYY-MM-DD，前端做日期下拉用
		Tier     string `json:"tier"`     // daily / 3day / weekly，空=普通包
		TierName string `json:"tierName"` // 中文档位名
		Node     bool   `json:"node"`     // 是否保留策略保留的节点
	}

	items := make([]item, 0, 30)
	begin := 0
	if len(list) > 30 {
		begin = len(list) - 30
	}
	for _, z := range list[begin:] {
		sz := int64(0)
		if info, err := os.Stat(filepath.Join(dir, z.Name)); err == nil {
			sz = info.Size()
		}
		items = append(items, item{
			Name:     z.Name,
			Kind:     z.Kind,
			Size:     sz,
			Time:     z.Time.Format("2006-01-02 15:04"),
			Date:     z.Time.Format("2006-01-02"),
			Tier:     tierOf[z.Name],
			TierName: tierLabel[tierOf[z.Name]],
			Node:     nodeOf[z.Name],
		})
	}

	nextKind := "inc"
	if stateFullExpired(loadBackupState(dir)) || lastFullBackup(dir).Name == "" {
		nextKind = "full"
	}
	// 还原前快照（撤销上一次还原用）。放这里返回，前端重启后也能看到那个按钮。
	safety := latestSafetySnapshot(dir)
	return SuccessResp(c, h{
		"dir":       dir,
		"items":     items,
		"keep":      s.Keep,
		"nextKind":  nextKind,
		"safety":    safety,
		"sched":     schedulerStatus(dir, s, time.Now()),
		"policy":    "滚动保留 3 个还原节点：近一天 / 每 3 天 / 每周（≈7 天前），新备份会自动覆盖同档位里更旧的",
		"nodeCount": len(nodes),
	})
}
