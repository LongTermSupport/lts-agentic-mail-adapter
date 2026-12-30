// Package imapread is the adapter's read-only IMAP client. It can log in, open a
// mailbox with EXAMINE, search and fetch with BODY.PEEK, and log out; it has no
// command that changes a mailbox. Everything the server sends is untrusted and bounded,
// and no error carries the server's text or an argument.
package imapread

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	// maxLineBytes bounds one response line outside a literal.
	maxLineBytes = 1 << 16
	// maxResponseLines bounds the lines one command may be answered with.
	maxResponseLines = 4096
	// maxSearchBytes bounds the one line that lists a search's UIDs: room for some
	// hundreds of thousands of waiting messages.
	maxSearchBytes = 1 << 22
	// maxDiscardBytes is the largest over-size message read past to keep the session.
	maxDiscardBytes = 1 << 26
)

// Errors returned by this package; match with errors.Is.
var (
	ErrArgument = errors.New("imapread: argument cannot be sent")
	ErrProtocol = errors.New("imapread: the server broke the protocol")
	ErrRefused  = errors.New("imapread: the server refused the command")
	ErrTooLarge = errors.New("imapread: message over the size bound")
	ErrGone     = errors.New("imapread: no such message")
)

var (
	literalAtEnd = regexp.MustCompile(`\{([0-9]+)\}$`)
	sizeItem     = regexp.MustCompile(`^\* [0-9]+ FETCH \(.*\bRFC822\.SIZE ([0-9]+)\b`)
	validityCode = regexp.MustCompile(`^\* OK \[UIDVALIDITY ([0-9]+)\]`)
)

// Mailbox is what EXAMINE says of the opened mailbox.
type Mailbox struct {
	UIDValidity uint32
}

// Client is one session on an already secured connection. It is not safe for concurrent
// use. After a transport or protocol error every later command returns that error.
type Client struct {
	conn   net.Conn
	reader *bufio.Reader
	next   int
	broken error
}

