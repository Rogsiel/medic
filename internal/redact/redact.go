// Package redact masks declared environment secret values in user-facing text.
package redact

import (
	"sort"
	"strconv"
	"strings"
)

// Replacement marks text removed from user-facing output.
const Replacement = "***"

// New masks literal secret values of at least four bytes and their Go-quoted forms.
func New(secrets []string) *strings.Replacer {
	var values []string
	for _, s := range secrets {
		if len(s) < 4 {
			continue
		}
		values = append(values, s)
		quoted := strconv.Quote(s)
		if escaped := quoted[1 : len(quoted)-1]; escaped != s {
			values = append(values, escaped)
		}
	}
	if len(values) == 0 {
		return nil
	}
	sort.Slice(values, func(i, j int) bool { return len(values[i]) > len(values[j]) })
	pairs := make([]string, 0, len(values)*2)
	for _, v := range values {
		pairs = append(pairs, v, Replacement)
	}
	return strings.NewReplacer(pairs...)
}

// String masks s if r is non-nil.
func String(r *strings.Replacer, s string) string {
	if r == nil {
		return s
	}
	return r.Replace(s)
}

// Strings masks values without modifying the caller's slice.
func Strings(r *strings.Replacer, values []string) []string {
	if r == nil {
		return values
	}
	for i, v := range values {
		if masked := r.Replace(v); masked != v {
			out := make([]string, len(values))
			copy(out, values[:i])
			out[i] = masked
			for j := i + 1; j < len(values); j++ {
				out[j] = r.Replace(values[j])
			}
			return out
		}
	}
	return values
}
