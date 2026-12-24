package handler

import (
	"archive/zip"
	"context"
	"database/sql"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/kingwrcy/moments/vo"
	"github.com/labstack/echo/v4"
	"github.com/rs/zerolog"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

/**
 * 备份还原（v27）。
 *
 * 目标：在设置页选一个备份节点，点一下就把**当前容器**的数据整体回到那个时刻，
 * 不用 SSH、不用敲命令、不用手动解 zip。
 *
 * 还原分两步：
 *   ① 回放备份链到一个临时目录 —— 从该节点所属的「全量包」开始，
 *      按时间顺序解它后面的每个增量包，每解一个就把 deleted.txt 里列的文件删掉。
 *      解完的临时目录 = 那个时刻的完整快照（db.sqlite + upload/）。
 *   ② 把快照写回现网 ——
 *      · 数据库：ATTACH 备份库，逐表 DELETE + INSERT（在主连接里做，不用停服、不用重启）
 *      · 上传文件：以快照为准做一次「目录同步」——快照里没有的删掉，有的覆盖/补齐
 *
 * 为什么不直接把 db.sqlite 文件替换掉：进程手里握着旧的 SQLite 连接（inode），
 * 换文件后写入会落到已被替换的旧文件上，必须重启才能生效；
 * ATTACH + 逐表导入是「在线热替换」，还原完立刻生效，服务不中断。
 *
 * 刻意不做的事：
 *   · SysConfig 表不回滚（里面是系统配置 + 备份设置，回滚会把「还原」这项配置本身也还原掉，
 *     且进程内存里的配置是启动时加载的，改库不会立刻生效，容易让人以为没生效）
 *   · 动手前先用 VACUUM INTO 给当前库留一份 pre-restore-*.sqlite 保命快照
 *   · 还原完把 .backup-state.json 删掉 —— 时间线已经变了，
 *     下一次备份必须重新出全量，否则增量会接在旧时间线上、越备越乱
 */

var restoreMu sync.Mutex

type tableStat struct {
	Name string `json:"name"`
	Rows int64  `json:"rows"`
}

type restoreSummary struct {
	Node            string      `json:"node"`       // 还原到的备份包文件名
	NodeTime        string      `json:"nodeTime"`   // 节点时间
	Kind            string      `json:"kind"`       // full / inc
	Zips            []string    `json:"zips"`       // 回放了哪些包（全量 → 增量）
	FilesAdded      int         `json:"filesAdded"` // 新增的上传文件
	FilesOverwrite  int         `json:"filesOverwritten"`
	FilesDeleted    int         `json:"filesDeleted"`
	UploadTotal     int         `json:"uploadTotal"` // 还原后 upload 里的文件总数
	Tables          []tableStat `json:"tables"`
	ElapsedMs       int64       `json:"elapsedMs"`
	SafetyDb        string      `json:"safetyDb"` // 还原前的数据库保命快照
	Note            string      `json:"note"`
	NeedRestartHint bool        `json:"needRestartHint"`
}

/**
 * replayChain 把「节点所属的那条备份链」回放到 outDir，
 * 返回用到了哪些包、写了多少文件、删了多少文件。
 */
func replayChain(dir string, node backupZipInfo, outDir string) ([]string, int, int, error) {
	list := listBackupZips(dir)
	if len(list) == 0 {
		return nil, 0, 0, fmt.Errorf("备份目录里没有任何备份包")
	}

	nodeIdx := -1
	for i, z := range list {
		if z.Name == node.Name {
			nodeIdx = i
			break
		}
	}
	if nodeIdx < 0 {
		return nil, 0, 0, fmt.Errorf("找不到备份包: %s", node.Name)
	}

	// 往前找这个节点依赖的全量包（增量包自己还原不了，必须带基座）
	baseIdx := nodeIdx
	for i := nodeIdx; i >= 0; i-- {
		if list[i].Kind == "full" {
			baseIdx = i
			break
		}
	}
	if list[baseIdx].Kind != "full" {
		return nil, 0, 0, fmt.Errorf("备份链缺少全量基座，无法还原（请先手动做一次全量备份）")
	}

	var used []string
	written, deleted := 0, 0
	for i := baseIdx; i <= nodeIdx; i++ {
		path := filepath.Join(dir, list[i].Name)
		zf, err := zip.OpenReader(path)
		if err != nil {
			return nil, written, deleted, fmt.Errorf("打开备份包失败 %s: %w", list[i].Name, err)
		}
		var dels []string
		for _, f := range zf.File {
			if f.Name == backupManifestName {
				continue
			}
			if f.Name == backupDeletedName {
				rc, e := f.Open()
				if e == nil {
					raw, _ := io.ReadAll(rc)
					rc.Close()
					for _, line := range strings.Split(string(raw), "\n") {
						if s := strings.TrimSpace(line); s != "" {
							dels = append(dels, s)
						}
					}
				}
				continue
			}
			if err := extractZipFile(f, filepath.Join(outDir, filepath.FromSlash(f.Name))); err != nil {
				zf.Close()
				return nil, written, deleted, fmt.Errorf("解包失败 %s: %w", f.Name, err)
			}
			written++
		}
		zf.Close()
		for _, rel := range dels {
			target := filepath.Join(outDir, filepath.FromSlash(rel))
			if err := os.Remove(target); err == nil {
				deleted++
			}
		}
		used = append(used, list[i].Name)
	}
	return used, written, deleted, nil
}

func extractZipFile(f *zip.File, dest string) error {
	if err := os.MkdirAll(filepath.Dir(dest), 0755); err != nil {
		return err
	}
	rc, err := f.Open()
	if err != nil {
		return err
	}
	defer rc.Close()
	out, err := os.Create(dest)
	if err != nil {
		return err
	}
	defer out.Close()
	_, err = io.Copy(out, rc)
	return err
}

/** 以快照为准同步 upload 目录：快照里没有的删掉，有的覆盖/补齐 */
func syncUploadDir(uploadDir, snapshotDir string) (added, overwritten, deleted int, total int, err error) {
	want := map[string]bool{}
	if fs_utilExists(snapshotDir) {
		werr := filepath.Walk(snapshotDir, func(p string, info os.FileInfo, e error) error {
			if e != nil || info.IsDir() {
				return nil
			}
			rel, rerr := filepath.Rel(snapshotDir, p)
			if rerr != nil {
				return nil
			}
			want[filepath.ToSlash(rel)] = true
			return nil
		})
		if werr != nil {
			return 0, 0, 0, 0, werr
		}
	}

	if err = os.MkdirAll(uploadDir, 0755); err != nil {
		return 0, 0, 0, 0, err
	}

	// ① 现网里「快照没有」的文件 = 该节点之后新增的，删掉
	current := map[string]bool{}
	werr := filepath.Walk(uploadDir, func(p string, info os.FileInfo, e error) error {
		if e != nil || info.IsDir() {
			return nil
		}
		rel, rerr := filepath.Rel(uploadDir, p)
		if rerr != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)
		current[rel] = true
		if !want[rel] {
			if rmErr := os.Remove(p); rmErr == nil {
				deleted++
			}
		}
		return nil
	})
	if werr != nil {
		return added, overwritten, deleted, 0, werr
	}

	// ② 快照里的文件全部写回（已存在=覆盖，不存在=新增）
	for rel := range want {
		src := filepath.Join(snapshotDir, filepath.FromSlash(rel))
		dst := filepath.Join(uploadDir, filepath.FromSlash(rel))
		if current[rel] {
			overwritten++
		} else {
			added++
		}
		if e := os.MkdirAll(filepath.Dir(dst), 0755); e != nil {
			return added, overwritten, deleted, 0, e
		}
		if e := copyFileRaw(src, dst); e != nil {
			return added, overwritten, deleted, 0, e
		}
	}
	return added, overwritten, deleted, len(want), nil
}

