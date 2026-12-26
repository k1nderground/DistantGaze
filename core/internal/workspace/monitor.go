package workspace

import (
	"context"
	"fmt"
	"io"
	"math"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/pkg/sftp"
)

// Null is unavailable, never a fabricated zero. Bytes are exact decimal
// strings so large counters and filesystems survive JavaScript conversion.
type MonitorMemory struct {
	Total     *string `json:"total"`
	Available *string `json:"available"`
	Used      *string `json:"used"`
	Reason    string  `json:"reason"`
}
type MonitorDisk struct {
	Mount     string  `json:"mount"`
	FS        string  `json:"fs"`
	Total     *string `json:"total"`
	Used      *string `json:"used"`
	Available *string `json:"available"`
	Reason    string  `json:"reason"`
}
type MonitorNetwork struct {
	Name   string   `json:"name"`
	RX     string   `json:"rx"`
	TX     string   `json:"tx"`
	RXRate *float64 `json:"rxRate"`
	TXRate *float64 `json:"txRate"`
	Reason string   `json:"reason"`
}
type MonitorTemperature struct {
	Sensor  string  `json:"sensor"`
	Celsius float64 `json:"celsius"`
}
type MonitorSample struct {
	SampledAt         string               `json:"sampledAt"`
	Source            string               `json:"source"`
	CPU               *float64             `json:"cpu"`
	CPUReason         string               `json:"cpuReason"`
	Memory            MonitorMemory        `json:"memory"`
	Disks             []MonitorDisk        `json:"disks"`
	DiskReason        string               `json:"diskReason"`
	Network           []MonitorNetwork     `json:"network"`
	NetworkReason     string               `json:"networkReason"`
	Uptime            *float64             `json:"uptime"`
	UptimeReason      string               `json:"uptimeReason"`
	Temperatures      []MonitorTemperature `json:"temperatures"`
	TemperatureReason string               `json:"temperatureReason"`
}
type monitorRaw struct {
	cpu     []uint64
	network map[string][2]uint64
	uptime  *float64
}

func readMetric(f *sftp.Client, p string, limit int64) (string, error) {
	file, e := f.Open(p)
	if e != nil {
		return "", e
	}
	defer file.Close()
	b, e := io.ReadAll(io.LimitReader(file, limit+1))
	if e != nil {
		return "", e
	}
	if int64(len(b)) > limit {
		return "", Limit
	}
	return string(b), nil
}
func parseCPU(raw string) []uint64 {
	line, _, _ := strings.Cut(raw, "\n")
	fields := strings.Fields(line)
	if len(fields) < 5 || fields[0] != "cpu" {
		return nil
	}
	out := make([]uint64, 8)
	for i := 0; i < min(8, len(fields)-1); i++ {
		v, e := strconv.ParseUint(fields[i+1], 10, 64)
		if e != nil {
			return nil
		}
		out[i] = v
	}
	return out
}
func deltaCPU(before, now []uint64) (*float64, string) {
	if len(now) != 8 {
		return nil, "UNAVAILABLE"
	}
	if len(before) != 8 {
		return nil, "FIRST_SAMPLE"
	}
	var total, idle uint64
	for i, n := range now {
		if n < before[i] {
			return nil, "COUNTER_RESET"
		}
		d := n - before[i]
		if math.MaxUint64-total < d {
			return nil, "COUNTER_RESET"
		}
		total += d
		if i == 3 || i == 4 {
			idle += d
		}
	}
	if total == 0 || idle > total {
		return nil, "NO_INTERVAL"
	}
	v := 100 * float64(total-idle) / float64(total)
	return &v, ""
}
func decimal(v uint64) *string { s := strconv.FormatUint(v, 10); return &s }
func multiply(a, b uint64) (uint64, bool) {
	if a != 0 && b > math.MaxUint64/a {
		return 0, false
	}
	return a * b, true
}
func parseMemory(raw string) MonitorMemory {
	m := MonitorMemory{Reason: "UNAVAILABLE"}
	values := map[string]uint64{}
	for _, line := range strings.Split(raw, "\n") {
		k, v, ok := strings.Cut(line, ":")
		if !ok || (k != "MemTotal" && k != "MemAvailable") {
			continue
		}
		fields := strings.Fields(v)
		if len(fields) != 2 || fields[1] != "kB" {
			continue
		}
		n, e := strconv.ParseUint(fields[0], 10, 64)
		if e == nil {
			if b, ok := multiply(n, 1024); ok {
				values[k] = b
			}
		}
	}
	total, ok := values["MemTotal"]
	if !ok || total == 0 {
		return m
	}
	m.Total = decimal(total)
	available, ok := values["MemAvailable"]
	if !ok || available > total {
		m.Reason = "MEMAVAILABLE_UNAVAILABLE"
		return m
	}
	m.Available = decimal(available)
	m.Used = decimal(total - available)
	m.Reason = ""
	return m
}
func parseUptime(raw string) *float64 {
	v := strings.Fields(raw)
	if len(v) < 1 {
		return nil
	}
	n, e := strconv.ParseFloat(v[0], 64)
	if e != nil || n < 0 || math.IsNaN(n) || math.IsInf(n, 0) {
		return nil
	}
	return &n
}

