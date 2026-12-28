package main

import (
	"fmt"
	"math"
	"strings"
	"time"
)

const keep = 1200

type alert struct {
	bad  bool // red rather than amber
	text string
}

type ui struct {
	host    string
	s       Sample // latest value of every section
	cpu     []float64
	gpu     []float64
	cpuT    []float64
	gpuT    []float64
	conn    connState
	rtt     time.Duration
	at      time.Time // when the last sample arrived
	paused  bool
	byMem   bool
	over    map[string]int
	fanSeen map[int]bool
	alerts  []alert
}

func newUI(host string) *ui {
	return &ui{host: host, conn: connState{msg: "connecting"}, over: map[string]int{}, fanSeen: map[int]bool{}}
}

func push(h []float64, gap int, v float64) []float64 {
	for ; gap > 0; gap-- {
		h = append(h, math.NaN())
	}
	h = append(h, v)
	if len(h) > keep {
		h = append(h[:0], h[len(h)-keep:]...)
	}
	return h
}

func (u *ui) apply(n *Sample, now time.Time) {
	if n.Hello != nil {
		u.s.Hello = n.Hello
	}
	if n.CPU == nil {
		return
	}
	gap := 0
	if !u.at.IsZero() {
		gap = max(0, min(keep, int(now.Sub(u.at).Seconds()+.5)-1))
		if gap < 3 { // ordinary jitter
			gap = 0
		}
	}
	u.at = now
	u.s.Up, u.s.CPU, u.s.Mem, u.s.GPU, u.s.IO = n.Up, n.CPU, n.Mem, n.GPU, n.IO
	if n.Mid != nil {
		u.s.Mid = n.Mid
	}
	if n.Model != nil {
		u.s.Model = n.Model
	}
	if n.Slow != nil {
		u.s.Slow = n.Slow
	}
	u.cpu = push(u.cpu, gap, n.CPU.Load)
	g, t := math.NaN(), math.NaN()
	if n.GPU != nil && !n.GPU.Asleep {
		g, t = n.GPU.Busy, n.GPU.Hot-20
	}
	u.gpu = push(u.gpu, gap, g)
	// Temperature graphs span 20 to 100 degrees.
	u.gpuT = push(u.gpuT, gap, t/80*100)
	u.cpuT = push(u.cpuT, gap, (n.CPU.Temp-20)/80*100)
	u.alerts = u.check(n.Mid != nil)
}

// limits: amber and red points for each reading.
var limits = map[string][2]float64{
	"CPU": {85, 92}, "GPU hotspot": {90, 105}, "GPU memory": {90, 102}, "SSD": {70, 85},
}

func (u *ui) tempColor(k string, v float64) rgb {
	l := limits[k]
	switch {
	case v >= l[1]:
		return red
	case v >= l[0]:
		return amber
	}
	return green
}

func (u *ui) check(fans bool) []alert {
	var reds, ambers []alert
	add := func(bad bool, f string, a ...any) {
		if x := (alert{bad, fmt.Sprintf(f, a...)}); bad {
			reds = append(reds, x)
		} else {
			ambers = append(ambers, x)
		}
	}
	held := func(k string, on bool) bool { // must last 3 samples, so spikes stay quiet
		if !on {
			u.over[k] = 0
			return false
		}
		u.over[k]++
		return u.over[k] >= 3
	}
	temp := func(k string, v float64) {
		l := limits[k]
		hi, lo := held(k+"!", v >= l[1]), held(k, v >= l[0])
		if hi || lo {
			add(hi, "%s hot: %.0f°C", k, v)
		}
	}
	s := &u.s
	temp("CPU", s.CPU.Temp)
	if g := s.GPU; g != nil && !g.Asleep {
		temp("GPU hotspot", g.Hot)
		temp("GPU memory", g.MemT)
	}
	if s.IO != nil {
		temp("SSD", s.IO.Temp)
	}
	if m := s.Mem; m != nil {
		a := gib(m.Avail)
		hi, lo := held("ram!", a < 2), held("ram", a < 4)
		if hi || lo {
			add(hi, "RAM low: %.1fG free", a)
		}
		if held("psi", m.Stalled >= 10) {
			add(false, "memory pressure %.0f%%", m.Stalled)
		}
	}
	if s.Mid != nil {
		for i, f := range s.Mid.Fans {
			if f > 300 {
				u.fanSeen[i] = true
			}
			k := fmt.Sprint("fan", i)
			if fans { // count only fresh readings
				if f == 0 && u.fanSeen[i] {
					u.over[k]++
				} else {
					u.over[k] = 0
				}
			}
			if u.over[k] >= 2 {
				add(true, "fan %d stopped", i+1)
			}
		}
	}
	if s.Model != nil {
		for _, m := range s.Model.List {
			if m.State == "down" {
				add(true, "%s not responding", clean(m.Name))
			}
		}
	}
	if d := s.Slow; d != nil {
		if d.Size > 0 {
			if p := pct(d.Used, d.Size); p >= 90 {
				add(p >= 95, "disk %.0f%% full", p)
			}
		}
		for _, f := range d.Failed {
			add(true, "%s failed", clean(f))
		}
		for _, c := range d.Containers {
			if why := trouble(c); why != "" {
				add(false, "%s %s", clean(c.Name), why)
			}
		}
	}
	return append(reds, ambers...)
}

