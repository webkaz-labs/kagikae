package claude

import (
	"bufio"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"
)

type quotaInputSpy struct {
	io.WriteCloser
	closed chan struct{}
}

func (p quotaInputSpy) Close() error {
	close(p.closed)
	return p.WriteCloser.Close()
}

func TestManagedSDKQuotaKeepsInputOpenUntilCompletion(t *testing.T) {
	for _, tc := range []struct {
		name, initReply, quotaReply, background string
		wantMeters                              bool
	}{
		{
			name:       "successful quota response can arrive before saving",
			initReply:  `{"type":"control_response","response":{"request_id":"initialize","subtype":"success","response":{}}}`,
			quotaReply: `{"type":"control_response","response":{"request_id":"usage","subtype":"success","response":{"subscription_type":"max","rate_limits_available":true,"rate_limits":{"five_hour":{"utilization":17,"resets_at":null}}}}}`,
			wantMeters: true,
		},
		{
			name:       "quota unavailable still waits for completion",
			initReply:  `{"type":"control_response","response":{"request_id":"initialize","subtype":"success","response":{}}}`,
			quotaReply: `{"type":"control_response","response":{"request_id":"usage","subtype":"success","response":{"subscription_type":"max","rate_limits_available":false}}}`,
		},
		{
			name:       "malformed background output still drains while the refresh runs",
			initReply:  `{"type":"control_response","response":{"request_id":"initialize","subtype":"success","response":{}}}`,
			quotaReply: `{"type":"control_response","response":{"request_id":"usage","subtype":"success","response":{"subscription_type":"max","rate_limits_available":true,"rate_limits":{"five_hour":{"utilization":17,"resets_at":null}}}}}`,
			background: "not a JSON notification",
		},
		{
			name:      "initialization error still waits for completion",
			initReply: `{"type":"control_response","response":{"request_id":"initialize","subtype":"error","error":"unavailable"}}`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			inputReader, input := io.Pipe()
			output, outputWriter := io.Pipe()
			t.Cleanup(func() {
				inputReader.Close()
				input.Close()
				output.Close()
				outputWriter.Close()
			})
			awaiting := make(chan struct{})
			saved := make(chan struct{})
			allowClose := func() {
				select {
				case <-saved:
				default:
					close(saved)
				}
			}
			t.Cleanup(allowClose)
			closed := make(chan struct{})
			type completionResult struct {
				n    int
				used float64
				err  error
			}
			result := make(chan completionResult, 1)
			go func() {
				windows, err := exchangeSDKQuotaWithCompletion(quotaInputSpy{input, closed}, output, nil, func() {
					close(awaiting)
					<-saved
				})
				receipt := completionResult{n: len(windows), err: err}
				if len(windows) > 0 {
					receipt.used = windows[0].UsedPercent
				}
				result <- receipt
			}()
			request := make(chan error, 1)
			go func() {
				requests := bufio.NewReader(inputReader)
				if _, err := requests.ReadString('\n'); err != nil {
					request <- err
					return
				}
				if _, err := fmt.Fprintln(outputWriter, tc.initReply); err != nil {
					request <- err
					return
				}
				if tc.quotaReply != "" {
					if _, err := requests.ReadString('\n'); err != nil {
						request <- err
						return
					}
					if _, err := fmt.Fprintln(outputWriter, tc.quotaReply); err != nil {
						request <- err
						return
					}
				}
				if tc.background != "" {
					if _, err := fmt.Fprintln(outputWriter, tc.background); err != nil {
						request <- err
						return
					}
				}
				// Simulate background activity using enough output to require
				// a reader while the completion check is still pending.
				if _, err := fmt.Fprintln(outputWriter, `{"type":"system","event":"`+strings.Repeat("x", 64<<10)+`"}`); err != nil {
					request <- err
					return
				}
				request <- nil
				_, _ = io.Copy(io.Discard, requests)
				_ = outputWriter.Close()
			}()
			select {
			case <-awaiting:
			case <-time.After(3 * time.Second):
				t.Fatal("no completion check")
			}
			select {
			case err := <-request:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("SDK output was blocked while waiting for refresh")
			}
			select {
			case <-closed:
				t.Fatal("quota response or error closed input during refresh")
			default:
			}
			allowClose()
			select {
			case got := <-result:
				if tc.wantMeters {
					if got.n != 1 || got.used != 17 || got.err != nil {
						t.Fatalf("invalid completed quota receipt: %+v", got)
					}
				} else if got.n != 0 || got.err == nil {
					t.Fatalf("invalid failed quota receipt: %+v", got)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("completion did not allow the SDK to close")
			}
			select {
			case <-closed:
			default:
				t.Fatal("SDK input remained open after confirmed completion")
			}
		})
	}
}