// New reads the server's greeting. The caller dials, secures and closes conn.
func New(ctx context.Context, conn net.Conn) (*Client, error) {
	c := &Client{conn: conn, reader: bufio.NewReaderSize(conn, maxLineBytes)}
	err := c.within(ctx, func() error {
		line, err := c.line()
		if err != nil {
			return err
		}
		if !strings.HasPrefix(line, "* OK") {
			return fmt.Errorf("%w: greeting is not OK", ErrProtocol)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return c, nil
}

// within runs one exchange under the context: ending it expires the connection's
// deadline. Any error but a refusal leaves the stream in an unknown place.
func (c *Client) within(ctx context.Context, exchange func() error) (err error) {
	if c.broken != nil {
		return c.broken
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := c.conn.SetDeadline(time.Time{}); err != nil {
		return fmt.Errorf("imapread: deadline: %w", err)
	}
	expired := make(chan error, 1)
	stop := context.AfterFunc(ctx, func() { expired <- c.conn.SetDeadline(time.Unix(1, 0)) })
	defer func() {
		if !stop() {
			err = errors.Join(err, <-expired)
		}
		if err == nil || errors.Is(err, ErrRefused) || errors.Is(err, ErrGone) || errors.Is(err, ErrTooLarge) {
			return
		}
		if cause := ctx.Err(); cause != nil {
			err = fmt.Errorf("imapread: %w", errors.Join(cause, err))
		}
		c.broken = err
	}()
	return exchange()
}

// line reads one CRLF line of at most maxLineBytes.
func (c *Client) line() (string, error) {
	return c.lineWithin(maxLineBytes)
}

// lineWithin reads one CRLF line of at most limit bytes.
func (c *Client) lineWithin(limit int) (string, error) {
	var raw []byte
	for {
		part, err := c.reader.ReadSlice('\n')
		raw = append(raw, part...)
		full := errors.Is(err, bufio.ErrBufferFull)
		if len(raw) > limit || full && len(raw) == limit {
			return "", fmt.Errorf("%w: line over %d bytes", ErrProtocol, limit)
		}
		if err == nil {
			break
		}
		if !full {
			return "", fmt.Errorf("imapread: read: %w", err)
		}
	}
	line, found := strings.CutSuffix(string(raw), "\r\n")
	if !found {
		return "", fmt.Errorf("%w: line without CRLF", ErrProtocol)
	}
	return line, nil
}

// untagged handles one untagged line of a command's answer.
type untagged func(line string) error

// command sends one command and feeds its untagged lines to each, up to the tagged
// completion, whose text after OK it returns.
func (c *Client) command(command string, each untagged) (string, error) {
	return c.commandWithin(maxLineBytes, command, each)
}

// commandWithin is command with its own bound on the length of one line.
func (c *Client) commandWithin(limit int, command string, each untagged) (string, error) {
	c.next++
	tag := "a" + strconv.Itoa(c.next)
	if _, err := io.WriteString(c.conn, tag+" "+command+"\r\n"); err != nil {
		return "", fmt.Errorf("imapread: write: %w", err)
	}
	for range maxResponseLines {
		line, err := c.lineWithin(limit)
		if err != nil {
			return "", err
		}
		if status, found := strings.CutPrefix(line, tag+" "); found {
			return completion(status)
		}
		if !strings.HasPrefix(line, "* ") {
			return "", fmt.Errorf("%w: unexpected line", ErrProtocol)
		}
		if err := each(line); err != nil {
			return "", err
		}
	}
	return "", fmt.Errorf("%w: over %d lines in one answer", ErrProtocol, maxResponseLines)
}

func completion(status string) (string, error) {
	word, text, _ := strings.Cut(status, " ")
	switch word {
	case "OK":
		return text, nil
	case "NO", "BAD":
		return "", ErrRefused
	}
	return "", fmt.Errorf("%w: unknown completion", ErrProtocol)
}

// noLiteral refuses a literal where none was asked for: its bytes would be read as lines.
func noLiteral(line string) error {
	if literalAtEnd.MatchString(line) {
		return fmt.Errorf("%w: unexpected literal", ErrProtocol)
	}
	return nil
}

// quoted renders s as a quoted string; only printable ASCII can be sent, so no
// argument can end the line and start a command of its own.
func quoted(s string) (string, error) {
	if s == "" || strings.ContainsFunc(s, func(r rune) bool { return r < ' ' || r > '~' }) {
		return "", fmt.Errorf("%w: not printable ASCII", ErrArgument)
	}
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`, nil
}

// Login authenticates.
func (c *Client) Login(ctx context.Context, user, password string) error {
	u, err := quoted(user)
	if err != nil {
		return err
	}
	p, err := quoted(password)
	if err != nil {
		return err
	}
	return c.within(ctx, func() error {
		_, err := c.command("LOGIN "+u+" "+p, noLiteral)
		return err
	})
}

// Examine opens the mailbox read-only, and fails unless the server says it is.
func (c *Client) Examine(ctx context.Context, mailbox string) (Mailbox, error) {
	name, err := quoted(mailbox)
	if err != nil {
		return Mailbox{}, err
	}
	var box Mailbox
	err = c.within(ctx, func() error {
		status, err := c.command("EXAMINE "+name, func(line string) error {
			if m := validityCode.FindStringSubmatch(line); m != nil {
				v, err := number(m[1])
				box.UIDValidity = v
				return err
			}
			return noLiteral(line)
		})
		if err != nil {
			return err
		}
		if !strings.HasPrefix(status, "[READ-ONLY]") || box.UIDValidity == 0 {
			return fmt.Errorf("%w: mailbox not opened read-only with a UIDVALIDITY", ErrProtocol)
		}
		return nil
	})
	if err != nil {
		return Mailbox{}, err
	}
	return box, nil
}

// number parses a non-zero 32 bit protocol number.
func number(s string) (uint32, error) {
	n, err := strconv.ParseUint(s, 10, 32)
	if err != nil || n == 0 {
		return 0, fmt.Errorf("%w: not a non-zero 32 bit number", ErrProtocol)
	}
	return uint32(n), nil
}

// SearchAfter returns the UIDs above after, ascending.
func (c *Client) SearchAfter(ctx context.Context, after uint32) ([]uint32, error) {
	var found []uint32
	err := c.within(ctx, func() error {
		from := strconv.FormatUint(uint64(after)+1, 10)
		_, err := c.commandWithin(maxSearchBytes, "UID SEARCH UID "+from+":*", func(line string) error {
			list, isSearch := strings.CutPrefix(line, "* SEARCH")
			if !isSearch {
				return noLiteral(line)
			}
			for _, field := range strings.Fields(list) {
				uid, err := number(field)
				if err != nil {
					return err
				}
				// The range n:* always holds the last message, even one below n.
				if uid > after {
					found = append(found, uid)
				}
			}
			return nil
		})
		return err
	})
	if err != nil {
		return nil, err
	}
	slices.Sort(found)
	return slices.Compact(found), nil
}

// Fetch returns the whole message, left unread, when it is within limit bytes. The size
// is asked first, and the literal is bounded again whatever the size said.
func (c *Client) Fetch(ctx context.Context, uid uint32, limit int) ([]byte, error) {
	if uid == 0 || limit <= 0 {
		return nil, fmt.Errorf("%w: uid and limit must be positive", ErrArgument)
	}
	var size uint64
	err := c.within(ctx, func() (err error) {
		size, err = c.size(uid)
		return err
	})
	if err != nil {
		return nil, err
	}
	if size > uint64(limit) {
		return nil, ErrTooLarge
	}
	var body []byte
	err = c.within(ctx, func() (err error) {
		body, err = c.body(uid, limit)
		return err
	})
	if err != nil {
		return nil, err
	}
	return body, nil
}

func (c *Client) size(uid uint32) (uint64, error) {
	var size uint64
	found := false
	_, err := c.command("UID FETCH "+strconv.FormatUint(uint64(uid), 10)+" (RFC822.SIZE)", func(line string) error {
		m := sizeItem.FindStringSubmatch(line)
		if m == nil {
			return noLiteral(line)
		}
		n, err := strconv.ParseUint(m[1], 10, 64)
		if err != nil {
			return fmt.Errorf("%w: size out of range", ErrProtocol)
		}
		size, found = n, true
		return nil
	})
	if err == nil && !found {
		err = ErrGone
	}
	return size, err
}

func (c *Client) body(uid uint32, limit int) ([]byte, error) {
	var body []byte
	over := false
	_, err := c.command("UID FETCH "+strconv.FormatUint(uint64(uid), 10)+" (BODY.PEEK[])", func(line string) error {
		m := literalAtEnd.FindStringSubmatch(line)
		if m == nil {
			return nil
		}
		if body != nil || over || !strings.HasSuffix(strings.TrimSuffix(line, m[0]), "BODY[] ") {
			return fmt.Errorf("%w: unexpected literal", ErrProtocol)
		}
		n, err := strconv.Atoi(m[1])
		if err != nil || n > max(limit, maxDiscardBytes) {
			// Not ErrTooLarge: the stream is lost, not one message to pass over.
			return fmt.Errorf("%w: literal over every bound", ErrProtocol)
		}
		if n > limit {
			over = true
			if _, err := io.CopyN(io.Discard, c.reader, int64(n)); err != nil {
				return fmt.Errorf("imapread: read: %w", err)
			}
		} else {
			body = make([]byte, n)
			if _, err := io.ReadFull(c.reader, body); err != nil {
				return fmt.Errorf("imapread: read: %w", err)
			}
		}
		rest, err := c.line()
		if err != nil {
			return err
		}
		return noLiteral(rest)
	})
	switch {
	case err != nil:
	case over:
		err = ErrTooLarge
	case body == nil:
		err = ErrGone
	}
	return body, err
}

// Logout ends the session; the caller closes the connection.
func (c *Client) Logout(ctx context.Context) error {
	return c.within(ctx, func() error {
		_, err := c.command("LOGOUT", noLiteral)
		return err
	})
}
