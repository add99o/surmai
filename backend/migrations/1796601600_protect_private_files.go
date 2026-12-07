package migrations

import (
	"fmt"

	"github.com/pocketbase/pocketbase/core"
	m "github.com/pocketbase/pocketbase/migrations"
)

// protectedFileFields lists the file fields that hold private trip and
// traveller documents, such as booking confirmations and passport scans.
// A protected file is only served with a short-lived file token
// (POST /api/files/token) whose user passes the collection's view rule.
//
// users.avatar stays public: users can only view their own record, and
// collaborators need to see each other's avatars.
var protectedFileFields = map[string][]string{
	"trips":              {"coverImage"},
	"trip_attachments":   {"file"},
	"transportations":    {"attachments"},
	"lodgings":           {"attachments"},
	"activities":         {"attachments"},
	"traveller_profiles": {"attachments"},
}

func init() {
	m.Register(func(app core.App) error {
		return setFileFieldsProtected(app, true)
	}, func(app core.App) error {
		// no earlier migration protected any of these fields
		return setFileFieldsProtected(app, false)
	})
}

func setFileFieldsProtected(app core.App, protected bool) error {
	for name, fields := range protectedFileFields {
		collection, err := app.FindCollectionByNameOrId(name)
		if err != nil {
			return err
		}
		for _, fieldName := range fields {
			field, ok := collection.Fields.GetByName(fieldName).(*core.FileField)
			if !ok {
				return fmt.Errorf("%s.%s is not a file field", name, fieldName)
			}
			field.Protected = protected
		}
		if err := app.Save(collection); err != nil {
			return err
		}
	}
	return nil
}
