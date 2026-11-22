package lunacheck

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestRegistrationAuthorizationRequest(t *testing.T) {
	callback := registrationFixture()
	authorizationURL, err := url.Parse(callback.authorizationURL("urn:fixture:host&instance=alt"))
	if err != nil {
		t.Fatalf("parse authorization URL: %v", err)
	}
	if authorizationURL.Scheme != "https" || authorizationURL.Host != "auth.openai.com" ||
		authorizationURL.Path != "/api/accounts/authorize" || authorizationURL.Fragment != "" {
		t.Fatal("authorization URL destination differs from the provider contract")
	}
	challenge := sha256.Sum256([]byte(callback.proof.verifier))
	want := url.Values{
		"agent_name_hint":       {"kagikae"},
		"client_id":             {"dynamic_agent_client"},
		"code_challenge":        {base64.RawURLEncoding.EncodeToString(challenge[:])},
		"code_challenge_method": {"S256"},
		"ext_agent_host_id":     {"urn:fixture:host&instance=alt"},
		"nonce":                 {callback.proof.nonce},
		"redirect_uri":          {"http://127.0.0.1:50123/auth/callback"},
		"resource":              {"https://api.openai.com/v1"},
		"response_type":         {"code"},
		"scope":                 {"openid profile email offline_access resource.invoke chatgpt.tokens.use.direct"},
		"state":                 {callback.state},
	}
	if !reflect.DeepEqual(authorizationURL.Query(), want) {
		t.Fatal("authorization request parameters differ from the provider contract")
	}
	other := registrationFixture()
	seen := map[string]bool{}
	for _, value := range []string{callback.state, callback.proof.nonce, callback.proof.verifier, other.state, other.proof.nonce, other.proof.verifier} {
		raw, err := base64.RawURLEncoding.DecodeString(value)
		if err != nil || len(raw) != 32 || seen[value] {
			t.Fatal("authorization attempt reused or malformed random proof material")
		}
		seen[value] = true
	}
}

func TestRegistrationCallbackBindsProofOnce(t *testing.T) {
	callback := registrationFixture()
	path := "/auth/callback?state=" + callback.state + "&code=fixture-code&client_id=oaiapp_fixture"
	for _, tc := range []struct {
		name, method, target, host string
		want                       int
	}{
		{"foreign authority", http.MethodGet, path, "localhost:50123", http.StatusNotFound},
		{"absolute authority", http.MethodGet, "http://example.invalid" + path, callback.host, http.StatusNotFound},
		{"wrong path", http.MethodGet, "/callback?" + strings.SplitN(path, "?", 2)[1], callback.host, http.StatusNotFound},
		{"escaped path", http.MethodGet, "/auth/%63allback?" + strings.SplitN(path, "?", 2)[1], callback.host, http.StatusNotFound},
		{"wrong method", http.MethodPost, path, callback.host, http.StatusNotFound},
		{"wrong state", http.MethodGet, strings.Replace(path, callback.state, "unrelated", 1), callback.host, http.StatusBadRequest},
		{"duplicate state", http.MethodGet, path + "&state=" + callback.state, callback.host, http.StatusBadRequest},
		{"duplicate code", http.MethodGet, path + "&%63ode=other", callback.host, http.StatusBadRequest},
		{"duplicate client ID", http.MethodGet, path + "&client_id=other", callback.host, http.StatusBadRequest},
		{"malformed encoding", http.MethodGet, path + "&scope=%zz", callback.host, http.StatusBadRequest},
		{"valid", http.MethodGet, path + "&scope=ignored", callback.host, http.StatusOK},
		{"replay", http.MethodGet, path, callback.host, http.StatusGone},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assertRegistrationCallback(t, callback, tc.method, tc.target, tc.host, tc.want)
			if tc.name != "valid" {
				select {
				case <-callback.result:
					t.Fatal("rejected callback produced an exchange result")
				default:
				}
				return
			}
			select {
			case result := <-callback.result:
				if result.err != nil || result.proof.code != "fixture-code" || result.proof.clientID != "oaiapp_fixture" ||
					result.proof.redirectURI != callback.proof.redirectURI ||
					result.proof.verifier != callback.proof.verifier || result.proof.nonce != callback.proof.nonce {
					t.Fatal("accepted callback lost its registration binding")
				}
				formatted := fmt.Sprintf("%v %+v %#v", result.proof, result.proof, result.proof)
				if strings.Contains(formatted, result.proof.code) || strings.Contains(formatted, result.proof.verifier) {
					t.Fatal("registration proof was exposed through formatting")
				}
			default:
				t.Fatal("valid callback did not produce an exchange result")
			}
		})
	}
}

