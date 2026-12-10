package scheduler_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/AndreeJait/go-corekit/scheduler"
)

func TestEveryAligned(t *testing.T) {
	at := time.Date(2026, 3, 1, 10, 7, 31, 5, time.UTC)
	if got, want := scheduler.Every(time.Minute).Next(at), time.Date(2026, 3, 1, 10, 8, 0, 0, time.UTC); !got.Equal(want) {
		t.Fatalf("Next = %v, want %v", got, want)
	}
	if got := scheduler.Every(0).Next(at); !got.After(at) {
		t.Fatalf("Every(0).Next = %v, not after %v", got, at)
	}
}

func TestCronNext(t *testing.T) {
	jkt, err := time.LoadLocation("Asia/Jakarta")
	if err != nil {
		t.Skip("no tzdata:", err)
	}
	from := time.Date(2026, 12, 10, 9, 30, 15, 0, time.UTC) // Thursday
	tests := []struct {
		expr string
		want time.Time
	}{
		{"* * * * *", time.Date(2026, 12, 10, 9, 31, 0, 0, time.UTC)},
		{"*/15 * * * *", time.Date(2026, 12, 10, 9, 45, 0, 0, time.UTC)},
		{"5/20 * * * *", time.Date(2026, 12, 10, 9, 45, 0, 0, time.UTC)},
		{"0 9 * * *", time.Date(2026, 12, 11, 9, 0, 0, 0, time.UTC)},
		{"30 9 * * *", time.Date(2026, 12, 11, 9, 30, 0, 0, time.UTC)},
		{"0 0 1 * *", time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)},
		{"0 12 * * 1-5", time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)},
		{"0 12 * * 0", time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)},
		{"0 12 * * 7", time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)},
		{"0 0 15 * 1", time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC)}, // day 15 OR Monday
		{"0 0 29 2 *", time.Date(2028, 2, 29, 0, 0, 0, 0, time.UTC)},
		{"0,30 8-10 * 12 *", time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC)},
		{"CRON_TZ=Asia/Jakarta 0 17 * * *", time.Date(2026, 12, 10, 17, 0, 0, 0, jkt)}, // 10:00 UTC
	}
	for _, tt := range tests {
		c, err := scheduler.Cron(tt.expr)
		if err != nil {
			t.Errorf("Cron(%q): %v", tt.expr, err)
			continue
		}
		if got := c.Next(from); !got.Equal(tt.want) {
			t.Errorf("Cron(%q).Next = %v, want %v", tt.expr, got, tt.want)
		}
		if c.String() != tt.expr {
			t.Errorf("String = %q", c.String())
		}
	}
}

func TestCronNeverMatches(t *testing.T) {
	if got := scheduler.MustCron("0 0 31 2 *").Next(time.Now()); !got.IsZero() {
		t.Fatalf("Next = %v, want zero", got)
	}
}

func TestCronErrors(t *testing.T) {
	for _, expr := range []string{
		"", "* * * *", "* * * * * *", "60 * * * *", "* 24 * * *", "* * 0 * *", "* * * 13 *",
		"* * * * 8", "*/0 * * * *", "a * * * *", "5-1 * * * *", "1-x * * * *", "CRON_TZ=Nowhere/City * * * * *",
	} {
		if _, err := scheduler.Cron(expr); err == nil {
			t.Errorf("Cron(%q) = nil error", expr)
		}
	}
	defer func() {
		if recover() == nil {
			t.Error("MustCron did not panic")
		}
	}()
	scheduler.MustCron("bad")
}

func ExampleCron() {
	c, _ := scheduler.Cron("0 9 * * 1-5")                  // 09:00 on weekdays
	from := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC) // a Friday
	fmt.Println(c.Next(from))
	// Output:
	// 2026-12-14 09:00:00 +0000 UTC
}
