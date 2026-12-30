package main

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	"github.com/LongTermSupport/lts-agentic-mail-adapter/internal/budget"
	"github.com/LongTermSupport/lts-agentic-mail-adapter/internal/config"
	"github.com/LongTermSupport/lts-agentic-mail-adapter/internal/fetch"
	"github.com/LongTermSupport/lts-agentic-mail-adapter/internal/imapread"
	"github.com/LongTermSupport/lts-agentic-mail-adapter/internal/mailin"
	"github.com/LongTermSupport/lts-agentic-mail-adapter/internal/matrixroom"
	"github.com/LongTermSupport/lts-agentic-mail-adapter/internal/service"
)

const (
	// passTimeout bounds one fetch.
	passTimeout = 10 * time.Minute
	// requestTimeout bounds one request of the reader.
	requestTimeout = 30 * time.Second
	// socketMode lets the service's group connect, and no one else.
	socketMode = 0o660
	// maxBundleBytes bounds the bus's bundle, which holds a certificate and little else.
	maxBundleBytes = 1 << 18
)

type wallClock struct{}

func (wallClock) Now() time.Time { return time.Now() }

// serve answers the reader on the socket until ctx ends. ready is called once it listens.
func serve(ctx context.Context, environ []string, report func(error), ready func()) (err error) {
	settings, err := config.LoadServe(environ)
	if err != nil {
		return err
	}
	counters, err := budget.NewFileStore(settings.BudgetStateFile)
	if err != nil {
		return err
	}
	spend, err := budget.Open(wallClock{}, settings.Budget, counters)
	if err != nil {
		return err
	}
	lock, err := claim(settings.Socket + ".lock")
	if err != nil {
		return err
	}
	// Closing releases the lock.
	defer func() { err = errors.Join(err, lock.Close()) }()
	listener, err := listen(ctx, settings.Socket)
	if err != nil {
		return err
	}
	server := &http.Server{
		Handler: service.Handler(service.Settings{
			Store: fetch.FileStore{Path: settings.QueueFile}, Budget: spend, Inbox: settings.InboxID,
			Token: settings.ReaderToken.Reveal(), MaxAnswers: settings.QueueMax, Report: report,
		}),
		ReadTimeout:  requestTimeout,
		WriteTimeout: requestTimeout,
	}
	stopped := context.AfterFunc(ctx, func() {
		if err := server.Close(); err != nil {
			report(err)
		}
	})
	defer stopped()
	ready()
	if err := server.Serve(listener); !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("serve: %w", err)
	}
	return nil
}

// claim takes the lock only one service can hold, so that two starting at once cannot
// both clear the socket and then share the budget's file.
func claim(path string) (*os.File, error) {
	lock, err := os.OpenFile(filepath.Clean(path), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("socket: lock: %w", err)
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return nil, errors.Join(fmt.Errorf("socket: another service holds the lock: %w", err), lock.Close())
	}
	return lock, nil
}

// listen opens the socket, clearing one an earlier run left. One that still answers, and
// anything else at the path, is left where it is: two services would share the files.
func listen(ctx context.Context, path string) (net.Listener, error) {
	info, err := os.Lstat(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return nil, fmt.Errorf("socket: %w", err)
	case info.Mode()&fs.ModeSocket == 0:
		return nil, errors.New("socket: something that is not a socket is at the path")
	default:
		conn, err := (&net.Dialer{}).DialContext(ctx, "unix", path)
		if err == nil {
			return nil, errors.Join(errors.New("socket: another service is answering at the path"), conn.Close())
		}
		if !errors.Is(err, syscall.ECONNREFUSED) {
			return nil, fmt.Errorf("socket: %w", err)
		}
		if err := os.Remove(path); err != nil {
			return nil, fmt.Errorf("socket: %w", err)
		}
	}
	listener, err := (&net.ListenConfig{}).Listen(ctx, "unix", path)
	if err != nil {
		return nil, fmt.Errorf("socket: %w", err)
	}
	if err := os.Chmod(path, socketMode); err != nil {
		return nil, errors.Join(fmt.Errorf("socket: %w", err), listener.Close())
	}
	return listener, nil
}

