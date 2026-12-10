package httpclient_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/AndreeJait/go-corekit/errs"
	"github.com/AndreeJait/go-corekit/httpclient"
	"github.com/AndreeJait/go-corekit/httpx"
	"github.com/AndreeJait/go-corekit/logger"
	"github.com/AndreeJait/go-corekit/resilience"
	"github.com/AndreeJait/go-corekit/retry"
)

// fake answers with the next status in its list (an error when the status
// is 0) and records what it received.
type fake struct {
	mu       sync.Mutex
	statuses []int
	calls    int
	bodies   []string
	reqs     []*http.Request
}

func (f *fake) RoundTrip(req *http.Request) (*http.Response, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	b := ""
	if req.Body != nil {
		raw, _ := io.ReadAll(req.Body)
		b = string(raw)
	}
	f.bodies = append(f.bodies, b)
	f.reqs = append(f.reqs, req)
	status := f.statuses[min(f.calls, len(f.statuses)-1)]
	f.calls++
	if status == 0 {
		return nil, errors.New("connection reset")
	}
	return &http.Response{
		StatusCode: status,
		Body:       io.NopCloser(strings.NewReader(fmt.Sprintf("answer %d", f.calls))),
		Header:     http.Header{},
		Request:    req,
	}, nil
}

func (f *fake) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

var fastRetry = &retry.Policy{MaxAttempts: 3, InitialDelay: time.Millisecond}

func client(f *fake, opts httpclient.Options) *http.Client {
	opts.Transport = f
	if opts.Retry == nil {
		opts.Retry = fastRetry
	}
	return httpclient.New(opts)
}

// reply is what do got back: the status and body, already read and closed.
type reply struct {
	status int
	body   string
}

