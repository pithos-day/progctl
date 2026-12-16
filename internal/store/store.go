// Package store は作業の記録をファイルに保存する。
//
// 記録は <dir>/<id>.json に 1 件ずつ置く。書き込みは一時ファイルに書いてから
// rename するのでアトミックになり、読み取り側はロックを取らない。書き込み側は
// <dir>/.lock を flock して、読み取りから rename までを直列化する。
//
// 記録を作成・更新するのは commit、削除するのは remove だけで、変更のたびに
// フックのイベントを積む。
// 積んだイベントはロックを外してから発火する（フックの中から progctl を
// 呼んでもデッドロックしないように）。
package store

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/pithos-day/progctl/internal/hook"
)

var (
	ErrNotFound  = errors.New("no such id")
	ErrExists    = errors.New("id already exists")
	ErrFinished  = errors.New("already finished")
	ErrInvalidID = errors.New("invalid id (allowed: [A-Za-z0-9._-], must start with a letter or digit, max 64 chars)")
)

var idPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

// ValidID は id がファイル名として安全に使えるかを返す。
func ValidID(id string) bool {
	return idPattern.MatchString(id)
}

type Store struct {
	dir     string
	pending []hook.Event // commit / remove した変更。ロックを外すときにフックへ通知する
}

// Open は保存先のディレクトリを用意して Store を返す。
// 保存先は $XDG_RUNTIME_DIR/progctl、この変数がなければ /tmp/progctl-$UID。
func Open() (*Store, error) {
	uid := os.Getuid()
	dir := "/tmp/progctl-" + strconv.Itoa(uid)
	if xdg := os.Getenv("XDG_RUNTIME_DIR"); xdg != "" {
		dir = filepath.Join(xdg, "progctl")
	}
	if err := os.Mkdir(dir, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return nil, err
	}
	// /tmp のような共有の場所で、他人が先に作ったディレクトリや symlink を使わないようにする。
	fi, err := os.Lstat(dir)
	if err != nil {
		return nil, err
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	switch {
	case !fi.IsDir():
		return nil, fmt.Errorf("%s: not a directory", dir)
	case !ok || int(st.Uid) != uid:
		return nil, fmt.Errorf("%s: not owned by the current user", dir)
	case fi.Mode().Perm()&0o077 != 0:
		return nil, fmt.Errorf("%s: permissions must be 0700 (got %04o)", dir, fi.Mode().Perm())
	}
	return &Store{dir: dir}, nil
}

func (s *Store) path(id string) string {
	return filepath.Join(s.dir, id+".json")
}

// lock は書き込み用のロックを取り、解放する関数を返す。解放する関数は、
// ロックを外した後で、ロック中に commit / remove した変更をフックに通知する。
// .lock は消さない（消すと別のプロセスが別の inode をロックしてしまう）。
func (s *Store) lock() (func(), error) {
	f, err := os.OpenFile(filepath.Join(s.dir, ".lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	for {
		err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX)
		if !errors.Is(err, syscall.EINTR) {
			break
		}
	}
	if err != nil {
		f.Close()
		return nil, err
	}
	return func() {
		f.Close()
		events := s.pending
		s.pending = nil
		hook.Fire(s.dir, events)
	}, nil
}

// commit は記録を作成・更新する唯一の場所（削除は remove）。before は変更前の
// 記録で、作成時は nil。呼び出し側はロックを取っておくこと。
// 保存の前に、done と total から進捗率を計算し直す。eta_seconds は読み取り時に計算するので保存しない。
// 成功したら、フックに通知するイベントを積む。イベントの種類はファイルに書いた状態で決める。
func (s *Store) commit(before, after *Record) error {
	after.Percentage = percentage(after.Done, after.Total)
	after.ETASeconds = nil
	if err := s.write(after); err != nil {
		return err
	}
	switch {
	case before == nil:
		s.queue("start", *after)
	case after.State == StateRunning:
		s.queue("update", *after)
	default:
		s.queue("finish", *after)
	}
	return nil
}

// remove は記録を削除する唯一の場所。呼び出し側はロックを取っておくこと。
// 成功したら、削除前の記録で clean のイベントを積む。
func (s *Store) remove(r *Record) error {
	if err := os.Remove(s.path(r.ID)); err != nil {
		return err
	}
	s.queue("clean", *r)
	return nil
}

// queue はフックに通知するイベントを積む。通知する記録は get --json と同じく
// stale への変換と eta_seconds を反映する（r はコピーなので、呼び出し側の記録は変えない）。
// Detail（cwd と note）は渡さない。
func (s *Store) queue(name string, r Record) {
	r.Detail = nil
	r.annotate()
	data, err := json.Marshal(&r)
	if err != nil {
		return
	}
	s.pending = append(s.pending, hook.Event{
		Name: name, ID: r.ID, State: r.State, Record: append(data, '\n'),
	})
}

// write は記録を一時ファイルに書いてから rename する。
func (s *Store) write(r *Record) error {
	data, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')

	tmp, err := os.CreateTemp(s.dir, ".tmp-")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // rename に成功していれば何もしない
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), s.path(r.ID))
}

