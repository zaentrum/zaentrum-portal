package operator

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/zaentrum/zaentrum-portal/server/internal/config"
	"github.com/zaentrum/zaentrum-portal/server/internal/k8s"
)

// What the console shows as a name and a value (#72): a number that could not
// be counted is null, and a waiting request says since when it waits.

type noPods struct{ base http.RoundTripper }

func (n noPods) RoundTrip(r *http.Request) (*http.Response, error) {
	if strings.HasSuffix(r.URL.Path, "/pods") {
		return nil, errors.New("pods may not be listed")
	}
	return n.base.RoundTrip(r)
}

func TestRestartsAreNullWhereThePodsCantBeListed(t *testing.T) {
	s, fake := rolloutService(t)
	putDeployment(fake, "chino-api", 1, false, "")
	listed, err := s.Instances(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(listed) != 1 || listed[0].Restarts == nil || *listed[0].Restarts != 0 {
		t.Fatalf("with the pods listed, restarts are counted: %s", asJSON(t, listed))
	}

	hc := &http.Client{Transport: noPods{fake.Server.Client().Transport}}
	cfg := config.Config{OperatorGroup: "zaentrum.io", OperatorVersion: "v1alpha1", OperatorPlural: zaentrums}
	blind := New(k8s.NewAt(fake.URL, "zaentrum", "test-token", hc), cfg)
	listed, err = blind.Instances(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(listed) != 1 || listed[0].Restarts != nil || !strings.Contains(asJSON(t, listed), `"restarts":null`) {
		t.Errorf("without the pods, restarts are not 0 but unknown: %s", asJSON(t, listed))
	}
}

func TestAWaitingRequestSaysSinceWhen(t *testing.T) {
	s, fake := rolloutService(t)
	putVerifiable(fake, nil, nil, nil)
	s.token = func() string { return "tok-2" }
	s.now = func() time.Time { return time.Date(2026, 12, 23, 9, 30, 0, 0, time.UTC) }
	if _, err := s.RequestVerification(context.Background()); err != nil {
		t.Fatal(err)
	}
	info, err := s.OperatorInfo(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if v := info.Verification; v.PendingRequest != "tok-2" || v.PendingSince != "2026-12-23T09:30:00Z" {
		t.Errorf("verification = %s", asJSON(t, v))
	}
}

// A request written by hand has no time: that of an earlier one is not its.
func TestAnotherRequestsTimeIsNotSaid(t *testing.T) {
	v := verificationOf(cr(t, nil, map[string]any{
		AnnotationVerifyRequest:   "by-hand",
		AnnotationVerifyRequested: "tok-2 2026-12-23T09:30:00Z",
	}, nil))
	if v.PendingRequest != "by-hand" || v.PendingSince != "" {
		t.Errorf("verification = %s", asJSON(t, v))
	}
}
