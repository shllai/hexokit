// Package textclip cuts single-line fields down to a byte budget.
package textclip

import "strings"

const ellipsis = "…"

// Truncate returns value, or a valid UTF-8 prefix of it ending in an ellipsis
// that fits in limit bytes.
func Truncate(value string, limit int) string {
	if len(value) <= limit {
		return value
	}
	return strings.ToValidUTF8(value[:max(limit-len(ellipsis), 0)], "") + ellipsis
}
