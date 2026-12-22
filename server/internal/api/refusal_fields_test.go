package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/zaentrum/zaentrum-portal/server/internal/keycloak"
	"github.com/zaentrum/zaentrum-portal/server/internal/mail/mailtest"
	"github.com/zaentrum/zaentrum-portal/server/internal/operator"
	"github.com/zaentrum/zaentrum-portal/server/internal/people"
)

// fieldOf is what a refusal holds: its code, its sentence and the field it
// names at values.field, "" for none.
func fieldOf(t *testing.T, rec *httptest.ResponseRecorder) (code, message, field string) {
	t.Helper()
	var f refusal
	if err := json.Unmarshal(rec.Body.Bytes(), &f); err != nil {
		t.Fatalf("%d %q is no refusal: %v", rec.Code, rec.Body, err)
	}
	field, _ = f.Values["field"].(string)
	return f.Error, f.Message, field
}

// saidBy is a refusal's sentence, "" for an answer that is none.
func saidBy(rec *httptest.ResponseRecorder) string {
	var f refusal
	_ = json.Unmarshal(rec.Body.Bytes(), &f)
	return f.Message
}

// `zae portal mail set` shows the option a refusal's field is filled by.
func TestARefusalOfMailNamesItsField(t *testing.T) {
	long := strings.Repeat("n", 61)
	many := []string{}
	for _, c := range "abcdefghijk" {
		many = append(many, string(c)+"@example.org")
	}
	for name, c := range map[string]struct {
		body        map[string]any
		code, field string
	}{
		"no server":              {map[string]any{"host": ""}, "mail_server_missing", "host"},
		"a server that is none":  {map[string]any{"host": "a b"}, "mail_server_invalid", "host"},
		"a server of a number":   {map[string]any{"host": 7}, "mail_server_invalid", "host"},
		"a port":                 {map[string]any{"port": 0}, "mail_port_invalid", "port"},
		"an encryption":          {map[string]any{"encryption": "x"}, "mail_encryption_invalid", "encryption"},
		"an encryption a number": {map[string]any{"encryption": 1}, "mail_encryption_invalid", "encryption"},
		"no sender":              {map[string]any{"from": ""}, "mail_sender_missing", "from"},
		"a sender that is none":  {map[string]any{"from": "nobody"}, "mail_sender_invalid", "from"},
		"a sender of a number":   {map[string]any{"from": 7}, "mail_sender_invalid", "from"},
		"a sender's letters":     {map[string]any{"from": "mía@example.org"}, "address_unsupported", "from"},
		"a placeholder sender":   {map[string]any{"from": "a@zaentrum.local"}, "address_placeholder", "from"},
		"a long name":            {map[string]any{"fromName": long}, "mail_sender_name_too_long", "fromName"},
		"a name of a number":     {map[string]any{"fromName": 7}, "mail_sender_name_too_long", "fromName"},
		"a further address":      {map[string]any{"alertsTo": []string{"nobody"}}, "mail_further_address_invalid", "alertsTo"},
		"further, no list":       {map[string]any{"alertsTo": 7}, "mail_further_address_invalid", "alertsTo"},
		"further, a placeholder": {map[string]any{"alertsTo": []string{"a@zaentrum.local"}}, "address_placeholder", "alertsTo"},
		"further, too many":      {map[string]any{"alertsTo": many}, "mail_further_address_limit", "alertsTo"},
		"a control character":    {map[string]any{"fromName": "a\x01b"}, "mail_control_character", "fromName"},
		"one in a user":          {map[string]any{"user": "a\x01b"}, "mail_control_character", "user"},
		"one in a further one":   {map[string]any{"alertsTo": []string{"a\x01b@example.org"}}, "mail_control_character", "alertsTo"},
		"two of them":            {map[string]any{"fromName": "a\x01b", "host": "a\x01b"}, "mail_control_character", ""},
	} {
		t.Run(name, func(t *testing.T) {
			e := newMailEnv(t, false, mailtest.Options{})
			e.putPlatform(keptMail(), operator.MailConfigured)
			rec := e.do(adminCLI, http.MethodPatch, "/api/portal/mail", c.body)
			code, _, field := fieldOf(t, rec)
			if rec.Code != http.StatusBadRequest || code != c.code || field != c.field {
				t.Errorf("%d %s, want 400 %s of %q", rec.Code, rec.Body, c.code, c.field)
			}
		})
	}
}