// read はファイルの内容をそのまま返す（stale への変換も eta の計算もしない）。
// cwd と note がない古い記録でも、Detail は nil にしない。
func (s *Store) read(id string) (*Record, error) {
	data, err := os.ReadFile(s.path(id))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("%s: %w", id, ErrNotFound)
	}
	if err != nil {
		return nil, err
	}
	var r Record
	if err := json.Unmarshal(data, &r); err != nil {
		return nil, fmt.Errorf("%s: broken record: %w", id, err)
	}
	if r.Detail == nil {
		r.Detail = &Detail{}
	}
	return &r, nil
}

type StartOptions struct {
	ID    string // 空なら自動で採番する
	Label string
	Unit  string
	Total *int64
	PID   *int
	Cwd   *string
	Note  *string
}

func (s *Store) Start(o StartOptions) (*Record, error) {
	unlockAndNotify, err := s.lock()
	if err != nil {
		return nil, err
	}
	defer unlockAndNotify() // ロックを外してから、commit した変更をフックに通知する

	id := o.ID
	switch {
	case id == "":
		id = s.unusedID()
	case !ValidID(id):
		return nil, ErrInvalidID
	case s.exists(id):
		return nil, fmt.Errorf("%s: %w", id, ErrExists)
	}

	t := now()
	r := &Record{
		ID:        id,
		Label:     o.Label,
		State:     StateRunning,
		Total:     o.Total,
		Unit:      o.Unit,
		StartedAt: t,
		UpdatedAt: t,
		Detail:    &Detail{Cwd: o.Cwd, Note: o.Note},
	}
	if o.PID != nil {
		r.setPID(*o.PID)
	}
	if err := s.commit(nil, r); err != nil {
		return nil, err
	}
	return r, nil
}

func (s *Store) exists(id string) bool {
	_, err := os.Lstat(s.path(id))
	return err == nil
}

// unusedID は既存の記録と重ならないランダムな id を返す。
func (s *Store) unusedID() string {
	for {
		if id := newID(); !s.exists(id) {
			return id
		}
	}
}

