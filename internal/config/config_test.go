package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/LongTermSupport/lts-agentic-mail-adapter/internal/budget"
)

const fakeWords = "not a real one"

func good() map[string]string {
	return map[string]string{
		"MAIL_ADAPTER_IMAP_HOST":                "imap.example.org",
		"MAIL_ADAPTER_IMAP_PORT":                "993",
		"MAIL_ADAPTER_IMAP_TLS_NAME":            "mail.example.org",
		"MAIL_ADAPTER_IMAP_USER":                "team@example.org",
		"MAIL_ADAPTER_IMAP_PASSWORD":            fakeWords,
		"MAIL_ADAPTER_IMAP_MAILBOX":             "INBOX",
		"MAIL_ADAPTER_INBOX_ID":                 "team",
		"MAIL_ADAPTER_MAX_MESSAGE_BYTES":        "1048576",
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

func environ(vars map[string]string) []string {
	out := []string{"PATH=/bin", "HOME=/"}
	for k, v := range vars {
		out = append(out, k+"="+v)
	}
	sort.Strings(out)
	return out
}

func TestLoadReadsEveryField(t *testing.T) {
	c, err := Load(environ(good()))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if c.IMAPHost != "imap.example.org" || c.IMAPPort != 993 || c.IMAPTLSName != "mail.example.org" {
		t.Fatalf("server %+v", c)
	}
	if c.IMAPUser != "team@example.org" || c.IMAPMailbox != "INBOX" || c.IMAPPassword.Reveal() != fakeWords {
		t.Fatalf("mailbox %+v", c)
	}
	if c.InboxID != "team" || c.MaxMessageBytes != 1048576 || c.ReaderToken.Reveal() != fakeWords {
		t.Fatalf("got %+v", c)
	}
	if c.Budget != (budget.Limits{PerDay: 50, PerInboxPerDay: 20, Reserve: 5}) || c.BudgetStateFile != "/var/lib/adapter/budget.json" {
		t.Fatalf("budget %+v %q", c.Budget, c.BudgetStateFile)
	}
	if c.QueueFile != "/var/lib/adapter/queue.json" || c.QueueMax != 100 || c.Socket != "/run/adapter/reader.sock" {
		t.Fatalf("queue %+v", c)
	}
}

func TestEveryVariableIsRequired(t *testing.T) {
	for name := range good() {
		vars := good()
		delete(vars, name)
		if _, err := Load(environ(vars)); !errors.Is(err, ErrConfig) || !strings.Contains(err.Error(), name) {
			t.Errorf("without %s: got %v", name, err)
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
	}
	for name, values := range bad {
		for _, value := range values {
			vars := good()
			vars[name] = value
			_, err := Load(environ(vars))
			if !errors.Is(err, ErrConfig) || !strings.Contains(err.Error(), "BUDGET") && !strings.Contains(err.Error(), name) {
				t.Errorf("%s=%q: got %v", name, value, err)
				continue
			}
			if strings.Contains(err.Error(), "zzvalu") {
				t.Errorf("%s: the error carries the value: %v", name, err)
			}
		}
	}
}

func TestAnUnknownOrRepeatedVariableOfOursIsRefused(t *testing.T) {
	for name, extra := range map[string]string{
		"unknown":  "MAIL_ADAPTER_IMAP_HOTS=zzvalue",
		"repeated": "MAIL_ADAPTER_INBOX_ID=zzvalue",
	} {
		_, err := Load(append(environ(good()), extra))
		if !errors.Is(err, ErrConfig) || strings.Contains(err.Error(), "zzvalue") {
			t.Errorf("%s: got %v", name, err)
		}
	}
}

func TestEveryProblemIsReportedAtOnce(t *testing.T) {
	_, err := Load(nil)
	if err == nil {
		t.Fatal("an empty environment must fail")
	}
	for name := range good() {
		if !strings.Contains(err.Error(), name) {
			t.Errorf("%s is not reported", name)
		}
	}
}

func TestNoSecretEverPrints(t *testing.T) {
	c, err := Load(environ(good()))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	data, err := json.Marshal(c)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	printed := []string{string(data)}
	// The verbs are not constants, so vet lets the wrong ones be tried as well.
	for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%q", "%x", "%d"} {
		printed = append(printed, fmt.Sprintf(verb, c), fmt.Sprintf(verb, c.IMAPPassword), fmt.Sprintf(verb, c.ReaderToken))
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
