package sanitise

import (
	"context"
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
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		done := make(chan error, 1)
		go func() {
			_, err := Sanitise(markup(html))
			done <- err
		}()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("%s: %v", name, err)
			}
		case <-ctx.Done():
			t.Errorf("%s: not done in time", name)
		}
		cancel()
	}
}

// "<!-->" and "<!--->" are whole comments to a mail client, so what follows them is shown.
func TestAnEmptyCommentDoesNotHideWhatFollows(t *testing.T) {
	for _, empty := range []string{"<!-->", "<!--->"} {
		got, err := Sanitise(markup("<p>" + empty + "shown<!-- -->after</p>"))
		if err != nil || !strings.Contains(got.Body, "shown") {
			t.Errorf("%s: %q, %v", empty, got.Body, err)
		}
	}
}
