package sanitise

import (
	"html"
	"strings"
	"unicode"
	"unicode/utf8"
)

type element struct {
	name   string
	hidden bool
	href   string
	start  int
}

// converter turns HTML into text by reading it as data: no script runs, nothing is fetched,
// no entity beyond the character references of the standard html package is resolved.
type converter struct {
	r      *run
	src    string
	low    string
	pos    int
	out    []byte
	stack  []element
	hidden int
	space  bool
}

// htmlToText converts src to plain text. Tags, scripts, styles, comments, hidden elements and
// images are dropped; a link keeps its visible text plus its target as inert text.
func (r *run) htmlToText(src string) (string, error) {
	c := &converter{r: r, src: src, low: asciiLower(src)}
	for c.pos < len(c.src) {
		lt := strings.IndexByte(c.src[c.pos:], '<')
		if lt < 0 {
			c.text(c.src[c.pos:])
			break
		}
		c.text(c.src[c.pos : c.pos+lt])
		c.pos += lt
		if err := c.markup(); err != nil {
			return "", err
		}
	}
	for len(c.stack) > 0 {
		c.pop()
	}
	return string(c.out), nil
}

func (c *converter) markup() error {
	rest := c.low[c.pos:]
	switch {
	case strings.HasPrefix(rest, "<!--"):
		c.comment()
	case strings.HasPrefix(rest, "<!"), strings.HasPrefix(rest, "<?"):
		c.skipPast('>', 0)
	default:
		return c.tag()
	}
	return nil
}

func (c *converter) comment() {
	c.r.flag(FlagHTMLComment)
	end := strings.Index(c.low[c.pos+4:], "-->")
	if end < 0 {
		c.r.flag(FlagMalformedHTML)
		c.pos = len(c.src)
		return
	}
	c.pos += 4 + end + 3
}

// skipPast moves to just after the next b at or beyond from; with none, the rest is dropped.
func (c *converter) skipPast(b byte, from int) {
	idx := strings.IndexByte(c.src[c.pos+from:], b)
	if idx < 0 {
		c.r.flag(FlagMalformedHTML)
		c.pos = len(c.src)
		return
	}
	c.pos += from + idx + 1
}

func (c *converter) tag() error {
	info, ok, complete := parseTag(c.src, c.low, c.pos)
	if !ok {
		c.pos++
		c.text("<")
		return nil
	}
	if !complete {
		c.r.flag(FlagMalformedHTML)
		c.pos = len(c.src)
		return nil
	}
	c.pos = info.end
	if info.closing {
		c.closeTag(info.name)
		return nil
	}
	return c.openTag(info)
}

func (c *converter) openTag(info tagInfo) error {
	switch {
	case skipsContent(info.name):
		c.skipElement(info.name)
	case isVoid(info.name):
		c.void(info)
	default:
		return c.push(info)
	}
	return nil
}

func (c *converter) skipElement(name string) {
	if activeContent(name) {
		c.r.flag(FlagHTMLScript)
	}
	end := strings.Index(c.low[c.pos:], "</"+name)
	if end < 0 {
		c.r.flag(FlagMalformedHTML)
		c.pos = len(c.src)
		return
	}
	c.pos += end
	c.skipPast('>', 0)
}

func (c *converter) void(info tagInfo) {
	switch info.name {
	case "br", "hr":
		c.newline()
	case "img":
		if tinyDim(info.attrs["width"]) || tinyDim(info.attrs["height"]) {
			c.r.flag(FlagTrackingPixel)
		}
	}
}

func (c *converter) push(info tagInfo) error {
	if len(c.stack) >= MaxHTMLDepth {
		return ErrHTMLTooDeep
	}
	hidden := isHidden(info.attrs)
	if hidden {
		c.r.flag(FlagHiddenText)
	} else {
		c.blockBreak(info.name)
	}
	c.stack = append(c.stack, element{name: info.name, hidden: hidden, href: info.attrs["href"], start: len(c.out)})
	if hidden {
		c.hidden++
	}
	return nil
}

func (c *converter) blockBreak(name string) {
	if isBlock(name) {
		c.newline()
	} else if name == "td" || name == "th" {
		c.text(" ")
	}
}

func (c *converter) closeTag(name string) {
	idx := -1
	for i := len(c.stack) - 1; i >= 0; i-- {
		if c.stack[i].name == name {
			idx = i
			break
		}
	}
	if idx < 0 {
		return
	}
	for len(c.stack) > idx {
		c.pop()
	}
	c.blockBreak(name)
}

func (c *converter) pop() {
	e := c.stack[len(c.stack)-1]
	c.stack = c.stack[:len(c.stack)-1]
	if e.name == "a" && e.href != "" && !e.hidden && c.hidden == 0 {
		c.link(e.href)
	}
	if e.hidden {
		c.hidden--
	}
}

// link appends the target as inert text: the scheme is defanged and nothing is a live URL.
func (c *converter) link(href string) {
	u := strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) || unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Co) {
			return -1
		}
		return r
	}, html.UnescapeString(href))
	if u == "" {
		return
	}
	c.r.flag(FlagLinks)
	if len(u) > MaxURLBytes {
		n := MaxURLBytes
		for n > 0 && !utf8.RuneStart(u[n]) {
			n--
		}
		u = u[:n]
		c.r.flag(FlagOversize)
	}
	c.out = append(c.out, " ("+defang(u)+")"...)
	c.space = false
}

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

func (c *converter) newline() {
	if c.hidden > 0 || len(c.out) == 0 || c.out[len(c.out)-1] == '\n' {
		return
	}
	c.out = append(c.out, '\n')
	c.space = false
}

// text appends character data with references decoded and whitespace collapsed.
func (c *converter) text(s string) {
	if c.hidden > 0 || s == "" {
		return
	}
	for _, ch := range html.UnescapeString(s) {
		if unicode.IsSpace(ch) {
			c.space = true
			continue
		}
		c.flushSpace()
		c.out = utf8.AppendRune(c.out, ch)
	}
	c.flushSpace()
}

func (c *converter) flushSpace() {
	if !c.space {
		return
	}
	c.space = false
	if n := len(c.out); n > 0 && c.out[n-1] != '\n' && c.out[n-1] != ' ' {
		c.out = append(c.out, ' ')
	}
}
