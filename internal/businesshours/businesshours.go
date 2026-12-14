// Package businesshours holds the one rule that says whether a moment falls inside an
// organization's configured business hours, shared by the chatbot and by the AI's
// get_business_hours tool so the two can never disagree.
//
// The hours are ChatbotSettings.BusinessHours.Hours: a list of {day 0-6 (Sunday = 0), enabled,
// start_time, end_time} with "HH:MM" text compared as text. The clock is the server's: there is
// no per-organization time zone.
package businesshours

import (
	"time"

	"github.com/shridarpatil/whatomate/internal/models"
)

// entry reads one element of the hours list; ok is false when it is not a usable object.
func entry(raw any) (day int, enabled bool, start, end string, hasTimes, ok bool) {
	m, isMap := raw.(map[string]any)
	if !isMap {
		return 0, false, "", "", false, false
	}
	d, isNum := m["day"].(float64)
	if !isNum {
		return 0, false, "", "", false, false
	}
	enabled, _ = m["enabled"].(bool)
	start, okS := m["start_time"].(string)
	end, okE := m["end_time"].(string)
	return int(d), enabled, start, end, okS && okE, true
}

// Within reports whether now is inside the configured hours. The first entry for today decides:
// disabled means closed; one without both times is skipped in favour of the next entry for that
// day; otherwise it is open from start to end, both inclusive. No entry for today means closed.
func Within(hours models.JSONBArray, now time.Time) bool {
	today := int(now.Weekday())
	current := now.Format("15:04")
	for _, raw := range hours {
		day, enabled, start, end, hasTimes, ok := entry(raw)
		if !ok || day != today {
			continue
		}
		if !enabled {
			return false // the day exists but is disabled
		}
		if !hasTimes {
			continue
		}
		return current >= start && current <= end
	}
	return false
}

// DayHours is the opening of one weekday as Schedule reports it.
type DayHours struct {
	Day   time.Weekday
	Open  bool
	Start string
	End   string
}

// Schedule lists the seven weekdays, Sunday first, resolved by the same rule as Within: the
// first usable entry of each day decides. A day with no usable entry, or a disabled one, is closed.
func Schedule(hours models.JSONBArray) []DayHours {
	out := make([]DayHours, 7)
	decided := [7]bool{}
	for i := range out {
		out[i].Day = time.Weekday(i)
	}
	for _, raw := range hours {
		day, enabled, start, end, hasTimes, ok := entry(raw)
		if !ok || day < 0 || day > 6 || decided[day] {
			continue
		}
		if !enabled {
			decided[day] = true
			continue
		}
		if !hasTimes {
			continue
		}
		decided[day] = true
		out[day].Open, out[day].Start, out[day].End = true, start, end
	}
	return out
}

// OpenDuration is how much of the span [from, to) falls inside the configured hours, by the same
// per-day rule as Schedule and Within: a day is open from start up to and including the minute of
// end, so "08:00"-"18:00" counts ten hours and one minute, exactly the minutes Within calls open.
// Days are read in from's location, the same server clock Within uses. A span that is empty or
// runs backwards counts nothing.
func OpenDuration(hours models.JSONBArray, from, to time.Time) time.Duration {
	if !to.After(from) {
		return 0
	}
	to = to.In(from.Location())
	sched := Schedule(hours)

	var total time.Duration
	day := time.Date(from.Year(), from.Month(), from.Day(), 0, 0, 0, 0, from.Location())
	// A long disconnection never needs more than a year of days to pass any tolerance this is
	// used for; the bound keeps a corrupt timestamp from turning a sweep into a long loop.
	for i := 0; i < 366 && day.Before(to); i++ {
		d := sched[day.Weekday()]
		if d.Open {
			open, okS := clockOn(day, d.Start)
			end, okE := clockOn(day, d.End)
			if okS && okE {
				shut := end.Add(time.Minute)
				lo, hi := open, shut
				if from.After(lo) {
					lo = from
				}
				if to.Before(hi) {
					hi = to
				}
				if hi.After(lo) {
					total += hi.Sub(lo)
				}
			}
		}
		day = day.AddDate(0, 0, 1)
	}
	return total
}

// clockOn places an "HH:MM" text on the given day.
func clockOn(day time.Time, hhmm string) (time.Time, bool) {
	t, err := time.Parse("15:04", hhmm)
	if err != nil {
		return time.Time{}, false
	}
	return time.Date(day.Year(), day.Month(), day.Day(), t.Hour(), t.Minute(), 0, 0, day.Location()), true
}
