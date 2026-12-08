package hooks_test

import (
	"backend/testutil"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/pocketbase/dbx"
	"github.com/pocketbase/pocketbase/core"
	"github.com/pocketbase/pocketbase/tests"
)

// inviteBody is what the UI sends: only the recipient, message and trip. The
// sender, status, expiry and metadata are filled in by the hook.
func inviteBody(email, tripId string) string {
	return fmt.Sprintf(`{"recipientEmail":%q,"message":"Join my trip","trip":%q}`, email, tripId)
}

func invitationFor(t testing.TB, app *tests.TestApp, email string) *core.Record {
	t.Helper()

	record, err := app.FindFirstRecordByData("invitations", "recipientEmail", email)
	if err != nil {
		t.Fatalf("no invitation for %s: %v", email, err)
	}
	return record
}

func TestCreateTripCollaborationInvitation(t *testing.T) {
	app := testutil.NewApp(t)
	owner := testutil.CreateUser(t, app, "owner@example.com")
	invitee := testutil.CreateUser(t, app, "invitee@example.com")
	trip := testutil.CreateTrip(t, app, owner, map[string]any{"name": "Paris in June"})

	client := testutil.NewClient(t, app)
	recorder := client.Request(http.MethodPost, "/api/collections/invitations/records",
		inviteBody("invitee@example.com", trip.Id), owner)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", recorder.Code, testutil.Body(t, recorder))
	}

	invitation := invitationFor(t, app, "invitee@example.com")
	if got := invitation.GetString("from"); got != owner.Id {
		t.Errorf("from = %q, want the sender %q", got, owner.Id)
	}
	if got := invitation.GetString("status"); got != "open" {
		t.Errorf("status = %q, want open", got)
	}
	if invitation.GetDateTime("expiresOn").IsZero() {
		t.Error("expiresOn was not set")
	}
	// the cleanup job compares this against a types.DateTime, so it has to be
	// stored in the canonical format rather than Go's default time layout
	if raw := invitation.GetString("expiresOn"); !strings.HasSuffix(raw, "Z") || strings.Contains(raw, "+") {
		t.Errorf("expiresOn = %q, want the canonical stored format", raw)
	}

	// the metadata lets the recipient see what they were invited to without
	// being able to read the trip yet
	var metadata struct {
		Trip struct {
			Name      string `json:"name"`
			StartDate string `json:"startDate"`
		} `json:"trip"`
		Sender struct {
			Name string `json:"name"`
		} `json:"sender"`
	}
	if err := invitation.UnmarshalJSONField("metadata", &metadata); err != nil {
		t.Fatal(err)
	}
	if metadata.Trip.Name != "Paris in June" {
		t.Errorf("metadata trip name = %q, want Paris in June", metadata.Trip.Name)
	}
	if metadata.Trip.StartDate == "" {
		t.Error("metadata does not carry the trip dates")
	}
	if metadata.Sender.Name != owner.GetString("name") {
		t.Errorf("metadata sender = %q, want %q", metadata.Sender.Name, owner.GetString("name"))
	}

	if len(app.TestMailer.Messages()) != 1 {
		t.Fatalf("sent %d emails, want 1", len(app.TestMailer.Messages()))
	}
	sent := app.TestMailer.LastMessage()
	if len(sent.To) != 1 || sent.To[0].Address != invitee.Email() {
		t.Errorf("email went to %v, want the invitee", sent.To)
	}
}

func TestCreateTripCollaborationInvitationRequiresEditAccess(t *testing.T) {
	app := testutil.NewApp(t)
	owner := testutil.CreateUser(t, app, "owner@example.com")
	stranger := testutil.CreateUser(t, app, "stranger@example.com")
	trip := testutil.CreateTrip(t, app, owner, nil)

	client := testutil.NewClient(t, app)

	for name, actor := range map[string]*core.Record{"a stranger": stranger, "anonymous": nil} {
		t.Run(name, func(t *testing.T) {
			recorder := client.Request(http.MethodPost, "/api/collections/invitations/records",
				inviteBody("invitee@example.com", trip.Id), actor)

			if recorder.Code == http.StatusOK {
				t.Errorf("status = %d, want the request to be refused", recorder.Code)
			}
			count, _ := app.CountRecords("invitations")
			if count != 0 {
				t.Errorf("stored %d invitations, want none", count)
			}
			if len(app.TestMailer.Messages()) != 0 {
				t.Errorf("sent %d emails, want none", len(app.TestMailer.Messages()))
			}
		})
	}
}

