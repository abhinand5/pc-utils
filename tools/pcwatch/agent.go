package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

const (
	midEvery  = 5
	slowEvery = 30
	silence   = 30 * time.Second // exit if the dashboard goes quiet
)

// slurp reads a small kernel file with bare system calls. os.ReadFile also
// registers each file with Go's poller, which costs more than the read itself.
func slurp(p string) []byte {
	fd, err := syscall.Open(p, syscall.O_RDONLY|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil
	}
	defer syscall.Close(fd)
	b := make([]byte, 0, 256)
	for {
		if len(b) == cap(b) {
			b = append(make([]byte, 0, cap(b)*8), b...)
		}
		n, err := syscall.Read(fd, b[len(b):cap(b)])
		if err == syscall.EINTR {
			continue
		}
		if n <= 0 || err != nil {
			return b
		}
		b = b[:len(b)+n]
	}
}

func readStr(p string) string { return strings.TrimSpace(string(slurp(p))) }

func readNum(p string) float64 {
	v, _ := strconv.ParseFloat(readStr(p), 64)
	return v
}

// ---- parsers (pure, unit tested) ----

type cpuTick struct{ total, idle uint64 }

func parseStat(b []byte) []cpuTick { // [0] is the aggregate
	var out []cpuTick
	for _, l := range bytes.Split(b, []byte("\n")) {
		if !bytes.HasPrefix(l, []byte("cpu")) {
			break
		}
		var t cpuTick
		for i, f := range strings.Fields(string(l))[1:] {
			if i > 7 { // guest time is already inside user time
				break
			}
			v, _ := strconv.ParseUint(f, 10, 64)
			t.total += v
			if i == 3 || i == 4 {
				t.idle += v
			}
		}
		out = append(out, t)
	}
	return out
}

func busyPct(a, b cpuTick) float64 {
	if b.total <= a.total || b.idle < a.idle {
		return 0
	}
	dt := float64(b.total - a.total)
	return max(0, min(100, 100*(dt-float64(b.idle-a.idle))/dt))
}

func parseMeminfo(b []byte) Mem {
	var m Mem
	for _, l := range strings.Split(string(b), "\n") {
		f := strings.Fields(l)
		if len(f) < 2 {
			continue
		}
		v, _ := strconv.ParseUint(f[1], 10, 64)
		v *= 1024
		switch f[0] {
		case "MemTotal:":
			m.Total = v
		case "MemAvailable:":
			m.Avail = v
		case "SwapTotal:":
			m.SwapT = v
		case "SwapFree:":
			m.SwapF = v
		}
	}
	return m
}

func parsePSI(s string) float64 {
	for _, f := range strings.Fields(s) {
		if v, ok := strings.CutPrefix(f, "avg10="); ok {
			n, _ := strconv.ParseFloat(v, 64)
			return n
		}
	}
	return 0
}

// parseProcStat returns name, cpu ticks and resident pages.
func parseProcStat(b []byte) (string, uint64, uint64, bool) {
	i, j := bytes.IndexByte(b, '('), bytes.LastIndexByte(b, ')')
	if i < 0 || j < i {
		return "", 0, 0, false
	}
	f := strings.Fields(string(b[j+1:]))
	if len(f) < 22 {
		return "", 0, 0, false
	}
	u, _ := strconv.ParseUint(f[11], 10, 64)
	s, _ := strconv.ParseUint(f[12], 10, 64)
	r, _ := strconv.ParseUint(f[21], 10, 64)
	return string(b[i+1 : j]), u + s, r, true
}

type modelCfg struct {
	name, metrics string
	port          int
}

// parseModels reads just the few keys needed from modelctl's models.toml.
func parseModels(s string) []modelCfg {
	var out []modelCfg
	in := false
	for _, l := range strings.Split(s, "\n") {
		l = strings.TrimSpace(l)
		if strings.HasPrefix(l, "[") {
			sec := strings.Trim(strings.SplitN(l, "#", 2)[0], "[] ")
			if in = strings.HasPrefix(sec, "models.") && strings.Count(sec, ".") == 1; in {
				out = append(out, modelCfg{name: strings.TrimPrefix(sec, "models.")})
			}
			continue
		}
		k, v, ok := strings.Cut(l, "=")
		if !in || !ok {
			continue
		}
		v = strings.TrimSpace(v)
		if strings.HasPrefix(v, `"`) {
			if e := strings.Index(v[1:], `"`); e >= 0 {
				v = v[1 : e+1]
			}
		} else {
			v = strings.TrimSpace(strings.SplitN(v, "#", 2)[0])
		}
		m := &out[len(out)-1]
		switch strings.TrimSpace(k) {
		case "name":
			m.name = v
		case "port":
			m.port, _ = strconv.Atoi(v)
		case "metrics":
			m.metrics = v
		}
	}
	return out
}