func do(t *testing.T, c *http.Client, method, body string, header ...string) (reply, error) {
	t.Helper()
	var r io.Reader
	if body != "" {
		r = strings.NewReader(body)
	}
	req, err := http.NewRequestWithContext(context.Background(), method, "http://orders.svc/orders", r)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	resp, err := c.Do(req)
	if err != nil {
		return reply{}, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	return reply{resp.StatusCode, string(b)}, err
}

func TestRetryByMethod(t *testing.T) {
	tests := []struct {
		method string
		header []string
		calls  int
	}{
		{http.MethodGet, nil, 3},
		{http.MethodHead, nil, 3},
		{http.MethodPut, nil, 3},
		{http.MethodDelete, nil, 3},
		{http.MethodOptions, nil, 3},
		{http.MethodPost, nil, 1},
		{http.MethodPatch, nil, 1},
		{http.MethodPost, []string{httpclient.IdempotencyKeyHeader, "k-1"}, 3},
	}
	for _, tt := range tests {
		t.Run(fmt.Sprint(tt.method, tt.header), func(t *testing.T) {
			f := &fake{statuses: []int{503}}
			resp, err := do(t, client(f, httpclient.Options{DisableBreaker: true}), tt.method, "", tt.header...)
			if err != nil {
				t.Fatal(err)
			}
			if resp.status != 503 || f.count() != tt.calls {
				t.Fatalf("status %d after %d calls, want 503 after %d", resp.status, f.count(), tt.calls)
			}
		})
	}
}

func TestRetryByStatus(t *testing.T) {
	for _, tt := range []struct {
		status int
		retry  bool
	}{
		{200, false}, {400, false}, {404, false}, {500, false}, {501, false},
		{429, true}, {502, true}, {503, true}, {504, true},
	} {
		f := &fake{statuses: []int{tt.status, 200}}
		resp, err := do(t, client(f, httpclient.Options{DisableBreaker: true}), http.MethodGet, "")
		if err != nil {
			t.Fatal(err)
		}
		want := map[bool]int{false: tt.status, true: 200}[tt.retry]
		if resp.status != want {
			t.Errorf("first %d: got %d after %d calls, want %d", tt.status, resp.status, f.count(), want)
		}
	}
}

func TestRetryTransportError(t *testing.T) {
	f := &fake{statuses: []int{0, 0, 200}}
	resp, err := do(t, client(f, httpclient.Options{DisableBreaker: true}), http.MethodGet, "")
	if err != nil || resp.status != 200 || f.count() != 3 {
		t.Fatalf("resp=%v err=%v calls=%d", resp, err, f.count())
	}

	f = &fake{statuses: []int{0}}
	_, err = do(t, client(f, httpclient.Options{DisableBreaker: true}), http.MethodPost, "x")
	if err == nil || f.count() != 1 {
		t.Fatalf("POST: err=%v calls=%d, want an error after 1 call", err, f.count())
	}
}

func TestLastResponseIsReadable(t *testing.T) {
	f := &fake{statuses: []int{503}}
	resp, err := do(t, client(f, httpclient.Options{DisableBreaker: true}), http.MethodGet, "")
	if err != nil {
		t.Fatal(err)
	}
	if resp.body != "answer 3" {
		t.Fatalf("body %q, want the last answer", resp.body)
	}
}

func TestBodyIsSentAgain(t *testing.T) {
	f := &fake{statuses: []int{503, 502, 201}}
	resp, err := do(t, client(f, httpclient.Options{DisableBreaker: true}), http.MethodPut, `{"qty":2}`)
	if err != nil || resp.status != 201 {
		t.Fatal(resp, err)
	}
	for i, b := range f.bodies {
		if b != `{"qty":2}` {
			t.Errorf("attempt %d sent %q", i+1, b)
		}
	}
}

func TestBodyWithoutGetBodyIsNotRetried(t *testing.T) {
	f := &fake{statuses: []int{503}}
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodPut, "http://orders.svc/orders", io.NopCloser(strings.NewReader("x")))
	resp, err := client(f, httpclient.Options{DisableBreaker: true}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if f.count() != 1 {
		t.Fatalf("calls = %d, want 1", f.count())
	}
}

func TestDisableRetry(t *testing.T) {
	f := &fake{statuses: []int{503}}
	if _, err := do(t, client(f, httpclient.Options{DisableRetry: true, DisableBreaker: true}), http.MethodGet, ""); err != nil {
		t.Fatal(err)
	}
	if f.count() != 1 {
		t.Fatalf("calls = %d", f.count())
	}
}

func TestContextCancelStopsRetries(t *testing.T) {
	f := &fake{statuses: []int{503}}
	c := client(f, httpclient.Options{DisableBreaker: true, Retry: &retry.Policy{MaxAttempts: 10, InitialDelay: time.Hour}})
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://orders.svc/", nil)
	start := time.Now()
	resp, err := c.Do(req)
	if resp != nil {
		resp.Body.Close()
	}
	if !errors.Is(err, context.DeadlineExceeded) || time.Since(start) > time.Second {
		t.Fatalf("err = %v after %v", err, time.Since(start))
	}
	if errs.KindOf(err) != errs.Unavailable {
		t.Fatalf("kind = %v", errs.KindOf(err))
	}
}

func TestBreakerOpensPerHost(t *testing.T) {
	f := &fake{statuses: []int{500}}
	c := client(f, httpclient.Options{
		DisableRetry: true,
		Breaker:      &resilience.BreakerSettings{FailureThreshold: 2, OpenTimeout: time.Hour},
	})
	for range 2 {
		if resp, err := do(t, c, http.MethodGet, ""); err != nil || resp.status != 500 {
			t.Fatal(resp, err)
		}
	}
	_, err := do(t, c, http.MethodGet, "")
	if !errors.Is(err, resilience.ErrOpen) || errs.KindOf(err) != errs.Unavailable {
		t.Fatalf("err = %v (kind %v), want open breaker, unavailable", err, errs.KindOf(err))
	}
	if f.count() != 2 {
		t.Fatalf("calls = %d: an open breaker must not call", f.count())
	}

	req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, "http://other.svc/", nil)
	resp, err := c.Do(req)
	if err != nil {
		t.Fatalf("other host: %v", err)
	}
	resp.Body.Close()
}

