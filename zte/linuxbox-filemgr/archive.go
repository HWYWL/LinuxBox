package filemgr

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/flate"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/bodgit/sevenzip"
	"github.com/nwaples/rardecode/v2"
)

const (
	maxArchiveEntries = 5000
	maxExtractEntries = 5000
	maxExtractTotal   = int64(512) << 20 // 解压后总大小上限
	maxExtractSingle  = int64(256) << 20 // 单个条目解压上限
)

// storedExts 为已压缩格式，打包时直接 Store，省 CPU。
var storedExts = map[string]bool{
	".jpg": true, ".jpeg": true, ".png": true, ".gif": true, ".webp": true, ".bmp": true, ".ico": true,
	".mp3": true, ".aac": true, ".ogg": true, ".m4a": true, ".flac": true, ".opus": true,
	".mp4": true, ".mkv": true, ".avi": true, ".mov": true, ".webm": true, ".flv": true, ".ts": true,
	".zip": true, ".gz": true, ".tgz": true, ".xz": true, ".bz2": true, ".7z": true, ".rar": true, ".zst": true,
	".apk": true, ".ipk": true, ".rpkg": true, ".run": true, ".jar": true, ".whl": true,
	".woff": true, ".woff2": true, ".ttf": true, ".otf": true, ".eot": true,
}

func shouldStore(name string) bool {
	return storedExts[strings.ToLower(path.Ext(name))]
}

type arcEntry struct {
	local string
	name  string // 包内路径（目录以 / 结尾）
	fi    os.FileInfo
	dir   bool
}

type arcStats struct {
	Entries int   `json:"entries"`
	Files   int   `json:"files"`
	Dirs    int   `json:"dirs"`
	Bytes   int64 `json:"bytes"`
	Skipped int   `json:"skipped"`
}

type arcError struct {
	Status int
	Code   string
	Msg    string
}

func (e *arcError) Error() string { return e.Msg }

func archErr(status int, code, msg string) error { return &arcError{status, code, msg} }

func writeArcErr(w http.ResponseWriter, err error) {
	var ae *arcError
	if errors.As(err, &ae) {
		writeErr(w, ae.Status, ae.Code, ae.Msg)
		return
	}
	writeErr(w, http.StatusInternalServerError, "io_error", "操作失败："+err.Error())
}

// normalizeArchiveFormat 返回规范化格式名与扩展名。
func normalizeArchiveFormat(f string) (format, ext string, ok bool) {
	switch strings.ToLower(strings.TrimSpace(f)) {
	case "", "zip":
		return "zip", ".zip", true
	case "tar.gz", "tgz", "targz":
		return "tar.gz", ".tar.gz", true
	}
	return "", "", false
}

func uniqueRootName(base string, used map[string]bool) string {
	if base == "" || base == "/" || base == "." {
		base = "item"
	}
	name := base
	for i := 2; used[strings.ToLower(name)]; i++ {
		name = fmt.Sprintf("%s-%d", base, i)
	}
	used[strings.ToLower(name)] = true
	return name
}

