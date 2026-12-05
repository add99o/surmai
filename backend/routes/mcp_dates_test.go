package routes

import (
	"testing"
	"time"

	"github.com/pocketbase/pocketbase/core"
)

func mcpDateTestUser(timezone string) *core.Record {
	users := core.NewBaseCollection("users")
	users.Fields.Add(&core.TextField{Name: "timezone"})
	user := core.NewRecord(users)
	user.Set("timezone", timezone)
	return user
}

func TestMCPTripDatesFollowProfileTimezone(t *testing.T) {
	trips := core.NewBaseCollection("trips")
	trips.Fields.Add(&core.TextField{Name: "name"}, &core.DateField{Name: "startDate"}, &core.DateField{Name: "endDate"})
	for _, tc := range []struct{ timezone, start, end, storedStart, storedEnd string }{
		{"America/Los_Angeles", "2027-01-01", "2027-01-03", "2027-01-01 08:00:00.000Z", "2027-01-04 07:59:59.999Z"},
		// the clocks change during this day
		{"America/Los_Angeles", "2027-03-14", "2027-03-14", "2027-03-14 08:00:00.000Z", "2027-03-15 06:59:59.999Z"},
		{"Asia/Tokyo", "2027-01-01", "2027-01-01", "2026-12-31 15:00:00.000Z", "2027-01-01 14:59:59.999Z"},
		{"UTC", "2027-12-31", "2027-12-31", "2027-12-31 00:00:00.000Z", "2027-12-31 23:59:59.999Z"},
	} {
		user, trip := mcpDateTestUser(tc.timezone), core.NewRecord(trips)
		name := "Trip"
		if err := mcpSetTripFields(trip, user, mcpTripFields{Name: &name, StartDate: &tc.start, EndDate: &tc.end}); err != nil {
			t.Fatal(tc.timezone, err)
		}
		if got, want := trip.GetString("startDate"), tc.storedStart; got != want {
			t.Errorf("%s start stored as %s, want %s", tc.timezone, got, want)
		}
		if got, want := trip.GetString("endDate"), tc.storedEnd; got != want {
			t.Errorf("%s end stored as %s, want %s", tc.timezone, got, want)
		}
		summary := mcpTripSummary(user, trip, "name")
		if summary["start_date"] != tc.start || summary["end_date"] != tc.end {
			t.Errorf("%s read back %v to %v, want %s to %s", tc.timezone, summary["start_date"], summary["end_date"], tc.start, tc.end)
		}
		if _, raw := summary["startDate"]; raw {
			t.Error("stored instants must not be returned as trip dates")
		}
	}
}

func TestMCPTripDatesNeedProfileTimezone(t *testing.T) {
	trips := core.NewBaseCollection("trips")
	trips.Fields.Add(&core.TextField{Name: "name"}, &core.DateField{Name: "startDate"}, &core.DateField{Name: "endDate"})
	for _, timezone := range []string{"", "Local", "Invalid/Zone"} {
		user, trip := mcpDateTestUser(timezone), core.NewRecord(trips)
		name, day := "Trip", "2027-01-01"
		if err := mcpSetTripFields(trip, user, mcpTripFields{Name: &name, StartDate: &day, EndDate: &day}); err == nil {
			t.Errorf("wrote dates with timezone %q", timezone)
		}
		// Edits that leave the dates alone, and reads, still work.
		trip.Set("name", name)
		trip.Set("startDate", time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC))
		trip.Set("endDate", time.Date(2027, 1, 2, 23, 0, 0, 0, time.UTC))
		renamed := "Renamed"
		if err := mcpSetTripFields(trip, user, mcpTripFields{Name: &renamed}); err != nil {
			t.Errorf("rename with timezone %q: %v", timezone, err)
		}
		if summary := mcpTripSummary(user, trip); summary["start_date"] != "2027-01-01" || summary["end_date"] != "2027-01-02" {
			t.Errorf("read with timezone %q: %v", timezone, summary)
		}
	}
}
