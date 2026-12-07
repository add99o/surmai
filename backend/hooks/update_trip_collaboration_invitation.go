package hooks

import (
	"errors"
	"strings"

	"github.com/pocketbase/pocketbase/core"
)

func UpdateTripCollaborationInvitation(e *core.RecordRequestEvent) error {

	info, err := e.RequestInfo()
	if err != nil {
		return err
	}

	record := e.Record
	// Read who and what the invitation is for from the stored record, not the
	// request body: the update rule stops these from changing, and the hook
	// must not depend on that alone to decide which trip the user joins.
	original := record.Original()
	recipientEmail := original.GetString("recipientEmail")
	tripId := original.GetString("trip")
	authUserEmail := info.Auth.GetString("email")

	// email addresses are compared without regard to case, as in the API rules
	if !strings.EqualFold(recipientEmail, authUserEmail) {
		return errors.New("cannot update invitation")
	}

	err = e.Next()
	if err != nil {
		return err
	}

	if record.GetString("status") != "accepted" {
		return nil
	}

	return addUserAsCollaborator(e, tripId, info)

}

func addUserAsCollaborator(e *core.RecordRequestEvent, tripId string, info *core.RequestInfo) error {

	trip, err := e.App.FindRecordById("trips", tripId)
	if err != nil {
		return err
	}

	collaborators := trip.GetStringSlice("collaborators")
	updatedCollaborators := make([]string, 0)
	if collaborators != nil && len(collaborators) > 0 {
		for _, collaborator := range collaborators {
			if collaborator != info.Auth.Id {
				updatedCollaborators = append(updatedCollaborators, collaborator)
			}
		}
	}

	updatedCollaborators = append(updatedCollaborators, info.Auth.Id)
	trip.Set("collaborators", updatedCollaborators)
	err = e.App.Save(trip)
	if err != nil {
		return err
	}
	return nil
}
