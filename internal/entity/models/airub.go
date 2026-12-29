package models

import "strings"

type AirubModel struct {
	*OpenAIAPICompatibleModel
}

func NewAirubModel(baseURL map[string]string, urlSuffix URLSuffix) *AirubModel {
	model := &AirubModel{
		OpenAIAPICompatibleModel: NewOpenAIAPICompatibleModel(baseURL, urlSuffix),
	}
	model.adaptChatBody = useAirubCompletionLimit
	return model
}

func (m *AirubModel) Name() string {
	return "airub"
}

func (m *AirubModel) NewInstance(baseURL map[string]string) ModelDriver {
	return NewAirubModel(baseURL, m.baseModel.URLSuffix)
}

// useAirubCompletionLimit sends the output limit of the OpenAI models as
// max_completion_tokens, the parameter OpenAI defines for its reasoning models.
// Models of other vendors keep max_tokens.
func useAirubCompletionLimit(reqBody map[string]any) {
	modelName, _ := reqBody["model"].(string)
	limit, ok := reqBody["max_tokens"]
	if !ok || !strings.HasPrefix(strings.ToLower(modelName), "gpt-") {
		return
	}
	delete(reqBody, "max_tokens")
	reqBody["max_completion_tokens"] = limit
}
