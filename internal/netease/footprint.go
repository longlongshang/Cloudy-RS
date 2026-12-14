package netease

import "time"

// WeekMinutes returns the minutes NetEase's 听歌足迹 counts for each day,
// Sunday first, of the week from start, a Sunday's midnight in Beijing. The
// week now running has a report of its own; a finished one is asked for by
// its Saturday. ok is false when NetEase has no figures for that week: too
// long ago, or not worked out yet.
func WeekMinutes(start time.Time, current bool) (days [7]int, ok bool, err error) {
	path := "/api/content/activity/listen/data/realtime/report"
	data := map[string]any{"type": "week"}
	if !current {
		path = "/api/content/activity/listen/data/report"
		data["endTime"] = start.AddDate(0, 0, 6).UnixMilli()
	}
	var res weekReportAnswer
	if err := eapiPost(path, data, &res); err != nil {
		return days, false, err
	}
	days, ok = res.minutes(start)
	return days, ok, nil
}

// weekReportAnswer is what both of NetEase's week reports answer, of what
// Cloudy reads.
type weekReportAnswer struct {
	Data struct {
		StartTime int64 `json:"startTime"`
		Block     *struct {
			Days []struct {
				Period   string `json:"period"` // "2026-12-06"
				Duration int    `json:"duration"`
			} `json:"durationDetails"`
		} `json:"listenTimeDistributionBlock"`
	} `json:"data"`
}

// minutes is the answer's days of the week from start, if it is of that
// week and has any.
func (r *weekReportAnswer) minutes(start time.Time) (days [7]int, ok bool) {
	if r.Data.Block == nil || r.Data.StartTime != start.UnixMilli() {
		return days, false
	}
	for _, d := range r.Data.Block.Days {
		at, err := time.ParseInLocation("2006-01-02", d.Period, start.Location())
		if err != nil {
			continue
		}
		if i := int(at.Sub(start) / (24 * time.Hour)); i >= 0 && i < 7 {
			days[i] = d.Duration
		}
	}
	return days, true
}
