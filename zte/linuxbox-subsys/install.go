package subsys

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// InstallRequest 是 POST /api/install 的请求体。
type InstallRequest struct {
	Sub       string `json:"sub"`       // 目标子系统 id，空 = 默认子系统 linuxbox
	OS        string `json:"os"`        // 发行版 id，如 alpine
	Ver       string `json:"ver"`       // 版本，如 3.22.8
	Reinstall bool   `json:"reinstall"` // 覆盖重装
	Password  string `json:"password"`  // 可选 root 密码（不设置 = 使用路由器管理员密码，即同步宿主 UID 0 账户哈希）
	Disk      string `json:"disk"`      // 目标磁盘 id（留空 = 自动选择 / 沿用当前）
}

type dlCandidate struct {
	URL   string
	SHA   string
	Label string
}

type installTask struct {
	e       *Engine
	job     *Job
	ctx     context.Context
	req     InstallRequest
	subID   string
	img     *Image
	cat     *ArchCatalog
	sub     *Sub
	disk    *Disk
	dataDir string

	rootfs     string
	newRootfs  string
	workDir    string
	archive    string
	oldDataDir string

	oldDiskMnt     string
	oldDiskManaged bool
	hadOldRootfs   bool
	diskChanged    bool
	mountedByUs    bool
	switched       bool
}

// StartInstall 校验参数并启动后台安装任务。
func (e *Engine) StartInstall(req InstallRequest) (string, error) {
	if e.catErr != nil || e.cat == nil {
		return "", fmt.Errorf("%w: 当前宿主架构的镜像目录不可用：%v", errBadRequest, e.catErr)
	}
	osID := strings.ToLower(strings.TrimSpace(req.OS))
	ver := strings.TrimSpace(req.Ver)
	if osID == "" || ver == "" {
		return "", badReq("缺少要安装的系统或版本")
	}
	img := e.cat.Image(osID, ver)
	if img == nil {
		return "", badReq("不支持的系统/版本：%s %s", osID, ver)
	}
	if pw := req.Password; pw != "" {
		if len(pw) < 4 {
			return "", badReq("root 密码至少 4 位")
		}
		if len(pw) > 64 {
			return "", badReq("root 密码最长 64 位")
		}
		if strings.ContainsAny(pw, ":\n\r") {
			return "", badReq("root 密码不能包含冒号或换行")
		}
	}
	subID := strings.TrimSpace(req.Sub)
	if subID == "" {
		subID = defaultSubID
	}
	sub, err := e.getSub(subID)
	if err != nil {
		return "", err
	}
	if d := strings.TrimSpace(req.Disk); d != "" && e.cfg.DataRoot == "" {
		disks := scanDisks(sub.DataDir)
		dk := diskByID(disks, d)
		if dk == nil {
			return "", badReq("找不到所选硬盘：%s（硬盘可能已拔出）", d)
		}
		if !dk.Selectable {
			return "", badReq("所选硬盘不可用：%s", dk.Reason)
		}
	}
	if os.Geteuid() != 0 {
		return "", errors.New("请以 root 权限运行模块（需要 mount / ip netns / chroot）")
	}
	if !ipFullOK() {
		return "", errors.New("需要 ip-full（当前 ip 不支持网络命名空间），请先安装 iproute2 / ip-full")
	}
	if !hasCmd("udhcpc") {
		return "", errors.New("缺少 udhcpc（busybox 应自带），无法为子系统获取独立 IP")
	}
	// 安装前先确认目标存储可用空间大于 1G，不足则直接拒绝并提示扩容（如插入 U 盘）。
	if availKB, ok := e.targetAvailKB(req, sub); ok {
		if err := checkMinStorage(availKB, true); err != nil {
			return "", err
		}
	}

	now := time.Now().Unix()
	j := &Job{
		JobState: JobState{
			ID: strconv.FormatInt(now, 10), OS: img.OS, Ver: img.Ver, Name: sub.Name,
			Running: true, Done: false, OK: false, Phase: "prepare", Percent: 0,
			Message: "准备安装 " + img.Pretty, StartedAt: now, UpdatedAt: now, PID: os.Getpid(),
		},
		logDir: e.store.dir,
		done:   make(chan struct{}),
	}
	e.jobMu.Lock()
	if e.job != nil && e.job.snapshot().Running {
		e.jobMu.Unlock()
		return "", fmt.Errorf("%w: 已有安装任务正在运行", errAlreadyRunning)
	}
	ctx, cancel := context.WithCancel(context.Background())
	j.cancel = cancel
	if err := os.MkdirAll(e.store.dir, 0o755); err != nil {
		cancel()
		e.jobMu.Unlock()
		return "", fmt.Errorf("无法创建状态目录：%v", err)
	}
	_ = os.WriteFile(filepath.Join(e.store.dir, "job.log"), []byte(""), 0o644)
	e.job = j
	e.jobMu.Unlock()
	j.persist(j.JobState)

	t := &installTask{e: e, job: j, ctx: ctx, req: req, subID: subID, img: img, cat: e.cat, sub: sub}
	go e.runInstallTask(t)

	msg := fmt.Sprintf("安装任务已启动：%s（%s %s）", sub.Name, img.Pretty, img.Ver)
	if req.Reinstall {
		msg += "，覆盖重装"
	}
	logf("install started: sub=%s os=%s ver=%s disk=%q", subID, img.OS, img.Ver, req.Disk)
	return msg, nil
}

func (e *Engine) runInstallTask(t *installTask) {
	j := t.job
	var runErr error
	func() {
		defer func() {
			if r := recover(); r != nil {
				logf("install panic: %v", r)
				runErr = fmt.Errorf("安装过程发生内部错误：%v", r)
			}
		}()
		runErr = t.run()
	}()
	if runErr != nil {
		t.cleanupHalf()
	}
	now := time.Now().Unix()
	j.mu.Lock()
	j.Running = false
	j.Done = true
	j.UpdatedAt = now
	phase, ok, msg := "done", true, "安装完成"
	if runErr == nil {
		if ip := e.store.leaseGet(t.subID, "IP"); ip != "" {
			msg = fmt.Sprintf("安装完成，SSH 登录：ssh root@%s", ip)
		}
	}
	if runErr != nil {
		ok = false
		if t.ctx.Err() != nil || errors.Is(runErr, context.Canceled) {
			phase, msg = "cancelled", "已取消安装"
		} else {
			phase, msg = "fail", runErr.Error()
		}
	}
	j.OK, j.Phase, j.Message = ok, phase, msg
	if ok {
		j.Percent = 100
	}
	st := j.JobState
	j.mu.Unlock()
	if runErr != nil {
		if phase == "cancelled" {
			j.writeLog("[已取消] 安装被中止")
			logf("install cancelled: sub=%s os=%s ver=%s", t.subID, t.img.OS, t.img.Ver)
		} else {
			j.writeLog("[错误] " + runErr.Error())
			logf("install failed: sub=%s os=%s ver=%s: %v", t.subID, t.img.OS, t.img.Ver, runErr)
		}
	}
	j.persist(st)
	j.finish()
	t.e.dropSizeCache(t.subID)
}

// cleanupHalf 清理失败/取消时留下的半成品（不触碰旧 rootfs）。
func (t *installTask) cleanupHalf() {
	if !t.switched && t.newRootfs != "" {
		_ = os.RemoveAll(t.newRootfs)
	}
	if t.workDir != "" {
		_ = os.RemoveAll(t.workDir)
	}
	if t.archive != "" {
		_ = os.Remove(t.archive)
		_ = os.Remove(t.archive + ".part")
	}
	if t.mountedByUs && !t.switched && t.disk != nil && t.disk.Mount != "" && t.disk.Mount != "/" {
		inUse := false
		for _, s := range t.e.subsSnapshot() {
			if samePathPrefix(t.disk.Mount, s.DataDir) {
				inUse = true
				break
			}
		}
		if !inUse && umountPath(t.disk.Mount) {
			_ = os.Remove(t.disk.Mount)
		}
	}
}

func (t *installTask) phase(phase string, pct int, msg string) error {
	if err := t.ctx.Err(); err != nil && !t.switched {
		return err
	}
	t.job.setPhase(phase, pct, msg)
	return nil
}

