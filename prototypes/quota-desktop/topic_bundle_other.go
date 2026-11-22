//go:build !darwin

package main

import "github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/topic"

func activityTopicExecutor(override string, japanese bool) topic.Executor {
	return topic.Executor{HelperPath: override, English: !japanese}
}
