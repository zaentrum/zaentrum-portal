package operator

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/zaentrum/zaentrum-portal/server/internal/alerts"
	"github.com/zaentrum/zaentrum-portal/server/internal/k8s"
)

// Storage.
//
// The operator measures the platform's volumes and says what it found in
// status.storage and the condition StorageMeasured, and is asked to measure by
// an annotation on the platform's resource (spec/portal/operations.md, section
// Storage). portal-api reads the one and writes the other; it measures nothing
// itself.

// The volumes' names in status.storage, and as the storage page and the
// alerts call them.
const (
	volumeLibrary   = "media"
	volumeDatabases = "postgres-data"
	volumeBackups   = "backups"
)

var volumeWords = map[string]string{
	volumeLibrary: "library", volumeDatabases: "databases", volumeBackups: "backups", "kafka": "event broker",
}

// databaseOrder is the order the databases are listed in: the catalog's, the
// apps', the identity provider's and the portal's, by their keys.
var databaseOrder = []string{"katalog", "chino", "keycloak", "portal"}

// databaseWords are what the storage page and a terminal call them.
var databaseWords = map[string]string{"katalog": "catalog", "chino": "apps", "keycloak": "identity", "portal": "portal"}

// Disk is one disk: a volume, or the volumes that share a filesystem id. The
// figures of a disk are one volume's, the last measured: what is free on it is
// free for all of them, and is never added up.
type Disk struct {
	// Volume is the disk as a terminal shows it: its volume, or “one disk: …”.
	Volume string `json:"volume"`
	// Names and Claims are its volumes, as status.storage has them.
	Names  []string `json:"names"`
	Claims []string `json:"claims"`
	// RequestBytes is what the claim asks for, of a volume alone on its disk.
	RequestBytes *int64     `json:"requestBytes"`
	SizeBytes    *int64     `json:"sizeBytes"`
	FreeBytes    *int64     `json:"freeBytes"`
	Filesystem   string     `json:"filesystem"`
	MeasuredAt   *time.Time `json:"measuredAt"`
	// ListedBytes is the size to list: the filesystem's, or where it was not
	// measured what the claim asks for. Measured is how long ago it was
	// measured, or that it was not.
	ListedBytes *int64 `json:"listedBytes"`
	Measured    string `json:"measured"`
}

// Database is one platform database and its size. Name is its key, as
// status.storage has it, and Label what it is called.
type Database struct {
	Name  string `json:"name"`
	Label string `json:"label"`
	Bytes int64  `json:"bytes"`
}

// Storage is what the operator says of the platform's storage.
type Storage struct {
	Volumes []Disk `json:"volumes"`
	// Databases is empty with external databases, and until they were measured.
	Databases []Database `json:"databases"`
	// Request is the measuring answered last.
	Request string `json:"request"`
	// MeasuringError is why the last measuring failed, "" where it did not.
	MeasuringError string `json:"measuringError"`
	// FullPercent is spec.alerts.volumeFullPercent: from how full a volume is
	// critical.
	FullPercent int `json:"volumeFullPercent"`

	// LibraryUsed is what is used on the library's disk, nil where it is not
	// measured; Beside what the databases and the backups take of it, where
	// they are on that disk.
	LibraryUsed *int64 `json:"-"`
	Beside      int64  `json:"-"`
}

type storageVolume struct {
	Name         string     `json:"name"`
	Claim        string     `json:"claim"`
	RequestBytes *int64     `json:"requestBytes"`
	SizeBytes    *int64     `json:"sizeBytes"`
	FreeBytes    *int64     `json:"freeBytes"`
	Filesystem   string     `json:"filesystem"`
	MeasuredAt   *time.Time `json:"measuredAt"`
}

// storageCR is the resource as far as the storage routes read it.
type storageCR struct {
	Metadata struct {
		Name string `json:"name"`
	} `json:"metadata"`
	Spec struct {
		Databases struct {
			Mode string `json:"mode"`
		} `json:"databases"`
		Alerts json.RawMessage `json:"alerts"`
	} `json:"spec"`
	Status struct {
		Conditions []struct {
			Type    string `json:"type"`
			Status  string `json:"status"`
			Reason  string `json:"reason"`
			Message string `json:"message"`
		} `json:"conditions"`
		Backup struct {
			Sets []struct {
				Bytes int64 `json:"bytes"`
			} `json:"sets"`
		} `json:"backup"`
		Storage struct {
			Request   string          `json:"request"`
			Volumes   []storageVolume `json:"volumes"`
			Databases []Database      `json:"databases"`
		} `json:"storage"`
	} `json:"status"`
}

// storageCR reads the platform's resource, the first Zaentrum in the
// namespace. ErrNoResource when there is none; any other error is an
// UnreadError.
func (s *Service) storageCR(ctx context.Context) (*storageCR, error) {
	if !s.k8s.InCluster() {
		return nil, ErrNoResource
	}
	raw, err := s.k8s.GetResourceList(ctx, s.cfg.OperatorGroup, s.cfg.OperatorVersion, s.cfg.OperatorPlural)
	switch {
	case k8s.IsNotFound(err):
		return nil, ErrNoResource
	case err != nil:
		return nil, &UnreadError{err}
	}
	var list struct {
		Items []storageCR `json:"items"`
	}
	if err := json.Unmarshal(raw, &list); err != nil {
		return nil, &UnreadError{fmt.Errorf("decode the Zaentrum resources: %w", err)}
	}
	if len(list.Items) == 0 {
		return nil, ErrNoResource
	}
	return &list.Items[0], nil
}

