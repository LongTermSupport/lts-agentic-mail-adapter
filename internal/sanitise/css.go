package sanitise

import (
	"strconv"
	"strings"
)

// How a declaration list treats the text it styles.
const (
	showsText = iota
	suspectText
	hidesText
)

// nearWhite is the channel value from which a colour counts as white on the usual page.
const nearWhite = 250

// hideSet is what the style blocks of one document hide: the classes, ids and bare tag names
// of every rule that hides its text. Nothing in it is ever applied to a page; it only decides
// which elements the converter drops.
type hideSet struct {
	classes map[string]struct{}
	ids     map[string]struct{}
	tags    map[string]struct{}
}

func newHideSet() *hideSet {
	return &hideSet{
		classes: map[string]struct{}{},
		ids:     map[string]struct{}{},
		tags:    map[string]struct{}{},
	}
}

// squash lower-cases s, drops CSS comments and collapses every whitespace run to one space.
func squash(s string) string {
	rest := asciiLower(s)
	var out strings.Builder
	for {
		start := strings.Index(rest, "/*")
		if start < 0 {
			out.WriteString(rest)
			break
		}
		out.WriteString(rest[:start])
		end := strings.Index(rest[start+2:], "*/")
		if end < 0 {
			break
		}
		out.WriteByte(' ')
		rest = rest[start+2+end+2:]
	}
	return strings.Join(strings.Fields(out.String()), " ")
}