func parseStrata(b []byte, m *Model) error {
	var d struct {
		Engine struct {
			MaxCtx int `json:"max_context"`
		}
		Live struct {
			State  string
			Phase  *string
			Queued int
			TokS   *float64 `json:"tok_s"`
			Prompt *int     `json:"prompt_tokens"`
			Gen    *int     `json:"generated"`
		}
		Requests []struct {
			TokS   *float64 `json:"decode_tok_s"`
			Prompt int      `json:"prompt_tokens"`
			Out    int      `json:"output_tokens"`
		}
	}
	if err := json.Unmarshal(b, &d); err != nil {
		return err
	}
	m.State, m.Queued, m.CtxMax = "idle", d.Live.Queued, d.Engine.MaxCtx
	if len(d.Requests) > 0 {
		r := d.Requests[0]
		m.Ctx = r.Prompt + r.Out
		if r.TokS != nil {
			m.Last = *r.TokS
		}
	}
	if d.Live.State != "idle" && d.Live.State != "" {
		m.State, m.Phase = "busy", d.Live.State
		if d.Live.Phase != nil && *d.Live.Phase != "" {
			m.Phase = *d.Live.Phase
		}
		if d.Live.TokS != nil {
			m.TokS = *d.Live.TokS
		}
		if d.Live.Prompt != nil {
			m.Ctx = *d.Live.Prompt
			if d.Live.Gen != nil {
				m.Ctx += *d.Live.Gen
			}
		}
	}
	return nil
}

func promSum(b []byte, name string) float64 {
	var sum float64
	for _, l := range strings.Split(string(b), "\n") {
		if rest, ok := strings.CutPrefix(l, name); ok && rest != "" && (rest[0] == '{' || rest[0] == ' ') {
			f := strings.Fields(l[strings.LastIndexByte(l, '}')+1:])
			if len(f) > 0 {
				v, _ := strconv.ParseFloat(f[len(f)-1], 64)
				sum += v
			}
		}
	}
	return sum
}

// ---- collector ----

type tokPoint struct {
	n float64
	t time.Time
}

type collector struct {
	k10, nvme, gpuDev, gpuHw string
	gpuName                  string
	gpuSlow                  GPU     // cap, total memory, fan: refreshed every 5s
	ssdTemp                  float64 // each read is a command to the drive
	gpuTemps                 map[string]string
	fans                     []string
	disks, freqs             []string
	netIf                    string
	models                   []modelCfg
	hc                       *http.Client
	docker                   *http.Client

	cpu            []cpuTick
	rd, wr, rx, tx uint64
	ioAt           time.Time
	procs          map[int]uint64
	procAt         time.Time
	toks           map[int]tokPoint
}

func newCollector() *collector {
	c := &collector{gpuTemps: map[string]string{}, procs: map[int]uint64{}, toks: map[int]tokPoint{}}
	hw, _ := filepath.Glob("/sys/class/hwmon/hwmon*")
	for _, h := range hw {
		switch readStr(h + "/name") {
		case "k10temp", "coretemp":
			c.k10 = h + "/temp1_input"
		case "nvme":
			if c.nvme == "" {
				c.nvme = h + "/temp1_input"
			}
		case "nct6687", "nct6775", "nct6798", "nct6799", "it8689":
			c.fans, _ = filepath.Glob(h + "/fan*_input")
			sort.Slice(c.fans, func(i, j int) bool {
				return len(c.fans[i]) < len(c.fans[j]) || len(c.fans[i]) == len(c.fans[j]) && c.fans[i] < c.fans[j]
			})
		}
	}
	// The discrete GPU is the AMD card with the most memory.
	var best float64
	cards, _ := filepath.Glob("/sys/class/drm/card[0-9]/device/mem_info_vram_total")
	for _, p := range cards {
		if v := readNum(p); v > best {
			best, c.gpuDev = v, filepath.Dir(p)
		}
	}
	if c.gpuDev != "" {
		if h, _ := filepath.Glob(c.gpuDev + "/hwmon/hwmon*"); len(h) > 0 {
			c.gpuHw = h[0]
			ls, _ := filepath.Glob(c.gpuHw + "/temp*_label")
			for _, l := range ls {
				c.gpuTemps[readStr(l)] = strings.TrimSuffix(l, "_label") + "_input"
			}
		}
		c.gpuName = map[string]string{"0x7551": "R9700", "0x7550": "RX 9070"}[readStr(c.gpuDev+"/device")]
		if c.gpuName == "" {
			c.gpuName = "AMD"
		}
	}
	bl, _ := filepath.Glob("/sys/block/*/device")
	for _, b := range bl {
		c.disks = append(c.disks, filepath.Dir(b)+"/stat")
	}
	c.freqs, _ = filepath.Glob("/sys/devices/system/cpu/cpu[0-9]*/cpufreq/scaling_cur_freq")
	c.netIf = defaultIf()
	home, _ := os.UserHomeDir()
	c.models = parseModels(readStr(home + "/.config/modelctl/models.toml"))
	c.hc = &http.Client{Timeout: 3 * time.Second}
	c.docker = &http.Client{Timeout: 4 * time.Second, Transport: &http.Transport{
		DisableKeepAlives: true,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", "/var/run/docker.sock")
		}}}
	return c
}

