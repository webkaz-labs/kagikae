package main

import (
	"context"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/bundlehelper"
	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/runner"
	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/topic"
)

var bundledTopicHelperSHA256 string

func activityTopicExecutor(override string, japanese bool) topic.Executor {
	if override != "" {
		return topic.Executor{HelperPath: override, English: !japanese}
	}
	if !bundlehelper.ValidPin(bundledTopicHelperSHA256) {
		return topic.Executor{}
	}
	helper, err := bundlehelper.Resolve("kagikae-topic-helper", nil)
	if err != nil {
		return topic.Executor{}
	}
	return topic.Executor{
		HelperPath: helper,
		Run:        runVerifiedTopicHelper,
		English:    !japanese,
	}
}

func runVerifiedTopicHelper(ctx context.Context, request runner.StdinRequest) (runner.ReadResult, error) {
	if _, err := bundlehelper.Verify(ctx, request.Binary, bundledTopicHelperSHA256); err != nil {
		return runner.ReadResult{ExitCode: -1}, runner.ErrStdinUnavailable
	}
	request.IsolateCaller = true
	return runner.StdinCommand(ctx, request)
}
