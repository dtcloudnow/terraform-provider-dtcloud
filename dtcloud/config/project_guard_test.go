package config

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud/internal/dterr"
)

// A create right after a switch must not go out, however recently the
// selection was last checked: a resource built in the wrong project is one
// Terraform loses track of. Reads may lean on a recent check.
func TestGuardChecksEveryChangeAndCachesReads(t *testing.T) {
	var mu sync.Mutex
	selected := "p1"
	var sent []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.URL.Path == "/api/v1/openstack/projects" {
			_ = json.NewEncoder(w).Encode(map[string]any{"lastProjectId": selected, "lastProject": "name-" + selected})
			return
		}
		sent = append(sent, r.Method+" "+r.URL.Path)
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	guard := &projectGuard{
		base: http.DefaultTransport, listURL: server.URL + "/api/v1/openstack/projects?serverId=1",
		headers: http.Header{}, recheck: time.Hour, pin: "p1", verified: time.Now(),
	}
	client := &http.Client{Transport: guard}
	do := func(method string) error {
		req, _ := http.NewRequest(method, server.URL+"/api/v1/openstack/networks", nil)
		resp, err := client.Do(req)
		if err == nil {
			resp.Body.Close()
		}
		return err
	}

	if err := do(http.MethodPost); err != nil {
		t.Fatalf("the first create should go out: %s", err)
	}
	mu.Lock()
	selected = "p2" // the console switches
	mu.Unlock()

	// Within the recheck interval, a read still goes out on the earlier check...
	if err := do(http.MethodGet); err != nil {
		t.Fatalf("a read within the interval should go out: %s", err)
	}
	// ...but a change is checked afresh, and refused.
	err := do(http.MethodPost)
	if err == nil || !strings.Contains(err.Error(), "changed during the run, from p1 to name-p2 (p2)") {
		t.Fatalf("want the create refused for the switch, got %v", err)
	}
	if len(sent) != 2 {
		t.Errorf("want the first create and the read sent, nothing else; sent %v", sent)
	}
}

// A switch landing while a change is in flight cannot be stopped. The answer
// still reaches the caller -- usually the change did land in the pinned project,
// and recording it is what lets the next run find it -- but every request after
// it fails, naming the change and what the API answered.
func TestGuardReportsAChangeCarriedOutDuringASwitch(t *testing.T) {
	var mu sync.Mutex
	selected := "p1"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.URL.Path == "/api/v1/openstack/projects" {
			_ = json.NewEncoder(w).Encode(map[string]any{"lastProjectId": selected, "lastProject": "name-" + selected})
			return
		}
		if r.Method == http.MethodPost {
			// The switch happens while the API works on the create.
			selected = "p2"
		}
		_, _ = w.Write([]byte(`{"id":"net-42"}`))
	}))
	defer server.Close()

	guard := &projectGuard{
		base: http.DefaultTransport, listURL: server.URL + "/api/v1/openstack/projects?serverId=1",
		headers: http.Header{}, recheck: time.Hour, pin: "p1", verified: time.Now(),
	}
	client := &http.Client{Transport: guard}

	req, _ := http.NewRequest(http.MethodPost, server.URL+"/api/v1/openstack/networks", nil)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("the create's answer should reach the caller: %s", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if string(body) != `{"id":"net-42"}` {
		t.Errorf("the answer was altered: %s", body)
	}

	// The wait that follows a create is a read, well inside the recheck interval.
	req, _ = http.NewRequest(http.MethodGet, server.URL+"/api/v1/openstack/networks/net-42/details", nil)
	_, err = client.Do(req)
	if err == nil {
		t.Fatal("a request after a change carried out during a switch went out")
	}
	for _, want := range []string{"while a change was being carried out", "POST /api/v1/openstack/networks", `{"id":"net-42"}`} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("%q missing from: %s", want, err)
		}
	}
}

// The guard's errors quote the API's answer, ids included, and the error
// classifiers match on words. None of them may read a guard error as a missing
// resource -- that would drop it from state -- nor as one worth retrying.
func TestGuardErrorsAreNeverNotFoundBusyOrTransient(t *testing.T) {
	err := &url.Error{Op: "Get", URL: "https://api/x", Err: &dterr.ProjectSwitched{
		Message: "changed ... if it is not found ... 404 ... conflict ... 409 ... bad gateway ... eof"}}
	if dterr.IsNotFound(err) || dterr.IsBusy(err) || dterr.IsTransient(err) {
		t.Errorf("a guard error was classified as not found %v, busy %v or transient %v",
			dterr.IsNotFound(err), dterr.IsBusy(err), dterr.IsTransient(err))
	}
}
