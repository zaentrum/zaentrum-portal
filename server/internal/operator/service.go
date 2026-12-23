// Package operator backs the portal's operator/instances console. It reads live
// Deployments (observed state) and, when the platform is managed by the
// zaentrum-operator's Zaentrum CR, reads/patches that CR (desired state). This makes
// the console work both for a plain-manifest deployment (the demo — scale/restart
// act on Deployments directly and persist) and for an all-in-one appliance where
// the operator reconciles the platform (scale a service by patching the CR, since
// the operator re-applies Deployments and would otherwise revert a raw edit).
package operator

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/zaentrum/zaentrum-portal/server/internal/config"
	"github.com/zaentrum/zaentrum-portal/server/internal/k8s"
)

// dns1123 is the allowed shape of a Deployment name. Validating it before we
// interpolate the name into the apiserver URL path makes traversal impossible by
// construction (defense-in-depth; the router + apiserver already block it).
var dns1123 = regexp.MustCompile(`^[a-z0-9]([-a-z0-9.]*[a-z0-9])?$`)

func validName(name string) error {
	if len(name) == 0 || len(name) > 253 || !dns1123.MatchString(name) {
		return fmt.Errorf("invalid service name %q", name)
	}
	return nil
}

// Service is the operator/instances service.
type Service struct {
	k8s        *k8s.Client
	cfg        config.Config
	protected  map[string]bool
	adminStack map[string]bool
	now        func() time.Time // injectable for tests
	token      func() string    // a fresh verify-request token; injectable for tests
}

func New(client *k8s.Client, cfg config.Config) *Service {
	set := func(names []string) map[string]bool {
		out := make(map[string]bool, len(names))
		for _, n := range names {
			out[n] = true
		}
		return out
	}
	return &Service{k8s: client, cfg: cfg, protected: set(cfg.ProtectedNames), adminStack: set(cfg.AdminStack), now: time.Now, token: rand.Text}
}

// Available reports whether instance management is possible (in-cluster).
func (s *Service) Available() bool { return s.k8s.InCluster() }

// ─── DTOs (JSON to the UI) ───────────────────────────────────────────────────

type Instance struct {
	Name            string `json:"name"`
	Image           string `json:"image"`
	DesiredReplicas int    `json:"desiredReplicas"`
	// Replicas is status.replicas: the TOTAL pods this Deployment has, across
	// every ReplicaSet — not the count it asks for, which is DesiredReplicas.
	//
	// It is the field that says whether a rollout is finished. With one replica
	// the default strategy surges (maxSurge 1, maxUnavailable 0), so the new pod
	// is created before the old one goes: for the whole of its startup
	// updatedReplicas is 1, readyReplicas and availableReplicas are 1 — and all
	// three are describing the OLD pod being counted alongside a new one that is
	// still starting. Only replicas tells them apart: it is 2 until the old pod
	// is gone. kubectl rollout status waits on exactly this.
	Replicas          int    `json:"replicas"`
	ReadyReplicas     int    `json:"readyReplicas"`
	UpdatedReplicas   int    `json:"updatedReplicas"`
	AvailableReplicas int    `json:"availableReplicas"`
	Restarts          *int   `json:"restarts"` // null where the pods can't be listed
	Phase             string `json:"phase"`    // ready|progressing|degraded|stopped
	Protected         bool   `json:"protected"`
	// AdminStack: the admin console runs on this workload, so the console
	// keeps at least one replica of it (PORTAL_ADMIN_STACK).
	AdminStack      bool `json:"adminStack"`
	OperatorManaged bool `json:"operatorManaged"`
	// Strategy is how the Deployment replaces its pods: RollingUpdate brings
	// the new pod up before the old one goes, Recreate stops the old first.
	Strategy string `json:"strategy,omitempty"`
	// Group is how an operator has to reason about this workload:
	//   platform — the operator renders it from the chart; it upgrades with it
	//   addon    — deployed alongside, with its own repo, lifecycle and version
	//   other    — running here, claimed by neither; worth seeing precisely
	//              because nothing owns it
	Group string `json:"group"`
	// Reason is why the workload is not healthy, in the words the cluster
	// used. Empty when it is fine.
	Reason     string `json:"reason"`
	AlwaysPull bool   `json:"alwaysPull"` // image re-pulls on restart
	// Addon and Component are the grouping labels an addon's deployment
	// channel stamps (zaentrum.io/addon, zaentrum.io/component). Metadata
	// only: the console uses them to place a workload under its addon, never
	// to select anything.
	Addon     string `json:"addon,omitempty"`
	Component string `json:"component,omitempty"`
	// Generation and ObservedGeneration are what makes a wait exact.
	//
	// The replica counters alone cannot answer "has my rollout started?": for
	// a few seconds after a restart they describe the pods from BEFORE it —
	// ready=1, updated=1, all of it true, all of it about the old pod. A
	// client that waits on them reports success while the thing it asked for
	// has not begun. Generation counts spec changes, ObservedGeneration says
	// which one the Deployment controller has acted on, and a write answers
	// with the generation it produced (see Write), so the two together are a
	// gate the old pods cannot pass.
	Generation         int64 `json:"generation"`
	ObservedGeneration int64 `json:"observedGeneration"`
	// RestartedAt is the rollout-restart stamp on the pod template, empty when
	// there is none. A restart moves it, so a client can also tell ITS restart
	// from one somebody else asked for.
	RestartedAt string `json:"restartedAt"`
}