func (c *collector) fast(s *Sample) {
	s.Up, _ = strconv.ParseFloat(strings.SplitN(readStr("/proc/uptime"), " ", 2)[0], 64)

	now := parseStat(slurp("/proc/stat"))
	cpu := &CPU{Temp: readNum(c.k10) / 1000}
	for i, t := range now {
		if i >= len(c.cpu) {
			break
		}
		p := busyPct(c.cpu[i], t)
		if i == 0 {
			cpu.Load = round1(p)
		} else {
			cpu.Cores = append(cpu.Cores, int(p+.5))
		}
	}
	c.cpu, s.CPU = now, cpu

	m := parseMeminfo(slurp("/proc/meminfo"))
	m.Stalled = parsePSI(readStr("/proc/pressure/memory"))
	s.Mem = &m

	s.GPU = c.gpu()
	s.IO = c.io()
}

// refresh rereads values that change slowly or cost more to read.
func (c *collector) refresh() {
	c.ssdTemp = round1(readNum(c.nvme) / 1000)
	st := readStr(c.gpuDev + "/power/runtime_status")
	if c.gpuDev == "" || st == "suspended" || st == "suspending" {
		return
	}
	c.gpuSlow.VTotal = uint64(readNum(c.gpuDev + "/mem_info_vram_total"))
	c.gpuSlow.Cap = readNum(c.gpuHw+"/power1_cap") / 1e6
	c.gpuSlow.Fan = int(readNum(c.gpuHw + "/fan1_input"))
}

func (c *collector) gpu() *GPU {
	if c.gpuDev == "" {
		return nil
	}
	g := &GPU{Name: c.gpuName}
	// Reading sensors would wake a suspended card, so check first.
	if st := readStr(c.gpuDev + "/power/runtime_status"); st == "suspended" || st == "suspending" {
		g.Asleep = true
		return g
	}
	g.Busy = readNum(c.gpuDev + "/gpu_busy_percent")
	g.VUsed = uint64(readNum(c.gpuDev + "/mem_info_vram_used"))
	g.VTotal, g.Cap, g.Fan = c.gpuSlow.VTotal, c.gpuSlow.Cap, c.gpuSlow.Fan
	g.Edge = readNum(c.gpuTemps["edge"]) / 1000
	g.Hot = readNum(c.gpuTemps["junction"]) / 1000
	g.MemT = readNum(c.gpuTemps["mem"]) / 1000
	g.Watts = readNum(c.gpuHw+"/power1_average") / 1e6
	if g.Watts == 0 { // integrated GPUs only report this one
		g.Watts = readNum(c.gpuHw+"/power1_input") / 1e6
	}
	if g.Hot == 0 { // no hotspot sensor
		g.Hot = g.Edge
	}
	g.SCLK = readNum(c.gpuHw+"/freq1_input") / 1e6
	g.MCLK = readNum(c.gpuHw+"/freq2_input") / 1e6
	return g
}

func defaultIf() string {
	for _, l := range strings.Split(readStr("/proc/net/route"), "\n") {
		if f := strings.Fields(l); len(f) > 1 && f[1] == "00000000" {
			return f[0]
		}
	}
	return ""
}

