package api

import (
	"context"
	"errors"
	"log"
	"net/http"
	"strconv"

	"github.com/zaentrum/zaentrum-portal/server/internal/k8s"
	"github.com/zaentrum/zaentrum-portal/server/internal/katalog"
	"github.com/zaentrum/zaentrum-portal/server/internal/operator"
)

// ─── storage ─────────────────────────────────────────────────────────────────
//
// The volumes as the operator measured them (package operator, storage.go), and
// what the library takes as the catalog adds it up (spec/portal/operations.md,
// section Storage).
//
//	GET  /storage          admin  the volumes, the databases, the library, the largest titles
//	POST /storage/measure  admin  asks the operator to measure every volume now
//
// The catalog is asked with the admin's own sign-in, never as portal-api, one
// question at a time, and its answer is given again for a minute
// (storagelibrary.go). GET takes limit and offset for the titles; a further
// page (an offset above 0) asks the catalog for its titles alone, which adds
// nothing up, and is refused where the catalog does not answer. With
// library=no it doesn't ask the catalog at all, as a page or a command that
// waits for a measuring does.

var (
	refuseStorageNotRunByOperator = refusal{Error: "storage_not_run_by_operator", Message: "This platform is not run by the operator, so its volumes cannot be measured from here."}
	refuseStorageMayNotChange     = refusal{Error: "storage_write_forbidden", Message: "The portal is not allowed to have the volumes measured. Update the operator, which gives the portal that right."}
	refuseStorageCatalog          = refusal{Error: "storage_catalog_unanswered", Message: libraryUnanswered}
)

// libraryUnanswered is libraryError: the catalog did not answer, or has no
// such query yet.
const libraryUnanswered = "The catalog did not answer, so the library's figures are missing."

// The page of the largest titles, as the catalog takes it.
const (
	largestDefault = 50
	largestMost    = 200
)

// librarySums are the library's figures.
type librarySums struct {
	PackagesBytes  int64 `json:"packagesBytes"`
	OriginalsBytes int64 `json:"originalsBytes"`
	ExtrasBytes    int64 `json:"extrasBytes"`
	Titles         int   `json:"titles"`
	Unsized        int   `json:"unsized"`
}

// storageAnswer is GET /storage.
type storageAnswer struct {
	// Available: the platform is run by the operator, so there are volumes;
	// Reason says why not.
	Available bool   `json:"available"`
	Reason    string `json:"reason,omitempty"`
	operator.Storage
	Library *librarySums           `json:"library"`
	Largest []katalog.StorageTitle `json:"largest"`
	// OtherBytes is what is used on the library's disk and is none of the
	// three, nor a database or a backup; nil where the disk or the library is
	// not known.
	OtherBytes   *int64 `json:"otherBytes"`
	LibraryError string `json:"libraryError,omitempty"`
}

// pageNumber reads limit or offset as the catalog takes them: nothing is
// refused.
func pageNumber(text string, least, most, otherwise int) int {
	n, err := strconv.Atoi(text)
	if err != nil || n < least || n > most {
		return otherwise
	}
	return n
}

// getStorage handles GET /storage.
func (a *API) getStorage(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	out := storageAnswer{Available: true,
		Storage: operator.Storage{Volumes: []operator.Disk{}, Databases: []operator.Database{}},
		Largest: []katalog.StorageTitle{}}

	var (
		st  *operator.Storage
		err = operator.ErrNoResource
	)
	if a.op != nil {
		st, err = a.op.Storage(r.Context(), a.clock())
	}
	switch {
	case errors.Is(err, operator.ErrNoResource):
		out.Available, out.Reason = false, "no-operator"
	case err != nil:
		log.Printf("storage: the platform's resource could not be read: %v", err)
		status, f := unreadable(err)
		refuse(w, status, f)
		return
	default:
		out.Storage = *st
	}

	if q.Get("library") != "no" {
		limit := pageNumber(q.Get("limit"), 1, largestMost, largestDefault)
		offset := pageNumber(q.Get("offset"), 0, 1<<31-1, 0)
		// A further page the catalog does not answer is refused: an empty one
		// would be taken for the last, and whoever reads every page would end
		// there.
		if !a.addLibrary(r, &out, limit, offset) && offset > 0 {
			refuse(w, http.StatusBadGateway, refuseStorageCatalog)
			return
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// addLibrary asks the catalog, with the admin's own sign-in, for the largest
// titles and on a first page for the sums, and works out everything else. A
// catalog that does not answer leaves the rest of the answer as it is; false
// says so.
func (a *API) addLibrary(r *http.Request, out *storageAnswer, limit, offset int) bool {
	if a.katalog == nil {
		out.LibraryError = libraryUnanswered
		return false
	}
	sums := offset == 0
	lib, err := a.library.read(r.Context(), libraryPage{limit, offset}, a.clock, func() (katalog.LibraryStorage, error) {
		// Others may wait for this answer: it is not given up where the one
		// who asked first leaves. The catalog's call has its own limit.
		lib, err := a.katalog.LibraryStorage(context.WithoutCancel(r.Context()), r.Header.Get("Authorization"), limit, offset, sums)
		if err != nil {
			log.Printf("storage: the catalog did not add up the library: %v", err)
		}
		return lib, err
	})
	if err != nil {
		out.LibraryError = libraryUnanswered
		return false
	}
	out.Largest = lib.Largest
	if !sums {
		return true
	}
	out.Library = &librarySums{PackagesBytes: lib.PackagesBytes, OriginalsBytes: lib.OriginalsBytes,
		ExtrasBytes: lib.ExtrasBytes, Titles: lib.Titles, Unsized: lib.Unsized}
	if out.LibraryUsed != nil {
		other := max(*out.LibraryUsed-out.Beside-lib.PackagesBytes-lib.OriginalsBytes-lib.ExtrasBytes, 0)
		out.OtherBytes = &other
	}
	return true
}

// measureStorage handles POST /storage/measure: 202 with the request's value,
// or the refusal; either way the log says who asked.
func (a *API) measureStorage(w http.ResponseWriter, r *http.Request) {
	var (
		request string
		err     = operator.ErrNoResource
	)
	if a.op != nil {
		request, err = a.op.RequestMeasuring(r.Context())
	}
	if err != nil {
		status, f := measureRefusal(err)
		log.Printf("storage: %s (%s) asked for a measuring of the volumes: not asked, %s: %v", requester(r), caller(r), f.Error, err)
		refuse(w, status, f)
		return
	}
	log.Printf("storage: %s (%s) asked for a measuring of the volumes: request %s", requester(r), caller(r), request)
	writeJSON(w, http.StatusAccepted, map[string]any{"request": request})
}

func measureRefusal(err error) (int, refusal) {
	var unread *operator.UnreadError
	switch {
	case errors.As(err, &unread):
		return unreadable(err)
	case errors.Is(err, operator.ErrNoResource), k8s.IsNotFound(err):
		return http.StatusConflict, refuseStorageNotRunByOperator
	case k8s.IsForbidden(err):
		return http.StatusServiceUnavailable, refuseStorageMayNotChange.with(err.Error())
	}
	return http.StatusBadGateway, refuseClusterFailed.with(err.Error())
}
