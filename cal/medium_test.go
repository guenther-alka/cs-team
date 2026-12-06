package cal

import (
	"testing"
	"time"

	"github.com/emersion/go-ical"
)

// ruleSet: Regeln feiner als taeglich werden nicht expandiert (CPU-Schutz fuer alte/importierte Daten).
func TestRuleSetFineFreq(t *testing.T) {
	start := time.Date(2026, 1, 1, 8, 0, 0, 0, time.UTC)
	for rule, want := range map[string]bool{"FREQ=SECONDLY": false, "FREQ=MINUTELY;INTERVAL=1": false, "FREQ=HOURLY": false, "FREQ=DAILY;COUNT=3": true, "FREQ=WEEKLY": true} {
		ev := ical.NewEvent()
		ev.Props.Set(&ical.Prop{Name: ical.PropRecurrenceRule, Value: rule, Params: ical.Params{}}) // SetText wuerde ";" maskieren
		if got := ruleSet(ev, start) != nil; got != want {
			t.Errorf("%s: %v", rule, got)
		}
	}
}