// buildArchiveEntries 校验请求路径并展开为待打包条目列表。
// excludeLocal 非空时跳过该本地路径（避免把正在生成的压缩包自身打进去）。
func buildArchiveEntries(paths []string, excludeLocal string) ([]arcEntry, arcStats, error) {
	if len(paths) == 0 {
		return nil, arcStats{}, archErr(http.StatusBadRequest, "bad_request", "paths 不能为空")
	}
	if len(paths) > 2000 {
		return nil, arcStats{}, archErr(http.StatusBadRequest, "too_many", "单次最多打包 2000 项")
	}
	entries := make([]arcEntry, 0, 32)
	stats := arcStats{}
	used := map[string]bool{}
	excludeClean := ""
	if excludeLocal != "" {
		excludeClean = filepath.Clean(excludeLocal)
	}
	tooMany := false

	var addTree func(local, disp, arcName string, depth int)
	addTree = func(local, disp, arcName string, depth int) {
		if tooMany {
			return
		}
		des, err := os.ReadDir(local)
		if err != nil {
			stats.Skipped++
			return
		}
		for _, de := range des {
			if len(entries) >= maxArchiveEntries {
				tooMany = true
				return
			}
			name := de.Name()
			childLocal := filepath.Join(local, name)
			if excludeClean != "" && filepath.Clean(childLocal) == excludeClean {
				continue
			}
			if strings.HasPrefix(name, ".lbx-arc-") || strings.HasPrefix(name, ".lbx-ext-") {
				continue
			}
			fi, err := os.Lstat(childLocal)
			if err != nil {
				stats.Skipped++
				continue
			}
			mode := fi.Mode()
			childDisp := joinDisp(disp, name)
			childArc := arcName + "/" + name
			switch {
			case mode&os.ModeSymlink != 0:
				stats.Skipped++ // 不打包符号链接，避免循环与越界
			case mode.IsDir():
				if depth >= 32 || isVirtualPath(childDisp) {
					stats.Skipped++
					continue
				}
				entries = append(entries, arcEntry{local: childLocal, name: childArc + "/", fi: fi, dir: true})
				addTree(childLocal, childDisp, childArc, depth+1)
			case mode.IsRegular():
				entries = append(entries, arcEntry{local: childLocal, name: childArc, fi: fi})
			default:
				stats.Skipped++
			}
		}
	}

	for _, raw := range paths {
		if raw == "" {
			return nil, stats, archErr(http.StatusBadRequest, "bad_path", "非法路径")
		}
		local, disp, ok := normPath(raw)
		if !ok {
			return nil, stats, archErr(http.StatusBadRequest, "bad_path", "非法路径")
		}
		if disp == "/" || disp == "" || disp == "." || isVirtualPath(disp) {
			return nil, stats, archErr(http.StatusForbidden, "forbidden", "不支持打包系统路径："+disp)
		}
		fi, err := os.Lstat(local)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil, stats, archErr(http.StatusNotFound, "not_found", "路径不存在："+disp)
			}
			return nil, stats, archErr(http.StatusInternalServerError, "io_error", "无法访问："+disp)
		}
		base := path.Base(disp)
		if base == "/" || base == "." || base == "" || strings.HasSuffix(base, ":") {
			return nil, stats, archErr(http.StatusForbidden, "forbidden", "不支持打包根目录")
		}
		rootName := uniqueRootName(base, used)
		mode := fi.Mode()
		switch {
		case mode&os.ModeSymlink != 0:
			return nil, stats, archErr(http.StatusBadRequest, "unsupported", "不支持打包符号链接："+disp)
		case mode.IsDir():
			entries = append(entries, arcEntry{local: local, name: rootName + "/", fi: fi, dir: true})
			addTree(local, disp, rootName, 0)
		case mode.IsRegular():
			entries = append(entries, arcEntry{local: local, name: rootName, fi: fi})
		default:
			return nil, stats, archErr(http.StatusBadRequest, "unsupported", "不支持打包该类型文件："+disp)
		}
	}
	if tooMany {
		return nil, stats, archErr(http.StatusRequestEntityTooLarge, "too_many",
			fmt.Sprintf("压缩包条目超过上限 %d", maxArchiveEntries))
	}
	if len(entries) == 0 {
		return nil, stats, archErr(http.StatusBadRequest, "empty", "没有可打包的内容")
	}
	return entries, stats, nil
}

func writeZipEntries(w io.Writer, entries []arcEntry) (arcStats, error) {
	var st arcStats
	zw := zip.NewWriter(w)
	zw.RegisterCompressor(zip.Deflate, func(out io.Writer) (io.WriteCloser, error) {
		return flate.NewWriter(out, flate.BestSpeed)
	})
	for _, e := range entries {
		hdr := &zip.FileHeader{Name: e.name, Modified: e.fi.ModTime()}
		if e.dir {
			hdr.Method = zip.Store
			hdr.SetMode(os.ModeDir | 0o755)
		} else {
			if shouldStore(e.name) || e.fi.Size() == 0 {
				hdr.Method = zip.Store
			} else {
				hdr.Method = zip.Deflate
			}
			hdr.SetMode(e.fi.Mode().Perm())
		}
		fw, err := zw.CreateHeader(hdr)
		if err != nil {
			_ = zw.Close()
			return st, err
		}
		if e.dir {
			st.Dirs++
			continue
		}
		f, err := os.Open(e.local)
		if err != nil {
			_ = zw.Close()
			return st, fmt.Errorf("读取 %s 失败：%w", e.name, err)
		}
		n, cerr := io.Copy(fw, f)
		_ = f.Close()
		if cerr != nil {
			_ = zw.Close()
			return st, cerr
		}
		st.Files++
		st.Bytes += n
	}
	st.Entries = len(entries)
	if err := zw.Close(); err != nil {
		return st, err
	}
	return st, nil
}

