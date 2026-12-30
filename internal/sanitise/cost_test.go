package sanitise

import (
	"strings"
	"testing"
	"time"
)

// Mail that once took time growing with the square of its size. The bound is far above what
// a single pass over the markup needs, so only that kind of growth reaches it.
func TestCraftedStylesCostTimeInProportionToTheirSize(t *testing.T) {
	for name, html := range map[string]string{
		"comments":    "<style>" + strings.Repeat("/**/", 120_000) + "</style><p>a</p>",
		"open calls":  `<p style="transform:` + strings.Repeat("scale(1,", 60_000) + `">a</p>`,
		"one far end": `<p style="transform:` + strings.Repeat("scale(1,", 60_000) + `)">a</p>`,
	} {
		start := time.Now()
		if _, err := Sanitise(markup(html)); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if took := time.Since(start); took > 5*time.Second {
			t.Errorf("%s: took %v", name, took)
		}
	}
}
