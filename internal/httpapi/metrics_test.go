package httpapi

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"insider-campaign/internal/campaign"
	"insider-campaign/internal/dispatch"
)

func TestMetricsResponse(t *testing.T) {
	sms := dispatch.NewMetrics(campaign.ChannelSMS)
	sms.Messages[dispatch.StatusSent] = 12
	sms.Requests["server_error"] = 3
	sms.Retrying = 2
	sms.Paused = 1500 * time.Millisecond
	live := &fakeLive{metrics: []dispatch.Metrics{sms, dispatch.NewMetrics(campaign.ChannelEmail)}}

	rec := sendTo(Campaigns{Live: Live{Store: live}}, "GET", "/metrics", "")
	if rec.Code != 200 || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/plain") {
		t.Errorf("got %d %s", rec.Code, rec.Header().Get("Content-Type"))
	}
	for _, want := range []string{
		"# TYPE campaign_messages gauge",
		`campaign_messages{channel="sms",status="sent"} 12`,
		`campaign_messages{channel="email",status="unknown"} 0`,
		"# TYPE campaign_send_requests_total counter",
		`campaign_send_requests_total{channel="sms",result="server_error"} 3`,
		`campaign_send_requests_total{channel="email",result="accepted"} 0`,
		`campaign_messages_waiting_for_retry{channel="sms"} 2`,
		`campaign_channel_pause_seconds{channel="sms"} 1.5`,
		`campaign_channel_pause_seconds{channel="email"} 0`,
	} {
		if !strings.Contains(rec.Body.String(), want+"\n") {
			t.Errorf("no line %q in\n%s", want, rec.Body)
		}
	}
}

func TestMetricsErrors(t *testing.T) {
	tests := []struct {
		name, method string
		err          error
		status       int
	}{
		{"slow database", "GET", context.DeadlineExceeded, 503},
		{"database error", "GET", errors.New("secret-host refused"), 500},
		{"wrong method", "POST", nil, 405},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			rec := sendTo(Campaigns{Live: Live{Store: &fakeLive{err: test.err}}}, test.method, "/metrics", "")
			if rec.Code != test.status || strings.Contains(rec.Body.String(), "secret") {
				t.Errorf("got %d %s, want %d", rec.Code, rec.Body, test.status)
			}
		})
	}
}