// ctxNow 在 rootfs 已切换后忽略取消信号，保证新系统完成剩余配置。
func (t *installTask) ctxNow() context.Context {
	if t.switched {
		return context.Background()
	}
	return t.ctx
}

func (t *installTask) checkStop() error {
	if t.switched {
		return nil
	}
	return t.ctx.Err()
}

func (t *installTask) sleep(d time.Duration) error {
	if t.switched {
		time.Sleep(d)
		return nil
	}
	select {
	case <-t.ctx.Done():
		return t.ctx.Err()
	case <-time.After(d):
		return nil
	}
}

func (t *installTask) logf(format string, args ...any) {
	t.job.logf(format, args...)
}

// run 是安装主流程。
func (t *installTask) run() error {
	e := t.e
	img := t.img
	t.oldDataDir = t.sub.DataDir

	t.logf("==============================================")
	t.logf(" LinuxBox 子系统安装程序")
	t.logf("==============================================")
	if err := t.phase("prepare", 2, "目标系统："+img.Pretty+"（"+img.Ver+"）"); err != nil {
		return err
	}
	host := readHostInfo()
	t.logf("宿主环境：%s · %s · %s", host.Name, host.PkgMgr, e.arch)
	t.logf("目标系统：%s %s（%s · %s 镜像 · 约需 %d MB）", img.Pretty, img.Ver, img.Family, img.Fmt, img.InstalledMB)
	if t.req.Reinstall {
		t.logf("安装方式：覆盖重装（清空 rootfs 后全新写入）")
	} else {
		t.logf("安装方式：全新写入 rootfs（替换现有系统）")
	}

	// 1. 宿主依赖
	if err := t.phase("deps", 4, "检查宿主机依赖（ip-full / veth / udhcpc）..."); err != nil {
		return err
	}
	if !ipFullOK() {
		return errors.New("需要 ip-full（当前 ip 不支持网络命名空间），请先安装 iproute2 / ip-full")
	}
	if !vethOK() {
		return errors.New("内核不支持 veth（缺少 kmod-veth），无法创建虚拟网卡")
	}
	if !hasCmd("udhcpc") {
		return errors.New("缺少 udhcpc（busybox 应自带），无法为子系统获取独立 IP")
	}
	if err := t.ensureXZ(); err != nil {
		return err
	}

	// 2. 目标磁盘与空间
	if err := t.phase("disk", 6, "选择目标磁盘并检查空间 ..."); err != nil {
		return err
	}
	if err := t.resolveTarget(); err != nil {
		return err
	}
	if err := t.checkSpace(); err != nil {
		return err
	}

	// 3. 下载并校验
	if err := t.phase("download", 8, "准备下载 "+img.File+" ..."); err != nil {
		return err
	}
	cands, err := t.candidates()
	if err != nil {
		return err
	}
	t.archive = filepath.Join(t.workDir, filepath.Base(img.File))
	if err := t.download(cands, t.archive); err != nil {
		return err
	}
	if err := t.phase("verify", 56, "SHA256 校验通过"); err != nil {
		return err
	}
	t.logf("下载并校验通过：%s", img.File)

	// 4. 解压到 rootfs.new
	if err := t.phase("extract", 62, "解压 "+img.Pretty+" 根文件系统 ..."); err != nil {
		return err
	}
	_ = os.RemoveAll(t.newRootfs)
	if err := os.MkdirAll(t.newRootfs, 0o755); err != nil {
		return fmt.Errorf("创建 %s 失败：%v", t.newRootfs, err)
	}
	if err := extractImage(t.ctx, t.archive, t.newRootfs, t.workDir, img.Fmt); err != nil {
		if cerr := t.checkStop(); cerr != nil {
			return cerr
		}
		return fmt.Errorf("解压 rootfs 失败（镜像可能损坏或内容异常）：%v", err)
	}
	if cerr := t.checkStop(); cerr != nil {
		return cerr
	}
	if !isExecutable(filepath.Join(t.newRootfs, "bin", "sh")) {
		return errors.New("解压 rootfs 失败（镜像中缺少可执行的 /bin/sh）")
	}
	meta := fmt.Sprintf("os=%s\nver=%s\nfile=%s\nfamily=%s\n", img.OS, img.Ver, img.File, img.Family)
	if err := os.WriteFile(filepath.Join(t.newRootfs, ".linuxbox-image"), []byte(meta), 0o644); err != nil {
		return err
	}
	_ = os.Remove(t.archive)
	t.logf("新 rootfs 已解压就绪：%s", t.newRootfs)

	// 5. 停止旧系统并切换 rootfs
	if err := t.phase("switch", 66, "停止旧系统并切换 rootfs ..."); err != nil {
		return err
	}
	old := t.sub
	if e.isRunning(old) || netnsExists(old.Namespace) || linkExists(hostIfOf(old)) {
		e.signalKeepaliveStop(old.ID)
		e.stopSub(old)
	} else {
		e.unmountRootfs(old)
	}
	oldRootfs := t.rootfs + ".old"
	_ = os.RemoveAll(oldRootfs)
	hadOld := dirExists(t.rootfs)
	if hadOld {
		if err := os.Rename(t.rootfs, oldRootfs); err != nil {
			e.unmountRootfs(old)
			if err2 := os.Rename(t.rootfs, oldRootfs); err2 != nil {
				return fmt.Errorf("切换根文件系统失败（旧系统保留在 %s）：%v", t.rootfs, err2)
			}
		}
	}
	if err := os.Rename(t.newRootfs, t.rootfs); err != nil {
		if hadOld {
			_ = os.Rename(oldRootfs, t.rootfs)
		}
		return fmt.Errorf("切换根文件系统失败（新系统保留在 %s）：%v", t.newRootfs, err)
	}
	t.switched = true
	t.hadOldRootfs = hadOld
	if hadOld {
		_ = os.RemoveAll(oldRootfs)
	}
	t.logf("rootfs 已就位：%s", t.rootfs)

	// 6. 更新子系统配置（指向新的数据目录 / 磁盘 / 系统）
	updated, err := e.mutateSub(t.subID, func(s *Sub) error {
		s.OS, s.Ver, s.Family = img.OS, img.Ver, img.Family
		s.CustomPassword = false
		s.DataDir = t.dataDir
		s.Enabled = true
		if t.disk != nil {
			if t.disk.Kind == "internal" {
				s.DiskDev, s.DiskMnt, s.DiskFS, s.DiskUUID, s.DiskManaged = "", "", "", "", false
			} else {
				s.DiskDev, s.DiskMnt, s.DiskFS, s.DiskUUID = t.disk.Dev, t.disk.Mount, t.disk.FS, t.disk.UUID
				s.DiskManaged = t.disk.Kind == "unmounted" || strings.HasPrefix(t.disk.Mount, "/mnt/lbx-")
			}
		} else if e.cfg.DataRoot != "" {
			s.DiskDev, s.DiskMnt, s.DiskFS, s.DiskUUID, s.DiskManaged = "", "", "", "", false
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("保存子系统配置失败：%v", err)
	}
	sub := updated
	t.sub = updated
	t.rootfs = filepath.Join(sub.DataDir, "rootfs")

	// 7. 基础配置（主机名 / 软件源）
	t.logf("配置系统基础设置（主机名 / 软件源）...")
	if err := t.configureBase(sub, img); err != nil {
		return fmt.Errorf("配置系统基础设置失败：%v", err)
	}

	// 8. 启动虚拟网络
	if err := t.phase("net", 68, "创建独立 IP 网络（DHCP）..."); err != nil {
		return err
	}
	netCtx, cancelNet := context.WithTimeout(t.ctxNow(), time.Duration(e.cfg.DHCPTimeout+30)*time.Second)
	neterr := e.startSub(netCtx, sub)
	cancelNet()
	if neterr != nil {
		if cerr := t.checkStop(); cerr != nil {
			return cerr
		}
		return fmt.Errorf("虚拟网络启动失败：未能通过 DHCP 获取独立 IP（%v），请检查 OpenWrt 网络后重试", neterr)
	}
	t.logf("独立网络已就绪，IP：%s", e.store.leaseGet(sub.ID, "IP"))

	// 9. 安装 SSH 与基础工具
	if err := t.installPackages(sub, img); err != nil {
		return err
	}

	// 10. SSH 配置
	if err := t.phase("config", 90, "配置 SSH 服务 ..."); err != nil {
		return err
	}
	if err := t.configureSSH(t.rootfs); err != nil {
		return fmt.Errorf("配置 SSH 服务失败：%v", err)
	}
	_, _ = e.nsUtsRun(t.ctxNow(), sub, 30*time.Second, nil, "/usr/bin/ssh-keygen", "-A")

	// 11. root 密码
	if err := t.phase("password", 94, "设置 root 密码 ..."); err != nil {
		return err
	}
	customPW := false
	pwSynced := false
	if t.req.Password != "" {
		if !setGuestPassword(t.rootfs, t.req.Password) {
			return errors.New("设置 root 密码失败（密码可能包含不支持的字符）")
		}
		customPW = true
		t.logf("已设置独立 root 密码")
	} else if t.syncRootPassword() {
		pwSynced = true
		t.logf("root 密码已设为路由器管理员密码（同步宿主 root 账户哈希）")
	} else {
		t.logf("未能使用路由器管理员密码（宿主 root 账户被锁定或哈希格式不受支持），请在子系统卡片「root 密码与主机名」中设置 root 密码后再 SSH 登录")
	}
	sub.CustomPassword = customPW
	if _, err := e.mutateSub(sub.ID, func(s *Sub) error { s.CustomPassword = customPW; return nil }); err != nil {
		t.logf("警告：保存密码标记失败：%v", err)
	}

	// 12. 重启子系统并启动 sshd
	if err := t.phase("start", 97, "启动子系统与 SSH 服务 ..."); err != nil {
		return err
	}
	startCtx, cancelStart := context.WithTimeout(t.ctxNow(), time.Duration(e.cfg.DHCPTimeout+45)*time.Second)
	startErr := e.restartSub(startCtx, sub)
	cancelStart()
	if startErr != nil {
		return fmt.Errorf("子系统启动失败：%v", startErr)
	}
	time.Sleep(time.Second)
	if !sshdRunning(sub) {
		t.logf("警告：sshd 未在预期时间内启动，可在页面点击重启或查看日志")
	}
	e.triggerAutostart(sub.ID)

	// 13. 切换硬盘成功后清理原位置的旧系统
	if t.diskChanged && t.hadOldRootfs && t.oldDataDir != "" && t.oldDataDir != t.dataDir {
		oldDir := filepath.Clean(t.oldDataDir)
		if oldDir != "/" && !strings.HasPrefix(t.dataDir, oldDir+"/") && !strings.HasPrefix(oldDir, t.dataDir+"/") {
			if err := os.RemoveAll(oldDir); err == nil {
				t.logf("已清理原位置的旧系统：%s", oldDir)
				if t.oldDiskManaged && t.oldDiskMnt != "" && t.oldDiskMnt != "/" {
					umountPath(t.oldDiskMnt)
					_ = os.Remove(t.oldDiskMnt)
				}
			}
		} else {
			t.logf("原数据目录 %s 与新位置存在包含关系，未自动清理", oldDir)
		}
	}

	_ = os.RemoveAll(t.workDir)
	ip := e.store.leaseGet(sub.ID, "IP")
	_ = t.phase("start", 100, fmt.Sprintf("安装完成，SSH 登录：ssh root@%s", ip))
	t.logf("系统：%s（%s %s）", img.Pretty, img.OS, img.Ver)
	t.logf("数据目录：%s", sub.DataDir)
	t.logf("SSH 登录：ssh root@%s", ip)
	if !customPW {
		if pwSynced {
			t.logf("root 密码：使用路由器管理员密码（如已修改过路由器密码，请在本页面「root 密码与主机名」中设置）")
		} else {
			t.logf("root 密码：未设置（无法读取路由器管理员密码），请在本页面「root 密码与主机名」设置后再 SSH 登录")
		}
	}
	return nil
}

// ---------- 依赖与环境 ----------

func (t *installTask) ensureXZ() error {
	need := t.img.Fmt == "tar.xz" || t.img.Fmt == "oci" || t.img.Fmt == "docker"
	if !need || hasCmd("xz") {
		return nil
	}
	t.logf("安装 xz（解压 xz 镜像需要）...")
	_ = t.hostPkgInstall("xz-utils")
	_ = t.hostPkgInstall("xz")
	if !hasCmd("xz") {
		return errors.New("缺少 xz 解压工具（请先安装 xz / xz-utils 后重试）")
	}
	return nil
}

func (t *installTask) hostPkgInstall(pkgs ...string) error {
	if len(pkgs) == 0 {
		return nil
	}
	ctx := t.ctxNow()
	run := func(name string, args ...string) error {
		_, err := runCmdStream(ctx, 180*time.Second, jobLogWriter{j: t.job}, name, args...)
		return err
	}
	switch hostPkgMgr() {
	case "apk":
		if run("apk", append([]string{"add", "--no-cache"}, pkgs...)...) == nil {
			return nil
		}
		_ = run("apk", "update")
		return run("apk", append([]string{"add", "--no-cache"}, pkgs...)...)
	case "opkg":
		if run("opkg", append([]string{"install"}, pkgs...)...) == nil {
			return nil
		}
		_ = run("opkg", "update")
		return run("opkg", append([]string{"install"}, pkgs...)...)
	}
	return errors.New("未知的宿主机包管理器（apk / opkg）")
}

// resolveTarget 解析目标磁盘与数据目录，准备好工作目录。
func (t *installTask) resolveTarget() error {
	e := t.e
	sub := t.sub
	prevData := filepath.Clean(sub.DataDir)
	t.oldDataDir = prevData
	t.oldDiskMnt = sub.DiskMnt
	t.oldDiskManaged = sub.DiskManaged

	switch {
	case e.cfg.DataRoot != "":
		t.dataDir = dataDirForDisk(e.cfg, nil, sub.ID)
		t.disk = nil
	case strings.TrimSpace(t.req.Disk) != "":
		disks := scanDisks(prevData)
		dk := diskByID(disks, strings.TrimSpace(t.req.Disk))
		if dk == nil {
			return badReq("找不到所选硬盘：%s（硬盘可能已拔出）", t.req.Disk)
		}
		if !dk.Selectable {
			return badReq("所选硬盘不可用：%s", dk.Reason)
		}
		if dk.Kind == "unmounted" {
			t.logf("挂载硬盘 %s → %s ...", dk.Dev, dk.Mount)
			if err := mountDisk(dk); err != nil {
				return err
			}
			t.mountedByUs = true
		}
		t.disk = dk
		t.dataDir = dataDirForDisk(e.cfg, dk, sub.ID)
	case sub.DiskDev != "" && sub.DiskMnt != "" && sub.DiskMnt != "/":
		t.dataDir = prevData
		if !mountedAt(sub.DiskMnt) {
			if err := ensureDataMount(sub); err != nil {
				return err
			}
		}
		disks := scanDisks(prevData)
		for i := range disks {
			if disks[i].Mount == sub.DiskMnt || (sub.DiskDev != "" && disks[i].Dev == sub.DiskDev) {
				d := disks[i]
				t.disk = &d
				break
			}
		}
		if t.disk == nil {
			t.disk = &Disk{
				ID: "mnt:" + sub.DiskMnt, Kind: "mounted", Dev: sub.DiskDev, Mount: sub.DiskMnt,
				FS: sub.DiskFS, DataDir: strings.TrimRight(sub.DiskMnt, "/") + "/linuxbox", UUID: sub.DiskUUID,
			}
		}
	case sub.ID != defaultSubID && prevData != "" && prevData != filepath.Clean(defaultDataDir(e.cfg, sub.ID)):
		t.dataDir = prevData
	default:
		disks := scanDisks(prevData)
		dk := bestDisk(disks, prevData)
		if dk == nil {
			return errNoDisk
		}
		if !dk.Selectable {
			return fmt.Errorf("没有可用磁盘：%s", dk.Reason)
		}
		if dk.Kind == "unmounted" {
			t.logf("挂载硬盘 %s → %s ...", dk.Dev, dk.Mount)
			if err := mountDisk(dk); err != nil {
				return err
			}
			t.mountedByUs = true
		}
		t.disk = dk
		t.dataDir = dataDirForDisk(e.cfg, dk, sub.ID)
	}
	t.dataDir = filepath.Clean(t.dataDir)
	if !strings.HasPrefix(t.dataDir, "/") || t.dataDir == "/" {
		return errors.New("数据目录不能是根目录")
	}
	t.diskChanged = t.dataDir != prevData
	if t.disk != nil {
		t.logf("安装硬盘：%s（%s · %s）→ %s", t.disk.Dev, t.disk.Kind, t.disk.FS, t.dataDir)
	} else {
		t.logf("安装位置：%s", t.dataDir)
	}
	if err := os.MkdirAll(t.dataDir, 0o755); err != nil {
		return fmt.Errorf("无法创建数据目录 %s：%v", t.dataDir, err)
	}
	t.rootfs = filepath.Join(t.dataDir, "rootfs")
	t.newRootfs = t.rootfs + ".new"
	t.workDir = filepath.Join(t.dataDir, ".install")
	_ = os.RemoveAll(t.workDir)
	_ = os.RemoveAll(t.newRootfs)
	if err := os.MkdirAll(t.workDir, 0o755); err != nil {
		return fmt.Errorf("无法创建临时目录 %s：%v", t.workDir, err)
	}
	return nil
}

func (t *installTask) checkSpace() error {
	_, freeKB := fsSpaceKB(t.dataDir)
	if freeKB < 0 {
		freeKB = 0
	}
	// 小于 1G 时按统一文案拒绝安装（提示可插入 U 盘等存储介质扩容）。
	if err := checkMinStorage(freeKB, true); err != nil {
		return err
	}
	oldMB := int64(0)
	if isExecutable(filepath.Join(t.rootfs, "bin", "sh")) {
		oldMB = dirSizeKB(t.rootfs) / 1024
	}
	otherMB := int64(0)
	if t.diskChanged {
		oldRoot := filepath.Join(t.oldDataDir, "rootfs")
		if isExecutable(filepath.Join(oldRoot, "bin", "sh")) && sameFSDev(t.dataDir, t.oldDataDir) {
			otherMB = dirSizeKB(oldRoot) / 1024
		}
	}
	imgMB := int64(t.img.InstalledMB)
	dlMB := t.img.Size/(1024*1024) + 1
	need := imgMB + oldMB + otherMB + dlMB + 120
	if imgMB <= 0 {
		need = dlMB*4 + oldMB + otherMB + 120
	}
	freeMB := freeKB / 1024
	if freeMB < need {
		return fmt.Errorf("磁盘空间不足：至少需要 %d MB 可用，当前仅 %d MB", need, freeMB)
	}
	t.logf("可用空间 %d MB，预计需要 %d MB（系统 %d MB + 下载 %d MB + 旧系统 %d MB + 余量 120 MB）", freeMB, need, imgMB, dlMB, oldMB+otherMB)
	return nil
}

// ---------- 下载 ----------

var lxcTsRe = regexp.MustCompile(`href="(20\d{6}_\d{2}(?:%3A|:)\d{2})/"`)

var lxcSHARe = regexp.MustCompile(`^[0-9a-f]{64}$`)

func httpGetSmall(ctx context.Context, client *http.Client, rawURL string, limit int64) ([]byte, error) {
	c, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(c, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "LinuxBox-Subsys/"+buildVersion)
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, limit))
}