/**
 * restoreLiveDB 把备份库的数据逐表导进正在用的库。
 *
 * 必须钉在**同一个连接**上做：SQLite 的 ATTACH 是连接级的，
 * 走 gorm 的连接池很可能 ATTACH 在 A 连接、后续查询跑在 B 连接，
 * 直接报 "no such table: bk.Memo"。所以这里绕开 gorm，用 database/sql 的 Conn。
 */
func restoreLiveDB(log zerolog.Logger, gdb *gorm.DB, backupDBPath string) ([]tableStat, error) {
	ctx := context.Background()
	sqlDB, err := gdb.DB()
	if err != nil {
		return nil, fmt.Errorf("获取数据库连接失败: %w", err)
	}
	conn, err := sqlDB.Conn(ctx)
	if err != nil {
		return nil, fmt.Errorf("占用数据库连接失败: %w", err)
	}
	defer conn.Close()

	if _, err := conn.ExecContext(ctx, "PRAGMA busy_timeout=15000"); err != nil {
		log.Warn().Msgf("设置 busy_timeout 失败: %v", err)
	}
	if _, err := conn.ExecContext(ctx, "ATTACH DATABASE ? AS bk", backupDBPath); err != nil {
		return nil, fmt.Errorf("挂载备份库失败: %w", err)
	}
	defer func() {
		if _, e := conn.ExecContext(ctx, "DETACH DATABASE bk"); e != nil {
			log.Warn().Msgf("卸载备份库失败: %v", e)
		}
	}()

	live, err := listTables(conn, ctx, "main")
	if err != nil {
		return nil, err
	}
	bkTables, err := listTables(conn, ctx, "bk")
	if err != nil {
		return nil, err
	}
	inBackup := map[string]bool{}
	for _, t := range bkTables {
		inBackup[t] = true
	}

	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("开启事务失败: %w", err)
	}

	// 先把「当前库」和「备份库」每张表的列名都取出来。
	// 必须在 BeginTx 之后仍然通过 tx 查询，否则会和事务抢同一个连接。
	liveCols := make(map[string][]string, len(live))
	for _, t := range live {
		cols, e := tableColumns(ctx, tx, "main", t)
		if e != nil {
			tx.Rollback()
			return nil, e
		}
		liveCols[t] = cols
	}
	bkCols := make(map[string][]string, len(bkTables))
	for _, t := range bkTables {
		cols, e := tableColumns(ctx, tx, "bk", t)
		if e != nil {
			tx.Rollback()
			return nil, e
		}
		bkCols[t] = cols
	}

	stats := make([]tableStat, 0, len(live))
	for _, t := range live {
		if t == "SysConfig" {
			continue // 系统配置不回滚，见文件头说明
		}
		if !inBackup[t] {
			log.Warn().Msgf("备份库里没有表 %s，跳过", t)
			continue
		}
		if _, e := tx.ExecContext(ctx, fmt.Sprintf("DELETE FROM main.%q", t)); e != nil {
			tx.Rollback()
			return nil, fmt.Errorf("清空表 %s 失败: %w", t, e)
		}

		/*
		 * v50 修的关键 bug：以前是
		 *     INSERT INTO main.X SELECT * FROM bk.X
		 * 不带列名。备份是**旧版本**生成的，列数比现在的表少一个
		 * （v47 给 Memo 加了 visibleGroups），于是必然报
		 *     table main.Memo has 19 columns but 18 values were supplied
		 * ——用户选的还原节点越旧就越还原不了，看起来像"数据坏了"。
		 *
		 * 现在列出两张表的**列交集**：备份里有几列就搬几列，
		 * 新增列走表定义里的 DEFAULT（visibleGroups 的默认值是空串，
		 * 语义正好就是"所有人可见"，还原后行为正确）。
		 * 反过来，备份里多出来的列（降级还原）也会被自动忽略。
		 */
		shared := intersectColumns(liveCols[t], bkCols[t])
		if len(shared) == 0 {
			log.Warn().Msgf("表 %s 在备份库与当前库里没有共同列，跳过", t)
			continue
		}
		if len(shared) < len(liveCols[t]) {
			log.Info().Msgf("表 %s 有 %d 个新列不在备份里，按默认值填充: %v",
				t, len(liveCols[t])-len(shared), missingColumns(liveCols[t], shared))
		}

		colList := quoteColumnList(shared)
		res, e := tx.ExecContext(ctx, fmt.Sprintf(
			"INSERT INTO main.%q (%s) SELECT %s FROM bk.%q", t, colList, colList, t))
		if e != nil {
			tx.Rollback()
			return nil, fmt.Errorf("导入表 %s 失败: %w", t, e)
		}
		rows, _ := res.RowsAffected()
		stats = append(stats, tableStat{Name: t, Rows: rows})
	}
	// 自增序列清掉，SQLite 会自动按 max(id)+1 走，避免还原后主键冲突
	if _, e := tx.ExecContext(ctx, "DELETE FROM sqlite_sequence"); e != nil {
		log.Warn().Msgf("重置自增序列失败: %v", e)
	}
	if e := tx.Commit(); e != nil {
		return nil, fmt.Errorf("提交还原事务失败: %w", e)
	}
	sort.Slice(stats, func(i, j int) bool { return stats[i].Name < stats[j].Name })
	return stats, nil
}

