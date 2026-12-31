package api

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/zaentrum/zaentrum-portal/server/internal/people"
)

// peopleCommands are what portal-api declares to zae of the people page
// (P.C17, the chapter's section From a terminal), in the words of the page.
// Each calls the route the page calls, a person named by username: in the
// place of an account's id, so the page's rules hold for them.
func peopleCommands() []Command {
	const one = "/people/username:{username}"
	in := func(name, typ, summary string) Param {
		return Param{Name: name, In: "body", Type: typ, Summary: summary}
	}
	username := Param{Name: "username", In: "path", Required: true, Positional: true, Summary: "what the person signs in with"}
	newUsername := username
	newUsername.In = "body"
	role := in("role", "string", "user: watches; admin: runs the server and its people")
	role.Values = raw(`["user", "admin"]`)
	listRole := Param{Name: "role", In: "query", Values: role.Values, Summary: "only the people of this role"}
	status := Param{Name: "status", In: "query", Values: raw(`["enabled", "disabled"]`), Summary: "only the people of this status"}
	name := in("name", "string", "the name the page and the apps call the person")
	rating := in("ratingCap", "int", fmt.Sprintf("an age from 0 to %d; titles rated above it are hidden", people.MaxRating))
	email := in("email", "string", "for their invite, and for a forgotten password")
	send := in("send", "bool", "send the link by mail")

	newRating := rating
	newRating.Summary += "; none for no cap"
	newRating.Clear = raw(`"none"`)
	newEmail := email
	newEmail.Summary += "; empty takes it off"

	libraries := in("libraries", "list", "a library's id the person sees, once for each; empty for every library")
	downloads := in("downloads", "bool", "false switches downloads off")
	height := in("maxHeight", "int", "the highest quality: 480, 720, 1080 or 2160; none for no limit")
	height.Clear = raw(`"none"`)
	streams := in("maxStreams", "int", fmt.Sprintf("streams at once, from 1 to %d; none for no limit", people.MaxStreams))
	streams.Clear = raw(`"none"`)

	// A rating cap and the streams at once, as the words of the question
	// write them.
	caps := []string{`"null": "none"`}
	for age := 0; age <= people.MaxRating; age++ {
		caps = append(caps, fmt.Sprintf(`"%d": "up to %d"`, age, age))
	}
	heights := []string{`"null": "no limit"`}
	for _, h := range people.Heights {
		heights = append(heights, fmt.Sprintf(`"%d": "%s"`, h, qualityWords[h]))
	}
	atOnce := []string{`"null": "no limit"`}
	for n := 1; n <= people.MaxStreams; n++ {
		atOnce = append(atOnce, fmt.Sprintf(`"%d": "%s"`, n, countWords(n, "stream", "streams")))
	}
	const (
		roleColumn = `{"heading": "role", "path": "role"}`
		enabled    = `{"true": "enabled", "false": "disabled"}`
	)

	// done: where there is nothing to clear, zae shows that, asks nothing and
	// sends nothing. A zae from before it asks, and the route answers that
	// nothing was cleared.
	// A person's username can be another account's by the time of the change.
	// bind: zae sends the id its plan read with the change, as ifAccount, and
	// the change is refused where the username is another account's by then. A
	// zae from before it sends the change without.
	const bind = `"bind": {"plan": "id", "query": "` + ifAccount + `"}`
	// The plan of a command whose question has no line of its own.
	const named = `"plan": {"path": "` + one + `", "output": {"fields": [{"label": "name", "path": "displayName"}]}}`

	return []Command{
		{
			Name: "people", Summary: "everyone: name, username, email address, role, rating cap, status and invite",
			Method: http.MethodGet, Path: "/people", Role: "admin",
			Params: []Param{listRole, status},
			Output: raw(`{"sections": [
				{"when": {"path": "mode", "is": ["bundled"]}, "items": "people", "columns": [
					{"heading": "name", "path": "displayName"}, {"heading": "username", "path": "username"},
					{"heading": "email", "path": "email"}, ` + roleColumn + `, {"heading": "limits", "path": "limits"},
					{"heading": "status", "path": "enabled", "values": ` + enabled + `},
					{"heading": "invite", "path": "invite.status", "values": {"pending": "invited", "used": "joined",
						"expired": "link expired", "revoked": "link revoked"}}]},
				{"when": {"path": "mode", "is": ["external"]}, "lines": [
					{"text": "People sign in with your identity provider. Add them, change them and give them their roles there."},
					{"text": "{manageUrl}"}]},
				{"when": {"path": "mode", "is": ["unavailable"]}, "lines": [{"text": "{note}"}]}]}`),
		},
		{
			Name: "people add", Summary: "adds a person, and prints their invite link once",
			Method: http.MethodPost, Path: "/people", Role: "admin",
			Params: []Param{newUsername, name, role, rating, email, send},
			Body: raw(`{"username": "{username}", "displayName": "{name}", "role": "{role}", "maxRating": "{ratingCap}",
				"email": "{email}", "sendInvite": "{send}"}`),
			Confirm: raw(`{}`),
			Output:  linkOutput("{person.username}", "{person.email}", "invite.", "invite", `{"text": "{note}", "when": {"path": "note", "set": true}}`),
		},
		{
			Name: "people invite", Summary: "makes a new invite link, which stops the older ones, and prints it once",
			Method: http.MethodPost, Path: one + "/invite", Role: "admin",
			Params: []Param{username, send}, Body: raw(`{"send": "{send}"}`),
			Confirm: raw(`{` + named + `, ` + bind + `}`),
			Output:  linkOutput("{input.username}", "{email}", "", "url", ""),
		},
		{
			Name: "people set", Summary: "changes what it is given of a person",
			Method: http.MethodPatch, Path: one, Role: "admin",
			Params: []Param{username, name, role, newRating, newEmail, in("enabled", "bool", "false switches the account off"),
				libraries, downloads, height, streams},
			// ifRole: the role the question showed. A change typed for one role
			// is not made once the person has the other.
			Body: raw(`{"displayName": "{name}", "role": "{role}", "maxRating": "{ratingCap}", "email": "{email}",
				"enabled": "{enabled}", "onlyLibraries": "{libraries}", "downloads": "{downloads}",
				"maxHeight": "{maxHeight}", "maxStreams": "{maxStreams}", "ifRole": "{plan.role}"}`),
			Confirm: raw(`{"plan": {"path": "` + one + `", "output": {"sections": [{"title": "now", "fields": [
				{"label": "name", "path": "displayName"}, {"label": "role", "path": "role"},
				{"label": "rating cap", "path": "maxRating", "values": {` + strings.Join(caps, ", ") + `}},
				{"label": "status", "path": "enabled", "values": ` + enabled + `},
				{"label": "libraries", "path": "librariesText"},
				{"label": "downloads", "path": "downloads", "values": {"true": "on", "false": "no downloads"}},
				{"label": "highest quality", "path": "maxHeight", "values": {` + strings.Join(heights, ", ") + `}},
				{"label": "streams at once", "path": "maxStreams", "values": {` + strings.Join(atOnce, ", ") + `}}]}]}}, ` + bind + `}`),
			Output: raw(`{"lines": [{"text": "Changes saved"}]}`),
		},
		{
			Name: "people remove", Summary: "deletes a person with what the apps keep of them",
			Method: http.MethodDelete, Path: one, Role: "admin",
			Params:  []Param{username},
			Confirm: raw(`{` + named + `, "type": {"input": "username"}, ` + bind + `}`),
			Output:  raw(`{"lines": [{"text": "{input.username} deleted"}]}`),
		},
		// The security tab (P.C18): what it says, under its headings, and its
		// two clearings, each with the line of its question, which names the
		// person as they are now.
		{
			Name: "people security", Summary: "whether a person's account has a code, and since when, and a second factor",
			Method: http.MethodGet, Path: one, Role: "admin", Params: []Param{username},
			Output: raw(`{"sections": [
				{"title": "account lock", "fields": [
					{"label": "status", "path": "security.lock.set", "values": {"true": "set", "false": "not set", "null": "unknown"}},
					{"label": "since", "path": "security.lock.setAt", "format": "date",
						"when": {"path": "security.lock.setAt", "set": true}}]},
				{"title": "second factor", "fields": [{"label": "status", "path": "security.secondFactor.text"}]}]}`),
		},
		{
			Name: "people clear-code", Summary: "clears a person's account code",
			Method: http.MethodDelete, Path: one + "/lock", Role: "admin", Params: []Param{username},
			Confirm: raw(`{"plan": {"path": "` + one + `", "output": {"lines": [
				{"text": "{displayName}'s account opens without a code on a shared device until {displayName} sets a new one.",
					"when": {"path": "security.lock.set", "is": [true]}},
				{"text": "code: not set", "when": {"path": "security.lock.set", "is": [false]}},
				{"text": "code: unknown", "when": {"path": "security.lock", "set": false}}]}},
				"done": {"path": "security.lock.set", "is": [false]}, ` + bind + `}`),
			Output: raw(`{"lines": [{"text": "{input.username}'s code cleared", "when": {"path": "cleared", "is": [true]}},
				{"text": "code: not set", "when": {"path": "cleared", "is": [false]}}]}`),
		},
		{
			Name: "people remove-second-factor", Summary: "removes a person's second factor, never the password",
			Method: http.MethodDelete, Path: one + "/second-factor", Role: "admin", Params: []Param{username},
			Confirm: raw(`{"plan": {"path": "` + one + `", "output": {"lines": [
				{"text": "{displayName} signs in with the password alone until {displayName} adds a second factor again.",
					"when": {"path": "security.secondFactor.set", "is": [true]}},
				{"text": "second factor: off", "when": {"path": "security.secondFactor.set", "is": [false]}}]}},
				"done": {"path": "security.secondFactor.set", "is": [false]}, ` + bind + `}`),
			Output: raw(`{"lines": [{"text": "{input.username}'s second factor removed", "when": {"path": "removed", "is": [true]}},
				{"text": "second factor: off", "when": {"path": "removed", "is": [false]}}]}`),
		},
	}
}