// Storage reads the platform's storage as the operator last measured it.
func (s *Service) Storage(ctx context.Context, now time.Time) (*Storage, error) {
	cr, err := s.storageCR(ctx)
	if err != nil {
		return nil, err
	}
	st := cr.Status.Storage
	out := &Storage{Volumes: disksOf(st.Volumes, now), Databases: []Database{}, Request: st.Request}
	var spec AlertSpec
	if !isNull(cr.Spec.Alerts) && json.Unmarshal(cr.Spec.Alerts, &spec) != nil {
		spec = AlertSpec{}
	}
	out.FullPercent = alerts.VolumeFullPercent.Of(spec.VolumeFullPercent)
	for _, c := range cr.Status.Conditions {
		if c.Type == "StorageMeasured" && c.Status == "False" && c.Reason == "Failed" {
			out.MeasuringError = c.Message
		}
	}
	if cr.Spec.Databases.Mode != "external" {
		out.Databases = append(out.Databases, st.Databases...)
		slices.SortStableFunc(out.Databases, func(a, b Database) int { return databaseRank(a.Name) - databaseRank(b.Name) })
		for i := range out.Databases {
			db := &out.Databases[i]
			if db.Label = databaseWords[db.Name]; db.Label == "" {
				db.Label = db.Name
			}
		}
	}
	for _, d := range out.Volumes {
		if !slices.Contains(d.Names, volumeLibrary) || d.SizeBytes == nil || d.FreeBytes == nil {
			continue
		}
		used := max(*d.SizeBytes-*d.FreeBytes, 0)
		out.LibraryUsed = &used
		if slices.Contains(d.Names, volumeDatabases) {
			for _, db := range out.Databases {
				out.Beside += db.Bytes
			}
		}
		if slices.Contains(d.Names, volumeBackups) {
			for _, set := range cr.Status.Backup.Sets {
				out.Beside += set.Bytes
			}
		}
	}
	return out, nil
}

func databaseRank(name string) int {
	if i := slices.Index(databaseOrder, name); i >= 0 {
		return i
	}
	return len(databaseOrder)
}

// disksOf joins the volumes by their filesystem id, in the order of the first
// of each. A volume without an id joins no other.
func disksOf(volumes []storageVolume, now time.Time) []Disk {
	out := []Disk{}
	at := map[string]int{}
	for _, v := range volumes {
		fs := strings.TrimSpace(v.Filesystem)
		i, joined := at[fs]
		if fs == "" || !joined {
			i = len(out)
			if fs != "" {
				at[fs] = i
			}
			out = append(out, Disk{Filesystem: fs, RequestBytes: v.RequestBytes})
		} else {
			out[i].RequestBytes = nil
		}
		d := &out[i]
		d.Names, d.Claims = append(d.Names, v.Name), append(d.Claims, v.Claim)
		if v.MeasuredAt != nil && v.SizeBytes != nil && (d.MeasuredAt == nil || v.MeasuredAt.After(*d.MeasuredAt)) {
			d.SizeBytes, d.FreeBytes, d.MeasuredAt = v.SizeBytes, v.FreeBytes, v.MeasuredAt
		}
	}
	for i := range out {
		d := &out[i]
		words := make([]string, len(d.Names))
		for j, name := range d.Names {
			if words[j] = volumeWords[name]; words[j] == "" {
				words[j] = name
			}
		}
		d.Volume = strings.Join(words, ", ")
		if len(words) > 1 {
			d.Volume = "one disk: " + d.Volume
		}
		d.ListedBytes, d.Measured = d.SizeBytes, "not measured"
		if d.SizeBytes == nil {
			d.ListedBytes = d.RequestBytes
		} else {
			d.Measured = ago(now.Sub(*d.MeasuredAt))
		}
	}
	return out
}

// ago is how long ago, in its largest whole unit: “45 seconds ago”, “1 day
// ago”.
func ago(d time.Duration) string {
	d = max(d, 0)
	n, unit := int64(d/(24*time.Hour)), "day"
	switch {
	case d < time.Minute:
		n, unit = int64(d/time.Second), "second"
	case d < time.Hour:
		n, unit = int64(d/time.Minute), "minute"
	case d < 24*time.Hour:
		n, unit = int64(d/time.Hour), "hour"
	}
	return alerts.Count(n, unit) + " ago"
}

// RequestMeasuring has the operator measure every volume now, and answers the
// request's value. Each request has a value of its own: the figures it answers
// with were taken after it was made.
func (s *Service) RequestMeasuring(ctx context.Context) (string, error) {
	cr, err := s.storageCR(ctx)
	if err != nil {
		return "", err
	}
	if err := validName(cr.Metadata.Name); err != nil {
		return "", err
	}
	request := s.token()
	patch, err := json.Marshal(map[string]any{"metadata": map[string]any{
		"annotations": map[string]string{AnnotationStorageRequest: request}}})
	if err != nil {
		return "", err
	}
	// One annotation of its own, merged: nothing else of the resource is
	// written, so nothing that changed meanwhile is lost.
	if _, err := s.k8s.PatchResource(ctx, s.cfg.OperatorGroup, s.cfg.OperatorVersion, s.cfg.OperatorPlural, cr.Metadata.Name, patch); err != nil {
		return "", err
	}
	return request, nil
}
