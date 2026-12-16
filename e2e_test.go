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
	dir    string   // XDG_RUNTIME_DIR
	config string   // XDG_CONFIG_HOME
	extra  []string // 追加の環境変数
}

func newEnv(t *testing.T) *env {
	t.Helper()
	return &env{t: t, dir: t.TempDir(), config: t.TempDir()}
}

// environ は progctl に渡す環境変数を返す。
func (e *env) environ() []string {
	return append(append(os.Environ(),
		"XDG_RUNTIME_DIR="+e.dir,
		"XDG_CONFIG_HOME="+e.config,
		"PROGCTL_NO_HOOKS=",
		"PROGCTL_NOTE=", // 実行する人の環境のメモをテストに持ち込まない
	), e.extra...)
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
	if code != exitOK {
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
	ETASeconds *int64   `json:"eta_seconds"`
	PID        *int     `json:"pid"`
	Message    *string  `json:"message"`
	StartedAt  string   `json:"started_at"`
	UpdatedAt  string   `json:"updated_at"`
	FinishedAt *string  `json:"finished_at"`
}

// show はポインタの指す値を表示用の文字列にする。nil なら "null"。
func show[T any](p *T) string {
	if p == nil {
		return "null"
	}
	return fmt.Sprintf("%v", *p)
}

// recordPath は id の記録ファイルのパスを返す。
func (e *env) recordPath(id string) string {
	return filepath.Join(e.dir, "progctl", id+".json")
}

func (e *env) get(id string) record {
	e.t.Helper()
	var r record
	if err := json.Unmarshal([]byte(e.ok("get", id, "--json")), &r); err != nil {
		e.t.Fatal(err)
	}
	return r
}

// getBrief は get --json の出力から cwd と note を除いたものを返す。
// list / wait / フックに渡す記録はこの形になる。
func (e *env) getBrief(id string) string {
	e.t.Helper()
	out := e.ok("get", id, "--json")
	i := strings.Index(out, `,"cwd":`)
	if i < 0 {
		e.t.Fatalf("get --json has no cwd: %q", out)
	}
	return out[:i] + "}\n"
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
	if r.State != "running" {
		t.Errorf("after update: state = %q, want running", r.State)
	}
	if r.Done != 3 {
		t.Errorf("after update: done = %d, want 3", r.Done)
	}
	if r.Percentage == nil || *r.Percentage != 75 {
		t.Errorf("after update: percentage = %s, want 75", show(r.Percentage))
	}
	if r.Message == nil || *r.Message != "c.zip" {
		t.Errorf("after update: message = %s, want c.zip", show(r.Message))
	}
	if r.PID != nil {
		t.Errorf("after update: pid = %d, want null", *r.PID)
	}

	e.ok("finish", id)
	r = e.get(id)
	if r.State != "ok" {
		t.Errorf("after finish: state = %q, want ok", r.State)
	}
	if r.FinishedAt == nil {
		t.Errorf("after finish: finished_at = null")
	}
	if r.Message == nil || *r.Message != "c.zip" {
		t.Errorf("after finish: message = %s, want c.zip", show(r.Message))
	}
	if got := e.list(); len(got) != 0 {
		t.Errorf("list without --all = %+v", got)
	}
	if got := e.list("--all"); len(got) != 1 || got[0].ID != id {
		t.Errorf("list --all = %+v", got)
	}
	if line := e.ok("get", id); !strings.HasPrefix(line, id+"  ok  3/4 files (75.0%)  download  c.zip\n") {
		t.Errorf("human output = %q", line)
	}
}

func TestUnknownTotalAndLateTotal(t *testing.T) {
	e := newEnv(t)
	id := e.start("--label", "x", "--id", "job-1")
	r := e.get(id)
	if id != "job-1" {
		t.Errorf("unknown total: id = %q, want job-1", id)
	}
	if r.Total != nil {
		t.Errorf("unknown total: total = %d, want null", *r.Total)
	}
	if r.Percentage != nil {
		t.Errorf("unknown total: percentage = %v, want null", *r.Percentage)
	}
	if r.Unit != "items" {
		t.Errorf("unknown total: unit = %q, want items", r.Unit)
	}
	e.ok("update", id, "--done", "30", "--total", "20")
	if r := e.get(id); *r.Total != 20 || *r.Percentage != 100 {
		t.Errorf("late total: %+v", r)
	}
}

func TestETA(t *testing.T) {
	e := newEnv(t)
	id := e.start("--label", "eta", "--total", "4", "--unit", "files")
	e.ok("update", id, "--done", "1")

	// 開始を 100 秒前にずらす。1 件に 100 秒かかったので、残り 3 件で約 300 秒。
	path := e.recordPath(id)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatal(err)
	}
	if raw["eta_seconds"] != nil {
		t.Errorf("file: eta_seconds = %v, want null", raw["eta_seconds"])
	}
	raw["started_at"] = time.Now().UTC().Add(-100 * time.Second).Format(time.RFC3339)
	if data, err = json.Marshal(raw); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}

	// 秒への切り捨てと実行時間の分だけ、経過は 99〜102 秒くらいに揺れる。
	r := e.get(id)
	if r.ETASeconds == nil || *r.ETASeconds < 297 || *r.ETASeconds > 306 {
		t.Errorf("running: eta_seconds = %s, want about 300", show(r.ETASeconds))
	}
	if line := e.ok("get", id); !strings.Contains(line, "1/4 files (25.0%, ETA 5m0") {
		t.Errorf("human output = %q", line)
	}

	e.ok("finish", id)
	if r := e.get(id); r.ETASeconds != nil {
		t.Errorf("after finish: eta_seconds = %d, want null", *r.ETASeconds)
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
			eventually(5*time.Second, func() bool {
				got = e.list()
				return len(got) == 1 && got[0].State == "stale"
			})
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
	path := e.recordPath(id)
	var raw map[string]any
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatal(err)
	}
	raw["pid_start"] = raw["pid_start"].(float64) + 1
	if data, err = json.Marshal(raw); err != nil {
		t.Fatal(err)
	}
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

	e.code(exitError, "update", id, "--inc", "1")             // 終わった記録の更新
	e.code(exitError, "finish", id)                           // 終わった記録の finish
	e.code(exitError, "start", "--label", "x", "--id", "dup") // 既にある id
	e.code(exitNotFound, "get", "nope")
	e.code(exitNotFound, "update", "nope", "--inc", "1")
	e.code(exitUsage, "start", "--label", "x", "--id", "../x")
	e.code(exitUsage, "get", "../x")
	e.code(exitUsage, "start")                                  // --label がない
	e.code(exitUsage, "start", "--label", "x", "--total", "-1") // 負の値
	e.code(exitUsage, "start", "--label", "x", "--pid", "0")
	e.code(exitUsage, "update", id) // 何も指定していない
	e.code(exitUsage, "update", id, "--done", "1", "--inc", "1")
	e.code(exitUsage, "finish", id, "--status", "maybe")
	e.code(exitUsage, "clean", "--older-than", "soon")
	e.code(exitUsage, "get")
	e.code(exitUsage, "frobnicate")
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

