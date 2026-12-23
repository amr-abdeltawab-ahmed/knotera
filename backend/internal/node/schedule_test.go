package node

import (
	"strings"
	"testing"
	"time"
)

func TestNextRun(t *testing.T) {
	for name, test := range map[string]struct{ cron, timezone, now, want string }{
		"weekdays skip the weekend":    {"0 9 * * 1-5", "UTC", "2026-06-05T09:00:00Z", "2026-06-08T09:00:00Z"},
		"local time, winter":           {"0 9 * * *", "Europe/Berlin", "2026-01-10T00:00:00Z", "2026-01-10T08:00:00Z"},
		"local time, summer":           {"0 9 * * *", "Europe/Berlin", "2026-07-10T00:00:00Z", "2026-07-10T07:00:00Z"},
		"across the spring change":     {"0 9 * * *", "Europe/Berlin", "2026-03-28T08:00:00Z", "2026-03-29T07:00:00Z"},
		"across the autumn change":     {"0 9 * * *", "Europe/Berlin", "2026-10-24T07:00:00Z", "2026-10-25T08:00:00Z"},
		"a time the clocks skip":       {"30 2 * * *", "Europe/Berlin", "2026-03-28T12:00:00Z", "2026-03-30T00:30:00Z"},
		"every 15 minutes in the skip": {"*/15 * * * *", "Europe/Berlin", "2026-03-29T00:50:00Z", "2026-03-29T01:00:00Z"},
		"half-hour offset":             {"0 0 * * *", "Asia/Kolkata", "2026-01-01T00:00:00Z", "2026-01-01T18:30:00Z"},
		"leap day":                     {"0 0 29 2 *", "UTC", "2026-01-01T00:00:00Z", "2028-02-29T00:00:00Z"},
	} {
		now, _ := time.Parse(time.RFC3339, test.now)
		got, err := NextRun(map[string]any{"cron": test.cron, "timezone": test.timezone}, now)
		if err != nil || got.UTC().Format(time.RFC3339) != test.want {
			t.Errorf("%s: got %v (%v), want %s", name, got.UTC(), err, test.want)
		}
	}

	check := schedule().Check
	for cron, field := range map[string]string{
		"0 9 * * *": "", "": "cron", "* * * * * *": "cron", "@every 1s": "cron", "0 0 30 2 *": "cron", "TZ=UTC 0 9 * * *": "cron", "61 * * * *": "cron",
	} {
		if got, message := check(map[string]any{"cron": cron, "timezone": "UTC"}); got != field {
			t.Errorf("%q: got %q %q, want %q", cron, got, message, field)
		}
	}
	if got, _ := check(map[string]any{"cron": "0 9 * * *", "timezone": "Mars/Base"}); got != "timezone" {
		t.Errorf("unknown time zone was accepted")
	}
}

func TestSwitch(t *testing.T) {
	config := map[string]any{"case_1": "paid", "case_2": "42", "case_3": "", "case_4": " spaced "}
	for _, test := range []struct {
		value any
		port  string
	}{{"paid", "case_1"}, {42.0, "case_2"}, {"spaced", "case_4"}, {"", "other"}, {nil, "other"}, {"Paid", "other"}} {
		config["value"] = test.value
		result, err := switchNode().Run(t.Context(), Input{Config: config})
		if err != nil || result.Port != test.port {
			t.Errorf("%v: got %q (%v), want %q", test.value, result.Port, err, test.port)
		}
	}
}

func TestDelay(t *testing.T) {
	for amount, want := range map[any]time.Duration{"5": 5 * time.Minute, 1.5: 90 * time.Second, "0": 0} {
		result, err := delay().Run(t.Context(), Input{Config: map[string]any{"amount": amount, "unit": "minutes"}})
		if got := time.Until(result.WaitUntil); err != nil || got > want || got < want-time.Second {
			t.Errorf("%v: got %s (%v), want %s", amount, got, err, want)
		}
	}
	for _, amount := range []any{"-1", "soon", "NaN", "Inf", "1e300", nil} {
		if _, err := delay().Run(t.Context(), Input{Config: map[string]any{"amount": amount, "unit": "days"}}); !IsPermanent(err) {
			t.Errorf("%v: got %v, want a permanent error", amount, err)
		}
	}
	if _, message := delay().Check(map[string]any{"amount": "{{ trigger.body.wait }}", "unit": "days"}); message != "" {
		t.Errorf("an expression was rejected: %s", message)
	}
	if _, message := delay().Check(map[string]any{"amount": "400", "unit": "days"}); !strings.Contains(message, "365") {
		t.Errorf("a delay that is too long was accepted")
	}
}