func (t *installTask) resolveLXCTimestamp(base string) (string, error) {
	dir := strings.TrimRight(base, "/") + "/"
	html, err := httpGetSmall(t.ctx, t.e.client, dir, 512<<10)
	if err != nil {
		return "", err
	}
	best := ""
	for _, m := range lxcTsRe.FindAllStringSubmatch(string(html), -1) {
		if len(m) > 1 && m[1] > best {
			best = m[1]
		}
	}
	if best == "" {
		return "", errors.New("目录中没有时间戳子目录")
	}
	return best, nil
}

func (t *installTask) fetchLXCShasum(sumURL string) string {
	b, err := httpGetSmall(t.ctx, t.e.client, sumURL, 256<<10)
	if err != nil {
		return ""
	}
	for _, ln := range strings.Split(string(b), "\n") {
		f := strings.Fields(ln)
		if len(f) >= 2 && (f[1] == "rootfs.tar.xz" || f[1] == "*rootfs.tar.xz") {
			sha := strings.ToLower(f[0])
			if lxcSHARe.MatchString(sha) {
				return sha
			}
		}
	}
	return ""
}

func (t *installTask) candidates() ([]dlCandidate, error) {
	img := t.img
	var out []dlCandidate
	if img.LXC {
		for _, base := range img.MirrorList() {
			if cr := t.checkStop(); cr != nil {
				return nil, cr
			}
			ts, err := t.resolveLXCTimestamp(base)
			if err != nil {
				t.logf("镜像目录不可用或结构异常：%s（%v）", base, err)
				continue
			}
			sumURL := strings.TrimRight(base, "/") + "/" + ts + "/SHA256SUMS"
			sha := t.fetchLXCShasum(sumURL)
			t.logf("LXC 镜像：%s/%s", ts, img.File)
			out = append(out, dlCandidate{URL: strings.TrimRight(base, "/") + "/" + ts + "/" + img.File, SHA: sha, Label: base})
		}
		if len(out) == 0 {
			return nil, errors.New("镜像目录不可用（LXC 镜像源解析失败），请检查网络后重试")
		}
		return out, nil
	}
	if m := strings.TrimSpace(t.e.cfg.Mirror); m != "" {
		out = append(out, dlCandidate{URL: strings.TrimRight(m, "/") + "/" + img.File, SHA: img.SHA, Label: m})
	}
	for _, base := range img.MirrorList() {
		out = append(out, dlCandidate{URL: strings.TrimRight(base, "/") + "/" + img.File, SHA: img.SHA, Label: base})
	}
	if len(out) == 0 {
		return nil, errors.New("没有可用的下载源")
	}
	return out, nil
}

