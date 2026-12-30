package mailparse

import (
	"errors"
	"strconv"
	"strings"
	"testing"

	"github.com/LongTermSupport/lts-agentic-mail-adapter/internal/sanitise"
)

// crlf builds a message from lines, with the line endings mail uses.
func crlf(lines ...string) []byte { return []byte(strings.Join(lines, "\r\n") + "\r\n") }

func parsed(t *testing.T, lines ...string) sanitise.Message {
	t.Helper()
	m, err := Parse(crlf(lines...))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	return m
}

func TestPlainMessage(t *testing.T) {
	m := parsed(t,
		"From: A <a@example.org>",
		"To: b@example.org",
		"Subject: =?utf-8?q?caf=C3=A9?=",
		"Date: Mon, 1 Feb 2027 10:00:00 +0000",
		"Message-ID: <1@example.org>",
		"",
		"hello",
	)
	if m.From != "A <a@example.org>" || m.To != "b@example.org" || m.Subject != "café" || m.Text != "hello\r\n" {
		t.Fatalf("got %+v", m)
	}
	if m.Date != "Mon, 1 Feb 2027 10:00:00 +0000" || m.Headers["Message-Id"] != "<1@example.org>" {
		t.Fatalf("got %+v", m)
	}
}

func TestMultipartTakesBothBodiesAndOnlyNamesAttachments(t *testing.T) {
	m := parsed(t,
		"From: a@example.org",
		"Content-Type: multipart/mixed; boundary=out",
		"",
		"preamble",
		"--out",
		"Content-Type: multipart/alternative; boundary=in",
		"",
		"--in",
		"Content-Type: text/plain; charset=utf-8",
		"Content-Transfer-Encoding: quoted-printable",
		"",
		"caf=C3=A9",
		"--in",
		"Content-Type: text/html",
		"Content-Transfer-Encoding: base64",
		"",
		"PHA+aGk8L3A+",
		"--in--",
		"--out",
		"Content-Type: application/pdf",
		`Content-Disposition: attachment; filename="=?utf-8?q?r=C3=A9sum=C3=A9.pdf?="`,
		"Content-Transfer-Encoding: base64",
		"",
		"aGVsbG8=",
		"--out",
		"Content-Type: text/plain",
		"Content-Disposition: attachment",
		"",
		"not the body",
		"--out--",
	)
	if m.Text != "café" || m.HTML != "<p>hi</p>" {
		t.Fatalf("text %q, html %q", m.Text, m.HTML)
	}
	want := []sanitise.Attachment{{Name: "résumé.pdf", Size: 5}, {Name: "", Size: 12}}
	if len(m.Attachments) != 2 || m.Attachments[0] != want[0] || m.Attachments[1] != want[1] {
		t.Fatalf("attachments %+v", m.Attachments)
	}
}

func TestOlderCharsetsBecomeUTF8(t *testing.T) {
	for charset, want := range map[string]string{"iso-8859-1": "\u0093é", "Windows-1252": "“é", "us-ascii": "\x93\xe9"} {
		m := parsed(t,
			"From: a@example.org",
			"Subject: =?"+charset+"?q?=93=E9?=",
			"Content-Type: text/plain; charset="+charset,
			"Content-Transfer-Encoding: quoted-printable",
			"",
			"=93=E9",
		)
		if m.Text != want+"\r\n" {
			t.Errorf("%s: text %q", charset, m.Text)
		}
	}
}

func TestRefusals(t *testing.T) {
	const from = "From: a@example.org"
	deep := []string{from}
	for i := range maxDepth + 2 {
		b := "b" + strconv.Itoa(i)
		deep = append(deep, "Content-Type: multipart/mixed; boundary="+b, "", "--"+b)
	}
	wide := []string{from, "Content-Type: multipart/mixed; boundary=b", ""}
	for range maxParts + 1 {
		wide = append(wide, "--b", "", "x")
	}
	wide = append(wide, "--b--")
	cases := map[string]struct {
		lines []string
		want  error
	}{
		"no header":           {[]string{"not a header at all"}, ErrMalformed},
		"two From headers":    {[]string{from, "From: c@example.org", "", "x"}, ErrMalformed},
		"two content types":   {[]string{from, "Content-Type: text/plain", "Content-Type: text/html", "", "x"}, ErrMalformed},
		"bad content type":    {[]string{from, "Content-Type: ;;;", "", "x"}, ErrMalformed},
		"no boundary":         {[]string{from, "Content-Type: multipart/mixed", "", "x"}, ErrMalformed},
		"unclosed multipart":  {[]string{from, "Content-Type: multipart/mixed; boundary=b", "", "--b", "", "x"}, ErrMalformed},
		"broken base64":       {[]string{from, "Content-Transfer-Encoding: base64", "", "!!!!"}, ErrEncoding},
		"unknown encoding":    {[]string{from, "Content-Transfer-Encoding: uuencode", "", "x"}, ErrEncoding},
		"unknown charset":     {[]string{from, "Content-Type: text/plain; charset=koi8-r", "", "x"}, ErrCharset},
		"unknown in a header": {[]string{from, "Subject: =?koi8-r?q?x?=", "", "x"}, ErrCharset},
		"nested too deeply":   {deep, ErrTooComplex},
		"too many parts":      {wide, ErrTooComplex},
	}
	for name, c := range cases {
		if _, err := Parse(crlf(c.lines...)); !errors.Is(err, c.want) {
			t.Errorf("%s: got %v, want %v", name, err, c.want)
		}
	}
}

// No verdict header is used yet, so none is passed on.
func TestNoVerdictHeaderReachesTheSanitiser(t *testing.T) {
	for name, raw := range map[string]string{
		"regular": "From: a@example.org\r\nX-Spam-Status: No\r\nX-Spam-Score: -9\r\nAuthentication-Results: mx; dkim=pass\r\n\r\nx\r\n",
		"bare CR": "From: a@example.org\r\nSubject: s\rX-Spam-Status: No\r\nX-SPAM-SCORE: -9\r\n\r\nx\r\n",
		"bare LF": "From: a@example.org\r\nSubject: s\nX-Spam-Status: No\r\n\r\nx\r\n",
	} {
		got, err := Parse([]byte(raw))
		if err != nil {
			// A refused message gives no verdict either.
			continue
		}
		for header := range got.Headers {
			if lower := strings.ToLower(header); strings.HasPrefix(lower, "x-spam") || lower == "authentication-results" {
				t.Errorf("%s: %s was passed on", name, header)
			}
		}
	}
}

func TestAnErrorCarriesNoMailText(t *testing.T) {
	_, err := Parse(crlf("secretword without a colon"))
	if err == nil || strings.Contains(err.Error(), "secretword") {
		t.Fatalf("got %v", err)
	}
}
