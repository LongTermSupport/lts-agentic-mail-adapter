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
	hides  *hideSet
}

// htmlToText converts src to plain text. Tags, scripts, styles, comments, hidden elements and
// images are dropped; a link keeps its visible text plus its target as inert text.
func (r *run) htmlToText(src string) (string, error) {
	c := &converter{r: r, src: src, low: asciiLower(src), hides: newHideSet()}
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
	content := c.low[c.pos:]
	if end >= 0 {
		content = c.low[c.pos : c.pos+end]
	}
	c.scanStyles(name, content)
	if end < 0 {
		c.r.flag(FlagMalformedHTML)
		c.pos = len(c.src)
		return
	}
	c.pos += end
	c.skipPast('>', 0)
}

// scanStyles reads the style blocks of a skipped element (a style element, or a head that holds
// some): a block with a hiding rule is flagged, and what it hides is dropped wherever it is
// named later in the document.
func (c *converter) scanStyles(name, content string) {
	blocks := []string{}
	switch name {
	case "style":
		blocks = append(blocks, content)
	case "head":
		blocks = styleBlocks(content)
	}
	for _, css := range blocks {
		if c.hides.scan(css) {
			c.r.flag(FlagHiddenText)
		}
	}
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
	c.closeImplied(info.name)
	if len(c.stack) >= MaxHTMLDepth {
		return ErrHTMLTooDeep
	}
	hidden := isHidden(info.attrs) || c.hides.matches(info.name, info.attrs)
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

// closeImplied ends the open element a new p, li, td, th, tr, dd, dt or option implies the end
// of, as HTML does, so a long run of unclosed paragraphs is not read as deep nesting. The
// search stops at a list, table or other container, which holds a nested one of its own.
func (c *converter) closeImplied(name string) {
	for i := len(c.stack) - 1; i >= 0; i-- {
		open := c.stack[i].name
		if impliesEnd(name, open) {
			for len(c.stack) > i {
				c.pop()
			}
			return
		}
		if isContainer(open) {
			return
		}
	}
}

// impliesEnd says a new element of name ends an open element of the name open.
func impliesEnd(name, open string) bool {
	switch name {
	case "p", "li", "tr", "option":
		return open == name
	case "td", "th":
		return open == "td" || open == "th"
	case "dd", "dt":
		return open == "dd" || open == "dt"
	}
	return false
}

func isContainer(name string) bool {
	switch name {
	case "ul", "ol", "dl", "table", "select", "div", "blockquote", "section", "article":
		return true
	}
	return false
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
	target, ok := c.r.linkTarget(href)
	if !ok {
		return
	}
	c.r.flag(FlagLinks)
	c.out = append(c.out, " ("+target+")"...)
	c.space = false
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
