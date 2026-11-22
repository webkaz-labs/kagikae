package lunacheck

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	registrationAuthorizationHost = "auth.openai.com"
	registrationResource          = "https://api.openai.com/v1"
	registrationCallbackPath      = "/auth/callback"
	registrationBootstrapClientID = "dynamic_agent_client"
	registrationScopes            = "openid profile email offline_access resource.invoke chatgpt.tokens.use.direct"
	registrationTimeout           = 5 * time.Minute
)

var (
	ErrRegistrationUnavailable = errors.New("Luna registration is unavailable")
	ErrRegistrationDeclined    = errors.New("Luna registration was declined")
	ErrRegistrationSigning     = errors.New("Luna registration requires the macOS app's signed identity")
)

// RegistrationCode carries the one-use authorization proof to the token exchanger.
type RegistrationCode struct {
	code, clientID, redirectURI, verifier, nonce string
	used                                         *atomic.Bool
}

func (RegistrationCode) String() string   { return "Luna registration code (redacted)" }
func (RegistrationCode) GoString() string { return "Luna registration code (redacted)" }

type registrationResult struct {
	proof RegistrationCode
	err   error
}

// PendingRegistration owns one initial authorization attempt.
type PendingRegistration struct {
	ctx         context.Context
	cancel      context.CancelFunc
	authorize   string
	result      chan registrationResult
	stopped     chan struct{}
	storageMu   sync.Mutex
	storageDone chan struct{}
}

func (*PendingRegistration) String() string   { return "Luna pending registration (redacted)" }
func (*PendingRegistration) GoString() string { return "Luna pending registration (redacted)" }

// StartRegistration checks the app's signing identity before starting a local
// callback listener. The caller must close the attempt when abandoning it.
// Keychain access is checked separately when saving the verified grant.
func StartRegistration(ctx context.Context, hostID string) (*PendingRegistration, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !(nativeRegistrationKeychain{}).hasSigningIdentity() {
		return nil, ErrRegistrationSigning
	}
	return startRegistrationListener(ctx, hostID)
}

func startRegistrationListener(ctx context.Context, hostID string) (*PendingRegistration, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !registrationValue(hostID) {
		return nil, ErrRegistrationUnavailable
	}
	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp4", "127.0.0.1:0")
	if err != nil {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		return nil, ErrRegistrationUnavailable
	}

	host := listener.Addr().String()
	callback := &registrationCallback{
		host:  host,
		state: registrationRandom(),
		proof: RegistrationCode{
			redirectURI: (&url.URL{Scheme: "http", Host: host, Path: registrationCallbackPath}).String(),
			verifier:    registrationRandom(),
			nonce:       registrationRandom(),
		},
		result: make(chan registrationResult),
	}
	ctx, cancel := context.WithTimeout(ctx, registrationTimeout)
	pending := &PendingRegistration{
		ctx:       ctx,
		cancel:    cancel,
		authorize: callback.authorizationURL(hostID),
		result:    make(chan registrationResult, 1),
		stopped:   make(chan struct{}),
	}
	callback.active = func() bool { return pending.ctx.Err() == nil }
	callback.stopped = pending.stopped
	server := &http.Server{
		Handler:        callback,
		ReadTimeout:    5 * time.Second,
		WriteTimeout:   5 * time.Second,
		MaxHeaderBytes: 16 << 10,
		ErrorLog:       log.New(io.Discard, "", 0),
	}
	served := make(chan struct{})
	go func() {
		defer close(served)
		_ = server.Serve(listener)
	}()
	go func() {
		select {
		case <-ctx.Done():
		case result := <-callback.result:
			pending.result <- result
			// Let the accepted handler finish writing the browser response.
			drain, cancel := context.WithTimeout(ctx, time.Second)
			_ = server.Shutdown(drain)
			cancel()
		case <-served:
		}
		// Explicitly close the listener even if Serve has yet to register it.
		_ = listener.Close()
		_ = server.Close()
		<-served
		close(pending.stopped)
	}()
	return pending, nil
}

// AuthorizationURL returns the URL for the current browser attempt.
func (p *PendingRegistration) AuthorizationURL() string {
	if p.ctx.Err() != nil {
		return ""
	}
	select {
	case <-p.stopped:
		return ""
	default:
		return p.authorize
	}
}

