// pcwatch: a light btop-style monitor for a remote PC over SSH.
package main

import (
	"fmt"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/term"
)

const usage = `pcwatch [host]     watch a PC over SSH (default: $PCWATCH_HOST or homepc)
pcwatch --local    watch this machine
pcwatch agent [n]  print readings as JSON (used over SSH; n = stop after n)

keys: q quit, space pause, s sort processes by cpu/memory, r reconnect
`

func main() {
	host := os.Getenv("PCWATCH_HOST")
	if host == "" {
		host = "homepc"
	}
	if len(os.Args) > 1 {
		switch a := os.Args[1]; {
		case a == "agent":
			n := 0
			if len(os.Args) > 2 {
				n, _ = strconv.Atoi(os.Args[2])
			}
			runAgent(n)
			return
		case a == "--local":
			host = ""
		case strings.HasPrefix(a, "-"):
			fmt.Print(usage)
			return
		default:
			host = a
		}
	}
	if err := runUI(host); err != nil {
		fmt.Fprintln(os.Stderr, "pcwatch:", err)
		os.Exit(1)
	}
}

func runUI(host string) error {
	fd := int(os.Stdin.Fd())
	if !term.IsTerminal(fd) || !term.IsTerminal(int(os.Stdout.Fd())) {
		return fmt.Errorf("needs a terminal")
	}
	old, err := term.MakeRaw(fd)
	if err != nil {
		return err
	}
	os.Stdout.WriteString("\x1b[?1049h\x1b[?25l\x1b[2J")
	defer func() {
		os.Stdout.WriteString("\x1b[0m\x1b[?25h\x1b[?1049l")
		term.Restore(fd, old)
	}()

	ev := make(chan event, 16)
	stop, kick, done := make(chan struct{}), make(chan struct{}, 1), make(chan struct{})
	go func() { connect(host, ev, stop, kick); close(done) }()
	defer func() { // let the SSH child finish, but never hang on exit
		close(stop)
		t := time.After(2 * time.Second)
		for {
			select {
			case <-ev:
			case <-done:
				return
			case <-t:
				return
			}
		}
	}()

	keys := make(chan byte, 16)
	go func() {
		b := make([]byte, 64)
		for {
			n, err := os.Stdin.Read(b)
			if err != nil {
				keys <- 'q'
				return
			}
			if b[0] == 0x1b { // arrow keys and the like
				continue
			}
			for _, k := range b[:n] {
				keys <- k
			}
		}
	}()
	sig := make(chan os.Signal, 4)
	signal.Notify(sig, syscall.SIGWINCH, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGINT)
	tick := time.NewTicker(time.Second)
	defer tick.Stop()

	u := newUI(host)
	var shown []string
	lastW, lastH := 0, 0
	draw := func() {
		w, h, err := term.GetSize(int(os.Stdout.Fd()))
		if err != nil || w < 1 || h < 3 {
			return
		}
		var b strings.Builder
		b.WriteString("\x1b[?2026h") // draw the frame in one go
		if w != lastW || h != lastH {
			b.WriteString("\x1b[2J")
			shown, lastW, lastH = nil, w, h
		}
		v := u.view(w, h, time.Now())
		for i, l := range v {
			if i >= len(shown) || shown[i] != l {
				fmt.Fprintf(&b, "\x1b[%d;1H%s\x1b[0m", i+1, l)
			}
		}
		b.WriteString("\x1b[?2026l")
		os.Stdout.WriteString(b.String())
		shown = v
	}
	draw()
	for {
		select {
		case e := <-ev:
			switch {
			case e.conn != nil:
				u.conn = *e.conn
				u.conn.msg = clean(u.conn.msg)
				if !e.conn.live {
					u.rtt = 0
				}
				if !u.paused {
					draw()
				}
			case e.sample != nil:
				if !u.paused {
					u.apply(e.sample, time.Now())
					draw()
				}
			default:
				u.rtt = e.rtt
			}
		case k := <-keys:
			switch k {
			case 'q', 'Q', 3:
				return nil
			case ' ', 'p':
				u.paused = !u.paused
			case 's':
				u.byMem = !u.byMem
			case 'r':
				select {
				case kick <- struct{}{}:
				default:
				}
			}
			draw()
		case s := <-sig:
			if s != syscall.SIGWINCH {
				return nil
			}
			draw()
		case <-tick.C: // keeps ages and countdowns moving with no data
			if !u.paused && (!u.conn.live || time.Since(u.at) > 3*time.Second) {
				draw()
			}
		}
	}
}