var ifaceName = regexp.MustCompile(`^[A-Za-z0-9_.:@-]{1,64}$`)

func parseNetwork(raw string) map[string][2]uint64 {
	out := map[string][2]uint64{}
	for _, line := range strings.Split(raw, "\n") {
		key, value, ok := strings.Cut(line, ":")
		key = strings.TrimSpace(key)
		if !ok || !ifaceName.MatchString(key) {
			continue
		}
		fields := strings.Fields(value)
		if len(fields) < 16 {
			continue
		}
		rx, e := strconv.ParseUint(fields[0], 10, 64)
		if e != nil {
			continue
		}
		tx, e := strconv.ParseUint(fields[8], 10, 64)
		if e != nil {
			continue
		}
		out[key] = [2]uint64{rx, tx}
		if len(out) >= 128 {
			break
		}
	}
	return out
}
func networkDelta(before, now monitorRaw) []MonitorNetwork {
	names := make([]string, 0, len(now.network))
	for name := range now.network {
		names = append(names, name)
	}
	sort.Strings(names)
	out := make([]MonitorNetwork, 0, len(names))
	for _, name := range names {
		n := now.network[name]
		v := MonitorNetwork{Name: name, RX: strconv.FormatUint(n[0], 10), TX: strconv.FormatUint(n[1], 10), Reason: "FIRST_SAMPLE"}
		old, ok := before.network[name]
		if ok && before.uptime != nil && now.uptime != nil {
			dt := *now.uptime - *before.uptime
			if dt <= 0 || dt > 300 || n[0] < old[0] || n[1] < old[1] {
				v.Reason = "COUNTER_RESET"
			} else {
				rx, tx := float64(n[0]-old[0])/dt, float64(n[1]-old[1])/dt
				v.RXRate = &rx
				v.TXRate = &tx
				v.Reason = ""
			}
		}
		out = append(out, v)
	}
	return out
}

