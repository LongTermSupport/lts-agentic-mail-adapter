package imapread

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"strconv"
	"strings"
	"testing"
	"time"
)

// step is one exchange: the command the client must send, without its tag, and the
// server's answer. {tag} in the answer is replaced by the command's tag.
type step struct{ want, answer string }

const greeting = "* OK fake ready\r\n"

// fake serves the script on one end of a pipe and returns a client on the other.
func fake(t *testing.T, script ...step) *Client {
	t.Helper()
	here, there := net.Pipe()
	done := make(chan struct{})
	go serve(t, there, script, done)
	t.Cleanup(func() {
		closeConn(t, here)
		<-done
	})
	c, err := New(context.Background(), here)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return c
}

func closeConn(t *testing.T, c net.Conn) {
	t.Helper()
	if err := c.Close(); err != nil {
		t.Errorf("close: %v", err)
	}
}

func serve(t *testing.T, conn net.Conn, script []step, done chan<- struct{}) {
	t.Helper()
	defer close(done)
	defer closeConn(t, conn)
	r := bufio.NewReader(conn)
	if _, err := io.WriteString(conn, greeting); err != nil {
		t.Errorf("greeting: %v", err)
		return
	}
	for _, s := range script {
		line, err := r.ReadString('\n')
		if err != nil {
			t.Errorf("reading %q: %v", s.want, err)
			return
		}
		tag, command, _ := strings.Cut(strings.TrimSuffix(line, "\r\n"), " ")
		if command != s.want {
			t.Errorf("command %q, want %q", command, s.want)
			return
		}
		if _, err := io.WriteString(conn, strings.ReplaceAll(s.answer, "{tag}", tag)); err != nil {
			// The client may stop reading an answer it refuses.
			return
		}
	}
	// A server that has nothing more to say stays connected until the client leaves.
	if _, err := io.Copy(io.Discard, r); err != nil {
		t.Errorf("draining: %v", err)
	}
}

func ok(want, untagged string) step { return step{want, untagged + "{tag} OK done\r\n"} }

func literal(s string) string { return "{" + strconv.Itoa(len(s)) + "}\r\n" + s }

func TestNewRefusesAGreetingThatIsNotOK(t *testing.T) {
	for _, hello := range []string{"* BYE busy\r\n", "* PREAUTH in\r\n", "hello\r\n"} {
		here, there := net.Pipe()
		done := make(chan struct{})
		go func() {
			defer close(done)
			if _, err := io.WriteString(there, hello); err != nil {
				t.Errorf("write: %v", err)
			}
		}()
		if _, err := New(context.Background(), here); !errors.Is(err, ErrProtocol) {
			t.Errorf("%q: want ErrProtocol, got %v", hello, err)
		}
		<-done
		closeConn(t, here)
		closeConn(t, there)
	}
}

func TestLoginQuotesBothArguments(t *testing.T) {
	c := fake(t, ok(`LOGIN "team@example.org" "a \"b\" \\c"`, ""))
	if err := c.Login(context.Background(), "team@example.org", `a "b" \c`); err != nil {
		t.Fatal(err)
	}
}

func TestArgumentsThatCouldInjectACommandAreRefused(t *testing.T) {
	c := fake(t)
	ctx := context.Background()
	for _, bad := range []string{"", "a\r\nb", "a\nb", "a\x00b", "café"} {
		if err := c.Login(ctx, "user", bad); !errors.Is(err, ErrArgument) {
			t.Errorf("password %q: got %v", bad, err)
		}
		if err := c.Login(ctx, bad, "secret"); !errors.Is(err, ErrArgument) {
			t.Errorf("user %q: got %v", bad, err)
		}
		if _, err := c.Examine(ctx, bad); !errors.Is(err, ErrArgument) {
			t.Errorf("mailbox %q: got %v", bad, err)
		}
	}
}

func TestARefusedLoginDoesNotEchoThePasswordOrTheServerText(t *testing.T) {
	c := fake(t, step{`LOGIN "user" "hunter2"`, "{tag} NO bad hunter2\r\n"})
	err := c.Login(context.Background(), "user", "hunter2")
	if !errors.Is(err, ErrRefused) || strings.Contains(err.Error(), "hunter2") {
		t.Fatalf("got %v", err)
	}
}

func TestExamineOpensReadOnly(t *testing.T) {
	c := fake(t, step{`EXAMINE "INBOX"`, "* 3 EXISTS\r\n* OK [UIDVALIDITY 77] ok\r\n{tag} OK [READ-ONLY] done\r\n"})
	box, err := c.Examine(context.Background(), "INBOX")
	if err != nil || box.UIDValidity != 77 {
		t.Fatalf("got %+v, %v", box, err)
	}
}

func TestExamineRefusesAWritableOrUnnumberedMailbox(t *testing.T) {
	for name, answer := range map[string]string{
		"writable":        "* OK [UIDVALIDITY 77] ok\r\n{tag} OK [READ-WRITE] done\r\n",
		"no uidvalidity":  "{tag} OK [READ-ONLY] done\r\n",
		"bad uidvalidity": "* OK [UIDVALIDITY x] ok\r\n{tag} OK [READ-ONLY] done\r\n",
	} {
		c := fake(t, step{`EXAMINE "INBOX"`, answer})
		if _, err := c.Examine(context.Background(), "INBOX"); !errors.Is(err, ErrProtocol) {
			t.Errorf("%s: got %v", name, err)
		}
	}
}