// Write is what a write to one workload produced: the Deployment generation to
// wait for, and — for a restart — the stamp it wrote.
type Write struct {
	Name        string `json:"name"`
	Generation  int64  `json:"generation"`
	RestartedAt string `json:"restartedAt,omitempty"`
}

// Update is what a write to the platform produced: the version the operator's
// resource now asks for, and the generation that write made.
type Update struct {
	Version    string `json:"version"`
	Generation int64  `json:"generation"`
}

// ErrNoWorkload: this namespace runs no Deployment by that name. Definitive,
// and different in kind from a refusal — the API answers it 404 so a client
// can branch on it instead of parsing a message.
var ErrNoWorkload = errors.New("no such workload")

// ErrAdminStack: the admin console runs on the workload, and the write would
// leave nothing to undo it from — the console refuses it.
var ErrAdminStack = errors.New("the admin console runs on it")

// ErrUpdateChanged: the update on the shelf is no longer the one the caller
// named. The channel moved, or the operator discovered another one since the
// caller looked. Applying it anyway would roll the platform to a version
// nobody asked for, so the write is refused (409) and the caller looks again.
var ErrUpdateChanged = errors.New("the available update changed")

// Grouping labels. They are read, never written, and never used as selectors:
// selectors are immutable, and a label that could move pods would make adding
// it to an already-running addon a breaking change.
const (
	LabelAddon     = "zaentrum.io/addon"
	LabelComponent = "zaentrum.io/component"
)

type Component struct {
	Name  string `json:"name"`
	Ready bool   `json:"ready"`
	Image string `json:"image"`
}

// Install sources a controller can report. They are not a preference: each one
// names a different thing an administrator has to go and do, which is the only
// reason the field exists.
const (
	SourceOLM       = "olm"       // a subscription the cluster's lifecycle manager owns
	SourceManifest  = "manifest"  // the pinned install manifest, applied by whoever holds it
	SourceAppliance = "appliance" // baked into the appliance image; its own update carries it
	SourceUnknown   = "unknown"   // the operator could not tell
)

// Controller is the operator's OWN controller — the process that reconciles
// the CR, not anything the platform runs.
//
// It is reported so that an administrator can see what is in charge and
// whether something newer exists. It is never changed from here: the
// controller lives in its own namespace, outside this portal's permissions,
// and is installed and upgraded outside the product — by OLM, by applying its
// install manifest, or with the appliance. Showing the version and naming the
// path is the product's whole job; performing it is not.
type Controller struct {
	// Image is what the controller pod runs, tag or digest.
	Image string `json:"image,omitempty"`
	// Version is the tag, else the short digest, else "unknown".
	Version string `json:"version,omitempty"`
	// Source is how it was installed: olm | manifest | appliance | unknown.
	Source string `json:"source,omitempty"`
	// AvailableUpdate is a newer version discovered on the channel, "" when
	// there is none or the operator does not look.
	AvailableUpdate string `json:"availableUpdate,omitempty"`
	// ObservedAt is when the operator last looked.
	ObservedAt string `json:"observedAt,omitempty"`
}

