package subsys

import (
	"encoding/json"
	"fmt"
	"runtime"
	"sort"
	"strings"
	"sync"
)

// 由 tools/gen_catalog.py 从原版 catalog.sh 生成的镜像目录数据（含 arm64 / amd64 两种架构）。
type CatalogData struct {
	Archs map[string]*ArchCatalog `json:"archs"`
}

// ArchCatalog 是一种宿主架构下可用的发行版目录与镜像元数据。
type ArchCatalog struct {
	Arch       string            `json:"arch"`       // 与原版 LBX_ARCH 一致：arm64 / amd64
	Raw        string            `json:"raw"`        // uname -m：aarch64 / x86_64
	ArchLabel  string            `json:"archLabel"`  // 界面展示名
	DefaultOS  string            `json:"defaultOs"`  // 默认发行版
	DefaultVer string            `json:"defaultVer"` // 默认版本
	Systems    []Distro          `json:"systems"`
	Images     map[string]*Image `json:"images"` // key: "<os>/<ver>"
}

// Distro 是目录中的一个发行版（含展示信息与版本列表）。
type Distro struct {
	ID       string          `json:"id"`
	Name     string          `json:"name"`
	Tagline  string          `json:"tagline"`
	Desc     string          `json:"desc"`
	Color    string          `json:"color"`
	Color2   string          `json:"color2"`
	Family   string          `json:"family"`
	Tags     []string        `json:"tags"`
	Versions []DistroVersion `json:"versions"`
}

// DistroVersion 是发行版下的一个可选版本（展示用）。
type DistroVersion struct {
	Ver         string `json:"ver"`
	Label       string `json:"label"`
	Codename    string `json:"codename"`
	SizeMB      string `json:"size_mb"`
	InstalledMB string `json:"installed_mb"`
	LTS         bool   `json:"lts"`
	Recommended bool   `json:"recommended"`
	Note        string `json:"note"`
}

// Image 是某个 (arch, os, ver) 对应的真实镜像下载与解压元数据。
type Image struct {
	OS          string `json:"os"`
	Ver         string `json:"ver"`
	Family      string `json:"family"`
	Branch      string `json:"branch"`
	Label       string `json:"label"`
	Pretty      string `json:"pretty"`
	File        string `json:"file"`
	Mirrors     string `json:"mirrors"` // 空格分隔的镜像目录（LXC 为目录地址，其余为文件所在目录）
	SHA         string `json:"sha"`     // 固定镜像的 SHA256；LXC 镜像为空（运行时从 SHA256SUMS 解析）
	Size        int64  `json:"size"`
	InstalledMB int    `json:"installedMb"`
	Fmt         string `json:"fmt"` // tar.gz / tar.xz / tar / oci / docker
	LXC         bool   `json:"lxc"`
	Tag         string `json:"tag"`  // 架构标签：aarch64 / x86_64
	Arch        string `json:"arch"` // arm64 / amd64
	Repo        string `json:"repo"` // openEuler 仓库根
}

// MirrorList 返回镜像目录候选（去空白、去重保序）。
func (im *Image) MirrorList() []string {
	seen := map[string]bool{}
	var out []string
	for _, m := range strings.Fields(im.Mirrors) {
		m = strings.TrimRight(strings.TrimSpace(m), "/")
		if m == "" || seen[m] {
			continue
		}
		seen[m] = true
		out = append(out, m)
	}
	return out
}

var (
	catalogOnce sync.Once
	catalogVal  *CatalogData
	catalogErr  error
)

func loadCatalog() (*CatalogData, error) {
	catalogOnce.Do(func() {
		var d CatalogData
		if err := json.Unmarshal([]byte(catalogDataJSON), &d); err != nil {
			catalogErr = fmt.Errorf("解析内置镜像目录失败: %w", err)
			return
		}
		catalogVal = &d
	})
	return catalogVal, catalogErr
}

// archKeyFor 把 Go 架构名映射到目录键；不支持的架构返回空串。
func archKeyFor(goarch string) string {
	switch goarch {
	case "arm64":
		return "arm64"
	case "amd64":
		return "amd64"
	case "arm":
		return "armv7"
	case "386":
		return "386"
	}
	return ""
}

// catalogFor 返回指定宿主架构的目录（只读）。
func catalogFor(goarch string) (*ArchCatalog, error) {
	all, err := loadCatalog()
	if err != nil {
		return nil, err
	}
	key := archKeyFor(goarch)
	if key == "" {
		return nil, fmt.Errorf("暂不支持当前宿主架构 %s（支持 aarch64 / x86_64）", goarch)
	}
	ac := all.Archs[key]
	if ac == nil {
		return nil, fmt.Errorf("暂不支持当前宿主架构 %s（仅内置 aarch64 / x86_64 镜像目录）", goarch)
	}
	return ac, nil
}

func currentCatalog() (*ArchCatalog, error) { return catalogFor(runtime.GOARCH) }

// Image 按 os/ver 查询镜像元数据。
func (a *ArchCatalog) Image(osID, ver string) *Image {
	if a == nil {
		return nil
	}
	return a.Images[osID+"/"+ver]
}

// Distro 按 id 查询发行版展示信息。
func (a *ArchCatalog) Distro(id string) *Distro {
	if a == nil {
		return nil
	}
	for i := range a.Systems {
		if a.Systems[i].ID == id {
			return &a.Systems[i]
		}
	}
	return nil
}

// VersionList 返回某发行版所有版本号（保序）。
func (d *Distro) VersionList() []string {
	out := make([]string, 0, len(d.Versions))
	for _, v := range d.Versions {
		out = append(out, v.Ver)
	}
	return out
}

// OSChoices 返回全部发行版 id（按目录顺序）。
func (a *ArchCatalog) OSChoices() []string {
	out := make([]string, 0, len(a.Systems))
	for _, s := range a.Systems {
		out = append(out, s.ID)
	}
	sort.SliceStable(out, func(i, j int) bool { return false }) // 保持目录顺序
	return out
}

// familyPackageManager 把发行版 family 归类为包管理器类型（与界面/安装流程一致）。
func familyPackageManager(family string) string {
	switch family {
	case "ubuntu", "debian":
		return "apt"
	case "alpine":
		return "alpine"
	case "fedora", "rocky", "openeuler", "anolis":
		return "dnf"
	case "opensuse":
		return "zypper"
	case "arch":
		return "pacman"
	case "void":
		return "xbps"
	case "gentoo":
		return "portage"
	}
	return family
}
