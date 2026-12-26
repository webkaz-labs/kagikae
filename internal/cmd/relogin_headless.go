package cmd

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/runner"
)

const (
	chromeAppBundle  = "/Applications/Google Chrome.app"
	chromeExecutable = chromeAppBundle + "/Contents/MacOS/Google Chrome"
)

type headlessReloginHandoff struct{}

func (headlessReloginHandoff) Error() string { return os.ErrDeadlineExceeded.Error() }

type reloginRequestUnsentError struct{}

func (reloginRequestUnsentError) Error() string { return "the approval page request was not sent" }

// errReloginRequestUnsent: Chrome could not connect to the approval page's server,
// so the provider received nothing of this attempt.
var errReloginRequestUnsent error = reloginRequestUnsentError{}

// reloginUnsentNetErrors are the Chrome network errors that end a navigation before
// a connection exists. A timeout, a reset or a changed network is not one: the server
// may have the request.
var reloginUnsentNetErrors = []string{
	"net::ERR_INTERNET_DISCONNECTED",
	"net::ERR_NAME_NOT_RESOLVED",
	"net::ERR_ADDRESS_UNREACHABLE",
	"net::ERR_CONNECTION_REFUSED",
}

type reloginChromePipe struct {
	backgroundTargets  bool
	in                 io.Writer
	out                *bufio.Scanner
	completionDeadline func() error
	authorizeCallback  func() bool
	completeCallback   func(*url.URL) error
	id                 int
	observedResponse   bool
	callbackPaused     bool
	callback           *url.URL
	state              string
	frameID            string
	terminalID         int
	navigating         bool
	pageRequests       int  // requests Chrome started for the approval page
	pageAnswered       bool // a server answered one of them, with a page or a redirect
	started            bool
	delivered          bool
}

type reloginChromeFrame struct {
	ID        int
	SessionID string
	Method    string
	Result    json.RawMessage
	Error     json.RawMessage
	Params    struct {
		FrameID, RequestID, ResourceType string
		Request                          struct{ URL, Method string }
		// Of the Network events.
		Type             string
		RedirectResponse json.RawMessage
	}
}

func headlessReloginCallback(raw string) (*url.URL, string) {
	auth, err := url.Parse(raw)
	if err != nil || auth.Scheme != "https" || auth.User != nil || auth.Fragment != "" {
		return nil, ""
	}
	query, err := url.ParseQuery(auth.RawQuery)
	if err != nil || len(query["redirect_uri"]) != 1 || len(query["state"]) != 1 || query.Get("state") == "" {
		return nil, ""
	}
	callback, err := url.Parse(query.Get("redirect_uri"))
	if err != nil || callback.Scheme != "http" || callback.Port() == "" || callback.User != nil ||
		callback.RawQuery != "" || callback.ForceQuery || callback.Fragment != "" || callback.Path == "" {
		return nil, ""
	}
	switch callback.Hostname() {
	case "127.0.0.1", "localhost", "::1":
		return callback, query.Get("state")
	default:
		return nil, ""
	}
}

func (p *reloginChromePipe) callbackRequest(raw string) *url.URL {
	target, err := url.Parse(raw)
	if err != nil || target.User != nil || target.Fragment != "" ||
		target.Scheme != p.callback.Scheme || target.Host != p.callback.Host ||
		target.EscapedPath() != p.callback.EscapedPath() {
		return nil
	}
	return target
}

func (p *reloginChromePipe) callbackApproved(target *url.URL) bool {
	if target == nil {
		return false
	}
	query, err := url.ParseQuery(target.RawQuery)
	return err == nil && len(query["state"]) == 1 && query.Get("state") == p.state &&
		len(query["code"]) == 1 && query.Get("code") != "" && !query.Has("error")
}