func (t *installTask) fetchToFile(rawURL, part, wantSHA string) error {
	reqCtx, cancel := context.WithCancel(t.ctx)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, rawURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "LinuxBox-Subsys/"+buildVersion)
	stall := time.AfterFunc(45*time.Second, cancel)
	defer stall.Stop()
	resp, err := t.e.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	f, err := os.OpenFile(part, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	total := resp.ContentLength
	if total <= 0 {
		total = t.img.Size
	}
	hash := sha256.New()
	buf := make([]byte, 64*1024)
	var got int64
	lastReport := time.Now()
	lastBytes := int64(0)
	report := func(force bool) {
		now := time.Now()
		if !force && now.Sub(lastReport) < time.Second {
			return
		}
		el := now.Sub(lastReport).Seconds()
		if el <= 0 {
			el = 1
		}
		speed := float64(got-lastBytes) / (1024 * 1024) / el
		lastReport, lastBytes = now, got
		pct := 8
		if total > 0 {
			pct = 8 + int(got*46/total)
			if pct > 54 {
				pct = 54
			}
			t.job.setPhaseQuiet("download", pct, fmt.Sprintf("下载 %s  %d KB / %d KB · %.1f MB/s", t.img.File, got/1024, total/1024, speed))
		} else {
			t.job.setPhaseQuiet("download", pct, fmt.Sprintf("下载 %s  %d KB · %.1f MB/s", t.img.File, got/1024, speed))
		}
	}
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			stall.Reset(45 * time.Second)
			if _, werr := f.Write(buf[:n]); werr != nil {
				f.Close()
				return werr
			}
			hash.Write(buf[:n])
			got += int64(n)
			report(false)
			if t.ctx.Err() != nil {
				f.Close()
				return t.ctx.Err()
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			f.Close()
			if t.ctx.Err() != nil {
				return t.ctx.Err()
			}
			return rerr
		}
	}
	if err := f.Close(); err != nil {
		return err
	}
	if got == 0 {
		return errors.New("下载内容为空")
	}
	if resp.ContentLength > 0 && got != resp.ContentLength {
		return fmt.Errorf("下载不完整（%d/%d 字节）", got, resp.ContentLength)
	}
	gotSHA := hex.EncodeToString(hash.Sum(nil))
	if wantSHA != "" {
		if !strings.EqualFold(gotSHA, wantSHA) {
			return fmt.Errorf("SHA256 不匹配（%s…）", gotSHA[:12])
		}
	} else {
		t.job.writeLog("[警告] 镜像未提供 SHA256 校验值，跳过校验")
	}
	report(true)
	return nil
}

