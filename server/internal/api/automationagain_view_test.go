package api

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/zaentrum/zaentrum-portal/server/internal/runner"
)

// R.C50: a look says how many places inside there are, beside those it names.
func TestAgainViewSaysHowManyPlacesInside(t *testing.T) {
	b, err := json.Marshal(againViewOf(&runner.RunAgain{Inside: []string{"each:1[1]/copy:1"}, InsideTotal: 130}))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"insideTotal":130`) {
		t.Errorf("a look of 130 places inside doesn't say so: %s", b)
	}
	// Where it goes on inside nothing, there is neither.
	b, err = json.Marshal(againViewOf(&runner.RunAgain{}))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), `"inside`) {
		t.Errorf("a look of no place inside says one: %s", b)
	}
}