// Inviting the same person twice must not pile up invitations or emails.
func TestCreateTripCollaborationInvitationIgnoresDuplicates(t *testing.T) {
	app := testutil.NewApp(t)
	owner := testutil.CreateUser(t, app, "owner@example.com")
	testutil.CreateUser(t, app, "invitee@example.com")
	trip := testutil.CreateTrip(t, app, owner, nil)

	client := testutil.NewClient(t, app)
	body := inviteBody("invitee@example.com", trip.Id)

	for i := 0; i < 2; i++ {
		if recorder := client.Request(http.MethodPost, "/api/collections/invitations/records", body, owner); recorder.Code != http.StatusOK {
			t.Fatalf("invitation %d returned %d: %s", i+1, recorder.Code, testutil.Body(t, recorder))
		}
	}

	count, _ := app.CountRecords("invitations")
	if count != 1 {
		t.Errorf("stored %d invitations, want 1", count)
	}
	if got := len(app.TestMailer.Messages()); got != 1 {
		t.Errorf("sent %d emails, want 1", got)
	}
}

func TestAcceptingAnInvitationAddsTheCollaborator(t *testing.T) {
	app := testutil.NewApp(t)
	owner := testutil.CreateUser(t, app, "owner@example.com")
	invitee := testutil.CreateUser(t, app, "invitee@example.com")
	trip := testutil.CreateTrip(t, app, owner, nil)

	client := testutil.NewClient(t, app)
	if recorder := client.Request(http.MethodPost, "/api/collections/invitations/records",
		inviteBody("invitee@example.com", trip.Id), owner); recorder.Code != http.StatusOK {
		t.Fatalf("could not create the invitation: %s", testutil.Body(t, recorder))
	}
	invitation := invitationFor(t, app, "invitee@example.com")

	recorder := client.Request(http.MethodPatch, "/api/collections/invitations/records/"+invitation.Id,
		`{"status":"accepted"}`, invitee)
	if recorder.Code != http.StatusOK {
		t.Fatalf("accepting returned %d: %s", recorder.Code, testutil.Body(t, recorder))
	}

	reloaded, err := app.FindRecordById("trips", trip.Id)
	if err != nil {
		t.Fatal(err)
	}
	collaborators := reloaded.GetStringSlice("collaborators")
	if len(collaborators) != 1 || collaborators[0] != invitee.Id {
		t.Errorf("collaborators = %v, want [%s]", collaborators, invitee.Id)
	}
}

func TestRejectingAnInvitationLeavesTheTripAlone(t *testing.T) {
	app := testutil.NewApp(t)
	owner := testutil.CreateUser(t, app, "owner@example.com")
	invitee := testutil.CreateUser(t, app, "invitee@example.com")
	trip := testutil.CreateTrip(t, app, owner, nil)

	client := testutil.NewClient(t, app)
	client.Request(http.MethodPost, "/api/collections/invitations/records", inviteBody("invitee@example.com", trip.Id), owner)
	invitation := invitationFor(t, app, "invitee@example.com")

	recorder := client.Request(http.MethodPatch, "/api/collections/invitations/records/"+invitation.Id,
		`{"status":"rejected"}`, invitee)
	if recorder.Code != http.StatusOK {
		t.Fatalf("rejecting returned %d: %s", recorder.Code, testutil.Body(t, recorder))
	}

	reloaded, _ := app.FindRecordById("trips", trip.Id)
	if collaborators := reloaded.GetStringSlice("collaborators"); len(collaborators) != 0 {
		t.Errorf("collaborators = %v, want none", collaborators)
	}
}