func writeTarGzEntries(w io.Writer, entries []arcEntry) (arcStats, error) {
	var st arcStats
	gz, err := gzip.NewWriterLevel(w, gzip.BestSpeed)
	if err != nil {
		return st, err
	}
	tw := tar.NewWriter(gz)
	for _, e := range entries {
		hdr, err := tar.FileInfoHeader(e.fi, "")
		if err != nil {
			return st, err
		}
		hdr.Name = e.name
		hdr.Uid, hdr.Gid = 0, 0
		hdr.Uname, hdr.Gname = "", ""
		if e.dir {
			hdr.Typeflag = tar.TypeDir
			if !strings.HasSuffix(hdr.Name, "/") {
				hdr.Name += "/"
			}
			hdr.Mode = 0o755
		} else {
			hdr.Typeflag = tar.TypeReg
			hdr.Mode = int64(e.fi.Mode().Perm())
			hdr.Size = e.fi.Size()
		}
		if err := tw.WriteHeader(hdr); err != nil {
			return st, err
		}
		if e.dir {
			st.Dirs++
			continue
		}
		f, err := os.Open(e.local)
		if err != nil {
			return st, fmt.Errorf("读取 %s 失败：%w", e.name, err)
		}
		n, cerr := io.Copy(tw, f)
		_ = f.Close()
		if cerr != nil {
			return st, cerr
		}
		st.Files++
		st.Bytes += n
	}
	if err := tw.Close(); err != nil {
		return st, err
	}
	if err := gz.Close(); err != nil {
		return st, err
	}
	st.Entries = len(entries)
	return st, nil
}

func writeArchive(format string, w io.Writer, entries []arcEntry) (arcStats, error) {
	switch format {
	case "zip":
		return writeZipEntries(w, entries)
	case "tar.gz":
		return writeTarGzEntries(w, entries)
	default:
		return arcStats{}, archErr(http.StatusBadRequest, "bad_format", "不支持的压缩格式："+format)
	}
}

