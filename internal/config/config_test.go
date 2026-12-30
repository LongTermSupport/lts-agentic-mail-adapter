package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/LongTermSupport/lts-agentic-mail-adapter/internal/budget"
)

const fakeWords = "not a real one"

func serveVars() map[string]string {
	return map[string]string{
		"MAIL_ADAPTER_INBOX_ID":                 "team",
		"MAIL_ADAPTER_BUDGET_PER_DAY":           "50",
		"MAIL_ADAPTER_BUDGET_PER_INBOX_PER_DAY": "20",
		"MAIL_ADAPTER_BUDGET_RESERVE":           "5",
		"MAIL_ADAPTER_BUDGET_STATE_FILE":        "/var/lib/adapter/budget.json",
		"MAIL_ADAPTER_QUEUE_FILE":               "/var/lib/adapter/queue.json",
		"MAIL_ADAPTER_QUEUE_MAX":                "100",
		"MAIL_ADAPTER_SOCKET":                   "/run/adapter/reader.sock",
		"MAIL_ADAPTER_READER_TOKEN":             fakeWords,
	}
}

func fetchVars() map[string]string {
	return map[string]string{
		"MAIL_ADAPTER_IMAP_HOST":         "imap.example.org",
		"MAIL_ADAPTER_IMAP_PORT":         "993",
		"MAIL_ADAPTER_IMAP_TLS_NAME":     "mail.example.org",
		"MAIL_ADAPTER_IMAP_USER":         "team@example.org",
		"MAIL_ADAPTER_IMAP_PASSWORD":     fakeWords,
		"MAIL_ADAPTER_IMAP_MAILBOX":      "INBOX",
		"MAIL_ADAPTER_MAX_MESSAGE_BYTES": "1048576",
		"MAIL_ADAPTER_QUEUE_FILE":        "/var/lib/adapter/queue.json",
		"MAIL_ADAPTER_QUEUE_MAX":         "100",
	}
}

func postVars() map[string]string {
	return map[string]string{
		"MAIL_ADAPTER_BUS_URL":    "https://bus.example.org",
		"MAIL_ADAPTER_BUS_ROOM":   "!mail:example.org",
		"MAIL_ADAPTER_BUS_TOKEN":  fakeWords,
		"MAIL_ADAPTER_QUEUE_FILE": "/var/lib/adapter/queue.json",
	}
}

// loaders are the three programs' configurations and a whole environment for each.
var loaders = map[string]struct {
	load func([]string) (Config, error)
	good func() map[string]string
}{
	"serve": {LoadServe, serveVars},
	"fetch": {LoadFetch, fetchVars},
	"post":  {LoadPost, postVars},
}

func environ(vars map[string]string) []string {
	out := []string{"PATH=/bin", "HOME=/"}
	for k, v := range vars {
		out = append(out, k+"="+v)
	}
	sort.Strings(out)
	return out
}

func TestLoadServeReadsEveryField(t *testing.T) {
	c, err := LoadServe(environ(serveVars()))
	if err != nil {
		t.Fatalf("LoadServe: %v", err)
	}
	if c.InboxID != "team" || c.ReaderToken.Reveal() != fakeWords || c.Socket != "/run/adapter/reader.sock" {
		t.Fatalf("got %+v", c)
	}
	if c.Budget != (budget.Limits{PerDay: 50, PerInboxPerDay: 20, Reserve: 5}) || c.BudgetStateFile != "/var/lib/adapter/budget.json" {
		t.Fatalf("budget %+v %q", c.Budget, c.BudgetStateFile)
	}
	if c.QueueFile != "/var/lib/adapter/queue.json" || c.QueueMax != 100 {
		t.Fatalf("queue %+v", c)
	}
}

