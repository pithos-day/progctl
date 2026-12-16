// progctl はバックグラウンドで動く作業の進捗を記録し、他のプロセスから確認できるようにする。
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/pithos-day/progctl/internal/hook"
	"github.com/pithos-day/progctl/internal/store"
)

// 終了コード
const (
	exitOK       = 0
	exitError    = 1 // 一般的なエラー（終わった記録の更新、既にある id など）
	exitUsage    = 2 // 引数の誤り
	exitNotFound = 3 // id が存在しない
	exitFail     = 4 // wait: 作業が fail で終わった
	exitStale    = 5 // wait: 作業が stale になった
	exitTimeout  = 6 // wait: --timeout までに終わらなかった
)

const usage = `usage:
  progctl start --label <text> [--total N] [--unit <unit>] [--pid PID] [--id ID] [--note <text>]
  progctl update <id> [--done N | --inc N] [--total N] [--pid PID] [--message <text>] [--note <text>]
  progctl finish <id> [--status ok|fail] [--message <text>]
  progctl get <id> [--json]
  progctl list [--json] [--all]
  progctl clean [--older-than <duration>]
  progctl wait <id> [--timeout <duration>] [--interval <duration>] [--json]
`

// usageError は引数の誤りを表す。終了コード 2 になる。
type usageError struct{ msg string }

func (e usageError) Error() string { return e.msg }

func usagef(format string, a ...any) error {
	return usageError{fmt.Sprintf(format, a...)}
}

// exitCodeError は決まった終了コードで終わるエラー（wait の fail / stale / timeout）。
type exitCodeError struct {
	code int
	msg  string
}

func (e exitCodeError) Error() string { return e.msg }

func main() {
	if len(os.Args) > 1 && os.Args[1] == hook.RunnerArg {
		hook.Run(os.Args[2:]) // フックの中継プロセス（内部用）
		return
	}
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return exitUsage
	}
	cmds := map[string]func([]string, io.Writer) error{
		"start":  cmdStart,
		"update": cmdUpdate,
		"finish": cmdFinish,
		"get":    cmdGet,
		"list":   cmdList,
		"clean":  cmdClean,
		"wait":   cmdWait,
	}
	name := args[0]
	if name == "-h" || name == "--help" || name == "help" {
		fmt.Fprint(stdout, usage)
		return exitOK
	}
	cmd, ok := cmds[name]
	if !ok {
		fmt.Fprintf(stderr, "progctl: unknown command %q\n%s", name, usage)
		return exitUsage
	}

	err := cmd(args[1:], stdout)
	var ue usageError
	var ce exitCodeError
	switch {
	case err == nil:
		return exitOK
	case errors.As(err, &ce):
		fmt.Fprintf(stderr, "progctl %s: %v\n", name, err)
		return ce.code
	case errors.Is(err, flag.ErrHelp):
		fmt.Fprint(stdout, usage)
		return exitOK
	case errors.As(err, &ue), errors.Is(err, store.ErrInvalidID):
		fmt.Fprintf(stderr, "progctl %s: %v\n%s", name, err, usage)
		return exitUsage
	case errors.Is(err, store.ErrNotFound):
		fmt.Fprintf(stderr, "progctl %s: %v\n", name, err)
		return exitNotFound
	default:
		fmt.Fprintf(stderr, "progctl %s: %v\n", name, err)
		return exitError
	}
}

// parse はフラグと位置引数を混在させて解析する（`update <id> --done 5` の語順のため）。
// 標準の flag パッケージは最初の位置引数で解析をやめるので、位置引数を取り除きながら繰り返す。
func parse(fs *flag.FlagSet, args []string, npos int) ([]string, error) {
	fs.SetOutput(io.Discard)
	var pos []string
	for {
		if err := fs.Parse(args); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil, err
			}
			return nil, usageError{err.Error()}
		}
		if fs.NArg() == 0 {
			break
		}
		pos = append(pos, fs.Arg(0))
		args = fs.Args()[1:]
	}
	if len(pos) != npos {
		return nil, usagef("expected %d argument(s), got %d", npos, len(pos))
	}
	return pos, nil
}

// optInt は指定されたかどうかを区別できる 0 以上の整数フラグ。
type optInt struct{ v *int64 }

func (o *optInt) String() string {
	if o.v == nil {
		return ""
	}
	return strconv.FormatInt(*o.v, 10)
}

func (o *optInt) Set(s string) error {
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return fmt.Errorf("not an integer: %q", s)
	}
	if n < 0 {
		return fmt.Errorf("must not be negative: %d", n)
	}
	o.v = &n
	return nil
}

// maxPID は Linux の pid_max の上限（PID_MAX_LIMIT = 4194304）。
const maxPID = 1 << 22