func TestHumanSeconds(t *testing.T) {
	for n, want := range map[int64]string{
		0:    "0s",
		45:   "45s",
		245:  "4m05s",
		3600: "1h00m",
		7380: "2h03m",
	} {
		if got := humanSeconds(n); got != want {
			t.Errorf("humanSeconds(%d) = %q, want %q", n, got, want)
		}
	}
}

// detail は get --json のうち、get だけが出す項目。
type detail struct {
	Cwd  *string `json:"cwd"`
	Note *string `json:"note"`
}

func (e *env) detail(id string) detail {
	e.t.Helper()
	var d detail
	if err := json.Unmarshal([]byte(e.ok("get", id, "--json")), &d); err != nil {
		e.t.Fatal(err)
	}
	return d
}

func TestNote(t *testing.T) {
	e := newEnv(t)
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}

	// メモなし: note は null、cwd は start を実行したディレクトリ
	plain := e.start("--label", "plain")
	if d := e.detail(plain); d.Note != nil || d.Cwd == nil || *d.Cwd != wd {
		t.Errorf("plain: cwd = %s, note = %s, want %s and null", show(d.Cwd), show(d.Note), wd)
	}
	if got, want := e.ok("get", plain), plain+"  running  0 items  plain\n  cwd: "+wd+"\n"; got != want {
		t.Errorf("plain: human output = %q, want %q", got, want)
	}

	// --note: 複数行のメモが JSON でそのまま残り、人間向けの出力では字下げされる
	id := e.start("--label", "job", "--note", "first\nsecond")
	if d := e.detail(id); d.Note == nil || *d.Note != "first\nsecond" {
		t.Errorf("--note: note = %s", show(d.Note))
	}
	if got, want := e.ok("get", id), id+"  running  0 items  job\n  cwd: "+wd+"\n  note: first\n        second\n"; got != want {
		t.Errorf("--note: human output = %q, want %q", got, want)
	}

	// cwd と note を出すのは get だけ
	for name, out := range map[string]string{
		"list":        e.ok("list"),
		"list --json": e.ok("list", "--json"),
		"wait":        first(e.run("wait", id, "--timeout", "0")),
		"wait --json": first(e.run("wait", id, "--timeout", "0", "--json")),
	} {
		if strings.Contains(out, "first") || strings.Contains(out, "cwd") || strings.Contains(out, "note") {
			t.Errorf("%s shows the detail: %q", name, out)
		}
	}

	// update --note は置き換え。他の項目は変えない。空文字列ならメモを消す
	e.ok("update", id, "--note", "replaced")
	if d := e.detail(id); d.Note == nil || *d.Note != "replaced" || d.Cwd == nil || *d.Cwd != wd {
		t.Errorf("update --note: cwd = %s, note = %s", show(d.Cwd), show(d.Note))
	}
	e.ok("update", id, "--inc", "1")
	if d := e.detail(id); d.Note == nil || *d.Note != "replaced" {
		t.Errorf("update --inc changed the note: %s", show(d.Note))
	}
	e.ok("update", id, "--note", "")
	if d := e.detail(id); d.Note != nil {
		t.Errorf("update --note \"\": note = %s, want null", show(d.Note))
	}

	// 終わった作業のメモは残り、変更はできない
	e.ok("update", id, "--note", "kept")
	e.ok("finish", id)
	e.code(exitError, "update", id, "--note", "late")
	if d := e.detail(id); d.Note == nil || *d.Note != "kept" {
		t.Errorf("after finish: note = %s, want kept", show(d.Note))
	}
}

