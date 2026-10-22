package router_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	dtgo "github.com/dtcloudnow/dt-go/v26"
	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud/internal/dterr"
)

// TestRouterNotFoundIsClassified: a missing router must be recognised as
// missing. These endpoints carry no numeric code, so the text decides; getting
// it wrong would block every plan after an outside delete. The bodies are
// copied from the API and run through the real SDK.
func TestRouterNotFoundIsClassified(t *testing.T) {
	const id = "00000000-0000-0000-0000-000000000000"

	bodies := map[string]string{
		"router":  `{"error":{"NeutronError":{"type":"RouterNotFound","message":"Router ` + id + ` could not be found","detail":""}},"code":"SERVER_ERROR"}`,
		"network": `{"error":{"NeutronError":{"type":"NetworkNotFound","message":"Network ` + id + ` could not be found","detail":""}},"code":"SERVER_ERROR"}`,
	}

	for name, body := range bodies {
		t.Run(name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusNotFound)
				_, _ = w.Write([]byte(body))
			}))
			defer server.Close()

			client, err := dtgo.New(http.DefaultClient,
				dtgo.SetApiKey("test-access-key", "test-secret-key"),
				dtgo.SetBaseURL(server.URL))
			if err != nil {
				t.Fatalf("building the client: %s", err)
			}
			client.ServerId = "1"

			_, _, err = client.Router.GetRouterDetails(context.Background(), id, nil)
			if err == nil {
				t.Fatal("expected an error from a 404")
			}
			if !dterr.IsNotFound(err) {
				t.Fatalf("a missing router was not recognised as missing; the resource would fail a "+
					"read instead of being dropped from state.\nmessage: %s", err)
			}
		})
	}
}
