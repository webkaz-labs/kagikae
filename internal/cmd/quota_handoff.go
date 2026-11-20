package cmd

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"slices"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/usagelimit"
)

const (
	quotaHandoffEnv   = "KAE_QUOTA_SWITCH_HANDOFF"
	quotaHandoffLimit = 4096
	quotaHandoffWait  = 50 * time.Millisecond
)

// The native parent keeps this display assignment in memory across children.
// Paths, account credentials and rollout contents are never sent on the pipe.
type quotaHandoff map[string]quotaHandoffReceipt

type quotaHandoffReceipt struct {
	Account    string    `json:"account"`
	CapturedAt time.Time `json:"captured_at"`
	File       string    `json:"file"`
	Version    int64     `json:"version"`
	Start      int64     `json:"start"`
	Record     string    `json:"record"`
	Expires    time.Time `json:"expires"`
}

func readQuotaHandoff() (quotaHandoff, bool) {
	if os.Getenv(quotaHandoffEnv) != "1" {
		return nil, false
	}
	defer os.Unsetenv(quotaHandoffEnv)
	f := openQuotaHandoffPipe(3, false)
	if f == nil {
		return nil, false
	}
	defer f.Close()
	ready := openQuotaHandoffPipe(5, true)
	if ready == nil {
		return nil, false
	}
	if !sendQuotaHandoffReady(ready) || f.SetReadDeadline(time.Now().Add(quotaHandoffWait)) != nil {
		return nil, false
	}
	raw, err := io.ReadAll(io.LimitReader(f, quotaHandoffLimit+1))
	var handoff quotaHandoff
	if err != nil || len(raw) > quotaHandoffLimit || json.Unmarshal(raw, &handoff) != nil {
		return nil, true
	}
	return handoff, true
}

func sendQuotaHandoffReady(f *os.File) bool {
	defer f.Close()
	if f.SetWriteDeadline(time.Now().Add(quotaHandoffWait)) != nil {
		return false
	}
	hello := binary.BigEndian.AppendUint64([]byte{1}, uint64(os.Getpid()))
	_, err := f.Write(hello)
	return err == nil
}

func writeQuotaHandoff(f *os.File, handoff quotaHandoff) {
	data, err := json.Marshal(handoff)
	if err == nil && len(data) <= quotaHandoffLimit {
		if f.SetWriteDeadline(time.Now().Add(quotaHandoffWait)) == nil {
			_, _ = f.Write(data)
		}
	}
}

func quotaPathDigest(path string) string {
	digest := sha256.Sum256([]byte(path))
	return hex.EncodeToString(digest[:])
}

func (r quotaHandoffReceipt) valid(now time.Time, captured []account.Account) bool {
	return !r.CapturedAt.IsZero() && r.Start <= r.Version &&
		len(r.Record) == sha256.Size*2 && len(r.File) == sha256.Size*2 &&
		r.Expires.After(now) && r.Expires.Sub(now) <= usageReadingTTL &&
		slices.ContainsFunc(captured, func(a account.Account) bool {
			return a.Tool == constants.ToolCodex && a.Name == r.Account && a.CapturedAt.Equal(r.CapturedAt)
		})
}

func (r quotaHandoffReceipt) previousOwner(reading usagelimit.Reading) sharedUsageOwner {
	if r.Account == "" || r.File != quotaPathDigest(reading.Path) {
		return sharedUsageOwner{}
	}
	record := quotaRecordDigest(reading.Record)
	if record == "" || record != r.Record {
		return sharedUsageOwner{ignoreCacheVersion: record != "" && r.Version == reading.ModTime.UnixNano()}
	}
	return sharedUsageOwner{
		file: reading.Path, account: r.Account, modTime: time.Unix(0, r.Version),
		record: reading.Record, windows: usagelimit.Normalize(reading.Windows), handoffStart: time.Unix(0, r.Start),
	}
}

// Capture the pre-switch record separately from the legacy per-account cache.
// That cache may already have a newer provider response for its display owner.
func (app *App) rememberQuotaHandoff(ctx context.Context, captured []account.Account, keys *credentialKeys, ad adapter.Adapter, home usageHome, reading usagelimit.Reading, creator *adapter.ResidentAccount, cache *usageCache) {
	record := quotaRecordDigest(reading.Record)
	if record == "" {
		return
	}
	now := app.Now()
	homeID := quotaPathDigest(home.path)
	previous := app.quotaHandoff[homeID]
	if !previous.valid(now, captured) {
		previous = quotaHandoffReceipt{}
	}
	priorOwner := previous.previousOwner(reading)
	owner := home.accountForReading(reading, priorOwner, cache)
	tool := constants.ToolCodex
	index := slices.IndexFunc(captured, func(a account.Account) bool { return a.Tool == tool && a.Name == owner })
	if index < 0 || captured[index].CapturedAt.IsZero() || keys.vetoes(ctx, ad, toolAccount{tool, owner}, creator) {
		return
	}
	version := reading.ModTime.UnixNano()
	start := version
	if priorOwner.account != "" {
		start = min(start, previous.Start)
	}
	app.nextQuotaHandoff[homeID] = quotaHandoffReceipt{
		Account: owner, CapturedAt: captured[index].CapturedAt, File: quotaPathDigest(reading.Path),
		Version: version, Start: start, Record: record, Expires: now.Add(usageReadingTTL),
	}
}