// Only the person an invitation was sent to may act on it.
func TestOnlyTheRecipientCanAnswerAnInvitation(t *testing.T) {
	app := testutil.NewApp(t)
	owner := testutil.CreateUser(t, app, "owner@example.com")
	testutil.CreateUser(t, app, "invitee@example.com")
	stranger := testutil.CreateUser(t, app, "stranger@example.com")
	trip := testutil.CreateTrip(t, app, owner, nil)

	client := testutil.NewClient(t, app)
	client.Request(http.MethodPost, "/api/collections/invitations/records", inviteBody("invitee@example.com", trip.Id), owner)
	invitation := invitationFor(t, app, "invitee@example.com")

	for name, actor := range map[string]*core.Record{"the sender": owner, "a stranger": stranger, "anonymous": nil} {
		t.Run(name, func(t *testing.T) {
			recorder := client.Request(http.MethodPatch, "/api/collections/invitations/records/"+invitation.Id,
				`{"status":"accepted"}`, actor)
			if recorder.Code == http.StatusOK {
				t.Errorf("status = %d, want the request to be refused", recorder.Code)
			}

			reloaded, _ := app.FindRecordById("trips", trip.Id)
			if collaborators := reloaded.GetStringSlice("collaborators"); len(collaborators) != 0 {
				t.Errorf("collaborators = %v, want none", collaborators)
			}
		})
	}
}

// invite sends an invitation from the owner and returns the stored record.
func invite(t testing.TB, app *tests.TestApp, owner *core.Record, email, tripId string) *core.Record {
	t.Helper()

	recorder := testutil.NewClient(t, app).Request(http.MethodPost, "/api/collections/invitations/records",
		inviteBody(email, tripId), owner)
	if recorder.Code != http.StatusOK {
		t.Fatalf("could not create the invitation: %s", testutil.Body(t, recorder))
	}
	return invitationFor(t, app, email)
}

func answer(t testing.TB, app *tests.TestApp, invitation, actor *core.Record, body string) int {
	t.Helper()

	return testutil.NewClient(t, app).Request(http.MethodPatch,
		"/api/collections/invitations/records/"+invitation.Id, body, actor).Code
}

func collaboratorsOf(t testing.TB, app *tests.TestApp, trip *core.Record) []string {
	t.Helper()

	reloaded, err := app.FindRecordById("trips", trip.Id)
	if err != nil {
		t.Fatal(err)
	}
	return reloaded.GetStringSlice("collaborators")
}

// GHSA-rjmm-488v-g6fj: anybody can invite themselves to a trip of their own, so
// an invitation that can be pointed elsewhere gives access to any trip.
func TestAnInvitationCannotBeMovedToAnotherTrip(t *testing.T) {
	app := testutil.NewApp(t)
	victim := testutil.CreateUser(t, app, "victim@example.com")
	attacker := testutil.CreateUser(t, app, "attacker@example.com")
	private := testutil.CreateTrip(t, app, victim, nil)
	own := testutil.CreateTrip(t, app, attacker, nil)
	invitation := invite(t, app, attacker, "attacker@example.com", own.Id)

	assertUntouched := func(t *testing.T) {
		t.Helper()
		if got := collaboratorsOf(t, app, private); len(got) != 0 {
			t.Errorf("collaborators of the private trip = %v, want none", got)
		}
		if got := invitationFor(t, app, "attacker@example.com").GetString("trip"); got != own.Id {
			t.Errorf("invitation trip = %q, want %q", got, own.Id)
		}
	}

	for name, body := range map[string]string{
		"while accepting":  fmt.Sprintf(`{"status":"accepted","trip":%q}`, private.Id),
		"before accepting": fmt.Sprintf(`{"trip":%q}`, private.Id),
	} {
		t.Run(name, func(t *testing.T) {
			if code := answer(t, app, invitation, attacker, body); code != http.StatusBadRequest {
				t.Errorf("status = %d, want 400", code)
			}
			assertUntouched(t)
		})
	}

	t.Run("in a batch request", func(t *testing.T) {
		body := fmt.Sprintf(`{"requests":[{"method":"PATCH","url":"/api/collections/invitations/records/%s",`+
			`"body":{"status":"accepted","trip":%q}}]}`, invitation.Id, private.Id)
		recorder := testutil.NewClient(t, app).Request(http.MethodPost, "/api/batch", body, attacker)
		if recorder.Code != http.StatusBadRequest {
			t.Errorf("status = %d, want 400", recorder.Code)
		}
		assertUntouched(t)
	})
}

