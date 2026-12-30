package subsys

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"sort"
	"strings"
)

// archiveMagic 识别压缩格式：xz / gzip / zstd / ""(未压缩)。
func archiveMagic(f *os.File) string {
	var b [6]byte
	n, _ := f.ReadAt(b[:], 0)
	if n >= 6 && b[0] == 0xfd && b[1] == '7' && b[2] == 'z' && b[3] == 'X' && b[4] == 'Z' && b[5] == 0x00 {
		return "xz"
	}
	if n >= 2 && b[0] == 0x1f && b[1] == 0x8b {
		return "gzip"
	}
	if n >= 4 && b[0] == 0x28 && b[1] == 0xb5 && b[2] == 0x2f && b[3] == 0xfd {
		return "zstd"
	}
	return ""
}

// decompressStream 返回解压后的读取端。外部命令（xz/zstd）返回 wait 函数；
// 解压失败时尽量以 wait 返回的错误为准。
func decompressStream(ctx context.Context, src string, format string) (io.Reader, func() error, error) {
	switch format {
	case "xz":
		cmd := exec.CommandContext(ctx, "xz", "-dc", src)
		setProcGroup(cmd)
		out, err := cmd.StdoutPipe()
		if err != nil {
			return nil, nil, err
		}
		if err := cmd.Start(); err != nil {
			return nil, nil, fmt.Errorf("启动 xz 失败: %v", err)
		}
		wait := func() error {
			err := cmd.Wait()
			if err != nil && ctx.Err() != nil {
				return ctx.Err()
			}
			return err
		}
		return out, wait, nil
	case "zstd":
		cmd := exec.CommandContext(ctx, "zstd", "-dc", src)
		setProcGroup(cmd)
		out, err := cmd.StdoutPipe()
		if err != nil {
			return nil, nil, err
		}
		if err := cmd.Start(); err != nil {
			return nil, nil, fmt.Errorf("启动 zstd 失败（解压 zstd 镜像需要 zstd 命令）: %v", err)
		}
		wait := func() error {
			err := cmd.Wait()
			if err != nil && ctx.Err() != nil {
				return ctx.Err()
			}
			return err
		}
		return out, wait, nil
	}
	f, err := os.Open(src)
	if err != nil {
		return nil, nil, err
	}
	return f, f.Close, nil
}

// openArchiveStream 按格式打开 tar 数据流（tar / tar.gz / tar.xz）。
func openArchiveStream(ctx context.Context, src, format string) (io.Reader, func() error, error) {
	switch format {
	case "tar":
		f, err := os.Open(src)
		if err != nil {
			return nil, nil, err
		}
		return f, f.Close, nil
	case "tar.gz":
		f, err := os.Open(src)
		if err != nil {
			return nil, nil, err
		}
		zr, err := gzip.NewReader(f)
		if err != nil {
			f.Close()
			return nil, nil, err
		}
		return zr, func() error { _ = zr.Close(); return f.Close() }, nil
	case "tar.xz":
		return decompressStream(ctx, src, "xz")
	}
	return nil, nil, fmt.Errorf("不支持的镜像格式: %s", format)
}

// modeFromTar 把 tar 头里的权限位转换为 os.FileMode（含 setuid/setgid/sticky）。
func modeFromTar(m int64) os.FileMode {
	fm := os.FileMode(m & 0o777)
	if m&0o4000 != 0 {
		fm |= os.ModeSetuid
	}
	if m&0o2000 != 0 {
		fm |= os.ModeSetgid
	}
	if m&0o1000 != 0 {
		fm |= os.ModeSticky
	}
	return fm
}

// safeEntryPath 把归档内路径规范化为相对 dst 的目标路径；拒绝绝对路径与越界 ".."。
func safeEntryPath(dst, name string) (string, string, error) {
	clean := strings.TrimPrefix(name, "./")
	clean = strings.TrimPrefix(clean, "/")
	clean = path.Clean(clean)
	if clean == "." || clean == "" {
		return dst, "", nil
	}
	if clean == ".." || strings.HasPrefix(clean, "../") {
		return "", "", fmt.Errorf("归档包含越界路径: %s", name)
	}
	target := filepath.Join(dst, filepath.FromSlash(clean))
	base := filepath.Clean(dst)
	if target != base && !strings.HasPrefix(target, base+string(os.PathSeparator)) {
		return "", "", fmt.Errorf("归档路径越界: %s", name)
	}
	return target, clean, nil
}

// checkNoSymlinkParents 拒绝"父目录是符号链接"的条目，防止借符号链接写出目标目录。
func checkNoSymlinkParents(dst, rel string) error {
	parts := strings.Split(path.Dir(rel), "/")
	cur := dst
	for _, p := range parts {
		if p == "" || p == "." {
			continue
		}
		cur = filepath.Join(cur, p)
		fi, err := os.Lstat(cur)
		if err != nil {
			if os.IsNotExist(err) {
				return nil
			}
			return err
		}
		if fi.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("归档条目 %s 的父目录 %s 是符号链接，已拒绝", rel, p)
		}
	}
	return nil
}

