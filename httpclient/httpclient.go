// Package httpclient builds an *http.Client for calling other services:
// timeouts are always set, safe requests are retried with backoff, and a
// circuit breaker per host stops calls to a host that keeps failing.
//
//	client := httpclient.New(httpclient.Options{})
//	resp, err := client.Do(req) // GET: retried on 503; POST: never retried
//
// A request is retried only when repeating it is safe: its method is
// idempotent (GET, HEAD, OPTIONS, TRACE, PUT, DELETE) or it has an
// Idempotency-Key header, and its body can be sent again (no body, or
// req.GetBody is set, as http.NewRequest does for bytes and strings).
// Retries happen on transport errors and on 429, 502, 503 and 504.
package httpclient

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/AndreeJait/go-corekit/errs"
	"github.com/AndreeJait/go-corekit/httpx"
	"github.com/AndreeJait/go-corekit/logger"
	"github.com/AndreeJait/go-corekit/resilience"
	"github.com/AndreeJait/go-corekit/retry"
)

// Defaults for the zero fields of [Options].
const (
	DefaultTimeout               = 30 * time.Second
	DefaultDialTimeout           = 5 * time.Second
	DefaultTLSHandshakeTimeout   = 5 * time.Second
	DefaultResponseHeaderTimeout = 10 * time.Second
	DefaultIdleConnTimeout       = 90 * time.Second
)

// DefaultRetry is the retry policy used when Options.Retry is nil:
// 3 attempts, 100 ms then 200 ms waits (each up to 20% shorter), at most 2 s.
var DefaultRetry = retry.Policy{
	MaxAttempts:  3,
	InitialDelay: 100 * time.Millisecond,
	MaxDelay:     2 * time.Second,
	Jitter:       0.2,
}

// IdempotencyKeyHeader marks a request as safe to retry whatever its method.
const IdempotencyKeyHeader = "Idempotency-Key"

// Options configures [New]. The zero value is ready to use.
type Options struct {
	// Timeout limits the whole call, retries and reading the body included.
	// Zero means DefaultTimeout. It cannot be turned off.
	Timeout time.Duration
	// DialTimeout, TLSHandshakeTimeout, ResponseHeaderTimeout and
	// IdleConnTimeout configure the default transport. Zero means the
	// Default* constant. They are ignored when Transport is set.
	DialTimeout           time.Duration
	TLSHandshakeTimeout   time.Duration
	ResponseHeaderTimeout time.Duration
	IdleConnTimeout       time.Duration

	// Retry is the retry policy. Nil means DefaultRetry. Its RetryIf is
	// ignored: which calls are retried is fixed (see the package doc).
	Retry *retry.Policy
	// DisableRetry sends every request once.
	DisableRetry bool

	// Breaker configures the circuit breaker of each host. Nil means the
	// resilience defaults (open after 5 failures in a row, for 30 s). Its
	// IsFailure is ignored: transport errors and 5xx responses are failures,
	// a call canceled by the caller is not.
	Breaker *resilience.BreakerSettings
	// DisableBreaker turns the circuit breaker off.
	DisableBreaker bool

	// Transport sends the requests. Nil means a clone of
	// http.DefaultTransport with the timeouts above.
	Transport http.RoundTripper
}

// New returns an *http.Client with timeouts, retry and a breaker per host.
func New(opts Options) *http.Client {
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	return &http.Client{Timeout: timeout, Transport: NewTransport(opts)}
}

// NewTransport returns the round tripper used by [New], for clients that
// build their own *http.Client. Set a client timeout yourself in that case.
func NewTransport(opts Options) http.RoundTripper {
	base := opts.Transport
	if base == nil {
		base = baseTransport(opts)
	}
	t := &transport{base: base}
	if !opts.DisableRetry {
		p := DefaultRetry
		if opts.Retry != nil {
			p = *opts.Retry
		}
		p.RetryIf = nil
		t.retry = &p
	}
	if !opts.DisableBreaker {
		s := resilience.BreakerSettings{}
		if opts.Breaker != nil {
			s = *opts.Breaker
		}
		s.IsFailure = isFailure
		t.breakerSettings = &s
		t.breakers = map[string]*resilience.Breaker{}
	}
	return t
}