func TestOnlyTheStatusOfAnInvitationCanBeChanged(t *testing.T) {
	app := testutil.NewApp(t)
	owner := testutil.CreateUser(t, app, "owner@example.com")
	invitee := testutil.CreateUser(t, app, "invitee@example.com")
	trip := testutil.CreateTrip(t, app, owner, nil)
	invitation := invite(t, app, owner, "invitee@example.com", trip.Id)

	for name, body := range map[string]string{
		"recipient": `{"status":"accepted","recipientEmail":"other@example.com"}`,
		"sender":    fmt.Sprintf(`{"status":"accepted","from":%q}`, invitee.Id),
		"expiry":    `{"status":"accepted","expiresOn":"2999-01-01 00:00:00.000Z"}`,
		"metadata":  `{"status":"accepted","metadata":{"trip":{"name":"x"}}}`,
		"message":   `{"status":"accepted","message":"x"}`,
	} {
		t.Run(name, func(t *testing.T) {
			if code := answer(t, app, invitation, invitee, body); code != http.StatusBadRequest {
				t.Errorf("status = %d, want 400", code)
			}
			if got := collaboratorsOf(t, app, trip); len(got) != 0 {
				t.Errorf("collaborators = %v, want none", got)
			}
		})
	}
}

func TestARemovedCollaboratorCannotAcceptTheSameInvitationAgain(t *testing.T) {
	app := testutil.NewApp(t)
	owner := testutil.CreateUser(t, app, "owner@example.com")
	invitee := testutil.CreateUser(t, app, "invitee@example.com")
	trip := testutil.CreateTrip(t, app, owner, nil)
	invitation := invite(t, app, owner, "invitee@example.com", trip.Id)

	if code := answer(t, app, invitation, invitee, `{"status":"accepted"}`); code != http.StatusOK {
		t.Fatalf("accepting returned %d", code)
	}
	reloaded, err := app.FindRecordById("trips", trip.Id)
	if err != nil {
		t.Fatal(err)
	}
	reloaded.Set("collaborators", []string{})
	if err := app.Save(reloaded); err != nil {
		t.Fatal(err)
	}

	if code := answer(t, app, invitation, invitee, `{"status":"accepted"}`); code != http.StatusBadRequest {
		t.Errorf("status = %d, want 400", code)
	}
	if got := collaboratorsOf(t, app, trip); len(got) != 0 {
		t.Errorf("collaborators = %v, want none", got)
	}
}

func TestOnlyAnOpenAndCurrentInvitationCanBeAnswered(t *testing.T) {
	for name, fields := range map[string]map[string]any{
		"rejected":       {"status": "rejected"},
		"marked expired": {"status": "expired"},
		// the cleanup job only runs hourly
		"past its expiry": {"expiresOn": testutil.Ago(time.Minute)},
	} {
		t.Run(name, func(t *testing.T) {
			app := testutil.NewApp(t)
			owner := testutil.CreateUser(t, app, "owner@example.com")
			invitee := testutil.CreateUser(t, app, "invitee@example.com")
			trip := testutil.CreateTrip(t, app, owner, nil)
			invitation := invite(t, app, owner, "invitee@example.com", trip.Id)
			for field, value := range fields {
				invitation.Set(field, value)
			}
			if err := app.Save(invitation); err != nil {
				t.Fatal(err)
			}

			if code := answer(t, app, invitation, invitee, `{"status":"accepted"}`); code != http.StatusBadRequest {
				t.Errorf("status = %d, want 400", code)
			}
			if got := collaboratorsOf(t, app, trip); len(got) != 0 {
				t.Errorf("collaborators = %v, want none", got)
			}
		})
	}
}

// invitationScenario has an owner invite the invitee to the owner's trip, next
// to a victim's trip the invitee has no access to.
type invitationScenario struct {
	app        *tests.TestApp
	client     *testutil.Client
	owner      *core.Record
	invitee    *core.Record
	victim     *core.Record
	trip       *core.Record
	victimTrip *core.Record
	invitation *core.Record
}

func newInvitationScenario(t *testing.T) *invitationScenario {
	t.Helper()

	s := &invitationScenario{app: testutil.NewApp(t)}
	s.owner = testutil.CreateUser(t, s.app, "owner@example.com")
	s.invitee = testutil.CreateUser(t, s.app, "invitee@example.com")
	s.victim = testutil.CreateUser(t, s.app, "victim@example.com")
	s.trip = testutil.CreateTrip(t, s.app, s.owner, nil)
	s.victimTrip = testutil.CreateTrip(t, s.app, s.victim, map[string]any{"name": "Victim's trip"})

	s.client = testutil.NewClient(t, s.app)
	if recorder := s.client.Request(http.MethodPost, "/api/collections/invitations/records",
		inviteBody("invitee@example.com", s.trip.Id), s.owner); recorder.Code != http.StatusOK {
		t.Fatalf("could not create the invitation: %s", testutil.Body(t, recorder))
	}
	s.invitation = invitationFor(t, s.app, "invitee@example.com")
	return s
}

