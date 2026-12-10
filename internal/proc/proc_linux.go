// Package proc はプロセスの生存確認を行う。PID の再利用に備えて、
// /proc/<pid>/stat の開始時刻も照合する。
package proc

import (
	"bytes"
	"os"
	"strconv"
)

// StartTime は pid のプロセスの開始時刻（起動からのクロック tick 数）を返す。
// プロセスが存在しないか、ゾンビになっている場合は ok=false を返す。
func StartTime(pid int) (start uint64, ok bool) {
	if pid <= 0 {
		return 0, false
	}
	data, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return 0, false
	}
	// comm（2番目の項目）は空白や括弧を含みうるので、最後の ')' より後ろを読む。
	i := bytes.LastIndexByte(data, ')')
	if i < 0 {
		return 0, false
	}
	// rest[0] が 3番目の項目 (state)、rest[19] が 22番目の項目 (starttime)。
	rest := bytes.Fields(data[i+1:])
	if len(rest) < 20 {
		return 0, false
	}
	if state := string(rest[0]); state == "Z" || state == "X" {
		return 0, false
	}
	start, err = strconv.ParseUint(string(rest[19]), 10, 64)
	if err != nil {
		return 0, false
	}
	return start, true
}

// Alive は pid のプロセスが生きていて、開始時刻が start と一致するかを返す。
// start が 0 の場合（登録時にプロセスが既に存在しなかった場合）は常に false。
func Alive(pid int, start uint64) bool {
	if start == 0 {
		return false
	}
	got, ok := StartTime(pid)
	return ok && got == start
}