// handleArchive 把所选路径压缩到 dest（默认放到第一项所在目录）。
func (s *Server) handleArchive(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Paths     []string `json:"paths"`
		Dest      string   `json:"dest"`
		Format    string   `json:"format"`
		Overwrite bool     `json:"overwrite"`
	}
	if err := decodeJSON(w, r, &req, 1<<20); err != nil {
		writeErr(w, http.StatusBadRequest, "bad_json", "请求体不是合法 JSON")
		return
	}
	format, ext, ok := normalizeArchiveFormat(req.Format)
	if !ok {
		writeErr(w, http.StatusBadRequest, "bad_format", "不支持的压缩格式（仅支持 zip / tar.gz）")
		return
	}
	if len(req.Paths) == 0 {
		writeErr(w, http.StatusBadRequest, "bad_request", "paths 不能为空")
		return
	}

	var destLocal, destDisp string
	if strings.TrimSpace(req.Dest) == "" {
		_, disp0, ok0 := normPath(req.Paths[0])
		if !ok0 || req.Paths[0] == "" {
			writeErr(w, http.StatusBadRequest, "bad_path", "非法路径")
			return
		}
		base := path.Base(disp0)
		if len(req.Paths) != 1 || base == "/" || base == "." || base == "" || strings.HasSuffix(base, ":") {
			base = "archive"
		}
		destLocal, destDisp, ok = normPath(joinDisp(parentOf(disp0), base+ext))
		if !ok {
			writeErr(w, http.StatusBadRequest, "bad_path", "非法目标路径")
			return
		}
	} else {
		destLocal, destDisp, ok = normPath(req.Dest)
		if !ok {
			writeErr(w, http.StatusBadRequest, "bad_path", "非法目标路径")
			return
		}
	}
	if reason := checkMutation("archive", destDisp, s.extra, s.cfg.ReadOnly); reason != "" {
		writeErr(w, http.StatusForbidden, "forbidden", reason)
		return
	}
	if tfi, err := os.Lstat(destLocal); err == nil {
		if tfi.IsDir() {
			writeErr(w, http.StatusBadRequest, "is_dir", "目标是一个目录")
			return
		}
		if !req.Overwrite {
			writeErr(w, http.StatusConflict, "exists", "目标文件已存在："+path.Base(destDisp))
			return
		}
	}
	parentLocal := filepath.Dir(destLocal)
	if pfi, err := os.Stat(parentLocal); err != nil || !pfi.IsDir() {
		writeErr(w, http.StatusNotFound, "parent_not_found", "目标父目录不存在")
		return
	}

	entries, bstats, err := buildArchiveEntries(req.Paths, destLocal)
	if err != nil {
		writeArcErr(w, err)
		return
	}

	tmp, err := os.CreateTemp(parentLocal, ".lbx-arc-*.tmp")
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "io_error", "无法创建临时文件："+err.Error())
		return
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = tmp.Close()
			_ = os.Remove(tmpName)
		}
	}()
	wstats, err := writeArchive(format, tmp, entries)
	if err != nil {
		writeArcErr(w, err)
		return
	}
	if err := tmp.Close(); err != nil {
		writeErr(w, http.StatusInternalServerError, "io_error", "写入失败："+err.Error())
		return
	}
	_ = os.Chmod(tmpName, 0o644)
	if err := osRenameForce(tmpName, destLocal); err != nil {
		writeErr(w, http.StatusInternalServerError, "io_error", "保存失败："+err.Error())
		return
	}
	cleanup = false
	size := int64(0)
	if info, err := os.Stat(destLocal); err == nil {
		size = info.Size()
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"path":    destDisp,
		"format":  format,
		"entries": wstats.Entries,
		"files":   wstats.Files,
		"dirs":    wstats.Dirs,
		"bytes":   wstats.Bytes,
		"skipped": bstats.Skipped + wstats.Skipped,
		"size":    size,
	})
}

// handleDownloadArchive 把所选路径流式打包为附件下载（不落盘）。
func (s *Server) handleDownloadArchive(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Paths  []string `json:"paths"`
		Format string   `json:"format"`
	}
	if err := decodeJSON(w, r, &req, 1<<20); err != nil {
		writeErr(w, http.StatusBadRequest, "bad_json", "请求体不是合法 JSON")
		return
	}
	format, ext, ok := normalizeArchiveFormat(req.Format)
	if !ok {
		writeErr(w, http.StatusBadRequest, "bad_format", "不支持的压缩格式（仅支持 zip / tar.gz）")
		return
	}
	entries, bstats, err := buildArchiveEntries(req.Paths, "")
	if err != nil {
		writeArcErr(w, err)
		return
	}
	fname := "files" + ext
	if len(req.Paths) == 1 {
		if _, disp0, ok0 := normPath(req.Paths[0]); ok0 {
			if base := path.Base(disp0); base != "" && base != "/" && base != "." && !strings.HasSuffix(base, ":") {
				fname = base + ext
			}
		}
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	if cd := mime.FormatMediaType("attachment", map[string]string{"filename": fname}); cd != "" {
		w.Header().Set("Content-Disposition", cd)
	}
	w.Header().Set("X-Archive-Entries", strconv.Itoa(len(entries)))
	w.WriteHeader(http.StatusOK)
	if _, err := writeArchive(format, w, entries); err != nil {
		log.Printf("打包下载中断: %v（已跳过 %d 项）", err, bstats.Skipped)
	}
}

// ---------- 解压 ----------