// trouble explains a container problem; a deliberate stop is not one.
func trouble(c Container) string {
	switch {
	case c.State == "restarting":
		return "keeps restarting"
	case c.State == "dead":
		return "is dead"
	case strings.Contains(c.Status, "(unhealthy)"):
		return "is unhealthy"
	case c.State == "exited" && !strings.HasPrefix(c.Status, "Exited (0)") &&
		!strings.HasPrefix(c.Status, "Exited (137)") && !strings.HasPrefix(c.Status, "Exited (143)"):
		return "crashed"
	}
	return ""
}

func pct(a, b uint64) float64 {
	if b == 0 {
		return 0
	}
	return 100 * float64(a) / float64(b)
}

func label(s string) string { return fg(dim, s) }

func deg(c rgb, v float64) string {
	if v == 0 {
		return fg(dim, "--")
	}
	return fg(c, fmt.Sprintf("%.0f°", v))
}

// bar is "name ■■■■ value".
func bar(name string, p float64, val string, w int) string {
	return label(fit(name, 5)) + meter(p, w-6-width(val)) + " " + val
}

// graphs stacks load over temperature, or shows only load in a short box.
func graphs(load, temp []float64, w, h int) []string {
	if h < 5 {
		return graph(load, w, h)
	}
	th := max(2, h/3)
	out := graph(load, w-5, h-th)
	for i := range out {
		out[i] = "     " + out[i]
	}
	out[0] = label("load ") + out[0][5:]
	t := graph(temp, w-5, th)
	for i := range t {
		t[i] = "     " + t[i]
	}
	t[0] = label("temp ") + t[0][5:]
	return append(out, t...)
}

func (u *ui) cpuBox(w, h int) []string {
	c := u.s.CPU
	mhz := ""
	if u.s.Mid != nil {
		mhz = fmt.Sprintf("%.1f GHz", u.s.Mid.MHz/1000)
	}
	l := graphs(u.cpu, u.cpuT, w-4, h-4)
	l = append(l, spread(bold(heat(c.Load), fmt.Sprintf("%3.0f%%", c.Load))+"  "+fg(text, mhz),
		label("temp ")+deg(u.tempColor("CPU", c.Temp), c.Temp), w-4),
		label("cores ")+spark(c.Cores))
	name := "cpu"
	if u.s.Hello != nil {
		for _, f := range strings.Fields(clean(u.s.Hello.CPU)) {
			if len(f) > 3 && f[0] >= '0' && f[0] <= '9' {
				name = "cpu " + f
				break
			}
		}
	}
	return box(name, "", cCPU, l, w, h)
}

func (u *ui) memBox(w, h int) []string {
	m := u.s.Mem
	used, sw := m.Total-m.Avail, m.SwapT-m.SwapF
	free := green
	if gib(m.Avail) < 2 {
		free = red
	} else if gib(m.Avail) < 4 {
		free = amber
	}
	return box("memory", fg(free, fmt.Sprintf("%.1fG free", gib(m.Avail))), cMem, []string{
		bar("ram", pct(used, m.Total), fg(text, fmt.Sprintf("%4.1f/%.0fG", gib(used), gib(m.Total))), w-4),
		bar("swap", pct(sw, m.SwapT), fg(text, fmt.Sprintf("%4.1f/%.0fG", gib(sw), gib(m.SwapT))), w-4),
	}, w, h)
}