// pidFlag は --pid の値を 1 以上の pid として返す。指定されていなければ nil。
func pidFlag(o optInt) (*int, error) {
	if o.v == nil {
		return nil, nil
	}
	if *o.v < 1 || *o.v > maxPID {
		return nil, usagef("invalid --pid: %d", *o.v)
	}
	p := int(*o.v)
	return &p, nil
}

// optString は指定されたかどうかを区別できる文字列フラグ。
type optString struct{ v *string }

func (o *optString) String() string {
	if o.v == nil {
		return ""
	}
	return *o.v
}

func (o *optString) Set(s string) error {
	o.v = &s
	return nil
}

func cmdStart(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("start", flag.ContinueOnError)
	label := fs.String("label", "", "")
	unit := fs.String("unit", "items", "")
	id := fs.String("id", "", "")
	var total, pid optInt
	var note optString
	fs.Var(&total, "total", "")
	fs.Var(&pid, "pid", "")
	fs.Var(&note, "note", "")
	if _, err := parse(fs, args, 0); err != nil {
		return err
	}
	if *label == "" {
		return usagef("--label is required")
	}
	if *unit == "" {
		return usagef("--unit must not be empty")
	}
	if *id != "" && !store.ValidID(*id) {
		return store.ErrInvalidID
	}
	p, err := pidFlag(pid)
	if err != nil {
		return err
	}

	s, err := store.Open()
	if err != nil {
		return err
	}
	r, err := s.Start(store.StartOptions{
		ID: *id, Label: *label, Unit: *unit, Total: total.v, PID: p,
		Cwd: currentDir(), Note: startNote(note),
	})
	if err != nil {
		return err
	}
	fmt.Fprintln(stdout, r.ID)
	return nil
}

// noteEnv は start がメモの既定値として読む環境変数。ラッパーや設定から、
// start を呼ぶ側を書き換えずに文脈を残すために使う。
const noteEnv = "PROGCTL_NOTE"

// startNote は start で記録するメモを返す。--note があればそれを使い、
// なければ環境変数 PROGCTL_NOTE を使う。どちらも空ならメモなし（nil）。
func startNote(flag optString) *string {
	note := os.Getenv(noteEnv)
	if flag.v != nil {
		note = *flag.v
	}
	if note == "" {
		return nil
	}
	return &note
}

// currentDir は作業ディレクトリを返す。取得できなければ nil。
func currentDir() *string {
	dir, err := os.Getwd()
	if err != nil {
		return nil
	}
	return &dir
}

func cmdUpdate(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("update", flag.ContinueOnError)
	var done, inc, total, pid optInt
	var message, note optString
	fs.Var(&done, "done", "")
	fs.Var(&inc, "inc", "")
	fs.Var(&total, "total", "")
	fs.Var(&pid, "pid", "")
	fs.Var(&message, "message", "")
	fs.Var(&note, "note", "")
	pos, err := parse(fs, args, 1)
	if err != nil {
		return err
	}
	if done.v != nil && inc.v != nil {
		return usagef("--done and --inc cannot be used together")
	}
	if fs.NFlag() == 0 {
		return usagef("nothing to update (use --done, --inc, --total, --pid, --message or --note)")
	}
	p, err := pidFlag(pid)
	if err != nil {
		return err
	}

	s, err := store.Open()
	if err != nil {
		return err
	}
	_, err = s.Update(pos[0], store.UpdateOptions{
		Done: done.v, Inc: inc.v, Total: total.v, PID: p, Message: message.v, Note: note.v,
	})
	return err
}

func cmdFinish(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("finish", flag.ContinueOnError)
	status := fs.String("status", store.StateOK, "")
	var message optString
	fs.Var(&message, "message", "")
	pos, err := parse(fs, args, 1)
	if err != nil {
		return err
	}
	if *status != store.StateOK && *status != store.StateFail {
		return usagef("--status must be ok or fail: %q", *status)
	}

	s, err := store.Open()
	if err != nil {
		return err
	}
	_, err = s.Finish(pos[0], *status, message.v)
	return err
}

func cmdGet(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("get", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "")
	pos, err := parse(fs, args, 1)
	if err != nil {
		return err
	}

	s, err := store.Open()
	if err != nil {
		return err
	}
	r, err := s.Get(pos[0])
	if err != nil {
		return err
	}
	if *asJSON {
		return writeJSON(stdout, r)
	}
	fmt.Fprintln(stdout, formatLine(r))
	fmt.Fprint(stdout, formatDetail(r))
	return nil
}