// `zae portal backups set` shows the option a refusal's field is filled by.
func TestARefusalOfTheBackupsSettingsNamesItsField(t *testing.T) {
	e := newOpEnv(t)
	e.putBackups(nil)
	for body, field := range map[string]string{
		`{"retention": 0}`:             "retention",
		`{"schedule": "every day"}`:    "schedule",
		`{"claimName": "Not a claim"}`: "claimName",
		`{"enabled": "yes"}`:           "enabled",
	} {
		rec := e.do(http.MethodPatch, "/api/portal/backups", body)
		if _, _, got := fieldOf(t, rec); rec.Code != http.StatusBadRequest || got != field {
			t.Errorf("%s: %d %s, want the field %q", body, rec.Code, rec.Body, field)
		}
	}
	// The range stays beside the field.
	rec := e.do(http.MethodPatch, "/api/portal/backups", `{"retention": 0}`)
	if !strings.Contains(rec.Body.String(), `"least":1`) || !strings.Contains(rec.Body.String(), `"most":365`) {
		t.Errorf("retention: %s", rec.Body)
	}
}

// `zae portal people set` gets a refusal for every value it can send, with the
// member of the body that holds it.
func TestAChangeOfAPersonIsRefusedWithItsField(t *testing.T) {
	e, _, id := newRightsEnv(t)
	for name, c := range map[string]struct {
		body                 map[string]any
		code, field, message string
	}{
		"a cap of text":      {map[string]any{"maxRating": "x"}, "people_value_invalid", "maxRating", "maxRating is an age from 0 to 21, or null for no cap"},
		"a cap too high":     {map[string]any{"maxRating": 30}, "people_value_invalid", "maxRating", "A rating cap is an age from 0 to 21."},
		"no name":            {map[string]any{"displayName": " "}, "people_value_invalid", "displayName", "A name is needed: what the page and the apps call the person."},
		"a role":             {map[string]any{"role": "boss"}, "people_value_invalid", "role", `A role is "admin" or "user".`},
		"a role asked for":   {map[string]any{"ifRole": "boss", "displayName": "Mia"}, "people_value_invalid", "ifRole", `A role is "admin" or "user".`},
		"downloads":          {map[string]any{"downloads": "yes"}, "people_value_invalid", "downloads", "downloads is true or false"},
		"a height":           {map[string]any{"maxHeight": 7}, "people_value_invalid", "maxHeight", "The highest quality is 480, 720, 1080 or 2160, or none."},
		"a height of text":   {map[string]any{"maxHeight": "x"}, "people_value_invalid", "maxHeight", "The highest quality is 480, 720, 1080 or 2160, or none."},
		"streams":            {map[string]any{"maxStreams": 99}, "people_value_invalid", "maxStreams", "Streams at once is a whole number from 1 to 10, or none."},
		"libraries of text":  {map[string]any{"libraries": "x"}, "people_value_invalid", "libraries", "libraries is a list of library ids, or null for every library"},
		"no library":         {map[string]any{"libraries": []string{}}, "people_value_invalid", "libraries", "Name at least one library, or null for every library."},
		"only, of text":      {map[string]any{"onlyLibraries": "x"}, "people_value_invalid", "onlyLibraries", "onlyLibraries is a list of library ids, empty for every library, and goes without libraries"},
		"only, no such":      {map[string]any{"onlyLibraries": []string{"No Id"}}, "people_value_invalid", "onlyLibraries", "The catalog has no library with that id."},
		"both lists":         {map[string]any{"onlyLibraries": []string{}, "libraries": nil}, "people_value_invalid", "", "onlyLibraries is a list of library ids, empty for every library, and goes without libraries"},
		"the list asked for": {map[string]any{"ifLibraries": "x"}, "people_value_invalid", "ifLibraries", "ifLibraries is a list of library ids, or null for none"},
		"nothing":            {map[string]any{}, "people_nothing_to_change", "", "Nothing to change."},
	} {
		rec := e.patch(adminPortal, id, c.body)
		code, message, field := fieldOf(t, rec)
		if rec.Code != http.StatusBadRequest || code != c.code || field != c.field || message != c.message {
			t.Errorf("%s: %d %s, want 400 %s of %q: %q", name, rec.Code, rec.Body, c.code, c.field, c.message)
		}
	}
}