type OperatorInfo struct {
	Present         bool        `json:"present"`
	Name            string      `json:"name"`
	Channel         string      `json:"channel"`
	Version         string      `json:"version"`
	UpdateMode      string      `json:"updateMode"`
	Hostname        string      `json:"hostname"`
	Phase           string      `json:"phase"`
	CurrentVersion  string      `json:"currentVersion"`
	AvailableUpdate string      `json:"availableUpdate"`
	Components      []Component `json:"components"`
	// Generation and ObservedGeneration are the same gate the workloads carry,
	// one level up: the spec generation of the operator's resource, and the one
	// its status was written for. A client that changed the platform waits
	// until the operator has reconciled ITS write, not merely until something
	// reports Ready.
	Generation         int64 `json:"generation"`
	ObservedGeneration int64 `json:"observedGeneration"`
	// Controller is the operator's own controller, when the CR reports it.
	// A pointer, and omitted from the JSON when nil, so a client can tell "this
	// operator does not report it" — every operator older than the field —
	// from "reported, and empty". The two need different words on screen.
	Controller *Controller `json:"controller,omitempty"`
	// Verification is the platform checking itself: the run the operator last
	// recorded, whether it runs one at all, and a request still waiting. Set
	// whenever the operator is present — a null result is how "never" is
	// said — and omitted when there is no operator to ask.
	Verification *Verification `json:"verification,omitempty"`
	// Note surfaces a hint when the CR is absent or unreadable (e.g. demo mode).
	Note string `json:"note,omitempty"`
}

// ─── instances (observed) ────────────────────────────────────────────────────

