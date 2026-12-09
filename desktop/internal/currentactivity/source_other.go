//go:build !darwin

package currentactivity

import (
	"context"
	"time"

	"github.com/webkaz-labs/kagikae/desktop/internal/activity"
)

type binding struct{}

func (s *Source) read(context.Context, time.Time, *topicRecords) ([]activity.Event, string, string) {
	return nil, "", "platform_unavailable"
}