func cmdList(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("list", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "")
	all := fs.Bool("all", false, "")
	if _, err := parse(fs, args, 0); err != nil {
		return err
	}

	s, err := store.Open()
	if err != nil {
		return err
	}
	recs, err := s.List(*all)
	if err != nil {
		return err
	}
	if *asJSON {
		return writeJSON(stdout, recs)
	}
	for _, r := range recs {
		fmt.Fprintln(stdout, formatLine(r))
	}
	return nil
}

func cmdClean(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("clean", flag.ContinueOnError)
	olderThan := fs.String("older-than", "", "")
	if _, err := parse(fs, args, 0); err != nil {
		return err
	}
	var d time.Duration
	if *olderThan != "" {
		var err error
		if d, err = parseDuration(*olderThan); err != nil {
			return usagef("invalid --older-than: %v", err)
		}
	}

	s, err := store.Open()
	if err != nil {
		return err
	}
	removed, err := s.Clean(d)
	for _, id := range removed {
		fmt.Fprintln(stdout, id)
	}
	return err
}

func cmdWait(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("wait", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "")
	timeoutFlag := fs.String("timeout", "", "")
	intervalFlag := fs.String("interval", "1s", "")
	pos, err := parse(fs, args, 1)
	if err != nil {
		return err
	}
	id := pos[0]
	if !store.ValidID(id) {
		return store.ErrInvalidID
	}
	interval, err := parseDuration(*intervalFlag)
	if err != nil {
		return usagef("invalid --interval: %v", err)
	}
	if interval <= 0 {
		return usagef("--interval must be positive")
	}
	var deadline time.Time // ゼロなら無期限
	if *timeoutFlag != "" {
		timeout, err := parseDuration(*timeoutFlag)
		if err != nil {
			return usagef("invalid --timeout: %v", err)
		}
		deadline = time.Now().Add(timeout)
	}

	s, err := store.Open()
	if err != nil {
		return err
	}
	r, err := pollUntilDone(s, id, interval, deadline)
	if err != nil {
		return err
	}
	r = r.WithoutDetail() // cwd と note を出すのは get だけ

	if *asJSON {
		if err := writeJSON(stdout, r); err != nil {
			return err
		}
	} else {
		fmt.Fprintln(stdout, formatLine(r))
	}
	return waitResult(id, r)
}

// pollUntilDone は記録が running でなくなるか deadline を過ぎるまで interval ごとに読み直す。
// deadline がゼロなら無期限に待つ。返す記録は最後に読んだもの（期限切れなら running のまま）。
func pollUntilDone(s *store.Store, id string, interval time.Duration, deadline time.Time) (*store.Record, error) {
	for {
		r, err := s.Get(id)
		if err != nil {
			return nil, err // 待っている間に clean された場合も ErrNotFound（3）
		}
		if r.State != store.StateRunning {
			return r, nil
		}
		sleepFor := interval
		if !deadline.IsZero() {
			left := time.Until(deadline)
			if left <= 0 {
				return r, nil // 期限切れ。waitResult でタイムアウトになる
			}
			sleepFor = min(sleepFor, left)
		}
		time.Sleep(sleepFor)
	}
}

// waitResult は wait が最後に読んだ記録の状態から、wait の結果（終了コード）を決める。
func waitResult(id string, r *store.Record) error {
	switch r.State {
	case store.StateOK:
		return nil
	case store.StateFail:
		return exitCodeError{exitFail, id + ": finished with fail"}
	case store.StateStale:
		return exitCodeError{exitStale, id + ": stale (the process is gone)"}
	default: // StateRunning: --timeout までに終わらなかった
		return exitCodeError{exitTimeout, id + ": timed out"}
	}
}

// writeJSON は v を 1 行の JSON として書く。
func writeJSON(w io.Writer, v any) error {
	return json.NewEncoder(w).Encode(v)
}

// maxDays は日数の指定の上限。time.Duration（int64 のナノ秒、約 106751 日）が
// 溢れない範囲に収める。
const maxDays = 100000

// parseDuration は time.ParseDuration に日数の指定（"7d"、"1d12h"）を加えたもの。
func parseDuration(s string) (time.Duration, error) {
	if s == "" {
		return 0, errors.New("empty duration")
	}
	var days int64
	rest := s
	if i := strings.IndexByte(s, 'd'); i >= 0 {
		n, err := strconv.ParseInt(s[:i], 10, 64)
		if err != nil || n < 0 || n > maxDays {
			return 0, fmt.Errorf("%q", s)
		}
		days, rest = n, s[i+1:]
	}
	var d time.Duration
	if rest != "" {
		var err error
		if d, err = time.ParseDuration(rest); err != nil {
			return 0, err
		}
	}
	d += time.Duration(days) * 24 * time.Hour
	if d < 0 {
		return 0, fmt.Errorf("must not be negative: %q", s)
	}
	return d, nil
}