func archiveStem(base string) string {
	low := strings.ToLower(base)
	for _, suf := range []string{".tar.gz", ".tar.bz2", ".tar.xz", ".tgz", ".tbz2", ".txz", ".zip", ".tar", ".7z", ".rar"} {
		if strings.HasSuffix(low, suf) && len(base) > len(suf) {
			return base[:len(base)-len(suf)]
		}
	}
	return base + ".extracted"
}

// cleanArchiveEntryName 归一化压缩包内条目名；绝对路径、盘符与越界 .. 一律拒绝。
func cleanArchiveEntryName(raw string) (string, bool) {
	if raw == "" || strings.ContainsRune(raw, 0) {
		return "", false
	}
	s := strings.ReplaceAll(raw, "\\", "/")
	if strings.HasPrefix(s, "/") {
		return "", false
	}
	if len(s) >= 2 && s[1] == ':' {
		return "", false
	}
	clean := path.Clean(s)
	if clean == "." || clean == "" {
		return "", false
	}
	if clean == ".." || strings.HasPrefix(clean, "../") {
		return "", false
	}
	return clean, true
}

func detectArchiveKind(local string) (string, error) {
	f, err := os.Open(local)
	if err != nil {
		return "", err
	}
	defer f.Close()
	head := make([]byte, 512)
	n, _ := io.ReadFull(f, head)
	if n < 4 {
		return "", archErr(http.StatusUnsupportedMediaType, "unsupported", "压缩包为空或过小")
	}
	head = head[:n]
	if bytes.HasPrefix(head, []byte{0x37, 0x7A, 0xBC, 0xAF, 0x27, 0x1C}) {
		return "7z", nil
	}
	if bytes.HasPrefix(head, []byte("Rar!\x1a\x07")) {
		return "rar", nil
	}
	if bytes.HasPrefix(head, []byte("PK\x03\x04")) || bytes.HasPrefix(head, []byte("PK\x05\x06")) ||
		bytes.HasPrefix(head, []byte("PK\x07\x08")) {
		return "zip", nil
	}
	if head[0] == 0x1f && head[1] == 0x8b {
		return "tar.gz", nil
	}
	if n >= 262 && string(head[257:262]) == "ustar" {
		return "tar", nil
	}
	return "", archErr(http.StatusUnsupportedMediaType, "unsupported", "仅支持 ZIP / tar.gz / tar / 7z / RAR 压缩包")
}

type extractState struct {
	destLocal  string
	destDisp   string
	overwrite  bool
	files      int
	dirs       int
	skipped    int
	bytes      int64
	entries    int
	totalBytes int64
	warnings   []string
	created    []string // 已写入文件与新建目录（失败时回滚）
}

func (st *extractState) skip(msg string) {
	st.skipped++
	if len(st.warnings) < 10 {
		st.warnings = append(st.warnings, msg)
	}
}

func (st *extractState) rollback() {
	for i := len(st.created) - 1; i >= 0; i-- {
		_ = os.Remove(st.created[i])
	}
}

func (st *extractState) ensureDir(local string) error {
	if fi, err := os.Stat(local); err == nil {
		if fi.IsDir() {
			return nil
		}
		return archErr(http.StatusConflict, "exists", "目标路径被非目录占用："+filepath.ToSlash(local))
	}
	if err := os.MkdirAll(local, 0o755); err != nil {
		return err
	}
	st.created = append(st.created, local)
	return nil
}

func (st *extractState) addDir(rel string) error {
	if err := st.ensureDir(filepath.Join(st.destLocal, filepath.FromSlash(rel))); err != nil {
		return err
	}
	st.dirs++
	return nil
}