func (p *reloginChromePipe) next(session string) (reloginChromeFrame, error) {
	var frame reloginChromeFrame
	if !p.out.Scan() {
		if errors.Is(p.out.Err(), os.ErrDeadlineExceeded) {
			return frame, os.ErrDeadlineExceeded
		}
		return frame, os.ErrInvalid
	}
	p.observedResponse = true
	if json.Unmarshal(p.out.Bytes(), &frame) != nil {
		return frame, os.ErrInvalid
	}
	if frame.Method == "Fetch.requestPaused" && session != "" && frame.SessionID == session {
		return frame, p.continuePausedLoginRequest(session, frame)
	}
	if p.navigating && session != "" && frame.SessionID == session && frame.Params.FrameID == p.frameID && frame.Params.Type == "Document" {
		switch frame.Method {
		case "Network.requestWillBeSent":
			p.pageRequests++
			p.pageAnswered = p.pageAnswered || len(frame.Params.RedirectResponse) != 0
		case "Network.responseReceived":
			p.pageAnswered = true
		}
	}
	if p.terminalID != 0 && frame.ID == p.terminalID {
		if len(frame.Error) != 0 {
			return frame, os.ErrInvalid
		}
		p.delivered = true
	}
	return frame, nil
}

func (p *reloginChromePipe) continuePausedLoginRequest(session string, frame reloginChromeFrame) error {
	params := frame.Params
	if params.RequestID == "" {
		return os.ErrInvalid
	}
	args := map[string]any{"requestId": params.RequestID}
	target := p.callbackRequest(params.Request.URL)
	if target != nil {
		p.callbackPaused = true
	}
	if params.FrameID != p.frameID || params.ResourceType != "Document" || params.Request.Method != "GET" ||
		!p.callbackApproved(target) || p.started || p.authorizeCallback == nil || !p.authorizeCallback() {
		args["errorReason"] = "Aborted"
		return p.send(session, "Fetch.failRequest", args)
	}
	p.started = true
	if p.completionDeadline != nil {
		if err := p.completionDeadline(); err != nil {
			return err
		}
	}
	if p.completeCallback == nil || p.completeCallback(target) != nil {
		return os.ErrInvalid
	}
	// Chrome never receives the official client's response or its success URL.
	args["responseCode"] = 204
	args["responseHeaders"] = []map[string]string{{"name": "Cache-Control", "value": "no-store"}}
	if err := p.send(session, "Fetch.fulfillRequest", args); err != nil {
		return err
	}
	p.terminalID = p.id
	return nil
}

func completeHeadlessRelogin(ctx context.Context, callback *url.URL, waitForSuccess bool, confirm func(context.Context, net.Conn) bool) error {
	if confirm == nil {
		return os.ErrInvalid
	}
	transport := &http.Transport{
		DisableKeepAlives: true,
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			conn, err := dialHeadlessLoopback(ctx, network, address)
			if err != nil {
				return nil, os.ErrInvalid
			}
			if !confirm(ctx, conn) {
				conn.Close()
				return nil, os.ErrInvalid
			}
			return conn, nil
		},
	}
	client := &http.Client{
		Transport:     transport,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	read := func(target *url.URL) (*http.Response, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
		if err != nil {
			return nil, os.ErrInvalid
		}
		resp, err := client.Do(req)
		if err != nil {
			return nil, os.ErrInvalid
		}
		resp.Body.Close()
		return resp, nil
	}
	resp, err := read(callback)
	if err != nil || resp.StatusCode < 200 || resp.StatusCode >= 400 {
		return os.ErrInvalid
	}
	if !waitForSuccess {
		return nil
	}
	locations := resp.Header.Values("Location")
	if resp.StatusCode < 300 || len(locations) != 1 || locations[0] == "" {
		return os.ErrInvalid
	}
	success, err := callback.Parse(locations[0])
	if err != nil || success.User != nil || success.Fragment != "" || success.Scheme != callback.Scheme ||
		success.Host != callback.Host || success.EscapedPath() != "/success" {
		return os.ErrInvalid
	}
	resp, err = read(success)
	if err != nil || resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return os.ErrInvalid
	}
	return nil
}

func dialHeadlessLoopback(ctx context.Context, network, address string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, os.ErrInvalid
	}
	var dialer net.Dialer
	switch host {
	case "127.0.0.1", "::1":
		return dialer.DialContext(ctx, network, address)
	case "localhost":
		conn, err := dialer.DialContext(ctx, network, net.JoinHostPort("127.0.0.1", port))
		if err == nil {
			return conn, nil
		}
		return dialer.DialContext(ctx, network, net.JoinHostPort("::1", port))
	default:
		return nil, os.ErrInvalid
	}
}

