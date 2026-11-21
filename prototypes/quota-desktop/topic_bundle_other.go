//go:build !darwin

package main

import "github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/topic"

func activityTopicExecutor(override string) topic.Executor {
	return topic.Executor{HelperPath: override}
}