func (st *extractState) addFile(rel string, r io.Reader, mode os.FileMode, mtime time.Time) error {
	st.entries++
	if st.entries > maxExtractEntries {
		return archErr(http.StatusRequestEntityTooLarge, "too_large",
			fmt.Sprintf("压缩包条目超过上限 %d", maxExtractEntries))
	}
	if !isUnder(joinDisp(st.destDisp, rel), st.destDisp) {
		return archErr(http.StatusBadRequest, "bad_entry", "条目路径越界："+rel)
	}
	perm := mode & 0o777
	if perm == 0 {
		perm = 0o644
	}
	target := filepath.Join(st.destLocal, filepath.FromSlash(rel))
	if err := st.ensureDir(filepath.Dir(target)); err != nil {
		return err
	}
	if fi, err := os.Lstat(target); err == nil {
		if fi.IsDir() {
			st.skip("同名目录已存在，跳过文件：" + rel)
			return nil
		}
		if !st.overwrite {
			st.skip("同名文件已存在，跳过：" + rel)
			return nil
		}
	}
	remaining := maxExtractTotal - st.totalBytes
	if remaining <= 0 {
		return archErr(http.StatusRequestEntityTooLarge, "too_large", "解压后总大小超过上限")
	}
	limit := remaining
	if limit > maxExtractSingle {
		limit = maxExtractSingle
	}
	tmp, err := os.CreateTemp(filepath.Dir(target), ".lbx-ext-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = tmp.Close()
			_ = os.Remove(tmpName)
		}
	}()
	n, cerr := io.Copy(tmp, io.LimitReader(r, limit+1))
	if cerr != nil {
		return cerr
	}
	if n > limit {
		return archErr(http.StatusRequestEntityTooLarge, "too_large", "解压后文件超过大小上限："+rel)
	}
	_ = tmp.Chmod(perm)
	if err := tmp.Close(); err != nil {
		return err
	}
	if !mtime.IsZero() {
		_ = os.Chtimes(tmpName, mtime, mtime)
	}
	if err := osRenameForce(tmpName, target); err != nil {
		return err
	}
	cleanup = false
	st.totalBytes += n
	st.bytes += n
	st.files++
	st.created = append(st.created, target)
	return nil
}

func (st *extractState) runZip(local string) error {
	zr, err := zip.OpenReader(local)
	if err != nil {
		return archErr(http.StatusUnsupportedMediaType, "bad_archive", "无法读取 ZIP："+err.Error())
	}
	defer zr.Close()
	for _, f := range zr.File {
		if strings.Trim(f.Name, "/\\") == "" {
			continue
		}
		name, ok := cleanArchiveEntryName(f.Name)
		if !ok {
			st.skip("非法条目已跳过：" + f.Name)
			continue
		}
		if f.FileInfo().IsDir() || strings.HasSuffix(f.Name, "/") {
			if err := st.addDir(name); err != nil {
				return err
			}
			continue
		}
		mode := f.Mode()
		if mode&os.ModeSymlink != 0 {
			st.skip("符号链接条目已跳过：" + name)
			continue
		}
		if mode.Type() != 0 && !mode.IsRegular() {
			st.skip("非常规文件条目已跳过：" + name)
			continue
		}
		rc, err := f.Open()
		if err != nil {
			st.skip("无法读取条目：" + name)
			continue
		}
		err = st.addFile(name, rc, mode.Perm(), f.Modified)
		_ = rc.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

func (st *extractState) runTar(tr *tar.Reader) error {
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return archErr(http.StatusUnsupportedMediaType, "bad_archive", "读取 tar 失败："+err.Error())
		}
		if strings.Trim(hdr.Name, "/") == "" {
			continue
		}
		name, ok := cleanArchiveEntryName(hdr.Name)
		if !ok {
			st.skip("非法条目已跳过：" + hdr.Name)
			continue
		}
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := st.addDir(name); err != nil {
				return err
			}
		case tar.TypeReg, tar.TypeRegA:
			if err := st.addFile(name, tr, os.FileMode(hdr.Mode&0o777), hdr.ModTime); err != nil {
				return err
			}
		default:
			st.skip("非常规条目已跳过：" + name)
		}
	}
}