func (p *reloginChromePipe) send(session, method string, params map[string]any) error {
	p.id++
	request := struct {
		ID      int            `json:"id"`
		Session string         `json:"sessionId,omitempty"`
		Method  string         `json:"method"`
		Params  map[string]any `json:"params,omitempty"`
	}{p.id, session, method, params}
	data, err := json.Marshal(request)
	if err != nil {
		return os.ErrInvalid
	}
	if _, err := p.in.Write(append(data, 0)); err != nil {
		return os.ErrInvalid
	}
	return nil
}

func (p *reloginChromePipe) call(session, method string, params map[string]any, result any) error {
	if err := p.send(session, method, params); err != nil {
		return err
	}
	requestID := p.id
	for {
		frame, err := p.next(session)
		if err != nil {
			return err
		}
		if frame.ID != requestID {
			continue
		}
		if len(frame.Error) != 0 || (result != nil && json.Unmarshal(frame.Result, result) != nil) {
			return os.ErrInvalid
		}
		return nil
	}
}

func splitChromeReloginFrame(data []byte, eof bool) (int, []byte, error) {
	if end := bytes.IndexByte(data, 0); end >= 0 {
		return end + 1, data[:end], nil
	}
	if eof && len(data) != 0 {
		return 0, nil, os.ErrInvalid
	}
	return 0, nil, nil
}

type headlessHTTPBlocker struct {
	server   *http.Server
	address  string
	probeURL string
	seen     chan struct{}
}

// Shared by every tab in the owned browser. HTTPS remains direct.
func startHeadlessHTTPBlocker(callback *url.URL) (*headlessHTTPBlocker, error) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, os.ErrInvalid
	}
	probe := url.URL{
		Scheme: "http",
		Host:   net.JoinHostPort(callback.Hostname(), strconv.Itoa(listener.Addr().(*net.TCPAddr).Port)),
		Path:   "/kae-proxy-check/" + rand.Text(),
	}
	blocker := &headlessHTTPBlocker{address: listener.Addr().String(), probeURL: probe.String(), seen: make(chan struct{}, 1)}
	blocker.server = &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			// A bypassed request arrives in origin form, with no URL scheme
			// or host. Only proxy-form evidence can unlock navigation.
			if req.Method == http.MethodGet && req.URL.IsAbs() && req.URL.String() == blocker.probeURL {
				select {
				case blocker.seen <- struct{}{}:
				default:
				}
			}
			w.Header().Set("Cache-Control", "no-store")
			w.WriteHeader(http.StatusForbidden)
		}),
		ErrorLog:          log.New(io.Discard, "", 0),
		ReadHeaderTimeout: 2 * time.Second,
		MaxHeaderBytes:    16 << 10,
	}
	go func() { _ = blocker.server.Serve(listener) }()
	return blocker, nil
}

func (b *headlessHTTPBlocker) verify(ctx context.Context, pipe *reloginChromePipe, session string) error {
	if err := pipe.call(session, "Page.navigate", map[string]any{"url": b.probeURL}, nil); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	select {
	case <-b.seen:
		return ctx.Err()
	case <-ctx.Done():
		return os.ErrInvalid
	}
}