func baseTransport(opts Options) *http.Transport {
	or := func(d, def time.Duration) time.Duration {
		if d <= 0 {
			return def
		}
		return d
	}
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.DialContext = (&net.Dialer{Timeout: or(opts.DialTimeout, DefaultDialTimeout), KeepAlive: 30 * time.Second}).DialContext
	t.TLSHandshakeTimeout = or(opts.TLSHandshakeTimeout, DefaultTLSHandshakeTimeout)
	t.ResponseHeaderTimeout = or(opts.ResponseHeaderTimeout, DefaultResponseHeaderTimeout)
	t.IdleConnTimeout = or(opts.IdleConnTimeout, DefaultIdleConnTimeout)
	return t
}

type transport struct {
	base  http.RoundTripper
	retry *retry.Policy // nil = no retry

	breakerSettings *resilience.BreakerSettings // nil = no breaker
	mu              sync.Mutex
	breakers        map[string]*resilience.Breaker
}

// errRetryStatus marks a response whose status is worth a retry.
var errRetryStatus = errors.New("httpclient: retryable status")

// errServerStatus marks a 5xx response for the breaker.
var errServerStatus = errors.New("httpclient: server error status")

func (t *transport) RoundTrip(req *http.Request) (*http.Response, error) {
	if id := logger.RequestID(req.Context()); id != "" && req.Header.Get(httpx.RequestIDHeader) == "" {
		req = req.Clone(req.Context())
		req.Header.Set(httpx.RequestIDHeader, id)
	}
	if t.retry == nil || !canRetry(req) {
		return t.send(req)
	}

	var resp *http.Response
	attempt := 0
	err := retry.Do(req.Context(), *t.retry, func(ctx context.Context) error {
		attempt++
		if resp != nil { // the previous attempt got a retryable status
			discard(resp)
			resp = nil
		}
		r := req
		if attempt > 1 && req.GetBody != nil {
			body, err := req.GetBody()
			if err != nil {
				return retry.Permanent(err)
			}
			r = req.Clone(ctx)
			r.Body = body
		}
		res, err := t.send(r) //nolint:bodyclose // returned to the caller or discarded on the next attempt
		if err != nil {
			if errors.Is(err, resilience.ErrOpen) {
				return retry.Permanent(err)
			}
			return err
		}
		resp = res
		if retryStatus(res.StatusCode) {
			return errRetryStatus
		}
		return nil
	})
	if resp != nil {
		if cerr := req.Context().Err(); cerr != nil {
			discard(resp)
			return nil, cerr
		}
		if err == nil || errors.Is(err, errRetryStatus) {
			return resp, nil // the last answer, even if it is a 503
		}
		discard(resp)
	}
	return nil, err
}

// send makes one call through the host's breaker.
func (t *transport) send(req *http.Request) (*http.Response, error) {
	b := t.breaker(req.URL.Host)
	if b == nil {
		return t.base.RoundTrip(req)
	}
	var resp *http.Response
	err := b.Do(func() error {
		var err error
		resp, err = t.base.RoundTrip(req) //nolint:bodyclose // returned to the caller
		if err != nil {
			return err
		}
		if resp.StatusCode >= 500 {
			return errServerStatus
		}
		return nil
	})
	switch {
	case errors.Is(err, resilience.ErrOpen):
		return nil, errs.Wrap(err, errs.Unavailable, req.URL.Host+" is unavailable")
	case errors.Is(err, errServerStatus):
		return resp, nil
	}
	return resp, err
}

func (t *transport) breaker(host string) *resilience.Breaker {
	if t.breakerSettings == nil {
		return nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	b, ok := t.breakers[host]
	if !ok {
		b = resilience.NewBreaker(*t.breakerSettings)
		t.breakers[host] = b
	}
	return b
}

// isFailure counts transport errors and 5xx responses, but not calls the
// caller canceled.
func isFailure(err error) bool {
	return err != nil && !errors.Is(err, context.Canceled)
}

func canRetry(req *http.Request) bool {
	if req.Body != nil && req.Body != http.NoBody && req.GetBody == nil {
		return false // the body cannot be sent twice
	}
	switch req.Method {
	case "", http.MethodGet, http.MethodHead, http.MethodOptions, http.MethodTrace, http.MethodPut, http.MethodDelete:
		return true
	}
	return req.Header.Get(IdempotencyKeyHeader) != ""
}

func retryStatus(code int) bool {
	switch code {
	case http.StatusTooManyRequests, http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return true
	}
	return false
}

// discard reads a little of the body, so the connection can be reused, and
// closes it.
func discard(resp *http.Response) {
	_, _ = io.CopyN(io.Discard, resp.Body, 4<<10)
	_ = resp.Body.Close()
}
