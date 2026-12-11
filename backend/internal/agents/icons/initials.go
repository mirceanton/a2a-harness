package icons

import (
	"fmt"
	"hash/fnv"
	"strings"
	"unicode"
)

// avatarPalette mirrors the --avatar-* tokens in frontend/src/lib/theme/tokens.css
// (the mockup initials tiles): background first, text second.
var avatarPalette = [][2]string{
	{"#134e4a", "#5eead4"}, // teal
	{"#5a2e0e", "#fdba74"}, // orange
	{"#14532d", "#86efac"}, // green
	{"#3b2a66", "#c4b5fd"}, // purple
	{"#1e3a5f", "#93c5fd"}, // blue
}

// svgFontStack is bundled into every tile so no external font is loaded.
const svgFontStack = "Inter, ui-sans-serif, system-ui, -apple-system, 'Segoe UI', Roboto, 'Helvetica Neue', Arial, sans-serif"

func isWordSep(r rune) bool { return r == '-' || r == '_' || r == ' ' }

// initials takes the first letter of up to the first two words, split on
// '-', '_' and space: gitops-fixer -> GF, "Repo Engineer" -> RE. (The mockup
// tiles carry hand-picked brand codes — HL for HomeLab, TN for TrueNAS — that
// no general initials rule reproduces; the split rule is the spec.)
func initials(displayName string) string {
	out := make([]rune, 0, 2)
	for _, w := range strings.FieldsFunc(displayName, isWordSep) {
		if len(out) == 2 {
			break
		}
		out = append(out, unicode.ToUpper([]rune(w)[0]))
	}
	return string(out)
}

// paletteFor derives the tile colour deterministically from the agent name.
func paletteFor(name string) [2]string {
	h := fnv.New32a()
	_, _ = h.Write([]byte(name))
	return avatarPalette[int(h.Sum32())%len(avatarPalette)]
}

var xmlEscaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&#34;", "'", "&#39;")

// svgTile renders the mockup tile: rounded square, centred letters, bundled
// font stack. Proportions follow the 22px mockup tile (radius 6, font 10/600).
func svgTile(letters, bg, fg, label string) []byte {
	return []byte(fmt.Sprintf(
		`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 64 64" width="64" height="64" role="img" aria-label="%s">`+
			`<rect width="64" height="64" rx="17" fill="%s"/>`+
			`<text x="32" y="32" text-anchor="middle" dominant-baseline="central" font-family="%s" font-size="29" font-weight="600" fill="%s">%s</text>`+
			`</svg>`,
		xmlEscaper.Replace(label), bg, svgFontStack, fg, xmlEscaper.Replace(letters)))
}
