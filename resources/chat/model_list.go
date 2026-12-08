package chat

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
)

type modelPage struct {
	Data []struct {
		ID string `json:"id"`
	} `json:"data"`
	HasMore bool   `json:"has_more"`
	LastID  string `json:"last_id"`
	Models  []struct {
		Name    string   `json:"name"`
		Methods []string `json:"supportedGenerationMethods"`
	} `json:"models"`
	NextPageToken string `json:"nextPageToken"`
}

func (c *llmClient) listModels(ctx context.Context, provider ProviderConfig, key string) ([]string, error) {
	base, err := provider.apiBase()
	if err != nil {
		return nil, err
	}
	endpoint := base.JoinPath("models")
	query := endpoint.Query()
	if provider.Protocol == protocolGemini {
		query.Del("alt")
	}
	var models []string
	seenModels, seenCursors := map[string]bool{}, map[string]bool{}
	add := func(id string) {
		id = strings.TrimSpace(id)
		if id != "" && !seenModels[id] {
			seenModels[id] = true
			models = append(models, id)
		}
	}
	for {
		endpoint.RawQuery = query.Encode()
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint.String(), nil)
		if err != nil {
			return nil, err
		}
		request.Header.Set("Accept", "application/json")
		provider.authenticate(request, key)
		page, err := c.fetchModelPage(request)
		if err != nil {
			return nil, err
		}
		var cursor, parameter string
		if provider.Protocol == protocolGemini {
			for _, model := range page.Models {
				if slices.Contains(model.Methods, "generateContent") {
					add(strings.TrimPrefix(model.Name, "models/"))
				}
			}
			cursor, parameter = page.NextPageToken, "pageToken"
		} else {
			if page.Data == nil {
				return nil, appError("error.modelsMissing")
			}
			for _, model := range page.Data {
				add(model.ID)
			}
			if provider.Protocol == protocolClaude && page.HasMore {
				if page.LastID == "" {
					return nil, appError("error.modelsCursorMissing")
				}
				cursor, parameter = page.LastID, "after_id"
			}
		}
		if cursor == "" {
			return models, nil
		}
		if seenCursors[cursor] || cursor == query.Get(parameter) {
			return nil, appError("error.modelsCursorRepeated")
		}
		seenCursors[cursor] = true
		query.Set(parameter, cursor)
	}
}

func (c *llmClient) fetchModelPage(request *http.Request) (modelPage, error) {
	response, err := c.http.Do(request)
	if err != nil {
		return modelPage{}, err
	}
	defer response.Body.Close()
	if response.StatusCode/100 != 2 {
		return modelPage{}, appError("error.httpResponse", response.StatusCode)
	}
	var page modelPage
	if err := json.NewDecoder(io.LimitReader(response.Body, 8<<20)).Decode(&page); err != nil {
		return modelPage{}, appError("error.modelsDecode", err)
	}
	return page, nil
}