// postAnswers passes the waiting answers on to the room and writes how many went.
func postAnswers(ctx context.Context, environ []string, stdout io.Writer) error {
	settings, err := config.LoadPost(environ)
	if err != nil {
		return err
	}
	bundle, err := readPrivate(settings.BusBundleFile)
	if err != nil {
		return err
	}
	room, err := matrixroom.Open(bundle)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, passTimeout)
	defer cancel()
	posted, passErr := mailin.PassOn(ctx, fetch.FileStore{Path: settings.QueueFile}, room)
	if _, err := fmt.Fprintf(stdout, "posted %d\n", posted); err != nil {
		return errors.Join(passErr, fmt.Errorf("post: report: %w", err))
	}
	return passErr
}

// readPrivate reads a bounded file of this user's that no one else may open. A link is not
// followed, and a pipe is not waited on.
func readPrivate(path string) (data []byte, err error) {
	file, err := os.OpenFile(filepath.Clean(path), os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, fmt.Errorf("post: bundle: %w", err)
	}
	defer func() { err = errors.Join(err, file.Close()) }()
	info, err := file.Stat()
	if err != nil {
		return nil, fmt.Errorf("post: bundle: %w", err)
	}
	owner, known := info.Sys().(*syscall.Stat_t)
	if !known || int(owner.Uid) != os.Geteuid() || !info.Mode().IsRegular() || info.Mode().Perm()&0o077 != 0 {
		return nil, errors.New("post: bundle: not a file only its owner can open")
	}
	data, err = io.ReadAll(io.LimitReader(file, maxBundleBytes+1))
	if err != nil {
		return nil, fmt.Errorf("post: bundle: %w", err)
	}
	if len(data) > maxBundleBytes {
		return nil, errors.New("post: bundle: too large")
	}
	return data, nil
}

// fetchMail makes one pass from the mailbox into the queue and writes its counts.
func fetchMail(ctx context.Context, environ []string, stdout io.Writer) (err error) {
	settings, err := config.LoadFetch(environ)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, passTimeout)
	defer cancel()
	dialer := &tls.Dialer{Config: &tls.Config{ServerName: settings.IMAPTLSName, MinVersion: tls.VersionTLS12}}
	conn, err := dialer.DialContext(ctx, "tcp", net.JoinHostPort(settings.IMAPHost, strconv.Itoa(settings.IMAPPort)))
	if err != nil {
		return fmt.Errorf("fetch: connect: %w", err)
	}
	defer func() { err = errors.Join(err, conn.Close()) }()
	client, err := imapread.New(ctx, conn)
	if err != nil {
		return err
	}
	if err := client.Login(ctx, settings.IMAPUser, settings.IMAPPassword.Reveal()); err != nil {
		return err
	}
	var skipped []string
	counted, err := fetch.Pass(ctx, client, fetch.FileStore{Path: settings.QueueFile}, fetch.Options{
		Mailbox: settings.IMAPMailbox, MaxMessageBytes: settings.MaxMessageBytes, MaxQueued: settings.QueueMax,
		// A person looks a mail up by its id; nothing of the mail is written.
		OnSkip: func(id string) { skipped = append(skipped, id) },
	})
	// Written even when the pass failed: a mail passed over is not read again, so this is
	// the one time it is named.
	_, printErr := fmt.Fprintf(stdout, "queued %d, skipped %d %v, full %t, left as old %d\n", counted.Queued, counted.Skipped, skipped, counted.Full, counted.Old)
	if printErr != nil {
		printErr = fmt.Errorf("fetch: report: %w", printErr)
	}
	if err != nil || printErr != nil {
		return errors.Join(err, printErr)
	}
	return client.Logout(ctx)
}
