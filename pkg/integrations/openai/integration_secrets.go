package openai

import (
	"fmt"
	"strings"

	"github.com/superplanehq/superplane/pkg/core"
)

const (
	integrationSecretOpenAIAPIKey  = "OPENAI_API_KEY"
	integrationSecretOpenAIBaseURL = "OPENAI_BASE_URL"
	openAISecretUsage              = `An OpenAI API key is available in the OPENAI_API_KEY environment variable.
Do not print the key.`
	openAIBaseURLSecretUsage = `
The OpenAI-compatible API base URL is available in the OPENAI_BASE_URL environment variable.`
)

func (o *OpenAI) ResolveSecrets(ctx core.IntegrationSecretContext) (core.IntegrationSecrets, error) {
	apiKey, err := ctx.Integration.GetConfig("apiKey")
	if err != nil {
		return core.IntegrationSecrets{}, fmt.Errorf("failed to get API key: %w", err)
	}

	key := strings.TrimSpace(string(apiKey))
	if key == "" {
		return core.IntegrationSecrets{}, fmt.Errorf("apiKey is required")
	}

	secrets := core.IntegrationSecrets{
		Values: map[string][]byte{
			integrationSecretOpenAIAPIKey: []byte(key),
		},
		Usage: openAISecretUsage,
	}

	baseURL, _ := ctx.Integration.GetConfig("baseURL")
	if url := strings.TrimRight(strings.TrimSpace(string(baseURL)), "/"); url != "" {
		secrets.Values[integrationSecretOpenAIBaseURL] = []byte(url)
		secrets.Usage += openAIBaseURLSecretUsage
	}

	return secrets, nil
}
