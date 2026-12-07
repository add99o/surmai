package migrations

import (
	"github.com/pocketbase/pocketbase/core"
	m "github.com/pocketbase/pocketbase/migrations"
)

// The recipient of an invitation could update any of its fields, because the
// update rule only looked at the stored recipient. Accepting adds the caller as
// a collaborator on the invitation's trip, so a recipient could point the
// invitation at another trip in the same request and join it. Any signed-in
// user could do this by inviting themselves to their own trip first.
//
// The recipient may now only answer an open, unexpired invitation, and nothing
// else about it can change after it was sent.
func init() {
	recipient := `recipientEmail = @request.auth.email:lower`

	m.Register(func(app core.App) error {
		return setInvitationsUpdateRule(app, rule(
			recipient,
			`status = "open"`,
			`(expiresOn = "" || expiresOn > @now)`,
			`(@request.body.status = "accepted" || @request.body.status = "rejected")`,
			keepsSameTrip,
			`(@request.body.from:isset = false || @request.body.from = from)`,
			`(@request.body.recipientEmail:isset = false || @request.body.recipientEmail = recipientEmail)`,
			// set by the server when the invitation is sent
			`@request.body.message:isset = false`,
			`@request.body.metadata:isset = false`,
			`@request.body.expiresOn:isset = false`,
		))
	}, func(app core.App) error {
		return setInvitationsUpdateRule(app, rule(recipient))
	})
}

func setInvitationsUpdateRule(app core.App, updateRule *string) error {
	invitations, err := app.FindCollectionByNameOrId("invitations")
	if err != nil {
		return err
	}
	invitations.UpdateRule = updateRule
	return app.Save(invitations)
}
