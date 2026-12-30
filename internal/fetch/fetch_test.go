package fetch

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/LongTermSupport/lts-agentic-mail-adapter/internal/imapread"
)

type mailbox struct {
	validity uint32
	mails    map[uint32]string
	fail     map[uint32]error
	examined string
	onFetch  func()
}

func (m *mailbox) Examine(_ context.Context, name string) (imapread.Mailbox, error) {
	m.examined = name
	return imapread.Mailbox{UIDValidity: m.validity}, nil
}

func (m *mailbox) SearchAfter(_ context.Context, after uint32) ([]uint32, error) {
	var uids []uint32
	for uid := range m.mails {
		if uid > after {
			uids = append(uids, uid)
		}
	}
	slices.Sort(uids)
	return uids, nil
}

func (m *mailbox) Fetch(_ context.Context, uid uint32, _ int) ([]byte, error) {
	if m.onFetch != nil {
		m.onFetch()
	}
	return []byte(m.mails[uid]), m.fail[uid]
}

type store struct {
	state State
	// err fails every change that alters the cursor, as a full disk would.
	err error
}

func (s *store) Update(change func(*State) error) error {
	next := s.state
	next.Items = slices.Clone(s.state.Items)
	if err := change(&next); err != nil {
		return err
	}
	if s.err != nil && next.LastUID != s.state.LastUID {
		return s.err
	}
	s.state = next
	return nil
}

func mail(subject string) string {
	return "From: a@example.org\r\nSubject: " + subject + "\r\n\r\nbody\r\n"
}

var options = Options{Mailbox: "INBOX", MaxMessageBytes: 1000, MaxQueued: 10}

func pass(t *testing.T, box *mailbox, s *store, o Options) Report {
	t.Helper()
	report, err := Pass(context.Background(), box, s, o)
	if err != nil {
		t.Fatalf("Pass: %v", err)
	}
	return report
}

func subjects(s *store) []string {
	var out []string
	for _, item := range s.state.Items {
		out = append(out, item.ID+" "+item.Mail.Subject)
	}
	return out
}

// begun is a queue whose first pass has been made, when the mailbox was empty.
func begun() *store { return &store{state: State{UIDValidity: 7}} }

func TestTheFirstPassLeavesTheMailThatWasThereAlready(t *testing.T) {
	box := &mailbox{validity: 7, mails: map[uint32]string{3: mail("old"), 8: mail("older")}}
	s := &store{}
	if got := pass(t, box, s, options); got != (Report{Old: 2}) || len(s.state.Items) != 0 || s.state.LastUID != 8 || s.state.UIDValidity != 7 {
		t.Fatalf("report %+v, state %+v", got, s.state)
	}
	box.mails[9] = mail("new")
	if got := pass(t, box, s, options); got != (Report{Queued: 1}) || !slices.Equal(subjects(s), []string{"7-9 new"}) {
		t.Fatalf("report %+v, queue %q", got, subjects(s))
	}
}

func TestAFirstPassOverAnEmptyMailboxIsStillTheFirst(t *testing.T) {
	box := &mailbox{validity: 7, mails: map[uint32]string{}}
	s := &store{}
	pass(t, box, s, options)
	box.mails[1] = mail("new")
	if got := pass(t, box, s, options); got != (Report{Queued: 1}) {
		t.Fatalf("report %+v", got)
	}
}

func TestNewMailIsQueuedOnceInOrder(t *testing.T) {
	box := &mailbox{validity: 7, mails: map[uint32]string{3: mail("two"), 1: mail("one")}}
	s := begun()
	if got := pass(t, box, s, options); got != (Report{Queued: 2}) || box.examined != "INBOX" {
		t.Fatalf("report %+v", got)
	}
	box.mails[4] = mail("three")
	if got := pass(t, box, s, options); got != (Report{Queued: 1}) {
		t.Fatalf("report %+v", got)
	}
	if want := []string{"7-1 one", "7-3 two", "7-4 three"}; !slices.Equal(subjects(s), want) || s.state.LastUID != 4 {
		t.Fatalf("queue %q, last %d", subjects(s), s.state.LastUID)
	}
}