func (s *invitationScenario) answer(body string) *httptest.ResponseRecorder {
	return s.client.Request(http.MethodPatch, "/api/collections/invitations/records/"+s.invitation.Id, body, s.invitee)
}

func (s *invitationScenario) collaborators(t *testing.T, trip *core.Record) []string {
	t.Helper()

	reloaded, err := s.app.FindRecordById("trips", trip.Id)
	if err != nil {
		t.Fatal(err)
	}
	return reloaded.GetStringSlice("collaborators")
}

// A recipient may only answer an invitation. Changing which trip, sender or
// recipient it is for would let them join any trip whose id they know.
func TestRecipientCannotChangeWhatAnInvitationIsFor(t *testing.T) {
	cases := map[string]func(s *invitationScenario) string{
		"the trip": func(s *invitationScenario) string {
			return fmt.Sprintf(`{"status":"accepted","trip":%q}`, s.victimTrip.Id)
		},
		"the trip with a modifier": func(s *invitationScenario) string {
			return fmt.Sprintf(`{"status":"accepted","trip+":%q}`, s.victimTrip.Id)
		},
		"the trip and sender": func(s *invitationScenario) string {
			return fmt.Sprintf(`{"status":"accepted","trip":%q,"from":%q}`, s.victimTrip.Id, s.victim.Id)
		},
		"the sender": func(s *invitationScenario) string {
			return fmt.Sprintf(`{"status":"accepted","from":%q}`, s.victim.Id)
		},
		"the recipient": func(s *invitationScenario) string {
			return `{"status":"accepted","recipientEmail":"victim@example.com"}`
		},
		"the expiry": func(s *invitationScenario) string {
			return fmt.Sprintf(`{"status":"accepted","expiresOn":%q}`, testutil.Ahead(365*24*time.Hour))
		},
		"the status to something other than an answer": func(s *invitationScenario) string {
			return `{"status":"expired"}`
		},
		"nothing but the message": func(s *invitationScenario) string {
			return `{"message":"edited"}`
		},
	}

	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			s := newInvitationScenario(t)

			if recorder := s.answer(body(s)); recorder.Code == http.StatusOK {
				t.Errorf("status = %d, want the update to be refused", recorder.Code)
			}

			if got := s.collaborators(t, s.victimTrip); len(got) != 0 {
				t.Errorf("victim's trip collaborators = %v, want none", got)
			}
			if got := s.collaborators(t, s.trip); len(got) != 0 {
				t.Errorf("trip collaborators = %v, want none", got)
			}

			stored, err := s.app.FindRecordById("invitations", s.invitation.Id)
			if err != nil {
				t.Fatal(err)
			}
			for _, field := range []string{"trip", "from", "recipientEmail", "status", "expiresOn", "message"} {
				if got, want := stored.GetString(field), s.invitation.GetString(field); got != want {
					t.Errorf("%s = %q, want it unchanged as %q", field, got, want)
				}
			}
		})
	}
}

// Sending the unchanged values along with the answer, as a client that saves
// the whole record would, is still allowed.
func TestAcceptingAnInvitationWithItsUnchangedFields(t *testing.T) {
	s := newInvitationScenario(t)

	body := fmt.Sprintf(`{"status":"accepted","trip":%q,"from":%q,"recipientEmail":"invitee@example.com"}`, s.trip.Id, s.owner.Id)
	if recorder := s.answer(body); recorder.Code != http.StatusOK {
		t.Fatalf("accepting returned %d: %s", recorder.Code, testutil.Body(t, recorder))
	}

	if got := s.collaborators(t, s.trip); len(got) != 1 || got[0] != s.invitee.Id {
		t.Errorf("collaborators = %v, want [%s]", got, s.invitee.Id)
	}
}

