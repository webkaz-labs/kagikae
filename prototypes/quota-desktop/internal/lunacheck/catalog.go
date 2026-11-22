package lunacheck

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
)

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
	if json.Unmarshal(data, &reply) != nil || reply.Models == nil {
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