func (t *installTask) download(cands []dlCandidate, out string) error {
	part := out + ".part"
	var lastErr error
	for _, c := range cands {
		if err := t.checkStop(); err != nil {
			_ = os.Remove(part)
			return err
		}
		t.job.writeLog(fmt.Sprintf("[8%%] 下载 %s（源：%s）", t.img.File, c.Label))
		t.job.setPhaseQuiet("download", 8, "连接源："+c.Label)
		err := t.fetchToFile(c.URL, part, c.SHA)
		if err != nil {
			_ = os.Remove(part)
			if cerr := t.checkStop(); cerr != nil {
				return cerr
			}
			t.job.writeLog(fmt.Sprintf("[警告] 镜像源失败（%s）：%v，换下一个源", c.Label, err))
			lastErr = err
			continue
		}
		if err := os.Rename(part, out); err != nil {
			_ = os.Remove(part)
			return fmt.Errorf("保存下载文件失败：%v", err)
		}
		sizeMB := 0.0
		if st, err := os.Stat(out); err == nil {
			sizeMB = float64(st.Size()) / (1024 * 1024)
		}
		t.logf("已下载 %.1f MB，SHA256 校验通过", sizeMB)
		return nil
	}
	if lastErr != nil {
		return fmt.Errorf("镜像下载或校验失败（%v），请检查网络后重试", lastErr)
	}
	return errors.New("镜像下载或校验失败，请检查网络后重试")
}

// ---------- 基础配置（发行版软件源等） ----------

func writeFileEnsure(p, content string, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(p, []byte(content), mode); err != nil {
		return err
	}
	return os.Chmod(p, mode)
}

func removeGlob(dir, pattern string) {
	m, _ := filepath.Glob(filepath.Join(dir, pattern))
	for _, p := range m {
		_ = os.RemoveAll(p)
	}
}

