package routes

// Trip dates are calendar days, but Surmai stores them as instants: the web app
// saves the first and last moment of each day in the browser's timezone and
// shows them in it. MCP has no browser, so it uses the timezone saved in the
// user's profile. Itinerary items follow a different, wall-clock convention.

import (
	"errors"
	"time"

	"github.com/pocketbase/pocketbase/core"
)

const mcpStoredTime = "2006-01-02 15:04:05.000Z"

func mcpUserLocation(user *core.Record) (*time.Location, error) {
	// LoadLocation accepts "" and "Local", which would silently mean the server's zone.
	if name := user.GetString("timezone"); name != "" && name != "Local" {
		if location, err := time.LoadLocation(name); err == nil {
			return location, nil
		}
	}
	return nil, errors.New("trip dates need a timezone: ask the user to choose one in their Surmai profile settings, save, and try again")
}

// mcpDayBoundary returns the stored form of the first or last moment of a calendar day.
func mcpDayBoundary(day time.Time, location *time.Location, end bool) string {
	year, month, date := day.Date()
	if end {
		date++
	}
	boundary := time.Date(year, month, date, 0, 0, 0, 0, location)
	if end {
		boundary = boundary.Add(-time.Millisecond)
	}
	return boundary.UTC().Format(mcpStoredTime)
}

// mcpTripSummary returns trip fields with its dates as calendar days.
func mcpTripSummary(user, trip *core.Record, fields ...string) map[string]any {
	location, err := mcpUserLocation(user)
	if err != nil {
		location = time.UTC
	}
	out := mcpRecordFields(trip, fields...)
	for key, field := range map[string]string{"start_date": "startDate", "end_date": "endDate"} {
		out[key] = ""
		if value := trip.GetDateTime(field); !value.IsZero() {
			out[key] = value.Time().In(location).Format(time.DateOnly)
		}
	}
	return out
}