func (u *ui) gpuBox(w, h int) []string {
	g := u.s.GPU
	if g == nil {
		return box("gpu", "", cGPU, []string{label("no AMD GPU found")}, w, h)
	}
	name := "gpu " + clean(g.Name)
	if g.Asleep {
		return box(name, "", cGPU, []string{label("asleep (not woken to read it)")}, w, h)
	}
	limit := ""
	if g.Cap > 0 {
		limit = label(fmt.Sprintf("/%.0fW", g.Cap))
	}
	vram := size(float64(g.VUsed)) + "/" + size(float64(g.VTotal))
	if gib(g.VTotal) >= 4 {
		vram = fmt.Sprintf("%.1f/%.0fG", gib(g.VUsed), gib(g.VTotal))
	}
	l := graphs(u.gpu, u.gpuT, w-4, h-5)
	l = append(l,
		spread(bold(heat(g.Busy), fmt.Sprintf("%3.0f%%", g.Busy))+"  "+fg(heat(100*g.Watts/max(1, g.Cap)), fmt.Sprintf("%.0fW", g.Watts))+limit,
			label("fan ")+fg(text, fmt.Sprint(g.Fan)), w-4),
		spread(label("edge ")+deg(u.tempColor("GPU hotspot", g.Edge), g.Edge)+label(" hot ")+deg(u.tempColor("GPU hotspot", g.Hot), g.Hot)+
			label(" mem ")+deg(u.tempColor("GPU memory", g.MemT), g.MemT),
			fg(text, fmt.Sprintf("%.0f/%.0f", g.SCLK, g.MCLK))+label(" MHz"), w-4),
		bar("vram", pct(g.VUsed, g.VTotal), fg(text, vram), w-4))
	return box(name, "", cGPU, l, w, h)
}

func (u *ui) modelBox(w, h int) []string {
	var l []string
	switch {
	case u.s.Model == nil:
		l = []string{label("checking…")}
	case len(u.s.Model.List) == 0:
		l = []string{label("no model running")}
	default:
		for _, m := range u.s.Model.List {
			c, st := green, m.State
			switch m.State {
			case "busy":
				c = blue
				if m.Phase != "" {
					st = clean(m.Phase)
				}
			case "down":
				c, st = red, "not responding"
			}
			l = append(l, spread(fg(white, clean(m.Name)), " "+fg(c, "● "+st), w-4))
			var p []string
			if m.TokS > 0 {
				p = append(p, bold(blue, fmt.Sprintf("%.0f tok/s", m.TokS)))
			} else if m.Last > 0 {
				p = append(p, label("last ")+fg(text, fmt.Sprintf("%.0f tok/s", m.Last)))
			}
			if m.CtxMax > 0 {
				p = append(p, label("ctx ")+fg(text, fmt.Sprintf("%dK/%dK", (m.Ctx+512)/1024, m.CtxMax/1024)))
			}
			if m.Queued > 0 {
				p = append(p, fg(amber, fmt.Sprintf("%d queued", m.Queued)))
			}
			if len(p) > 0 {
				l = append(l, strings.Join(p, "  "))
			}
		}
	}
	return box("model", "", cModel, l, w, h)
}

func (u *ui) ioBox(w, h int) []string {
	o := u.s.IO
	arrows := func(a, b string, x, y float64) string {
		return label(a+" ") + fg(text, fmt.Sprintf("%5s", size(x))) + label("  "+b+" ") + fg(text, fmt.Sprintf("%5s", size(y)))
	}
	l := []string{spread(label("ssd  ")+arrows("read", "write", o.Read, o.Write), deg(u.tempColor("SSD", o.Temp), o.Temp), w-4)}
	if d := u.s.Slow; d != nil {
		l = append(l, bar("disk", pct(d.Used, d.Size), fg(text, fmt.Sprintf("%.0f/%.0fG", gib(d.Used), gib(d.Size))), w-4))
	} else {
		l = append(l, label("disk checking…"))
	}
	return box("disk & net", "", cNet, append(l, spread(label("net  ")+arrows("down", "up  ", o.Rx, o.Tx), label(clean(o.If)), w-4)), w, h)
}

func (u *ui) sysBox(w, h int) []string {
	var l []string
	for _, a := range u.alerts {
		c := amber
		if a.bad {
			c = red
		}
		l = append(l, fg(c, "▲ "+a.text))
	}
	ok := "all clear"
	if u.s.Slow == nil {
		ok = "checking services…"
	}
	if len(l) == 0 {
		l = []string{fg(green, "● ") + fg(text, ok)}
	}
	room := h - 3 // keep the last line for fans
	if len(l) > room {
		more := len(l) - room + 1
		l = append(l[:max(0, room-1)], fg(red, fmt.Sprintf("▲ and %d more", more)))
	}
	for len(l) < room {
		l = append(l, "")
	}
	if m := u.s.Mid; m != nil {
		var f []string
		for _, r := range m.Fans {
			if r > 0 {
				f = append(f, fmt.Sprint(r))
			}
		}
		l = append(l, label("fans ")+fg(text, strings.Join(f, " ")))
	}
	run := ""
	if d := u.s.Slow; d != nil && len(d.Containers) > 0 {
		n := 0
		for _, c := range d.Containers {
			if c.State == "running" {
				n++
			}
		}
		run = label(fmt.Sprintf("%d containers up", n))
	}
	return box("alerts", run, cProc, l, w, h)
}

