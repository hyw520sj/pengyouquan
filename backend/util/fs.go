package fs_util

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

func Exists(path string) bool {
	_, err := os.Stat(path)
	if err != nil {
		return os.IsExist(err)
	}

	return true
}

func Sha256(reader io.Reader) (string, error) {
	hash := sha256.New()
	if _, err := io.Copy(hash, reader); err != nil {
		return "", err
	}

	return hex.EncodeToString(hash.Sum(nil)), nil
}

func GetFileList(dir string) ([]string, error) {
	var fileList []string

	// 读取目录内容
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}

	// 遍历目录项
	for _, entry := range entries {
		// 排除文件夹，只保留文件
		if !entry.IsDir() {
			fileList = append(fileList, entry.Name())
		}
	}

	return fileList, nil
}

// GetFileListRecursive 递归列出目录下的所有文件，返回相对路径（统一用 / 分隔）。
// skipTop 里的顶层目录名会被整体跳过，例如回收站 removed，否则清理时会把回收站里的东西再搬一次。
func GetFileListRecursive(dir string, skipTop []string) ([]string, error) {
	skip := make(map[string]bool, len(skipTop))
	for _, s := range skipTop {
		skip[s] = true
	}

	var fileList []string
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, rerr := filepath.Rel(dir, p)
		if rerr != nil {
			return rerr
		}
		if rel == "." {
			return nil
		}
		top := strings.Split(rel, string(filepath.Separator))[0]
		if d.IsDir() {
			if skip[top] {
				return fs.SkipDir
			}
			return nil
		}
		fileList = append(fileList, filepath.ToSlash(rel))
		return nil
	})
	if err != nil {
		return nil, err
	}
	return fileList, nil
}
