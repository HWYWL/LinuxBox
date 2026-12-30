package filemgr

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// ---------- 测试辅助 ----------

type apiResp struct {
	status int
	body   map[string]any
	raw    []byte
	header http.Header
}

func doReq(t *testing.T, method, url string, body any) apiResp {
	t.Helper()
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		r = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, url, r)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, url, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	out := apiResp{status: resp.StatusCode, raw: raw, header: resp.Header}
	_ = json.Unmarshal(raw, &out.body)
	return out
}

func newTestServer(t *testing.T, mutate func(*Config)) (*httptest.Server, string, Config) {
	t.Helper()
	dir := t.TempDir()
	cfg := Config{
		PkgDir:     filepath.Join(dir, ".pkg"),
		DataDir:    filepath.Join(dir, "data"),
		StartPath:  dir,
		ShowHidden: true,
		MaxEditKB:  defaultMaxKB,
	}
	if mutate != nil {
		mutate(&cfg)
	}
	if err := os.MkdirAll(cfg.PkgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(cfg.DataDir, 0o755); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(NewServer(cfg).Handler())
	t.Cleanup(srv.Close)
	return srv, dir, cfg
}

func mustOK(t *testing.T, r apiResp, what string) {
	t.Helper()
	if r.status != http.StatusOK {
		t.Fatalf("%s: status=%d body=%s", what, r.status, string(r.raw))
	}
	if ok, _ := r.body["ok"].(bool); !ok {
		t.Fatalf("%s: ok!=true body=%s", what, string(r.raw))
	}
}

// ---------- 纯逻辑 ----------

func TestCheckMutation(t *testing.T) {
	cases := []struct {
		op     string
		path   string
		extra  []string
		ro     bool
		denied bool
	}{
		{"delete", "/", nil, false, true},
		{"delete", "/etc", nil, false, true},
		{"delete", "/tmp", nil, false, true},
		{"rename", "/usr", nil, false, true},
		{"delete", "/status", nil, false, true},
		{"delete", "/etc/passwd", nil, false, false},
		{"write", "/etc/config/network", nil, false, false},
		{"write", "/etc/init.d/foo", nil, false, false},
		{"mkdir", "/tmp/newdir", nil, false, false},
		{"write", "/proc/sys/net/ipv4/ip_forward", nil, false, true},
		{"write", "/sys/class/net", nil, false, true},
		{"write", "/dev/null", nil, false, true},
		{"delete", "/Plugin/x", nil, false, true},
		{"upload", "/Plugin/linuxbox-filemgr", nil, false, true},
		{"write", "/opt/pkg/bin/x", []string{"/opt/pkg"}, false, true},
		{"write", "/opt/pkg2/bin/x", []string{"/opt/pkg"}, false, false},
		{"write", "/etc/x", nil, true, true},
		{"write", "/etc/x", nil, false, false},
		{"write", "", nil, false, true},
		{"write", "relative/path", nil, false, true},
		{"chmod", "/etc", nil, false, true},
		{"chmod", "/tmp", nil, false, true},
		{"chmod", "/", nil, false, true},
		{"chmod", "/proc/1", nil, false, true},
		{"chmod", "/etc/passwd", nil, false, false},
		{"chmod", "/opt/pkg", []string{"/opt/pkg"}, false, true},
		{"chmod", "/etc/passwd", nil, true, true},
	}
	for _, c := range cases {
		got := checkMutation(c.op, c.path, c.extra, c.ro)
		if (got != "") != c.denied {
			t.Errorf("checkMutation(%q,%q,extra=%v,ro=%v)=%q, want denied=%v", c.op, c.path, c.extra, c.ro, got, c.denied)
		}
	}
}

func TestSanitizeUploadName(t *testing.T) {
	cases := map[string]string{
		"a.txt":            "a.txt",
		"../../etc/passwd": "passwd",
		`C:\evil\x.txt`:    "x.txt",
		"dir/":             "dir",
		"..":               "",
		".":                "",
		"":                 "",
		"  ":               "",
		"a\x00b":           "",
	}
	for in, want := range cases {
		if got := sanitizeUploadName(in); got != want {
			t.Errorf("sanitizeUploadName(%q)=%q, want %q", in, got, want)
		}
	}
}

func TestListDirSortFilterPage(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"b.txt", "A.txt", ".hidden", "z.txt"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(name), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(dir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	entries, total, err := listDir(dir, true, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if total != 5 || len(entries) != 5 {
		t.Fatalf("total=%d len=%d, want 5", total, len(entries))
	}
	// 目录在前，其余按名称不区分大小写升序
	if !entries[0].IsDir || entries[0].Name != "sub" {
		t.Fatalf("first entry = %+v, want dir sub", entries[0])
	}
	names := []string{entries[1].Name, entries[2].Name, entries[3].Name, entries[4].Name}
	if strings.Join(names, ",") != ".hidden,A.txt,b.txt,z.txt" {
		t.Fatalf("names = %v", names)
	}

	entries, total, _ = listDir(dir, false, 0, 0)
	if total != 4 || len(entries) != 4 {
		t.Fatalf("hidden off: total=%d len=%d, want 4", total, len(entries))
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name, ".") {
			t.Fatalf("hidden entry leaked: %s", e.Name)
		}
	}

	entries, total, _ = listDir(dir, true, 1, 2)
	if total != 5 || len(entries) != 2 || entries[0].Name != ".hidden" || entries[1].Name != "A.txt" {
		t.Fatalf("page: total=%d entries=%+v", total, entries)
	}

	entries, total, _ = listDir(dir, true, 99, 2)
	if total != 5 || len(entries) != 0 {
		t.Fatalf("offset beyond: total=%d len=%d", total, len(entries))
	}
}

func TestConfigFromEnvAndMainJSON(t *testing.T) {
	dir := t.TempDir()
	cfgDir := filepath.Join(dir, "cfg")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	mj := `{"start_path":` + `"` + strings.ReplaceAll(dir, `\`, `\\`) + `"` + `,"show_hidden":false,"max_edit_kb":64,"readonly":true}`
	if err := os.WriteFile(filepath.Join(cfgDir, "main.json"), []byte(mj), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("RPKG_ADMIN_PORT", "18001")
	t.Setenv("LBX_LISTEN", "")
	t.Setenv("LBX_START_PATH", "")
	t.Setenv("LBX_MAX_EDIT_KB", "")
	t.Setenv("RPKG_CONFIG_DIR", cfgDir)
	t.Setenv("RPKG_PKG_DIR", filepath.Join(dir, "pkg"))
	t.Setenv("RPKG_USB_DATA_DIR", filepath.Join(dir, "usbdata"))
	t.Setenv("RPKG_VERSION", "0.1.0")

	cfg, err := loadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Listen != "127.0.0.1:18001" {
		t.Errorf("Listen=%q", cfg.Listen)
	}
	if cfg.ShowHidden || !cfg.ReadOnly || cfg.MaxEditKB != 64 {
		t.Errorf("config from main.json not applied: %+v", cfg)
	}
	if filepath.Clean(cfg.StartPath) != filepath.Clean(dir) {
		t.Errorf("StartPath=%q want %q", cfg.StartPath, dir)
	}
	if cfg.USBDataDir == "" {
		t.Errorf("USBDataDir should be read from env")
	}
}

// ---------- HTTP 接口 ----------

func TestAPIHealthMetaStatic(t *testing.T) {
	srv, dir, _ := newTestServer(t, nil)

	r := doReq(t, "GET", srv.URL+"/api/health", nil)
	mustOK(t, r, "health")
	if r.body["id"] != pluginID {
		t.Fatalf("health id=%v", r.body["id"])
	}

	r = doReq(t, "GET", srv.URL+"/api/meta", nil)
	mustOK(t, r, "meta")
	if filepath.ToSlash(dir) != r.body["startPath"] {
		t.Fatalf("meta startPath=%v want %v", r.body["startPath"], filepath.ToSlash(dir))
	}
	roots, _ := r.body["roots"].([]any)
	if len(roots) == 0 {
		t.Fatalf("meta roots empty")
	}

	r = doReq(t, "GET", srv.URL+"/", nil)
	if r.status != 200 || !strings.Contains(string(r.raw), "LinuxBox 文件管理") {
		t.Fatalf("index: status=%d body=%s", r.status, string(r.raw))
	}
	if ct := r.header.Get("Content-Type"); !strings.Contains(ct, "text/html") {
		t.Fatalf("index content-type=%q", ct)
	}
	if strings.Contains(string(r.raw), "<script>") {
		t.Fatalf("index.html 不允许内联脚本")
	}

	r = doReq(t, "GET", srv.URL+"/app.js", nil)
	if r.status != 200 || !strings.Contains(string(r.raw), "linuxbox-filemgr") {
		t.Fatalf("app.js: status=%d", r.status)
	}
	r = doReq(t, "GET", srv.URL+"/style.css", nil)
	if r.status != 200 || !strings.Contains(r.header.Get("Content-Type"), "text/css") {
		t.Fatalf("style.css: status=%d ct=%q", r.status, r.header.Get("Content-Type"))
	}

	r = doReq(t, "GET", srv.URL+"/api/does-not-exist", nil)
	if r.status != 404 || r.body["error"] != "not_found" {
		t.Fatalf("unknown api: status=%d body=%s", r.status, string(r.raw))
	}
}

func TestAPICRUD(t *testing.T) {
	srv, dir, _ := newTestServer(t, nil)
	d := filepath.ToSlash(dir)

	// list 起始目录
	r := doReq(t, "GET", srv.URL+"/api/list?path="+d, nil)
	mustOK(t, r, "list")
	if r.body["path"] != d {
		t.Fatalf("list path=%v want %v", r.body["path"], d)
	}

	// mkdir
	sub := filepath.Join(dir, "子目录")
	r = doReq(t, "POST", srv.URL+"/api/mkdir", map[string]any{"path": sub})
	mustOK(t, r, "mkdir")
	r = doReq(t, "POST", srv.URL+"/api/mkdir", map[string]any{"path": sub})
	if r.status != 409 || r.body["error"] != "exists" {
		t.Fatalf("mkdir dup: status=%d body=%s", r.status, string(r.raw))
	}

	// write → read
	fileA := filepath.Join(sub, "a.txt")
	content := "你好，LinuxBox\nline2\n"
	r = doReq(t, "POST", srv.URL+"/api/write", map[string]any{"path": fileA, "content": content})
	mustOK(t, r, "write")
	if int(r.body["size"].(float64)) != len(content) {
		t.Fatalf("write size=%v want %d", r.body["size"], len(content))
	}
	r = doReq(t, "GET", srv.URL+"/api/read?path="+filepath.ToSlash(fileA), nil)
	mustOK(t, r, "read")
	if r.body["content"] != content {
		t.Fatalf("read content=%q", r.body["content"])
	}
	// write 不允许写到不存在父目录
	r = doReq(t, "POST", srv.URL+"/api/write", map[string]any{"path": filepath.Join(dir, "nope", "x.txt"), "content": "x"})
	if r.status != 404 || r.body["error"] != "parent_not_found" {
		t.Fatalf("write missing parent: status=%d body=%s", r.status, string(r.raw))
	}
	// 文件列表里应包含 a.txt
	r = doReq(t, "GET", srv.URL+"/api/list?path="+filepath.ToSlash(sub)+"&show_hidden=1", nil)
	mustOK(t, r, "list sub")
	entries := r.body["entries"].([]any)
	found := false
	for _, it := range entries {
		m := it.(map[string]any)
		if m["name"] == "a.txt" && m["kind"] == "file" && m["isDir"] == false {
			found = true
		}
	}
	if !found {
		t.Fatalf("a.txt not in listing: %s", string(r.raw))
	}

	// rename
	fileB := filepath.Join(sub, "b.txt")
	r = doReq(t, "POST", srv.URL+"/api/rename", map[string]any{"from": fileA, "to": fileB})
	mustOK(t, r, "rename")
	if _, err := os.Stat(fileA); !os.IsNotExist(err) {
		t.Fatalf("old path still exists")
	}
	// 目标已存在：不覆盖 → 409；覆盖 → 200
	fileC := filepath.Join(sub, "c.txt")
	doReq(t, "POST", srv.URL+"/api/write", map[string]any{"path": fileC, "content": "C"})
	r = doReq(t, "POST", srv.URL+"/api/rename", map[string]any{"from": fileC, "to": fileB})
	if r.status != 409 || r.body["error"] != "exists" {
		t.Fatalf("rename exists: status=%d body=%s", r.status, string(r.raw))
	}
	r = doReq(t, "POST", srv.URL+"/api/rename", map[string]any{"from": fileC, "to": fileB, "overwrite": true})
	mustOK(t, r, "rename overwrite")
	got, _ := os.ReadFile(fileB)
	if string(got) != "C" {
		t.Fatalf("after overwrite content=%q", string(got))
	}
	// 目录不能移进自身内部
	r = doReq(t, "POST", srv.URL+"/api/rename", map[string]any{"from": sub, "to": filepath.Join(sub, "inner", "x")})
	if r.status != 400 || r.body["error"] != "invalid_target" {
		t.Fatalf("rename into self: status=%d body=%s", r.status, string(r.raw))
	}

	// download
	r = doReq(t, "GET", srv.URL+"/api/download?path="+filepath.ToSlash(fileB), nil)
	if r.status != 200 || string(r.raw) != "C" {
		t.Fatalf("download: status=%d body=%q", r.status, string(r.raw))
	}
	if cd := r.header.Get("Content-Disposition"); !strings.HasPrefix(cd, "attachment") {
		t.Fatalf("download Content-Disposition=%q", cd)
	}

	// delete
	r = doReq(t, "POST", srv.URL+"/api/delete", map[string]any{"paths": []string{filepath.ToSlash(fileB)}})
	mustOK(t, r, "delete")
	r = doReq(t, "POST", srv.URL+"/api/delete", map[string]any{"paths": []string{filepath.ToSlash(fileB)}})
	if r.status != 207 {
		t.Fatalf("delete missing: status=%d body=%s", r.status, string(r.raw))
	}
	res := r.body["results"].([]any)[0].(map[string]any)
	if res["error"] != "not_found" {
		t.Fatalf("delete missing result=%v", res)
	}
}

func TestAPIUpload(t *testing.T) {
	srv, dir, _ := newTestServer(t, nil)

	upload := func(query string, files map[string]string) apiResp {
		var buf bytes.Buffer
		mw := multipart.NewWriter(&buf)
		for name, body := range files {
			fw, err := mw.CreateFormFile("file", name)
			if err != nil {
				t.Fatal(err)
			}
			_, _ = fw.Write([]byte(body))
		}
		_ = mw.Close()
		req, _ := http.NewRequest("POST", srv.URL+"/api/upload?"+query, &buf)
		req.Header.Set("Content-Type", mw.FormDataContentType())
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		out := apiResp{status: resp.StatusCode, raw: raw, header: resp.Header}
		_ = json.Unmarshal(raw, &out.body)
		return out
	}

	pathQ := "path=" + filepath.ToSlash(dir)
	r := upload(pathQ, map[string]string{"u1.txt": "one", "../../evil.txt": "two"})
	mustOK(t, r, "upload")
	if len(r.body["uploaded"].([]any)) != 2 {
		t.Fatalf("uploaded=%s", string(r.raw))
	}
	if b, err := os.ReadFile(filepath.Join(dir, "u1.txt")); err != nil || string(b) != "one" {
		t.Fatalf("u1.txt not written: %v %q", err, string(b))
	}
	// 路径穿越文件名必须被清洗到目标目录内
	if _, err := os.Stat(filepath.Join(dir, "evil.txt")); err != nil {
		t.Fatalf("sanitized evil.txt missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(dir), "evil.txt")); err == nil {
		t.Fatalf("upload escaped target directory")
	}

	// 同名不覆盖 → 207 exists
	r = upload(pathQ, map[string]string{"u1.txt": "NEW"})
	if r.status != 207 {
		t.Fatalf("upload conflict: status=%d body=%s", r.status, string(r.raw))
	}
	failed := r.body["failed"].([]any)
	if len(failed) != 1 || failed[0].(map[string]any)["error"] != "exists" {
		t.Fatalf("conflict failed=%v", failed)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "u1.txt")); string(b) != "one" {
		t.Fatalf("u1.txt should be unchanged, got %q", string(b))
	}

	// overwrite=1 → 200
	r = upload(pathQ+"&overwrite=1", map[string]string{"u1.txt": "NEW"})
	mustOK(t, r, "upload overwrite")
	if b, _ := os.ReadFile(filepath.Join(dir, "u1.txt")); string(b) != "NEW" {
		t.Fatalf("overwrite failed, got %q", string(b))
	}
}

func TestAPIReadLimitsAndBinary(t *testing.T) {
	srv, dir, _ := newTestServer(t, func(c *Config) { c.MaxEditKB = 1 }) // 1 KiB 上限

	// 二进制
	bin := filepath.Join(dir, "bin.dat")
	if err := os.WriteFile(bin, []byte{0x01, 0x00, 0x02, 0xff}, 0o644); err != nil {
		t.Fatal(err)
	}
	r := doReq(t, "GET", srv.URL+"/api/read?path="+filepath.ToSlash(bin), nil)
	if r.status != 415 || r.body["error"] != "binary" {
		t.Fatalf("binary read: status=%d body=%s", r.status, string(r.raw))
	}

	// 超过上限（2 KiB）
	big := filepath.Join(dir, "big.txt")
	if err := os.WriteFile(big, bytes.Repeat([]byte("a"), 2048), 0o644); err != nil {
		t.Fatal(err)
	}
	r = doReq(t, "GET", srv.URL+"/api/read?path="+filepath.ToSlash(big), nil)
	if r.status != 413 || r.body["error"] != "too_large" {
		t.Fatalf("big read: status=%d body=%s", r.status, string(r.raw))
	}
	// 写入超过上限
	r = doReq(t, "POST", srv.URL+"/api/write", map[string]any{"path": filepath.Join(dir, "big2.txt"), "content": strings.Repeat("b", 3000)})
	if r.status != 413 || r.body["error"] != "too_large" {
		t.Fatalf("big write: status=%d body=%s", r.status, string(r.raw))
	}
	// 下载不受编辑上限限制
	r = doReq(t, "GET", srv.URL+"/api/download?path="+filepath.ToSlash(big), nil)
	if r.status != 200 || len(r.raw) != 2048 {
		t.Fatalf("big download: status=%d len=%d", r.status, len(r.raw))
	}

	// 写入 base64
	dst := filepath.Join(dir, "b64.txt")
	r = doReq(t, "POST", srv.URL+"/api/write", map[string]any{"path": dst, "content": "aGVsbG8=", "encoding": "base64"})
	mustOK(t, r, "write base64")
	if b, _ := os.ReadFile(dst); string(b) != "hello" {
		t.Fatalf("base64 write got %q", string(b))
	}
}

func TestAPIProtectionAndReadonly(t *testing.T) {
	srv, _, _ := newTestServer(t, nil)

	// 受保护目录：即使通过接口提交也逐项拒绝（207 + forbidden）
	r := doReq(t, "POST", srv.URL+"/api/delete", map[string]any{"paths": []string{"/etc", "/"}})
	if r.status != 207 {
		t.Fatalf("delete protected: status=%d body=%s", r.status, string(r.raw))
	}
	for _, it := range r.body["results"].([]any) {
		m := it.(map[string]any)
		if m["ok"] == true || m["error"] != "forbidden" {
			t.Fatalf("protected delete should be forbidden: %v", m)
		}
	}
	// 系统虚拟文件系统禁止写入
	r = doReq(t, "POST", srv.URL+"/api/write", map[string]any{"path": "/proc/lbx-test", "content": "x"})
	if r.status != 403 || r.body["error"] != "forbidden" {
		t.Fatalf("write /proc: status=%d body=%s", r.status, string(r.raw))
	}

	// 只读模式：所有写操作 403
	srv2, dir2, _ := newTestServer(t, func(c *Config) { c.ReadOnly = true })
	r = doReq(t, "POST", srv2.URL+"/api/mkdir", map[string]any{"path": filepath.Join(dir2, "x")})
	if r.status != 403 || r.body["error"] != "forbidden" {
		t.Fatalf("readonly mkdir: status=%d body=%s", r.status, string(r.raw))
	}
	r = doReq(t, "POST", srv2.URL+"/api/write", map[string]any{"path": filepath.Join(dir2, "a.txt"), "content": "x"})
	if r.status != 403 || r.body["error"] != "forbidden" {
		t.Fatalf("readonly write: status=%d body=%s", r.status, string(r.raw))
	}
	// 只读模式仍可读
	r = doReq(t, "GET", srv2.URL+"/api/list?path="+filepath.ToSlash(dir2), nil)
	mustOK(t, r, "readonly list")
	if r.body["readonly"] != true {
		t.Fatalf("list readonly=%v", r.body["readonly"])
	}
}

// ---------- 搜索 ----------

func TestAPISearch(t *testing.T) {
	srv, dir, _ := newTestServer(t, nil)
	mustMk := func(rel string) {
		if err := os.MkdirAll(filepath.Join(dir, filepath.FromSlash(rel)), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write := func(rel, body string) {
		p := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mustMk("docs/deep")
	write("docs/deep/needle.txt", "N")
	write("docs/Readme.MD", "R")
	write("a_needle.log", "L")
	write(".hidden_needle", "H")

	d := filepath.ToSlash(dir)
	r := doReq(t, "GET", srv.URL+"/api/search?path="+d+"&q=needle", nil)
	mustOK(t, r, "search")
	if int(r.body["total"].(float64)) != 3 {
		t.Fatalf("search needle total=%v body=%s", r.body["total"], string(r.raw))
	}
	rels := []string{}
	for _, it := range r.body["entries"].([]any) {
		m := it.(map[string]any)
		rels = append(rels, m["rel"].(string))
	}
	joined := strings.Join(rels, ",")
	if !strings.Contains(joined, "docs/deep/needle.txt") || !strings.Contains(joined, ".hidden_needle") {
		t.Fatalf("search rels=%v", rels)
	}
	if r.body["truncated"] != false || r.body["timedOut"] != false || int(r.body["scanned"].(float64)) < 4 {
		t.Fatalf("search meta=%v", r.body)
	}

	// 大小写不敏感 + 通配符
	r = doReq(t, "GET", srv.URL+"/api/search?path="+d+"&q=NEEDLE", nil)
	if int(r.body["total"].(float64)) != 3 {
		t.Fatalf("case-insensitive total=%v", r.body["total"])
	}
	r = doReq(t, "GET", srv.URL+"/api/search?path="+d+"&q=*.md", nil)
	if int(r.body["total"].(float64)) != 1 {
		t.Fatalf("wildcard total=%v body=%s", r.body["total"], string(r.raw))
	}
	if e := r.body["entries"].([]any)[0].(map[string]any); e["name"] != "Readme.MD" || e["rel"] != "docs/Readme.MD" {
		t.Fatalf("wildcard entry=%v", e)
	}

	// 隐藏过滤
	r = doReq(t, "GET", srv.URL+"/api/search?path="+d+"&q=needle&show_hidden=0", nil)
	if int(r.body["total"].(float64)) != 2 {
		t.Fatalf("show_hidden=0 total=%v", r.body["total"])
	}

	// 结果截断
	r = doReq(t, "GET", srv.URL+"/api/search?path="+d+"&q=needle&limit=1", nil)
	if len(r.body["entries"].([]any)) != 1 || r.body["truncated"] != true {
		t.Fatalf("limit=1 entries=%v truncated=%v", r.body["entries"], r.body["truncated"])
	}

	// 错误分支
	r = doReq(t, "GET", srv.URL+"/api/search?path="+d, nil)
	if r.status != 400 || r.body["error"] != "bad_request" {
		t.Fatalf("empty q: status=%d body=%s", r.status, string(r.raw))
	}
	r = doReq(t, "GET", srv.URL+"/api/search?path="+d+"&q="+strings.Repeat("x", 200), nil)
	if r.status != 400 {
		t.Fatalf("long q: status=%d", r.status)
	}
	r = doReq(t, "GET", srv.URL+"/api/search?path="+d+"/nope&q=a", nil)
	if r.status != 404 || r.body["error"] != "not_found" {
		t.Fatalf("missing root: status=%d body=%s", r.status, string(r.raw))
	}
	r = doReq(t, "GET", srv.URL+"/api/search?path="+d+"/a_needle.log&q=a", nil)
	if r.status != 400 || r.body["error"] != "not_dir" {
		t.Fatalf("file root: status=%d body=%s", r.status, string(r.raw))
	}
}

// ---------- 压缩 / 批量下载 / 解压 ----------

func zipNames(t *testing.T, raw []byte) map[string][]byte {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		t.Fatalf("open zip: %v", err)
	}
	out := map[string][]byte{}
	for _, f := range zr.File {
		if strings.HasSuffix(f.Name, "/") {
			out[f.Name] = nil
			continue
		}
		rc, err := f.Open()
		if err != nil {
			t.Fatalf("open zip entry %s: %v", f.Name, err)
		}
		b, _ := io.ReadAll(rc)
		_ = rc.Close()
		out[f.Name] = b
	}
	return out
}

func TestAPIArchiveExtract(t *testing.T) {
	srv, dir, _ := newTestServer(t, nil)
	d := filepath.ToSlash(dir)

	if err := os.MkdirAll(filepath.Join(dir, "work", "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "work", "empty"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "work", "one.txt"), []byte("one"), 0o644); err != nil {
		t.Fatal(err)
	}
	binData := []byte{0x00, 0x01, 0x02, 0xff, 0xfe}
	if err := os.WriteFile(filepath.Join(dir, "work", "sub", "two.bin"), binData, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "rootfile.txt"), []byte("root"), 0o644); err != nil {
		t.Fatal(err)
	}
	work := d + "/work"

	// 压缩目录为 zip
	outZip := d + "/out.zip"
	r := doReq(t, "POST", srv.URL+"/api/archive", map[string]any{"paths": []string{work}, "dest": outZip})
	mustOK(t, r, "archive zip")
	if r.body["path"] != outZip || r.body["format"] != "zip" || int(r.body["files"].(float64)) != 2 {
		t.Fatalf("archive resp=%s", string(r.raw))
	}
	raw, err := os.ReadFile(filepath.Join(dir, "out.zip"))
	if err != nil {
		t.Fatal(err)
	}
	zm := zipNames(t, raw)
	for _, want := range []string{"work/", "work/one.txt", "work/sub/", "work/sub/two.bin", "work/empty/"} {
		if _, ok := zm[want]; !ok {
			t.Fatalf("zip missing %q, have %v", want, zm)
		}
	}
	if string(zm["work/one.txt"]) != "one" || !bytes.Equal(zm["work/sub/two.bin"], binData) {
		t.Fatalf("zip content mismatch")
	}

	// 目标已存在 → 409；overwrite 覆盖
	r = doReq(t, "POST", srv.URL+"/api/archive", map[string]any{"paths": []string{work}, "dest": outZip})
	if r.status != 409 || r.body["error"] != "exists" {
		t.Fatalf("archive exists: status=%d body=%s", r.status, string(r.raw))
	}
	r = doReq(t, "POST", srv.URL+"/api/archive", map[string]any{"paths": []string{work}, "dest": outZip, "overwrite": true})
	mustOK(t, r, "archive overwrite")

	// 压缩到被选目录内部：压缩包自身不能被打进去
	selfZip := work + "/self.zip"
	r = doReq(t, "POST", srv.URL+"/api/archive", map[string]any{"paths": []string{work}, "dest": selfZip})
	mustOK(t, r, "archive into self dir")
	selfRaw, _ := os.ReadFile(filepath.Join(dir, "work", "self.zip"))
	for n := range zipNames(t, selfRaw) {
		if strings.Contains(n, "self.zip") || strings.Contains(n, ".lbx-arc-") {
			t.Fatalf("archive included itself or temp: %s", n)
		}
	}
	_ = os.Remove(filepath.Join(dir, "work", "self.zip"))

	// tar.gz 多选打包
	tgz := d + "/multi.tar.gz"
	r = doReq(t, "POST", srv.URL+"/api/archive", map[string]any{"paths": []string{work, d + "/rootfile.txt"}, "dest": tgz, "format": "tar.gz"})
	mustOK(t, r, "archive tar.gz")
	if r.body["format"] != "tar.gz" || int(r.body["files"].(float64)) != 3 {
		t.Fatalf("tar.gz resp=%s", string(r.raw))
	}
	tf, _ := os.Open(filepath.Join(dir, "multi.tar.gz"))
	gz, err := gzip.NewReader(tf)
	if err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(gz)
	tarNames := map[string]bool{}
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		tarNames[h.Name] = true
	}
	_ = gz.Close()
	_ = tf.Close()
	if !tarNames["rootfile.txt"] || !tarNames["work/one.txt"] || !tarNames["work/sub/two.bin"] {
		t.Fatalf("tar names=%v", tarNames)
	}

	// 非法格式 / 保护路径 / 不存在路径
	r = doReq(t, "POST", srv.URL+"/api/archive", map[string]any{"paths": []string{work}, "dest": d + "/x.rar", "format": "rar"})
	if r.status != 400 || r.body["error"] != "bad_format" {
		t.Fatalf("bad format: status=%d body=%s", r.status, string(r.raw))
	}
	r = doReq(t, "POST", srv.URL+"/api/archive", map[string]any{"paths": []string{work}, "dest": "/proc/lbx.zip"})
	if r.status != 403 || r.body["error"] != "forbidden" {
		t.Fatalf("protected dest: status=%d body=%s", r.status, string(r.raw))
	}
	r = doReq(t, "POST", srv.URL+"/api/archive", map[string]any{"paths": []string{d + "/missing"}, "dest": d + "/m.zip"})
	if r.status != 404 || r.body["error"] != "not_found" {
		t.Fatalf("missing source: status=%d body=%s", r.status, string(r.raw))
	}
	r = doReq(t, "POST", srv.URL+"/api/archive", map[string]any{"paths": []string{"/proc"}, "dest": d + "/p.zip"})
	if r.status != 403 || r.body["error"] != "forbidden" {
		t.Fatalf("virtual source: status=%d body=%s", r.status, string(r.raw))
	}

	// 打包下载（zip 流）
	r = doReq(t, "POST", srv.URL+"/api/download-archive", map[string]any{"paths": []string{work}})
	if r.status != 200 {
		t.Fatalf("download-archive status=%d body=%s", r.status, string(r.raw))
	}
	if cd := r.header.Get("Content-Disposition"); !strings.Contains(cd, "attachment") || !strings.Contains(cd, "work.zip") {
		t.Fatalf("download-archive Content-Disposition=%q", cd)
	}
	dl := zipNames(t, r.raw)
	if string(dl["work/one.txt"]) != "one" || !bytes.Equal(dl["work/sub/two.bin"], binData) {
		t.Fatalf("download-archive content mismatch: %v", dl)
	}
	r = doReq(t, "POST", srv.URL+"/api/download-archive", map[string]any{"paths": []string{d + "/rootfile.txt"}})
	if r.status != 200 || !strings.Contains(r.header.Get("Content-Disposition"), "rootfile.txt.zip") {
		t.Fatalf("download single: status=%d cd=%q", r.status, r.header.Get("Content-Disposition"))
	}
	r = doReq(t, "POST", srv.URL+"/api/download-archive", map[string]any{"paths": []string{"/proc"}})
	if r.status != 403 || r.body["error"] != "forbidden" {
		t.Fatalf("download virtual: status=%d body=%s", r.status, string(r.raw))
	}

	// 解压 zip 到默认目录 out
	r = doReq(t, "POST", srv.URL+"/api/extract", map[string]any{"path": outZip})
	mustOK(t, r, "extract zip")
	if r.body["dest"] != d+"/out" || int(r.body["files"].(float64)) != 2 || int(r.body["skipped"].(float64)) != 0 {
		t.Fatalf("extract resp=%s", string(r.raw))
	}
	if b, err := os.ReadFile(filepath.Join(dir, "out", "work", "one.txt")); err != nil || string(b) != "one" {
		t.Fatalf("extracted one.txt: %v %q", err, string(b))
	}
	if b, err := os.ReadFile(filepath.Join(dir, "out", "work", "sub", "two.bin")); err != nil || !bytes.Equal(b, binData) {
		t.Fatalf("extracted two.bin: %v", err)
	}
	if fi, err := os.Stat(filepath.Join(dir, "out", "work", "empty")); err != nil || !fi.IsDir() {
		t.Fatalf("extracted empty dir missing: %v", err)
	}
	// 再次解压：目标已存在且非空 → 409；overwrite 合并
	r = doReq(t, "POST", srv.URL+"/api/extract", map[string]any{"path": outZip})
	if r.status != 409 || r.body["error"] != "exists" {
		t.Fatalf("extract exists: status=%d body=%s", r.status, string(r.raw))
	}
	r = doReq(t, "POST", srv.URL+"/api/extract", map[string]any{"path": outZip, "overwrite": true})
	mustOK(t, r, "extract overwrite")

	// 解压 tar.gz 到默认目录 multi
	r = doReq(t, "POST", srv.URL+"/api/extract", map[string]any{"path": tgz})
	mustOK(t, r, "extract tar.gz")
	if r.body["format"] != "tar.gz" || r.body["dest"] != d+"/multi" {
		t.Fatalf("extract tar.gz resp=%s", string(r.raw))
	}
	if b, err := os.ReadFile(filepath.Join(dir, "multi", "rootfile.txt")); err != nil || string(b) != "root" {
		t.Fatalf("extracted rootfile: %v %q", err, string(b))
	}

	// 恶意 zip：路径穿越条目被跳过，其余正常解出
	var zbuf bytes.Buffer
	zw := zip.NewWriter(&zbuf)
	for name, body := range map[string]string{"../evil.txt": "EVIL", "/abs.txt": "ABS", "safe/ok.txt": "OK"} {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte(body))
	}
	_ = zw.Close()
	evilZip := filepath.Join(dir, "evil.zip")
	if err := os.WriteFile(evilZip, zbuf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	r = doReq(t, "POST", srv.URL+"/api/extract", map[string]any{"path": filepath.ToSlash(evilZip)})
	mustOK(t, r, "extract malicious zip")
	if int(r.body["skipped"].(float64)) != 2 || int(r.body["files"].(float64)) != 1 {
		t.Fatalf("malicious zip resp=%s", string(r.raw))
	}
	if _, err := os.Stat(filepath.Join(dir, "evil.txt")); err == nil {
		t.Fatalf("zip-slip escaped: evil.txt created")
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(dir), "evil.txt")); err == nil {
		t.Fatalf("zip-slip escaped to parent")
	}
	if b, err := os.ReadFile(filepath.Join(dir, "evil", "safe", "ok.txt")); err != nil || string(b) != "OK" {
		t.Fatalf("safe entry missing: %v", err)
	}

	// 非压缩包 → 415；只读模式 → 403；保护目标 → 403
	bad := filepath.Join(dir, "notzip.zip")
	_ = os.WriteFile(bad, []byte("plain text, not an archive"), 0o644)
	r = doReq(t, "POST", srv.URL+"/api/extract", map[string]any{"path": filepath.ToSlash(bad)})
	if r.status != 415 || r.body["error"] != "unsupported" {
		t.Fatalf("bad archive: status=%d body=%s", r.status, string(r.raw))
	}
	r = doReq(t, "POST", srv.URL+"/api/extract", map[string]any{"path": outZip, "dest": "/proc/lbx-out"})
	if r.status != 403 || r.body["error"] != "forbidden" {
		t.Fatalf("protected extract dest: status=%d body=%s", r.status, string(r.raw))
	}

	srv2, dir2, _ := newTestServer(t, func(c *Config) { c.ReadOnly = true })
	r = doReq(t, "POST", srv2.URL+"/api/archive", map[string]any{"paths": []string{filepath.ToSlash(filepath.Join(dir2, "a.txt"))}, "dest": filepath.ToSlash(filepath.Join(dir2, "a.zip"))})
	if r.status != 403 || r.body["error"] != "forbidden" {
		t.Fatalf("readonly archive: status=%d body=%s", r.status, string(r.raw))
	}
}

// ---------- chmod ----------

func TestParseModeValue(t *testing.T) {
	okCases := map[string]uint32{
		`"644"`:  0o644,
		`"0644"`: 0o644,
		`"755"`:  0o755,
		`"0755"`: 0o755,
		`"4755"`: 0o4755,
		`"1777"`: 0o1777,
		`"600"`:  0o600,
		`644`:    0o644,
		`755`:    0o755,
		`"0"`:    0,
	}
	for raw, want := range okCases {
		got, ok := parseModeValue(json.RawMessage(raw))
		if !ok || got != want {
			t.Errorf("parseModeValue(%s)=(%o,%v), want %o", raw, got, ok, want)
		}
	}
	for _, raw := range []string{``, `null`, `""`, `"999"`, `"78"`, `"abc"`, `"07777"`, `"12345"`, `"-1"`, `true`, `"0x1ff"`} {
		if got, ok := parseModeValue(json.RawMessage(raw)); ok {
			t.Errorf("parseModeValue(%s) should fail, got %o", raw, got)
		}
	}
}

func TestModeOctalAndFileModeRoundTrip(t *testing.T) {
	for _, v := range []uint32{0o644, 0o755, 0o600, 0o4755, 0o2750, 0o1777} {
		fm := unixToFileMode(v)
		if got := modeOctal(fm); got != fmt.Sprintf("%04o", v) {
			t.Errorf("round trip %04o -> %s", v, got)
		}
	}
	if got := modeOctal(os.ModeDir | 0o755); got != "0755" {
		t.Errorf("dir octal=%s", got)
	}
}

func TestAPIChmod(t *testing.T) {
	srv, dir, _ := newTestServer(t, nil)
	d := filepath.ToSlash(dir)
	target := filepath.Join(dir, "perm.txt")
	if err := os.WriteFile(target, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	// 建一个子目录与符号链接（无权限时跳过符号链接断言）
	sub := filepath.Join(dir, "sub")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	linkPath := filepath.Join(dir, "link.txt")
	_ = os.Symlink("perm.txt", linkPath)

	// list 返回 modeNum
	r := doReq(t, "GET", srv.URL+"/api/list?path="+d, nil)
	mustOK(t, r, "list before chmod")
	var permEntry map[string]any
	for _, it := range r.body["entries"].([]any) {
		m := it.(map[string]any)
		if m["name"] == "perm.txt" {
			permEntry = m
		}
	}
	if permEntry == nil || permEntry["modeNum"] == nil || len(permEntry["modeNum"].(string)) != 4 {
		t.Fatalf("list modeNum missing: %v", permEntry)
	}

	// 字符串八进制（Windows 仅支持只读位，权限位断言仅在非 Windows 执行）
	r = doReq(t, "POST", srv.URL+"/api/chmod", map[string]any{"path": d + "/perm.txt", "mode": "600"})
	mustOK(t, r, "chmod 600")
	if runtime.GOOS != "windows" {
		if r.body["octal"] != "0600" || r.body["mode"] != "-rw-------" {
			t.Fatalf("chmod 600 resp body=%s", string(r.raw))
		}
		if fi, err := os.Stat(target); err != nil || fi.Mode().Perm() != 0o600 {
			t.Fatalf("os.Stat perm=%v err=%v", fi.Mode().Perm(), err)
		}
	} else if oct, _ := r.body["octal"].(string); len(oct) != 4 {
		t.Fatalf("chmod octal=%v", r.body["octal"])
	}
	// 数字形式 + 4 位带前导零
	r = doReq(t, "POST", srv.URL+"/api/chmod", map[string]any{"path": d + "/perm.txt", "mode": 644})
	mustOK(t, r, "chmod numeric 644")
	if runtime.GOOS != "windows" && r.body["octal"] != "0644" {
		t.Fatalf("chmod numeric octal=%v", r.body["octal"])
	}
	r = doReq(t, "POST", srv.URL+"/api/chmod", map[string]any{"path": d + "/perm.txt", "mode": "0755"})
	mustOK(t, r, "chmod 0755")

	// 目录改权限
	r = doReq(t, "POST", srv.URL+"/api/chmod", map[string]any{"path": d + "/sub", "mode": "700"})
	mustOK(t, r, "chmod dir")
	if runtime.GOOS != "windows" && r.body["octal"] != "0700" {
		t.Fatalf("chmod dir octal=%v", r.body["octal"])
	}

	// 错误分支
	r = doReq(t, "POST", srv.URL+"/api/chmod", map[string]any{"path": d + "/perm.txt", "mode": "999"})
	if r.status != 400 || r.body["error"] != "bad_mode" {
		t.Fatalf("bad mode: status=%d body=%s", r.status, string(r.raw))
	}
	r = doReq(t, "POST", srv.URL+"/api/chmod", map[string]any{"path": "", "mode": "644"})
	if r.status != 400 || r.body["error"] != "bad_path" {
		t.Fatalf("empty path: status=%d body=%s", r.status, string(r.raw))
	}
	r = doReq(t, "POST", srv.URL+"/api/chmod", map[string]any{"path": d + "/missing.txt", "mode": "644"})
	if r.status != 404 || r.body["error"] != "not_found" {
		t.Fatalf("missing: status=%d body=%s", r.status, string(r.raw))
	}
	for _, p := range []string{"/etc", "/proc", "/tmp", "/"} {
		r = doReq(t, "POST", srv.URL+"/api/chmod", map[string]any{"path": p, "mode": "777"})
		if r.status != 403 || r.body["error"] != "forbidden" {
			t.Fatalf("protected %s: status=%d body=%s", p, r.status, string(r.raw))
		}
	}
	if fi, err := os.Lstat(linkPath); err == nil && fi.Mode()&os.ModeSymlink != 0 {
		r = doReq(t, "POST", srv.URL+"/api/chmod", map[string]any{"path": d + "/link.txt", "mode": "777"})
		if r.status != 400 || r.body["error"] != "unsupported" {
			t.Fatalf("symlink chmod: status=%d body=%s", r.status, string(r.raw))
		}
	}

	// 只读模式
	srv2, dir2, _ := newTestServer(t, func(c *Config) { c.ReadOnly = true })
	f2 := filepath.Join(dir2, "ro.txt")
	_ = os.WriteFile(f2, []byte("x"), 0o644)
	r = doReq(t, "POST", srv2.URL+"/api/chmod", map[string]any{"path": filepath.ToSlash(f2), "mode": "600"})
	if r.status != 403 || r.body["error"] != "forbidden" {
		t.Fatalf("readonly chmod: status=%d body=%s", r.status, string(r.raw))
	}
}

// ---------- 图片预览 ----------

func TestAPIPreview(t *testing.T) {
	srv, dir, _ := newTestServer(t, nil)
	d := filepath.ToSlash(dir)
	pngData, err := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg==")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "img.png"), pngData, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "pic.svg"), []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="10" height="10"></svg>`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "note.txt"), []byte("text"), 0o644); err != nil {
		t.Fatal(err)
	}

	r := doReq(t, "GET", srv.URL+"/api/preview?path="+d+"/img.png", nil)
	if r.status != 200 || !bytes.Equal(r.raw, pngData) {
		t.Fatalf("preview png: status=%d len=%d", r.status, len(r.raw))
	}
	if ct := r.header.Get("Content-Type"); ct != "image/png" {
		t.Fatalf("png content-type=%q", ct)
	}
	if cd := r.header.Get("Content-Disposition"); !strings.HasPrefix(cd, "inline") {
		t.Fatalf("png content-disposition=%q", cd)
	}
	if r.header.Get("X-Content-Type-Options") != "nosniff" || !strings.Contains(r.header.Get("Content-Security-Policy"), "default-src 'none'") {
		t.Fatalf("png security headers=%v", r.header)
	}
	if r.header.Get("Cache-Control") != "no-store" {
		t.Fatalf("png cache-control=%q", r.header.Get("Cache-Control"))
	}

	r = doReq(t, "GET", srv.URL+"/api/preview?path="+d+"/pic.svg", nil)
	if r.status != 200 || r.header.Get("Content-Type") != "image/svg+xml" || !strings.Contains(string(r.raw), "<svg") {
		t.Fatalf("preview svg: status=%d ct=%q", r.status, r.header.Get("Content-Type"))
	}

	// 大小写扩展名
	if err := os.WriteFile(filepath.Join(dir, "UPPER.PNG"), pngData, 0o644); err != nil {
		t.Fatal(err)
	}
	r = doReq(t, "GET", srv.URL+"/api/preview?path="+d+"/UPPER.PNG", nil)
	if r.status != 200 || r.header.Get("Content-Type") != "image/png" {
		t.Fatalf("preview UPPER.PNG: status=%d ct=%q", r.status, r.header.Get("Content-Type"))
	}

	// 错误分支
	r = doReq(t, "GET", srv.URL+"/api/preview?path="+d+"/note.txt", nil)
	if r.status != 415 || r.body["error"] != "unsupported" {
		t.Fatalf("preview txt: status=%d body=%s", r.status, string(r.raw))
	}
	r = doReq(t, "GET", srv.URL+"/api/preview?path="+d, nil)
	if r.status != 400 || r.body["error"] != "is_dir" {
		t.Fatalf("preview dir: status=%d body=%s", r.status, string(r.raw))
	}
	r = doReq(t, "GET", srv.URL+"/api/preview?path="+d+"/missing.png", nil)
	if r.status != 404 || r.body["error"] != "not_found" {
		t.Fatalf("preview missing: status=%d body=%s", r.status, string(r.raw))
	}
	r = doReq(t, "GET", srv.URL+"/api/preview", nil)
	if r.status != 400 || r.body["error"] != "bad_path" {
		t.Fatalf("preview no path: status=%d body=%s", r.status, string(r.raw))
	}

	// 超过 64 MiB 上限 → 413（稀疏文件，不占磁盘）
	big := filepath.Join(dir, "big.png")
	f, err := os.Create(big)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(maxPreviewBytes + 1); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	_ = f.Close()
	r = doReq(t, "GET", srv.URL+"/api/preview?path="+d+"/big.png", nil)
	if r.status != 413 || r.body["error"] != "too_large" {
		t.Fatalf("preview big: status=%d body=%s", r.status, string(r.raw))
	}
	if int64(r.body["limit"].(float64)) != maxPreviewBytes {
		t.Fatalf("preview big limit=%v", r.body["limit"])
	}
}

// ---------- 7z / RAR 解压 ----------

func copyFixture(t *testing.T, dir, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatalf("read fixture %s: %v", name, err)
	}
	dst := filepath.Join(dir, name)
	if err := os.WriteFile(dst, b, 0o644); err != nil {
		t.Fatal(err)
	}
	return filepath.ToSlash(dst)
}

func TestArchiveStemExtra(t *testing.T) {
	cases := map[string]string{
		"a.7z":     "a",
		"a.rar":    "a",
		"a.tar.gz": "a",
		"a.zip":    "a",
		"noext":    "noext.extracted",
		"a.RAR":    "a",
		"DIR/x.7Z": "DIR/x",
	}
	for base, want := range cases {
		if got := archiveStem(base); got != want {
			t.Errorf("archiveStem(%q)=%q, want %q", base, got, want)
		}
	}
}

func TestAPIExtract7zRar(t *testing.T) {
	srv, dir, _ := newTestServer(t, nil)
	d := filepath.ToSlash(dir)
	readFile := func(rel string) string {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		return string(b)
	}

	// 7z
	p7 := copyFixture(t, dir, "sample.7z")
	r := doReq(t, "POST", srv.URL+"/api/extract", map[string]any{"path": p7})
	mustOK(t, r, "extract 7z")
	if r.body["format"] != "7z" || int(r.body["files"].(float64)) != 2 || r.body["dest"] != d+"/sample" {
		t.Fatalf("extract 7z resp=%s", string(r.raw))
	}
	if readFile("sample/pack/a.txt") != "AAA" || readFile("sample/pack/sub/b.txt") != "BBB" {
		t.Fatalf("7z content mismatch")
	}
	// 重复解压 → 409
	r = doReq(t, "POST", srv.URL+"/api/extract", map[string]any{"path": p7})
	if r.status != 409 || r.body["error"] != "exists" {
		t.Fatalf("extract 7z exists: status=%d body=%s", r.status, string(r.raw))
	}

	// RAR4 / RAR5
	for _, tc := range []struct{ file, dest string }{{"rar4.rar", "rar4"}, {"rar5.rar", "rar5"}} {
		p := copyFixture(t, dir, tc.file)
		r = doReq(t, "POST", srv.URL+"/api/extract", map[string]any{"path": p})
		mustOK(t, r, "extract "+tc.file)
		if r.body["format"] != "rar" || int(r.body["files"].(float64)) != 2 || r.body["dest"] != d+"/"+tc.dest {
			t.Fatalf("extract %s resp=%s", tc.file, string(r.raw))
		}
		if readFile(tc.dest+"/pack/a.txt") != "AAA" || readFile(tc.dest+"/pack/sub/b.txt") != "BBB" {
			t.Fatalf("%s content mismatch", tc.file)
		}
		if fi, err := os.Stat(filepath.Join(dir, tc.dest, "pack", "empty")); err != nil || !fi.IsDir() {
			t.Fatalf("%s empty dir missing: %v", tc.file, err)
		}
	}

	// 加密压缩包 → 415 encrypted
	for _, name := range []string{"enc-data.7z", "enc-header.7z", "rar4-enc.rar", "rar5-enc.rar"} {
		p := copyFixture(t, dir, name)
		r = doReq(t, "POST", srv.URL+"/api/extract", map[string]any{"path": p, "dest": d + "/out-" + strings.TrimSuffix(name, filepath.Ext(name))})
		if r.status != 415 || r.body["error"] != "encrypted" {
			t.Fatalf("encrypted %s: status=%d body=%s", name, r.status, string(r.raw))
		}
	}

	// 损坏的 7z / RAR → 415 bad_archive
	corrupt7z := filepath.Join(dir, "corrupt.7z")
	if err := os.WriteFile(corrupt7z, append([]byte{0x37, 0x7A, 0xBC, 0xAF, 0x27, 0x1C}, []byte("not a real 7z archive")...), 0o644); err != nil {
		t.Fatal(err)
	}
	r = doReq(t, "POST", srv.URL+"/api/extract", map[string]any{"path": filepath.ToSlash(corrupt7z)})
	if r.status != 415 || r.body["error"] != "bad_archive" {
		t.Fatalf("corrupt 7z: status=%d body=%s", r.status, string(r.raw))
	}
	corruptRar := filepath.Join(dir, "corrupt.rar")
	if err := os.WriteFile(corruptRar, append([]byte("Rar!\x1a\x07\x00"), []byte("not a real rar archive")...), 0o644); err != nil {
		t.Fatal(err)
	}
	r = doReq(t, "POST", srv.URL+"/api/extract", map[string]any{"path": filepath.ToSlash(corruptRar)})
	if r.status != 415 || r.body["error"] != "bad_archive" {
		t.Fatalf("corrupt rar: status=%d body=%s", r.status, string(r.raw))
	}

	// 只读模式禁止解压
	srv2, dir2, _ := newTestServer(t, func(c *Config) { c.ReadOnly = true })
	p := copyFixture(t, dir2, "sample.7z")
	r = doReq(t, "POST", srv2.URL+"/api/extract", map[string]any{"path": p})
	if r.status != 403 || r.body["error"] != "forbidden" {
		t.Fatalf("readonly extract 7z: status=%d body=%s", r.status, string(r.raw))
	}
}