func TestSearchAfterReturnsOnlyNewerUIDsInOrder(t *testing.T) {
	c := fake(t, ok("UID SEARCH UID 6:*", "* SEARCH 9 7 5\r\n"))
	got, err := c.SearchAfter(context.Background(), 5)
	if err != nil || len(got) != 2 || got[0] != 7 || got[1] != 9 {
		t.Fatalf("got %v, %v", got, err)
	}
}

func TestSearchAfterRefusesABadUIDList(t *testing.T) {
	for _, line := range []string{"* SEARCH 7 x\r\n", "* SEARCH 0\r\n", "* SEARCH 4294967296\r\n"} {
		c := fake(t, ok("UID SEARCH UID 1:*", line))
		if _, err := c.SearchAfter(context.Background(), 0); !errors.Is(err, ErrProtocol) {
			t.Errorf("%q: got %v", line, err)
		}
	}
}

func TestFetchPeeksAndReturnsTheMessageBytes(t *testing.T) {
	msg := "Subject: hi\r\n\r\n{9}\r\nA OK not a tag\r\n"
	c := fake(t,
		ok("UID FETCH 7 (RFC822.SIZE)", "* 1 FETCH (UID 7 RFC822.SIZE "+strconv.Itoa(len(msg))+")\r\n"),
		ok("UID FETCH 7 (BODY.PEEK[])", "* 1 FETCH (BODY[] "+literal(msg)+" UID 7)\r\n"),
	)
	got, err := c.Fetch(context.Background(), 7, 1024)
	if err != nil || string(got) != msg {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestFetchNeverAsksForAnOversizeMessage(t *testing.T) {
	c := fake(t, ok("UID FETCH 7 (RFC822.SIZE)", "* 1 FETCH (UID 7 RFC822.SIZE 2000)\r\n"))
	if _, err := c.Fetch(context.Background(), 7, 1024); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("got %v", err)
	}
}

func TestFetchRefusesABodyOverTheBoundWhateverTheSizeSaid(t *testing.T) {
	c := fake(t,
		ok("UID FETCH 7 (RFC822.SIZE)", "* 1 FETCH (UID 7 RFC822.SIZE 3)\r\n"),
		ok("UID FETCH 7 (BODY.PEEK[])", "* 1 FETCH (UID 7 BODY[] {999999999}\r\n"),
	)
	// Too much to read past, so the session is lost; it must not read as one large mail.
	_, err := c.Fetch(context.Background(), 7, 1024)
	if !errors.Is(err, ErrProtocol) || errors.Is(err, ErrTooLarge) {
		t.Fatalf("got %v", err)
	}
}

func TestAnUnderReportedSizeCostsOnlyThatMessage(t *testing.T) {
	c := fake(t,
		ok("UID FETCH 7 (RFC822.SIZE)", "* 1 FETCH (UID 7 RFC822.SIZE 3)\r\n"),
		ok("UID FETCH 7 (BODY.PEEK[])", "* 1 FETCH (UID 7 BODY[] "+literal(strings.Repeat("x", 2000))+")\r\n"),
		ok("LOGOUT", ""),
	)
	if _, err := c.Fetch(context.Background(), 7, 1024); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("got %v", err)
	}
	if err := c.Logout(context.Background()); err != nil {
		t.Fatalf("the session after it: %v", err)
	}
}

func TestSearchAfterTakesALargeBacklog(t *testing.T) {
	var line strings.Builder
	line.WriteString("* SEARCH")
	for uid := range 20000 {
		line.WriteString(" " + strconv.Itoa(1000000+uid))
	}
	c := fake(t, ok("UID SEARCH UID 1:*", line.String()+"\r\n"))
	got, err := c.SearchAfter(context.Background(), 0)
	if err != nil || len(got) != 20000 {
		t.Fatalf("got %d, %v", len(got), err)
	}
}

func TestFetchOfAMessageThatIsGone(t *testing.T) {
	c := fake(t, ok("UID FETCH 7 (RFC822.SIZE)", ""))
	if _, err := c.Fetch(context.Background(), 7, 1024); !errors.Is(err, ErrGone) {
		t.Fatalf("got %v", err)
	}
}

func TestAClientThatLostItsPlaceStaysUnusable(t *testing.T) {
	c := fake(t, step{`EXAMINE "INBOX"`, "zzz OK stray\r\n"})
	ctx := context.Background()
	if _, err := c.Examine(ctx, "INBOX"); !errors.Is(err, ErrProtocol) {
		t.Fatalf("got %v", err)
	}
	if _, err := c.SearchAfter(ctx, 0); !errors.Is(err, ErrProtocol) {
		t.Fatalf("second command: got %v", err)
	}
}

func TestAnEndlessLineIsRefused(t *testing.T) {
	c := fake(t, step{`EXAMINE "INBOX"`, "* " + strings.Repeat("x", maxLineBytes+1)})
	if _, err := c.Examine(context.Background(), "INBOX"); !errors.Is(err, ErrProtocol) {
		t.Fatalf("got %v", err)
	}
}

func TestACancelledContextEndsAWaitingCommand(t *testing.T) {
	c := fake(t, step{`EXAMINE "INBOX"`, ""})
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := c.Examine(ctx, "INBOX"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("got %v", err)
	}
}

func TestLogout(t *testing.T) {
	c := fake(t, ok("LOGOUT", "* BYE bye\r\n"))
	if err := c.Logout(context.Background()); err != nil {
		t.Fatal(err)
	}
}
