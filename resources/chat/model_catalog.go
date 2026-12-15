package chat

import (
	_ "embed"
	"encoding/json"
	"slices"
	"strings"
	"sync"
)

//go:embed models.json
var catalogJSON []byte

type modelLimits struct {
	Context int `json:"context"`
	Input   int `json:"input"`
	Output  int `json:"output"`
}

type catalogModel struct {
	Provider   string      `json:"provider"`
	Limit      modelLimits `json:"limit"`
	Modalities struct {
		Input  []string `json:"input"`
		Output []string `json:"output"`
	} `json:"modalities"`
	Reasoning bool `json:"reasoning"`
}

var modelCatalog = sync.OnceValue(func() map[string]catalogModel {
	var models map[string]catalogModel
	if err := json.Unmarshal(catalogJSON, &models); err != nil {
		panic(err)
	}
	byID := make(map[string]catalogModel, len(models))
	for id, model := range models {
		byID[strings.ToLower(id)] = model
	}
	return byID
})

func catalogLimits(model string) modelLimits {
	model = strings.TrimSpace(model)
	if i := strings.LastIndexByte(model, '/'); i >= 0 {
		model = model[i+1:]
	}
	return modelCatalog()[strings.ToLower(model)].Limit
}

// Providers sometimes omit separators (hy4flash) or add routing prefixes
// (cn:deepseek-v4.1-flash). Always send the original ID to the API.
var pickerSeparators = strings.NewReplacer("-", "", "_", "")

type pickerFamily struct {
	name     string
	provider string
}

type pickerModel struct {
	family       pickerFamily
	capabilities []string
	imageOutput  bool
	imageOnly    bool
}

var pickerCatalog = sync.OnceValue(func() map[string]pickerModel {
	models := make(map[string]pickerModel, len(modelCatalog()))
	counts := make(map[pickerFamily]int)
	for id, model := range modelCatalog() {
		family := pickerFamily{catalogFamily(id), model.Provider}
		entry := pickerModel{family: family}
		for _, input := range []string{"text", "image", "pdf", "audio", "video"} {
			if slices.Contains(model.Modalities.Input, input) {
				entry.capabilities = append(entry.capabilities, input)
			}
		}
		if model.Reasoning {
			entry.capabilities = append(entry.capabilities, "reasoning")
		}
		entry.imageOutput = slices.Contains(model.Modalities.Output, "image")
		// GPT Image uses the Images API even when the catalog includes text
		// in its output modalities (e.g. gpt-image-1.5).
		entry.imageOnly = entry.imageOutput && (!slices.Contains(model.Modalities.Output, "text") || strings.HasPrefix(id, "gpt-image-"))
		models[pickerSeparators.Replace(id)] = entry
		counts[family]++
	}
	// For family-only aliases, prefer the most common catalog provider.
	for family, count := range counts {
		key := strings.ToLower(family.name)
		current := models[key]
		if _, exact := modelCatalog()[key]; exact {
			continue
		}
		if count > counts[current.family] || (count == counts[current.family] && family.provider < current.family.provider) {
			models[key] = pickerModel{family: family}
		}
	}
	return models
})

func lookupPickerModel(model string) pickerModel {
	id := strings.ToLower(strings.TrimSpace(model))
	id = strings.TrimSuffix(id, ":free")
	id = id[strings.LastIndexAny(id, "/:")+1:]
	id = strings.TrimSuffix(id, "-free")
	models := pickerCatalog()
	if entry, ok := models[pickerSeparators.Replace(id)]; ok {
		return entry
	}
	base := strings.TrimSuffix(strings.TrimSuffix(id, "-sg"), "std")
	if base != id {
		if entry, ok := models[pickerSeparators.Replace(base)]; ok {
			return entry
		}
	}
	// Dedicated image models can appear in /models before the catalog
	// refreshes. Don't infer generation from a generic "image" substring.
	switch {
	case strings.HasPrefix(id, "gpt-image-"), id == "chatgpt-image-latest":
		return pickerModel{pickerFamily{"GPT", "openai"}, []string{"text", "image"}, true, true}
	case id == "dall-e-2", id == "dall-e-3":
		return pickerModel{pickerFamily{"DALL·E", "openai"}, []string{"text"}, true, true}
	case id == "gemini-2.5-flash-image-preview", id == "gemini-2.0-flash-preview-image-generation":
		return pickerModel{pickerFamily{"Gemini", "google"}, []string{"text", "image"}, true, false}
	}
	// A family match alone cannot establish the capabilities of a variant.
	if end := strings.IndexAny(id, "-_"); end >= 0 {
		id = id[:end]
	}
	return pickerModel{family: models[id].family}
}

func catalogFamily(id string) string {
	name, _, _ := strings.Cut(id, "-")
	if base := strings.TrimRight(name, "0123456789."); len(base) > 1 {
		name = base
	}
	switch name {
	case "deepseek":
		return "DeepSeek"
	case "minimax":
		return "MiniMax"
	case "hy":
		return "Hunyuan"
	case "gpt", "glm", "qwq", "bge", "ernie":
		return strings.ToUpper(name)
	case "o1", "o3", "o4":
		return "OpenAI o-series"
	default:
		return strings.ToUpper(name[:1]) + name[1:]
	}
}

func requestLimits(model string, protocol providerProtocol) modelLimits {
	limits := catalogLimits(model)
	if limits.Context > 0 {
		limits.Input = min(limits.Input, limits.Context)
		if protocol != protocolGemini {
			limits.Input = min(limits.Input, limits.Context-1)
		}
	}
	return limits
}

func (l modelLimits) outputBudget(protocol providerProtocol, input int) int {
	output := l.Output
	if output <= 0 && protocol == protocolClaude {
		output = defaultClaudeOutputLimit
	}
	if l.Context > 0 && protocol != protocolGemini && (output == 0 || output > l.Context-input) {
		output = l.Context - input
	}
	return output
}