// linkOutput prints an invite link once, with the dialog's sentences and what
// became of its mail: who is the person's username, address where the mail
// went, link the path to the link's fields in the answer, held the path that
// holds a value where there is a link, and first a sentence before them.
func linkOutput(who, address, link, held, first string) []byte {
	linked := `"when": {"path": "` + held + `", "set": true}`
	mailed := func(state, text string) string {
		return `{"text": "` + text + `", "when": {"path": "mail", "is": ["` + state + `"]}}`
	}
	lines := []string{
		`{"text": "invite link for ` + who + `:", ` + linked + `}`,
		`{"text": "{` + link + `url}", ` + linked + `}`,
		`{"text": "Send ` + who + ` this link. With it they choose their own password, then sign in on any app with their username.", ` + linked + `}`,
		`{"text": "Works once, until {` + link + `expiresAt|date}. It is shown only now; a new one replaces it.", ` + linked + `}`,
		mailed(inviteMailNotSetUp, "Mail is not set up, so the link is not sent. Hand it over yourself."),
		mailed(inviteMailNoAddress, who+" has no address, so the link is not sent. Hand it over yourself."),
	}
	lines = append(lines,
		mailed(inviteMailSent, "The link was sent to "+address+". It is also here, and shown only now."),
		mailed(inviteMailFailed, "The mail to "+address+" could not be sent. {mailError.message} Hand the link over yourself."))
	if first != "" {
		lines = append([]string{first}, lines...)
	}
	return raw(`{"lines": [` + strings.Join(lines, ", ") + `]}`)
}
