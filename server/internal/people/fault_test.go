package people

import (
	"context"
	"strings"
	"testing"

	"github.com/zaentrum/zaentrum-portal/server/internal/keycloak"
	"github.com/zaentrum/zaentrum-portal/server/internal/keycloak/kctest"
)

// #27, after the review: the reads of one account run in goroutines of their
// own, where the router's recovery doesn't reach. A fault in one is that
// read's error: the request is answered with it, and portal-api goes on.
func TestAFaultInReadingAnAccountIsItsError(t *testing.T) {
	s, kc := service(t)
	kc.Add(kctest.Seed{ID: "user-mia", Username: "mia", Roles: []string{kctest.UserRole}})
	users, err := s.kc.Users(context.Background())
	if err != nil || len(users) == 0 {
		t.Fatalf("users: %v %v", users, err)
	}
	was := effectiveRolesOf
	effectiveRolesOf = func(*keycloak.Client, context.Context, string) ([]string, error) { panic("the read faulted") }
	t.Cleanup(func() { effectiveRolesOf = was })
	if _, err := s.load(context.Background(), users[0]); err == nil || !strings.Contains(err.Error(), "stopped on a fault in portal-api: the read faulted") {
		t.Errorf("load = %v, want the fault as its error", err)
	}
	if _, err := s.accounts(context.Background()); err == nil || !strings.Contains(err.Error(), "stopped on a fault") {
		t.Errorf("accounts = %v, want the fault as its error", err)
	}
}
