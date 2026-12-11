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

// formatProgress は "42/100 files (42.0%)" や "1.2 GiB/3.4 GiB (35.3%)" のように進捗を表す。
// total がなければ "42 files" のように done だけを表す。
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
		s += fmt.Sprintf(" (%.1f%%)", *r.Percentage)
	}
	return s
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