func listTables(conn *sql.Conn, ctx context.Context, schema string) ([]string, error) {
	rows, err := conn.QueryContext(ctx, fmt.Sprintf("SELECT name FROM %s.sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%%'", schema))
	if err != nil {
		return nil, fmt.Errorf("读取 %s 的表列表失败: %w", schema, err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var n string
		if e := rows.Scan(&n); e == nil {
			out = append(out, n)
		}
	}
	return out, nil
}

/** rowQuerier 让 tableColumns 既能接 *sql.Conn 也能接 *sql.Tx */
type rowQuerier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

/**
 * tableColumns 读一张表的列名（按定义顺序）。
 * PRAGMA table_info 的返回是 cid | name | type | notnull | dflt_value | pk。
 */
func tableColumns(ctx context.Context, q rowQuerier, schema, table string) ([]string, error) {
	rows, err := q.QueryContext(ctx, fmt.Sprintf("PRAGMA %s.table_info(%q)", schema, table))
	if err != nil {
		return nil, fmt.Errorf("读取 %s.%s 的列失败: %w", schema, table, err)
	}
	defer rows.Close()

	out := make([]string, 0, 24)
	for rows.Next() {
		var (
			cid     int
			name    string
			ctype   string
			notNull int
			dflt    sql.NullString
			pk      int
		)
		if e := rows.Scan(&cid, &name, &ctype, &notNull, &dflt, &pk); e != nil {
			return nil, fmt.Errorf("解析 %s.%s 的列失败: %w", schema, table, e)
		}
		out = append(out, name)
	}
	return out, nil
}

/** 两张表共有的列（按 live 的顺序，大小写不敏感） */
func intersectColumns(live, backup []string) []string {
	if len(live) == 0 || len(backup) == 0 {
		return nil
	}
	has := make(map[string]bool, len(backup))
	for _, c := range backup {
		has[strings.ToLower(c)] = true
	}
	out := make([]string, 0, len(live))
	for _, c := range live {
		if has[strings.ToLower(c)] {
			out = append(out, c)
		}
	}
	return out
}

/** live 里有、shared 里没有的列（只用于打日志） */
func missingColumns(live, shared []string) []string {
	keep := make(map[string]bool, len(shared))
	for _, c := range shared {
		keep[strings.ToLower(c)] = true
	}
	out := make([]string, 0, len(live))
	for _, c := range live {
		if !keep[strings.ToLower(c)] {
			out = append(out, c)
		}
	}
	return out
}

/** 把列名拼成 SQL 里的 "a", "b", "c" */
func quoteColumnList(cols []string) string {
	parts := make([]string, 0, len(cols))
	for _, c := range cols {
		parts = append(parts, `"`+strings.ReplaceAll(c, `"`, `""`)+`"`)
	}
	return strings.Join(parts, ", ")
}

/** 还原前给当前数据库留一份一致性快照，真出事还能捞回来 */
func saveSafetySnapshot(log zerolog.Logger, cfg *vo.AppConfig, dir string) string {
	name := fmt.Sprintf("pre-restore-%s.sqlite", time.Now().Format(backupZipDateLayout))
	dest := filepath.Join(dir, name)
	defer pruneSafetySnapshots(log, dir, 3)
	snapDB, err := gorm.Open(sqlite.Open(cfg.DB), &gorm.Config{Logger: logger.Discard})
	if err == nil {
		sqlDB, _ := snapDB.DB()
		defer sqlDB.Close()
		e := snapDB.Exec("VACUUM INTO ?", dest).Error
		if e == nil {
			log.Info().Msgf("还原前已保存当前数据库快照: %s", name)
			return name
		}
		log.Warn().Msgf("VACUUM INTO 失败，退回文件复制: %v", e)
	} else {
		log.Warn().Msgf("打开快照连接失败，退回文件复制: %v", err)
	}
	if e := copyFileRaw(cfg.DB, dest); e != nil {
		log.Warn().Msgf("保存还原前快照失败: %v", e)
		return ""
	}
	return name
}

/** pre-restore-*.sqlite 只留最近 keep 份，别让它无限堆在备份目录里 */
func pruneSafetySnapshots(log zerolog.Logger, dir string, keep int) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	var names []string
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		if strings.HasPrefix(e.Name(), "pre-restore-") && strings.HasSuffix(e.Name(), ".sqlite") {
			names = append(names, e.Name())
		}
	}
	if len(names) <= keep {
		return
	}
	sort.Sort(sort.Reverse(sort.StringSlice(names))) // 文件名带时间戳，倒序即最新在前
	for _, n := range names[keep:] {
		if err := os.Remove(filepath.Join(dir, n)); err == nil {
			log.Info().Msgf("清理旧的还原前快照: %s", n)
		}
	}
}

