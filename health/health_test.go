package health_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/AndreeJait/go-corekit/health"
)

func up(context.Context) error { return nil }

func get(t *testing.T, h http.Handler) (int, health.Report) {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	var rep health.Report
	if err := json.Unmarshal(rec.Body.Bytes(), &rep); err != nil {
		t.Fatal(err, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Errorf("Content-Type = %q", ct)
	}
	return rec.Code, rep
}

func TestReadyAllUp(t *testing.T) {
	h := health.New()
	h.Add("db", up)
	h.Add("cache", up)
	code, rep := get(t, h.ReadyHandler())
	if code != http.StatusOK || rep.Status != health.StatusUp || len(rep.Checks) != 2 {
		t.Fatalf("code=%d rep=%+v", code, rep)
	}
}

func TestReadyFailingCheck(t *testing.T) {
	h := health.New()
	h.Add("db", up)
	h.Add("broker", func(context.Context) error { return errors.New("connection refused") })
	code, rep := get(t, h.ReadyHandler())
	if code != http.StatusServiceUnavailable || rep.Status != health.StatusDown {
		t.Fatalf("code=%d rep=%+v", code, rep)
	}
	if got := rep.Failed(); !slices.Equal(got, []string{"broker"}) {
		t.Fatalf("Failed() = %v", got)
	}
	if rep.Checks["broker"].Error != "connection refused" {
		t.Fatalf("error = %q", rep.Checks["broker"].Error)
	}
}

func TestTimeoutRespectedEvenIfCheckIgnoresContext(t *testing.T) {
	h := health.New(health.WithTimeout(30 * time.Millisecond))
	release := make(chan struct{})
	defer close(release)
	h.Add("stuck", func(context.Context) error { <-release; return nil })
	h.Add("polite", func(ctx context.Context) error { <-ctx.Done(); return ctx.Err() })

	start := time.Now()
	rep := h.Check(context.Background())
	if d := time.Since(start); d > time.Second {
		t.Fatalf("Check took %v", d)
	}
	if got := rep.Failed(); !slices.Equal(got, []string{"polite", "stuck"}) {
		t.Fatalf("Failed() = %v", got)
	}
	if rep.Checks["stuck"].Error != health.ErrTimeout.Error() {
		t.Fatalf("stuck error = %q", rep.Checks["stuck"].Error)
	}
}

func TestPanicIsDown(t *testing.T) {
	h := health.New()
	h.Add("p", func(context.Context) error { panic("boom") })
	if rep := h.Check(context.Background()); rep.Status != health.StatusDown {
		t.Fatalf("rep = %+v", rep)
	}
}

func TestLiveNeverRunsChecks(t *testing.T) {
	h := health.New()
	h.Add("db", func(context.Context) error { t.Error("check called"); return nil })
	if code, rep := get(t, h.LiveHandler()); code != http.StatusOK || rep.Status != health.StatusUp {
		t.Fatalf("code=%d rep=%+v", code, rep)
	}
}

func TestNoChecksIsUp(t *testing.T) {
	if code, _ := get(t, health.New().ReadyHandler()); code != http.StatusOK {
		t.Fatal(code)
	}
}

func Example() {
	h := health.New(health.WithTimeout(time.Second))
	h.Add("postgres", func(context.Context) error { return nil })
	h.Add("kafka", func(context.Context) error { return errors.New("no brokers") })

	mux := http.NewServeMux()
	mux.Handle("GET /livez", h.LiveHandler())
	mux.Handle("GET /readyz", h.ReadyHandler())

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	var rep health.Report
	_ = json.Unmarshal(rec.Body.Bytes(), &rep)

	fmt.Println(rec.Code, rep.Status, rep.Failed())
	// Output:
	// 503 down [kafka]
}
