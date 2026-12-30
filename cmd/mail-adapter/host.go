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
	"strconv"
	"syscall"
	"time"

	"github.com/LongTermSupport/lts-agentic-mail-adapter/internal/budget"
	"github.com/LongTermSupport/lts-agentic-mail-adapter/internal/config"
	"github.com/LongTermSupport/lts-agentic-mail-adapter/internal/fetch"
	"github.com/LongTermSupport/lts-agentic-mail-adapter/internal/imapread"
	"github.com/LongTermSupport/lts-agentic-mail-adapter/internal/service"
)

const (
	// passTimeout bounds one fetch.
	passTimeout = 10 * time.Minute
	// requestTimeout bounds one request of the reader.
	requestTimeout = 30 * time.Second
	// socketMode lets the service's group connect, and no one else.
	socketMode = 0o660
)

type wallClock struct{}

func (wallClock) Now() time.Time { return time.Now() }

// serve answers the reader on the socket until ctx ends. ready is called once it listens.
func serve(ctx context.Context, environ []string, report func(error), ready func()) error {
	settings, err := config.Load(environ)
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

// fetchMail makes one pass from the mailbox into the queue and writes its counts.
func fetchMail(ctx context.Context, environ []string, stdout io.Writer) (err error) {
	settings, err := config.Load(environ)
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
	counted, err := fetch.Pass(ctx, client, fetch.FileStore{Path: settings.QueueFile}, fetch.Options{
		Mailbox: settings.IMAPMailbox, MaxMessageBytes: settings.MaxMessageBytes, MaxQueued: settings.QueueMax,
	})
	if err != nil {
		return err
	}
	if _, err := fmt.Fprintf(stdout, "queued %d, skipped %d, full %t\n", counted.Queued, counted.Skipped, counted.Full); err != nil {
		return fmt.Errorf("fetch: report: %w", err)
	}
	return client.Logout(ctx)
}
