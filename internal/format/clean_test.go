package format

import (
	"strings"
	"testing"
	"time"

	"github.com/phspagiari/onair/internal/model"
)

func TestClean(t *testing.T) {
	cases := []struct{ name, in, want string }{
		{"empty", "", ""},
		{"plain", "Example Corp", "Example Corp"},
		{"accents and CJK pass through", "Café Zoom 会議 — ok → … ●", "Café Zoom 会議 — ok → … ●"},
		{"OSC 52 clipboard write", "\x1b]52;c;AAAA\x07", " ]52;c;AAAA "},
		{"C1 CSI", "\u009b31m", " 31m"},
		{"every C1 control", "a\u0080b\u008dc\u009fd", "a b c d"},
		{"tab", "a\tb", "a b"},
		{"newline and carriage return", "a\nb\rc", "a b c"},
		{"DEL", "a\x7fb", "a b"},
		{"NUL and low controls", "a\x00b\x01c\x1fd", "a b c d"},
		{"invalid UTF-8", "a\xffb", "a�b"},
		{"truncated multibyte sequence", "caf\xc3", "caf�"},
		{"first non-control rune is kept", " ¡", " ¡"},
	}
	for _, c := range cases {
		if got := Clean(c.in); got != c.want {
			t.Errorf("%s: Clean(%q) = %q, want %q", c.name, c.in, got, c.want)
		}
	}
}

// Whatever goes in, nothing a terminal would act on comes out.
func TestCleanLeavesNoControlCharacters(t *testing.T) {
	var b strings.Builder
	for r := rune(0); r < 0x100; r++ {
		b.WriteRune(r)
	}
	b.WriteString("\xff\xfe\xc3")
	out := Clean(b.String())
	for _, r := range out {
		if r < 0x20 || (r >= 0x7f && r <= 0x9f) {
			t.Fatalf("control character %U survived in %q", r, out)
		}
	}
}

// ViaText shows a browser site and profile that a web page or a profile file chose.
func TestViaTextIsClean(t *testing.T) {
	v := &model.Via{Origin: "https://evil.example.com\x1b]52;c;AAAA\x07", Profile: "P\u009b31m", Confidence: model.ConfLikely}
	got := ViaText(v, time.UTC, time.Now())
	if strings.ContainsAny(got, "\x1b\x07") || strings.ContainsRune(got, '\u009b') {
		t.Errorf("ViaText = %q carries a control character", got)
	}
	if !strings.HasPrefix(got, "likely evil.example.com") {
		t.Errorf("ViaText = %q", got)
	}
}