// Instances lists the platform Deployments with folded pod restarts + status.
func (s *Service) Instances(ctx context.Context) ([]Instance, error) {
	deploys, err := s.k8s.ListDeployments(ctx, s.cfg.InstanceSelector)
	if err != nil {
		return nil, err
	}
	pods, err := s.k8s.ListPods(ctx, "")
	counted := err == nil
	if !counted {
		// Pods are best-effort (restart counts); don't fail the whole list.
		pods = nil
	}

	out := make([]Instance, 0, len(deploys))
	for _, d := range deploys {
		var restarts *int
		if counted {
			n := sumRestartsForDeployment(pods, d)
			restarts = &n
		}
		img, pull := primaryContainer(d)
		desired := int(deref(d.Spec.Replicas))
		addon, component := addonLabels(d)
		out = append(out, Instance{
			Name:              d.Metadata.Name,
			Image:             img,
			DesiredReplicas:   desired,
			Replicas:          int(d.Status.Replicas),
			ReadyReplicas:     int(d.Status.ReadyReplicas),
			UpdatedReplicas:   int(d.Status.UpdatedReplicas),
			AvailableReplicas: int(d.Status.AvailableReplicas),
			Restarts:          restarts,
			Phase: phaseWithReason(
				phaseOf(desired, int(d.Status.ReadyReplicas), int(d.Status.UpdatedReplicas)),
				unhealthyReason(pods, d)),
			Protected:          s.protected[d.Metadata.Name],
			AdminStack:         s.adminStack[d.Metadata.Name],
			OperatorManaged:    ownedByZaentrum(d),
			Strategy:           d.Spec.Strategy.Type,
			Group:              groupOf(d),
			Reason:             unhealthyReason(pods, d),
			AlwaysPull:         strings.EqualFold(pull, "Always") || strings.HasSuffix(img, ":latest"),
			Addon:              addon,
			Component:          component,
			Generation:         d.Metadata.Generation,
			ObservedGeneration: d.Status.ObservedGeneration,
			RestartedAt:        d.RestartedAt(),
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// Scale sets a deployment's replica count. Guarded against protected
// (stateful) deployments. When the platform is operator-managed AND this
// deployment is owned by the Zaentrum CR, it patches the CR's spec.replicas map
// (durable — the operator reconciles it); otherwise it scales the Deployment
// directly (the demo/plain-manifest case).
func (s *Service) Scale(ctx context.Context, name string, replicas int) (Write, error) {
	if err := validName(name); err != nil {
		return Write{}, err
	}
	if s.protected[name] {
		return Write{}, fmt.Errorf("%q is a protected (stateful) service and cannot be scaled from here", name)
	}
	if replicas < 0 || replicas > 20 {
		return Write{}, fmt.Errorf("replicas must be between 0 and 20")
	}
	if replicas == 0 && s.adminStack[name] {
		return Write{}, fmt.Errorf("%q keeps at least one replica here — %w, and scaling it to 0 would leave nothing to scale it back up from; stop it through its deployment channel if it must stop", name, ErrAdminStack)
	}
	// One read answers two questions: does this workload exist at all — a
	// caller that names one we do not run gets 404, not a refusal — and who
	// owns it, which decides where the write goes.
	d, err := s.k8s.GetDeployment(ctx, name)
	if err != nil {
		if k8s.IsNotFound(err) {
			return Write{}, fmt.Errorf("%w: %s", ErrNoWorkload, name)
		}
		return Write{}, err
	}
	// Prefer the CR path only when an operator owns THIS deployment (else a raw
	// scale would be reverted by the operator's periodic re-apply).
	if info, _ := s.operatorInfo(ctx); info.Present && ownedByZaentrum(*d) {
		patch := []byte(fmt.Sprintf(`{"spec":{"replicas":{%q:%d}}}`, name, replicas))
		if _, err := s.k8s.PatchResource(ctx, s.cfg.OperatorGroup, s.cfg.OperatorVersion, s.cfg.OperatorPlural, info.Name, patch); err != nil {
			return Write{}, err
		}
		// The Deployment is untouched here: the operator will rewrite it on
		// its next reconcile. Its generation now is therefore a lower bound —
		// it lets a waiter reject a stale status, and the replica count it is
		// waiting for is what actually says the change landed.
		return Write{Name: name, Generation: d.Metadata.Generation, RestartedAt: d.RestartedAt()}, nil
	}
	patched, err := s.k8s.ScaleDeployment(ctx, name, replicas)
	if err != nil {
		if k8s.IsNotFound(err) {
			return Write{}, fmt.Errorf("%w: %s", ErrNoWorkload, name)
		}
		return Write{}, err
	}
	return Write{Name: name, Generation: patched.Metadata.Generation, RestartedAt: patched.RestartedAt()}, nil
}

// Restart rolls a deployment (re-pulling :latest with imagePullPolicy:Always).
// Guarded against protected deployments.
func (s *Service) Restart(ctx context.Context, name string) (Write, error) {
	if err := validName(name); err != nil {
		return Write{}, err
	}
	if s.protected[name] {
		return Write{}, fmt.Errorf("%q is a protected (stateful) service and cannot be restarted from here", name)
	}
	// A rolling restart of the admin stack is safe from here: the console
	// answers from the old pod until the new one is ready, and keeps doing so
	// if it never is. One that recreates its pods stops the old one first.
	if s.adminStack[name] {
		d, err := s.k8s.GetDeployment(ctx, name)
		switch {
		case k8s.IsNotFound(err):
			return Write{}, fmt.Errorf("%w: %s", ErrNoWorkload, name)
		case err != nil:
			return Write{}, err
		case d.Spec.Strategy.Type == "Recreate":
			return Write{}, fmt.Errorf("%q is not restarted from here — %w, and its Deployment recreates its pods: the old one stops before the new one is ready, and a new one that does not come up leaves nothing to answer; restart it through its deployment channel", name, ErrAdminStack)
		}
	}
	d, err := s.k8s.RestartDeployment(ctx, name, s.now().UTC().Format(time.RFC3339))
	if err != nil {
		if k8s.IsNotFound(err) {
			return Write{}, fmt.Errorf("%w: %s", ErrNoWorkload, name)
		}
		return Write{}, err
	}
	// The generation this stamp produced, and the stamp itself: a waiter needs
	// both, because "ready" is true of the pods that were already running.
	return Write{Name: name, Generation: d.Metadata.Generation, RestartedAt: d.RestartedAt()}, nil
}

// ─── operator (desired state via the Zaentrum CR) ───────────────────────────────

// zaentrumList is the minimal decode of a Zaentrum CR collection.
type zaentrumList struct {
	Items []zaentrumCR `json:"items"`
}

type zaentrumCR struct {
	Metadata struct {
		Name       string `json:"name"`
		Generation int64  `json:"generation"`
		// ResourceVersion is what a conditional write names; Annotations
		// carry the verify request.
		ResourceVersion string            `json:"resourceVersion"`
		Annotations     map[string]string `json:"annotations"`
	} `json:"metadata"`
	Spec struct {
		Channel  string `json:"channel"`
		Version  string `json:"version"`
		Hostname string `json:"hostname"`
		Update   struct {
			Mode string `json:"mode"`
		} `json:"update"`
		// Features and Identity are read by the setup checklist (Platform).
		Features struct {
			Pipeline bool `json:"pipeline"`
			GPU      bool `json:"gpu"`
		} `json:"features"`
		Identity struct {
			Mode         string `json:"mode"`
			Issuer       string `json:"issuer"`
			IssuerScheme string `json:"issuerScheme"`
		} `json:"identity"`
		// Verification.Enabled is nil when the spec says nothing — the
		// operator's default, which is on.
		Verification struct {
			Enabled *bool `json:"enabled"`
		} `json:"verification"`
		// Mail and Alerts are kept raw and read on their own (mail.go), so
		// that a mail server this portal cannot read costs the mail page and
		// nothing else.
		Mail   json.RawMessage `json:"mail"`
		Alerts json.RawMessage `json:"alerts"`
	} `json:"spec"`
	Status struct {
		Phase              string `json:"phase"`
		CurrentVersion     string `json:"currentVersion"`
		AvailableUpdate    string `json:"availableUpdate"`
		ObservedGeneration int64  `json:"observedGeneration"`
		Components         []struct {
			Name  string `json:"name"`
			Ready bool   `json:"ready"`
			Image string `json:"image"`
		} `json:"components"`
		// Controller is the operator reporting itself. A pointer: an operator
		// that predates the field writes no `controller` key at all, and that
		// is a different answer from an empty one.
		Controller *struct {
			Image           string `json:"image"`
			Version         string `json:"version"`
			Source          string `json:"source"`
			AvailableUpdate string `json:"availableUpdate"`
			ObservedAt      string `json:"observedAt"`
		} `json:"controller"`
		// Verification is kept raw here and read on its own (verificationOf),
		// so that a record this portal cannot read costs the console that
		// record and nothing else — not the scale, restart and update buttons
		// beside it.
		Verification json.RawMessage `json:"verification"`
		Conditions   []condition     `json:"conditions"`
	} `json:"status"`
}

// condition is a status condition, as much of one as the console reads.
type condition struct {
	Type               string `json:"type"`
	Status             string `json:"status"`
	Reason             string `json:"reason"`
	LastTransitionTime string `json:"lastTransitionTime"`
	// ObservedGeneration is the spec's generation the condition was written
	// for.
	ObservedGeneration int64 `json:"observedGeneration"`
}

// OperatorInfo returns the Zaentrum CR summary, or {Present:false} + a note when the
// CRD/CR is absent (the demo) — never a hard error for that case.
func (s *Service) OperatorInfo(ctx context.Context) (OperatorInfo, error) {
	return s.operatorInfo(ctx)
}

// zaentrum reads the operator's resource — the first Zaentrum in the
// namespace. When there is none to read it answers nil and a note saying why,
// which is never an error: no operator is a way to run the platform.
func (s *Service) zaentrum(ctx context.Context) (*zaentrumCR, string) {
	if !s.k8s.InCluster() {
		return nil, "not running in a cluster"
	}
	raw, err := s.k8s.GetResourceList(ctx, s.cfg.OperatorGroup, s.cfg.OperatorVersion, s.cfg.OperatorPlural)
	if err != nil {
		if k8s.IsNotFound(err) {
			return nil, "no operator detected — managing deployments directly"
		}
		if k8s.IsForbidden(err) {
			return nil, "operator status not readable (insufficient permissions)"
		}
		return nil, "operator status unavailable"
	}
	var list zaentrumList
	if err := json.Unmarshal(raw, &list); err != nil || len(list.Items) == 0 {
		return nil, "no operator instance found"
	}
	return &list.Items[0], ""
}

func (s *Service) operatorInfo(ctx context.Context) (OperatorInfo, error) {
	cr, note := s.zaentrum(ctx)
	if cr == nil {
		return OperatorInfo{Present: false, Note: note}, nil
	}
	it := *cr
	comps := make([]Component, 0, len(it.Status.Components))
	for _, c := range it.Status.Components {
		comps = append(comps, Component{Name: c.Name, Ready: c.Ready, Image: c.Image})
	}
	return OperatorInfo{
		Present:            true,
		Name:               it.Metadata.Name,
		Channel:            it.Spec.Channel,
		Version:            it.Spec.Version,
		UpdateMode:         it.Spec.Update.Mode,
		Hostname:           it.Spec.Hostname,
		Phase:              it.Status.Phase,
		CurrentVersion:     it.Status.CurrentVersion,
		AvailableUpdate:    it.Status.AvailableUpdate,
		Components:         comps,
		Generation:         it.Metadata.Generation,
		ObservedGeneration: it.Status.ObservedGeneration,
		Controller:         controllerOf(it),
		Verification:       verificationOf(it),
	}, nil
}

// controllerOf reads status.controller, and answers nil for every way an
// operator can fail to report one: the field absent (an older operator), or
// present with nothing in it. Both mean "this operator cannot tell you what is
// in charge", and a card rendered from the second would be a row of dashes
// claiming to be information.
//
// What it does fill in is the version, when the controller reported an image
// and no version for it: the tag identifies the build, so deriving it here
// means the console and the CLI do not each have to.
func controllerOf(it zaentrumCR) *Controller {
	c := it.Status.Controller
	if c == nil {
		return nil
	}
	out := Controller{
		Image:           strings.TrimSpace(c.Image),
		Version:         strings.TrimSpace(c.Version),
		Source:          strings.TrimSpace(c.Source),
		AvailableUpdate: strings.TrimSpace(c.AvailableUpdate),
		ObservedAt:      strings.TrimSpace(c.ObservedAt),
	}
	if out == (Controller{}) {
		return nil
	}
	if out.Version == "" {
		out.Version = versionFromImage(out.Image)
	}
	if out.Source == "" {
		out.Source = SourceUnknown
	}
	return &out
}

// versionFromImage names a build the way the operator does: the tag, else the
// head of the digest, else "unknown" — a reference with neither is pulled as
// :latest, which says nothing about which build is running.
func versionFromImage(image string) string {
	image = strings.TrimSpace(image)
	if image == "" {
		return SourceUnknown
	}
	if at := strings.LastIndex(image, "@"); at >= 0 {
		d := image[at+1:]
		if alg, hex, ok := strings.Cut(d, ":"); ok && len(hex) > 12 {
			return alg + ":" + hex[:12]
		}
		if d != "" {
			return d
		}
		return SourceUnknown
	}
	name := image
	if slash := strings.LastIndex(name, "/"); slash >= 0 {
		name = name[slash+1:]
	}
	if _, tag, ok := strings.Cut(name, ":"); ok && tag != "" {
		return tag
	}
	return SourceUnknown
}

// OperatorChange is a write to the operator's resource: each field set is
// changed, each nil one left as it is.
type OperatorChange struct {
	Version    *string
	Channel    *string
	UpdateMode *string
	// Pipeline switches the media pipeline (spec.features.pipeline): the
	// operator starts or stops its workloads.
	Pipeline *bool
}

// SetOperator patches the Zaentrum CR spec (version/channel/update mode, the
// media pipeline). Nil fields are left unchanged. Requires an operator to be
// present. It answers with the version the resource now asks for and the
// generation the patch made, so a caller can wait for the operator to
// reconcile THIS write.
func (s *Service) SetOperator(ctx context.Context, c OperatorChange) (Update, error) {
	info, _ := s.operatorInfo(ctx)
	if !info.Present {
		return Update{}, fmt.Errorf("no operator instance to configure")
	}
	spec := map[string]any{}
	if c.Version != nil {
		spec["version"] = *c.Version
	}
	if c.Channel != nil {
		spec["channel"] = *c.Channel
	}
	if c.UpdateMode != nil {
		spec["update"] = map[string]any{"mode": *c.UpdateMode}
	}
	if c.Pipeline != nil {
		// A merge patch of features.pipeline alone: kafka and gpu stay.
		spec["features"] = map[string]any{"pipeline": *c.Pipeline}
	}
	if len(spec) == 0 {
		return Update{}, fmt.Errorf("nothing to change")
	}
	patch, _ := json.Marshal(map[string]any{"spec": spec})
	return s.patchOperator(ctx, info.Name, patch)
}

// ApplyUpdate pins spec.version to the channel's available update (status.availableUpdate),
// i.e. "update now" — the operator then rolls every service to that tag.
//
// expect, when given, is the update the caller saw when it decided. If the
// operator has since discovered another one — because the channel changed, or
// because a newer release landed — the write is refused with ErrUpdateChanged
// rather than rolling the platform to a version nobody chose.
func (s *Service) ApplyUpdate(ctx context.Context, expect string) (Update, error) {
	info, _ := s.operatorInfo(ctx)
	if !info.Present {
		return Update{}, fmt.Errorf("no operator instance to update")
	}
	if info.AvailableUpdate == "" {
		return Update{}, fmt.Errorf("no update available")
	}
	if expect != "" && expect != info.AvailableUpdate {
		return Update{}, fmt.Errorf("%w: %s is on the %s channel now, not %s",
			ErrUpdateChanged, info.AvailableUpdate, channelOr(info.Channel), expect)
	}
	patch := []byte(fmt.Sprintf(`{"spec":{"version":%q}}`, info.AvailableUpdate))
	return s.patchOperator(ctx, info.Name, patch)
}

// patchOperator applies a patch to the operator's resource and reads back what
// the apiserver made of it.
func (s *Service) patchOperator(ctx context.Context, name string, patch []byte) (Update, error) {
	raw, err := s.k8s.PatchResource(ctx, s.cfg.OperatorGroup, s.cfg.OperatorVersion, s.cfg.OperatorPlural, name, patch)
	if err != nil {
		return Update{}, err
	}
	var cr zaentrumCR
	if err := json.Unmarshal(raw, &cr); err != nil {
		// The write landed; only the answer was unreadable. Say so rather than
		// reporting a failure that did not happen — a caller that retried would
		// be applying it twice.
		return Update{}, nil
	}
	return Update{Version: cr.Spec.Version, Generation: cr.Metadata.Generation}, nil
}

func channelOr(c string) string {
	if strings.TrimSpace(c) == "" {
		return "configured"
	}
	return c
}

// ─── helpers ─────────────────────────────────────────────────────────────────

func deref(p *int32) int32 {
	if p == nil {
		return 0
	}
	return *p
}

func primaryContainer(d k8s.Deployment) (image, pullPolicy string) {
	if len(d.Spec.Template.Spec.Containers) > 0 {
		c := d.Spec.Template.Spec.Containers[0]
		return c.Image, c.ImagePullPolicy
	}
	return "", ""
}

func ownedByZaentrum(d k8s.Deployment) bool {
	for _, o := range d.Metadata.OwnerReferences {
		if o.Kind == "Zaentrum" {
			return true
		}
	}
	return false
}

// unhealthyReason reports why a deployment's pods are not running, taken from
// the container state the cluster itself set.
//
// This exists because "degraded" alone is not actionable. Beta sat in
// ImagePullBackOff for 30 hours across 13 services; the console showed
// "degraded" for every one of them and never said the four words —
// "cannot pull the image" — that point at the fix.
//
// Waiting beats terminated: a container that crashed and is now waiting to be
// restarted reports both, and the waiting reason is the current state.
//
// A pod no node can take has no container to report on: the scheduler says
// so in its PodScheduled condition, and Unschedulable is the reason — the
// transcoder on a cluster with no GPU node sits there for good.
func unhealthyReason(pods []k8s.Pod, d k8s.Deployment) string {
	for _, p := range pods {
		if !podMatches(p, d) {
			continue
		}
		for _, c := range p.Status.Conditions {
			if c.Type == "PodScheduled" && c.Status == "False" && c.Reason == "Unschedulable" {
				return "Unschedulable"
			}
		}
		for _, cs := range p.Status.ContainerStatuses {
			if cs.Ready {
				continue
			}
			if w := cs.State.Waiting; w != nil && w.Reason != "" {
				// ContainerCreating and PodInitializing are the normal path
				// through a rollout, not a fault to report.
				if w.Reason == "ContainerCreating" || w.Reason == "PodInitializing" {
					continue
				}
				return w.Reason
			}
			if t := cs.State.Terminated; t != nil && t.Reason != "" && t.Reason != "Completed" {
				return fmt.Sprintf("%s (exit %d)", t.Reason, t.ExitCode)
			}
		}
	}
	return ""
}

// addonLabels reads the grouping labels. A component label without an addon
// label names nothing — a component is only ever a component OF something.
func addonLabels(d k8s.Deployment) (addon, component string) {
	addon = strings.TrimSpace(d.Metadata.Labels[LabelAddon])
	if addon == "" {
		return "", ""
	}
	return addon, strings.TrimSpace(d.Metadata.Labels[LabelComponent])
}

// groupOf classifies a workload.
//
// Owner references are the authority for "platform": the operator sets them, so
// they cannot drift from what it actually reconciles. Addons have no owner ref
// (nothing owns them — that IS the distinction), so they are identified by
// labels their deployment channel stamps: `zaentrum.io/addon: <addon key>`,
// or the older part-of label the addons kustomization applies,
// `app.kubernetes.io/part-of: <namespace>-addons`.
//
// The part-of suffix is matched rather than the full value because the prefix
// is the namespace — `media-addons` in a namespace named media — and hardcoding
// one would silently classify every addon as "other" in any other install.
func groupOf(d k8s.Deployment) string {
	if ownedByZaentrum(d) {
		return "platform"
	}
	if addon, _ := addonLabels(d); addon != "" {
		return "addon"
	}
	if strings.HasSuffix(d.Metadata.Labels["app.kubernetes.io/part-of"], "-addons") {
		return "addon"
	}
	return "other"
}

// phaseWithReason refuses to call a workload "ready" while one of its pods is
// failing.
//
// This is the exact mechanism that hid a 36-hour outage, reproduced inside the
// console meant to reveal it. During a stuck rollout the counters describe two
// DIFFERENT pods:
//
//	readyReplicas=1    the old pod, still serving, days old
//	updatedReplicas=1  the new pod, in ImagePullBackOff
//
// phaseOf() sees 1/1/1 and says "ready" — every field it looks at is true, and
// the conclusion is false. Beta rendered a green "ready" badge next to
// "ErrImagePull" on the same row.
//
// So the reason is authoritative over the counters: if a pod is broken, the
// deployment is not ready, whatever the arithmetic says.
func phaseWithReason(phase, reason string) string {
	if reason != "" && phase == "ready" {
		return "degraded"
	}
	return phase
}

func phaseOf(desired, ready, updated int) string {
	switch {
	case desired == 0:
		return "stopped"
	case ready >= desired && updated >= desired:
		return "ready"
	case ready == 0:
		return "degraded"
	default:
		return "progressing"
	}
}

// podMatches attributes a pod to a deployment by the deployment's selector
// matchLabels (the correct Kubernetes way — the pod must carry all of them).
func podMatches(p k8s.Pod, d k8s.Deployment) bool {
	sel := d.Spec.Selector.MatchLabels
	if len(sel) == 0 {
		return false
	}
	for k, v := range sel {
		if p.Metadata.Labels[k] != v {
			return false
		}
	}
	return true
}

func sumRestartsForDeployment(pods []k8s.Pod, d k8s.Deployment) int {
	total := 0
	for _, p := range pods {
		if !podMatches(p, d) {
			continue
		}
		for _, cs := range p.Status.ContainerStatuses {
			total += int(cs.RestartCount)
		}
	}
	return total
}
