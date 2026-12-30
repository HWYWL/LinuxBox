package runtimeenv

import "strings"

// archPair 保存按 CPU 架构区分的值（键与 versions.conf 一致：aarch64 / x86_64）。
type archPair struct {
	Aarch64 string
	X86_64  string
}

// optionData 是一个可安装版本：版本号、体积预估、下载地址与 SHA256。
type optionData struct {
	Key    string // 界面版本键（python 313 / node 26 / java 25 / bun 14 …）
	Ver    string // 实际版本号
	Latest string // 状态接口用于比对的版本（Rust 为空 = 任何已装版本都算匹配）
	Tag    string // Python 独立构建的 release tag
	SizeMB int    // 占用 / 下载体积预估（MB）
	Vendor string // Java 发行商
	URL    archPair
	SHA    archPair
}

// componentData 由 catalog_data.go 生成。
type componentData struct {
	Name       string
	DefaultKey string
	Options    []optionData
}

// Component 是带界面元数据的运行时组件。
type Component struct {
	Name       string
	Title      string
	Desc       string
	Dir        string // 在安装基准目录下的子目录名
	Sel        bool   // 是否提供版本下拉框
	DefaultKey string
	Options    []optionData
}

type Catalog struct {
	comps  []*Component
	byName map[string]*Component
}

var catalogMeta = []struct {
	Name, Title, Desc, Dir string
	Sel                    bool
}{
	{"python", "Python", "CPython 独立构建 + pip，已配阿里源", "python", true},
	{"nodejs", "Node.js", "musl 原生构建 + npm，已配 npmmirror", "nodejs", true},
	{"go", "Go", "GOPATH 与编译缓存落盘，已配 goproxy.cn", "go", false},
	{"rust", "Rust", "rustup + musl 工具链，自包含链接器", "cargo", false},
	{"zig", "Zig", "自带 C 编译器，可替代 gcc", "zig", false},
	{"java", "Java", "musl 原生 OpenJDK，支持多 LTS 版本", "java", true},
	{"deno", "Deno", "官方 glibc 构建 + 内置兼容层（musl 系统可直接跑 TS / WebAPI）", "deno", true},
	{"bun", "Bun", "musl 原生构建，含 bun / bunx，全局缓存落盘", "bun", true},
	{"luajit", "LuaJIT", "2.1 分支 JIT（OpenWrt 官方构建），二进制内置，无需下载", "luajit", true},
	{"php", "PHP", "静态 CLI 构建，含 openssl / curl / mbstring / PDO 等常用扩展", "php", true},
}

// newCatalog 组装运行时清单（顺序即界面展示顺序）。
func newCatalog() *Catalog {
	data := make(map[string]componentData, len(catalogComponents))
	for _, cd := range catalogComponents {
		data[cd.Name] = cd
	}
	c := &Catalog{byName: make(map[string]*Component, len(catalogMeta))}
	for _, m := range catalogMeta {
		cd, ok := data[m.Name]
		if !ok {
			continue
		}
		comp := &Component{
			Name:       m.Name,
			Title:      m.Title,
			Desc:       m.Desc,
			Dir:        m.Dir,
			Sel:        m.Sel,
			DefaultKey: cd.DefaultKey,
			Options:    cd.Options,
		}
		if comp.DefaultKey == "" {
			comp.DefaultKey = catalogDefaults[m.Name]
		}
		c.comps = append(c.comps, comp)
		c.byName[comp.Name] = comp
	}
	// BusyBox 为本插件扩展组件（原版清单没有），追加在清单末尾。
	if bb := newBusyboxComponent(); bb != nil {
		c.comps = append(c.comps, bb)
		c.byName[bb.Name] = bb
	}
	return c
}

func (c *Catalog) List() []*Component { return c.comps }

func (c *Catalog) Get(name string) *Component { return c.byName[name] }

func (c *Catalog) Names() []string {
	out := make([]string, 0, len(c.comps))
	for _, comp := range c.comps {
		out = append(out, comp.Name)
	}
	return out
}

// Option 按版本键查找版本；不存在返回 nil。
func (c *Component) Option(key string) *optionData {
	for i := range c.Options {
		if c.Options[i].Key == key {
			return &c.Options[i]
		}
	}
	return nil
}

// Pick 把界面选择收敛为合法版本：空或非法时回退默认版本。
func (c *Component) Pick(sel string) *optionData {
	if sel != "" {
		if o := c.Option(sel); o != nil {
			return o
		}
	}
	if o := c.Option(c.DefaultKey); o != nil {
		return o
	}
	if len(c.Options) > 0 {
		return &c.Options[0]
	}
	return nil
}

// SHAFor 返回指定架构（aarch64 / x86_64）的校验值。
func (o *optionData) SHAFor(arch string) string {
	if arch == "x86_64" {
		return o.SHA.X86_64
	}
	return o.SHA.Aarch64
}

// URLFor 返回指定架构的显式下载地址（仅 Java 使用）。
func (o *optionData) URLFor(arch string) string {
	if arch == "x86_64" {
		return o.URL.X86_64
	}
	return o.URL.Aarch64
}

// DescFor 返回界面展示的描述（Java / PHP 随所选版本变化）。
func (c *Component) DescFor(o *optionData) string {
	if o == nil {
		return c.Desc
	}
	switch c.Name {
	case "java":
		vnd := o.Vendor
		if vnd == "" {
			vnd = "OpenJDK"
		}
		return vnd + " musl 构建（JDK " + o.Key + " LTS）"
	case "php":
		if o.Key == "86" {
			return "Alpine musl 构建 + 随包依赖库（上游暂无静态版）"
		}
	}
	return c.Desc
}

// DisplayFor 返回界面展示的版本标题（Java / LuaJIT 带前缀）。
func (c *Component) DisplayFor(o *optionData) string {
	if o == nil {
		return ""
	}
	switch c.Name {
	case "java":
		return "JDK " + o.Key + " LTS"
	case "luajit":
		return "v" + o.Ver
	}
	return o.Ver
}

// ComponentNames 校验请求里的组件列表并去重（保持清单顺序）；未知组件返回错误名。
func (c *Catalog) Normalize(names []string) ([]string, string) {
	want := make(map[string]bool, len(names))
	for _, n := range names {
		n = strings.TrimSpace(n)
		if n == "" {
			continue
		}
		if c.Get(n) == nil {
			return nil, n
		}
		want[n] = true
	}
	var out []string
	for _, comp := range c.comps {
		if want[comp.Name] {
			out = append(out, comp.Name)
		}
	}
	return out, ""
}