// run7z 解压 7z 压缩包（纯 Go sevenzip 读取器；不支持密码与多卷残缺）。
func (st *extractState) run7z(local string) error {
	zr, err := sevenzip.OpenReader(local)
	if err != nil {
		if isSevenZipEncrypted(err) {
			return archErr(http.StatusUnsupportedMediaType, "encrypted", "7z 已加密，暂不支持密码解压")
		}
		return archErr(http.StatusUnsupportedMediaType, "bad_archive", "无法读取 7z："+err.Error())
	}
	defer zr.Close()
	for _, f := range zr.File {
		if strings.Trim(f.Name, "/\\") == "" {
			continue
		}
		name, ok := cleanArchiveEntryName(f.Name)
		if !ok {
			st.skip("非法条目已跳过：" + f.Name)
			continue
		}
		mode := f.Mode()
		if mode.IsDir() || strings.HasSuffix(f.Name, "/") {
			if err := st.addDir(name); err != nil {
				return err
			}
			continue
		}
		if mode&os.ModeSymlink != 0 {
			st.skip("符号链接条目已跳过：" + name)
			continue
		}
		if mode.Type() != 0 && !mode.IsRegular() {
			st.skip("非常规文件条目已跳过：" + name)
			continue
		}
		rc, err := f.Open()
		if err != nil {
			if isSevenZipEncrypted(err) {
				return archErr(http.StatusUnsupportedMediaType, "encrypted", "7z 含加密内容，暂不支持密码解压")
			}
			st.skip("无法读取条目：" + name)
			continue
		}
		err = st.addFile(name, rc, mode.Perm(), f.Modified)
		_ = rc.Close()
		if err != nil {
			if isSevenZipEncrypted(err) {
				return archErr(http.StatusUnsupportedMediaType, "encrypted", "7z 含加密内容，暂不支持密码解压")
			}
			return err
		}
	}
	return nil
}

func isSevenZipEncrypted(err error) bool {
	if err == nil {
		return false
	}
	var re *sevenzip.ReadError
	if errors.As(err, &re) && re.Encrypted {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "password") || strings.Contains(msg, "encrypted")
}

// runRar 解压 RAR4 / RAR5 压缩包（纯 Go rardecode；字典上限 32 MiB，防内存放大）。
func (st *extractState) runRar(local string) error {
	rr, err := rardecode.OpenReader(local, rardecode.MaxDictionarySize(32<<20))
	if err != nil {
		if isRarEncrypted(err) {
			return archErr(http.StatusUnsupportedMediaType, "encrypted", "RAR 已加密，暂不支持密码解压")
		}
		return archErr(http.StatusUnsupportedMediaType, "bad_archive", "无法读取 RAR："+err.Error())
	}
	defer rr.Close()
	for {
		h, err := rr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			if isRarEncrypted(err) {
				return archErr(http.StatusUnsupportedMediaType, "encrypted", "RAR 已加密，暂不支持密码解压")
			}
			if errors.Is(err, rardecode.ErrMultiVolume) {
				return archErr(http.StatusUnsupportedMediaType, "bad_archive", "RAR 分卷不完整，请确保所有分卷在同一目录")
			}
			return archErr(http.StatusUnsupportedMediaType, "bad_archive", "读取 RAR 失败："+err.Error())
		}
		if h.HeaderEncrypted || h.Encrypted {
			return archErr(http.StatusUnsupportedMediaType, "encrypted", "RAR 已加密，暂不支持密码解压")
		}
		if strings.Trim(h.Name, "/\\") == "" {
			continue
		}
		name, ok := cleanArchiveEntryName(h.Name)
		if !ok {
			st.skip("非法条目已跳过：" + h.Name)
			continue
		}
		mode := h.Mode()
		if h.IsDir || mode.IsDir() {
			if err := st.addDir(name); err != nil {
				return err
			}
			continue
		}
		if h.LinkType != rardecode.LinkTypeNone || mode&os.ModeSymlink != 0 {
			st.skip("链接条目已跳过：" + name)
			continue
		}
		if mode.Type() != 0 && !mode.IsRegular() {
			st.skip("非常规文件条目已跳过：" + name)
			continue
		}
		if err := st.addFile(name, rr, mode.Perm(), h.ModificationTime); err != nil {
			if isRarEncrypted(err) {
				return archErr(http.StatusUnsupportedMediaType, "encrypted", "RAR 已加密，暂不支持密码解压")
			}
			if errors.Is(err, rardecode.ErrMultiVolume) {
				return archErr(http.StatusUnsupportedMediaType, "bad_archive", "RAR 分卷不完整，请确保所有分卷在同一目录")
			}
			return err
		}
	}
}

func isRarEncrypted(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, rardecode.ErrArchivedFileEncrypted) {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "password") || strings.Contains(msg, "encrypted")
}

