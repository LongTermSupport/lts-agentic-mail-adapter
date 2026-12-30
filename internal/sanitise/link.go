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
	if len(scheme) > MaxSchemeBytes {
		r.flag(FlagOversize)
		return "", false
	}
	if auth, found := strings.CutPrefix(rest, "//"); found {
		return r.hostTarget(scheme, auth)
	}
	if scheme == "mailto" {
		addr := rest[:charsetLen(rest, isAddrByte)]
		if len(addr) > MaxAddrBytes {
			r.flag(FlagOversize)
			return "", false
		}
		return "mailto[:]" + addr, true
	}
	return scheme + "[:]", true
}

// overlongHost says a host is longer than a host name can be, or holds a label that is.
func overlongHost(host string) bool {
	if len(host) > MaxHostBytes {
		return true
	}
	for _, label := range strings.Split(host, ".") {
		if len(label) > MaxLabelBytes {
			return true
		}
	}
	return false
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
	if overlongHost(host) {
		r.flag(FlagOversize)
		return "", false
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

// textSwap is one rewrite of defangText. A bounded swap only applies where the scheme does not
// continue a word, so metadata: is left alone. A swap with a when test also needs what follows
// the match (lower-cased) to pass it, so prose such as "Data: Q3 report" is left alone.
type textSwap struct {
	from, to string
	bounded  bool
	fold     bool
	when     func(rest string) bool
}

var textSwaps = []textSwap{
	{from: "https://", to: "hxxps://", fold: true},
	{from: "http://", to: "hxxp://", fold: true},
	{from: "ftp://", to: "ftp[:]//", fold: true, bounded: true},
	{from: "data:", to: "data[:]", fold: true, bounded: true, when: dataURLShape},
	{from: "javascript:", to: "javascript[:]", fold: true, bounded: true},
	{from: "vbscript:", to: "vbscript[:]", fold: true, bounded: true},
	{from: "file:", to: "file[:]", fold: true, bounded: true, when: fileURLShape},
	{from: "blob:", to: "blob[:]", fold: true, bounded: true, when: blobURLShape},
	{from: "![", to: "! ["},
	{from: "](", to: "] ("},
}

// dataURLShape says what follows "data:" is the start of a data URL: a media type (word/word),
// ";base64" or a comma.
func dataURLShape(rest string) bool {
	if strings.HasPrefix(rest, ",") || strings.HasPrefix(rest, ";base64") {
		return true
	}
	n := charsetLen(rest, isSchemeByte)
	return n > 0 && n < len(rest) && rest[n] == '/'
}

// fileURLShape says what follows "file:" is a path: a slash, as in file:/x or file:///x.
func fileURLShape(rest string) bool {
	return strings.HasPrefix(rest, "/")
}

// blobURLShape says what follows "blob:" is an http or https URL.
func blobURLShape(rest string) bool {
	return strings.HasPrefix(rest, "http")
}

// swapAt returns the rewrite that applies at s[i], if any; low is s lower-cased.
func swapAt(s, low string, i int) (textSwap, bool) {
	for _, w := range textSwaps {
		src := s
		if w.fold {
			src = low
		}
		if !strings.HasPrefix(src[i:], w.from) {
			continue
		}
		if w.bounded && i > 0 && isAlnum(s[i-1]) {
			continue
		}
		if w.when != nil && !w.when(low[i+len(w.from):]) {
			continue
		}
		return w, true
	}
	return textSwap{}, false
}

// HasLink says s holds something a chat client could show as a link or an image: any URL or
// markdown form defangText rewrites, a mailto address or a bare www. host. It is for text that
// comes back from a model, which is refused rather than rewritten.
func HasLink(s string) bool {
	low := asciiLower(s)
	for i := range len(s) {
		if _, ok := swapAt(s, low, i); ok {
			return true
		}
		if i > 0 && isAlnum(s[i-1]) {
			continue
		}
		for _, prefix := range []string{"mailto:", "www."} {
			if rest, found := strings.CutPrefix(low[i:], prefix); found && rest != "" && isAlnum(rest[0]) {
				return true
			}
		}
	}
	return false
}

// defangText makes the bare http, https, ftp, data, javascript, vbscript, file and blob URLs
// of running text inert the same way, and breaks the markdown image and link syntax so a renderer that did parse the
// text would find no link.
func (r *run) defangText(s string) string {
	low := asciiLower(s)
	var b strings.Builder
	changed := false
	for i := 0; i < len(s); {
		w, ok := swapAt(s, low, i)
		if !ok {
			b.WriteByte(s[i])
			i++
			continue
		}
		b.WriteString(w.to)
		i += len(w.from)
		changed = true
	}
	if changed {
		r.flag(FlagLinks)
	}
	return b.String()
}