// extractTarStream 把 tar 流解压到 dst（支持 OCI/docker 层的 whiteout 语义）。
func extractTarStream(ctx context.Context, dst string, r io.Reader, layers bool) error {
	tr := tar.NewReader(r)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		h, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return fmt.Errorf("读取归档失败: %v", err)
		}
		target, rel, err := safeEntryPath(dst, h.Name)
		if err != nil {
			return err
		}
		if rel == "" {
			continue
		}
		base := path.Base(rel)
		if layers {
			if base == ".wh..wh..opq" {
				dir := filepath.Dir(target)
				if dir != filepath.Clean(dst) {
					if ents, err := os.ReadDir(dir); err == nil {
						for _, e := range ents {
							_ = os.RemoveAll(filepath.Join(dir, e.Name()))
						}
					}
				}
				continue
			}
			if strings.HasPrefix(base, ".wh.") {
				_ = os.RemoveAll(filepath.Join(filepath.Dir(target), base[4:]))
				continue
			}
		}
		if err := checkNoSymlinkParents(dst, rel); err != nil {
			return err
		}
		parent := filepath.Dir(target)
		_ = os.MkdirAll(parent, 0o755)
		mode := modeFromTar(h.Mode)
		switch h.Typeflag {
		case tar.TypeDir:
			if fi, err := os.Lstat(target); err == nil && !fi.IsDir() {
				_ = os.RemoveAll(target)
			}
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
			_ = os.Chmod(target, mode)
			_ = sysChown(target, h.Uid, h.Gid)
		case tar.TypeReg, tar.TypeRegA:
			if fi, err := os.Lstat(target); err == nil && (fi.IsDir() || fi.Mode()&os.ModeSymlink != 0) {
				_ = os.RemoveAll(target)
			}
			f, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
			if err != nil {
				// 只读文件：先删再建
				_ = os.Remove(target)
				f, err = os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
				if err != nil {
					return err
				}
			}
			_, cerr := io.Copy(f, tr)
			_ = f.Close()
			if cerr != nil {
				return cerr
			}
			_ = os.Chmod(target, mode)
			_ = sysChown(target, h.Uid, h.Gid)
		case tar.TypeSymlink:
			_ = os.RemoveAll(target)
			if err := os.Symlink(h.Linkname, target); err != nil {
				return fmt.Errorf("创建符号链接 %s 失败: %v", rel, err)
			}
			_ = sysChown(target, h.Uid, h.Gid)
		case tar.TypeLink:
			linkRel := strings.TrimPrefix(strings.TrimPrefix(h.Linkname, "./"), "/")
			linkRel = path.Clean(linkRel)
			if linkRel == ".." || strings.HasPrefix(linkRel, "../") {
				return fmt.Errorf("硬链接目标越界: %s", h.Linkname)
			}
			source := filepath.Join(dst, filepath.FromSlash(linkRel))
			if err := checkNoSymlinkParents(dst, linkRel); err != nil {
				return err
			}
			_ = os.RemoveAll(target)
			if err := os.Link(source, target); err != nil {
				return fmt.Errorf("创建硬链接 %s 失败: %v", rel, err)
			}
		case tar.TypeChar:
			_ = os.RemoveAll(target)
			_ = mkChar(target, mode, uint32(h.Devmajor), uint32(h.Devminor))
		case tar.TypeBlock:
			_ = os.RemoveAll(target)
			_ = mkBlock(target, mode, uint32(h.Devmajor), uint32(h.Devminor))
		case tar.TypeFifo:
			_ = os.RemoveAll(target)
			_ = mkFifo(target, mode)
		default:
			// 忽略 PAX 头等非文件条目
		}
	}
}

// extractTarFile 解压 tar / tar.gz / tar.xz 到 dst（普通 rootfs 包，无 whiteout 语义）。
func extractTarFile(ctx context.Context, src, dst, format string) error {
	if err := os.MkdirAll(dst, 0o755); err != nil {
		return err
	}
	r, wait, err := openArchiveStream(ctx, src, format)
	if err != nil {
		return err
	}
	exErr := extractTarStream(ctx, dst, r, false)
	waitErr := wait()
	if exErr != nil {
		return exErr
	}
	return waitErr
}

// extractOCI 解压 OCI 镜像布局（Fedora / Rocky 的 .oci.tar.xz）：取 blobs 中最大的一层作为 rootfs。
func extractOCI(ctx context.Context, archive, dst, work string) error {
	tmp := filepath.Join(work, "rootfs.oci")
	_ = os.RemoveAll(tmp)
	defer os.RemoveAll(tmp)
	if err := os.MkdirAll(tmp, 0o755); err != nil {
		return err
	}
	if err := extractAuto(ctx, archive, tmp, false); err != nil {
		return fmt.Errorf("解压 OCI 归档失败: %v", err)
	}
	blobs, _ := filepath.Glob(filepath.Join(tmp, "blobs", "sha256", "*"))
	var layer string
	var max int64 = -1
	for _, b := range blobs {
		if fi, err := os.Stat(b); err == nil && fi.Mode().IsRegular() && fi.Size() > max {
			layer, max = b, fi.Size()
		}
	}
	if layer == "" {
		return errors.New("OCI 镜像中找不到 rootfs 层")
	}
	return extractLayerFile(ctx, layer, dst)
}

