//go:build !darwin

package currentactivity

import (
	"context"
	"time"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/activity"
)

type binding struct{}

func (s *Source) read(context.Context, time.Time) ([]activity.Event, string, string) {
	return nil, "", "platform_unavailable"
}
