package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func runZLMRecordPath(args []string) error {
	fs := newFlagSet("zlm-record-path")
	root := fs.String("root", "", "安装根目录（迁移阶段可为候选目录）")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if !filepath.IsAbs(*root) {
		return errors.New("录像路径迁移需要绝对安装目录")
	}
	// 迁移候选目录通过 config/ 软链接共享原安装根。
	configDir, err := filepath.EvalSymlinks(filepath.Join(*root, "config"))
	if err != nil {
		return err
	}
	installRoot := filepath.Dir(configDir)
	activeRoot := installRoot
	if _, err := os.Lstat(filepath.Join(installRoot, "current")); err == nil {
		activeRoot, err = filepath.EvalSymlinks(filepath.Join(installRoot, "current"))
		if err != nil {
			return err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	vendor := filepath.Join(activeRoot, "vendor", "zlm")
	config := filepath.Join(configDir, "zlm.ini")
	if _, err := os.Stat(config); errors.Is(err, os.ErrNotExist) {
		legacy, err := os.ReadFile(filepath.Join(vendor, "config.ini"))
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if err := os.WriteFile(config, legacy, 0644); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	return preserveZLMRecordPath(installRoot, vendor, config)
}

func preserveZLMRecordPath(root, vendor, config string) error {
	raw, err := os.ReadFile(config)
	if err != nil {
		return err
	}
	eol := detectEOL(string(raw))
	lines := splitLines(string(raw), eol)
	value, ok := readINIScalar(lines, "record", "filePath")
	if !ok || strings.TrimSpace(value) == "" {
		return nil
	}
	source := filepath.Clean(value)
	if !filepath.IsAbs(source) {
		source = filepath.Join(vendor, source)
	}
	if resolved, err := filepath.EvalSymlinks(source); err == nil && resolved != source {
		// 已挂载到持久卷的目录无需移动，直接保留真实绝对路径。
		source = resolved
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	// Absolute operator-managed storage outside the release already survives upgrades.
	activeRoot := filepath.Dir(filepath.Dir(vendor))
	if activeRoot != root && recordPathWithin(activeRoot, source) && !recordPathWithin(vendor, source) {
		return errors.New("录像目录位于旧版本程序目录中，请先迁移至独立持久目录")
	}
	if filepath.IsAbs(value) && value == source && !recordPathWithin(vendor, source) {
		return nil
	}
	target := source
	if recordPathWithin(vendor, source) {
		if source == vendor {
			return errors.New("ZLM 录像路径不能是程序目录")
		}
		target = filepath.Join(root, "data", "zlm-recordings")
		if err := moveZLMRecordings(source, target); err != nil {
			return err
		}
	}
	if _, err := replaceINIScalar(lines, "record", "filePath", target); err != nil {
		return err
	}
	file, err := os.CreateTemp(filepath.Dir(config), ".zlm-record-path-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	if _, err := file.WriteString(strings.Join(lines, eol)); err != nil {
		file.Close()
		return err
	}
	if err := file.Sync(); err != nil {
		file.Close()
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	if err := os.Rename(file.Name(), config); err != nil {
		return err
	}
	note("ZLM 录像目录已固定为 %s", target)
	return nil
}

func recordPathWithin(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator))
}

func moveZLMRecordings(source, target string) error {
	info, err := os.Lstat(source)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		resolved, err := filepath.EvalSymlinks(source)
		if err == nil && resolved == target {
			return nil
		}
		return fmt.Errorf("请将 ZLM 录像软链接 %s 配置为实际绝对路径后再升级", source)
	}
	if !info.IsDir() {
		return fmt.Errorf("ZLM 录像路径不是目录：%s", source)
	}
	if _, err := os.Lstat(target); !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("ZLM 录像持久目录已存在，无法安全合并：%s", target)
	}
	if err := os.Rename(source, target); err != nil {
		return fmt.Errorf("迁移 ZLM 录像目录: %w", err)
	}
	// 保留旧发布目录的路径，供升级回滚时旧版 ZLM 使用。
	if err := os.Symlink(target, source); err != nil {
		return errors.Join(err, os.Rename(target, source))
	}
	return nil
}
