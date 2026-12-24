package handler

import (
	"testing"
	"time"
)

// mk 按 zip 文件名造一个 backupZipInfo，方便测试直接描述场景
func mk(t *testing.T, name string) backupZipInfo {
	t.Helper()
	z, ok := parseBackupZip(name)
	if !ok {
		t.Fatalf("文件名解析失败: %s", name)
	}
	return z
}

func mkList(t *testing.T, names ...string) []backupZipInfo {
	t.Helper()
	list := make([]backupZipInfo, 0, len(names))
	for _, n := range names {
		list = append(list, mk(t, n))
	}
	return list
}

// 回归测试：2026-11-23 16:03 点「强制全量备份」，21 / 22 / 23 09:13 三个增量包被误删。
//
// 成因：keep 是「各节点链条的并集」，而新全量包自成一条只有它自己的链，
// 于是上一个节点（每 3 天档）到新全量之间的增量不属于任何链条 → 被清理。
func TestRetentionPlanKeepsMiddleAfterForcedFull(t *testing.T) {
	list := mkList(t,
		"moments-backup-20261106-092459-full.zip",
		"moments-backup-20261107-090730-inc.zip",
		"moments-backup-20261108-090734-inc.zip",
		"moments-backup-20261109-090737-inc.zip",
		"moments-backup-20261110-090740-inc.zip",
		"moments-backup-20261111-090744-inc.zip",
		"moments-backup-20261112-090746-inc.zip",
		"moments-backup-20261113-090750-inc.zip",
		"moments-backup-20261114-090753-inc.zip",
		"moments-backup-20261115-090757-inc.zip",
		"moments-backup-20261116-090801-inc.zip",
		"moments-backup-20261117-090805-inc.zip",
		"moments-backup-20261118-090808-inc.zip",
		"moments-backup-20261119-090814-inc.zip",
		"moments-backup-20261120-090820-inc.zip",
		"moments-backup-20261121-090825-inc.zip",
		"moments-backup-20261122-090830-inc.zip",
		"moments-backup-20261123-091302-inc.zip",
		"moments-backup-20261123-160317-full.zip",
	)

	now := time.Date(2026, 11, 23, 16, 3, 17, 0, time.Local)
	keep, _ := retentionPlan(list, now)

	// 一个都不许少：这些包全在 10-06 基座到最新之间，中间不能有洞
	for _, z := range list {
		if !keep[z.Name] {
			t.Errorf("被误删: %s", z.Name)
		}
	}
}

// 清理仍然要生效：比最老的保留节点更早、且不在任何链条上的包，必须删掉。
func TestRetentionPlanStillPrunesAncient(t *testing.T) {
	list := mkList(t,
		"moments-backup-20260901-000000-full.zip", // 很老的全量，后面没有增量依赖它
		"moments-backup-20260902-000000-inc.zip",
		"moments-backup-20261001-000000-full.zip", // 每周节点依赖这条链
		"moments-backup-20261116-090801-inc.zip",
		"moments-backup-20261117-090805-inc.zip",
		"moments-backup-20261118-090808-inc.zip",
		"moments-backup-20261119-090814-inc.zip",
		"moments-backup-20261120-090820-inc.zip",
		"moments-backup-20261121-090825-inc.zip",
		"moments-backup-20261122-090830-inc.zip",
		"moments-backup-20261123-091302-inc.zip",
	)

	now := time.Date(2026, 11, 23, 16, 0, 0, 0, time.Local)
	keep, _ := retentionPlan(list, now)

	if keep["moments-backup-20260901-000000-full.zip"] {
		t.Error("9-01 的全量包不该留：它不在任何节点链条上，也不参与中间补洞")
	}
	if keep["moments-backup-20260902-000000-inc.zip"] {
		t.Error("9-02 的增量包不该留：基座已删、也不参与中间补洞")
	}
	if !keep["moments-backup-20261001-000000-full.zip"] {
		t.Error("10-01 是全量基座，必须保留")
	}
	if !keep["moments-backup-20261123-091302-inc.zip"] {
		t.Error("最新一份必须保留")
	}
}

// 相邻两天的备份，新全量进来后旧增量不能被顺手删掉
func TestRetentionPlanSimpleDailyChain(t *testing.T) {
	list := mkList(t,
		"moments-backup-20261120-090800-full.zip",
		"moments-backup-20261121-090800-inc.zip",
		"moments-backup-20261122-090800-inc.zip",
		"moments-backup-20261123-090800-full.zip",
	)
	now := time.Date(2026, 11, 23, 16, 0, 0, 0, time.Local)
	keep, _ := retentionPlan(list, now)
	for _, z := range list {
		if !keep[z.Name] {
			t.Errorf("被误删: %s", z.Name)
		}
	}
}

func TestParseBackupZip(t *testing.T) {
	cases := []struct {
		name string
		kind string
		ok   bool
	}{
		{"moments-backup-20261123-160317-full.zip", "full", true},
		{"moments-backup-20261123-160317-inc.zip", "inc", true},
		{"moments-backup-20261123-160317.zip", "full", true}, // 老包无后缀，按全量
		{"pre-restore-20261104-221517.sqlite", "", false},
		{"moments-backup-2026-11-23.zip", "", false},
	}
	for _, c := range cases {
		got, ok := parseBackupZip(c.name)
		if ok != c.ok {
			t.Errorf("%s: ok=%v, want %v", c.name, ok, c.ok)
			continue
		}
		if ok && got.Kind != c.kind {
			t.Errorf("%s: kind=%s, want %s", c.name, got.Kind, c.kind)
		}
	}
}
