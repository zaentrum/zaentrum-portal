package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

// How the registry's writes hold to "add never writes over what is there, and
// set changes what it is given" (H.C20), for the registry console as for zae.
//
// POST adds a row and refuses a key that is there. PATCH lays the body over
// the stored row, checks the row as it will be stored by the rules of a new
// one, and writes it: a field the body leaves out, or holds as null, is kept;
// one given empty is emptied.

// The registry's rows, as its refusals name them.
const (
	rowApp   = "an app"
	rowSpace = "a space"
	rowTile  = "a tile"
	rowSlot  = "a slot row"
)

// thereIs is the refusal of a key that is there already.
func thereIs(row, key string) string {
	return fmt.Sprintf("There is %s %s already.", row, key)
}

// thereIsNo is the refusal of a key that isn't there.
func thereIsNo(row, key string) string {
	_, name, _ := strings.Cut(row, " ")
	return fmt.Sprintf("There is no %s %s.", name, key)
}

// ruleRefusal is a row that breaks a rule of the registry, in its words.
type ruleRefusal string

func (r ruleRefusal) Error() string { return string(r) }

// registryRefused answers a write of the registry's row of key that was not
// made.
func registryRefused(w http.ResponseWriter, err error, row, key string) {
	var rule ruleRefusal
	switch {
	case errors.Is(err, store.ErrExists):
		http.Error(w, thereIs(row, key), http.StatusConflict)
	case errors.Is(err, store.ErrNotFound):
		http.Error(w, thereIsNo(row, key), http.StatusNotFound)
	case errors.As(err, &rule):
		badRequest(w, rule.Error())
	case row == rowTile && strings.Contains(err.Error(), "does not exist"):
		badRequest(w, err.Error())
	default:
		serverError(w, err)
	}
}

// patchBody reads the body of a PATCH of a T: one JSON value of fields a T
// has. It is read before the stored row, so that a body that is none is
// answered as one whatever the key.
func patchBody[T any](w http.ResponseWriter, r *http.Request) ([]byte, bool) {
	raw, err := io.ReadAll(r.Body)
	if err == nil {
		err = overlay(raw, new(T))
	}
	if err != nil {
		badRequest(w, "invalid json: "+err.Error())
		return nil, false
	}
	return raw, true
}

// overlay lays a body over a row: what the body holds is written into it, and
// every other field stays. A null leaves a field as it is, but empties a
// list; a row whose list a null is to keep is handed over without it, which
// the store reads as "keep".
func overlay(body []byte, onto any) error {
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	return dec.Decode(onto)
}
