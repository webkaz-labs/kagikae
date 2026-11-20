package cmd

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net"
	"os"
	"slices"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/usagelimit"
)

const (
	quotaHandoffEnv   = "KAE_QUOTA_HANDOFF_SOCKET"
	quotaHandoffLimit = 4096
	quotaHandoffWait  = 250 * time.Millisecond
)

// The native parent keeps this display assignment in memory across children.
// Paths, account credentials and rollout contents are never sent on the socket.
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

func readQuotaHandoff() (quotaHandoff, *net.UnixConn) {
	path := os.Getenv(quotaHandoffEnv)
	if path == "" {
		return nil, nil
	}
	_ = os.Unsetenv(quotaHandoffEnv)
	conn := connectQuotaHandoff(path)
	if conn == nil {
		return nil, nil
	}
	if conn.SetReadDeadline(time.Now().Add(quotaHandoffWait)) != nil {
		_ = conn.Close()
		return nil, nil
	}
	raw, err := io.ReadAll(io.LimitReader(conn, quotaHandoffLimit+1))
	var handoff quotaHandoff
	if err != nil || len(raw) > quotaHandoffLimit || (len(raw) != 0 && json.Unmarshal(raw, &handoff) != nil) {
		_ = conn.Close()
		return nil, nil
	}
	return handoff, conn
}

func (app *App) loadQuotaHandoff() {
	handoff, conn := readQuotaHandoff()
	if conn != nil {
		_ = conn.Close()
		app.quotaHandoff = handoff
	}
}

func writeQuotaHandoff(conn *net.UnixConn, handoff quotaHandoff) {
	defer conn.Close()
	data, err := json.Marshal(handoff)
	if err == nil && len(data) <= quotaHandoffLimit && conn.SetWriteDeadline(time.Now().Add(quotaHandoffWait)) == nil {
		_, _ = conn.Write(data)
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