func TestLoadFetchReadsEveryField(t *testing.T) {
	c, err := LoadFetch(environ(fetchVars()))
	if err != nil {
		t.Fatalf("LoadFetch: %v", err)
	}
	if c.IMAPHost != "imap.example.org" || c.IMAPPort != 993 || c.IMAPTLSName != "mail.example.org" {
		t.Fatalf("server %+v", c)
	}
	if c.IMAPUser != "team@example.org" || c.IMAPMailbox != "INBOX" || c.IMAPPassword.Reveal() != fakeWords {
		t.Fatalf("mailbox %+v", c)
	}
	if c.MaxMessageBytes != 1048576 || c.QueueFile != "/var/lib/adapter/queue.json" || c.QueueMax != 100 {
		t.Fatalf("got %+v", c)
	}
}

// No program holds another's secret: it will not start with it set.
func TestEachProgramRefusesTheOthersVariables(t *testing.T) {
	for name, l := range loaders {
		for other, o := range loaders {
			for variable, value := range o.good() {
				vars := l.good()
				if _, shared := vars[variable]; shared {
					continue
				}
				vars[variable] = value
				_, err := l.load(environ(vars))
				if !errors.Is(err, ErrConfig) || !strings.Contains(err.Error(), variable) || strings.Contains(err.Error(), fakeWords) {
					t.Errorf("%s with %s's %s: got %v", name, other, variable, err)
				}
			}
		}
	}
}

func TestLoadPostReadsEveryField(t *testing.T) {
	c, err := LoadPost(environ(postVars()))
	if err != nil {
		t.Fatalf("LoadPost: %v", err)
	}
	if c.BusURL != "https://bus.example.org" || c.BusRoom != "!mail:example.org" || c.BusToken.Reveal() != fakeWords || c.QueueFile == "" {
		t.Fatalf("got %+v", c)
	}
}

func TestEveryVariableIsRequired(t *testing.T) {
	for program, l := range loaders {
		for name := range l.good() {
			vars := l.good()
			delete(vars, name)
			if _, err := l.load(environ(vars)); !errors.Is(err, ErrConfig) || !strings.Contains(err.Error(), name) {
				t.Errorf("%s without %s: got %v", program, name, err)
			}
		}
	}
}

func TestBadValuesNameTheVariableAndNotTheValue(t *testing.T) {
	bad := map[string][]string{
		"MAIL_ADAPTER_IMAP_HOST":                {"", "zzvalue ", "zzvalue/x", "zzvalue:993"},
		"MAIL_ADAPTER_IMAP_PORT":                {"", "zzvalue", "0", "70000"},
		"MAIL_ADAPTER_IMAP_TLS_NAME":            {"", "zzvalue ", "zzvalue:993"},
		"MAIL_ADAPTER_IMAP_USER":                {"", "zzvalue\n", "zzvalué"},
		"MAIL_ADAPTER_IMAP_PASSWORD":            {"", "zzvalue\r\n"},
		"MAIL_ADAPTER_IMAP_MAILBOX":             {"", "zzvalue\x00"},
		"MAIL_ADAPTER_INBOX_ID":                 {"", "zzvalue" + strings.Repeat("x", budget.MaxInboxIDLen)},
		"MAIL_ADAPTER_MAX_MESSAGE_BYTES":        {"", "zzvalue", "0", "-1", "999999999999"},
		"MAIL_ADAPTER_BUDGET_PER_DAY":           {"zzvalue", "0"},
		"MAIL_ADAPTER_BUDGET_PER_INBOX_PER_DAY": {"zzvalue", "60"},
		"MAIL_ADAPTER_BUDGET_RESERVE":           {"zzvalue", "-1"},
		"MAIL_ADAPTER_BUDGET_STATE_FILE":        {"", "zzvalue.json"},
		"MAIL_ADAPTER_QUEUE_FILE":               {"", "zzvalue.json"},
		"MAIL_ADAPTER_QUEUE_MAX":                {"", "zzvalue", "0", "1001", "1000000"},
		"MAIL_ADAPTER_SOCKET":                   {"", "zzvalue.sock", "/zzvalue" + strings.Repeat("x", maxSocketPath)},
		"MAIL_ADAPTER_READER_TOKEN":             {"", "zzvalue\n"},
		"MAIL_ADAPTER_BUS_URL":                  {"", "zzvalue\n"},
		"MAIL_ADAPTER_BUS_ROOM":                 {"", "zzvalue\n"},
		"MAIL_ADAPTER_BUS_TOKEN":                {"", "zzvalue\n"},
	}
	tried := map[string]bool{}
	for program, l := range loaders {
		for name, values := range bad {
			if _, mine := l.good()[name]; !mine {
				continue
			}
			tried[name] = true
			for _, value := range values {
				vars := l.good()
				vars[name] = value
				_, err := l.load(environ(vars))
				if !errors.Is(err, ErrConfig) || !strings.Contains(err.Error(), "BUDGET") && !strings.Contains(err.Error(), name) {
					t.Errorf("%s %s=%q: got %v", program, name, value, err)
					continue
				}
				if strings.Contains(err.Error(), "zzvalu") {
					t.Errorf("%s: the error carries the value: %v", name, err)
				}
			}
		}
	}
	if got, want := slices.Sorted(maps.Keys(tried)), slices.Sorted(maps.Keys(bad)); !slices.Equal(got, want) {
		t.Fatalf("tried %q", got)
	}
}

