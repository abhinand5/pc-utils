package main

import (
	"math"
	"strings"
	"testing"
	"time"
)

func full() *Sample {
	return &Sample{Hello: &Hello{version, "h", "AMD Ryzen 7 9800X3D 8-Core"}, Up: 4000,
		CPU: &CPU{Load: 3, Cores: make([]int, 16), Temp: 40}, Mem: &Mem{Total: 30 << 30, Avail: 6 << 30, SwapT: 30 << 30, SwapF: 27 << 30},
		GPU: &GPU{Name: "R9700", Busy: 50, Edge: 32, Hot: 33, MemT: 33, Watts: 11, Cap: 210, VUsed: 31 << 30, VTotal: 32 << 30},
		IO:  &IO{Temp: 35, If: "wlan0"}, Mid: &Mid{MHz: 5200, Fans: []int{900, 0}, ByCPU: []Proc{{1, "evil\x1b[2J\n名前", 200, 5 << 30}}},
		Model: &Models{List: []Model{{Name: "NemoChonk", State: "idle", Last: 115, Ctx: 4000, CtxMax: 262144}}},
		Slow:  &Slow{Used: 464 << 30, Size: 764 << 30}}
}

func TestParsers(t *testing.T) {
	a := parseStat([]byte("cpu  10 0 10 80 0 0 0 0 5 0\ncpu0 1 0 1 8 0 0 0 0 0 0\nintr 1"))
	b := parseStat([]byte("cpu  30 0 20 150 0 0 0 0 9 0\ncpu0 1 0 1 8 0 0 0 0 0 0\nintr 1"))
	if len(a) != 2 || busyPct(a[0], b[0]) != 30 || busyPct(a[1], b[1]) != 0 || busyPct(b[0], a[0]) != 0 {
		t.Fatal(a, b, busyPct(a[0], b[0]))
	}
	n, ticks, rss, ok := parseProcStat([]byte("12 (a) b (c) S 1 1 1 0 -1 0 0 0 0 0 7 8 0 0 20 0 1 0 5 100 42 9"))
	if !ok || n != "a) b (c" || ticks != 15 || rss != 42 {
		t.Fatal(n, ticks, rss, ok)
	}
	m := parseModels("[gpus.x]\nname = \"g\"\n[models.a]\nname = \"A (x)\" # c\nport = 8005 # hi\nmetrics = \"vllm\"\n[models.a.env]\nname=\"no\"\n[models.b]\nport=9")
	if len(m) != 2 || m[0] != (modelCfg{"A (x)", "vllm", 8005}) || m[1].port != 9 {
		t.Fatal(m)
	}
	p := []byte("# HELP x\nvllm:gen_total{m=\"a b\"} 5\nvllm:gen_total{m=\"b\"} 7.5\nvllm:gen_total_created 99\n")
	if promSum(p, "vllm:gen_total") != 12.5 {
		t.Fatal(promSum(p, "vllm:gen_total"))
	}
	var x Model
	if err := parseStrata([]byte(`{"engine":{"max_context":9},"live":{"state":"generating","queued":2,"phase":null,"tok_s":101.5,"prompt_tokens":3,"generated":4},"requests":[{"decode_tok_s":null}]}`), &x); err != nil ||
		x.State != "busy" || x.TokS != 101.5 || x.Ctx != 7 || x.Queued != 2 || x.Phase != "generating" {
		t.Fatal(x, err)
	}
	if parsePSI("some avg10=1.50 avg60=0\nfull avg10=9") != 1.5 {
		t.Fatal("psi")
	}
}

func TestEveryFrameFitsTheWindow(t *testing.T) {
	now := time.Now()
	for _, live := range []bool{true, false} {
		for _, empty := range []bool{true, false} {
			u := newUI("homepc")
			u.conn = connState{live: live, msg: strings.Repeat("long error ", 30)}
			if !empty {
				u.apply(full(), now)
			}
			for w := 1; w < 220; w += 3 {
				for h := 3; h < 90; h += 2 {
					v := u.view(w, h, now)
					if len(v) != h {
						t.Fatalf("%dx%d: %d lines", w, h, len(v))
					}
					for i, l := range v {
						if width(l) != w || strings.ContainsAny(l, "\n") || strings.Contains(l, "\x1b[2J") {
							t.Fatalf("%dx%d line %d width %d: %q", w, h, i, width(l), l)
						}
					}
				}
			}
		}
	}
}

func TestAlerts(t *testing.T) {
	u, now := newUI("x"), time.Now()
	step := func(f func(*Sample)) []alert {
		s := full()
		f(s)
		now = now.Add(time.Second)
		u.apply(s, now)
		return u.alerts
	}
	if a := step(func(s *Sample) {}); len(a) != 0 {
		t.Fatal(a)
	}
	hot := func(s *Sample) { s.GPU.Hot = 106; s.CPU.Temp = 86 }
	step(hot)
	if a := step(hot); len(a) != 0 {
		t.Fatal("spike alerted", a)
	}
	if a := step(hot); len(a) != 2 || !a[0].bad || a[0].text != "GPU hotspot hot: 106°C" || a[1].bad {
		t.Fatal(a)
	}
	if a := step(func(s *Sample) {}); len(a) != 0 {
		t.Fatal("did not clear", a)
	}
	bad := func(s *Sample) {
		s.Mem.Avail = 1 << 30
		s.Mid.Fans[0] = 0
		s.Model.List[0].State = "down"
		s.Slow.Failed = []string{"a.service"}
		s.Slow.Containers = []Container{{"r", "restarting", "Restarting (1)"}, {"ok", "exited", "Exited (0) 1 day"}, {"c", "exited", "Exited (1) 1 day"}}
	}
	step(bad)
	step(bad)
	if a := step(bad); len(a) != 6 {
		t.Fatal(a)
	}
}

func TestGraphAndGaps(t *testing.T) {
	g := graph([]float64{100, 100, math.NaN(), 0}, 2, 1)
	if strip(g[0]) != "⣿⢀" {
		t.Fatalf("%q", strip(g[0]))
	}
	u, now := newUI("x"), time.Now()
	u.apply(full(), now)
	u.apply(full(), now.Add(10*time.Second))
	if len(u.cpu) != 11 || !math.IsNaN(u.cpu[5]) {
		t.Fatal(len(u.cpu))
	}
}
