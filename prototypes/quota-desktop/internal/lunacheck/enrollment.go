package lunacheck

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"time"
)

var ErrRegistrationPlanGrant = errors.New("Luna registration did not grant plan access")

// SavedRegistration identifies the registration created by a successful attempt.
type SavedRegistration struct {
	selection registrationSelection
	lifetime  *registrationLifetime
}

type registrationLifetime struct {
	mu           sync.Mutex
	checkCancel  context.CancelFunc
	checkDone    chan struct{}
	disconnected bool
	removed      bool
}

func newSavedRegistration(selection registrationSelection) SavedRegistration {
	return SavedRegistration{selection: selection, lifetime: &registrationLifetime{}}
}

func (SavedRegistration) String() string   { return "Luna saved registration (redacted)" }
func (SavedRegistration) GoString() string { return "Luna saved registration (redacted)" }

// Disconnect disables checks for this registration, cancels and drains any
// pending check, and removes its Keychain item. An absent item counts as removed.
func (r SavedRegistration) Disconnect() error {
	return r.disconnect(registrationStore{})
}

func (r SavedRegistration) disconnect(store registrationStore) error {
	life := r.lifetime
	if life == nil {
		return errRegistrationStorage
	}
	life.mu.Lock()
	life.disconnected = true
	done := life.checkDone
	if done != nil {
		life.checkCancel()
	}
	life.mu.Unlock()
	if done != nil {
		<-done
	}
	life.mu.Lock()
	defer life.mu.Unlock()
	if life.removed {
		return nil
	}
	err := store.remove(r.selection)
	life.removed = err == nil
	return err
}

func (r SavedRegistration) startCheck(parent context.Context) (context.Context, func(error) error) {
	life := r.lifetime
	if life == nil {
		return nil, nil
	}
	life.mu.Lock()
	defer life.mu.Unlock()
	if life.disconnected || life.checkDone != nil || parent.Err() != nil {
		return nil, nil
	}
	ctx, cancel := context.WithTimeout(parent, timeout)
	life.checkCancel = cancel
	life.checkDone = make(chan struct{})
	return ctx, func(err error) error {
		life.mu.Lock()
		defer life.mu.Unlock()
		if life.disconnected || ctx.Err() != nil {
			err = ErrUnverified
		}
		cancel()
		close(life.checkDone)
		life.checkCancel, life.checkDone = nil, nil
		return err
	}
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
	return newSavedRegistration(selection), nil
}