func rate(prev, cur uint64, secs float64) float64 {
	if prev == 0 || cur < prev || secs <= 0 {
		return 0
	}
	return float64(int64(float64(cur-prev) / secs))
}

func (c *collector) io() *IO {
	var rd, wr uint64
	for _, p := range c.disks {
		if f := strings.Fields(readStr(p)); len(f) > 6 {
			r, _ := strconv.ParseUint(f[2], 10, 64)
			w, _ := strconv.ParseUint(f[6], 10, 64)
			rd, wr = rd+r*512, wr+w*512
		}
	}
	o := &IO{Temp: c.ssdTemp, If: c.netIf}
	st := "/sys/class/net/" + o.If + "/statistics/"
	rx, tx := uint64(readNum(st+"rx_bytes")), uint64(readNum(st+"tx_bytes"))
	now := time.Now()
	dt := now.Sub(c.ioAt).Seconds()
	o.Read, o.Write = rate(c.rd, rd, dt), rate(c.wr, wr, dt)
	o.Rx, o.Tx = rate(c.rx, rx, dt), rate(c.tx, tx, dt)
	c.rd, c.wr, c.rx, c.tx, c.ioAt = rd, wr, rx, tx, now
	return o
}

func (c *collector) mid() *Mid {
	o := &Mid{}
	if n := defaultIf(); n != c.netIf {
		c.netIf, c.rx, c.tx = n, 0, 0 // new interface, new counters
	}
	for _, f := range c.freqs {
		o.MHz = max(o.MHz, readNum(f)/1000)
	}
	o.MHz = float64(int(o.MHz))
	for _, f := range c.fans {
		o.Fans = append(o.Fans, int(readNum(f)))
	}
	d, err := os.Open("/proc")
	if err != nil {
		return o
	}
	names, _ := d.Readdirnames(-1)
	d.Close()
	now := time.Now()
	dt := now.Sub(c.procAt).Seconds()
	next := make(map[int]uint64, len(c.procs))
	page := uint64(os.Getpagesize())
	buf := make([]byte, 1024)
	var ps []Proc
	for _, n := range names {
		pid, err := strconv.Atoi(n)
		if err != nil {
			continue
		}
		fd, err := syscall.Open("/proc/"+n+"/stat", syscall.O_RDONLY|syscall.O_CLOEXEC, 0)
		if err != nil {
			continue
		}
		k, _ := syscall.Read(fd, buf)
		syscall.Close(fd)
		if k <= 0 {
			continue
		}
		name, ticks, rss, ok := parseProcStat(buf[:k])
		if !ok {
			continue
		}
		o.NProcs++
		next[pid] = ticks
		p := Proc{Pid: pid, Name: name, RSS: rss * page}
		if old, seen := c.procs[pid]; seen && ticks >= old && dt > 0 {
			p.CPU = round1(float64(ticks-old) / dt) // 100 ticks/s, so ticks/s is % of one core
		}
		if p.CPU > 0 || p.RSS > 0 {
			ps = append(ps, p)
		}
	}
	c.procs, c.procAt = next, now
	top := func(less func(a, b Proc) bool) []Proc {
		sort.Slice(ps, func(i, j int) bool { return less(ps[i], ps[j]) })
		return append([]Proc(nil), ps[:min(20, len(ps))]...)
	}
	o.ByCPU = top(func(a, b Proc) bool { return a.CPU > b.CPU || a.CPU == b.CPU && a.RSS > b.RSS })
	o.ByMem = top(func(a, b Proc) bool { return a.RSS > b.RSS })
	return o
}

func (c *collector) model() *Models {
	out := &Models{List: []Model{}}
	for _, mc := range c.models {
		if mc.port == 0 {
			continue
		}
		addr := fmt.Sprintf("127.0.0.1:%d", mc.port)
		conn, err := net.DialTimeout("tcp", addr, time.Second)
		if err != nil {
			delete(c.toks, mc.port)
			continue // not started
		}
		conn.Close()
		m := Model{Name: mc.name, State: "down"}
		path := "/metrics"
		if mc.metrics != "strata" && mc.metrics != "vllm" {
			path = "/health"
		}
		resp, err := c.hc.Get("http://" + addr + path)
		if err == nil {
			b, rerr := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
			resp.Body.Close()
			if rerr == nil && resp.StatusCode == 200 {
				switch mc.metrics {
				case "strata":
					if parseStrata(b, &m) != nil {
						m.State = "up"
					}
				case "vllm":
					m.State = "idle"
					m.Queued = int(promSum(b, "vllm:num_requests_waiting"))
					if promSum(b, "vllm:num_requests_running") > 0 {
						m.State = "busy"
					}
					n, now := promSum(b, "vllm:generation_tokens_total"), time.Now()
					if p, ok := c.toks[mc.port]; ok && n > p.n {
						m.TokS = round1((n - p.n) / now.Sub(p.t).Seconds())
					}
					c.toks[mc.port] = tokPoint{n, now}
				default:
					m.State = "up"
				}
			}
		}
		out.List = append(out.List, m)
	}
	return out
}