// Every case of a change that did not happen is a refusal to PATCH, with the
// status and the sentence the other routes answer as text.
func TestAChangeOfAPersonThatFailsIsARefusal(t *testing.T) {
	for _, c := range []struct {
		err    error
		status int
		code   string
		says   string
	}{
		{&people.Unfinished{Name: "Mia"}, 502, "people_change_unfinished", "The change did not finish"},
		{errNotGone, 503, "people_delete_unavailable", "Accounts cannot be deleted right now."},
		{people.ErrBusy, 503, "people_busy", "Another change of an account is still running."},
		{errLibrariesUnknown, 502, "people_libraries_unknown", "The catalog did not say which libraries it has"},
		{&people.NotKept{Attributes: []string{"max_height"}}, 502, "people_value_not_kept", "Keycloak did not keep max_height:"},
		{people.ErrRatingNotKept, 502, "people_value_not_kept", "Keycloak did not keep the rating cap:"},
		{people.ErrNotFound, 404, "person_not_found", "No such person."},
		{people.ErrUsernameUsed, 409, "username_taken", "That username is taken: choose another."},
		{&people.Refused{Rule: "the last admin", Message: "a"}, 409, "people_last_admin", "a"},
		{&people.Refused{Rule: "their own role or switch", Message: "b"}, 409, "people_own_account", "b"},
		{&people.Refused{Rule: "an administrator of the identity provider", Message: "c"}, 409, "people_provider_admin", "c"},
		{&people.Refused{Message: "d"}, 409, "people_change_not_allowed", "d"},
		{&keycloak.Invalid{Field: "firstName"}, 400, "people_value_invalid", "Keycloak does not take that name."},
		{keycloak.ErrRefused, 503, "people_client_refused", "Keycloak refused the People page's client"},
		{keycloak.ErrUnreachable, 502, "people_provider_unanswered", "Keycloak did not answer."},
		{&keycloak.Failed{Status: 500}, 502, "people_provider_failed", "Keycloak refused the change (HTTP 500)."},
		{errors.New("x"), 500, "people_change_failed", "The change failed;"},
	} {
		rec := httptest.NewRecorder()
		patchFailure(rec, c.err, false)
		code, message, _ := fieldOf(t, rec)
		if rec.Code != c.status || code != c.code || !strings.HasPrefix(message, c.says) {
			t.Errorf("%v: %d %s, want %d %s %q", c.err, rec.Code, rec.Body, c.status, c.code, c.says)
		}
		text := httptest.NewRecorder()
		peopleFailure(text, c.err)
		if text.Code != rec.Code || text.Body.String() != message+"\n" || !strings.HasPrefix(text.Header().Get("Content-Type"), "text/plain") {
			t.Errorf("%v: the other routes answer %d %q", c.err, text.Code, text.Body)
		}
		if text.Header().Get("Retry-After") != rec.Header().Get("Retry-After") {
			t.Errorf("%v: Retry-After %q and %q", c.err, text.Header().Get("Retry-After"), rec.Header().Get("Retry-After"))
		}
	}
	for name, field := range map[string]string{"max_rating": "maxRating", "firstName": "displayName", "lastName": "displayName", "other": ""} {
		rec := httptest.NewRecorder()
		patchFailure(rec, &keycloak.Invalid{Field: name}, false)
		if _, _, got := fieldOf(t, rec); got != field {
			t.Errorf("keycloak declines %s: the field %q, want %q", name, got, field)
		}
	}
}

// The other routes of people answer as they did.
func TestTheOtherPeopleRoutesAnswerText(t *testing.T) {
	e := newPeopleEnv(t)
	for name, rec := range map[string]*httptest.ResponseRecorder{
		"a person deleted": e.do(adminPortal, http.MethodDelete, "/api/portal/people/nobody", nil),
		"a person added":   e.do(adminPortal, http.MethodPost, "/api/portal/people", map[string]any{"username": "mia", "displayName": "", "role": "user"}),
	} {
		if rec.Code < 400 || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/plain") {
			t.Errorf("%s: %d %s %q", name, rec.Code, rec.Header().Get("Content-Type"), rec.Body)
		}
	}
}
