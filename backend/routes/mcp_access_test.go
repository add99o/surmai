package routes_test

import (
	"backend/routes"
	"backend/testutil"
	"testing"

	"github.com/pocketbase/pocketbase/core"
)

func TestMCPCanCreate(t *testing.T) {
	app := testutil.NewApp(t)
	activities, err := app.FindCollectionByNameOrId("activities")
	if err != nil {
		t.Fatal(err)
	}
	rule := "(trip.ownerId = @request.auth.id || trip.collaborators.id ?= @request.auth.id) && @request.body.name = 'Allowed'"
	activities.CreateRule = &rule
	if err := app.Save(activities); err != nil {
		t.Fatal(err)
	}
	owner := testutil.CreateUser(t, app, "owner@example.test")
	collaborator := testutil.CreateUser(t, app, "collaborator@example.test")
	other := testutil.CreateUser(t, app, "other@example.test")
	trip := testutil.CreateTrip(t, app, owner, map[string]any{"collaborators": []string{collaborator.Id}})
	activity := core.NewRecord(activities)
	activity.Set("trip", trip.Id)
	activity.Set("name", "Allowed")
	if !routes.MCPCanCreate(app, owner, activity) {
		t.Error("owner should be allowed")
	}
	if !routes.MCPCanCreate(app, collaborator, activity) {
		t.Error("collaborator should be allowed")
	}
	if routes.MCPCanCreate(app, other, activity) {
		t.Error("unrelated user should be denied")
	}
	activity.Set("name", "Denied")
	if routes.MCPCanCreate(app, owner, activity) {
		t.Error("request body rule should be enforced")
	}
	if count, err := app.CountRecords("activities"); err != nil || count != 0 {
		t.Errorf("checker must not save records: count=%d err=%v", count, err)
	}
}
