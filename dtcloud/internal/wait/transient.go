package wait

import (
	"context"
	"time"

	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud/internal/dterr"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/retry"
)

// MaxTransientMisses is how many failed reads in a row a waiter tolerates when
// they look like the gateway in front of the API failing (dterr.IsTransient).
const MaxTransientMisses = 5

// transientMiss is what a waiter reports for a read the gateway failed.
const transientMiss = "transient"

// ForState runs conf.WaitForStateContext, but a read that fails the way a
// gateway hiccup does counts as still pending, up to MaxTransientMisses in a
// row. Only the reads are repeated, never the request the waiter follows.
func ForState(ctx context.Context, conf *retry.StateChangeConf) (interface{}, error) {
	if len(conf.Pending) > 0 {
		conf.Refresh = tolerateTransient(conf.Pending[0], conf.Refresh)
	}
	return conf.WaitForStateContext(ctx)
}

func tolerateTransient(pending string, refresh retry.StateRefreshFunc) retry.StateRefreshFunc {
	misses := 0
	return func() (interface{}, string, error) {
		res, state, err := refresh()
		if err == nil {
			misses = 0
		} else if dterr.IsTransient(err) && misses < MaxTransientMisses {
			misses++
			return transientMiss, pending, nil
		}
		return res, state, err
	}
}

// Retry is retry.RetryContext with the same tolerance as ForState: a
// non-retryable error that looks like a gateway hiccup is retried, up to
// MaxTransientMisses in a row.
func Retry(ctx context.Context, timeout time.Duration, f retry.RetryFunc) error {
	return retry.RetryContext(ctx, timeout, retryTransient(f))
}

func retryTransient(f retry.RetryFunc) retry.RetryFunc {
	misses := 0
	return func() *retry.RetryError {
		rerr := f()
		if rerr == nil || rerr.Retryable {
			misses = 0
			return rerr
		}
		if dterr.IsTransient(rerr.Err) && misses < MaxTransientMisses {
			misses++
			return retry.RetryableError(rerr.Err)
		}
		return rerr
	}
}