func (t *installTask) configureBase(s *Sub, img *Image) error {
	rootfs := t.rootfs
	host := s.Hostname
	if !validHostname(host) {
		host = "linuxbox"
	}
	etc := filepath.Join(rootfs, "etc")
	if err := os.MkdirAll(etc, 0o755); err != nil {
		return err
	}
	if err := writeFileEnsure(filepath.Join(etc, "hostname"), host+"\n", 0o644); err != nil {
		return err
	}
	hp := filepath.Join(etc, "hosts")
	raw, _ := os.ReadFile(hp)
	var lines []string
	if len(raw) > 0 {
		lines = strings.Split(strings.TrimRight(string(raw), "\n"), "\n")
	}
	found := false
	for i, ln := range lines {
		if strings.HasPrefix(ln, "127.0.1.1 ") || ln == "127.0.1.1" {
			lines[i] = "127.0.1.1 " + host
			found = true
		}
	}
	if !found {
		lines = append(lines, "127.0.1.1 "+host)
	}
	if err := writeFileEnsure(hp, strings.Join(lines, "\n")+"\n", 0o644); err != nil {
		return err
	}
	if err := writeFileEnsure(filepath.Join(rootfs, "usr", "sbin", "policy-rc.d"), "#!/bin/sh\nexit 101\n", 0o755); err != nil {
		return err
	}

	switch img.Family {
	case "alpine":
		repo := "https://mirrors.aliyun.com/alpine/v" + img.Branch + "/main\nhttps://mirrors.aliyun.com/alpine/v" + img.Branch + "/community\n"
		if err := writeFileEnsure(filepath.Join(etc, "apk", "repositories"), repo, 0o644); err != nil {
			return err
		}
	case "ubuntu":
		re := regexp.MustCompile(`https?://(archive|security)\.ubuntu\.com/ubuntu/`)
		rePorts := regexp.MustCompile(`https?://ports\.ubuntu\.com/ubuntu-ports/`)
		for _, rel := range []string{"etc/apt/sources.list.d/ubuntu.sources", "etc/apt/sources.list"} {
			p := filepath.Join(rootfs, filepath.FromSlash(rel))
			b, err := os.ReadFile(p)
			if err != nil {
				continue
			}
			out := string(b)
			out = re.ReplaceAllString(out, "http://mirrors.ustc.edu.cn/ubuntu/")
			out = rePorts.ReplaceAllString(out, "http://mirrors.ustc.edu.cn/ubuntu-ports/")
			if out != string(b) {
				_ = os.WriteFile(p, []byte(out), 0o644)
			}
		}
	case "debian":
		repl := strings.NewReplacer(
			"http://deb.debian.org/", "https://mirrors.tuna.tsinghua.edu.cn/",
			"https://deb.debian.org/", "https://mirrors.tuna.tsinghua.edu.cn/",
			"http://security.debian.org/", "https://mirrors.tuna.tsinghua.edu.cn/",
			"https://security.debian.org/", "https://mirrors.tuna.tsinghua.edu.cn/",
		)
		files := []string{filepath.Join(rootfs, "etc", "apt", "sources.list")}
		for _, pat := range []string{"etc/apt/sources.list.d/*.list", "etc/apt/sources.list.d/*.sources"} {
			m, _ := filepath.Glob(filepath.Join(rootfs, filepath.FromSlash(pat)))
			files = append(files, m...)
		}
		for _, p := range files {
			b, err := os.ReadFile(p)
			if err != nil {
				continue
			}
			if out := repl.Replace(string(b)); out != string(b) {
				_ = os.WriteFile(p, []byte(out), 0o644)
			}
		}
	case "fedora", "rocky":
		yum := filepath.Join(etc, "yum.repos.d")
		if err := os.MkdirAll(yum, 0o755); err != nil {
			return err
		}
		removeGlob(yum, "*.repo")
		gpg := "gpgcheck=0"
		if img.Family == "fedora" {
			for _, k := range []string{
				fmt.Sprintf("/etc/pki/rpm-gpg/RPM-GPG-KEY-fedora-%s-%s", img.Ver, img.Tag),
				fmt.Sprintf("/usr/share/pki/rpm-gpg/RPM-GPG-KEY-fedora-%s-%s", img.Ver, img.Tag),
			} {
				if fileExists(filepath.Join(rootfs, filepath.FromSlash(k))) {
					gpg = "gpgcheck=1\ngpgkey=file://" + k
					break
				}
			}
			content := fmt.Sprintf(`[fedora]
name=Fedora %s - $basearch
baseurl=https://mirrors.tuna.tsinghua.edu.cn/fedora/releases/%s/Everything/$basearch/os/
enabled=1
%s

[fedora-updates]
name=Fedora %s - Updates
baseurl=https://mirrors.tuna.tsinghua.edu.cn/fedora/updates/%s/Everything/$basearch/
enabled=1
%s
`, img.Ver, img.Ver, gpg, img.Ver, img.Ver, gpg)
			if err := writeFileEnsure(filepath.Join(yum, "linuxbox-fedora.repo"), content, 0o644); err != nil {
				return err
			}
		} else {
			for _, k := range []string{
				"/etc/pki/rpm-gpg/RPM-GPG-KEY-Rocky-" + img.Ver,
				"/usr/share/pki/rpm-gpg/RPM-GPG-KEY-Rocky-" + img.Ver,
				"/etc/pki/rpm-gpg/RPM-GPG-KEY-rockyofficial",
				"/etc/pki/rpm-gpg/RPM-GPG-KEY-Rocky",
				"/usr/share/pki/rpm-gpg/RPM-GPG-KEY-rockyofficial",
			} {
				if fileExists(filepath.Join(rootfs, filepath.FromSlash(k))) {
					gpg = "gpgcheck=1\ngpgkey=file://" + k
					break
				}
			}
			content := fmt.Sprintf(`[baseos]
name=Rocky Linux %s - BaseOS
baseurl=https://mirrors.aliyun.com/rockylinux/%s/BaseOS/$basearch/os/
enabled=1
%s

[appstream]
name=Rocky Linux %s - AppStream
baseurl=https://mirrors.aliyun.com/rockylinux/%s/AppStream/$basearch/os/
enabled=1
%s
`, img.Ver, img.Ver, gpg, img.Ver, img.Ver, gpg)
			if err := writeFileEnsure(filepath.Join(yum, "linuxbox-rocky.repo"), content, 0o644); err != nil {
				return err
			}
		}
	case "openeuler":
		base := strings.TrimRight(img.Repo, "/")
		if base == "" {
			base = "https://mirrors.aliyun.com/openeuler"
		}
		yum := filepath.Join(etc, "yum.repos.d")
		if err := os.MkdirAll(yum, 0o755); err != nil {
			return err
		}
		removeGlob(yum, "*.repo")
		gpg := "gpgcheck=0"
		if fileExists(filepath.Join(rootfs, "etc/pki/rpm-gpg/RPM-GPG-KEY-openEuler")) {
			gpg = "gpgcheck=1\ngpgkey=file:///etc/pki/rpm-gpg/RPM-GPG-KEY-openEuler"
		}
		content := fmt.Sprintf(`[os]
name=openEuler %s - OS
baseurl=%s/%s/OS/$basearch/
enabled=1
%s

[everything]
name=openEuler %s - Everything
baseurl=%s/%s/everything/$basearch/
enabled=1
%s
`, img.Ver, base, img.Branch, gpg, img.Ver, base, img.Branch, gpg)
		if err := writeFileEnsure(filepath.Join(yum, "linuxbox-openeuler.repo"), content, 0o644); err != nil {
			return err
		}
	case "anolis":
		yum := filepath.Join(etc, "yum.repos.d")
		if err := os.MkdirAll(yum, 0o755); err != nil {
			return err
		}
		removeGlob(yum, "*.repo")
		gpg := "gpgcheck=0"
		for _, k := range []string{"/etc/pki/rpm-gpg/RPM-GPG-KEY-ANOLIS", "/etc/pki/rpm-gpg/RPM-GPG-KEY-ANOLIS-8"} {
			if fileExists(filepath.Join(rootfs, filepath.FromSlash(k))) {
				gpg = "gpgcheck=1\ngpgkey=file://" + k
				break
			}
		}
		var content string
		if img.Ver == "8.10" {
			content = fmt.Sprintf(`[baseos]
name=Anolis OS %s - BaseOS
baseurl=https://mirrors.aliyun.com/anolis/%s/BaseOS/$basearch/os/
enabled=1
%s

[appstream]
name=Anolis OS %s - AppStream
baseurl=https://mirrors.aliyun.com/anolis/%s/AppStream/$basearch/os/
enabled=1
%s
`, img.Ver, img.Ver, gpg, img.Ver, img.Ver, gpg)
		} else {
			content = fmt.Sprintf(`[os]
name=Anolis OS %s - OS
baseurl=https://mirrors.aliyun.com/anolis/%s/os/$basearch/os/
enabled=1
%s

[updates]
name=Anolis OS %s - Updates
baseurl=https://mirrors.aliyun.com/anolis/%s/updates/$basearch/os/
enabled=1
%s
`, img.Ver, img.Ver, gpg, img.Ver, img.Ver, gpg)
		}
		if err := writeFileEnsure(filepath.Join(yum, "linuxbox-anolis.repo"), content, 0o644); err != nil {
			return err
		}
	case "opensuse":
		_ = os.RemoveAll(filepath.Join(etc, "zypp", "services.d"))
		yum := filepath.Join(etc, "zypp", "repos.d")
		if err := os.MkdirAll(yum, 0o755); err != nil {
			return err
		}
		removeGlob(yum, "*.repo")
		var content string
		if img.Ver == "tumbleweed" {
			content = `[repo-oss]
name=openSUSE Tumbleweed - OSS
enabled=1
autorefresh=1
baseurl=https://mirrors.tuna.tsinghua.edu.cn/opensuse/tumbleweed/repo/oss/
gpgcheck=0
`
		} else {
			content = fmt.Sprintf(`[repo-oss]
name=openSUSE Leap %s - OSS
enabled=1
autorefresh=1
baseurl=https://mirrors.tuna.tsinghua.edu.cn/opensuse/distribution/leap/%s/repo/oss/$basearch
gpgcheck=0
`, img.Ver, img.Ver)
		}
		if err := writeFileEnsure(filepath.Join(yum, "linuxbox-opensuse.repo"), content, 0o644); err != nil {
			return err
		}
	case "arch":
		var content string
		if t.e.arch == "aarch64" {
			content = "Server = https://mirrors.tuna.tsinghua.edu.cn/archlinuxarm/$arch/$repo\nServer = https://mirrors.aliyun.com/archlinuxarm/$arch/$repo\n"
		} else {
			content = "Server = https://mirrors.tuna.tsinghua.edu.cn/archlinux/$repo/os/$arch\nServer = https://mirrors.aliyun.com/archlinux/$repo/os/$arch\n"
		}
		if err := writeFileEnsure(filepath.Join(etc, "pacman.d", "mirrorlist"), content, 0o644); err != nil {
			return err
		}
		pc := filepath.Join(etc, "pacman.conf")
		if raw, err := os.ReadFile(pc); err == nil {
			ls := strings.Split(string(raw), "\n")
			for i, ln := range ls {
				switch {
				case strings.HasPrefix(ln, "#DisableSandboxFilesystem"):
					ls[i] = strings.TrimPrefix(ln, "#")
				case strings.HasPrefix(ln, "#DisableSandboxSyscalls"):
					ls[i] = strings.TrimPrefix(ln, "#")
				case strings.HasPrefix(ln, "CheckSpace"):
					ls[i] = "#" + ln
				}
			}
			_ = os.WriteFile(pc, []byte(strings.Join(ls, "\n")), 0o644)
		}
	case "void":
		repo := "https://mirrors.tuna.tsinghua.edu.cn/voidlinux/current"
		if img.Tag != "x86_64" {
			repo += "/" + img.Tag
		}
		if err := writeFileEnsure(filepath.Join(etc, "xbps.d", "00-repository-main.conf"), "repository="+repo+"\n", 0o644); err != nil {
			return err
		}
	case "gentoo":
		loc := "/var/db/repos/gentoo"
		if raw, err := os.ReadFile(filepath.Join(etc, "portage", "repos.conf", "gentoo.conf")); err == nil {
			for _, ln := range strings.Split(string(raw), "\n") {
				tr := strings.TrimSpace(ln)
				if strings.HasPrefix(tr, "location") {
					if i := strings.IndexByte(tr, '='); i > 0 {
						if v := strings.TrimSpace(tr[i+1:]); v != "" {
							loc = v
						}
					}
					break
				}
			}
		}
		conf := fmt.Sprintf(`[DEFAULT]
main-repo = gentoo

[gentoo]
location = %s
sync-type = rsync
sync-uri = rsync://mirrors.tuna.tsinghua.edu.cn/gentoo-portage
auto-sync = no
`, loc)
		if err := writeFileEnsure(filepath.Join(etc, "portage", "repos.conf", "gentoo.conf"), conf, 0o644); err != nil {
			return err
		}
		mc := filepath.Join(etc, "portage", "make.conf")
		raw, _ := os.ReadFile(mc)
		if !strings.Contains(string(raw), "GENTOO_MIRRORS=") {
			add := fmt.Sprintf("\nGENTOO_MIRRORS=\"https://mirrors.tuna.tsinghua.edu.cn/gentoo\"\nMAKEOPTS=\"-j%d\"\n", runtime.NumCPU())
			if err := writeFileEnsure(mc, string(raw)+add, 0o644); err != nil {
				return err
			}
		}
	}
	return nil
}

// ---------- 子系统内安装组件 ----------

func (t *installTask) runInSub(ctx context.Context, s *Sub, timeout time.Duration, script string) error {
	_, err := t.e.subShell(ctx, s, timeout, jobLogWriter{j: t.job}, script)
	if err != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}

// runPM 在子系统内执行包管理命令，失败重试最多 3 次（刚拿到 DHCP 租约时 DNS 可能尚未就绪）。
func (t *installTask) runPM(s *Sub, desc, script string, timeout time.Duration) error {
	for i := 1; i <= 3; i++ {
		if err := t.checkStop(); err != nil {
			return err
		}
		if err := t.runInSub(t.ctxNow(), s, timeout, script); err == nil {
			return nil
		}
		if cerr := t.checkStop(); cerr != nil {
			return cerr
		}
		if i < 3 {
			t.logf("%s失败，3 秒后重试（第 %d 次）...", desc, i+1)
			if err := t.sleep(3 * time.Second); err != nil {
				return err
			}
		}
	}
	return fmt.Errorf("%s失败", desc)
}

