package node

import (
	"errors"
	"strings"
	"time"
	_ "time/tzdata" // time zones must work on systems without them

	"github.com/robfig/cron/v3"
)

func manual() Type {
	return Type{
		Type: "manual", Label: "Manual", Kind: "trigger", Outputs: []string{"main"}, Fields: []Field{}, Pure: true,
		Icon:        "M7 4l12 8-12 8z",
		Description: "Starts when you select Run",
	}
}

func schedule() Type {
	return Type{
		Type: "schedule", Label: "Schedule", Kind: "trigger", Outputs: []string{"main"}, Pure: true,
		Icon:        "M12 3a9 9 0 1 0 0 18 9 9 0 0 0 0-18zM12 7v5l3 2",
		Description: "Starts at set times",
		Fields: []Field{
			{Name: "cron", Label: "Times", Type: "text", Default: "0 9 * * 1-5", Required: true,
				Help: "Minute, hour, day of month, month, and weekday. 0 9 * * 1-5 is 9:00 on weekdays, and */15 * * * * is every 15 minutes."},
			{Name: "timezone", Label: "Time zone", Type: "timezone", Required: true},
		},
		Check: func(config map[string]any) (string, string) {
			if _, err := time.LoadLocation(Text(config["timezone"])); err != nil {
				return "timezone", "is not a known time zone"
			}
			if _, err := NextRun(config, time.Now()); err != nil {
				return "cron", err.Error()
			}
			return "", ""
		},
	}
}

// Five fields only, so the shortest interval is one minute.
var cronParser = cron.NewParser(cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow)

// NextRun returns the first time after now that a schedule step should run.
func NextRun(config map[string]any, now time.Time) (time.Time, error) {
	location, err := time.LoadLocation(Text(config["timezone"]))
	if err != nil {
		return time.Time{}, err
	}
	spec := Text(config["cron"])
	if strings.Contains(spec, "=") { // the parser would accept "TZ=..." here
		return time.Time{}, errors.New("must contain only the five time fields")
	}
	times, err := cronParser.Parse(spec)
	if err != nil {
		return time.Time{}, errors.New("must be five fields, such as 0 9 * * 1-5")
	}
	next := times.Next(now.In(location))
	if next.IsZero() {
		return next, errors.New("never happens")
	}
	return next, nil
}
