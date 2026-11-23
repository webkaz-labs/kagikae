package lunacheck

import (
	"errors"
	"net/http"
	"time"
)

var ErrRegistrationPlanGrant = errors.New("Luna registration did not grant plan access")

// SavedRegistration identifies the registration created by a successful attempt.
type SavedRegistration struct {
	selection registrationSelection
}

func (SavedRegistration) String() string   { return "Luna saved registration (redacted)" }
func (SavedRegistration) GoString() string { return "Luna saved registration (redacted)" }

// Disconnect removes the selected registration from this app's Keychain.
// An already absent registration counts as removed.
// Cancel and drain checks for the selection before calling Disconnect.
func (r SavedRegistration) Disconnect() error {
	return (registrationStore{}).remove(r.selection)
}

// Finish waits for the authorization, verifies the account and plan grant, and
// stores the registration. The caller still owns the attempt and must Close it.
// Model availability requires a separate check.
func (p *PendingRegistration) Finish() (SavedRegistration, error) {
	return p.finish(nil, registrationStore{}, time.Now)
}

func (p *PendingRegistration) finish(transport http.RoundTripper, store registrationStore, clock func() time.Time) (SavedRegistration, error) {
	proof, err := p.Wait()
	if err != nil {
		return SavedRegistration{}, err
	}
	registration, err := completeRegistration(p.ctx, proof, transport, clock)
	if canceled := p.ctx.Err(); canceled != nil {
		return SavedRegistration{}, canceled
	}
	if err != nil {
		return SavedRegistration{}, err
	}
	if !registration.planUsable(clock()) {
		return SavedRegistration{}, ErrRegistrationPlanGrant
	}
	p.storageMu.Lock()
	if err := p.ctx.Err(); err != nil {
		p.storageMu.Unlock()
		return SavedRegistration{}, err
	}
	// Claim storage while ordered with Close, which waits for a claimed write.
	done := make(chan struct{})
	p.storageDone = done
	p.storageMu.Unlock()
	defer close(done)
	selection, err := store.save(registration)
	if err != nil {
		return SavedRegistration{}, err
	}
	return SavedRegistration{selection: selection}, nil
}
