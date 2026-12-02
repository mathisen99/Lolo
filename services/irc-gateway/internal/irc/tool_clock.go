package irc

import (
	"time"
	_ "time/tzdata"

	v1 "lolo.local/contracts/v1"
)

func location(name string) (*time.Location, error) {
	if name == "" {
		name = v1.DefaultZone
	}
	return time.LoadLocation(name)
}
func localNow(t time.Time) string {
	loc, _ := location("")
	return t.In(loc).Format("Monday 2006-01-02 15:04 MST -07:00") + " " + loc.String()
}
func clockTool(now time.Time, name string) v1.ToolResult {
	loc, err := location(name)
	if err != nil || name == "Local" {
		return v1.ToolResult{Status: "unknown_timezone"}
	}
	t := now.In(loc)
	return v1.ToolResult{Status: "ok", Count: 1, Data: map[string]string{"date_time": t.Format(time.RFC3339), "weekday": t.Weekday().String(), "zone": loc.String(), "abbreviation": t.Format("MST")}}
}
func boundary(day string, loc *time.Location, now time.Time) (time.Time, error) {
	t := now.In(loc)
	switch day {
	case "yesterday":
		t = t.AddDate(0, 0, -1)
	case "today":
	default:
		return time.ParseInLocation("2006-01-02", day, loc)
	}
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, loc), nil
}
