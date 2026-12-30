package app

import (
	"slices"
	"testing"

	"github.com/benalexb/zappaz-go/internal/config"
	"github.com/benalexb/zappaz-go/internal/wa"
)

// TestServerJobs: a job that is not in the list never runs, and nothing else says so.
func TestServerJobs(t *testing.T) {
	names := func(cfg *config.Config) (out []string) {
		for _, job := range serverJobs(cfg, nil, nil, nil, &wa.Engine{}, func() bool { return true }) {
			out = append(out, job.Name)
		}
		return out
	}
	want := []string{"remove-messages", "update-profile-picture", "remove-oauth", "delete-expired-auth-sessions", "repair-session-status", "remove-uploads"}
	if got := names(&config.Config{}); !slices.Equal(got, want) {
		t.Fatalf("jobs %v", got)
	}
	days := 7
	if got := names(&config.Config{WebhookLogRetentionDays: &days}); !slices.Contains(got, "remove-webhook-logs") {
		t.Fatalf("jobs %v", got)
	}
}
