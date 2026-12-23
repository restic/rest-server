package restserver

import (
	"strings"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/restic/rest-server/quota"
	"github.com/restic/rest-server/repo"
)

var metricLabelList = []string{"user", "repo", "type"}

var metricBlobWriteTotal = prometheus.NewCounterVec(
	prometheus.CounterOpts{
		Name: "rest_server_blob_write_total",
		Help: "Total number of blobs written",
	},
	metricLabelList,
)

var metricBlobWriteBytesTotal = prometheus.NewCounterVec(
	prometheus.CounterOpts{
		Name: "rest_server_blob_write_bytes_total",
		Help: "Total number of bytes written to blobs",
	},
	metricLabelList,
)

var metricBlobReadTotal = prometheus.NewCounterVec(
	prometheus.CounterOpts{
		Name: "rest_server_blob_read_total",
		Help: "Total number of blobs read",
	},
	metricLabelList,
)

var metricBlobReadBytesTotal = prometheus.NewCounterVec(
	prometheus.CounterOpts{
		Name: "rest_server_blob_read_bytes_total",
		Help: "Total number of bytes read from blobs",
	},
	metricLabelList,
)

var metricBlobDeleteTotal = prometheus.NewCounterVec(
	prometheus.CounterOpts{
		Name: "rest_server_blob_delete_total",
		Help: "Total number of blobs deleted",
	},
	metricLabelList,
)

var metricBlobDeleteBytesTotal = prometheus.NewCounterVec(
	prometheus.CounterOpts{
		Name: "rest_server_blob_delete_bytes_total",
		Help: "Total number of bytes of blobs deleted",
	},
	metricLabelList,
)

var metricUserQuotaUsedBytes = prometheus.NewGaugeVec(
	prometheus.GaugeOpts{
		Name: "rest_server_user_quota_used_bytes",
		Help: "Current space used in bytes by user",
	},
	[]string{"user"},
)

var metricUserQuotaLimitBytes = prometheus.NewGaugeVec(
	prometheus.GaugeOpts{
		Name: "rest_server_user_quota_limit_bytes",
		Help: "Quota limit in bytes for user (0 = no limit)",
	},
	[]string{"user"},
)

var metricRepoQuotaUsedBytes = prometheus.NewGaugeVec(
	prometheus.GaugeOpts{
		Name: "rest_server_repo_quota_used_bytes",
		Help: "Current space used in bytes by repo",
	},
	[]string{"repo"},
)

var metricRepoQuotaLimitBytes = prometheus.NewGaugeVec(
	prometheus.GaugeOpts{
		Name: "rest_server_repo_quota_limit_bytes",
		Help: "Quota limit in bytes for repo (0 = no limit)",
	},
	[]string{"repo"},
)

// updateQuotaMetrics is the MetricsHook for quota.MultiManager.
// It refreshes all per-user and per-repo quota Prometheus gauges.
func updateQuotaMetrics(userStats, repoStats map[string]quota.SubjectQuota) {
	for user, sq := range userStats {
		metricUserQuotaUsedBytes.WithLabelValues(user).Set(float64(sq.Used()))
		metricUserQuotaLimitBytes.WithLabelValues(user).Set(float64(sq.Limit))
	}
	for r, sq := range repoStats {
		metricRepoQuotaUsedBytes.WithLabelValues(r).Set(float64(sq.Used()))
		metricRepoQuotaLimitBytes.WithLabelValues(r).Set(float64(sq.Limit))
	}
}

// makeBlobMetricFunc creates a metrics callback function that increments the
// Prometheus metrics.
func makeBlobMetricFunc(username string, folderPath []string) repo.BlobMetricFunc {
	var f repo.BlobMetricFunc = func(objectType string, operation repo.BlobOperation, nBytes uint64) {
		labels := prometheus.Labels{
			"user": username,
			"repo": strings.Join(folderPath, "/"),
			"type": objectType,
		}
		switch operation {
		case repo.BlobRead:
			metricBlobReadTotal.With(labels).Inc()
			metricBlobReadBytesTotal.With(labels).Add(float64(nBytes))
		case repo.BlobWrite:
			metricBlobWriteTotal.With(labels).Inc()
			metricBlobWriteBytesTotal.With(labels).Add(float64(nBytes))
		case repo.BlobDelete:
			metricBlobDeleteTotal.With(labels).Inc()
			metricBlobDeleteBytesTotal.With(labels).Add(float64(nBytes))
		}
	}
	return f
}

func init() {
	// These are always initialized, but only updated if Config.Prometheus is set
	prometheus.MustRegister(metricBlobWriteTotal)
	prometheus.MustRegister(metricBlobWriteBytesTotal)
	prometheus.MustRegister(metricBlobReadTotal)
	prometheus.MustRegister(metricBlobReadBytesTotal)
	prometheus.MustRegister(metricBlobDeleteTotal)
	prometheus.MustRegister(metricBlobDeleteBytesTotal)
	prometheus.MustRegister(metricUserQuotaUsedBytes)
	prometheus.MustRegister(metricUserQuotaLimitBytes)
	prometheus.MustRegister(metricRepoQuotaUsedBytes)
	prometheus.MustRegister(metricRepoQuotaLimitBytes)
}
