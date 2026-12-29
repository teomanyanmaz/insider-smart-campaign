package httpapi

import (
	"net/http"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"insider-campaign/internal/dispatch"
)

var (
	messagesMetric = prometheus.NewDesc("campaign_messages",
		"Messages of all approved campaigns, by their current status.", []string{"channel", "status"}, nil)
	requestsMetric = prometheus.NewDesc("campaign_send_requests_total",
		"Finished requests to the provider, by their result.", []string{"channel", "result"}, nil)
	retryingMetric = prometheus.NewDesc("campaign_messages_waiting_for_retry",
		"Queued messages that were already tried.", []string{"channel"}, nil)
	pauseMetric = prometheus.NewDesc("campaign_channel_pause_seconds",
		"How much longer the provider wants no messages on this channel.", []string{"channel"}, nil)
)

// sendingMetrics gives metrics that were already read to Prometheus.
type sendingMetrics []dispatch.Metrics

func (s sendingMetrics) Describe(descriptions chan<- *prometheus.Desc) {
	prometheus.DescribeByCollect(s, descriptions)
}

func (s sendingMetrics) Collect(metrics chan<- prometheus.Metric) {
	gauge := func(description *prometheus.Desc, value float64, labels ...string) {
		metrics <- prometheus.MustNewConstMetric(description, prometheus.GaugeValue, value, labels...)
	}
	for _, m := range s {
		channel := string(m.Channel)
		for status, count := range m.Messages {
			gauge(messagesMetric, float64(count), channel, string(status))
		}
		for result, count := range m.Requests {
			metrics <- prometheus.MustNewConstMetric(requestsMetric, prometheus.CounterValue, float64(count), channel, result)
		}
		gauge(retryingMetric, float64(m.Retrying), channel)
		gauge(pauseMetric, m.Paused.Seconds(), channel)
	}
}

// handleMetrics reads the database on every request, because the workers are other
// processes and counters in memory would start again at 0.
func handleMetrics(live Live) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		metrics, err := live.Store.Metrics(r.Context())
		if err != nil {
			writeCampaignError(w, r, err)
			return
		}
		registry := prometheus.NewRegistry()
		registry.MustRegister(sendingMetrics(metrics))
		promhttp.HandlerFor(registry, promhttp.HandlerOpts{}).ServeHTTP(w, r)
	}
}