// first は 2 つの戻り値のうち 1 つ目を返す（終了コードを見ない呼び出し用）。
func first(out string, _ int) string { return out }

func TestNoteEnv(t *testing.T) {
	e := newEnv(t)
	e.extra = []string{"PROGCTL_NOTE=from-env"}

	// --note がなければ PROGCTL_NOTE を使う
	id := e.start("--label", "env")
	if d := e.detail(id); d.Note == nil || *d.Note != "from-env" {
		t.Errorf("env: note = %s, want from-env", show(d.Note))
	}
	// --note があればそちらを使う。空文字列ならメモなし
	id = e.start("--label", "flag", "--note", "from-flag")
	if d := e.detail(id); d.Note == nil || *d.Note != "from-flag" {
		t.Errorf("flag: note = %s, want from-flag", show(d.Note))
	}
	id = e.start("--label", "empty", "--note", "")
	if d := e.detail(id); d.Note != nil {
		t.Errorf("empty flag: note = %s, want null", show(d.Note))
	}
	// update は PROGCTL_NOTE を読まない
	id = e.start("--label", "update", "--note", "original")
	e.ok("update", id, "--inc", "1")
	if d := e.detail(id); d.Note == nil || *d.Note != "original" {
		t.Errorf("update: note = %s, want original", show(d.Note))
	}
}

