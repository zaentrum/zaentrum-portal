package alerts

import (
	"strconv"
	"time"
)

// Watched is one of the five as the alerts page shows it under what is
// watched: its setting, and what the status says at the moment.
type Watched struct {
	Kind string `json:"kind"`
	// Setting is the threshold, nil for the update's alert, which has none.
	Setting *Setting `json:"setting"`
	// When is the sentence of the column when, the threshold in it; empty
	// where the threshold could not be read.
	When string `json:"when"`
	Now  Now    `json:"now"`
}

// Setting is a threshold's value and its range.
type Setting struct {
	Value int `json:"value"`
	Least int `json:"least"`
	Most  int `json:"most"`
}

// Now is what the status says at the moment: a state for each sentence of
// the column now, the values it names, and the sentence.
type Now struct {
	State   string         `json:"state"`
	Values  map[string]any `json:"values,omitempty"`
	Message string         `json:"message,omitempty"`
}

// The states of now.
const (
	NowReady            = "ready"
	NowNotReady         = "not-ready"
	NowFullest          = "fullest"
	NowNotMeasured      = "not-measured"
	NowEnds             = "ends"
	NowNoCertificate    = "no-certificate"
	NowUnreadable       = "unreadable"
	NowNewest           = "newest"
	NowNoBackup         = "no-backup"
	NowBackupsOff       = "backups-off"
	NowExternal         = "external"
	NowNoVolume         = "no-volume"
	NowRuns             = "runs"
	NowOperatorOlder    = "operator-older"
	NowNotLearned       = "not-learned"
	NowStatusUnreadable = "status-unreadable"
)

func setting(r Range, v int) *Setting { return &Setting{Value: v, Least: r.Least, Most: r.Most} }

// Watch says, for each of the five, what is watched and what the status
// says at now.
func Watch(now time.Time, f Facts, s Settings) []Watched {
	out := []Watched{
		{Kind: PartNotReady, Setting: setting(PartNotReadyMinutes, s.PartNotReadyMinutes), Now: partsNow(f)},
		{Kind: VolumeFull, Setting: setting(VolumeFullPercent, s.VolumeFullPercent), Now: volumesNow(f)},
		{Kind: CertificateEnds, Setting: setting(CertificateDays, s.CertificateDays), Now: certificateNow(f)},
		{Kind: NoGoodBackup, Setting: setting(BackupAgeDays, s.BackupAgeDays), Now: backupsNow(f)},
		{Kind: UpdateFailed, Now: Now{State: NowRuns, Values: map[string]any{"version": f.Version}, Message: clean(f.Version) + " runs"}},
	}
	for i := range out {
		out[i].When = whenOf(out[i].Kind, out[i].Setting)
		if f.Unread[out[i].Kind] {
			out[i].Now = statusUnreadable
		}
	}
	return out
}

// statusUnreadable is now where the status cannot be read.
var statusUnreadable = Now{State: NowStatusUnreadable, Message: "couldn't load"}

// whenOf is the sentence of the column when.
func whenOf(kind string, s *Setting) string {
	if kind == UpdateFailed {
		return "when a rollout gives up, or the check after an update fails"
	}
	if s == nil {
		return ""
	}
	n := int64(s.Value)
	switch kind {
	case PartNotReady:
		return "for " + Count(n, "minute")
	case VolumeFull:
		return "at " + strconv.Itoa(s.Value) + " % full"
	case CertificateEnds:
		return "within " + Count(n, "day")
	case NoGoodBackup:
		return "for " + Count(n, "day") + ", or when the last one failed"
	}
	return ""
}

// Unwatched are the five where the status cannot be read: none has a
// setting that could be read, and each says the status cannot be read.
func Unwatched() []Watched {
	out := make([]Watched, 0, len(Kinds))
	for _, k := range Kinds {
		out = append(out, Watched{Kind: k, When: whenOf(k, nil), Now: statusUnreadable})
	}
	return out
}

func partsNow(f Facts) Now {
	switch f.Since {
	case Older:
		return Now{State: NowOperatorOlder, Message: "not watched: update the operator, which says since when a part is not ready"}
	case Unlearned:
		return Now{State: NowNotLearned, Message: "not watched: whether the operator says since when a part is not ready could not be learned"}
	}
	ready, notReady := 0, 0
	for _, p := range f.Parts {
		switch {
		case p.Ready:
			ready++
		case p.NotReadySince != nil:
			notReady++
		}
	}
	if notReady > 0 {
		verb := " are not ready"
		if notReady == 1 {
			verb = " is not ready"
		}
		return Now{State: NowNotReady, Values: map[string]any{"parts": notReady}, Message: Count(int64(notReady), "part") + verb}
	}
	verb := " are ready"
	if ready == 1 {
		verb = " is ready"
	}
	return Now{State: NowReady, Values: map[string]any{"parts": ready}, Message: "all " + Count(int64(ready), "part") + verb}
}

func volumesNow(f Facts) Now {
	if !f.Measured {
		return Now{State: NowOperatorOlder, Message: "not watched: update the operator, which measures the volumes"}
	}
	fullest := int64(-1)
	for _, v := range f.Volumes {
		if v.measured() {
			fullest = max(fullest, percentOf(v))
		}
	}
	if fullest < 0 {
		return Now{State: NowNotMeasured, Message: "not measured yet"}
	}
	return Now{State: NowFullest, Values: map[string]any{"percent": fullest}, Message: "the fullest is at " + strconv.FormatInt(fullest, 10) + " %"}
}

func certificateNow(f Facts) Now {
	switch {
	case f.Since == Older:
		return Now{State: NowOperatorOlder, Message: "not watched: update the operator, which reads when the certificate ends"}
	case !f.TLS:
		return Now{State: NowNoCertificate, Message: "not watched: the platform serves no certificate of its own"}
	case f.NotAfter == nil:
		return Now{State: NowUnreadable, Message: "not watched: the platform's certificate cannot be read"}
	}
	return Now{State: NowEnds, Values: map[string]any{"notAfter": f.NotAfter.UTC()}, Message: "it ends on " + When(*f.NotAfter)}
}

func backupsNow(f Facts) Now {
	switch {
	case f.External:
		return Now{State: NowExternal, Message: "not watched: the databases are not the platform's"}
	case f.BackupsOff:
		return Now{State: NowBackupsOff, Message: "not watched: backups are off"}
	case f.Backup != nil && f.Backup.Reason == "Disabled":
		return Now{State: NowNoVolume, Message: "not watched: the databases are not on a volume of their own yet"}
	case f.LastSuccess != nil:
		return Now{State: NowNewest, Values: map[string]any{"at": f.LastSuccess.UTC()}, Message: "the newest is from " + When(*f.LastSuccess)}
	}
	return Now{State: NowNoBackup, Message: "no backup yet"}
}
