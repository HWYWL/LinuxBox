package runtimeenv

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// findXZ 返回可用的 xz 解压命令（xz -dc 或 unxz -c）；原生 OpenWrt 的 busybox tar 不支持 -J。
func findXZ() (string, []string, bool) {
	if p, err := exec.LookPath("xz"); err == nil {
		return p, []string{"-dc"}, true
	}
	if p, err := exec.LookPath("unxz"); err == nil {
		return p, []string{"-c"}, true
	}
	return "", nil, false
}

// unpackSizeXZ 用 xz --robot -l 取解压后总字节数（取不到返回 0）。
func unpackSizeXZ(archive string) int64 {
	xzPath, _, ok := findXZ()
	if !ok {
		return 0
	}
	name := "xz"
	if strings.HasSuffix(xzPath, "unxz") {
		// unxz 没有 --robot -l，退回 xz
		name = "xz"
	}
	cmd := exec.Command(name, "--robot", "-l", archive)
	out, err := cmd.Output()
	if err != nil {
		return 0
	}
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 5 && fields[0] == "totals" {
			v, err := strconv.ParseInt(fields[4], 10, 64)
			if err == nil && v > 0 {
				return v
			}
		}
	}
	return 0
}

// gzipISize 读取 gzip 末尾 4 字节的 ISIZE（解压后大小 mod 2^32）。
func gzipISize(archive string) int64 {
	f, err := os.Open(archive)
	if err != nil {
		return 0
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || st.Size() < 4 {
		return 0
	}
	var buf [4]byte
	if _, err := f.ReadAt(buf[:], st.Size()-4); err != nil {
		return 0
	}
	return int64(binary.LittleEndian.Uint32(buf[:]))
}

type extractSpec struct {
	label  string
	tsize  int64
	approx bool
	active bool
	last   time.Time
	done   bool
}

func (t *task) reportExtract(sp *extractSpec, written int64) {
	if sp == nil || !sp.active {
		return
	}
	now := time.Now()
	if now.Sub(sp.last) < 500*time.Millisecond {
		return
	}
	sp.last = now
	pct := 0
	if sp.tsize > 0 {
		pct = int(written * 100 / sp.tsize)
		if pct > 99 {
			pct = 99
		}
	}
	txt := ""
	if sp.tsize > 0 {
		approx := ""
		if sp.approx {
			approx = "约 "
		}
		txt = fmt.Sprintf("解压 %s · %.0f / %s%.0f MB", sp.label, float64(written)/mb, approx, float64(sp.tsize)/mb)
	} else {
		txt = fmt.Sprintf("解压 %s · %.0f MB", sp.label, float64(written)/mb)
	}
	t.prog("extract", pct, txt, sp.tsize)
}

// extractSize 计算解压进度总量：xz 用 xz -l，gzip 用 ISIZE；拿不到则按组件预估体积并标注「约」。
func (t *task) extractSize(archive string, sp *extractSpec) {
	var tsize int64
	if strings.HasSuffix(archive, ".tar.xz") {
		tsize = unpackSizeXZ(archive)
	} else if strings.HasSuffix(archive, ".tar.gz") || strings.HasSuffix(archive, ".tgz") {
		tsize = gzipISize(archive)
	}
	if tsize <= 0 && t.expectMB > 0 {
		tsize = int64(t.expectMB) * mb
		sp.approx = true
	}
	sp.tsize = tsize
}

func copyTarStream(t *task, dst io.Writer, tr *tar.Reader, written *int64, sp *extractSpec) (int64, error) {
	buf := make([]byte, 128*1024)
	var n int64
	for {
		rn, rerr := tr.Read(buf)
		if rn > 0 {
			if _, werr := dst.Write(buf[:rn]); werr != nil {
				return n, werr
			}
			n += int64(rn)
			*written += int64(rn)
			t.reportExtract(sp, *written)
		}
		if rerr == io.EOF {
			return n, nil
		}
		if rerr != nil {
			return n, rerr
		}
		if t.ctx != nil && t.ctx.Err() != nil {
			return n, errStopped
		}
	}
}

// extractTarReader 把 tar 流解到 root 目录（保留权限与软/硬链接，拒绝路径穿越）。
func (t *task) extractTarReader(tr *tar.Reader, root string, sp *extractSpec) error {
	var written int64
	for {
		if t.ctx != nil && t.ctx.Err() != nil {
			return errStopped
		}
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			if t.ctx != nil && t.ctx.Err() != nil {
				return errStopped
			}
			return err
		}
		name := path.Clean(strings.TrimPrefix(hdr.Name, "./"))
		if name == "." || name == "" {
			continue
		}
		if strings.HasPrefix(name, "../") || strings.HasPrefix(name, "/") {
			return fmt.Errorf("非法的归档路径：%s", hdr.Name)
		}
		target := filepath.Join(root, filepath.FromSlash(name))
		rel, err := filepath.Rel(root, target)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return fmt.Errorf("非法的归档路径：%s", hdr.Name)
		}
		mode := hdr.FileInfo().Mode()
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
		case tar.TypeReg, tar.TypeRegA:
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			_ = os.Remove(target)
			perm := mode.Perm()
			if perm == 0 {
				perm = 0o644
			}
			f, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, perm)
			if err != nil {
				return err
			}
			_, cerr := copyTarStream(t, f, tr, &written, sp)
			closeErr := f.Close()
			if cerr != nil {
				return cerr
			}
			if closeErr != nil {
				return closeErr
			}
			_ = os.Chmod(target, perm)
		case tar.TypeSymlink:
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			_ = os.Remove(target)
			if err := os.Symlink(hdr.Linkname, target); err != nil {
				return err
			}
		case tar.TypeLink:
			linkName := path.Clean(strings.TrimPrefix(hdr.Linkname, "./"))
			if linkName == "." || strings.HasPrefix(linkName, "../") || strings.HasPrefix(linkName, "/") {
				continue
			}
			linkTarget := filepath.Join(root, filepath.FromSlash(linkName))
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			_ = os.Remove(target)
			_ = os.Link(linkTarget, target)
		default:
			// 忽略字符/块设备、FIFO、PAX 扩展头等
		}
	}
	t.reportExtract(sp, written)
	return nil
}