// cwd と note がない記録（0.2.0 以前のもの）も読めて、更新もできる。
func TestRecordWithoutDetail(t *testing.T) {
	e := newEnv(t)
	id := e.start("--label", "old")
	old := `{"id":"` + id + `","label":"old","state":"running","done":0,"total":null,"unit":"items","percentage":null,"eta_seconds":null,"pid":null,"pid_start":null,"message":null,"started_at":"2026-12-10T20:28:36Z","updated_at":"2026-12-10T20:28:36Z","finished_at":null}`
	if err := os.WriteFile(e.recordPath(id), []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := e.ok("get", id, "--json"); !strings.HasSuffix(got, `,"cwd":null,"note":null}`+"\n") {
		t.Errorf("get --json = %q", got)
	}
	if got, want := e.ok("get", id), id+"  running  0 items  old\n"; got != want {
		t.Errorf("human output = %q, want %q", got, want)
	}
	e.ok("update", id, "--note", "added")
	if d := e.detail(id); d.Cwd != nil || d.Note == nil || *d.Note != "added" {
		t.Errorf("after update: cwd = %s, note = %s", show(d.Cwd), show(d.Note))
	}
}

// hook は hooks.d に実行可能なスクリプトを置く。
func (e *env) hook(name, script string) {
	e.t.Helper()
	dir := filepath.Join(e.config, "progctl", "hooks.d")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		e.t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+script), 0o755); err != nil {
		e.t.Fatal(err)
	}
}

// eventually は cond が true を返すまで、timeout を上限に 20ms ごとに呼び直す。
// 期限内に true になったかを返す。
func eventually(timeout time.Duration, cond func() bool) bool {
	for deadline := time.Now().Add(timeout); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if cond() {
			return true
		}
	}
	return false
}

// waitFile は path ができるまでポーリングで待ち、中身を返す。
func waitFile(t *testing.T, path string) string {
	t.Helper()
	var data []byte
	created := eventually(10*time.Second, func() bool {
		var err error
		data, err = os.ReadFile(path)
		return err == nil
	})
	if !created {
		t.Fatalf("%s was not created", path)
	}
	return string(data)
}

