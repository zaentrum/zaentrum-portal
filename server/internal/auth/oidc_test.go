package auth

import (
	"context"
	"net/http"
	"testing"

	"github.com/coreos/go-oidc/v3/oidc"
)

// A disabled verifier (no issuer / AuthDisabled) authorizes as an anonymous
// admin so the registry is usable without an IdP.
func TestDisabledVerifierAuthorizesAsAdmin(t *testing.T) {
	j, err := NewJWTVerifier(context.Background(), "", "chino", "zaentrum-admin", false, true)
	if err != nil {
		t.Fatalf("NewJWTVerifier: %v", err)
	}
	req, _ := http.NewRequest(http.MethodGet, "/api/portal/launchpad", nil)
	p, ok := j.verifyBearer(context.Background(), req)
	if !ok {
		t.Fatal("disabled verifier should authorize")
	}
	if !p.HasRole("zaentrum-admin") {
		t.Fatal("disabled verifier should grant admin")
	}
}

// An unreachable issuer must be non-fatal at construction and fail closed on
// bearer verification until discovery succeeds.
func TestUnreachableIssuerFailsClosed(t *testing.T) {
	j, err := NewJWTVerifier(context.Background(), "https://127.0.0.1:1/realms/none", "chino", "zaentrum-admin", false, false)
	if err != nil {
		t.Fatalf("unreachable issuer should be non-fatal, got %v", err)
	}
	req, _ := http.NewRequest(http.MethodGet, "/api/portal/apps", nil)
	req.Header.Set("Authorization", "Bearer something")
	if _, ok := j.verifyBearer(context.Background(), req); ok {
		t.Fatal("should fail closed before discovery completes")
	}
}

func TestHasRole(t *testing.T) {
	p := &Principal{Roles: []string{"a", "zaentrum-admin"}}
	if !p.HasRole("zaentrum-admin") {
		t.Fatal("expected role present")
	}
	if p.HasRole("missing") {
		t.Fatal("unexpected role")
	}
	var nilP *Principal
	if nilP.HasRole("x") {
		t.Fatal("nil principal should not have roles")
	}
}

// #27, after the review: discovery is retried beside the requests, where
// nothing else would catch a fault. A fault in it counts as a discovery that
// failed — auth stays fail-closed — and the next try may succeed.
func TestAFaultInDiscoveryCountsAsFailed(t *testing.T) {
	was := newProvider
	newProvider = func(context.Context, string) (*oidc.Provider, error) { panic("the discovery faulted") }
	t.Cleanup(func() { newProvider = was })
	j := &JWTVerifier{issuer: "https://sign-in.example.org/realms/zaentrum", cfg: &oidc.Config{SkipClientIDCheck: true}}
	if j.discover(context.Background()) {
		t.Error("a discovery that faulted succeeded")
	}
	if j.verifier != nil {
		t.Error("a discovery that faulted installed a verifier")
	}
}
