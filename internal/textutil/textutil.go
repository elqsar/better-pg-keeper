// Package textutil holds small text helpers shared by the API, UI and rules.
package textutil

// Truncate shortens s to at most maxLen characters, ending in "..." when
// something was cut. It counts characters rather than bytes, so it never splits
// a multi-byte one.
func Truncate(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	runes := []rune(s)
	if len(runes) <= maxLen {
		return s
	}
	if maxLen <= 3 {
		return string(runes[:max(maxLen, 0)])
	}
	return string(runes[:maxLen-3]) + "..."
}
