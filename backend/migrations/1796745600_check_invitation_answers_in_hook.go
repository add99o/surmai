package migrations

import (
	"github.com/pocketbase/pocketbase/core"
	m "github.com/pocketbase/pocketbase/migrations"
)

// Upstream fixed invitation retargeting in v0.6.3 in the update hook, which
// refuses anything but accepting or rejecting an open, current invitation with
// a 400 that names the reason. The stricter update rule this fork added in
// 1796654594 refused the same requests earlier with a 404, so the update rule
// goes back to only checking the recipient, still without regard to case, and
// the hook does the rest.
func init() {
	recipient := `recipientEmail:lower = @request.auth.email:lower`

	m.Register(func(app core.App) error {
		return setInvitationsUpdateRule(app, rule(recipient))
	}, func(app core.App) error {
		return setInvitationsUpdateRule(app, rule(
			recipient,
			`status = "open"`,
			`(expiresOn = "" || expiresOn > @now)`,
			`(@request.body.status = "accepted" || @request.body.status = "rejected")`,
			keepsSameTrip,
			`(@request.body.from:isset = false || @request.body.from = from)`,
			`(@request.body.recipientEmail:isset = false || @request.body.recipientEmail = recipientEmail)`,
			`@request.body.message:isset = false`,
			`@request.body.metadata:isset = false`,
			`@request.body.expiresOn:isset = false`,
		))
	})
}
