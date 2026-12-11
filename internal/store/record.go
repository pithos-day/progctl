package store

import (
	"math"
	"time"

	"github.com/pithos-day/progctl/internal/proc"
)

// 作業の状態。stale はファイルには書かれず、読み取り時に running から変換される。
const (
	StateRunning = "running"
	StateOK      = "ok"
	StateFail    = "fail"
	StateStale   = "stale"
)

// Record は 1 件の作業の記録で、<id>.json の中身そのもの。
// 値がない項目は省略せず null にする。
type Record struct {
	ID         string     `json:"id"`
	Label      string     `json:"label"`
	State      string     `json:"state"`
	Done       int64      `json:"done"`
	Total      *int64     `json:"total"`
	Unit       string     `json:"unit"`
	Percentage *float64   `json:"percentage"`
	PID        *int       `json:"pid"`
	PIDStart   *uint64    `json:"pid_start"`
	Message    *string    `json:"message"`
	StartedAt  time.Time  `json:"started_at"`
	UpdatedAt  time.Time  `json:"updated_at"`
	FinishedAt *time.Time `json:"finished_at"`
}

// now は記録に使う現在時刻。JSON の形を安定させるため、UTC の秒単位にそろえる。
func now() time.Time {
	return time.Now().UTC().Truncate(time.Second)
}

// percentage は done と total から進捗率を計算する。
// total がなければ nil。100 で頭打ちにし、小数第1位で丸める。
func percentage(done int64, total *int64) *float64 {
	if total == nil {
		return nil
	}
	p := 100.0
	if *total > 0 {
		p = math.Min(100, float64(done)/float64(*total)*100)
	}
	p = math.Round(p*10) / 10
	return &p
}

// setPID は pid と、PID の再利用を見分けるための開始時刻を記録する。
// プロセスが既に存在しない場合は開始時刻を 0 にし、以後は常に stale として扱われる。
func (r *Record) setPID(pid int) {
	start, _ := proc.StartTime(pid)
	r.PID = &pid
	r.PIDStart = &start
}

// markStaleIfGone は、running なのに登録した pid のプロセスが生きていなければ stale にする。
// get / list / clean はすべてこれを通す。
func (r *Record) markStaleIfGone() {
	if r.State != StateRunning || r.PID == nil {
		return
	}
	var start uint64
	if r.PIDStart != nil {
		start = *r.PIDStart
	}
	if !proc.Alive(*r.PID, start) {
		r.State = StateStale
	}
}
