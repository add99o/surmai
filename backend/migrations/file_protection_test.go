package migrations_test

// Uploaded files can hold booking confirmations and passport scans, so they are
// only served with a file token whose user can view the record.

import (
	"backend/testutil"
	"net/http"
	"strings"
	"testing"

	"github.com/pocketbase/pocketbase/core"
	"github.com/pocketbase/pocketbase/tests"
	"github.com/pocketbase/pocketbase/tools/filesystem"
)

// fileFields are all the file fields in the schema, and whether each is
// protected. A new file field has to be added here, after deciding whether it
// holds private data.
var fileFields = map[string]bool{
	"trips.coverImage":               true,
	"trip_attachments.file":          true,
	"transportations.attachments":    true,
	"lodgings.attachments":           true,
	"activities.attachments":         true,
	"traveller_profiles.attachments": true,
	// users can only view their own record, and collaborators need to see each other's avatars
	"users.avatar": false,
}

func TestEveryPrivateFileFieldIsProtected(t *testing.T) {
	app := seeded.App(t)

	collections, err := app.FindAllCollections()
	if err != nil {
		t.Fatal(err)
	}
	found := map[string]bool{}
	for _, collection := range collections {
		for _, field := range collection.Fields {
			fileField, ok := field.(*core.FileField)
			if !ok {
				continue
			}
			name := collection.Name + "." + fileField.Name
			found[name] = true
			want, known := fileFields[name]
			if !known {
				t.Errorf("%s: a new file field; decide whether it is private and add it to fileFields", name)
			} else if fileField.Protected != want {
				t.Errorf("%s: protected = %v, want %v", name, fileField.Protected, want)
			}
		}
	}
	for name := range fileFields {
		if !found[name] {
			t.Errorf("%s: no longer in the schema", name)
		}
	}
}

// storedFile is a file saved on one of the seeded records.
type storedFile struct {
	name       string
	collection string
	recordId   string
	field      string
	readers    []actor
}

var storedFiles = []storedFile{
	{
		name:       "trip attachment",
		collection: "trip_attachments",
		recordId:   "attach000000001",
		field:      "file",
		readers:    []actor{owner, collaborator, traveller, superuser},
	},
	{
		name:       "trip cover image",
		collection: "trips",
		recordId:   tripId,
		field:      "coverImage",
		readers:    []actor{owner, collaborator, traveller, superuser},
	},
	{
		name:       "legacy activity attachment",
		collection: "activities",
		recordId:   "activity0000001",
		field:      "attachments",
		readers:    []actor{owner, collaborator, traveller, superuser},
	},
	{
		// owned by the owner, the traveller can't see it
		name:       "traveller profile attachment",
		collection: "traveller_profiles",
		recordId:   kidProfileId,
		field:      "attachments",
		readers:    []actor{owner, superuser},
	},
}

// a tiny valid PNG, so the cover image thumbnail can be generated
const pngBytes = "\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x06\x00\x00\x00\x1f\x15\xc4\x89\x00\x00\x00\rIDATx\x9cc\xf8\xff\xff?\x00\x05\xfe\x02\xfe\xa75\x81\x84\x00\x00\x00\x00IEND\xaeB`\x82"

// saveFile stores a file on the record and returns the stored file name.
func saveFile(t testing.TB, app core.App, f storedFile) string {
	t.Helper()

	record, err := app.FindRecordById(f.collection, f.recordId)
	if err != nil {
		t.Fatal(err)
	}
	file, err := filesystem.NewFileFromBytes([]byte(pngBytes), "document.png")
	if err != nil {
		t.Fatal(err)
	}
	record.Set(f.field, file)
	if err := app.Save(record); err != nil {
		t.Fatal(err)
	}
	return record.GetStringSlice(f.field)[0]
}

func fileToken(t testing.TB, app core.App, who actor) string {
	t.Helper()

	var record *core.Record
	var err error
	switch who {
	case anonymous:
		return ""
	case superuser:
		record = testutil.Superuser(t, app)
	default:
		record, err = app.FindAuthRecordByEmail("users", string(who)+"@example.com")
	}
	if err != nil {
		t.Fatal(err)
	}
	token, err := record.NewFileToken()
	if err != nil {
		t.Fatal(err)
	}
	return token
}

