package main

import (
	"bytes"
	"context"
	"strings"
	"testing"
)

const list = `{"jsonrpc":"2.0","id":1,"method":"tools/list"}` + "\n"

func env() []string {
	return []string{"MAIL_ADAPTER_SOCKET=/run/adapter/none.sock", "MAIL_ADAPTER_READER_TOKEN=not a real one"}
}

func exec(t *testing.T, args, environ []string, in string) (code int, stdout, stderr string) {
	t.Helper()
	var out, errs bytes.Buffer
	code = run(context.Background(), args, environ, strings.NewReader(in), &out, &errs)
	return code, out.String(), errs.String()
}

func TestReaderMCPServesTheTwoTools(t *testing.T) {
	code, out, errs := exec(t, []string{"reader-mcp"}, env(), list)
	if code != 0 || !strings.Contains(out, "mail_next") || !strings.Contains(out, "mail_answer") || errs != "" {
		t.Fatalf("code %d, out %q, errs %q", code, out, errs)
	}
}

func TestVersionNeedsNoConfiguration(t *testing.T) {
	code, out, errs := exec(t, []string{"version"}, nil, "")
	if code != 0 || out != version+"\n" || errs != "" {
		t.Fatalf("code %d, out %q, errs %q", code, out, errs)
	}
}

func TestAnythingElseIsAUsageError(t *testing.T) {
	for _, args := range [][]string{nil, {"serve-everything"}, {"reader-mcp", "extra"}} {
		code, out, errs := exec(t, args, env(), "")
		if code != 2 || out != "" || !strings.Contains(errs, "usage") {
			t.Errorf("%q: code %d, out %q, errs %q", args, code, out, errs)
		}
	}
}

func TestABadConfigurationStopsTheStartWithoutItsValues(t *testing.T) {
	for name, environ := range map[string][]string{
		"nothing":                nil,
		"a mailbox setting":      append(env(), "MAIL_ADAPTER_IMAP_USER=zzvalue"),
		"a relative socket path": {"MAIL_ADAPTER_SOCKET=zzvalue.sock", "MAIL_ADAPTER_READER_TOKEN=x"},
	} {
		code, out, errs := exec(t, []string{"reader-mcp"}, environ, list)
		if code != 1 || out != "" || errs == "" || strings.Contains(errs, "zzvalue") {
			t.Errorf("%s: code %d, out %q, errs %q", name, code, out, errs)
		}
	}
}

func TestAServeFailureIsReported(t *testing.T) {
	code, _, errs := exec(t, []string{"reader-mcp"}, env(), strings.Repeat("x", 1<<17))
	if code != 1 || errs == "" {
		t.Fatalf("code %d, errs %q", code, errs)
	}
}
