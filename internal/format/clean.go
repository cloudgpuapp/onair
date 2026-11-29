package format

import "strings"

// Clean makes s safe to put on a terminal: every C0 control (below U+0020), DEL
// (U+007F) and C1 control (U+0080 to U+009F) becomes a space, and invalid UTF-8 becomes
// U+FFFD. A terminal acts on these (ESC and CSI sequences, OSC 52 clipboard writes,
// cursor moves), and many of the strings onair shows were chosen by someone else: a
// certificate's issuer, a profile's name, an application's display name.
//
// Every string that did not originate in this program passes through Clean before it
// is displayed. Clean is for display only: JSON output keeps the values as read, and
// the JSON encoder escapes them.
func Clean(s string) string {
	return strings.Map(func(r rune) rune {
		if r < 0x20 || (r >= 0x7f && r <= 0x9f) {
			return ' '
		}
		return r
	}, s)
}
