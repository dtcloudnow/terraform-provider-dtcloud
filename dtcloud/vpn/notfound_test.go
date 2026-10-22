package vpn_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	dtgo "github.com/dtcloudnow/dt-go/v26"
	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud/internal/dterr"
)

// TestVPNNotFoundIsClassified pins that a missing VPN is recognised as missing
// rather than as a failed request.
//
// The VPN routes pass the network layer's own error through, and it carries no
// numeric code anywhere, so the classification rests on the message text. A
// VPN deleted outside Terraform would otherwise block every plan.
func TestVPNNotFoundIsClassified(t *testing.T) {
	const id = "00000000-0000-0000-0000-000000000000"
	const body = `{"error":{"NeutronError":{"type":"IPsecSiteConnectionNotFound","message":"IPsec site connection ` +
		id + ` could not be found","detail":""}},"code":"SERVER_ERROR"}`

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

	_, _, err = client.VPN.GetVPNDetails(context.Background(), id, nil)
	if err == nil {
		t.Fatal("expected an error from a 404")
	}
	if !dterr.IsNotFound(err) {
		t.Fatalf("a missing VPN was not recognised as missing; the resource would fail a read "+
			"instead of being dropped from state.\nmessage: %s", err)
	}
}
