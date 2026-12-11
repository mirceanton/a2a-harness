package auth

import (
	"net/url"
	"strings"
	"unicode"
)

// ValidReturnTo accepts only same-origin absolute paths, including query and fragment.
func ValidReturnTo(value string) bool {
	if !strings.HasPrefix(value, "/") || strings.HasPrefix(value, "//") ||
		strings.Contains(value, `\`) || strings.IndexFunc(value, unicode.IsControl) >= 0 {
		return false
	}
	u, err := url.Parse(value)
	return err == nil && !u.IsAbs() && u.Host == "" && u.Opaque == "" &&
		!strings.HasPrefix(u.Path, "//") && !strings.Contains(u.Path, `\`) &&
		strings.IndexFunc(u.Path, unicode.IsControl) < 0
}
