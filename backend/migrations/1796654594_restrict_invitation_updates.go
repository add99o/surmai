package migrations

import (
	"strings"

	"github.com/pocketbase/pocketbase/core"
	m "github.com/pocketbase/pocketbase/migrations"
)

// The recipient of an invitation could update any of its fields, because the
// update rule only looked at the stored recipient. Accepting adds the caller as
// a collaborator on the invitation's trip, so a recipient could point the
// invitation at another trip in the same request and join it. Any signed-in
// user could do this by inviting themselves to their own trip first.
//
// The recipient may now only answer an open, unexpired invitation, and the
// trip, sender and recipient can no longer change after it was created.
const (
	invitationRecipient = `recipientEmail = @request.auth.email:lower`
	invitationIsOpen    = `status = "open" && (expiresOn = "" || expiresOn > @now)`
	invitationAnswer    = `(@request.body.status = "accepted" || @request.body.status = "rejected")`
)

func init() {
	m.Register(func(app core.App) error {
		return setInvitationUpdateRule(app, rule(
			invitationRecipient,
			invitationIsOpen,
			invitationAnswer,
			unchanged("trip"),
			unchanged("from"),
			unchanged("recipientEmail"),
			// set by the server when the invitation is sent
			`@request.body.message:isset = false`,
			`@request.body.metadata:isset = false`,
			`@request.body.expiresOn:isset = false`,
		))
	}, func(app core.App) error {
		return setInvitationUpdateRule(app, rule(invitationRecipient))
	})
}

// unchanged allows a field to be sent in an update only with its stored value.
func unchanged(field string) string {
	return strings.ReplaceAll(`(@request.body.FIELD:isset = false || @request.body.FIELD = FIELD)`, "FIELD", field)
}

func setInvitationUpdateRule(app core.App, updateRule *string) error {
	invitations, err := app.FindCollectionByNameOrId("invitations")
	if err != nil {
		return err
	}
	invitations.UpdateRule = updateRule
	return app.Save(invitations)
}
