package sanitise

import (
	"fmt"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

// run holds what one Sanitise call has seen. It lives for that call only.
type run struct {
	flags   map[Flag]struct{}
	trunc   map[string]struct{}
	invalid int
}

func newRun() *run {
	return &run{flags: map[Flag]struct{}{}, trunc: map[string]struct{}{}}
}

func (r *run) flag(f Flag) {
	r.flags[f] = struct{}{}
}

// result returns the flags and truncated field names, sorted; nil when there are none.
func (r *run) result() ([]Flag, []string) {
	var flags []Flag
	for f := range r.flags {
		flags = append(flags, f)
	}
	sort.Slice(flags, func(i, j int) bool { return flags[i] < flags[j] })
	var fields []string
	for n := range r.trunc {
		fields = append(fields, n)
	}
	sort.Strings(fields)
	return flags, fields
}

// repair replaces each invalid UTF-8 byte with U+FFFD, and refuses once the whole message
// has more than MaxInvalidUTF8 of them.
func (r *run) repair(name, s string) (string, error) {
	if utf8.ValidString(s) {
		return s, nil
	}
	var b strings.Builder
	for i := 0; i < len(s); {
		c, size := utf8.DecodeRuneInString(s[i:])
		if c == utf8.RuneError && size == 1 {
			r.invalid++
			if r.invalid > MaxInvalidUTF8 {
				return "", fmt.Errorf("%w (in %s)", ErrInvalidUTF8, name)
			}
			r.flag(FlagInvalidUTF8)
		}
		b.WriteRune(c)
		i += size
	}
	return b.String(), nil
}

func isBidi(c rune) bool {
	return c == 0x061C || c == 0x200E || c == 0x200F ||
		(c >= 0x202A && c <= 0x202E) || (c >= 0x2066 && c <= 0x2069)
}

func isZeroWidth(c rune) bool {
	return (c >= 0x200B && c <= 0x200D) || c == 0x2060 || c == 0xFEFF
}

func isTagChar(c rune) bool {
	return c >= 0xE0000 && c <= 0xE007F
}

func isHiddenFiller(c rune) bool {
	switch c {
	case 0x034F, 0x115F, 0x1160, 0x17B4, 0x17B5, 0x3164, 0xFFA0:
		return true
	}
	return (c >= 0xFE00 && c <= 0xFE0F) || (c >= 0xE0100 && c <= 0xE01EF)
}

// mapRune keeps, rewrites or drops one rune, flagging what it drops.
func (r *run) mapRune(c rune) rune {
	switch {
	case c == '\n' || c == '\t':
		return c
	case unicode.IsControl(c):
		r.flag(FlagControl)
	case isBidi(c):
		r.flag(FlagBidi)
	case isZeroWidth(c):
		r.flag(FlagZeroWidth)
	case isTagChar(c):
		r.flag(FlagTagChars)
	case isHiddenFiller(c) || unicode.In(c, unicode.Cf, unicode.Co):
		r.flag(FlagInvisible)
	case unicode.Is(unicode.Zs, c):
		return ' '
	default:
		return c
	}
	return -1
}

func lineBreaks() *strings.Replacer {
	return strings.NewReplacer(
		"\r\n", "\n", "\r", "\n", "\u2028", "\n", "\u2029", "\n", "\u0085", "\n",
		"\v", " ", "\f", " ",
	)
}

// cleanText normalises line endings, removes invisible and control characters and tidies
// whitespace: trailing blanks go, runs of blank lines become one, the ends are trimmed.
func (r *run) cleanText(s string) string {
	s = lineBreaks().Replace(s)
	return tidy(strings.Map(r.mapRune, s))
}

func tidy(s string) string {
	lines := strings.Split(s, "\n")
	out := make([]string, 0, len(lines))
	blank := false
	for _, l := range lines {
		l = strings.TrimRight(l, " \t")
		if l == "" && blank {
			continue
		}
		blank = l == ""
		out = append(out, l)
	}
	return strings.Trim(strings.Join(out, "\n"), " \t\n")
}

// cleanLine makes a header-like value one line: any line break becomes a space (flagged as a
// header injection attempt), invisible characters go, whitespace runs collapse.
func (r *run) cleanLine(s string) string {
	if strings.ContainsAny(s, "\r\n\u2028\u2029\u0085") {
		r.flag(FlagHeaderInjection)
	}
	s = strings.NewReplacer(
		"\r", " ", "\n", " ", "\u2028", " ", "\u2029", " ", "\u0085", " ", "\t", " ", "\v", " ", "\f", " ",
	).Replace(s)
	return strings.Join(strings.Fields(strings.Map(r.mapRune, s)), " ")
}

// cut shortens s to at most limit bytes on a rune boundary, trims with trim, and records the
// truncation under name.
func (r *run) cut(name, s string, limit int, trim func(string) string) string {
	if len(s) <= limit {
		return s
	}
	n := limit
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	r.flag(FlagOversize)
	r.trunc[name] = struct{}{}
	return trim(s[:n])
}

func trimSpace(s string) string {
	return strings.TrimSpace(s)
}

// field sanitises one single-line value: hard cap, UTF-8 repair, one line, soft bound.
func (r *run) field(name, s string) (string, error) {
	if len(s) > HardHeaderBytes {
		return "", fmt.Errorf("%w (%s)", ErrTooLarge, name)
	}
	s, err := r.repair(name, s)
	if err != nil {
		return "", err
	}
	return r.cut(name, r.cleanLine(s), MaxHeaderBytes, trimSpace), nil
}