// resetDir 清空目录内容（不存在则创建）。
func resetDir(dest string) error {
	if err := os.MkdirAll(dest, 0o755); err != nil {
		return err
	}
	entries, err := os.ReadDir(dest)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if err := os.RemoveAll(filepath.Join(dest, e.Name())); err != nil {
			return err
		}
	}
	return nil
}

// moveExtracted 把临时解包目录的内容移动到 dest（strip=true 时去掉压缩包内的顶层目录）。
func moveExtracted(xdir, dest string, strip bool) error {
	src := xdir
	if strip {
		entries, err := os.ReadDir(xdir)
		if err != nil || len(entries) == 0 {
			return errors.New("无法识别解包结构")
		}
		inner := filepath.Join(xdir, entries[0].Name())
		fi, err := os.Stat(inner)
		if err != nil || !fi.IsDir() {
			return errors.New("无法识别解包结构")
		}
		src = inner
	}
	if err := resetDir(dest); err != nil {
		return err
	}
	entries, err := os.ReadDir(src)
	if err != nil {
		return err
	}
	for _, e := range entries {
		srcPath := filepath.Join(src, e.Name())
		dstPath := filepath.Join(dest, e.Name())
		if err := os.Rename(srcPath, dstPath); err != nil {
			return err
		}
	}
	return nil
}

