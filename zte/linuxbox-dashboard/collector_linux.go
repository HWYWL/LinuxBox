//go:build linux

package dashboard

import (
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
)

func metricsSupported() bool { return true }

// readTrim 读取文本文件并去掉首尾空白与 NUL（device-tree 的 model 末尾带 \x00）。
func readTrim(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.Trim(strings.TrimSpace(string(b)), "\x00 ")
}

func staticInfo() StaticInfo {
	hostname, _ := os.Hostname()
	kernel := readTrim("/proc/sys/kernel/osrelease")
	osName := ""
	if b, err := os.ReadFile("/etc/os-release"); err == nil {
		osName = parseOSRelease(string(b))
	}
	model := firstNonEmpty(readTrim("/tmp/sysinfo/model"), readTrim("/proc/device-tree/model"))
	cpuModel := ""
	if b, err := os.ReadFile("/proc/cpuinfo"); err == nil {
		cpuModel, _ = parseCPUModel(string(b))
	}
	return StaticInfo{
		Hostname: hostname,
		Model:    model,
		Kernel:   kernel,
		OS:       osName,
		Arch:     runtime.GOARCH,
		CPUModel: cpuModel,
		Cores:    runtime.NumCPU(),
	}
}

func readDisks(mounts map[string]mountEntry) []DiskStat {
	out := []DiskStat{}
	for _, mnt := range diskMountList(mounts) {
		fi, err := os.Stat(mnt)
		if err != nil || !fi.IsDir() {
			continue
		}
		var st syscall.Statfs_t
		if err := syscall.Statfs(mnt, &st); err != nil || st.Bsize <= 0 {
			continue
		}
		bsize := uint64(st.Bsize)
		total := uint64(st.Blocks) * bsize
		if total == 0 {
			continue
		}
		free := uint64(st.Bfree) * bsize
		avail := uint64(st.Bavail) * bsize
		used := uint64(0)
		if total > free {
			used = total - free
		}
		denom := used + avail
		pct := 0.0
		if denom > 0 {
			pct = clampPct(float64(used) * 100 / float64(denom))
		}
		me := mounts[mnt]
		out = append(out, DiskStat{
			Mount:       mnt,
			FSType:      me.FSType,
			Device:      me.Device,
			TotalBytes:  total,
			UsedBytes:   used,
			AvailBytes:  avail,
			UsedPct:     pct,
			ReadOnly:    me.ReadOnly,
			Formattable: isFormatCandidate(mnt, me.Device, "/sys"),
		})
	}
	return out
}

func readTemps() []TempSensor {
	out := []TempSensor{}
	if zones, _ := filepath.Glob("/sys/class/thermal/thermal_zone*"); len(zones) > 0 {
		for _, dir := range zones {
			base := filepath.Base(dir)
			name := readTrim(filepath.Join(dir, "type"))
			if name == "" {
				name = base
			}
			if v, ok := parseTempRaw(readTrim(filepath.Join(dir, "temp"))); ok {
				out = append(out, TempSensor{Name: name, Source: "thermal", TempC: v})
			}
		}
	}
	if hwmons, _ := filepath.Glob("/sys/class/hwmon/hwmon*"); len(hwmons) > 0 {
		for _, dir := range hwmons {
			base := filepath.Base(dir)
			hwName := readTrim(filepath.Join(dir, "name"))
			if hwName == "" {
				hwName = base
			}
			inputs, _ := filepath.Glob(filepath.Join(dir, "temp*_input"))
			for _, in := range inputs {
				v, ok := parseTempRaw(readTrim(in))
				if !ok {
					continue
				}
				name := hwName
				if label := readTrim(strings.Replace(in, "_input", "_label", 1)); label != "" {
					name = hwName + " " + label
				}
				out = append(out, TempSensor{Name: name, Source: "hwmon", TempC: v})
			}
		}
	}
	// 部分中兴原厂固件（如 ZX279133 / 星云 MAX）不注册 thermal / hwmon，
	// 而是通过 /proc/tempsensor 暴露 SoC 温度（文本里的 "temper value: 59"）。
	if len(out) == 0 {
		if b, err := os.ReadFile("/proc/tempsensor"); err == nil {
			if v, ok := parseProcTempSensor(string(b)); ok {
				out = append(out, TempSensor{Name: "SoC", Source: "proc", TempC: v})
			}
		}
	}
	return out
}

func readProcs() ([]rawProc, int) {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return []rawProc{}, 0
	}
	out := make([]rawProc, 0, 128)
	count := 0
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		name := e.Name()
		pid, err := strconv.Atoi(name)
		if err != nil || pid <= 0 {
			continue
		}
		b, err := os.ReadFile("/proc/" + name + "/stat")
		if err != nil {
			continue
		}
		comm, ticks, start, rss, ok := parseProcStat(string(b))
		if !ok {
			continue
		}
		count++
		out = append(out, rawProc{pid: pid, name: comm, ticks: ticks, start: start, rss: rss})
	}
	return out, count
}

// readRaw 读取一次 /proc 与 /sys 的原始指标。
func readRaw() rawSample {
	raw := rawSample{
		mem:   map[string]uint64{},
		net:   map[string]netCounters{},
		disks: []DiskStat{},
		temps: []TempSensor{},
		procs: []rawProc{},
	}
	if b, err := os.ReadFile("/proc/stat"); err == nil {
		for _, line := range strings.Split(string(b), "\n") {
			if strings.HasPrefix(line, "cpu ") || line == "cpu" {
				if total, idle, ok := parseCPUStatLine(line); ok {
					raw.cpuTotal, raw.cpuIdle, raw.hasCPU = total, idle, true
				}
				break
			}
		}
	}
	if b, err := os.ReadFile("/proc/meminfo"); err == nil {
		raw.mem = parseMeminfoBytes(string(b))
	}
	if b, err := os.ReadFile("/proc/loadavg"); err == nil {
		raw.load1, raw.load5, raw.load15 = parseLoadavg(string(b))
	}
	if b, err := os.ReadFile("/proc/uptime"); err == nil {
		raw.uptimeS = parseProcUptime(string(b))
	}
	if b, err := os.ReadFile("/proc/net/dev"); err == nil {
		raw.net = parseProcNetDev(string(b))
	}
	mounts := map[string]mountEntry{}
	if b, err := os.ReadFile("/proc/mounts"); err == nil {
		mounts = parseMounts(string(b))
	}
	raw.disks = readDisks(mounts)
	raw.temps = readTemps()
	raw.procs, raw.processCount = readProcs()
	return raw
}
