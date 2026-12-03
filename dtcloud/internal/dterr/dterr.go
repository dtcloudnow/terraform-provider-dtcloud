// Package dterr interprets errors coming back from dt-go.
package dterr

import (
	"errors"
	"strings"

	dtgo "github.com/dtcloudnow/dt-go/v26"
)

// IsNotFound reports whether an error means the resource does not exist. It
// only classifies, so a resource deleted outside Terraform can be dropped from
// state. The structured code in the response body is trusted first; the
// message text is the fallback for endpoints that answer in another shape.
func IsNotFound(err error) bool {
	if err == nil || isProjectSwitched(err) {
		return false
	}

	var resp *dtgo.ErrorResponse
	if errors.As(err, &resp) && hasStatusCode(resp.RawBody, 404) {
		return true
	}

	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "not found") ||
		strings.Contains(msg, "404") ||
		strings.Contains(msg, "does not exist") ||
		strings.Contains(msg, "no such") ||
		strings.Contains(msg, "could not be found")
}

// ProjectSwitched is the error a request fails with when the user's project
// moved during the run (see config/project.go). The classifiers above match on
// words, and this message quotes the API, so it is excluded from all of them:
// read as not-found it would drop state, as busy or transient it would retry
// into the wrong project.
type ProjectSwitched struct {
	Message string
}

func (e *ProjectSwitched) Error() string { return e.Message }

func isProjectSwitched(err error) bool {
	var ps *ProjectSwitched
	return errors.As(err, &ps)
}

// hasStatusCode walks a decoded JSON body looking for a numeric "code" equal to
// want. The interesting one is nested and the depth varies between endpoints, so
// the whole tree is searched. A string "code" is ignored.
func hasStatusCode(body any, want float64) bool {
	switch v := body.(type) {
	case map[string]any:
		for key, val := range v {
			if key == "code" {
				if n, ok := val.(float64); ok && n == want {
					return true
				}
			}
			if hasStatusCode(val, want) {
				return true
			}
		}
	case []any:
		for _, item := range v {
			if hasStatusCode(item, want) {
				return true
			}
		}
	}
	return false
}

func IsBusy(err error) bool {
	if err == nil || isProjectSwitched(err) {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "immutable") ||
		strings.Contains(msg, "pending_update") ||
		strings.Contains(msg, "pending_create") ||
		strings.Contains(msg, "pending_delete") ||
		strings.Contains(msg, "conflict") ||
		strings.Contains(msg, "409")
}

// IsTransient reports whether an error looks like the gateway in front of the
// API failing (an HTML page or a gateway status) rather than the API refusing.
// Long waiters retry these instead of giving up.
func IsTransient(err error) bool {
	if err == nil || isProjectSwitched(err) {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "<html") ||
		strings.Contains(msg, "bad gateway") ||
		strings.Contains(msg, "gateway time") ||
		strings.Contains(msg, "service unavailable") ||
		strings.Contains(msg, "request timed out") ||
		strings.Contains(msg, "connection reset") ||
		strings.HasSuffix(msg, "eof")
}
