package adapter

import "context"

type browserLoginAuthorizationKey struct{}

type BrowserLoginAuthorizationError struct{ cause error }

func (e *BrowserLoginAuthorizationError) Error() string { return e.cause.Error() }
func (e *BrowserLoginAuthorizationError) Unwrap() error { return e.cause }

// WithBrowserLoginAuthorization supplies the final check for an official browser login.
func WithBrowserLoginAuthorization(ctx context.Context, check func(context.Context) error) context.Context {
	if prior, ok := ctx.Value(browserLoginAuthorizationKey{}).(func(context.Context) error); ok {
		return context.WithValue(ctx, browserLoginAuthorizationKey{}, func(ctx context.Context) error {
			if err := prior(ctx); err != nil {
				return err
			}
			return check(ctx)
		})
	}
	return context.WithValue(ctx, browserLoginAuthorizationKey{}, check)
}

// CheckBrowserLoginAuthorization runs immediately before a guarded provider operation.
func CheckBrowserLoginAuthorization(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if check, ok := ctx.Value(browserLoginAuthorizationKey{}).(func(context.Context) error); ok {
		if err := check(ctx); err != nil {
			return &BrowserLoginAuthorizationError{cause: err}
		}
	}
	return ctx.Err()
}
