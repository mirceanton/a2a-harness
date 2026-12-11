package icons

import (
	"strings"
	"testing"
)

// Golden tiles: letters follow the split rule (first letter of up to two
// words), colours are the FNV-1a pick from the --avatar-* palette, pinned here.
func TestInitialsGoldenSVG(t *testing.T) {
	cases := []struct {
		name, displayName, letters, bg, fg string
	}{
		{"homelab-team", "Homelab Team", "HT", "#3b2a66", "#c4b5fd"},
		{"truenas-agent", "Truenas Agent", "TA", "#134e4a", "#5eead4"},
		{"mikrotik-agent", "", "MA", "#1e3a5f", "#93c5fd"},
		{"solo", "Solo", "S", "#5a2e0e", "#fdba74"},
		{"repo-engineer", "Repo Engineer ✎", "RE", "", ""}, // explicit display name wins
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			displayName := tc.displayName
			if displayName == "" {
				displayName = tc.name
			}
			letters := initials(displayName)
			if letters != tc.letters {
				t.Fatalf("initials = %q, want %q", letters, tc.letters)
			}
			p := paletteFor(tc.name)
			if tc.bg != "" && (p[0] != tc.bg || p[1] != tc.fg) {
				t.Fatalf("palette = %v, want [%s %s]", p, tc.bg, tc.fg)
			}
			svg := string(svgTile(letters, p[0], p[1], displayName))
			for _, want := range []string{
				`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 64 64"`,
				`<rect width="64" height="64" rx="17" fill="` + p[0] + `"/>`,
				`fill="` + p[1] + `">` + letters + `</text>`,
				`font-weight="600"`,
				`font-family="Inter, ui-sans-serif, system-ui, -apple-system, 'Segoe UI', Roboto, 'Helvetica Neue', Arial, sans-serif"`,
			} {
				if !strings.Contains(svg, want) {
					t.Errorf("SVG missing %q:\n%s", want, svg)
				}
			}
			for _, banned := range []string{"<script", "<image", "href=", "url(", "@import", "<foreignObject"} {
				if strings.Contains(svg, banned) {
					t.Errorf("SVG must not carry active or external content (%q):\n%s", banned, svg)
				}
			}
		})
	}
}

func TestInitialsRules(t *testing.T) {
	cases := []struct{ in, want string }{
		{"homelab-team", "HT"},
		{"truenas_agent", "TA"},
		{"Homelab Team", "HT"},
		{"gitops-fixer", "GF"},
		{"a-b-c", "AB"}, // at most two letters
		{"solo", "S"},
		{"école-team", "ÉT"},
		{"", ""},
		{"---", ""},
	}
	for _, tc := range cases {
		if got := initials(tc.in); got != tc.want {
			t.Errorf("initials(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestPaletteDeterministic(t *testing.T) {
	for _, name := range []string{"homelab-team", "truenas-agent", "mikrotik-agent"} {
		first, second := paletteFor(name), paletteFor(name)
		if first != second {
			t.Fatalf("palette for %s is not deterministic", name)
		}
	}
	seen := map[[2]string]bool{}
	for _, name := range []string{"homelab-team", "truenas-agent", "mikrotik-agent", "rca-agent", "gitops-fixer"} {
		seen[paletteFor(name)] = true
	}
	if len(seen) < 2 {
		t.Fatal("the mockup names must not all land on one colour")
	}
}

func TestSVGTileEscapesLettersAndLabel(t *testing.T) {
	svg := string(svgTile("A&B", "#000000", "#ffffff", `<script>"x"</script>`))
	if strings.Contains(svg, "<script>") || strings.Contains(svg, "A&B<") {
		t.Fatalf("SVG not escaped:\n%s", svg)
	}
	if !strings.Contains(svg, "A&amp;B") || !strings.Contains(svg, "&lt;script&gt;") {
		t.Fatalf("SVG missing escaped forms:\n%s", svg)
	}
}