func (c *collector) slow() *Slow {
	o := &Slow{}
	var fs syscall.Statfs_t
	if syscall.Statfs("/", &fs) == nil {
		bs := uint64(fs.Bsize)
		o.Size, o.Used = fs.Blocks*bs, (fs.Blocks-fs.Bfree)*bs
	}
	if r, err := c.docker.Get("http://docker/containers/json?all=1"); err == nil {
		var l []struct {
			Names         []string
			State, Status string
		}
		if json.NewDecoder(r.Body).Decode(&l) == nil {
			for _, x := range l {
				if len(x.Names) > 0 {
					o.Containers = append(o.Containers, Container{strings.TrimPrefix(x.Names[0], "/"), x.State, x.Status})
				}
			}
		}
		r.Body.Close()
	}
	for _, a := range [][]string{{"--system"}, {"--user"}} {
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		b, _ := exec.CommandContext(ctx, "systemctl", append(a, "--failed", "--no-legend", "--plain", "--no-pager")...).Output()
		cancel()
		for _, l := range strings.Split(string(b), "\n") {
			if f := strings.Fields(l); len(f) > 0 {
				o.Failed = append(o.Failed, f[0])
			}
		}
	}
	return o
}

func round1(v float64) float64 { return float64(int64(v*10+.5)) / 10 }

// runAgent streams samples until stdin closes, the dashboard goes silent, or
// n samples were written (n > 0, for checks by hand).
func runAgent(n int) {
	runtime.GOMAXPROCS(1)
	debug.SetGCPercent(50)
	syscall.Setpriority(syscall.PRIO_PROCESS, 0, 10)

	var mu sync.Mutex
	enc := json.NewEncoder(os.Stdout)
	emit := func(s *Sample) {
		mu.Lock()
		defer mu.Unlock()
		if enc.Encode(s) != nil {
			os.Exit(0)
		}
	}
	if n == 0 {
		var heard atomic.Int64
		heard.Store(time.Now().UnixNano())
		go func() {
			in := bufio.NewScanner(os.Stdin)
			for in.Scan() {
				heard.Store(time.Now().UnixNano())
				if id, _ := strconv.Atoi(in.Text()); id > 0 {
					go emit(&Sample{Pong: id}) // never block the reader
				}
			}
			os.Exit(0)
		}()
		go func() {
			for range time.Tick(5 * time.Second) {
				if time.Since(time.Unix(0, heard.Load())) > silence {
					os.Exit(0)
				}
			}
		}()
	}

	c := newCollector()
	host, _ := os.Hostname()
	name := ""
	for _, l := range strings.Split(readStr("/proc/cpuinfo"), "\n") {
		if k, v, ok := strings.Cut(l, ":"); ok && strings.TrimSpace(k) == "model name" {
			name = strings.TrimSpace(v)
			break
		}
	}
	emit(&Sample{Hello: &Hello{version, host, name}})
	c.fast(&Sample{}) // prime the counters
	c.mid()

	// Slower sources run on their own so they can never stall the live numbers.
	var model atomic.Pointer[Models]
	var slow atomic.Pointer[Slow]
	go func() {
		for {
			m := c.model()
			model.Store(m)
			d := midEvery * time.Second
			for _, x := range m.List {
				if x.State == "busy" {
					d = 2 * time.Second
				}
			}
			time.Sleep(d)
		}
	}()
	go func() {
		for {
			slow.Store(c.slow())
			time.Sleep(slowEvery * time.Second)
		}
	}()

	i := 0
	for range time.Tick(time.Second) {
		i++
		s := &Sample{}
		if i%midEvery == 1 {
			c.refresh()
		}
		c.fast(s)
		if i%midEvery == 1 {
			s.Mid = c.mid()
		}
		s.Model, s.Slow = model.Swap(nil), slow.Swap(nil)
		emit(s)
		if i == n {
			return
		}
	}
}
