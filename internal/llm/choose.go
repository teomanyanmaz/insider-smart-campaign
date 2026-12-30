package llm

import (
	"strings"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2/option"

	"insider-campaign/internal/campaign"
)

// Store saves what the AI made.
type Store interface {
	campaign.DraftStore
	campaign.TextStore
}

// Choose connects Claude, with the mock AI for calls that fail. Without a key
// there is only the mock AI. The source says which one is asked first.
func Choose(key string, db Store, options ...option.RequestOption) (*campaign.Drafter, *campaign.Writer, campaign.Source) {
	mock := Mock{Delay: 40 * time.Millisecond}
	key = strings.TrimSpace(key)
	if key == "" {
		return campaign.NewDrafter(mock, campaign.SourceMock, db), campaign.NewWriter(mock, campaign.SourceMock, db), campaign.SourceMock
	}
	claude := NewClaude(key, options...)
	return campaign.NewDrafter(claude, campaign.SourceClaude, db).WithFallback(mock),
		campaign.NewWriter(claude, campaign.SourceClaude, db).WithFallback(mock), campaign.SourceClaude
}