// Without an invitation from someone who can edit the trip, a user must not be
// able to make one up: inviting themselves to their own trip and then pointing
// the invitation elsewhere.
func TestCannotRetargetASelfInvitation(t *testing.T) {
	s := newInvitationScenario(t)
	ownTrip := testutil.CreateTrip(t, s.app, s.invitee, map[string]any{"name": "Own trip"})

	if recorder := s.client.Request(http.MethodPost, "/api/collections/invitations/records",
		inviteBody("invitee@example.com", ownTrip.Id), s.invitee); recorder.Code != http.StatusOK {
		t.Fatalf("could not create the invitation: %s", testutil.Body(t, recorder))
	}
	self, err := s.app.FindFirstRecordByFilter("invitations", "trip = {:trip}", dbx.Params{"trip": ownTrip.Id})
	if err != nil {
		t.Fatal(err)
	}

	recorder := s.client.Request(http.MethodPatch, "/api/collections/invitations/records/"+self.Id,
		fmt.Sprintf(`{"status":"accepted","trip":%q}`, s.victimTrip.Id), s.invitee)
	if recorder.Code == http.StatusOK {
		t.Errorf("status = %d, want the update to be refused", recorder.Code)
	}
	if got := s.collaborators(t, s.victimTrip); len(got) != 0 {
		t.Errorf("victim's trip collaborators = %v, want none", got)
	}
}

// Once answered or expired, an invitation cannot be answered again.
func TestOnlyOpenInvitationsCanBeAnswered(t *testing.T) {
	for _, status := range []string{"rejected", "expired"} {
		t.Run(status, func(t *testing.T) {
			s := newInvitationScenario(t)
			s.invitation.Set("status", status)
			if err := s.app.Save(s.invitation); err != nil {
				t.Fatal(err)
			}

			if recorder := s.answer(`{"status":"accepted"}`); recorder.Code == http.StatusOK {
				t.Errorf("status = %d, want the update to be refused", recorder.Code)
			}
			if got := s.collaborators(t, s.trip); len(got) != 0 {
				t.Errorf("collaborators = %v, want none", got)
			}
		})
	}

	t.Run("past its expiry", func(t *testing.T) {
		s := newInvitationScenario(t)
		s.invitation.Set("expiresOn", testutil.Ago(time.Hour))
		if err := s.app.Save(s.invitation); err != nil {
			t.Fatal(err)
		}

		if recorder := s.answer(`{"status":"accepted"}`); recorder.Code == http.StatusOK {
			t.Errorf("status = %d, want the update to be refused", recorder.Code)
		}
		if got := s.collaborators(t, s.trip); len(got) != 0 {
			t.Errorf("collaborators = %v, want none", got)
		}
	})
}

// Email addresses are matched without regard to case, the way the API rules
// already compared them, so a user whose account email has capitals can still
// see and answer their invitations.
func TestInvitationRecipientEmailIgnoresCase(t *testing.T) {
	const stored = "Mixed.Case@Example.com"

	answers := map[string]struct {
		body          string
		collaborators int
	}{
		"accept": {`{"status":"accepted"}`, 1},
		"reject": {`{"status":"rejected"}`, 0},
	}

	// how the invitation's recipient was written when it was sent
	invitations := map[string]func(t *testing.T, s *invitationScenario) *core.Record{
		"sent in lower case, as the UI does": func(t *testing.T, s *invitationScenario) *core.Record {
			return sendInvitation(t, s, "mixed.case@example.com")
		},
		"sent with other capitals through the API": func(t *testing.T, s *invitationScenario) *core.Record {
			invitation := sendInvitation(t, s, "MIXED.case@EXAMPLE.COM")
			if got := invitation.GetString("recipientEmail"); got != "mixed.case@example.com" {
				t.Errorf("stored recipientEmail = %q, want it in lower case", got)
			}
			return invitation
		},
		"stored with capitals before they were normalised": func(t *testing.T, s *invitationScenario) *core.Record {
			return testutil.CreateRecord(t, s.app, "invitations", map[string]any{
				"from":           s.owner.Id,
				"recipientEmail": "MIXED.CASE@example.com",
				"trip":           s.trip.Id,
				"status":         "open",
			})
		},
	}

	for sentName, send := range invitations {
		for answerName, answer := range answers {
			t.Run(sentName+"/"+answerName, func(t *testing.T) {
				s := newInvitationScenario(t)
				recipient := testutil.CreateUser(t, s.app, stored)
				if got := recipient.Email(); got != stored {
					t.Fatalf("account email stored as %q, want %q", got, stored)
				}
				other := testutil.CreateUser(t, s.app, "other@example.com")
				invitation := send(t, s)
				url := "/api/collections/invitations/records/" + invitation.Id

				// someone else can neither see nor answer it
				if recorder := s.client.Request(http.MethodGet, url, "", other); recorder.Code != http.StatusNotFound {
					t.Errorf("another user viewing got %d, want 404", recorder.Code)
				}
				if recorder := s.client.Request(http.MethodPatch, url, `{"status":"accepted"}`, other); recorder.Code == http.StatusOK {
					t.Errorf("another user answering got %d, want it refused", recorder.Code)
				}

				list := s.client.Request(http.MethodGet, "/api/collections/invitations/records?filter="+
					"(id='"+invitation.Id+"')", "", recipient)
				if body := testutil.Body(t, list); !strings.Contains(body, `"totalItems":1`) {
					t.Errorf("recipient's list = %s, want the invitation", body)
				}

				recorder := s.client.Request(http.MethodPatch, url, answer.body, recipient)
				if recorder.Code != http.StatusOK {
					t.Fatalf("answering returned %d: %s", recorder.Code, testutil.Body(t, recorder))
				}

				got := s.collaborators(t, s.trip)
				if len(got) != answer.collaborators || (answer.collaborators == 1 && got[0] != recipient.Id) {
					t.Errorf("collaborators = %v, want %d (the recipient %s)", got, answer.collaborators, recipient.Id)
				}
			})
		}
	}
}

