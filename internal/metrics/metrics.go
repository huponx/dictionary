// Package metrics counts the background tasks of dictionary-worker. The calls of the API are counted by the shared
// metrics of gocommon (grpc_server_*). Labels: the task type is a constant of the code, the result is ok or error.
package metrics

import (
	"context"
	"time"

	"github.com/huponx/gocommon/tasks"
	"github.com/prometheus/client_golang/prometheus"
)

// Results of a task.
const (
	ResultOK    = "ok"
	ResultError = "error"
)

var (
	tasksTotal = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "dictionary_tasks_total", Help: "Tasks run by the worker, by task type and result (ok, error).",
	}, []string{"type", "result"})
	taskSeconds = prometheus.NewHistogramVec(prometheus.HistogramOpts{
		Name: "dictionary_task_duration_seconds", Help: "Time a task took, by task type.", Buckets: []float64{.1, .5, 1, 5, 15, 60, 300},
	}, []string{"type"})
)

// Collectors are the collectors to give to gocommon's metrics.NewRegistry.
func Collectors() []prometheus.Collector { return []prometheus.Collector{tasksTotal, taskSeconds} }

// Task wraps a handler of tasks.Run so every run of the task of `typ` is counted and timed.
func Task(typ string, h tasks.Handler) tasks.Handler {
	return func(ctx context.Context) (any, error) {
		start := time.Now()
		res, err := h(ctx)
		result := ResultOK
		if err != nil {
			result = ResultError
		}
		tasksTotal.WithLabelValues(typ, result).Inc()
		taskSeconds.WithLabelValues(typ).Observe(time.Since(start).Seconds())
		return res, err
	}
}