func TestAMailThatCannotBeJudgedIsSkippedForGood(t *testing.T) {
	box := &mailbox{
		validity: 7,
		mails:    map[uint32]string{1: "no colon here\r\n\r\n", 2: "Subject: no sender\r\n\r\nx\r\n", 3: "", 4: "", 5: mail("good")},
		fail:     map[uint32]error{3: imapread.ErrTooLarge, 4: imapread.ErrGone},
	}
	s := begun()
	var named []string
	o := options
	o.OnSkip = func(id string) { named = append(named, id) }
	if got := pass(t, box, s, o); got != (Report{Queued: 1, Skipped: 4}) || s.state.LastUID != 5 {
		t.Fatalf("report %+v, last %d", got, s.state.LastUID)
	}
	if want := []string{"7-1", "7-2", "7-3", "7-4"}; !slices.Equal(named, want) {
		t.Fatalf("named %q", named)
	}
}

func TestABareCROrLFCarriesNoVerdict(t *testing.T) {
	box := &mailbox{validity: 7, mails: map[uint32]string{
		1: "From: a@example.org\r\nSubject: s\rX-Spam-Status: No\r\n\r\nx\r\n",
		2: "From: a@example.org\r\nSubject: s\nX-Spam-Status: No\r\n\r\nx\r\n",
	}}
	s := begun()
	pass(t, box, s, options)
	for _, item := range s.state.Items {
		for header := range item.Mail.Headers {
			if strings.HasPrefix(strings.ToLower(header), "x-spam") {
				t.Errorf("%s: %s was queued", item.ID, header)
			}
		}
	}
}

func TestAFullQueueLeavesTheRestInTheMailbox(t *testing.T) {
	box := &mailbox{validity: 7, mails: map[uint32]string{1: mail("one"), 2: mail("two")}}
	s := begun()
	o := options
	o.MaxQueued = 1
	if got := pass(t, box, s, o); got != (Report{Queued: 1, Full: true}) || s.state.LastUID != 1 {
		t.Fatalf("report %+v, last %d", got, s.state.LastUID)
	}
}

func TestAFailureKeepsWhatWasDoneAndNothingMore(t *testing.T) {
	broken := errors.New("broken")
	box := &mailbox{validity: 7, mails: map[uint32]string{1: mail("one"), 2: mail("two")}, fail: map[uint32]error{2: broken}}
	s := begun()
	if _, err := Pass(context.Background(), box, s, options); !errors.Is(err, broken) || s.state.LastUID != 1 {
		t.Fatalf("err %v, last %d", err, s.state.LastUID)
	}
	s = begun()
	s.err = broken
	if _, err := Pass(context.Background(), box, s, options); !errors.Is(err, broken) {
		t.Fatalf("err %v", err)
	}
}

func TestAMailAnotherPassTookMeanwhileIsNotQueuedAgain(t *testing.T) {
	box := &mailbox{validity: 7, mails: map[uint32]string{1: mail("one")}}
	s := begun()
	box.onFetch = func() { s.state.UIDValidity, s.state.LastUID = 7, 3 }
	if got := pass(t, box, s, options); got != (Report{}) || len(s.state.Items) != 0 || s.state.LastUID != 3 {
		t.Fatalf("report %+v, queue %q, last %d", got, subjects(s), s.state.LastUID)
	}
}

func TestAReplacedMailboxStopsThePass(t *testing.T) {
	s := &store{state: State{UIDValidity: 6, LastUID: 9}}
	box := &mailbox{validity: 7, mails: map[uint32]string{10: mail("x")}}
	if _, err := Pass(context.Background(), box, s, options); !errors.Is(err, ErrMailboxReplaced) || s.state.LastUID != 9 {
		t.Fatalf("err %v, state %+v", err, s.state)
	}
}