func newID() string {
	b := make([]byte, 4)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

// UpdateOptions の nil の項目は変更しない。Done と Inc は同時に指定しない。
// Note は置き換えで、空文字列ならメモを消す。
type UpdateOptions struct {
	Done    *int64
	Inc     *int64
	Total   *int64
	PID     *int
	Message *string
	Note    *string
}

func (s *Store) Update(id string, o UpdateOptions) (*Record, error) {
	return s.modify(id, func(r *Record) {
		if o.Done != nil {
			r.Done = *o.Done
		}
		if o.Inc != nil {
			r.Done += *o.Inc
		}
		if o.Total != nil {
			r.Total = o.Total
		}
		if o.PID != nil {
			r.setPID(*o.PID)
		}
		if o.Message != nil {
			r.Message = o.Message
		}
		if o.Note != nil {
			r.Note = o.Note
			if *o.Note == "" {
				r.Note = nil
			}
		}
	})
}

// Finish は作業を ok か fail として記録する。stale の作業も終わらせられる。
func (s *Store) Finish(id, state string, message *string) (*Record, error) {
	return s.modify(id, func(r *Record) {
		t := now()
		r.State = state
		r.FinishedAt = &t
		if message != nil {
			r.Message = message
		}
	})
}

// modify は実行中（stale を含む）の記録をロックの中で読み、変更して書き戻す。
func (s *Store) modify(id string, change func(*Record)) (*Record, error) {
	if !ValidID(id) {
		return nil, ErrInvalidID
	}
	unlockAndNotify, err := s.lock()
	if err != nil {
		return nil, err
	}
	defer unlockAndNotify() // ロックを外してから、commit した変更をフックに通知する

	before, err := s.read(id)
	if err != nil {
		return nil, err
	}
	if before.State != StateRunning {
		return nil, fmt.Errorf("%s: %w (%s)", id, ErrFinished, before.State)
	}
	after := *before
	detail := *before.Detail // after の変更が before に及ばないよう、ポインタの先もコピーする
	after.Detail = &detail
	change(&after)
	after.UpdatedAt = now()
	if err := s.commit(before, &after); err != nil {
		return nil, err
	}
	after.annotate()
	return &after, nil
}

func (s *Store) Get(id string) (*Record, error) {
	if !ValidID(id) {
		return nil, ErrInvalidID
	}
	r, err := s.read(id)
	if err != nil {
		return nil, err
	}
	r.annotate()
	return r, nil
}

// List は記録を started_at（同じなら id）の順に返す。
// all が false なら running と stale だけを返す。Detail（cwd と note）は含めない。
func (s *Store) List(all bool) ([]*Record, error) {
	recs, err := s.readAll()
	if err != nil {
		return nil, err
	}
	out := []*Record{} // list --json で、記録がないときに null でなく [] を出す
	for _, r := range recs {
		if all || r.State == StateRunning || r.State == StateStale {
			out = append(out, r.WithoutDetail())
		}
	}
	return out, nil
}

func (s *Store) readAll() ([]*Record, error) {
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return nil, err
	}
	var recs []*Record
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, ".") || !strings.HasSuffix(name, ".json") {
			continue
		}
		r, err := s.read(strings.TrimSuffix(name, ".json"))
		if errors.Is(err, ErrNotFound) {
			continue // ReadDir の後に clean で消された
		}
		if err != nil {
			return nil, err
		}
		r.annotate()
		recs = append(recs, r)
	}
	sort.Slice(recs, func(i, j int) bool {
		if !recs[i].StartedAt.Equal(recs[j].StartedAt) {
			return recs[i].StartedAt.Before(recs[j].StartedAt)
		}
		return recs[i].ID < recs[j].ID
	})
	return recs, nil
}

// Clean は ok / fail / stale の記録を削除し、削除した id を返す。
// olderThan が正なら、終わってから（stale は最後の更新から）それより時間が
// 経ったものだけを削除する。running の記録は削除しない。
func (s *Store) Clean(olderThan time.Duration) ([]string, error) {
	unlockAndNotify, err := s.lock()
	if err != nil {
		return nil, err
	}
	defer unlockAndNotify() // ロックを外してから、remove した変更をフックに通知する

	recs, err := s.readAll()
	if err != nil {
		return nil, err
	}
	var removed []string
	for _, r := range recs {
		endedAt := r.UpdatedAt
		switch r.State {
		case StateOK, StateFail:
			if r.FinishedAt != nil {
				endedAt = *r.FinishedAt
			}
		case StateStale:
			// 終了時刻がないので、最後の更新を終わった時刻とみなす（endedAt は UpdatedAt のまま）
		default:
			continue // running（と未知の状態）の記録は削除しない
		}
		if olderThan > 0 && time.Since(endedAt) < olderThan {
			continue
		}
		if err := s.remove(r); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return removed, err
		}
		removed = append(removed, r.ID)
	}
	return removed, nil
}