func (s *Server) handleExtract(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Path      string `json:"path"`
		Dest      string `json:"dest"`
		Overwrite bool   `json:"overwrite"`
	}
	if err := decodeJSON(w, r, &req, 256*1024); err != nil {
		writeErr(w, http.StatusBadRequest, "bad_json", "请求体不是合法 JSON")
		return
	}
	if strings.TrimSpace(req.Path) == "" {
		writeErr(w, http.StatusBadRequest, "bad_path", "缺少 path 参数")
		return
	}
	srcLocal, srcDisp, ok := normPath(req.Path)
	if !ok {
		writeErr(w, http.StatusBadRequest, "bad_path", "非法路径")
		return
	}
	fi, err := os.Stat(srcLocal)
	if err != nil {
		s.fsError(w, err)
		return
	}
	if fi.IsDir() {
		writeErr(w, http.StatusBadRequest, "is_dir", "目录无法解压")
		return
	}
	kind, err := detectArchiveKind(srcLocal)
	if err != nil {
		writeArcErr(w, err)
		return
	}

	var destLocal, destDisp string
	if strings.TrimSpace(req.Dest) == "" {
		stem := archiveStem(path.Base(srcDisp))
		if stem == "" || stem == "." || stem == "/" {
			stem = "extracted"
		}
		destLocal, destDisp, ok = normPath(joinDisp(parentOf(srcDisp), stem))
		if !ok {
			writeErr(w, http.StatusBadRequest, "bad_path", "非法目标路径")
			return
		}
	} else {
		destLocal, destDisp, ok = normPath(req.Dest)
		if !ok {
			writeErr(w, http.StatusBadRequest, "bad_path", "非法目标路径")
			return
		}
	}
	if destLocal == srcLocal || destDisp == srcDisp {
		writeErr(w, http.StatusBadRequest, "bad_path", "解压目标不能与压缩包相同")
		return
	}
	if reason := checkMutation("extract", destDisp, s.extra, s.cfg.ReadOnly); reason != "" {
		writeErr(w, http.StatusForbidden, "forbidden", reason)
		return
	}
	if dfi, err := os.Lstat(destLocal); err == nil {
		if !dfi.IsDir() {
			writeErr(w, http.StatusConflict, "exists", "目标路径已存在且不是目录："+destDisp)
			return
		}
		if !req.Overwrite {
			if des, _ := os.ReadDir(destLocal); len(des) > 0 {
				writeErr(w, http.StatusConflict, "exists", "目标目录已存在且非空："+destDisp)
				return
			}
		}
	} else if errors.Is(err, os.ErrNotExist) {
		if err := os.MkdirAll(destLocal, 0o755); err != nil {
			s.fsError(w, err)
			return
		}
	} else {
		s.fsError(w, err)
		return
	}

	st := &extractState{destLocal: destLocal, destDisp: destDisp, overwrite: req.Overwrite, warnings: []string{}}
	switch kind {
	case "zip":
		err = st.runZip(srcLocal)
	case "7z":
		err = st.run7z(srcLocal)
	case "rar":
		err = st.runRar(srcLocal)
	case "tar.gz":
		f, oerr := os.Open(srcLocal)
		if oerr != nil {
			err = oerr
			break
		}
		gz, gerr := gzip.NewReader(f)
		if gerr != nil {
			_ = f.Close()
			err = archErr(http.StatusUnsupportedMediaType, "bad_archive", "无法读取 gzip："+gerr.Error())
			break
		}
		err = st.runTar(tar.NewReader(gz))
		_ = gz.Close()
		_ = f.Close()
	case "tar":
		f, oerr := os.Open(srcLocal)
		if oerr != nil {
			err = oerr
			break
		}
		err = st.runTar(tar.NewReader(f))
		_ = f.Close()
	}
	if err != nil {
		st.rollback()
		writeArcErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":       true,
		"path":     srcDisp,
		"dest":     destDisp,
		"format":   kind,
		"files":    st.files,
		"dirs":     st.dirs,
		"skipped":  st.skipped,
		"bytes":    st.bytes,
		"warnings": st.warnings,
	})
}