var mountEscape = strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, `\`)

func localFS(fs string) bool {
	return member("ext2 ext3 ext4 xfs btrfs zfs f2fs overlay tmpfs ramfs vfat exfat ntfs ntfs3 iso9660 squashfs", fs)
}
func parseMounts(raw string) []MonitorDisk {
	out := []MonitorDisk{}
	seen := map[string]bool{}
	for _, line := range strings.Split(raw, "\n") {
		a, b, ok := strings.Cut(line, " - ")
		if !ok {
			continue
		}
		left, right := strings.Fields(a), strings.Fields(b)
		if len(left) < 6 || len(right) < 1 {
			continue
		}
		p := mountEscape.Replace(left[4])
		fs := right[0]
		if !valid(p) || seen[p] || !localFS(fs) {
			continue
		}
		seen[p] = true
		out = append(out, MonitorDisk{Mount: p, FS: fs, Reason: "UNAVAILABLE"})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Mount < out[j].Mount })
	return out[:min(32, len(out))]
}
func (s *Space) sampleDisks(f *sftp.Client) ([]MonitorDisk, string) {
	raw, e := readMetric(f, "/proc/self/mountinfo", 512<<10)
	if e != nil {
		return []MonitorDisk{}, "UNAVAILABLE"
	}
	disks := parseMounts(raw)
	if _, ok := f.HasExtension("statvfs@openssh.com"); !ok {
		return disks, "STATVFS_UNAVAILABLE"
	}
	for i := range disks {
		d := &disks[i]
		info, e := f.Stat(d.Mount)
		if e != nil {
			d.Reason = "DENIED"
			continue
		}
		meta := entry(d.Mount, info)
		mode := info.Mode().Perm()
		if !(fmt.Sprint(meta.UID) == s.uid && mode&0100 != 0) && mode&0001 == 0 {
			d.Reason = "DENIED"
			continue
		}
		st, e := f.StatVFS(d.Mount)
		if e != nil {
			continue
		}
		fr := st.Frsize
		if fr == 0 {
			fr = st.Bsize
		}
		if fr == 0 || st.Bfree > st.Blocks || st.Bavail > st.Blocks {
			continue
		}
		total, ok := multiply(st.Blocks, fr)
		used, uok := multiply(st.Blocks-st.Bfree, fr)
		avail, aok := multiply(st.Bavail, fr)
		if !ok || !uok || !aok {
			continue
		}
		d.Total = decimal(total)
		d.Used = decimal(used)
		d.Available = decimal(avail)
		d.Reason = ""
	}
	if len(disks) == 0 {
		return disks, "UNAVAILABLE"
	}
	return disks, ""
}

var thermalZone = regexp.MustCompile(`^thermal_zone[0-9]{1,5}$`)
var hwmonName = regexp.MustCompile(`^hwmon[0-9]{1,5}$`)
var tempInput = regexp.MustCompile(`^temp[0-9]{1,3}_input$`)

func parseTemperature(raw string) (float64, bool) {
	n, e := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
	return float64(n) / 1000, e == nil && n >= -100000 && n <= 200000
}
func sampleTemperature(ctx context.Context, f *sftp.Client) []MonitorTemperature {
	out := []MonitorTemperature{}
	add := func(label, p string) {
		if len(out) >= 16 || len(label) > 100 || ctx.Err() != nil {
			return
		}
		raw, e := readMetric(f, p, 128)
		if e == nil {
			if value, ok := parseTemperature(raw); ok {
				out = append(out, MonitorTemperature{label, value})
			}
		}
	}
	if entries, e := f.ReadDirContext(ctx, "/sys/class/thermal"); e == nil {
		for _, row := range entries[:min(32, len(entries))] {
			if thermalZone.MatchString(row.Name()) {
				dir := path.Join("/sys/class/thermal", row.Name())
				label, _ := readMetric(f, path.Join(dir, "type"), 100)
				add(strings.TrimSpace(label)+" "+row.Name(), path.Join(dir, "temp"))
			}
		}
	}
	if len(out) == 0 {
		if entries, e := f.ReadDirContext(ctx, "/sys/class/hwmon"); e == nil {
			for _, row := range entries[:min(16, len(entries))] {
				if !hwmonName.MatchString(row.Name()) {
					continue
				}
				dir := path.Join("/sys/class/hwmon", row.Name())
				label, _ := readMetric(f, path.Join(dir, "name"), 100)
				if files, e := f.ReadDirContext(ctx, dir); e == nil {
					for _, item := range files[:min(64, len(files))] {
						if tempInput.MatchString(item.Name()) {
							add(strings.TrimSpace(label)+" "+row.Name()+" "+item.Name(), path.Join(dir, item.Name()))
						}
					}
				}
			}
		}
	}
	return out
}
func (s *Space) monitor(ctx context.Context) (any, error) {
	s.monitorMu.Lock()
	defer s.monitorMu.Unlock()
	if e := ctx.Err(); e != nil {
		return nil, e
	}
	if time.Since(s.monitorAt) < time.Second && s.monitorSample.SampledAt != "" {
		return s.monitorSample, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	f, closeFS, e := s.open(ctx)
	if e != nil {
		return nil, e
	}
	defer closeFS()
	sample := MonitorSample{Source: "ssh-sftp:/proc+statvfs", CPUReason: "UNAVAILABLE", Memory: MonitorMemory{Reason: "UNAVAILABLE"}, Disks: []MonitorDisk{}, Network: []MonitorNetwork{}, NetworkReason: "UNAVAILABLE", UptimeReason: "UNAVAILABLE", Temperatures: []MonitorTemperature{}, TemperatureReason: "UNAVAILABLE"}
	var raw monitorRaw
	if p, e := readMetric(f, "/proc/stat", 512<<10); e == nil {
		raw.cpu = parseCPU(p)
		sample.CPU, sample.CPUReason = deltaCPU(s.monitorRaw.cpu, raw.cpu)
	}
	if p, e := readMetric(f, "/proc/meminfo", 64<<10); e == nil {
		sample.Memory = parseMemory(p)
	}
	if p, e := readMetric(f, "/proc/uptime", 256); e == nil {
		raw.uptime = parseUptime(p)
		sample.Uptime = raw.uptime
		if raw.uptime != nil {
			sample.UptimeReason = ""
		}
	}
	if p, e := readMetric(f, "/proc/net/dev", 256<<10); e == nil {
		raw.network = parseNetwork(p)
		sample.Network = networkDelta(s.monitorRaw, raw)
		if len(sample.Network) > 0 {
			sample.NetworkReason = ""
		}
	}
	sample.Disks, sample.DiskReason = s.sampleDisks(f)
	sample.Temperatures = sampleTemperature(ctx, f)
	if len(sample.Temperatures) > 0 {
		sample.TemperatureReason = ""
	}
	if e := ctx.Err(); e != nil {
		return nil, e
	}
	s.monitorAt = time.Now()
	sample.SampledAt = s.monitorAt.UTC().Format(time.RFC3339Nano)
	s.monitorRaw = raw
	s.monitorSample = sample
	return sample, nil
}
