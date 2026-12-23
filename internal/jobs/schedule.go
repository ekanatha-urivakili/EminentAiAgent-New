package jobs

import (
	"errors"
	"time"
	_ "time/tzdata" // the image of the gateway has no time zones of its own
)

// Schedule runs a search once a day at a local time.
type Schedule struct {
	Enabled bool   `json:"enabled"`
	Time    string `json:"time"`      // 15:04
	Zone    string `json:"time_zone"` // an IANA name
}

// CatchUp is how late a run may start, for example after the Mac slept. Older ones are shown as skipped.
const CatchUp = 12 * time.Hour

func (s Schedule) parse() (minutes int, loc *time.Location, err error) {
	at, err := time.Parse("15:04", s.Time)
	if err != nil {
		return 0, nil, errors.New("the time must look like 09:30")
	}
	if s.Zone == "" || s.Zone == "Local" {
		return 0, nil, errors.New("choose a time zone")
	}
	if loc, err = time.LoadLocation(s.Zone); err != nil {
		return 0, nil, errors.New("unknown time zone")
	}
	return at.Hour()*60 + at.Minute(), loc, nil
}

// Check reports why a schedule cannot be used.
func (s Schedule) Check() error {
	_, _, err := s.parse()
	return err
}

// occurrence is the moment of the run on a local day: the first time that the clock shows the wanted time or a
// later one. That is the first of two when an hour repeats, and the end of the gap when an hour is missing.
func occurrence(year int, month time.Month, day, minutes int, loc *time.Location) time.Time {
	t := time.Date(year, month, day, minutes/60, minutes%60, 0, 0, loc).Add(-3 * time.Hour)
	for range 6 * 60 {
		if local := t.In(loc); local.Day() == day && local.Hour()*60+local.Minute() >= minutes {
			return t
		}
		t = t.Add(time.Minute)
	}
	return t
}

// Occurrence is one planned run. Day is the local date, and names it.
type Occurrence struct {
	Day string
	At  time.Time
}

// Past returns the runs of the last week that were planned after since, newest first.
func (s Schedule) Past(now, since time.Time) []Occurrence {
	minutes, loc, err := s.parse()
	if err != nil || !s.Enabled {
		return nil
	}
	var out []Occurrence
	today := now.In(loc)
	for back := range 7 {
		d := time.Date(today.Year(), today.Month(), today.Day()-back, 12, 0, 0, 0, loc)
		if at := occurrence(d.Year(), d.Month(), d.Day(), minutes, loc); !at.After(now) && at.After(since) {
			out = append(out, Occurrence{Day: d.Format(time.DateOnly), At: at})
		}
	}
	return out
}

// Next returns the coming run.
func (s Schedule) Next(now time.Time) (time.Time, bool) {
	minutes, loc, err := s.parse()
	if err != nil || !s.Enabled {
		return time.Time{}, false
	}
	today := now.In(loc)
	for ahead := range 3 {
		d := time.Date(today.Year(), today.Month(), today.Day()+ahead, 12, 0, 0, 0, loc)
		if at := occurrence(d.Year(), d.Month(), d.Day(), minutes, loc); at.After(now) {
			return at, true
		}
	}
	return time.Time{}, false
}
