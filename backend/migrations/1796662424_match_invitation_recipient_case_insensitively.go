package migrations

import (
	"strings"

	"github.com/pocketbase/pocketbase/core"
	m "github.com/pocketbase/pocketbase/migrations"
	"github.com/pocketbase/pocketbase/tools/types"
)

// The invitation rules lowercased the signed-in user's email but compared it
// with the recipient address as it was stored. Invitations sent through the API
// with capitals in the address were therefore invisible to their recipient.
// New invitations are now stored in lower case, and the rules lowercase both
// sides so that invitations stored before then still match.
func init() {
	const (
		caseSensitive   = `recipientEmail = @request.auth.email:lower`
		caseInsensitive = `recipientEmail:lower = @request.auth.email:lower`
	)

	m.Register(func(app core.App) error {
		return replaceInvitationsRecipientCheck(app, caseSensitive, caseInsensitive)
	}, func(app core.App) error {
		return replaceInvitationsRecipientCheck(app, caseInsensitive, caseSensitive)
	})
}

func replaceInvitationsRecipientCheck(app core.App, from, to string) error {
	invitations, err := app.FindCollectionByNameOrId("invitations")
	if err != nil {
		return err
	}
	for _, rule := range []**string{&invitations.ListRule, &invitations.ViewRule, &invitations.UpdateRule} {
		if *rule != nil {
			*rule = types.Pointer(strings.ReplaceAll(**rule, from, to))
		}
	}
	return app.Save(invitations)
}
