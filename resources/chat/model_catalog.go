package chat

import (
	_ "embed"
	"encoding/json"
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

var modelCatalog = sync.OnceValue(func() map[string]struct{ Limit modelLimits } {
	var models map[string]struct{ Limit modelLimits }
	if err := json.Unmarshal(catalogJSON, &models); err != nil {
		panic(err)
	}
	byID := make(map[string]struct{ Limit modelLimits }, len(models))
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