var aptMirrorRe = regexp.MustCompile(`https?://[^/\s]+/(ubuntu-ports|ubuntu|debian-security|debian)`)

// aptSetMirror 把所有 apt 源文件里的镜像主机替换为指定镜像（保留发行版路径）。
func aptSetMirror(rootfs, mirror string) {
	files := []string{filepath.Join(rootfs, "etc", "apt", "sources.list")}
	for _, pat := range []string{"etc/apt/sources.list.d/*.list", "etc/apt/sources.list.d/*.sources"} {
		m, _ := filepath.Glob(filepath.Join(rootfs, filepath.FromSlash(pat)))
		files = append(files, m...)
	}
	for _, p := range files {
		b, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		out := aptMirrorRe.ReplaceAllString(string(b), mirror+"/$1")
		if out != string(b) {
			_ = os.WriteFile(p, []byte(out), 0o644)
		}
	}
}

func (t *installTask) installPackages(s *Sub, img *Image) error {
	rootfs := t.rootfs
	fam := img.Family
	phase := func(pct int, msg string) error { return t.phase("packages", pct, msg) }

	switch fam {
	case "alpine":
		if err := phase(72, "apk update ..."); err != nil {
			return err
		}
		if err := t.runPM(s, "apk update ", "apk update", 180*time.Second); err != nil {
			if cerr := t.checkStop(); cerr != nil {
				return cerr
			}
			return errors.New("apk update 失败，请检查网络与镜像源")
		}
		if err := phase(80, "安装 openssh-server / iproute2 / curl ..."); err != nil {
			return err
		}
		if err := t.runPM(s, "apk 安装", "apk add --no-cache openssh-server iproute2 curl ca-certificates", 600*time.Second); err != nil {
			if cerr := t.checkStop(); cerr != nil {
				return cerr
			}
			return errors.New("apk 安装 openssh-server 等组件失败")
		}
	case "ubuntu", "debian":
		mirrors := []string{
			"http://mirrors.ustc.edu.cn", "http://mirrors.aliyun.com",
			"http://mirrors.nju.edu.cn", "http://mirrors.tuna.tsinghua.edu.cn",
		}
		if fam == "debian" {
			mirrors = []string{
				"http://mirrors.ustc.edu.cn", "http://mirrors.aliyun.com",
				"https://mirrors.tuna.tsinghua.edu.cn", "https://mirrors.bfsu.edu.cn",
			}
		}
		aptOK := false
		lastMirror := ""
		for i, m := range mirrors {
			if err := t.checkStop(); err != nil {
				return err
			}
			lastMirror = m
			aptSetMirror(rootfs, m)
			if err := phase(72, fmt.Sprintf("apt-get update（第 %d 个源 %s）...", i+1, m)); err != nil {
				return err
			}
			_ = t.runInSub(t.ctxNow(), s, 180*time.Second, "DEBIAN_FRONTEND=noninteractive apt-get update")
			if err := phase(80, fmt.Sprintf("安装 openssh-server / iproute2 / curl（第 %d 个源，约 1 分钟）...", i+1)); err != nil {
				return err
			}
			err := t.runInSub(t.ctxNow(), s, 900*time.Second,
				"DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends openssh-client openssh-server iproute2 curl ca-certificates iputils-ping")
			if err == nil {
				aptOK = true
				t.logf("组件安装成功（软件源：%s）", m)
				break
			}
			if cerr := t.checkStop(); cerr != nil {
				return cerr
			}
			t.logf("软件源 %s 不可用，切换下一个镜像源重试...", m)
			if err := t.sleep(2 * time.Second); err != nil {
				return err
			}
		}
		if !aptOK {
			return errors.New("apt 安装 openssh-server 等组件失败（请检查网络与镜像源）")
		}
		if fileExists(filepath.Join(rootfs, "etc/ssl/certs/ca-certificates.crt")) && strings.HasPrefix(lastMirror, "http://") {
			https := "https://" + strings.TrimPrefix(lastMirror, "http://")
			aptSetMirror(rootfs, https)
			if err := t.runInSub(t.ctxNow(), s, 180*time.Second, "DEBIAN_FRONTEND=noninteractive apt-get update"); err == nil {
				t.logf("软件源已切换为 HTTPS：%s", https)
			} else {
				aptSetMirror(rootfs, lastMirror)
				t.logf("HTTPS 源不可用，保留 HTTP 源：%s", lastMirror)
			}
		}
	case "fedora", "rocky", "openeuler", "anolis":
		pm := "dnf"
		if !isExecutable(filepath.Join(rootfs, "usr/bin/dnf")) {
			if isExecutable(filepath.Join(rootfs, "usr/bin/dnf5")) {
				pm = "dnf5"
			} else {
				pm = "microdnf"
			}
		}
		if err := phase(72, pm+" 刷新软件源元数据 ..."); err != nil {
			return err
		}
		if err := t.runPM(s, pm+" makecache ", pm+" -y makecache", 300*time.Second); err != nil {
			if cerr := t.checkStop(); cerr != nil {
				return cerr
			}
			return fmt.Errorf("%s 刷新软件源失败，请检查网络与镜像源", pm)
		}
		if err := phase(80, "安装 openssh-server / iproute / curl（约 1–2 分钟）..."); err != nil {
			return err
		}
		pkgs := "openssh-server iproute ca-certificates iputils procps-ng hostname"
		if !isExecutable(filepath.Join(rootfs, "usr/bin/curl")) {
			pkgs += " curl"
		}
		if err := t.runPM(s, pm+" 安装", pm+" install -y "+pkgs, 900*time.Second); err != nil {
			if cerr := t.checkStop(); cerr != nil {
				return cerr
			}
			return fmt.Errorf("%s 安装 openssh-server 等组件失败", pm)
		}
	case "opensuse":
		if err := phase(72, "zypper 刷新软件源元数据 ..."); err != nil {
			return err
		}
		if err := t.runPM(s, "zypper refresh ", "zypper --non-interactive --no-gpg-checks refresh", 300*time.Second); err != nil {
			if cerr := t.checkStop(); cerr != nil {
				return cerr
			}
			return errors.New("zypper 刷新软件源失败，请检查网络与镜像源")
		}
		if err := phase(80, "安装 openssh-server / iproute2（约 1 分钟）..."); err != nil {
			return err
		}
		if err := t.runPM(s, "zypper 安装", "zypper --non-interactive --no-gpg-checks install openssh-server iproute2", 900*time.Second); err != nil {
			if cerr := t.checkStop(); cerr != nil {
				return cerr
			}
			return errors.New("zypper 安装 openssh-server 等组件失败")
		}
	case "arch":
		keyrings := "archlinux"
		if t.e.arch == "aarch64" {
			keyrings = "archlinux archlinuxarm"
		}
		if err := phase(72, "初始化 pacman 密钥环 ..."); err != nil {
			return err
		}
		if err := t.runPM(s, "pacman-key 初始化", "pacman-key --init && pacman-key --populate "+keyrings, 600*time.Second); err != nil {
			if cerr := t.checkStop(); cerr != nil {
				return cerr
			}
			return errors.New("pacman 密钥环初始化失败")
		}
		if err := phase(76, "pacman 同步软件源 ..."); err != nil {
			return err
		}
		if err := t.runPM(s, "pacman 同步软件源", "pacman -Sy --noconfirm", 600*time.Second); err != nil {
			if cerr := t.checkStop(); cerr != nil {
				return cerr
			}
			return errors.New("pacman 同步软件源失败，请检查网络与镜像源")
		}
		if err := phase(80, "安装 openssh / iproute2（约 1 分钟）..."); err != nil {
			return err
		}
		if err := t.runPM(s, "pacman 安装", "pacman -S --noconfirm --needed openssh iproute2", 900*time.Second); err != nil {
			if cerr := t.checkStop(); cerr != nil {
				return cerr
			}
			return errors.New("pacman 安装 openssh 等组件失败")
		}
	case "void":
		if err := phase(72, "xbps 自我更新 ..."); err != nil {
			return err
		}
		_ = t.runPM(s, "xbps 更新", "xbps-install -Sy xbps", 300*time.Second)
		if isExecutable(filepath.Join(rootfs, "usr/bin/xbps-install")) {
			_ = t.runPM(s, "xbps update", "xbps-install -y xbps", 300*time.Second)
		}
		if err := phase(80, "安装 openssh / iproute2 / curl ..."); err != nil {
			return err
		}
		if isExecutable(filepath.Join(rootfs, "usr/bin/sshd")) || isExecutable(filepath.Join(rootfs, "usr/sbin/sshd")) {
			_ = t.runPM(s, "xbps 安装", "xbps-install -Sy curl ca-certificates iproute2", 600*time.Second)
		} else if err := t.runPM(s, "xbps 安装", "xbps-install -Sy openssh curl ca-certificates iproute2", 600*time.Second); err != nil {
			if cerr := t.checkStop(); cerr != nil {
				return cerr
			}
			return errors.New("xbps 安装 openssh 等组件失败")
		}
	case "gentoo":
		if err := phase(72, "下载 portage 快照（约 50 MB）..."); err != nil {
			return err
		}
		px := filepath.Join(rootfs, "var", "db", "repos", "gentoo")
		_ = os.MkdirAll(px, 0o755)
		shot := filepath.Join(t.workDir, "portage-latest.tar.xz")
		if err := t.fetchSimple("https://mirrors.tuna.tsinghua.edu.cn/gentoo/snapshots/portage-latest.tar.xz", shot); err != nil {
			t.logf("portage 快照下载失败：%v，改用 emerge --sync", err)
		} else {
			if _, err := runCmd(t.ctxNow(), 15*time.Minute, "tar", "-xJf", shot, "-C", px, "--strip-components=1"); err != nil {
				t.logf("portage 快照解压失败：%v", err)
			}
			_ = os.Remove(shot)
		}
		if !dirExists(filepath.Join(px, "net-misc", "openssh")) {
			t.logf("portage 快照不可用，改用 emerge --sync")
			if err := t.runPM(s, "emerge --sync", "emerge --sync --quiet", 900*time.Second); err != nil {
				if cerr := t.checkStop(); cerr != nil {
					return cerr
				}
				return errors.New("portage 同步失败")
			}
		}
		if err := phase(78, "emerge net-misc/openssh（源码编译，约 2–5 分钟）..."); err != nil {
			return err
		}
		if err := t.runPM(s, "emerge openssh", "emerge --ask=n --quiet net-misc/openssh", 1800*time.Second); err != nil {
			if cerr := t.checkStop(); cerr != nil {
				return cerr
			}
			return errors.New("emerge net-misc/openssh 失败")
		}
	default:
		return fmt.Errorf("暂不支持自动安装该发行版：%s", fam)
	}
	if !isExecutable(filepath.Join(rootfs, "usr/sbin/sshd")) {
		return errors.New("openssh-server 未安装成功（请查看日志）")
	}
	return nil
}

