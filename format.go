package main

import (
	"fmt"
	"strings"

	"github.com/pithos-day/progctl/internal/store"
)

// formatLine は記録を人間向けの 1 行にする。
//
//	<id>  <state>  <progress>  <label>[  <message>]
func formatLine(r *store.Record) string {
	fields := []string{r.ID, r.State, formatProgress(r), oneLine(r.Label)}
	if r.Message != nil && *r.Message != "" {
		fields = append(fields, oneLine(*r.Message))
	}
	return strings.Join(fields, "  ")
}

// formatDetail は get だけが出す cwd と note を、formatLine の行に続く行にする。
// 値がある項目だけを出し、どちらもなければ空文字列を返す。各行は空白 2 つで字下げし、
// 複数行のメモの 2 行目以降は、1 行目の本文の位置にそろえる。
func formatDetail(r *store.Record) string {
	if r.Detail == nil {
		return ""
	}
	var b strings.Builder
	if r.Cwd != nil {
		fmt.Fprintf(&b, "  cwd: %s\n", oneLine(*r.Cwd))
	}
	if r.Note != nil {
		lines := strings.Split(strings.TrimRight(*r.Note, "\n"), "\n")
		for i, line := range lines {
			prefix := "  note: "
			if i > 0 {
				prefix = "        "
			}
			fmt.Fprintf(&b, "%s%s\n", prefix, oneLine(line))
		}
	}
	return b.String()
}

// formatProgress は "42/100 files (42.0%)" や "1.2 GiB/3.4 GiB (35.3%, ETA 4m05s)" のように進捗を表す。
// total がなければ "42 files" のように done だけを表す。ETA は eta_seconds があるときだけ付ける。
func formatProgress(r *store.Record) string {
	amount := func(n int64) string { return fmt.Sprint(n) }
	suffix := " " + r.Unit
	if r.Unit == "bytes" {
		amount, suffix = humanBytes, ""
	}
	if r.Total == nil {
		return amount(r.Done) + suffix
	}
	s := amount(r.Done) + "/" + amount(*r.Total) + suffix
	if r.Percentage != nil {
		s += fmt.Sprintf(" (%.1f%%", *r.Percentage)
		if r.ETASeconds != nil {
			s += ", ETA " + humanSeconds(*r.ETASeconds)
		}
		s += ")"
	}
	return s
}

// humanSeconds は秒数を "45s"、"4m05s"、"2h03m" のように表す。1 時間以上では秒を省く。
func humanSeconds(n int64) string {
	h, m, s := n/3600, n/60%60, n%60
	switch {
	case h > 0:
		return fmt.Sprintf("%dh%02dm", h, m)
	case m > 0:
		return fmt.Sprintf("%dm%02ds", m, s)
	default:
		return fmt.Sprintf("%ds", s)
	}
}

// humanBytes はバイト数を "512 B"、"1.2 GiB" のように表す。
func humanBytes(n int64) string {
	const kib = 1024 // 1 つ上の単位（B → KiB → MiB …）に上がる倍率
	if n < kib {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(kib), 0
	for m := n / kib; m >= kib && exp < 5; m /= kib {
		div *= kib
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGTPE"[exp])
}

// oneLine は改行やタブを空白に置き換え、1 行 1 件の出力を崩さないようにする。
func oneLine(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '\n' || r == '\r' || r == '\t' {
			return ' '
		}
		return r
	}, s)
}
