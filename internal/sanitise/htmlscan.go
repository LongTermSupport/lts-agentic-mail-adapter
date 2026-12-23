package sanitise

import (
	"html"
	"strconv"
	"strings"
)

// tagInfo is one parsed tag. Nothing here is ever executed or fetched.
type tagInfo struct {
	name    string
	closing bool
	attrs   map[string]string
	end     int
}

func asciiLower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + 'a' - 'A'
		}
	}
	return string(b)
}

func isLetter(c byte) bool {
	return c >= 'a' && c <= 'z'
}

func isNameByte(c byte) bool {
	return isLetter(c) || (c >= '0' && c <= '9') || c == '-' || c == ':'
}

func isBlank(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' || c == '\v'
}

// parseTag reads the tag whose '<' is at pos. ok is false when the text is no tag at all;
// complete is false when the input ends before the closing '>'.
func parseTag(src, low string, pos int) (info tagInfo, ok, complete bool) {
	i := pos + 1
	if i < len(low) && low[i] == '/' {
		info.closing = true
		i++
	}
	start := i
	for i < len(low) && isNameByte(low[i]) {
		i++
	}
	if i == start || !isLetter(low[start]) {
		return info, false, false
	}
	info.name = low[start:i]
	info.attrs = map[string]string{}
	info.end, complete = parseAttrs(src, low, i, info.attrs)
	return info, true, complete
}

// parseAttrs reads attributes from i up to the closing '>' and returns the index after it.
func parseAttrs(src, low string, i int, attrs map[string]string) (int, bool) {
	n := len(src)
	for i < n {
		for i < n && (isBlank(src[i]) || src[i] == '/') {
			i++
		}
		if i >= n {
			break
		}
		if src[i] == '>' {
			return i + 1, true
		}
		var name, val string
		name, val, i = oneAttr(src, low, i)
		if _, seen := attrs[name]; name != "" && !seen {
			attrs[name] = val
		}
	}
	return n, false
}

// oneAttr reads the attribute that begins at i: its lower-cased name, its value ("" when it has
// none), and the index after it.
func oneAttr(src, low string, i int) (name, val string, next int) {
	n := len(src)
	start := i
	for i < n && !isBlank(src[i]) && src[i] != '=' && src[i] != '>' && src[i] != '/' {
		i++
	}
	name = low[start:i]
	for i < n && isBlank(src[i]) {
		i++
	}
	if i < n && src[i] == '=' {
		val, i = attrValue(src, i+1)
	}
	return name, val, i
}

func attrValue(src string, i int) (string, int) {
	n := len(src)
	for i < n && isBlank(src[i]) {
		i++
	}
	if i < n && (src[i] == '"' || src[i] == '\'') {
		end := strings.IndexByte(src[i+1:], src[i])
		if end < 0 {
			return src[i+1:], n
		}
		return src[i+1 : i+1+end], i + 2 + end
	}
	start := i
	for i < n && !isBlank(src[i]) && src[i] != '>' {
		i++
	}
	return src[start:i], i
}

// skipsContent names the elements whose whole content is dropped.
func skipsContent(name string) bool {
	switch name {
	case "script", "style", "head", "title", "template", "noscript", "iframe", "object", "svg", "math":
		return true
	}
	return false
}

func activeContent(name string) bool {
	return name == "script" || name == "iframe" || name == "object"
}

func isVoid(name string) bool {
	switch name {
	case "br", "hr", "img", "input", "meta", "link", "wbr", "area", "base", "col", "source", "track", "embed":
		return true
	}
	return false
}

func isBlock(name string) bool {
	switch name {
	case "p", "div", "li", "ul", "ol", "tr", "table", "blockquote", "pre", "section", "article",
		"header", "footer", "dl", "dt", "dd", "h1", "h2", "h3", "h4", "h5", "h6", "br", "hr":
		return true
	}
	return false
}

// hiddenDecl says whether one CSS declaration hides the element's text.
func hiddenDecl(prop, val string) bool {
	val = strings.TrimSuffix(val, "!important")
	switch prop {
	case "display":
		return val == "none"
	case "visibility":
		return val == "hidden" || val == "collapse"
	case "color":
		return val == "white" || val == "#fff" || val == "#ffffff" || val == "transparent"
	case "font-size", "opacity":
		return zeroValue(val)
	case "text-indent", "left", "top":
		return strings.HasPrefix(val, "-9")
	}
	return false
}

func zeroValue(v string) bool {
	num := strings.TrimRight(v, "abcdefghijklmnopqrstuvwxyz%")
	return num != "" && strings.Trim(num, "0.") == ""
}

// isHidden says whether the attributes hide the element from a reader.
func isHidden(attrs map[string]string) bool {
	if _, ok := attrs["hidden"]; ok {
		return true
	}
	if c := strings.ReplaceAll(asciiLower(attrs["color"]), " ", ""); c == "white" || c == "#fff" || c == "#ffffff" {
		return true
	}
	style := strings.NewReplacer(" ", "", "\t", "", "\n", "", "\r", "").Replace(asciiLower(html.UnescapeString(attrs["style"])))
	for _, decl := range strings.Split(style, ";") {
		prop, val, found := strings.Cut(decl, ":")
		if found && hiddenDecl(prop, val) {
			return true
		}
	}
	return false
}

func tinyDim(v string) bool {
	n, err := strconv.Atoi(strings.TrimSuffix(strings.TrimSpace(asciiLower(v)), "px"))
	return err == nil && n >= 0 && n <= 1
}