func TestRegistrationRejectsIncompleteAndDeclinedCallbacks(t *testing.T) {
	for _, tc := range []struct {
		name, query string
		want        error
	}{
		{"decline overrides supplied code", "error=access_denied&error_description=fixture-secret&code=fixture-code&client_id=oaiapp_fixture", ErrRegistrationDeclined},
		{"missing issued ID", "code=fixture-code", ErrRegistrationUnavailable},
		{"bootstrap ID", "code=fixture-code&client_id=dynamic_agent_client", ErrRegistrationUnavailable},
		{"missing code", "client_id=oaiapp_fixture", ErrRegistrationUnavailable},
		{"bad code shape", "code=fixture%0Acode&client_id=oaiapp_fixture", ErrRegistrationUnavailable},
		{"unknown provider error", "error=fixture-secret&code=fixture-code&client_id=oaiapp_fixture", ErrRegistrationUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			callback := registrationFixture()
			target := "/auth/callback?state=" + callback.state + "&" + tc.query
			assertRegistrationCallback(t, callback, http.MethodGet, target, callback.host, http.StatusBadRequest)
			select {
			case result := <-callback.result:
				if !errors.Is(result.err, tc.want) || result.proof != (RegistrationCode{}) {
					t.Fatal("unsuccessful callback returned exchange data or the wrong result")
				}
			default:
				t.Fatal("matched callback did not resolve the attempt")
			}
		})
	}
}

func TestRegistrationWaitDiscardsCanceledOrExpiredProof(t *testing.T) {
	for _, tc := range []struct {
		name string
		stop func(*PendingRegistration, context.CancelFunc)
		want error
	}{
		{"context cancellation", func(_ *PendingRegistration, cancel context.CancelFunc) { cancel() }, context.Canceled},
		{"close", func(p *PendingRegistration, _ context.CancelFunc) { p.Close() }, context.Canceled},
		{"expiry", func(p *PendingRegistration, _ context.CancelFunc) {
			var cancel context.CancelFunc
			p.ctx, cancel = context.WithDeadline(p.ctx, time.Time{})
			cancel()
		}, context.DeadlineExceeded},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			pending := &PendingRegistration{
				ctx: ctx, cancel: cancel,
				result: make(chan registrationResult, 1), stopped: make(chan struct{}),
			}
			pending.result <- registrationResult{proof: RegistrationCode{code: "fixture-code"}}
			close(pending.stopped)
			tc.stop(pending, cancel)
			proof, err := pending.Wait()
			if !errors.Is(err, tc.want) || proof != (RegistrationCode{}) {
				t.Fatal("inactive registration returned exchange data or the wrong result")
			}
		})
	}
}

func registrationFixture() *registrationCallback {
	return &registrationCallback{
		host: "127.0.0.1:50123", state: registrationRandom(),
		proof: RegistrationCode{
			redirectURI: "http://127.0.0.1:50123/auth/callback",
			verifier:    registrationRandom(),
			nonce:       registrationRandom(),
		},
		active: func() bool { return true },
		result: make(chan registrationResult, 1),
	}
}

func assertRegistrationCallback(t *testing.T, callback *registrationCallback, method, target, host string, want int) {
	t.Helper()
	request := httptest.NewRequest(method, target, nil)
	request.Host = host
	response := httptest.NewRecorder()
	callback.ServeHTTP(response, request)
	if response.Code != want {
		t.Fatalf("callback returned HTTP %d, want %d", response.Code, want)
	}
	if response.Header().Get("Cache-Control") != "no-store" || response.Header().Get("Referrer-Policy") != "no-referrer" {
		t.Fatal("callback response did not disable storage and referrers")
	}
	for _, sensitive := range []string{callback.state, "fixture-secret", "fixture-code", "oaiapp_fixture"} {
		if strings.Contains(response.Body.String(), sensitive) {
			t.Fatal("callback response echoed sensitive input")
		}
	}
}