func TestHooks(t *testing.T) {
	e := newEnv(t)
	out := t.TempDir()
	// 途中まで書いたファイルを読まないよう、書き終えてから mv する。
	e.hook("10-record", fmt.Sprintf(`f=%s/$PROGCTL_EVENT-$PROGCTL_ID
{ echo "$PROGCTL_EVENT $PROGCTL_ID $PROGCTL_STATE"; cat; } > "$f.tmp" && mv "$f.tmp" "$f"
`, out))
	// 名前順に 1 つずつ実行されること
	e.hook("20-order-a", fmt.Sprintf("echo a >> %s/order-$PROGCTL_EVENT-$PROGCTL_ID\n", out))
	e.hook("30-order-b", fmt.Sprintf(`f=%s/order-$PROGCTL_EVENT-$PROGCTL_ID
echo b >> "$f" && mv "$f" "$f.done"
`, out))
	// 実行できないファイルとディレクトリは無視する
	hooksDir := filepath.Join(e.config, "progctl", "hooks.d")
	if err := os.WriteFile(filepath.Join(hooksDir, "00-noexec"), []byte("#!/bin/sh\nexit 0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(hooksDir, "05-dir"), 0o755); err != nil {
		t.Fatal(err)
	}

	id := e.start("--label", "hooked", "--total", "2")
	afterStart := e.getBrief(id)
	if got, want := waitFile(t, filepath.Join(out, "start-"+id)), "start "+id+" running\n"+afterStart; got != want {
		t.Errorf("start hook got %q, want %q", got, want)
	}
	if got := waitFile(t, filepath.Join(out, "order-start-"+id+".done")); got != "a\nb\n" {
		t.Errorf("hook order = %q", got)
	}

	e.ok("update", id, "--inc", "1", "--message", "a.zip")
	afterUpdate := e.getBrief(id)
	if got, want := waitFile(t, filepath.Join(out, "update-"+id)), "update "+id+" running\n"+afterUpdate; got != want {
		t.Errorf("update hook got %q, want %q", got, want)
	}

	e.ok("finish", id, "--status", "fail")
	afterFinish := e.getBrief(id)
	if got, want := waitFile(t, filepath.Join(out, "finish-"+id)), "finish "+id+" fail\n"+afterFinish; got != want {
		t.Errorf("finish hook got %q, want %q", got, want)
	}

	// clean では削除前の記録を渡す
	e.ok("clean")
	if got, want := waitFile(t, filepath.Join(out, "clean-"+id)), "clean "+id+" fail\n"+afterFinish; got != want {
		t.Errorf("clean hook got %q, want %q", got, want)
	}
	// 後始末の前に、各イベントで最後に動くフックが終わるのを待つ
	for _, ev := range []string{"update", "finish", "clean"} {
		waitFile(t, filepath.Join(out, "order-"+ev+"-"+id+".done"))
	}

	// PROGCTL_NO_HOOKS=1 ならフックを実行しない。後からフックを有効にした
	// 作業の通知を待ってから、無効にした作業の通知がないことを確かめる。
	quiet := &env{t: t, dir: e.dir, config: e.config, extra: []string{"PROGCTL_NO_HOOKS=1"}}
	q := quiet.start("--label", "quiet")
	loud := e.start("--label", "loud")
	waitFile(t, filepath.Join(out, "order-start-"+loud+".done"))
	if _, err := os.Stat(filepath.Join(out, "start-"+q)); err == nil {
		t.Errorf("hook ran with PROGCTL_NO_HOOKS=1")
	}
}

func TestHooksDoNotBlock(t *testing.T) {
	e := newEnv(t)
	out := t.TempDir()
	e.hook("10-fail", "echo noise; echo noise >&2; exit 1\n")
	e.hook("20-slow", "sleep 2\n")
	e.hook("30-last", fmt.Sprintf("cat > %s/$PROGCTL_EVENT.tmp && mv %s/$PROGCTL_EVENT.tmp %s/$PROGCTL_EVENT\n", out, out, out))

	begin := time.Now()
	id := e.start("--label", "x")
	e.ok("update", id, "--inc", "1")
	e.ok("finish", id)
	e.code(exitError, "finish", id) // フックがあっても既存のエラーの終了コードは変わらない
	if elapsed := time.Since(begin); elapsed > time.Second {
		t.Errorf("commands took %v with a slow hook", elapsed)
	}
	if line := e.ok("get", id); !strings.HasPrefix(line, id+"  ok  ") {
		t.Errorf("get = %q", line)
	}
	// 失敗するフックや遅いフックの後のフックも実行される（ここで遅いフックの終了も待つ）
	for _, ev := range []string{"start", "update", "finish"} {
		waitFile(t, filepath.Join(out, ev))
	}
}

func TestHookCallsProgctl(t *testing.T) {
	e := newEnv(t)
	out := t.TempDir()
	// フックの中から、ロックを取らない list と、ロックを取る update を呼ぶ。
	// update もフックを起こすので、start のときだけ呼ぶ。
	e.hook("10-nested", fmt.Sprintf(`[ "$PROGCTL_EVENT" = start ] || exit 0
%[1]s list --json > %[2]s/list.tmp && mv %[2]s/list.tmp %[2]s/list
%[1]s update "$PROGCTL_ID" --message from-hook && touch %[2]s/updated
`, bin, out))

	id := e.start("--label", "nested")
	var rs []record
	if err := json.Unmarshal([]byte(waitFile(t, filepath.Join(out, "list"))), &rs); err != nil {
		t.Fatal(err)
	}
	if len(rs) != 1 || rs[0].ID != id {
		t.Errorf("list from hook = %+v", rs)
	}
	waitFile(t, filepath.Join(out, "updated"))
	if r := e.get(id); r.Message == nil || *r.Message != "from-hook" {
		t.Errorf("update from hook: %+v", r)
	}
}

// waitAsync は progctl wait をバックグラウンドで起動し、終わるのを待つ関数を返す。
// 返す関数は stdout と終了コードを返す。
func (e *env) waitAsync(args ...string) func() (string, int) {
	e.t.Helper()
	cmd := exec.Command(bin, append([]string{"wait"}, args...)...)
	cmd.Env = e.environ()
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	if err := cmd.Start(); err != nil {
		e.t.Fatal(err)
	}
	return func() (string, int) {
		e.t.Helper()
		err := cmd.Wait()
		var ee *exec.ExitError
		if err != nil && !errors.As(err, &ee) {
			e.t.Fatal(err)
		}
		return stdout.String(), cmd.ProcessState.ExitCode()
	}
}

func TestWait(t *testing.T) {
	t.Run("ok", func(t *testing.T) {
		e := newEnv(t)
		id := e.start("--label", "w", "--total", "2")
		done := e.waitAsync(id, "--interval", "50ms")
		e.ok("update", id, "--inc", "2")
		e.ok("finish", id)
		out, code := done()
		if code != exitOK || out != id+"  ok  2/2 items (100.0%)  w\n" {
			t.Errorf("wait = %q, exit %d", out, code)
		}
		// --json は get --json から cwd と note を除いたもの
		if out, want := e.ok("wait", id, "--json"), e.getBrief(id); out != want {
			t.Errorf("wait --json = %q, want %q", out, want)
		}
	})

	t.Run("fail", func(t *testing.T) {
		e := newEnv(t)
		id := e.start("--label", "w")
		done := e.waitAsync(id, "--interval", "50ms")
		e.ok("finish", id, "--status", "fail")
		if out, code := done(); code != exitFail || !strings.HasPrefix(out, id+"  fail  ") {
			t.Errorf("wait = %q, exit %d", out, code)
		}
		e.code(exitFail, "wait", id)
	})

	t.Run("stale", func(t *testing.T) {
		e := newEnv(t)
		cmd := exec.Command("sleep", "60")
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		id := e.start("--label", "w", "--pid", fmt.Sprint(cmd.Process.Pid))
		done := e.waitAsync(id, "--interval", "50ms")
		cmd.Process.Kill()
		cmd.Wait()
		if out, code := done(); code != exitStale || !strings.HasPrefix(out, id+"  stale  ") {
			t.Errorf("wait = %q, exit %d", out, code)
		}
	})

	t.Run("timeout", func(t *testing.T) {
		e := newEnv(t)
		id := e.start("--label", "w")
		begin := time.Now()
		out, code := e.run("wait", id, "--timeout", "300ms", "--interval", "1h")
		if elapsed := time.Since(begin); elapsed < 300*time.Millisecond || elapsed > 5*time.Second {
			t.Errorf("wait --timeout 300ms took %v", elapsed)
		}
		if code != exitTimeout || !strings.HasPrefix(out, id+"  running  ") {
			t.Errorf("wait = %q, exit %d", out, code)
		}
	})

	t.Run("not found", func(t *testing.T) {
		e := newEnv(t)
		e.code(exitNotFound, "wait", "nope")
		// 待っている間に記録が消えた場合。clean は running の記録を消さないので、ファイルを直接消す。
		id := e.start("--label", "w")
		done := e.waitAsync(id, "--interval", "50ms")
		if err := os.Remove(e.recordPath(id)); err != nil {
			t.Fatal(err)
		}
		if out, code := done(); code != exitNotFound || out != "" {
			t.Errorf("wait = %q, exit %d", out, code)
		}
	})

	t.Run("usage", func(t *testing.T) {
		e := newEnv(t)
		id := e.start("--label", "w")
		e.code(exitUsage, "wait")
		e.code(exitUsage, "wait", "../x")
		e.code(exitUsage, "wait", id, "--interval", "0")
		e.code(exitUsage, "wait", id, "--interval", "soon")
		e.code(exitUsage, "wait", id, "--timeout", "soon")
	})
}
