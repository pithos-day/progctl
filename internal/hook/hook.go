// Package hook は状態の変化を ${XDG_CONFIG_HOME:-~/.config}/progctl/hooks.d/ の
// 実行可能なファイルに通知する。
//
// フックは本体の終了コードと応答時間に影響させない。本体は中継プロセス
// （自分自身を RunnerArg 付きで起動したもの）をデタッチして起動するだけで、
// 終了を待たない。中継プロセスがフックを名前順に 1 つずつ実行する。
package hook

import (
	"bytes"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"syscall"
)

// RunnerArg は中継プロセスとして起動するときの最初の引数。
const RunnerArg = "__run-hooks"

// Event は 1 回の状態の変化。
type Event struct {
	Name   string // start / update / finish / clean
	ID     string
	State  string
	Record []byte // get --json と同じ JSON（末尾の改行を含む）
}

// Disabled は PROGCTL_NO_HOOKS でフックが無効にされているかを返す。
// 空と "0" 以外の値なら無効。
func Disabled() bool {
	v := os.Getenv("PROGCTL_NO_HOOKS")
	return v != "" && v != "0"
}

// Dir はフックを置くディレクトリを返す。
func Dir() (string, error) {
	cfg, err := os.UserConfigDir() // $XDG_CONFIG_HOME、なければ ~/.config
	if err != nil {
		return "", err
	}
	return filepath.Join(cfg, "progctl", "hooks.d"), nil
}

// xOK は access(2) の X_OK（実行できるかを調べる）。
const xOK = 0x1

// executableHooks は hooks.d にある実行可能な通常ファイルを名前順に返す。
// ディレクトリがなければ空を返す。
func executableHooks() []string {
	dir, err := Dir()
	if err != nil {
		return nil
	}
	entries, err := os.ReadDir(dir) // 名前順
	if err != nil {
		return nil
	}
	var paths []string
	for _, e := range entries {
		p := filepath.Join(dir, e.Name())
		fi, err := os.Stat(p) // symlink は辿る
		if err != nil || !fi.Mode().IsRegular() {
			continue
		}
		if syscall.Access(p, xOK) != nil {
			continue
		}
		paths = append(paths, p)
	}
	return paths
}

// Fire はイベントをフックに通知する。ロックを外してから呼ぶこと。
// 失敗はすべて無視する（フックの都合で本体を失敗させない）。
// tmpDir には stdin に渡す一時ファイルを作る（作ってすぐに削除する）。
func Fire(tmpDir string, events []Event) {
	if len(events) == 0 || Disabled() {
		return
	}
	paths := executableHooks()
	if len(paths) == 0 {
		return
	}
	exe, err := os.Executable()
	if err != nil {
		return
	}
	for _, ev := range events {
		spawn(exe, tmpDir, paths, ev)
	}
}

func spawn(exe, tmpDir string, paths []string, ev Event) {
	// pipe だと記録が大きいときに書き込みがブロックするので、削除済みの一時ファイルを stdin にする。
	f, err := os.CreateTemp(tmpDir, ".hook-")
	if err != nil {
		return
	}
	os.Remove(f.Name())
	defer f.Close()
	if _, err := f.Write(ev.Record); err != nil {
		return
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return
	}

	cmd := exec.Command(exe, append([]string{RunnerArg}, paths...)...)
	cmd.Env = append(os.Environ(),
		"PROGCTL_EVENT="+ev.Name,
		"PROGCTL_ID="+ev.ID,
		"PROGCTL_STATE="+ev.State,
	)
	cmd.Stdin = f                     // *os.File なのでそのまま子に渡り、親でコピーしない
	cmd.Stdout, cmd.Stderr = nil, nil // /dev/null
	cmd.Dir = "/"
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return
	}
	cmd.Process.Release()
}

// Run は中継プロセスの本体。stdin の記録を、paths のフックに名前順に 1 つずつ渡す。
// 環境変数は親から引き継いだものをそのまま渡す。
func Run(paths []string) {
	data, _ := io.ReadAll(os.Stdin)
	// paths は executableHooks が名前順に並べたものだが、中継プロセスの引数として
	// 外から渡ってくるので、実行順を保証するためにここでも並べ直す。
	sort.Strings(paths)
	for _, p := range paths {
		cmd := exec.Command(p)
		cmd.Stdin = bytes.NewReader(data)
		cmd.Run() // 失敗しても次のフックを実行する
	}
}