func (u *ui) procBox(w, h int) []string {
	m := u.s.Mid
	if m == nil {
		return box("processes", "", cProc, []string{label("checking…")}, w, h)
	}
	list, by := m.ByCPU, "by cpu"
	if u.byMem {
		list, by = m.ByMem, "by memory"
	}
	l := []string{spread(label("name"), label("  cpu    mem"), w-4)}
	for _, p := range list {
		l = append(l, spread(fg(text, clean(p.Name)), fg(heat(p.CPU), fmt.Sprintf("%4.0f%%", p.CPU))+fg(text, fmt.Sprintf("%7s", size(float64(p.RSS)))), w-4))
	}
	return box("processes", label(by), cProc, l, w, h)
}

func span(d time.Duration) string {
	switch s := int(d.Seconds()); {
	case s < 60:
		return fmt.Sprintf("%ds", s)
	case s < 3600:
		return fmt.Sprintf("%dm%02ds", s/60, s%60)
	case s < 86400:
		return fmt.Sprintf("%dh%02dm", s/3600, s/60%60)
	default:
		return fmt.Sprintf("%dd%02dh", s/86400, s/3600%24)
	}
}

func (u *ui) header(w int, now time.Time, stale bool) string {
	name := u.host
	if name == "" {
		name = "this machine"
	}
	l := " " + bold(white, clean(name)) + "  "
	switch {
	case u.paused:
		l += fg(amber, "‖ paused")
	case !u.conn.live:
		l += fg(red, "● offline ")
		if d := time.Until(u.conn.retry); d > 0 {
			l += label(fmt.Sprintf("retry %ds · ", int(d.Seconds())+1))
		}
		l += fg(text, u.conn.msg)
	case stale:
		l += fg(amber, "● waiting for data")
	default:
		l += fg(green, "● live")
		if u.rtt > 0 {
			l += label(fmt.Sprintf(" %dms", u.rtt.Milliseconds()))
		}
	}
	r := ""
	if !u.at.IsZero() {
		if stale {
			r = fg(amber, "data "+span(now.Sub(u.at))+" old ")
		} else {
			r = label("up " + span(time.Duration(u.s.Up)*time.Second) + " ")
			if n := len(u.alerts); n > 0 {
				c := amber
				if u.alerts[0].bad {
					c = red
				}
				r = fg(c, fmt.Sprintf("▲ %d  ", n)) + r
			}
		}
	}
	return spread(l, r, w)
}

// view returns exactly h lines, each exactly w cells wide.
func (u *ui) view(w, h int, now time.Time) []string {
	stale := !u.conn.live || now.Sub(u.at) > 4*time.Second
	if u.paused {
		stale = false
	}
	out := []string{u.header(w, now, stale)}
	body := h - 2
	var b []string
	switch {
	case w < 40 || h < 12:
		b = []string{fg(amber, " window too small")}
	case u.s.CPU == nil:
		b = []string{"", label("  waiting for the first reading…")}
	case w >= 80 && h >= 24:
		lw := w / 2
		rw := w - lw
		extra := body - 22
		ch := 8 + extra/3
		left := append(u.cpuBox(lw, ch), u.memBox(lw, 4)...)
		left = append(left, u.procBox(lw, body-ch-4)...)
		sys := 4 + min(3, extra/4)
		mod := 4
		if u.s.Model != nil && len(u.s.Model.List) > 1 && extra >= 6 {
			mod = 6
		}
		right := u.gpuBox(rw, body-mod-5-sys)
		right = append(right, u.modelBox(rw, mod)...)
		right = append(right, u.ioBox(rw, 5)...)
		right = append(right, u.sysBox(rw, sys)...)
		for i := range left {
			b = append(b, left[i]+right[i])
		}
	default: // one column, most important first; whatever does not fit is dropped
		for _, f := range []struct {
			draw func(int, int) []string
			h    int
		}{{u.sysBox, 4}, {u.gpuBox, 7}, {u.cpuBox, 6}, {u.memBox, 4}, {u.modelBox, 4}, {u.ioBox, 5}, {u.procBox, 99}} {
			room := body - len(b)
			if f.h == 99 && room >= 5 {
				b = append(b, f.draw(w, room)...)
			} else if f.h <= room {
				b = append(b, f.draw(w, f.h)...)
			}
		}
	}
	for i := 0; i < body; i++ {
		l := ""
		if i < len(b) {
			l = b[i]
		}
		l = fit(l, w)
		if stale && u.s.CPU != nil {
			l = fg(dim, strip(l))
		}
		out = append(out, l)
	}
	key := func(k, d string) string { return fg(white, k) + label(" "+d+"   ") }
	return append(out, fit(" "+key("q", "quit")+key("space", "pause")+key("s", "sort")+key("r", "reconnect"), w))
}
