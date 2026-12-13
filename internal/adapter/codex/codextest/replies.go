// Package codextest holds Codex App Server replies that tests in more than one
// package fake, so the codex adapter's schema test validates the same text the
// other fakes send (docs/VALIDATION.md § Report schema checks).
package codextest

const (
	// RunningHelloFormat is a running server's initialize result; it takes the
	// server version.
	RunningHelloFormat = `{"userAgent":"kagikae-terminal/%s (fixture)"}`
	// RunningAuthStatusFormat is a running server's getAuthStatus result; it
	// takes the access token.
	RunningAuthStatusFormat = `{"authMethod":"chatgpt","authToken":%q,"requiresOpenaiAuth":true}`
)