// Restore godoc
//
//	@Tags		SysConfig
//	@Summary	把当前数据还原到指定备份节点
//	@Router		/api/sysConfig/restore [post]
func (b BackupHandler) Restore(c echo.Context) error {
	ctx := c.(CustomContext)
	if !ctx.IsAdmin() {
		return FailRespWithMsg(c, Fail, "没有权限")
	}

	target := strings.TrimSpace(c.QueryParam("to"))
	if target == "" {
		return FailRespWithMsg(c, ParamError, "请先选择要还原的备份节点")
	}

	// 按「日期」选节点时前端可能只传日期，这里兜底：找当天最新的一份
	node, ok := resolveBackupNode(b.base.cfg.BackupDir, target)
	if !ok {
		return FailRespWithMsg(c, ParamError, "该日期没有可用的备份节点，请在下拉列表里选一个带时间的节点")
	}

	if !restoreMu.TryLock() {
		return FailRespWithMsg(c, Fail, "已有还原任务在进行中")
	}
	defer restoreMu.Unlock()
	b.base.log.Info().Msgf("开始还原到备份节点: %s", node.Name)
	start := time.Now()

	tmpDir, err := os.MkdirTemp("", "moments-restore-")
	if err != nil {
		return FailRespWithMsg(c, Fail, "创建临时目录失败: "+err.Error())
	}
	defer os.RemoveAll(tmpDir)

	used, written, dropped, err := replayChain(b.base.cfg.BackupDir, node, tmpDir)
	if err != nil {
		return FailRespWithMsg(c, Fail, "回放备份链失败: "+err.Error())
	}

	safety := saveSafetySnapshot(b.base.log, b.base.cfg, b.base.cfg.BackupDir)

	stats, err := restoreLiveDB(b.base.log, b.base.db, filepath.Join(tmpDir, "db.sqlite"))
	if err != nil {
		return FailRespWithMsg(c, Fail, "导入数据库失败: "+err.Error())
	}

	added, overwritten, deleted, total, err := syncUploadDir(b.base.cfg.UploadDir, filepath.Join(tmpDir, "upload"))
	if err != nil {
		return FailRespWithMsg(c, Fail, "同步上传文件失败: "+err.Error())
	}
	// 还原会把「备份点之后才有的文件」删掉，但目录壳子会留下来 ——
	// 用户看到的就是一堆「图片视频都没了、文件夹名字还在」的空目录，一起收掉
	pruneEmptyDirs(b.base.log, b.base.cfg.UploadDir)

	// 时间线变了：下次备份必须重新出全量，否则增量会接在旧时间线上
	if e := os.Remove(filepath.Join(b.base.cfg.BackupDir, backupStateFile)); e == nil {
		b.base.log.Info().Msg("已重置备份状态，下一次备份将生成全量包")
	}

	elapsed := time.Since(start).Milliseconds()
	summary := restoreSummary{
		Node:            node.Name,
		NodeTime:        node.Time.Format("2006-01-02 15:04:05"),
		Kind:            node.Kind,
		Zips:            used,
		FilesAdded:      added,
		FilesOverwrite:  overwritten,
		FilesDeleted:    deleted,
		UploadTotal:     total,
		Tables:          stats,
		ElapsedMs:       elapsed,
		SafetyDb:        safety,
		Note:            "系统配置（SysConfig）未回滚，保持当前值；其余数据已整体回到该节点",
		NeedRestartHint: false,
	}
	b.base.log.Info().Msgf("还原完成: 节点=%s 回放%d个包 解包%d项 删除%d项 文件 +%d/~%d/-%d 耗时%dms",
		node.Name, len(used), written, dropped, added, overwritten, deleted, elapsed)

	return SuccessResp(c, summary)
}

