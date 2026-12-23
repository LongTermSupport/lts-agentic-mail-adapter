// Package proxy is the adapter's seam to the untrusted-data proxy and the
// strict check of what comes back from it.
//
// The proxy is a model run as a separate, credential-less job that reads one
// sanitised mail and answers with one closed-schema JSON object. That answer
// is untrusted: the adapter, which holds the credentials, parses it with
// Parse and counts a failure; it never repairs or defaults a field.
//
// This package holds only the Runner interface and a Fake for tests. There is
// no real Runner here and nothing in the package connects to anything: the
// job runner belongs to another seat's design.
package proxy

import (
	"context"
	"sync"
)

// Job is one unit of work for the proxy.
type Job struct {
	// ID identifies this job.
	ID string
	// InboxID names the inbox the mail came from.
	InboxID string
	// Text is the sanitised mail, opaque to this package.
	Text string
}

// RawResult is the proxy's answer exactly as received: untrusted bytes.
type RawResult []byte

// Runner starts one proxy job and returns its raw answer.
type Runner interface {
	Run(ctx context.Context, job Job) (RawResult, error)
}

// Fake is a Runner for tests: it records each job and returns Answer and Err.
type Fake struct {
	Answer RawResult
	Err    error

	mu    sync.Mutex
	calls []Job
}

// Run refuses a cancelled context, then records job and returns the script.
func (f *Fake) Run(ctx context.Context, job Job) (RawResult, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	f.mu.Lock()
	f.calls = append(f.calls, job)
	f.mu.Unlock()
	return f.Answer, f.Err
}

// Calls returns the jobs run so far.
func (f *Fake) Calls() []Job {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]Job(nil), f.calls...)
}
