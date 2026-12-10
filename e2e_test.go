package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// テストはビルドしたバイナリを、一時ディレクトリを XDG_RUNTIME_DIR と
// XDG_CONFIG_HOME にして実行する（利用者の本物の hooks.d を実行しないため）。
var bin string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "progctl-test-bin-")
	if err != nil {
		panic(err)
	}
	bin = filepath.Join(dir, "progctl")
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		panic(fmt.Sprintf("build: %v\n%s", err, out))
	}
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

type env struct {
	t      *testing.T
	dir    string // XDG_RUNTIME_DIR
	config string // XDG_CONFIG_HOME
}

func newEnv(t *testing.T) *env {
	t.Helper()
	return &env{t: t, dir: t.TempDir(), config: t.TempDir()}
}

// environ は progctl に渡す環境変数を返す。
func (e *env) environ() []string {
	return append(os.Environ(),
		"XDG_RUNTIME_DIR="+e.dir,
		"XDG_CONFIG_HOME="+e.config,
		"PROGCTL_NO_HOOKS=",
	)
}

// run は progctl を実行し、stdout と終了コードを返す。
func (e *env) run(args ...string) (string, int) {
	e.t.Helper()
	cmd := exec.Command(bin, args...)
	cmd.Env = e.environ()
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	var ee *exec.ExitError
	switch {
	case err == nil:
		return stdout.String(), 0
	case errors.As(err, &ee):
		if stderr.Len() == 0 {
			e.t.Errorf("progctl %v: exit %d without stderr", args, ee.ExitCode())
		}
		return stdout.String(), ee.ExitCode()
	default:
		e.t.Fatalf("progctl %v: %v", args, err)
		return "", -1
	}
}

// ok は progctl を実行し、成功することを確かめて stdout を返す。
func (e *env) ok(args ...string) string {
	e.t.Helper()
	out, code := e.run(args...)
	if code != 0 {
		e.t.Fatalf("progctl %v: exit %d", args, code)
	}
	return out
}

func (e *env) code(want int, args ...string) {
	e.t.Helper()
	if _, code := e.run(args...); code != want {
		e.t.Errorf("progctl %v: exit %d, want %d", args, code, want)
	}
}

type record struct {
	ID         string   `json:"id"`
	Label      string   `json:"label"`
	State      string   `json:"state"`
	Done       int64    `json:"done"`
	Total      *int64   `json:"total"`
	Unit       string   `json:"unit"`
	Percentage *float64 `json:"percentage"`
	PID        *int     `json:"pid"`
	Message    *string  `json:"message"`
	StartedAt  string   `json:"started_at"`
	UpdatedAt  string   `json:"updated_at"`
	FinishedAt *string  `json:"finished_at"`
}

func (e *env) get(id string) record {
	e.t.Helper()
	var r record
	if err := json.Unmarshal([]byte(e.ok("get", id, "--json")), &r); err != nil {
		e.t.Fatal(err)
	}
	return r
}

func (e *env) list(args ...string) []record {
	e.t.Helper()
	var rs []record
	if err := json.Unmarshal([]byte(e.ok(append([]string{"list", "--json"}, args...)...)), &rs); err != nil {
		e.t.Fatal(err)
	}
	return rs
}

func (e *env) start(args ...string) string {
	e.t.Helper()
	return strings.TrimSpace(e.ok(append([]string{"start"}, args...)...))
}

func TestFlow(t *testing.T) {
	e := newEnv(t)
	id := e.start("--label", "download", "--total", "4", "--unit", "files")
	if len(id) != 8 {
		t.Fatalf("auto id = %q", id)
	}

	e.ok("update", id, "--done", "1")
	e.ok("update", id, "--inc", "2", "--message", "c.zip")
	r := e.get(id)
	if r.State != "running" || r.Done != 3 || *r.Percentage != 75 || *r.Message != "c.zip" || r.PID != nil {
		t.Errorf("after update: %+v", r)
	}

	e.ok("finish", id)
	r = e.get(id)
	if r.State != "ok" || r.FinishedAt == nil || *r.Message != "c.zip" {
		t.Errorf("after finish: %+v", r)
	}
	if got := e.list(); len(got) != 0 {
		t.Errorf("list without --all = %+v", got)
	}
	if got := e.list("--all"); len(got) != 1 || got[0].ID != id {
		t.Errorf("list --all = %+v", got)
	}
	if line := e.ok("get", id); line != id+"  ok  3/4 files (75.0%)  download  c.zip\n" {
		t.Errorf("human output = %q", line)
	}
}

func TestUnknownTotalAndLateTotal(t *testing.T) {
	e := newEnv(t)
	id := e.start("--label", "x", "--id", "job-1")
	r := e.get(id)
	if id != "job-1" || r.Total != nil || r.Percentage != nil || r.Unit != "items" {
		t.Errorf("unknown total: %+v", r)
	}
	e.ok("update", id, "--done", "30", "--total", "20")
	if r := e.get(id); *r.Total != 20 || *r.Percentage != 100 {
		t.Errorf("late total: %+v", r)
	}
}

func TestConcurrentInc(t *testing.T) {
	e := newEnv(t)
	id := e.start("--label", "parallel")
	var wg sync.WaitGroup
	for range 10 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 100 {
				e.ok("update", id, "--inc", "1")
			}
		}()
	}
	wg.Wait()
	if r := e.get(id); r.Done != 1000 {
		t.Errorf("done = %d, want 1000", r.Done)
	}
}