// sendInvitation has the scenario's owner invite email to their trip through the API.
func sendInvitation(t *testing.T, s *invitationScenario, email string) *core.Record {
	t.Helper()

	if recorder := s.client.Request(http.MethodPost, "/api/collections/invitations/records",
		inviteBody(email, s.trip.Id), s.owner); recorder.Code != http.StatusOK {
		t.Fatalf("could not create the invitation: %s", testutil.Body(t, recorder))
	}
	// compare as SQLite does, which only lowercases A to Z
	invitations, err := s.app.FindAllRecords("invitations",
		dbx.NewExp("trip = {:trip} and lower(recipientEmail) = lower({:email})",
			dbx.Params{"trip": s.trip.Id, "email": strings.TrimSpace(email)}))
	if err != nil || len(invitations) != 1 {
		t.Fatalf("found %d invitations for %q: %v", len(invitations), email, err)
	}
	return invitations[0]
}

// An open invitation stored with capitals still counts as a duplicate, and an
// address with capitals outside A to Z is still visible to its recipient.
func TestInvitationRecipientEmailCaseEdgeCases(t *testing.T) {
	t.Run("duplicate of an invitation stored with capitals", func(t *testing.T) {
		s := newInvitationScenario(t)
		testutil.CreateRecord(t, s.app, "invitations", map[string]any{
			"from":           s.owner.Id,
			"recipientEmail": "Someone@Example.com",
			"trip":           s.trip.Id,
			"status":         "open",
		})
		sendInvitation(t, s, "someone@example.com")

		count, err := s.app.CountRecords("invitations", dbx.NewExp("trip = {:trip}", dbx.Params{"trip": s.trip.Id}))
		if err != nil {
			t.Fatal(err)
		}
		// the scenario's own invitation to the invitee, plus the one above
		if count != 2 {
			t.Errorf("stored %d invitations for the trip, want 2", count)
		}
	})

	t.Run("non-ASCII capitals", func(t *testing.T) {
		s := newInvitationScenario(t)
		recipient := testutil.CreateUser(t, s.app, "Élodie@example.com")
		invitation := sendInvitation(t, s, " Élodie@Example.com ")

		recorder := s.client.Request(http.MethodPatch, "/api/collections/invitations/records/"+invitation.Id,
			`{"status":"accepted"}`, recipient)
		if recorder.Code != http.StatusOK {
			t.Fatalf("accepting returned %d: %s", recorder.Code, testutil.Body(t, recorder))
		}
		if got := s.collaborators(t, s.trip); len(got) != 1 || got[0] != recipient.Id {
			t.Errorf("collaborators = %v, want [%s]", got, recipient.Id)
		}
	})
}