func TestBreakerIgnoresClientErrors(t *testing.T) {
	f := &fake{statuses: []int{404}}
	c := client(f, httpclient.Options{DisableRetry: true, Breaker: &resilience.BreakerSettings{FailureThreshold: 1}})
	for range 3 {
		if resp, err := do(t, c, http.MethodGet, ""); err != nil || resp.status != 404 {
			t.Fatal(resp, err)
		}
	}
}

func TestOpenBreakerStopsRetries(t *testing.T) {
	f := &fake{statuses: []int{503}}
	c := client(f, httpclient.Options{
		Retry:   &retry.Policy{MaxAttempts: 5, InitialDelay: time.Millisecond},
		Breaker: &resilience.BreakerSettings{FailureThreshold: 2, OpenTimeout: time.Hour},
	})
	_, err := do(t, c, http.MethodGet, "")
	if !errors.Is(err, resilience.ErrOpen) || f.count() != 2 {
		t.Fatalf("err = %v, calls = %d", err, f.count())
	}
}

func TestRequestIDIsPassedOn(t *testing.T) {
	f := &fake{statuses: []int{200}}
	c := client(f, httpclient.Options{})
	ctx := logger.WithRequestID(context.Background(), "r-42")

	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://orders.svc/", nil)
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if got := f.reqs[0].Header.Get(httpx.RequestIDHeader); got != "r-42" {
		t.Fatalf("header = %q", got)
	}
	if req.Header.Get(httpx.RequestIDHeader) != "" {
		t.Fatal("caller's request was modified")
	}

	req, _ = http.NewRequestWithContext(ctx, http.MethodGet, "http://orders.svc/", nil)
	req.Header.Set(httpx.RequestIDHeader, "mine")
	resp, err = c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if got := f.reqs[1].Header.Get(httpx.RequestIDHeader); got != "mine" {
		t.Fatalf("header = %q, want the caller's", got)
	}
}

func TestTimeoutsAlwaysSet(t *testing.T) {
	c := httpclient.New(httpclient.Options{})
	if c.Timeout != httpclient.DefaultTimeout {
		t.Fatalf("Timeout = %v", c.Timeout)
	}
	if c := httpclient.New(httpclient.Options{Timeout: -1}); c.Timeout != httpclient.DefaultTimeout {
		t.Fatalf("negative Timeout gave %v", c.Timeout)
	}
}

func TestResponseHeaderTimeout(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer srv.Close()
	defer close(release)

	c := httpclient.New(httpclient.Options{ResponseHeaderTimeout: 30 * time.Millisecond, DisableRetry: true})
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, srv.URL, nil)
	start := time.Now()
	resp, err := c.Do(req)
	if resp != nil {
		resp.Body.Close()
	}
	if err == nil || time.Since(start) > 2*time.Second {
		t.Fatalf("err = %v after %v, want a timeout", err, time.Since(start))
	}
}

func TestRealServerRetry(t *testing.T) {
	var mu sync.Mutex
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		calls++
		n := calls
		mu.Unlock()
		b, _ := io.ReadAll(r.Body)
		if n < 3 {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = io.WriteString(w, strings.Repeat("busy ", 2000)) // drained before the next try
			return
		}
		_, _ = fmt.Fprintf(w, "got %s", b)
	}))
	defer srv.Close()

	c := httpclient.New(httpclient.Options{Retry: fastRetry})
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodPut, srv.URL, strings.NewReader("v2"))
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 || string(b) != "got v2" || calls != 3 {
		t.Fatalf("status %d body %q calls %d", resp.StatusCode, b, calls)
	}
}

func Example() {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"id":"o-1"}`)
	}))
	defer srv.Close()

	client := httpclient.New(httpclient.Options{}) // 30 s timeout, 3 tries, breaker per host

	req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, srv.URL+"/orders/o-1", nil)
	resp, err := client.Do(req)
	if err != nil {
		// errs.KindOf(err) == errs.Unavailable when the host's breaker is open
		fmt.Println(err)
		return
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	fmt.Println(resp.StatusCode, string(b))
	// Output: 200 {"id":"o-1"}
}