func TestStale(t *testing.T) {
	for _, reap := range []bool{true, false} {
		t.Run(fmt.Sprintf("reap=%v", reap), func(t *testing.T) {
			e := newEnv(t)
			cmd := exec.Command("sleep", "60")
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			pid := fmt.Sprint(cmd.Process.Pid)
			// 登録してから pid を後で設定する流れ（nohup … & の後に $! を渡す）
			id := e.start("--label", "worker")
			e.ok("update", id, "--pid", pid)
			if got := e.list(); len(got) != 1 || got[0].State != "running" {
				t.Fatalf("before kill: %+v", got)
			}

			cmd.Process.Kill()
			if reap {
				cmd.Wait()
			} else {
				// 回収しない子プロセスはゾンビになる。kill がすぐには反映されないので待つ。
				defer cmd.Wait()
			}
			var got []record
			for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
				if got = e.list(); len(got) == 1 && got[0].State == "stale" {
					break
				}
			}
			if len(got) != 1 || got[0].State != "stale" {
				t.Fatalf("after kill: %+v", got)
			}
			if line := e.ok("list"); !strings.Contains(line, "  stale  ") {
				t.Errorf("human list = %q", line)
			}
			// stale の記録も finish できる
			e.ok("finish", id, "--status", "fail")
			if r := e.get(id); r.State != "fail" {
				t.Errorf("finish stale: %+v", r)
			}
		})
	}
}

func TestPIDReuse(t *testing.T) {
	e := newEnv(t)
	id := e.start("--label", "self", "--pid", fmt.Sprint(os.Getpid()))
	if r := e.get(id); r.State != "running" {
		t.Fatalf("own pid: %+v", r)
	}
	// 同じ pid の別のプロセスに見せかけるため、記録された開始時刻を書き換える。
	path := filepath.Join(e.dir, "progctl", id+".json")
	var raw map[string]any
	data, _ := os.ReadFile(path)
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatal(err)
	}
	raw["pid_start"] = raw["pid_start"].(float64) + 1
	data, _ = json.Marshal(raw)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if r := e.get(id); r.State != "stale" {
		t.Errorf("reused pid: %+v", r)
	}
}

func TestDeadPIDAtRegistration(t *testing.T) {
	e := newEnv(t)
	cmd := exec.Command("true")
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	id := e.start("--label", "gone", "--pid", fmt.Sprint(cmd.Process.Pid))
	if r := e.get(id); r.State != "stale" {
		t.Errorf("dead pid at start: %+v", r)
	}
}

func TestClean(t *testing.T) {
	e := newEnv(t)
	running := e.start("--label", "running")
	done := e.start("--label", "done")
	failed := e.start("--label", "failed")
	e.ok("finish", done)
	e.ok("finish", failed, "--status", "fail")

	if out := e.ok("clean", "--older-than", "1h"); out != "" {
		t.Errorf("clean --older-than 1h removed %q", out)
	}
	if got := e.list("--all"); len(got) != 3 {
		t.Errorf("after clean --older-than: %+v", got)
	}
	e.ok("clean")
	if got := e.list("--all"); len(got) != 1 || got[0].ID != running {
		t.Errorf("after clean: %+v", got)
	}
}

func TestErrors(t *testing.T) {
	e := newEnv(t)
	id := e.start("--label", "x", "--id", "dup")
	e.ok("finish", id)

	e.code(1, "update", id, "--inc", "1")             // 終わった記録の更新
	e.code(1, "finish", id)                           // 終わった記録の finish
	e.code(1, "start", "--label", "x", "--id", "dup") // 既にある id
	e.code(3, "get", "nope")
	e.code(3, "update", "nope", "--inc", "1")
	e.code(2, "start", "--label", "x", "--id", "../x")
	e.code(2, "get", "../x")
	e.code(2, "start")                                  // --label がない
	e.code(2, "start", "--label", "x", "--total", "-1") // 負の値
	e.code(2, "start", "--label", "x", "--pid", "0")
	e.code(2, "update", id) // 何も指定していない
	e.code(2, "update", id, "--done", "1", "--inc", "1")
	e.code(2, "finish", id, "--status", "maybe")
	e.code(2, "clean", "--older-than", "soon")
	e.code(2, "get")
	e.code(2, "frobnicate")
}

func TestParseDuration(t *testing.T) {
	for in, want := range map[string]time.Duration{
		"30m":   30 * time.Minute,
		"7d":    7 * 24 * time.Hour,
		"1d12h": 36 * time.Hour,
	} {
		if got, err := parseDuration(in); err != nil || got != want {
			t.Errorf("parseDuration(%q) = %v, %v", in, got, err)
		}
	}
	for _, in := range []string{"", "d", "-1h", "1x", "-1d"} {
		if _, err := parseDuration(in); err == nil {
			t.Errorf("parseDuration(%q) succeeded", in)
		}
	}
}

func TestHumanBytes(t *testing.T) {
	for n, want := range map[int64]string{
		0:          "0 B",
		1023:       "1023 B",
		1536:       "1.5 KiB",
		1288490189: "1.2 GiB",
	} {
		if got := humanBytes(n); got != want {
			t.Errorf("humanBytes(%d) = %q, want %q", n, got, want)
		}
	}
}