func TestAnUnknownOrRepeatedVariableOfOursIsRefused(t *testing.T) {
	for name, extra := range map[string]string{
		"unknown":  "MAIL_ADAPTER_QUEUE_MAXX=zzvalue",
		"repeated": "MAIL_ADAPTER_QUEUE_MAX=zzvalue",
	} {
		for program, l := range loaders {
			_, err := l.load(append(environ(l.good()), extra))
			if !errors.Is(err, ErrConfig) || strings.Contains(err.Error(), "zzvalue") {
				t.Errorf("%s %s: got %v", program, name, err)
			}
		}
	}
}

func TestEveryProblemIsReportedAtOnce(t *testing.T) {
	for program, l := range loaders {
		_, err := l.load(nil)
		if err == nil {
			t.Fatalf("%s: an empty environment must fail", program)
		}
		for name := range l.good() {
			if !strings.Contains(err.Error(), name) {
				t.Errorf("%s: %s is not reported", program, name)
			}
		}
	}
}

func TestNoSecretEverPrints(t *testing.T) {
	var printed []string
	for program, l := range loaders {
		c, err := l.load(environ(l.good()))
		if err != nil {
			t.Fatalf("%s: %v", program, err)
		}
		data, err := json.Marshal(c)
		if err != nil {
			t.Fatalf("Marshal: %v", err)
		}
		printed = append(printed, string(data))
		// The verbs are not constants, so vet lets the wrong ones be tried as well.
		for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%q", "%x", "%d"} {
			printed = append(printed, fmt.Sprintf(verb, c), fmt.Sprintf(verb, c.IMAPPassword), fmt.Sprintf(verb, c.ReaderToken), fmt.Sprintf(verb, c.BusToken))
		}
	}
	if slices.ContainsFunc(printed, func(s string) bool {
		return strings.Contains(s, fakeWords) || strings.Contains(s, fmt.Sprintf("%x", fakeWords))
	}) {
		t.Fatalf("a secret printed: %q", printed)
	}
}

func TestLoadReaderTakesOnlyItsTwoVariables(t *testing.T) {
	environ := []string{"MAIL_ADAPTER_SOCKET=/run/adapter/reader.sock", "MAIL_ADAPTER_READER_TOKEN=" + fakeWords}
	c, err := LoadReader(environ)
	if err != nil || c.Socket != "/run/adapter/reader.sock" || c.Token.Reveal() != fakeWords {
		t.Fatalf("got %v, %v", c, err)
	}
	_, err = LoadReader(append(environ, "MAIL_ADAPTER_IMAP_USER=zzvalue"))
	if !errors.Is(err, ErrConfig) || strings.Contains(err.Error(), "zzvalue") {
		t.Fatalf("a mailbox setting: got %v", err)
	}
	if _, err := LoadReader(nil); !errors.Is(err, ErrConfig) {
		t.Fatalf("empty: got %v", err)
	}
}