func runReloginBrowser(ctx context.Context, launch adapter.Env, root, authURL string, waitForSuccess bool, authorize func(context.Context) bool, beforeNavigate func() error) (delivered bool, err error) {
	callback, state := headlessReloginCallback(authURL)
	if callback == nil {
		return false, nil
	}
	cache, err := os.MkdirTemp("", "kae-chrome-cache-")
	if err != nil {
		return false, err
	}
	defer func() {
		if cleanupErr := os.RemoveAll(cache); cleanupErr != nil {
			delivered, err = false, os.ErrInvalid
		}
	}()
	blocker, err := startHeadlessHTTPBlocker(callback)
	if err != nil {
		return false, err
	}
	defer blocker.server.Close()
	background := launch.Getenv("KAE_RELOGIN_HEADLESS") != "1"
	budget := 10 * time.Second
	if background {
		budget = 22 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	args := []string{
		"--headless", "--remote-debugging-pipe", "--no-first-run", "--no-default-browser-check",
		"--disable-background-networking", "--disable-component-update", "--disable-sync", "--disable-extensions",
		"--proxy-server=http=" + blocker.address, "--proxy-bypass-list=<-loopback>",
		"--user-data-dir=" + root, "--profile-directory=Default", "--disk-cache-dir=" + cache, "about:blank",
	}
	if background {
		// The DevTools targets supply the tabs. Avoid launching a foreground window.
		args[0] = "--no-startup-window"
		args = args[:len(args)-1]
	}
	childEnv := []string{"HOME=" + launch.Home, "PATH=/usr/bin:/bin", "TMPDIR=" + os.TempDir()}
	for _, name := range []string{"SECURITYSESSIONID", "__CF_USER_TEXT_ENCODING"} {
		if value := launch.Getenv(name); value != "" {
			childEnv = append(childEnv, name+"="+value)
		}
	}
	var uncertain, profileUnverified, waitExpired, unsent bool
	var navigationDenied, callbackDenied error
	var callbackMu sync.Mutex
	checkNavigation := func() error {
		if beforeNavigate != nil {
			navigationDenied = beforeNavigate()
		}
		return navigationDenied
	}
	err = runner.RunOwnedProtocolPipeGroup(ctx, chromeExecutable, root, childEnv, args, func(in io.WriteCloser, out io.Reader) error {
		pipe := reloginChromePipe{in: in, out: bufio.NewScanner(out), callback: callback, state: state, backgroundTargets: background}
		pipe.completeCallback = func(target *url.URL) error {
			group := runner.OwnedLoginGroup(ctx)
			return completeHeadlessRelogin(ctx, target, waitForSuccess, func(ctx context.Context, conn net.Conn) bool {
				return runner.ConfirmOwnedTCPPeer(ctx, group, conn) && pipe.authorizeCallback()
			})
		}
		pipe.authorizeCallback = func() bool {
			callbackMu.Lock()
			defer callbackMu.Unlock()
			if callbackDenied == nil {
				callbackDenied = adapter.CheckBrowserLoginAuthorization(ctx)
			}
			return callbackDenied == nil && ctx.Err() == nil && (authorize == nil || authorize(ctx))
		}
		pipe.out.Split(splitChromeReloginFrame)
		pipe.out.Buffer(make([]byte, 4096), 1<<20)
		read, ok := out.(interface{ SetReadDeadline(time.Time) error })
		if !ok || read.SetReadDeadline(time.Now().Add(5*time.Second)) != nil {
			return os.ErrInvalid
		}
		pipe.completionDeadline = func() error {
			deadline, _ := ctx.Deadline()
			return read.SetReadDeadline(deadline.Add(-500 * time.Millisecond))
		}
		defer func() {
			delivered = pipe.delivered
			if !uncertain || delivered {
				_ = pipe.send("", "Browser.close", nil)
			}
		}()
		if err := pipe.verifyProfile(root); err != nil {
			waitExpired = errors.Is(err, os.ErrDeadlineExceeded)
			profileUnverified = pipe.observedResponse && !waitExpired
			return err
		}
		if background && read.SetReadDeadline(time.Now().Add(15*time.Second)) != nil {
			return os.ErrInvalid
		}
		// Once navigation starts, losing observation can hide callback delivery.
		navErr := pipe.navigate(authURL, func(session string) error { return blocker.verify(ctx, &pipe, session) }, checkNavigation)
		uncertain = pipe.started || (pipe.navigating && navErr != nil)
		unsent = errors.Is(navErr, errReloginRequestUnsent)
		waitExpired = !pipe.started && !pipe.callbackPaused && errors.Is(navErr, os.ErrDeadlineExceeded)
		if uncertain && !pipe.delivered {
			// Kill the owned browser while request interception is still active.
			// Graceful close would detach DevTools and could release a paused request.
			return navErr
		}
		return navigationDenied
	})
	if waitExpired && !errors.Is(err, runner.ErrOwnedGroupStillRunning) && ctx.Err() == nil {
		return false, headlessReloginHandoff{}
	}
	if errors.Is(err, runner.ErrOwnedGroupStillRunning) {
		return delivered, os.ErrInvalid
	}
	if navigationDenied != nil {
		return false, navigationDenied
	}
	callbackMu.Lock()
	denied := callbackDenied
	callbackMu.Unlock()
	if denied != nil {
		return false, denied
	}
	if unsent {
		return false, errReloginRequestUnsent
	}
	if profileUnverified || uncertain && !delivered {
		return delivered, os.ErrInvalid
	}
	return delivered, nil
}

func (p *reloginChromePipe) attach(url string) (string, error) {
	var target struct{ TargetID string }
	options := map[string]any{"url": url}
	if p.backgroundTargets {
		options["background"] = true
	}
	if err := p.call("", "Target.createTarget", options, &target); err != nil {
		return "", err
	}
	if target.TargetID == "" {
		return "", os.ErrInvalid
	}
	var session struct{ SessionID string }
	if err := p.call("", "Target.attachToTarget", map[string]any{"targetId": target.TargetID, "flatten": true}, &session); err != nil {
		return "", err
	}
	if session.SessionID == "" {
		return "", os.ErrInvalid
	}
	return session.SessionID, nil
}

func (p *reloginChromePipe) verifyProfile(root string) error {
	session, err := p.attach("chrome://version/")
	if err != nil {
		return err
	}
	// This executes only in the owned browser's local version page.
	const readPath = `(async () => {
		if (location.href !== "chrome://version/") return "";
		if (document.readyState !== "complete") await new Promise(resolve => addEventListener("load", resolve, {once: true}));
		const path = document.getElementById("profile_path");
		while (path && !path.textContent) await new Promise(resolve => setTimeout(resolve, 25));
		return path?.textContent ?? "";
	})()`
	var result struct{ Result struct{ Value string } }
	if err := p.call(session, "Runtime.evaluate", map[string]any{
		"expression": readPath, "awaitPromise": true, "returnByValue": true,
	}, &result); err != nil {
		return err
	}
	expected, err := filepath.EvalSymlinks(root)
	if err != nil || result.Result.Value != filepath.Join(expected, "Default") {
		return os.ErrInvalid
	}
	return nil
}

func (p *reloginChromePipe) navigate(authURL string, verifyHTTP func(string) error, beforeNavigate func() error) error {
	session, err := p.attach("about:blank")
	if err != nil {
		return err
	}
	if err := verifyHTTP(session); err != nil {
		return err
	}
	var tree struct {
		FrameTree struct{ Frame struct{ ID string } }
	}
	if err := p.call(session, "Page.getFrameTree", nil, &tree); err != nil {
		return err
	}
	if tree.FrameTree.Frame.ID == "" {
		return os.ErrInvalid
	}
	p.frameID = tree.FrameTree.Frame.ID
	if err := p.call(session, "Network.enable", map[string]any{"maxPostDataSize": 0}, nil); err != nil {
		return err
	}
	if err := p.call(session, "Network.setCacheDisabled", map[string]any{"cacheDisabled": true}, nil); err != nil {
		return err
	}
	if err := p.call(session, "Network.setBypassServiceWorker", map[string]any{"bypass": true}, nil); err != nil {
		return err
	}
	escape := strings.NewReplacer(`\`, `\\`, "*", `\*`, "?", `\?`)
	callbackPattern := escape.Replace(p.callback.String()) + "*"
	patterns := []map[string]string{{"urlPattern": callbackPattern, "requestStage": "Request"}}
	if err := p.call(session, "Fetch.enable", map[string]any{"patterns": patterns}, nil); err != nil {
		return err
	}
	if beforeNavigate != nil {
		if err := beforeNavigate(); err != nil {
			return err
		}
	}
	p.navigating = true
	if err := p.send(session, "Page.navigate", map[string]any{"url": authURL}); err != nil {
		return err
	}
	navigateID := p.id
	for !p.delivered {
		frame, err := p.next(session)
		if err != nil {
			return err
		}
		if frame.ID == navigateID {
			var outcome struct{ ErrorText string }
			if len(frame.Error) != 0 || json.Unmarshal(frame.Result, &outcome) != nil {
				return os.ErrInvalid
			}
			if outcome.ErrorText != "" {
				return p.navigationFailure(outcome.ErrorText)
			}
		}
	}
	return nil
}

// navigationFailure is the error of a navigation Chrome ended with errorText:
// errReloginRequestUnsent only when the one request for the approval page failed
// before a connection, with no redirect that an earlier connection answered.
func (p *reloginChromePipe) navigationFailure(errorText string) error {
	if p.pageRequests == 1 && !p.pageAnswered && !p.callbackPaused && slices.Contains(reloginUnsentNetErrors, errorText) {
		return errReloginRequestUnsent
	}
	return os.ErrInvalid
}