// testFileRequest saves the file on a fresh seeded app and requests it as the
// given actor. With withToken the actor sends a file token in the query;
// otherwise only their usual auth header.
func testFileRequest(t *testing.T, name string, f storedFile, who actor, withToken bool, query string, status int) {
	t.Helper()

	app := seeded.Factory()(t)
	fileName := saveFile(t, app, f)
	collection, err := app.FindCollectionByNameOrId(f.collection)
	if err != nil {
		t.Fatal(err)
	}

	params := []string{}
	if query != "" {
		params = append(params, query)
	}
	if withToken {
		params = append(params, "token="+fileToken(t, app, who))
	}
	url := "/api/files/" + collection.Id + "/" + f.recordId + "/" + fileName
	if len(params) > 0 {
		url += "?" + strings.Join(params, "&")
	}

	headers := map[string]string{}
	authenticate(t, app, who, headers)
	s := tests.ApiScenario{
		Name:           name,
		Method:         http.MethodGet,
		URL:            url,
		Headers:        headers,
		ExpectedStatus: status,
		TestAppFactory: func(testing.TB) *tests.TestApp { return app },
	}
	if status == http.StatusOK {
		s.ExpectedContent = []string{"PNG"}
	} else {
		s.NotExpectedContent = []string{"PNG"}
	}
	s.Test(t)
}

func canRead(f storedFile, who actor) bool {
	for _, reader := range f.readers {
		if reader == who {
			return true
		}
	}
	return false
}

func TestProtectedFileAccess(t *testing.T) {
	for _, f := range storedFiles {
		for _, who := range allActors {
			status := http.StatusNotFound
			if canRead(f, who) {
				status = http.StatusOK
			}
			testFileRequest(t, f.name+" with a file token as "+string(who), f, who, true, "", status)

			// an auth header alone doesn't unlock a protected file
			testFileRequest(t, f.name+" without a file token as "+string(who), f, who, false, "", http.StatusNotFound)
		}
	}

	// thumbnails are protected too
	cover := storedFiles[1]
	testFileRequest(t, "cover thumbnail as owner", cover, owner, true, "thumb=300x125", http.StatusOK)
	testFileRequest(t, "cover thumbnail as stranger", cover, stranger, true, "thumb=300x125", http.StatusNotFound)
	testFileRequest(t, "cover thumbnail without a token", cover, anonymous, false, "thumb=300x125", http.StatusNotFound)
}

func findMigration(t testing.TB, suffix string) *core.Migration {
	t.Helper()

	for _, migration := range core.AppMigrations.Items() {
		if strings.HasSuffix(migration.File, suffix) {
			return migration
		}
	}
	t.Fatalf("migration %s not registered", suffix)
	return nil
}

// Files uploaded before the upgrade keep working: the migration only changes
// how they are served, and the down migration makes them public again.
func TestProtectFilesMigration(t *testing.T) {
	migration := findMigration(t, "_protect_private_files.go")
	attachment := storedFiles[0]

	// request uploads a file while the migration is reverted, optionally
	// applies it again, and requests the file with the given actor's token
	request := func(name string, upgrade bool, tokenOf actor, status int) {
		t.Helper()

		s := &tests.ApiScenario{
			Name:           name,
			Method:         http.MethodGet,
			ExpectedStatus: status,
		}
		s.TestAppFactory = func(t testing.TB) *tests.TestApp {
			app := seeded.Factory()(t)
			if err := migration.Down(app); err != nil {
				t.Fatalf("down migration failed: %v", err)
			}
			collection, err := app.FindCollectionByNameOrId(attachment.collection)
			if err != nil {
				t.Fatal(err)
			}
			if collection.Fields.GetByName(attachment.field).(*core.FileField).Protected {
				t.Fatal("down migration left trip_attachments.file protected")
			}

			fileName := saveFile(t, app, attachment)
			if upgrade {
				if err := migration.Up(app); err != nil {
					t.Fatalf("up migration failed: %v", err)
				}
			}
			// ApiScenario reads the URL after creating the app
			s.URL = "/api/files/" + collection.Id + "/" + attachment.recordId + "/" + fileName
			if token := fileToken(t, app, tokenOf); token != "" {
				s.URL += "?token=" + token
			}
			return app
		}
		if status == http.StatusOK {
			s.ExpectedContent = []string{"PNG"}
		} else {
			s.NotExpectedContent = []string{"PNG"}
		}
		s.Test(t)
	}

	request("reverted, without a token", false, anonymous, http.StatusOK)
	request("uploaded before the upgrade, without a token", true, anonymous, http.StatusNotFound)
	request("uploaded before the upgrade, with the owner's token", true, owner, http.StatusOK)
	request("uploaded before the upgrade, with a stranger's token", true, stranger, http.StatusNotFound)
}
