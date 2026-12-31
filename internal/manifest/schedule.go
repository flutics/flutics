package manifest

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Schedule runs one of the app's actions on a timer, as a service identity
// with no user and only the groups it names. Times are UTC.
type Schedule struct {
	Name   string         `json:"name" yaml:"name"`
	Cron   string         `json:"cron,omitempty" yaml:"cron"`   // 5 fields: minute hour day-of-month month day-of-week
	Every  string         `json:"every,omitempty" yaml:"every"` // a Go duration of at least MinScheduleEvery
	Action string         `json:"action" yaml:"action"`
	Groups []string       `json:"groups,omitempty" yaml:"groups"`
	Args   map[string]any `json:"args,omitempty" yaml:"args"` // literals
}

// MinScheduleEvery is also the runner's tick: nothing fires more often.
const MinScheduleEvery = time.Minute

const maxSchedules = 50

var scheduleNameRe = regexp.MustCompile(`^[a-z][a-z0-9_]{0,62}$`)

// Due reports whether the schedule should fire at now, given when it last ran.
// A missed run is not made up: the caller records now as the last run.
func (s *Schedule) Due(last, now time.Time) bool {
	if s.Every != "" {
		d, err := time.ParseDuration(s.Every)
		return err == nil && !now.Before(last.Add(d))
	}
	c, err := ParseCron(s.Cron)
	if err != nil {
		return false
	}
	n := c.Next(last)
	return !n.IsZero() && !n.After(now)
}

// Cron is a parsed 5-field cron expression (lists, ranges, steps and *).
type Cron struct {
	min, hour, dom, month, dow uint64
	domAny, dowAny             bool
}

var cronLimits = [5][2]int{{0, 59}, {0, 23}, {1, 31}, {1, 12}, {0, 7}}

// ParseCron parses "m h dom mon dow"; day-of-week 7 is Sunday.
func ParseCron(expr string) (*Cron, error) {
	f := strings.Fields(expr)
	if len(f) != 5 {
		return nil, fmt.Errorf("cron needs 5 fields (minute hour day-of-month month day-of-week)")
	}
	var set [5]uint64
	for i, field := range f {
		lo, hi := cronLimits[i][0], cronLimits[i][1]
		for _, part := range strings.Split(field, ",") {
			rng, step, hasStep := strings.Cut(part, "/")
			st := 1
			if hasStep {
				var err error
				if st, err = strconv.Atoi(step); err != nil || st < 1 {
					return nil, fmt.Errorf("bad step in %q", field)
				}
			}
			a, b := lo, hi
			if rng != "*" {
				x, y, isRange := strings.Cut(rng, "-")
				var err1, err2 error
				a, err1 = strconv.Atoi(x)
				b = a
				if isRange {
					b, err2 = strconv.Atoi(y)
				} else if hasStep {
					b = hi
				}
				if err1 != nil || err2 != nil || a < lo || b > hi || a > b {
					return nil, fmt.Errorf("bad value in %q", field)
				}
			}
			for v := a; v <= b; v += st {
				set[i] |= 1 << v
			}
		}
	}
	if set[4]&(1<<7) != 0 {
		set[4] |= 1
	}
	return &Cron{set[0], set[1], set[2], set[3], set[4], f[2] == "*", f[4] == "*"}, nil
}

func (c *Cron) dayOK(t time.Time) bool {
	dom, dow := c.dom&(1<<t.Day()) != 0, c.dow&(1<<int(t.Weekday())) != 0
	switch { // cron: when both day fields are restricted, either matches
	case c.domAny || c.dowAny:
		return dom && dow
	default:
		return dom || dow
	}
}

// Next returns the first matching minute after t (UTC), or the zero time when
// none comes within five years.
func (c *Cron) Next(t time.Time) time.Time {
	t = t.UTC().Truncate(time.Minute).Add(time.Minute)
	for end := t.AddDate(5, 0, 0); t.Before(end); {
		switch {
		case c.month&(1<<int(t.Month())) == 0:
			t = time.Date(t.Year(), t.Month()+1, 1, 0, 0, 0, 0, time.UTC)
		case !c.dayOK(t):
			t = time.Date(t.Year(), t.Month(), t.Day()+1, 0, 0, 0, 0, time.UTC)
		case c.hour&(1<<t.Hour()) == 0:
			t = t.Truncate(time.Hour).Add(time.Hour)
		case c.min&(1<<t.Minute()) == 0:
			t = t.Add(time.Minute)
		default:
			return t
		}
	}
	return time.Time{}
}

func validateSchedules(r *Result, m *Manifest) {
	if len(m.Schedules) > maxSchedules {
		r.err("schedules", "at most %d schedules", maxSchedules)
	}
	seen := map[string]bool{}
	for i, s := range m.Schedules {
		p := fmt.Sprintf("schedules[%d]", i)
		if !scheduleNameRe.MatchString(s.Name) {
			r.err(p+".name", "must match %s", scheduleNameRe)
		}
		if seen[s.Name] {
			r.err(p+".name", "duplicate schedule %q", s.Name)
		}
		seen[s.Name] = true
		switch {
		case (s.Cron == "") == (s.Every == ""):
			r.err(p, "set exactly one of cron or every")
		case s.Cron != "":
			if c, err := ParseCron(s.Cron); err != nil {
				r.err(p+".cron", "%v", err)
			} else if c.Next(time.Now()).IsZero() {
				r.err(p+".cron", "never matches a date")
			}
		default:
			if d, err := time.ParseDuration(s.Every); err != nil || d < MinScheduleEvery {
				r.err(p+".every", "must be a duration of at least %s, such as 15m or 24h", MinScheduleEvery)
			}
		}
		for _, g := range s.Groups {
			if strings.TrimSpace(g) == "" {
				r.err(p+".groups", "must not contain empty names")
			}
		}
		a := m.Action(s.Action)
		if a == nil {
			r.err(p+".action", "must be an action of this app")
			continue
		}
		if a.Require != "" && !slices.ContainsFunc(s.Groups, func(g string) bool { return strings.EqualFold(g, a.Require) }) {
			r.warn(p+".groups", "action %s requires group %s, which is not listed here: every run will be refused", a.ID, a.Require)
		}
		declared := map[string]bool{}
		for _, ar := range a.Args {
			declared[ar.Name] = true
			if _, ok := s.Args[ar.Name]; !ok && !ar.Optional && ar.Default == nil {
				r.err(p+".args", "required argument %q of %s is not set", ar.Name, a.ID)
			}
		}
		for name := range s.Args {
			if !declared[name] {
				r.err(p+".args."+name, "is not an argument of %s", a.ID)
			}
		}
	}
}