// Close abandons the attempt and waits for the listener and any committed
// storage operation to finish.
func (p *PendingRegistration) Close() {
	p.cancel()
	<-p.stopped
	p.storageMu.Lock()
	saved := p.storageDone
	p.storageMu.Unlock()
	if saved != nil {
		<-saved
	}
	select {
	case <-p.result:
	default:
	}
}

// Wait returns the proof once, after the listener stops. Callers should
// exchange it immediately using their still-active workflow context.
func (p *PendingRegistration) Wait() (RegistrationCode, error) {
	<-p.stopped
	select {
	case result := <-p.result:
		if err := p.ctx.Err(); err != nil {
			return RegistrationCode{}, err
		}
		return result.proof, result.err
	default:
		if err := p.ctx.Err(); err != nil {
			return RegistrationCode{}, err
		}
		return RegistrationCode{}, ErrRegistrationUnavailable
	}
}

type registrationCallback struct {
	host    string
	state   string
	proof   RegistrationCode
	active  func() bool
	used    atomic.Bool
	result  chan registrationResult
	stopped <-chan struct{}
}

func (c *registrationCallback) authorizationURL(hostID string) string {
	challenge := sha256.Sum256([]byte(c.proof.verifier))
	query := url.Values{
		"client_id":             {registrationBootstrapClientID},
		"agent_name_hint":       {appName},
		"ext_agent_host_id":     {hostID},
		"response_type":         {"code"},
		"redirect_uri":          {c.proof.redirectURI},
		"scope":                 {registrationScopes},
		"resource":              {registrationResource},
		"state":                 {c.state},
		"nonce":                 {c.proof.nonce},
		"code_challenge_method": {"S256"},
		"code_challenge":        {base64.RawURLEncoding.EncodeToString(challenge[:])},
	}
	return (&url.URL{
		Scheme: "https", Host: registrationAuthorizationHost,
		Path: "/api/accounts/authorize", RawQuery: query.Encode(),
	}).String()
}

func (c *registrationCallback) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	if r.Method != http.MethodGet || r.ContentLength != 0 || r.Host != c.host || r.URL.IsAbs() ||
		r.URL.Host != "" || r.URL.EscapedPath() != registrationCallbackPath {
		http.Error(w, "Not found.", http.StatusNotFound)
		return
	}
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || !singleRegistrationValues(query) ||
		subtle.ConstantTimeCompare([]byte(query.Get("state")), []byte(c.state)) != 1 {
		http.Error(w, "Invalid authorization response.", http.StatusBadRequest)
		return
	}
	if !c.active() || !c.used.CompareAndSwap(false, true) {
		http.Error(w, "Authorization attempt is closed.", http.StatusGone)
		return
	}

	result := registrationResult{}
	clientID, code := query.Get("client_id"), query.Get("code")
	switch {
	case query.Get("error") == "access_denied":
		result.err = ErrRegistrationDeclined
	case query.Has("error") || !registrationValue(code) || !validIssuedClientID(clientID):
		result.err = ErrRegistrationUnavailable
	default:
		result.proof = c.proof
		result.proof.clientID = clientID
		result.proof.code = code
		result.proof.used = new(atomic.Bool)
	}

	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if result.err != nil {
		http.Error(w, "Authorization did not complete. Return to kagikae.", http.StatusBadRequest)
	} else {
		_, _ = io.WriteString(w, "Return to kagikae to finish connecting.")
	}
	select {
	case c.result <- result:
	case <-c.stopped:
	}
}

func singleRegistrationValues(query url.Values) bool {
	for _, values := range query {
		if len(values) != 1 {
			return false
		}
	}
	return true
}

func registrationValue(value string) bool {
	return len(value) <= 4096 && validOpaqueValue(value)
}

func validIssuedClientID(value string) bool {
	return value != registrationBootstrapClientID && registrationValue(value)
}

func validOpaqueValue(value string) bool {
	return value != "" && !strings.ContainsFunc(value, func(r rune) bool {
		return r < '!' || r > '~'
	})
}

func registrationRandom() string {
	var value [32]byte
	_, _ = rand.Read(value[:])
	return base64.RawURLEncoding.EncodeToString(value[:])
}
