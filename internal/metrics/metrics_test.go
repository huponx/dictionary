package metrics

import (
	"context"
	"errors"
	"testing"

	"github.com/prometheus/client_golang/prometheus/testutil"
)

func TestTaskCountsTheResult(t *testing.T) {
	ok := Task("t1", func(context.Context) (any, error) { return nil, nil })
	bad := Task("t1", func(context.Context) (any, error) { return nil, errors.New("x") })
	_, _ = ok(context.Background())
	_, _ = bad(context.Background())
	_, _ = bad(context.Background())
	if n := testutil.ToFloat64(tasksTotal.WithLabelValues("t1", ResultOK)); n != 1 {
		t.Errorf("ok = %v", n)
	}
	if n := testutil.ToFloat64(tasksTotal.WithLabelValues("t1", ResultError)); n != 2 {
		t.Errorf("error = %v", n)
	}
}