// fetchSimple 简单下载（不更新任务进度，用于 Gentoo portage 快照等辅助文件）。
func (t *installTask) fetchSimple(rawURL, out string) error {
	ctx := t.ctxNow()
	c, cancel := context.WithTimeout(ctx, 15*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(c, http.MethodGet, rawURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "LinuxBox-Subsys/"+buildVersion)
	resp, err := t.e.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	f, err := os.OpenFile(out, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	_, cerr := io.Copy(f, resp.Body)
	if err := f.Close(); err != nil && cerr == nil {
		cerr = err
	}
	if cerr != nil {
		_ = os.Remove(out)
		return cerr
	}
	return nil
}

// ---------- SSH 配置与 root 密码 ----------

func (t *installTask) configureSSH(rootfs string) error {
	for _, d := range []string{"etc/ssh/sshd_config.d", "run/sshd", "var/empty/sshd"} {
		if err := os.MkdirAll(filepath.Join(rootfs, filepath.FromSlash(d)), 0o755); err != nil {
			return err
		}
	}
	_ = os.Chmod(filepath.Join(rootfs, "run", "sshd"), 0o755)
	_ = os.Chmod(filepath.Join(rootfs, "var", "empty", "sshd"), 0o711)
	conf := "PermitRootLogin yes\nPasswordAuthentication yes\nPubkeyAuthentication yes\nUseDNS no\n"
	if err := os.WriteFile(filepath.Join(rootfs, "etc", "ssh", "sshd_config.d", "10-linuxbox.conf"), []byte(conf), 0o644); err != nil {
		return err
	}
	mainPath := filepath.Join(rootfs, "etc", "ssh", "sshd_config")
	incRe := regexp.MustCompile(`(?m)^[ \t]*Include[ \t]+/etc/ssh/sshd_config\.d`)
	const incLine = "Include /etc/ssh/sshd_config.d/*.conf"
	raw, err := os.ReadFile(mainPath)
	if err != nil {
		return os.WriteFile(mainPath, []byte(incLine+"\n"), 0o644)
	}
	if strings.HasPrefix(string(raw), incLine+"\n") || string(raw) == incLine {
		return nil
	}
	if incRe.Match(raw) {
		// 发行版自带 Include 但不在文件开头：已有指令按「先出现者优先」，必须移动到最前。
		lines := strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n")
		out := make([]string, 0, len(lines))
		for _, ln := range lines {
			if incRe.MatchString(ln) {
				continue
			}
			out = append(out, ln)
		}
		return os.WriteFile(mainPath, []byte(incLine+"\n"+strings.Join(out, "\n")), 0o644)
	}
	return os.WriteFile(mainPath, append([]byte(incLine+"\n"), raw...), 0o644)
}

// hostRootShadowHash 返回宿主 UID 0 账户在 /etc/shadow 中的密码哈希。
// 原厂固件会把 root 账户改名（如 Z500_w9bZ），/etc/shadow 里没有 root 行，
// 因此先按 /etc/passwd 中 UID 0 的用户名查找，再回退到 root。
func hostRootShadowHash(passwdPath, shadowPath string) string {
	var names []string
	if pwd, err := os.ReadFile(passwdPath); err == nil {
		for _, ln := range strings.Split(string(pwd), "\n") {
			f := strings.Split(ln, ":")
			if len(f) >= 4 && f[0] != "" && f[2] == "0" && f[3] == "0" {
				names = append(names, f[0])
				break
			}
		}
	}
	names = append(names, "root")
	raw, err := os.ReadFile(shadowPath)
	if err != nil {
		return ""
	}
	lines := strings.Split(string(raw), "\n")
	for _, name := range names {
		for _, ln := range lines {
			if strings.HasPrefix(ln, name+":") {
				f := strings.SplitN(ln, ":", 3)
				if len(f) >= 2 && f[1] != "" && f[1] != "*" && !strings.HasPrefix(f[1], "!") {
					return f[1]
				}
			}
		}
	}
	return ""
}

// syncRootPassword 把宿主 UID 0 账户的密码哈希同步到子系统 root（仅支持常见 crypt 格式）。
func (t *installTask) syncRootPassword() bool {
	hash := hostRootShadowHash("/etc/passwd", "/etc/shadow")
	if hash == "" {
		return false
	}
	ok := false
	for _, p := range []string{"$1$", "$5$", "$6$", "$y$", "$2a$", "$2b$", "$2y$"} {
		if strings.HasPrefix(hash, p) {
			ok = true
			break
		}
	}
	if !ok {
		return false
	}
	sp := filepath.Join(t.rootfs, "etc", "shadow")
	sh, err := os.ReadFile(sp)
	if err != nil {
		return false
	}
	lines := strings.Split(string(sh), "\n")
	replaced := false
	for i, ln := range lines {
		if strings.HasPrefix(ln, "root:") {
			parts := strings.Split(ln, ":")
			if len(parts) >= 2 {
				parts[1] = hash
				lines[i] = strings.Join(parts, ":")
				replaced = true
			}
			break
		}
	}
	if !replaced {
		return false
	}
	tmp := sp + ".lbtmp"
	if err := os.WriteFile(tmp, []byte(strings.Join(lines, "\n")), 0o640); err != nil {
		return false
	}
	_ = os.Chmod(tmp, 0o640)
	_ = sysChown(tmp, 0, 0)
	if err := os.Rename(tmp, sp); err != nil {
		_ = os.Remove(tmp)
		return false
	}
	return true
}
