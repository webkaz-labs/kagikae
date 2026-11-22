package lunacheck

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"
)

// ErrLunaUnlisted means the account catalog was read but did not list Luna.
var ErrLunaUnlisted = errors.New("Luna is not listed for this ChatGPT account")

// CheckCatalog checks Luna's availability using this registration's current
// saved grant. The caller cancels in-flight checks and discards results on a
// registration change or disconnect. A successful check is provisional until
// the probe turn completes.
func (r SavedRegistration) CheckCatalog(ctx context.Context) error {
	return r.checkCatalog(ctx, registrationStore{}, nil, time.Now)
}

func (r SavedRegistration) checkCatalog(ctx context.Context, store registrationStore, transport http.RoundTripper, clock func() time.Time) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if ctx.Err() != nil {
		return ErrUnverified
	}
	registration, err := store.load(r.selection)
	if err != nil {
		return ErrUnverified
	}
	return registration.checkLunaCatalog(ctx, transport, clock)
}

func (registration verifiedRegistration) checkLunaCatalog(ctx context.Context, transport http.RoundTripper, clock func() time.Time) error {
	if !registration.planUsable(clock()) || ctx.Err() != nil {
		return ErrUnverified
	}
	models, err := (accountCatalog{accessToken: registration.accessToken, transport: transport}).models(ctx)
	if err != nil || !registration.planUsable(clock()) || ctx.Err() != nil {
		return ErrUnverified
	}
	if !listsLuna(models) {
		return ErrLunaUnlisted
	}
	return nil
}

func listsLuna(models []Model) bool {
	return slices.Contains(models, Model{Slug: model, Visibility: "list"})
}

const (
	accountCatalogURL      = "https://api.openai.com/v1/models"
	maxAccountCatalogBytes = 1 << 20
)

type accountCatalog struct {
	accessToken string
	transport   http.RoundTripper
}

func (c accountCatalog) models(ctx context.Context) ([]Model, error) {
	if c.accessToken == "" || strings.ContainsAny(c.accessToken, " \t\r\n") {
		return nil, ErrUnverified
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, accountCatalogURL, nil)
	if err != nil {
		return nil, ErrUnverified
	}
	request.Header.Set("Authorization", "Bearer "+c.accessToken)
	request.Header.Set("Accept", "application/json")
	client := noRedirectClient(c.transport)
	response, err := client.Do(request)
	if err != nil {
		return nil, ErrUnverified
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, ErrUnverified
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, maxAccountCatalogBytes+1))
	if err != nil || len(data) > maxAccountCatalogBytes || ctx.Err() != nil {
		return nil, ErrUnverified
	}
	var reply struct {
		Models []Model `json:"models"`
	}
	if json.Unmarshal(data, &reply) != nil || reply.Models == nil || slices.ContainsFunc(reply.Models, func(model Model) bool {
		return strings.TrimSpace(model.Slug) == "" || strings.TrimSpace(model.Visibility) == ""
	}) {
		return nil, ErrUnverified
	}
	return reply.Models, nil
}

func noRedirectClient(transport http.RoundTripper) *http.Client {
	return &http.Client{
		Transport: transport,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}
