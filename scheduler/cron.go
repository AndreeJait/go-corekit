package scheduler

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// CronSchedule is a [Schedule] from a standard 5-field cron expression.
// Create it with [Cron].
type CronSchedule struct {
	expr   string
	loc    *time.Location // nil: the location of the time passed to Next
	minute uint64
	hour   uint64
	dom    uint64
	month  uint64
	dow    uint64
	// dom and dow are both restricted: a day matches if either matches.
	domOrDow bool
}

// Cron parses a cron expression with 5 fields: minute, hour, day of month,
// month, day of week (0 or 7 is Sunday). Each field accepts *, a number, a
// range a-b, a list a,b,c and a step */n or a-b/n. Names (JAN, MON) and the
// @daily style shortcuts are not supported.
//
// The time zone is the one of the time passed to Next (the scheduler uses
// local time), unless the expression starts with CRON_TZ=<zone>, for
// example "CRON_TZ=Asia/Jakarta 0 9 * * 1-5".
func Cron(expr string) (*CronSchedule, error) {
	c := &CronSchedule{expr: expr}
	spec := strings.TrimSpace(expr)
	if rest, ok := strings.CutPrefix(spec, "CRON_TZ="); ok {
		zone, fields, _ := strings.Cut(rest, " ")
		loc, err := time.LoadLocation(zone)
		if err != nil {
			return nil, fmt.Errorf("scheduler: cron %q: %w", expr, err)
		}
		c.loc, spec = loc, fields
	}
	f := strings.Fields(spec)
	if len(f) != 5 {
		return nil, fmt.Errorf("scheduler: cron %q: want 5 fields, got %d", expr, len(f))
	}
	fields := []struct {
		dst      *uint64
		min, max int
	}{{&c.minute, 0, 59}, {&c.hour, 0, 23}, {&c.dom, 1, 31}, {&c.month, 1, 12}, {&c.dow, 0, 7}}
	for i, fd := range fields {
		bits, err := parseField(f[i], fd.min, fd.max)
		if err != nil {
			return nil, fmt.Errorf("scheduler: cron %q: field %d (%s): %w", expr, i+1, f[i], err)
		}
		*fd.dst = bits
	}
	if c.dow&(1<<7) != 0 { // 7 is Sunday too
		c.dow |= 1
	}
	c.domOrDow = !strings.HasPrefix(f[2], "*") && !strings.HasPrefix(f[4], "*")
	return c, nil
}

// MustCron is [Cron] that panics on error, for expressions written in code.
func MustCron(expr string) *CronSchedule {
	c, err := Cron(expr)
	if err != nil {
		panic(err)
	}
	return c
}

// String returns the expression as given to [Cron].
func (c *CronSchedule) String() string { return c.expr }

func parseField(s string, lo, hi int) (uint64, error) {
	var set uint64
	for part := range strings.SplitSeq(s, ",") {
		rng, stepStr, hasStep := strings.Cut(part, "/")
		step := 1
		if hasStep {
			n, err := strconv.Atoi(stepStr)
			if err != nil || n <= 0 {
				return 0, fmt.Errorf("bad step %q", stepStr)
			}
			step = n
		}
		from, to := lo, hi
		switch {
		case rng == "*":
		case strings.Contains(rng, "-"):
			a, b, _ := strings.Cut(rng, "-")
			var err1, err2 error
			from, err1 = strconv.Atoi(a)
			to, err2 = strconv.Atoi(b)
			if err1 != nil || err2 != nil {
				return 0, fmt.Errorf("bad range %q", rng)
			}
		default:
			n, err := strconv.Atoi(rng)
			if err != nil {
				return 0, fmt.Errorf("bad value %q", rng)
			}
			from, to = n, n
			if hasStep {
				to = hi
			}
		}
		if from < lo || to > hi || from > to {
			return 0, fmt.Errorf("%q out of range %d-%d", part, lo, hi)
		}
		for v := from; v <= to; v += step {
			set |= 1 << v
		}
	}
	return set, nil
}

func has(set uint64, v int) bool { return set&(1<<v) != 0 }

// Next implements [Schedule]. It returns the zero time if no time matches
// within five years (for example "0 0 31 2 *").
func (c *CronSchedule) Next(after time.Time) time.Time {
	origLoc := after.Location()
	if c.loc != nil {
		after = after.In(c.loc)
	}
	loc := after.Location()
	t := after.Truncate(time.Minute).Add(time.Minute)
	limit := after.Year() + 5
	for t.Year() <= limit {
		switch {
		case !has(c.month, int(t.Month())):
			t = time.Date(t.Year(), t.Month()+1, 1, 0, 0, 0, 0, loc)
		case !c.dayMatches(t):
			t = time.Date(t.Year(), t.Month(), t.Day()+1, 0, 0, 0, 0, loc)
		case !has(c.hour, t.Hour()):
			t = time.Date(t.Year(), t.Month(), t.Day(), t.Hour()+1, 0, 0, 0, loc)
		case !has(c.minute, t.Minute()):
			t = t.Truncate(time.Minute).Add(time.Minute)
		default:
			return t.In(origLoc)
		}
	}
	return time.Time{}
}

func (c *CronSchedule) dayMatches(t time.Time) bool {
	dom, dow := has(c.dom, t.Day()), has(c.dow, int(t.Weekday()))
	if c.domOrDow {
		return dom || dow
	}
	return dom && dow
}