// extractTar 解压 .tar.gz / .tar.xz 到 dest（先解到临时目录，成功后再替换 dest）。
func (t *task) extractTar(archive, dest string, strip bool, label string) error {
	base := filepath.Base(archive)
	if label == "" {
		label = base
	}
	sp := &extractSpec{label: label, active: true}
	t.extractSize(archive, sp)
	t.prog("extract", 0, "解压 "+base, sp.tsize)

	xdir := filepath.Join(t.tmpDir, "x")
	_ = os.RemoveAll(xdir)
	if err := os.MkdirAll(xdir, 0o755); err != nil {
		return err
	}
	switch {
	case strings.HasSuffix(archive, ".tar.xz"):
		xzPath, xzArgs, ok := findXZ()
		if !ok {
			return errors.New("missing xz")
		}
		args := append(append([]string{}, xzArgs...), archive)
		cmd := exec.CommandContext(t.ctx, xzPath, args...)
		stdout, err := cmd.StdoutPipe()
		if err != nil {
			return err
		}
		if err := cmd.Start(); err != nil {
			return err
		}
		tr := tar.NewReader(stdout)
		extractErr := t.extractTarReader(tr, xdir, sp)
		_, _ = io.Copy(io.Discard, stdout)
		waitErr := cmd.Wait()
		if extractErr != nil {
			if t.ctx.Err() != nil {
				return errStopped
			}
			return extractErr
		}
		if waitErr != nil {
			if t.ctx.Err() != nil {
				return errStopped
			}
			return waitErr
		}
	case strings.HasSuffix(archive, ".tar.gz") || strings.HasSuffix(archive, ".tgz"):
		f, err := os.Open(archive)
		if err != nil {
			return err
		}
		gz, err := gzip.NewReader(f)
		if err != nil {
			_ = f.Close()
			return err
		}
		tr := tar.NewReader(gz)
		extractErr := t.extractTarReader(tr, xdir, sp)
		_ = gz.Close()
		_ = f.Close()
		if extractErr != nil {
			return extractErr
		}
	default:
		return errors.New("不支持的压缩格式")
	}
	if err := moveExtracted(xdir, dest, strip); err != nil {
		return err
	}
	_ = os.RemoveAll(xdir)
	return nil
}

// extractOrDie 解压失败时按原版文案记录日志。
func (t *task) extractOrDie(archive, dest string, strip bool, label string) error {
	err := t.extractTar(archive, dest, strip, label)
	if err == nil {
		// 非 musl 宿主上，刚解出的可执行文件需要把解释器改写到内置 musl 加载器后才能运行。
		t.patchMuslPath(dest)
		return nil
	}
	if t.ctx.Err() != nil || errors.Is(err, errStopped) {
		return errStopped
	}
	return t.die("解包失败：%s（系统缺少 xz 时可先安装 xz-utils）", filepath.Base(archive))
}

// extractAsset 解压内嵌的 tar.gz 资源（LuaJIT / glibc 兼容层）。
func (t *task) extractAsset(asset, dest string, strip bool) error {
	f, err := embeddedAssets.Open(asset)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	defer gz.Close()
	xdir := filepath.Join(t.tmpDir, "x")
	_ = os.RemoveAll(xdir)
	if err := os.MkdirAll(xdir, 0o755); err != nil {
		return err
	}
	if err := t.extractTarReader(tar.NewReader(gz), xdir, &extractSpec{}); err != nil {
		return err
	}
	if err := moveExtracted(xdir, dest, strip); err != nil {
		return err
	}
	_ = os.RemoveAll(xdir)
	return nil
}

var errZipEntryNotFound = errors.New("压缩包中未找到目标文件")

// extractZipEntry 从 zip 中挑出评分最高的文件解到 destFile（评分函数返回 0 表示不匹配）。
func extractZipEntry(zipPath, destFile string, score func(name string) int) error {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return err
	}
	defer zr.Close()
	var best *zip.File
	bestScore := 0
	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		if s := score(f.Name); s > bestScore {
			best = f
			bestScore = s
		}
	}
	if best == nil {
		return errZipEntryNotFound
	}
	rc, err := best.Open()
	if err != nil {
		return err
	}
	defer rc.Close()
	if err := os.MkdirAll(filepath.Dir(destFile), 0o755); err != nil {
		return err
	}
	tmp := destFile + ".tmp"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(out, rc)
	closeErr := out.Close()
	if copyErr != nil || closeErr != nil {
		_ = os.Remove(tmp)
		if copyErr != nil {
			return copyErr
		}
		return closeErr
	}
	_ = os.Chmod(tmp, 0o755)
	return os.Rename(tmp, destFile)
}
