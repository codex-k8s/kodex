package providercredential

import (
	"bytes"
	"encoding/json"
	"strings"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
)

// localCatalogEntry projects only bounded provider claims. Pricing, descriptions and endpoint links are ignored.
// localCatalogEntry выбирает только ограниченные сведения. Цены, описания и ссылки на адреса пропускаются.
type localCatalogEntry struct {
	ID           string   `json:"id"`
	Context      *int32   `json:"context_window_tokens"`
	Length       *int32   `json:"context_length"`
	Output       *int32   `json:"maximum_output_tokens"`
	Completion   *int32   `json:"max_output_tokens"`
	Inputs       []string `json:"input_modalities"`
	Outputs      []string `json:"output_modalities"`
	Architecture struct {
		Inputs  []string `json:"input_modalities"`
		Outputs []string `json:"output_modalities"`
	} `json:"architecture"`
	Top struct {
		Context *int32 `json:"context_length"`
		Output  *int32 `json:"max_completion_tokens"`
	} `json:"top_provider"`
}

// localServerEntry captures only advertised chat capabilities from a native /api/v1/models list.
// localServerEntry читает только заявленные возможности чатовых моделей из родного списка /api/v1/models.
type localServerEntry struct {
	Type         string `json:"type"`
	Key          string `json:"key"`
	Context      *int32 `json:"max_context_length"`
	Capabilities struct {
		Vision *bool `json:"vision"`
	} `json:"capabilities"`
}

// chatEntries omits embedding and decision models and does not infer a live instance or output token limit.
// chatEntries пропускает модели векторов и решений. Активный экземпляр и предел ответа из списка не выводятся.
func chatEntries(items []localServerEntry) []localCatalogEntry {
	var entries []localCatalogEntry
	for _, item := range items {
		if item.Type != "llm" {
			continue
		}
		entry := localCatalogEntry{ID: item.Key, Context: item.Context}
		if vision := item.Capabilities.Vision; vision != nil && *vision {
			entry.Inputs = []string{"image"}
		}
		entries = append(entries, entry)
	}
	return entries
}

// localCatalogModels reads one complete /models response without following any next link or exporting free text.
// localCatalogModels читает один полный ответ /models без перехода по ссылкам и передачи произвольного текста.
func localCatalogModels(body, key []byte) ([]CatalogModel, bool) {
	var listing struct {
		Data    []localCatalogEntry `json:"data"`
		Models  []localServerEntry  `json:"models"`
		HasMore bool                `json:"has_more"`
		Next    string              `json:"next"`
		Cursor  string              `json:"next_cursor"`
		Links   struct {
			Next string `json:"next"`
		} `json:"links"`
	}
	if len(key) == 0 || bytes.Contains(body, key) || json.Unmarshal(body, &listing) != nil || listing.HasMore || listing.Next != "" || listing.Cursor != "" || listing.Links.Next != "" {
		return nil, false
	}
	if listing.Models != nil {
		if listing.Data != nil || len(listing.Models) > maximumCatalogModels {
			return nil, false
		}
		listing.Data = chatEntries(listing.Models)
	}
	if len(listing.Data) == 0 || len(listing.Data) > maximumCatalogModels {
		return nil, false
	}
	models := make([]CatalogModel, 0, len(listing.Data))
	for _, entry := range listing.Data {
		if strings.Contains(entry.ID, string(key)) || !runtimecontract.ValidModelProviderModelID(entry.ID) {
			return nil, false
		}
		if entry.Context == nil {
			entry.Context = entry.Length
		}
		if entry.Context == nil {
			entry.Context = entry.Top.Context
		}
		if entry.Output == nil {
			entry.Output = entry.Completion
		}
		if entry.Output == nil {
			entry.Output = entry.Top.Output
		}
		if entry.Inputs == nil {
			entry.Inputs = entry.Architecture.Inputs
		}
		if entry.Outputs == nil {
			entry.Outputs = entry.Architecture.Outputs
		}
		if !runtimecontract.ValidModelCharacteristics(entry.Context, entry.Output, entry.Inputs, entry.Outputs) {
			return nil, false
		}
		models = append(models, CatalogModel{ID: entry.ID, ContextWindowTokens: entry.Context, MaximumOutputTokens: entry.Output, InputModalities: entry.Inputs, OutputModalities: entry.Outputs})
	}
	return models, validateCatalogModels(models) == nil
}
