package wait

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/retry"
)

var errGateway = errors.New("GET /openstack/loadbalancers/x/details: 502 <html><h1>502 Bad Gateway</h1></html>")

// reads answers each poll from script: an error, or the state to report.
func reads(script ...interface{}) (retry.StateRefreshFunc, *int) {
	calls := 0
	return func() (interface{}, string, error) {
		step := script[min(calls, len(script)-1)]
		calls++
		if err, ok := step.(error); ok {
			return nil, "", err
		}
		return step, step.(string), nil
	}, &calls
}

func waitFor(refresh retry.StateRefreshFunc) error {
	_, err := ForState(context.Background(), &retry.StateChangeConf{
		Pending: []string{"pending"},
		Target:  []string{"done"},
		Refresh: refresh,
		Timeout: time.Minute, MinTimeout: time.Millisecond, PollInterval: time.Millisecond,
	})
	return err
}

func gateway(n int) []interface{} {
	out := make([]interface{}, n)
	for i := range out {
		out[i] = errGateway
	}
	return out
}

func TestForStateRidesOutGatewayErrors(t *testing.T) {
	script := append([]interface{}{"pending"}, gateway(MaxTransientMisses)...)
	refresh, _ := reads(append(script, "done")...)
	if err := waitFor(refresh); err != nil {
		t.Fatalf("%d gateway errors in a row ended the wait: %s", MaxTransientMisses, err)
	}
}

func TestForStateCountsOnlyErrorsInARow(t *testing.T) {
	script := append(gateway(MaxTransientMisses), "pending")
	script = append(script, gateway(MaxTransientMisses)...)
	refresh, _ := reads(append(script, "done")...)
	if err := waitFor(refresh); err != nil {
		t.Fatalf("a good read did not reset the count: %s", err)
	}
}

func TestForStateGivesUpOnAnOutage(t *testing.T) {
	refresh, calls := reads(gateway(MaxTransientMisses + 1)...)
	if err := waitFor(refresh); !errors.Is(err, errGateway) {
		t.Fatalf("got %v, want the gateway error", err)
	}
	if *calls != MaxTransientMisses+1 {
		t.Fatalf("read %d times, want %d", *calls, MaxTransientMisses+1)
	}
}

func TestForStateStopsOnOtherErrors(t *testing.T) {
	refused := errors.New("403 forbidden")
	refresh, calls := reads(refused)
	if err := waitFor(refresh); !errors.Is(err, refused) || *calls != 1 {
		t.Fatalf("got %v after %d reads, want the error after 1", err, *calls)
	}
}

func TestRetryRetriesGatewayErrors(t *testing.T) {
	results := []*retry.RetryError{
		retry.NonRetryableError(errGateway),
		retry.RetryableError(errors.New("not yet")), // a good read resets the count
	}
	for i := 0; i < MaxTransientMisses+1; i++ {
		results = append(results, retry.NonRetryableError(errGateway))
	}
	calls := 0
	f := retryTransient(func() *retry.RetryError { calls++; return results[calls-1] })

	for i := range results {
		got := f()
		last := i == len(results)-1
		if got.Retryable == last {
			t.Fatalf("call %d: retryable %v, want %v", i+1, got.Retryable, !last)
		}
	}
	if got := retryTransient(func() *retry.RetryError { return retry.NonRetryableError(errors.New("403")) })(); got.Retryable {
		t.Fatal("a refusal was retried")
	}
}
