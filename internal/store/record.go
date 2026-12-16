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
// Detail は get だけが出力する項目で、list / wait / フックに渡す記録では nil にして
// キーごと省く（WithoutDetail）。
type Record struct {
	ID         string     `json:"id"`
	Label      string     `json:"label"`
	State      string     `json:"state"`
	Done       int64      `json:"done"`
	Total      *int64     `json:"total"`
	Unit       string     `json:"unit"`
	Percentage *float64   `json:"percentage"`
	ETASeconds *int64     `json:"eta_seconds"` // 読み取り時に計算する。ファイルには常に null で書く
	PID        *int       `json:"pid"`
	PIDStart   *uint64    `json:"pid_start"`
	Message    *string    `json:"message"`
	StartedAt  time.Time  `json:"started_at"`
	UpdatedAt  time.Time  `json:"updated_at"`
	FinishedAt *time.Time `json:"finished_at"`
	*Detail
}

// Detail は get だけが出力する項目。
type Detail struct {
	Cwd  *string `json:"cwd"`  // start を実行した作業ディレクトリ
	Note *string `json:"note"` // 作業の文脈を残す自由記述のメモ
}

// WithoutDetail は Detail を除いた記録のコピーを返す。
func (r *Record) WithoutDetail() *Record {
	c := *r
	c.Detail = nil
	return &c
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

// eta は、開始からの平均の速さが続くとしたときの残り秒数を返す。
// running で、total があり、done が 1 以上で、開始から 1 秒以上経っているときだけ計算する。
// done が total 以上なら 0。
func eta(r *Record, at time.Time) *int64 {
	if r.State != StateRunning || r.Total == nil || r.Done <= 0 {
		return nil
	}
	elapsed := at.Sub(r.StartedAt).Seconds()
	if elapsed < 1 {
		return nil // 速さを見積もるには短すぎる
	}
	remaining := *r.Total - r.Done
	if remaining <= 0 {
		var zero int64
		return &zero
	}
	secs := math.Round(elapsed / float64(r.Done) * float64(remaining))
	if secs >= math.MaxInt64 {
		return nil
	}
	n := int64(secs)
	return &n
}

// setPID は pid と、PID の再利用を見分けるための開始時刻を記録する。
// プロセスが既に存在しない場合は開始時刻を 0 にし、以後は常に stale として扱われる。
func (r *Record) setPID(pid int) {
	start, _ := proc.StartTime(pid)
	r.PID = &pid
	r.PIDStart = &start
}

// annotate は読み取り時に決まる値を記録に入れる: stale への変換と eta_seconds。
// 出力やフックに渡す記録はすべてこれを通す。
func (r *Record) annotate() {
	r.markStaleIfGone()
	r.ETASeconds = eta(r, now())
}

// markStaleIfGone は、running なのに登録した pid のプロセスが生きていなければ stale にする。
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