// ---------- 撤销上一次还原（v28） ----------

type undoSummary struct {
	Snapshot     string      `json:"snapshot"`
	SnapshotTime string      `json:"snapshotTime"`
	Tables       []tableStat `json:"tables"`
	ElapsedMs    int64       `json:"elapsedMs"`
	Note         string      `json:"note"`
}

/** 备份目录里最新的一份 pre-restore-*.sqlite */
func latestSafetySnapshot(dir string) string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
	best := ""
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		n := e.Name()
		if !strings.HasPrefix(n, "pre-restore-") || !strings.HasSuffix(n, ".sqlite") {
			continue
		}
		// 文件名带 YYYYMMDD-HHMMSS，字典序最大即最新
		if n > best {
			best = n
		}
	}
	return best
}

/**
 * UndoRestore 用最近一次「还原前保存的数据库快照」把库退回去。
 *
 * 这是给「手一抖还原错了」准备的后悔药：
 * 每次还原前系统都会 VACUUM INTO 一份 pre-restore-YYYYMMDD-HHMMSS.sqlite，
 * 点一下这里就把库换回还原之前的样子。
 *
 * 注意（界面也要写清楚）：**只回滚数据库**。
 * 上传的图片/视频是还原时同步改过的，撤销不会再动它们 ——
 * 因为快照里只有库，没有文件清单，硬推文件只会推错。
 */
