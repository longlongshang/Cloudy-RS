package netease

import (
	"encoding/json"
	"testing"
	"time"
)

func TestWeekReportMinutes(t *testing.T) {
	beijing := time.FixedZone("Beijing", 8*60*60)
	start := time.Date(2026, 12, 6, 0, 0, 0, 0, beijing)
	var res weekReportAnswer
	if err := json.Unmarshal([]byte(`{"data":{"startTime":1796486400000,"listenTimeDistributionBlock":{"durationDetails":[
		{"period":"2026-12-06","duration":3},{"period":"2026-12-08","duration":62},{"period":"2026-12-20","duration":9}]}}}`), &res); err != nil {
		t.Fatal(err)
	}
	days, ok := res.minutes(start)
	if want := [7]int{3, 0, 62}; !ok || days != want {
		t.Fatalf("minutes = %v %v, want %v", days, ok, want)
	}
	// Another week's report, or one with no figures, says nothing of this one.
	if _, ok := res.minutes(start.AddDate(0, 0, -7)); ok {
		t.Fatal("took another week's report")
	}
	res.Data.Block = nil
	if _, ok := res.minutes(start); ok {
		t.Fatal("took a report without figures")
	}
}