// extractLayerFile 按魔数识别压缩格式并解压单个 OCI 层（带 whiteout 处理）。
func extractLayerFile(ctx context.Context, src, dst string) error {
	f, err := os.Open(src)
	if err != nil {
		return err
	}
	magic := archiveMagic(f)
	f.Close()
	if err := os.MkdirAll(dst, 0o755); err != nil {
		return err
	}
	var r io.Reader
	var wait func() error
	switch magic {
	case "gzip":
		ff, err := os.Open(src)
		if err != nil {
			return err
		}
		zr, err := gzip.NewReader(ff)
		if err != nil {
			ff.Close()
			return err
		}
		r = zr
		wait = func() error { _ = zr.Close(); return ff.Close() }
	case "xz", "zstd":
		r, wait, err = decompressStream(ctx, src, magic)
		if err != nil {
			return err
		}
	default:
		ff, err := os.Open(src)
		if err != nil {
			return err
		}
		r = ff
		wait = ff.Close
	}
	exErr := extractTarStream(ctx, dst, r, true)
	wErr := wait()
	if exErr != nil {
		return exErr
	}
	return wErr
}

// extractAuto 按魔数解压归档（外层可能是 xz/gzip/zstd/未压缩 tar）到 dst；layers 控制 whiteout。
func extractAuto(ctx context.Context, src, dst string, layers bool) error {
	f, err := os.Open(src)
	if err != nil {
		return err
	}
	magic := archiveMagic(f)
	f.Close()
	if err := os.MkdirAll(dst, 0o755); err != nil {
		return err
	}
	var r io.Reader
	var wait func() error
	switch magic {
	case "gzip":
		ff, err := os.Open(src)
		if err != nil {
			return err
		}
		zr, err := gzip.NewReader(ff)
		if err != nil {
			ff.Close()
			return err
		}
		r = zr
		wait = func() error { _ = zr.Close(); return ff.Close() }
	case "xz", "zstd":
		r, wait, err = decompressStream(ctx, src, magic)
		if err != nil {
			return err
		}
	default:
		ff, err := os.Open(src)
		if err != nil {
			return err
		}
		r = ff
		wait = ff.Close
	}
	exErr := extractTarStream(ctx, dst, r, layers)
	wErr := wait()
	if exErr != nil {
		return exErr
	}
	return wErr
}

// extractDocker 解压 docker save 归档（openEuler / Anolis 8.10）：按 manifest.json 的 Layers 顺序叠加。
func extractDocker(ctx context.Context, archive, dst, work string) error {
	tmp := filepath.Join(work, "rootfs.docker")
	_ = os.RemoveAll(tmp)
	defer os.RemoveAll(tmp)
	if err := os.MkdirAll(tmp, 0o755); err != nil {
		return err
	}
	if err := extractAuto(ctx, archive, tmp, false); err != nil {
		return fmt.Errorf("解压 docker 归档失败: %v", err)
	}
	var layers []string
	if raw, err := os.ReadFile(filepath.Join(tmp, "manifest.json")); err == nil {
		var mf []struct {
			Layers []string `json:"Layers"`
		}
		if json.Unmarshal(bytes.TrimSpace(raw), &mf) == nil {
			for _, m := range mf {
				layers = append(layers, m.Layers...)
			}
		}
	}
	if len(layers) == 0 {
		// 无 manifest 时退回：按文件名顺序解压根目录下所有 .tar
		all, _ := filepath.Glob(filepath.Join(tmp, "*.tar"))
		sort.Strings(all)
		for _, p := range all {
			layers = append(layers, filepath.Base(p))
		}
	}
	if len(layers) == 0 {
		return errors.New("docker 归档中没有可用的层")
	}
	for _, rel := range layers {
		clean := path.Clean(strings.TrimPrefix(rel, "/"))
		if clean == ".." || strings.HasPrefix(clean, "../") {
			return fmt.Errorf("docker 层路径非法: %s", rel)
		}
		p := filepath.Join(tmp, filepath.FromSlash(clean))
		if _, err := os.Stat(p); err != nil {
			return fmt.Errorf("docker 层缺失: %s", rel)
		}
		if err := extractLayerFile(ctx, p, dst); err != nil {
			return fmt.Errorf("解压 docker 层 %s 失败: %v", rel, err)
		}
	}
	return nil
}

// extractImage 按镜像格式解压到 dst（rootfs.new）。
func extractImage(ctx context.Context, archive, dst, work, format string) error {
	switch format {
	case "tar", "tar.gz", "tar.xz":
		return extractTarFile(ctx, archive, dst, format)
	case "oci":
		return extractOCI(ctx, archive, dst, work)
	case "docker":
		return extractDocker(ctx, archive, dst, work)
	}
	return fmt.Errorf("不支持的镜像格式: %s", format)
}
