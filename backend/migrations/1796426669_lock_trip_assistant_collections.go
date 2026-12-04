package migrations

import (
	"database/sql"
	"errors"

	"github.com/pocketbase/pocketbase/core"
	m "github.com/pocketbase/pocketbase/migrations"
)

// The in-app trip assistant was removed. Databases that ran it keep its two
// collections and their history, so restrict them to superusers: nothing reads
// them any more and signed-in users should not be able to add to them.
func init() {
	m.Register(func(app core.App) error {
		for _, name := range []string{"trip_assistant_messages", "trip_assistant_proposals"} {
			collection, err := app.FindCollectionByNameOrId(name)
			if errors.Is(err, sql.ErrNoRows) {
				continue
			}
			if err != nil {
				return err
			}
			collection.ListRule = nil
			collection.ViewRule = nil
			collection.CreateRule = nil
			collection.UpdateRule = nil
			collection.DeleteRule = nil
			if err := app.Save(collection); err != nil {
				return err
			}
		}
		return nil
	}, func(app core.App) error {
		return nil
	})
}