// scan reads one style block and says whether it holds a rule that hides, or might hide, text.
// A backslash (a CSS escape can spell any property) counts as a hiding rule: what cannot be
// judged is flagged, never passed as clean.
func (h *hideSet) scan(css string) bool {
	css = squash(css)
	found := strings.Contains(css, `\`)
	for _, chunk := range strings.Split(css, "}") {
		parts := strings.Split(chunk, "{")
		if len(parts) < 2 {
			continue
		}
		switch declKind(parts[len(parts)-1]) {
		case hidesText:
			found = true
			h.add(parts[len(parts)-2])
		case suspectText:
			found = true
		}
	}
	return found
}

func isNameChar(c byte) bool {
	return isLetter(c) || isDigit(c) || c == '-' || c == '_'
}

func isDigit(c byte) bool {
	return c >= '0' && c <= '9'
}

func nameLen(s string) int {
	n := 0
	for n < len(s) && isNameChar(s[n]) {
		n++
	}
	return n
}

func digitLen(s string) int {
	n := 0
	for n < len(s) && isDigit(s[n]) {
		n++
	}
	return n
}

// add records the classes and ids a selector list names and, when a selector is one bare tag
// name, that tag.
func (h *hideSet) add(selectors string) {
	for _, sel := range strings.Split(selectors, ",") {
		sel = strings.TrimSpace(sel)
		if sel != "" && isLetter(sel[0]) && nameLen(sel) == len(sel) {
			h.tags[sel] = struct{}{}
		}
		for i := 0; i < len(sel); i++ {
			if sel[i] == '.' || sel[i] == '#' {
				h.name(sel[i], sel[i+1:i+1+nameLen(sel[i+1:])])
			}
		}
	}
}

func (h *hideSet) name(kind byte, name string) {
	switch {
	case name == "":
	case kind == '.':
		h.classes[name] = struct{}{}
	default:
		h.ids[name] = struct{}{}
	}
}

// matches says whether a style block hid an element with this tag name and these attributes.
func (h *hideSet) matches(name string, attrs map[string]string) bool {
	if _, ok := h.tags[name]; ok {
		return true
	}
	if _, ok := h.ids[asciiLower(strings.TrimSpace(attrs["id"]))]; ok {
		return true
	}
	for _, class := range strings.Fields(asciiLower(attrs["class"])) {
		if _, ok := h.classes[class]; ok {
			return true
		}
	}
	return false
}

// declKind judges a declaration list: it hides, it is only suspect (a box that clips), or it
// shows.
func declKind(decls string) int {
	kind := showsText
	for _, decl := range strings.Split(decls, ";") {
		prop, val, found := strings.Cut(decl, ":")
		if !found {
			continue
		}
		prop, val = strings.TrimSpace(prop), cleanValue(val)
		switch {
		case hiddenDecl(prop, val):
			return hidesText
		case prop == "overflow" && strings.Contains(val, "hidden"):
			kind = suspectText
		}
	}
	return kind
}

func cleanValue(v string) string {
	if i := strings.IndexByte(v, '!'); i >= 0 {
		v = v[:i]
	}
	return strings.TrimSpace(v)
}

// hiddenDecl says whether one declaration, already lower-cased and trimmed, hides the
// element's text from a reader.
func hiddenDecl(prop, val string) bool {
	switch prop {
	case "display":
		return val == "none"
	case "visibility":
		return val == "hidden" || val == "collapse"
	case "color":
		return hiddenColour(val)
	case "font-size":
		return tinyFont(val)
	case "opacity", "line-height", "max-height", "width", "height":
		return zeroValue(val)
	case "mso-hide":
		return val == "all"
	case "clip":
		return strings.HasPrefix(val, "rect(") || strings.HasPrefix(val, "inset(")
	case "clip-path":
		return val != "" && val != "none"
	case "transform":
		return zeroScale(val)
	case "text-indent", "left", "top", "right", "bottom", "margin-left", "margin-top":
		return farOffscreen(val)
	}
	return false
}

func zeroValue(v string) bool {
	num := strings.TrimRight(v, "abcdefghijklmnopqrstuvwxyz%")
	return num != "" && strings.Trim(num, "0.") == ""
}

// scaleFuncs maps a transform function that scales to the positions of its arguments that
// scale an axis; a nil list means every argument does.
var scaleFuncs = map[string][]int{
	"scale(":   nil,
	"scalex(":  nil,
	"scaley(":  nil,
	"scale3d(": nil,
	"matrix(":  {0, 3},
}

// zeroScale says a transform scales to nothing: a scale, scalex, scaley or scale3d with any
// zero argument, or a matrix whose a or d component is zero. The determinant is not computed,
// so a matrix that collapses another way is kept.
func zeroScale(v string) bool {
	for fn, at := range scaleFuncs {
		if zeroCall(v, fn, at) {
			return true
		}
	}
	return false
}

// zeroCall says any occurrence of the function fn in v scales to nothing.
func zeroCall(v, fn string, at []int) bool {
	for rest := v; ; {
		i := strings.Index(rest, fn)
		if i < 0 {
			return false
		}
		args := rest[i+len(fn):]
		rest = args
		// The arguments end at the bracket that closes the call or opens one inside
		// it, so no stretch of v is read for more than one call.
		end := strings.IndexAny(args, "()")
		if end >= 0 {
			args = args[:end]
		}
		if zeroArg(strings.Split(args, ","), at) {
			return true
		}
		// With no bracket left there is no later call to judge.
		if end < 0 {
			return false
		}
	}
}

// zeroArg says one of the chosen arguments (all of them when at is nil) is zero.
func zeroArg(args []string, at []int) bool {
	if at == nil {
		for _, a := range args {
			if zeroValue(strings.TrimSpace(a)) {
				return true
			}
		}
		return false
	}
	for _, i := range at {
		if i < len(args) && zeroValue(strings.TrimSpace(args[i])) {
			return true
		}
	}
	return false
}

// tinyFont says a size is zero in any unit, or one pixel or point or less.
func tinyFont(v string) bool {
	if zeroValue(v) {
		return true
	}
	for _, unit := range []string{"px", "pt"} {
		if num, ok := strings.CutSuffix(v, unit); ok {
			n, err := strconv.ParseFloat(num, 64)
			return err == nil && n <= 1
		}
	}
	return false
}

// farOffscreen says an offset is a negative number of three or more digits, such as -100px.
func farOffscreen(v string) bool {
	digits, ok := strings.CutPrefix(v, "-")
	return ok && digitLen(digits) >= 3
}

// hiddenColour says a colour is white, near white or transparent: text in it vanishes on the
// usual page.
func hiddenColour(v string) bool {
	switch {
	case v == "white" || v == "transparent":
		return true
	case strings.HasPrefix(v, "#"):
		return hexHidden(v[1:])
	case strings.HasPrefix(v, "rgb"):
		return rgbHidden(v)
	}
	return false
}

// hexHidden judges #rgb, #rgba, #rrggbb and #rrggbbaa.
func hexHidden(h string) bool {
	if len(h) != 3 && len(h) != 4 && len(h) != 6 && len(h) != 8 {
		return false
	}
	width := 1
	if len(h) > 4 {
		width = 2
	}
	var ch []int
	for i := 0; i+width <= len(h); i += width {
		n, err := strconv.ParseUint(h[i:i+width], 16, 8)
		if err != nil {
			return false
		}
		if width == 1 {
			n *= 17
		}
		ch = append(ch, int(n))
	}
	return (ch[0] >= nearWhite && ch[1] >= nearWhite && ch[2] >= nearWhite) || (len(ch) == 4 && ch[3] == 0)
}

// rgbHidden judges rgb() and rgba() in the comma and the space syntax.
func rgbHidden(v string) bool {
	open := strings.IndexByte(v, '(')
	if open < 0 {
		return false
	}
	args := strings.TrimSuffix(strings.TrimSpace(v[open+1:]), ")")
	f := strings.FieldsFunc(args, func(r rune) bool { return r == ',' || r == ' ' || r == '/' })
	if len(f) < 3 {
		return false
	}
	if len(f) == 4 && zeroValue(f[3]) {
		return true
	}
	for _, c := range f[:3] {
		if channel(c) < nearWhite {
			return false
		}
	}
	return true
}

// channel reads one colour channel, a number or a percentage, on the 0..255 scale; a value it
// cannot read is 0, so it never counts as white.
func channel(s string) float64 {
	n, err := strconv.ParseFloat(strings.TrimSuffix(s, "%"), 64)
	if err != nil {
		return 0
	}
	if strings.HasSuffix(s, "%") {
		return n * 255 / 100
	}
	return n
}

// styleBlocks returns the content of every <style> element in lower-cased markup.
func styleBlocks(low string) []string {
	var blocks []string
	for {
		start := strings.Index(low, "<style")
		if start < 0 {
			return blocks
		}
		gt := strings.IndexByte(low[start:], '>')
		if gt < 0 {
			return blocks
		}
		low = low[start+gt+1:]
		end := strings.Index(low, "</style")
		if end < 0 {
			return append(blocks, low)
		}
		blocks = append(blocks, low[:end])
		low = low[end:]
	}
}
