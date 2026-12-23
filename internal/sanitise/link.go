package sanitise

import (
	"html"
	"strings"
	"unicode"

	"github.com/LongTermSupport/lts-agentic-mail-adapter/internal/textcheck"
)

// linkTarget reduces a link target to inert text the reader can judge by: the scheme and the
// host, defanged, and nothing after them. The path, query and fragment are sender-writable
// free text (a sentence fits in them), so none of it is kept; only a mailto address survives,
// cut to a plain address character set. ok is false for a target that names no scheme or host
// (a relative link, or nothing).
func (r *run) linkTarget(href string) (target string, ok bool) {
	u := strings.Map(func(c rune) rune {
		if unicode.IsSpace(c) || textcheck.Hidden(c) {
			return -1
		}
		return c
	}, html.UnescapeString(href))
	colon := strings.IndexByte(u, ':')
	if colon <= 0 || !validScheme(asciiLower(u[:colon])) {
		return "", false
	}
	scheme, rest := asciiLower(u[:colon]), u[colon+1:]
	if auth, found := strings.CutPrefix(rest, "//"); found {
		return r.hostTarget(scheme, auth)
	}
	if scheme == "mailto" {
		return "mailto[:]" + rest[:charsetLen(rest, isAddrByte)], true
	}
	return scheme + "[:]", true
}

func (r *run) hostTarget(scheme, authority string) (string, bool) {
	if end := strings.IndexAny(authority, "/?#\\"); end >= 0 {
		authority = authority[:end]
	}
	if at := strings.LastIndexByte(authority, '@'); at >= 0 {
		authority = authority[at+1:]
	}
	host := authority[:charsetLen(authority, isHostByte)]
	if host == "" {
		return "", false
	}
	if len(host) > MaxURLBytes {
		host = host[:MaxURLBytes]
		r.flag(FlagOversize)
	}
	return defang(scheme + "://" + host), true
}

func validScheme(s string) bool {
	return s != "" && isLetter(s[0]) && charsetLen(s, isSchemeByte) == len(s)
}

// isAlnum says c is an ASCII letter or digit.
func isAlnum(c byte) bool {
	return isLetter(c|0x20) || isDigit(c)
}

func isSchemeByte(c byte) bool {
	return isAlnum(c) || c == '+' || c == '.' || c == '-'
}

func isHostByte(c byte) bool {
	return isAlnum(c) || strings.IndexByte(".-:[]_", c) >= 0
}

func isAddrByte(c byte) bool {
	return isAlnum(c) || strings.IndexByte(".-_+@", c) >= 0
}

// charsetLen is the length of the leading run of bytes that pass ok.
func charsetLen(s string, ok func(byte) bool) int {
	n := 0
	for n < len(s) && ok(s[n]) {
		n++
	}
	return n
}

// defang makes a URL inert text: the scheme of an http or https URL is spelled hxxp or hxxps,
// and any other URL has its first colon bracketed.
func defang(u string) string {
	low := asciiLower(u)
	switch {
	case strings.HasPrefix(low, "https://"):
		return "hxxps://" + u[len("https://"):]
	case strings.HasPrefix(low, "http://"):
		return "hxxp://" + u[len("http://"):]
	}
	return strings.Replace(u, ":", "[:]", 1)
}

// defangText makes the bare http and https URLs of running text inert the same way, and breaks
// the markdown image and link syntax so a renderer that did parse the text would find no link.
func (r *run) defangText(s string) string {
	low := asciiLower(s)
	var b strings.Builder
	changed := false
	for i := 0; i < len(s); {
		switch {
		case strings.HasPrefix(low[i:], "https://"):
			b.WriteString("hxxps://")
			i += len("https://")
		case strings.HasPrefix(low[i:], "http://"):
			b.WriteString("hxxp://")
			i += len("http://")
		case strings.HasPrefix(s[i:], "!["):
			b.WriteString("! [")
			i += 2
		case strings.HasPrefix(s[i:], "]("):
			b.WriteString("] (")
			i += 2
		default:
			b.WriteByte(s[i])
			i++
			continue
		}
		changed = true
	}
	if changed {
		r.flag(FlagLinks)
	}
	return b.String()
}
