package rendering

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/ShitBot-Team/ShitBotUltra/internal/packagefs"
	"github.com/ShitBot-Team/ShitBotUltra/internal/securefs"
)

func extractBrowserZip(ctx context.Context, archivePath, dest string) error {
	if err := securefs.PrivateDir(dest); err != nil {
		return err
	}
	reader, err := zip.OpenReader(archivePath)
	if err != nil {
		return errors.New("下载文件不是有效的 ZIP 压缩包")
	}
	defer reader.Close()
	if len(reader.File) > maxBrowserFiles {
		return errors.New("浏览器压缩包条目过多")
	}
	var total int64
	for _, f := range reader.File {
		n, err := extractZipEntry(ctx, f, dest)
		if err != nil {
			return err
		}
		total += n
		if total > maxBrowserExtractedBytes {
			return errors.New("解压后浏览器总大小超出 1 GiB 限制")
		}
	}
	return nil
}

func extractZipEntry(ctx context.Context, f *zip.File, dest string) (int64, error) {
	if ctx.Err() != nil {
		return 0, ctx.Err()
	}
	if f.Mode()&os.ModeSymlink != 0 {
		return 0, errors.New("浏览器压缩包不允许包含符号链接")
	}
	name := strings.TrimSuffix(strings.TrimPrefix(filepath.ToSlash(f.Name), "./"), "/")
	if name == "" || name == "." {
		return 0, nil
	}
	if !packagefs.SafePath(name) {
		return 0, errors.New("浏览器压缩包包含非法路径：" + name)
	}
	target := filepath.Join(dest, filepath.FromSlash(name))
	if !isPathInside(dest, target) {
		return 0, errors.New("浏览器压缩包路径越界：" + name)
	}
	if f.FileInfo().IsDir() {
		return 0, os.MkdirAll(target, 0o755)
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return 0, err
	}
	rc, err := f.Open()
	if err != nil {
		return 0, err
	}
	defer rc.Close()

	perm := os.FileMode(0o644)
	if (f.Mode()&0o111) != 0 || isLikelyExecutable(filepath.Base(target)) {
		perm = 0o755
	}
	out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, perm)
	if err != nil {
		return 0, err
	}
	n, copyErr := io.Copy(out, io.LimitReader(rc, maxBrowserSingleFileBytes+1))
	closeErr := out.Close()
	if copyErr != nil {
		return 0, copyErr
	}
	if closeErr != nil {
		return 0, closeErr
	}
	if n > maxBrowserSingleFileBytes {
		return 0, errors.New("压缩包单文件过大")
	}
	return n, nil
}

func isLikelyExecutable(name string) bool {
	lower := strings.ToLower(name)
	return lower == "chrome-headless-shell" || lower == "chrome-headless-shell.exe" ||
		lower == "chrome_crashpad_handler" || lower == "chrome-sandbox" ||
		lower == "chrome" || lower == "chromium" ||
		strings.HasSuffix(lower, ".so") || strings.Contains(lower, ".so.") ||
		strings.HasSuffix(lower, ".dylib")
}

func findExecutable(root, exeName string) (string, error) {
	rel := findExecutableRelative(root, exeName)
	if rel == "" {
		return "", os.ErrNotExist
	}
	return filepath.Join(root, rel), nil
}

func findExecutableRelative(root, exeName string) string {
	var best string
	bestDepth := 999
	_ = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.EqualFold(d.Name(), exeName) {
			return nil
		}
		rel, relErr := filepath.Rel(root, path)
		if relErr != nil || !filepath.IsLocal(rel) {
			return nil
		}
		if depth := strings.Count(filepath.ToSlash(rel), "/"); depth <= 4 && depth < bestDepth {
			best = rel
			bestDepth = depth
		}
		return nil
	})
	return best
}

func sanitizeDirSegment(value string) string {
	var b strings.Builder
	for _, r := range value {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '.' || r == '-' || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	if out := strings.Trim(b.String(), "."); out != "" {
		return out
	}
	return "browser"
}

func isPathInside(root, target string) bool {
	absRoot, err1 := resolveComparablePath(root)
	absTarget, err2 := resolveComparablePath(target)
	if err1 != nil || err2 != nil {
		return false
	}
	rel, err := filepath.Rel(absRoot, absTarget)
	return err == nil && rel != "." && filepath.IsLocal(rel)
}

func resolveComparablePath(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		return resolved, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return abs, nil
	}
	tail := ""
	cur := abs
	for {
		parent := filepath.Dir(cur)
		if parent == cur {
			return abs, nil
		}
		base := filepath.Base(cur)
		if tail == "" {
			tail = base
		} else {
			tail = filepath.Join(base, tail)
		}
		cur = parent
		if resolved, err := filepath.EvalSymlinks(cur); err == nil {
			if tail == "" {
				return resolved, nil
			}
			return filepath.Join(resolved, tail), nil
		} else if !errors.Is(err, os.ErrNotExist) {
			return abs, nil
		}
	}
}

func formatBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for v := n / unit; v >= unit; v /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGTPE"[exp])
}
