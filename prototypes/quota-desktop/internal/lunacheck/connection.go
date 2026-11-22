package lunacheck

import (
	"context"
	"io"
)

type stdioConnection struct {
	*stdioProbe
	catalog accountCatalog
	scopes  []string
}

func (c stdioConnection) GrantedScopes() []string { return c.scopes }

func (c stdioConnection) ModelCatalog(ctx context.Context) ([]Model, error) {
	return c.catalog.models(ctx)
}

// CheckDedicatedStdio connects the probe to a dedicated process's pipes. The
// caller provides the verified account grant used to configure that process's
// isolated, retry-disabled custom provider and remains responsible for reaping
// it. With both pipes supplied, this call takes ownership of them.
func CheckDedicatedStdio(ctx context.Context, accessToken string, scopes []string, stdin io.WriteCloser, stdout io.ReadCloser) error {
	return checkDedicatedStdio(ctx, accountCatalog{accessToken: accessToken}, scopes, stdin, stdout)
}

func checkDedicatedStdio(ctx context.Context, catalog accountCatalog, scopes []string, stdin io.WriteCloser, stdout io.ReadCloser) error {
	if stdin == nil || stdout == nil {
		return ErrUnverified
	}
	probe := newStdioProbe(stdin, stdout)
	defer probe.Close()
	return Verify(ctx, stdioConnection{stdioProbe: probe, catalog: catalog, scopes: scopes})
}