func TestRegistrationRefusesMissingAppSigningIdentity(t *testing.T) {
	if (nativeRegistrationKeychain{}).hasSigningIdentity() {
		t.Skip("this test requires a binary without the app's signing identity")
	}
	pending, err := StartRegistration(t.Context(), "urn:fixture:host")
	if pending != nil {
		pending.Close()
	}
	if pending != nil || !errors.Is(err, ErrRegistrationSigning) {
		t.Fatalf("registration without app signing identity returned %v", err)
	}
}

// This opt-in fixture uses only direct connections to the listener it starts.
func TestRegistrationLiveLoopback(t *testing.T) {
	if os.Getenv("KAGIKAE_LUNA_LOOPBACK_TEST") != "1" {
		t.Skip("set KAGIKAE_LUNA_LOOPBACK_TEST=1 to allow the loopback listener")
	}
	for _, tc := range []struct {
		name, query string
		want        error
	}{
		{"accepted", "&code=fixture-code&client_id=oaiapp_fixture", nil},
		{"declined", "&error=access_denied", ErrRegistrationDeclined},
		{"canceled", "", context.Canceled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			pending, err := startRegistrationListener(ctx, "urn:fixture:host")
			if err != nil {
				t.Fatalf("start loopback registration: %v", err)
			}
			defer pending.Close()
			authorizationURL, err := url.Parse(pending.AuthorizationURL())
			if err != nil {
				t.Fatal("parse authorization URL")
			}
			redirectURI, err := url.Parse(authorizationURL.Query().Get("redirect_uri"))
			if err != nil || redirectURI.Scheme != "http" || redirectURI.Hostname() != "127.0.0.1" ||
				redirectURI.Port() == "" || redirectURI.Path != "/auth/callback" {
				t.Fatal("authorization URL did not carry a direct loopback callback")
			}
			if tc.query == "" {
				cancel()
			} else {
				transport := &http.Transport{}
				defer transport.CloseIdleConnections()
				client := &http.Client{
					Timeout: 2 * time.Second, Transport: transport,
					CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
				}
				redirectURI.RawQuery = "state=unrelated" + tc.query
				checkLiveRegistrationResponse(t, client, redirectURI, http.StatusBadRequest)
				redirectURI.RawQuery = "state=" + authorizationURL.Query().Get("state") + tc.query
				wantStatus := http.StatusOK
				if tc.want != nil {
					wantStatus = http.StatusBadRequest
				}
				checkLiveRegistrationResponse(t, client, redirectURI, wantStatus)
			}
			proof, err := pending.Wait()
			if !errors.Is(err, tc.want) || (tc.want != nil && proof != (RegistrationCode{})) {
				t.Fatalf("unexpected wait result: %v", err)
			}
			if tc.want == nil {
				redirectURI.RawQuery = ""
				if proof.code != "fixture-code" || proof.clientID != "oaiapp_fixture" ||
					proof.redirectURI != redirectURI.String() || proof.nonce != authorizationURL.Query().Get("nonce") {
					t.Fatal("loopback result lost the original registration binding")
				}
			}
			if pending.AuthorizationURL() != "" {
				t.Fatal("finished registration retained an active authorization URL")
			}
			if proof, err := pending.Wait(); err == nil || proof != (RegistrationCode{}) {
				t.Fatal("wait returned a registration result more than once")
			}
			conn, err := net.DialTimeout("tcp4", redirectURI.Host, time.Second)
			if err == nil {
				_ = conn.Close()
				t.Fatal("registration listener remained open")
			}
		})
	}
}

func checkLiveRegistrationResponse(t *testing.T, client *http.Client, target *url.URL, want int) {
	t.Helper()
	response, err := client.Get(target.String())
	if err != nil {
		t.Fatal("local callback request failed")
	}
	defer response.Body.Close()
	if _, err := io.Copy(io.Discard, response.Body); err != nil {
		t.Fatal("local callback response did not finish")
	}
	if response.StatusCode != want {
		t.Fatalf("callback returned HTTP %d, want %d", response.StatusCode, want)
	}
}
