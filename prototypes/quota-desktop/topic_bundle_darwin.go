package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/ownedfile"
	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/runner"
	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/topic"
)

var bundledTopicHelperSHA256 string

func activityTopicExecutor(override string) topic.Executor {
	if override != "" {
		return topic.Executor{HelperPath: override}
	}
	if len(bundledTopicHelperSHA256) != sha256.Size*2 {
		return topic.Executor{}
	}
	pin, err := hex.DecodeString(bundledTopicHelperSHA256)
	if err != nil || hex.EncodeToString(pin) != bundledTopicHelperSHA256 {
		return topic.Executor{}
	}
	executable, err := os.Executable()
	if err != nil || !filepath.IsAbs(executable) {
		return topic.Executor{}
	}
	macOS, err := filepath.EvalSymlinks(filepath.Dir(executable))
	if err != nil {
		return topic.Executor{}
	}
	contents := filepath.Dir(macOS)
	if filepath.Base(macOS) != "MacOS" || filepath.Base(contents) != "Contents" ||
		!strings.HasSuffix(filepath.Base(filepath.Dir(contents)), ".app") {
		return topic.Executor{}
	}
	return topic.Executor{
		HelperPath: filepath.Join(contents, "Helpers", "kagikae-topic-helper"),
		Run:        runVerifiedTopicHelper,
	}
}

func runVerifiedTopicHelper(ctx context.Context, request runner.StdinRequest) (runner.ReadResult, error) {
	const maxHelperSize = 16 << 20
	unavailable := runner.ReadResult{ExitCode: -1}
	if ctx.Err() != nil {
		return unavailable, runner.ErrStdinUnavailable
	}
	file, before, ok := ownedfile.Open(request.Binary, false)
	if !ok {
		return unavailable, runner.ErrStdinUnavailable
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || info.Mode().Perm()&0o100 == 0 || info.Mode().Perm()&0o022 != 0 ||
		before.Size <= 0 || before.Size > maxHelperSize {
		return unavailable, runner.ErrStdinUnavailable
	}
	digest := sha256.New()
	n, err := io.Copy(digest, io.LimitReader(file, maxHelperSize+1))
	if err != nil || n != before.Size || hex.EncodeToString(digest.Sum(nil)) != bundledTopicHelperSHA256 || ctx.Err() != nil {
		return unavailable, runner.ErrStdinUnavailable
	}
	// The loader reopens the executable by pathname. Recheck its stamp before dispatch.
	current, after, ok := ownedfile.Open(request.Binary, false)
	if !ok {
		return unavailable, runner.ErrStdinUnavailable
	}
	_ = current.Close()
	if before != after {
		return unavailable, runner.ErrStdinUnavailable
	}
	return runner.StdinCommand(ctx, request)
}