func (b BackupHandler) UndoRestore(c echo.Context) error {
	ctx := c.(CustomContext)
	if !ctx.IsAdmin() {
		return FailRespWithMsg(c, Fail, "没有权限")
	}
	dir := b.base.cfg.BackupDir
	snap := latestSafetySnapshot(dir)
	if snap == "" {
		return FailRespWithMsg(c, Fail, "没有找到可用的还原前快照（pre-restore-*.sqlite），无法撤销")
	}
	if !restoreMu.TryLock() {
		return FailRespWithMsg(c, Fail, "已有还原/撤销任务在进行中")
	}
	defer restoreMu.Unlock()

	start := time.Now()
	b.base.log.Info().Msgf("开始撤销还原，使用快照: %s", snap)

	// 先复制一份再用：备份目录随时可能被清理，直接 ATTACH 有风险
	tmp := filepath.Join(os.TempDir(), fmt.Sprintf("mm-undo-%d.sqlite", time.Now().UnixNano()))
	if err := copyFileRaw(filepath.Join(dir, snap), tmp); err != nil {
		return FailRespWithMsg(c, Fail, "读取快照失败: "+err.Error())
	}
	defer os.Remove(tmp)

	stats, err := restoreLiveDB(b.base.log, b.base.db, tmp)
	if err != nil {
		return FailRespWithMsg(c, Fail, "撤销失败: "+err.Error())
	}
	// 时间线又变了，下次备份重新出全量
	if e := os.Remove(filepath.Join(dir, backupStateFile)); e == nil {
		b.base.log.Info().Msg("已重置备份状态，下一次备份将生成全量包")
	}

	elapsed := time.Since(start).Milliseconds()
	when := ""
	if len(snap) >= len("pre-restore-")+len(backupZipDateLayout) {
		if t, e := time.ParseInLocation(backupZipDateLayout,
			snap[len("pre-restore-"):len("pre-restore-")+len(backupZipDateLayout)], time.Local); e == nil {
			when = t.Format("2006-01-02 15:04:05")
		}
	}
	b.base.log.Info().Msgf("撤销还原完成: 快照=%s 耗时%dms", snap, elapsed)
	return SuccessResp(c, undoSummary{
		Snapshot:     snap,
		SnapshotTime: when,
		Tables:       stats,
		ElapsedMs:    elapsed,
		Note:         "只回滚了数据库；图片/视频保持还原之后的状态，不会一起退回",
	})
}

/**
 * resolveBackupNode 支持两种传参： *   · 完整包名  moments-backup-20261026-235402-full.zip
 *   · 日期      2026-10-26 / 20261026   → 取当天最新的一份
 */
func resolveBackupNode(dir, target string) (backupZipInfo, bool) {
	list := listBackupZips(dir)
	if len(list) == 0 {
		return backupZipInfo{}, false
	}
	for i := len(list) - 1; i >= 0; i-- {
		if list[i].Name == target {
			return list[i], true
		}
	}
	day := strings.ReplaceAll(strings.TrimSpace(target), "-", "")
	if len(day) >= 8 {
		day = day[:8]
		for i := len(list) - 1; i >= 0; i-- {
			if list[i].Time.Format("20060102") == day {
				return list[i], true
			}
		}
	}
	return backupZipInfo{}, false
}
