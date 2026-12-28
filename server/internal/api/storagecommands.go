package api

import "net/http"

// storageCommands are what portal-api declares to zae of the platform's storage
// (R.C21, the chapter's section Storage, The interface), in the words of its
// section Words. A volume's name, how long ago it was measured and what a
// database is called come ready in the answer, as zae puts together no words
// of its own.
func storageCommands() []Command {
	page := func(name, summary string) Param {
		return Param{Name: name, In: "query", Type: "int", Summary: summary}
	}
	return []Command{
		{
			Name: "storage", Summary: "the volumes, what the library takes, the databases and the largest titles",
			Method: http.MethodGet, Path: "/storage", Role: "admin",
			Auto: &automationDecl{Automation: true, Data: []string{"log", "title"}},
			Params: []Param{
				page("limit", "how many titles"),
				page("offset", "how many titles to pass over"),
			},
			// The catalog names no count with a further page, so zae asks
			// for one title more than it prints: the catalog answers 200 at
			// most.
			Page: raw(`{"size": "limit", "offset": "offset", "default": 10, "max": 199}`),
			Output: raw(`{"sections": [
				{"when": {"path": "reason", "is": ["no-operator"]}, "lines": [{"text": "This platform is not run by the operator, so its volumes cannot be measured from here."}]},
				{"when": {"path": "measuringError", "set": true}, "lines": [{"text": "The volumes could not be measured. {measuringError}"}]},
				{"when": {"path": "available", "is": [true]}, "items": "volumes",
					"columns": [
						{"heading": "volume", "path": "volume"},
						{"heading": "size", "path": "listedBytes", "format": "bytes"},
						{"heading": "free", "path": "freeBytes", "format": "bytes"},
						{"heading": "measured", "path": "measured"}]},
				{"when": {"path": "library", "set": true}, "lines": [
					{"text": "library: packages {library.packagesBytes|bytes} · originals kept {library.originalsBytes|bytes} · extras {library.extrasBytes|bytes} · everything else {otherBytes|bytes}",
						"when": {"path": "available", "is": [true]}, "values": {"otherBytes": {"null": "not measured"}}},
					{"text": "library: packages {library.packagesBytes|bytes} · originals kept {library.originalsBytes|bytes} · extras {library.extrasBytes|bytes}",
						"when": {"path": "available", "is": [false]}},
					{"text": "sums: partial · without a size {library.unsized}", "when": {"path": "library.unsized", "set": true}}]},
				{"when": {"path": "libraryError", "set": true}, "lines": [{"text": "library: the catalog did not answer, so its figures are missing"}]},
				{"when": {"path": "databases", "set": true}, "items": "databases",
					"columns": [
						{"heading": "database", "path": "label"},
						{"heading": "size", "path": "bytes", "format": "bytes"}]},
				{"when": {"path": "largest", "set": true}, "items": "largest",
					"columns": [
						{"heading": "title", "path": "title"},
						{"heading": "kind", "path": "type", "values": {"series": "show"}},
						{"heading": "total", "path": "totalBytes", "format": "bytes"}]}]}`),
		},
		{
			Name: "storage measure", Summary: "has the operator measure the volumes at once",
			Method: http.MethodPost, Path: "/storage/measure", Role: "admin",
			Output: raw(`{"lines": [{"text": "the volumes are being measured"}]}`),
			// zae prints of a wait what it read last, so the wait reads all
			// that `storage` prints, the ten largest titles with it. The
			// catalog's answer is given again meanwhile (storagelibrary.go).
			Wait: raw(`{"read": {"path": "/storage?limit=10"},"until": {"path": "request", "is": "{answer.request}"},
				"failed": {"path": "measuringError", "set": true}, "as": "storage", "limit": "2m"}`),
		},
	}
}
