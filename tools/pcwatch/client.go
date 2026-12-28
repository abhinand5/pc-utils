package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"
)

const deadAfter = 12 * time.Second // no data for this long: drop and redial

type event struct {
	sample *Sample
	rtt    time.Duration
	conn   *connState
}

type connState struct {
	live  bool
	msg   string
	retry time.Time
}

type tail struct {
	mu sync.Mutex
	b  []byte
}

func (t *tail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.b = append(t.b, p...)
	if len(t.b) > 4096 {
		t.b = t.b[len(t.b)-4096:]
	}
	return len(p), nil
}

func (t *tail) last() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, l := range bytes.Split(t.b, []byte("\n")) {
		if s := clean(strings.TrimSpace(string(l))); s != "" {
			return s
		}
	}
	return ""
}

func command(host string) *exec.Cmd {
	if host == "" {
		self, err := os.Executable()
		if err != nil {
			self = os.Args[0]
		}
		return exec.Command(self, "agent")
	}
	return exec.Command("ssh", "-T", "-o", "BatchMode=yes", "-o", "ConnectTimeout=8",
		"-o", "ServerAliveInterval=5", "-o", "ServerAliveCountMax=3", "-o", "ControlPath=none",
		"--", host, "exec ~/.local/bin/pcwatch agent")
}

// session runs one connection and returns why it ended.
func session(host string, ev chan<- event, stop, kick <-chan struct{}) (string, bool) {
	cmd := command(host)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	errs := &tail{}
	cmd.Stderr = errs
	in, _ := cmd.StdinPipe()
	out, err := cmd.StdoutPipe()
	if err == nil {
		err = cmd.Start()
	}
	if err != nil {
		return err.Error(), false
	}
	lines := make(chan *Sample)
	quit := make(chan struct{})
	go func() {
		defer close(lines)
		sc := bufio.NewScanner(out)
		sc.Buffer(nil, 1<<20)
		for sc.Scan() {
			s := &Sample{}
			if json.Unmarshal(sc.Bytes(), s) != nil {
				continue
			}
			select {
			case lines <- s:
			case <-quit:
				return
			}
		}
	}()
	finish := func() error {
		close(quit)
		in.Close()
		cmd.Process.Kill()
		return cmd.Wait()
	}

	got, id := false, 0
	var sent time.Time
	ping := func() {
		id++
		sent = time.Now()
		go fmt.Fprintln(in, id)
	}
	ping()
	beat := time.NewTicker(5 * time.Second)
	defer beat.Stop()
	dead := time.NewTimer(deadAfter + 8*time.Second) // first data may need a handshake
	defer dead.Stop()
	for {
		select {
		case <-stop:
			finish()
			return "", got
		case <-kick:
			finish()
			return "reconnecting", got
		case <-beat.C:
			ping()
		case <-dead.C:
			finish()
			return "no data from the PC", got
		case s, ok := <-lines:
			if !ok {
				in.Close()
				err := cmd.Wait()
				var ee *exec.ExitError
				if errors.As(err, &ee) && (ee.ExitCode() == 127 || ee.ExitCode() == 126) {
					return "collector missing: ~/.local/bin/pcwatch on the PC", got
				}
				if m := errs.last(); m != "" {
					return m, got
				}
				return "connection closed", got
			}
			dead.Reset(deadAfter)
			if s.Pong > 0 {
				// The first reply also waited for the collector to start.
				if s.Pong == id && id > 1 {
					ev <- event{rtt: time.Since(sent)}
				}
				continue
			}
			if !got {
				got = true
				ping()
				ev <- event{conn: &connState{live: true}}
			}
			ev <- event{sample: s}
		}
	}
}

func connect(host string, ev chan<- event, stop, kick <-chan struct{}) {
	wait := time.Second
	for {
		msg, got := session(host, ev, stop, kick)
		select {
		case <-stop:
			return
		default:
		}
		if got {
			wait = time.Second
		}
		ev <- event{conn: &connState{msg: msg, retry: time.Now().Add(wait)}}
		select {
		case <-stop:
			return
		case <-kick:
			wait = time.Second
		case <-time.After(wait):
			wait = min(wait*2, 15*time.Second)
		}
	}
}
